package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/idna"
)

const maxBytes = 5 << 20

var (
	invalidURL  = errors.New("請提供有效的公開 HTTP 或 HTTPS 網址。")
	unavailable = errors.New("無法連線至公開來源。")
	numeric     = regexp.MustCompile("^(?:[0-9]+|0x[0-9a-f]+)$")
	globalV6    = netip.MustParsePrefix("2000::/3")
	reserved    = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
	}
)

func public(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && !globalV6.Contains(ip)) {
		return false
	}
	for _, prefix := range reserved {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func ValidateURL(raw string) (string, error) {
	if strings.ContainsAny(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", invalidURL
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return "", invalidURL
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", invalidURL
		}
	}
	h := u.Hostname()
	if strings.Contains(h, ":") {
		ip, err := netip.ParseAddr(h)
		if err != nil || !public(ip) {
			return "", invalidURL
		}
		h = "[" + ip.String() + "]"
	} else {
		h, err = idna.Lookup.ToASCII(h)
		if err != nil {
			return "", invalidURL
		}
		h = strings.TrimSuffix(strings.ToLower(h), ".")
		if ip, err := netip.ParseAddr(h); err == nil {
			if !public(ip) {
				return "", invalidURL
			}
		} else {
			labels := strings.Split(h, ".")
			if len(h) > 253 || len(labels) < 2 || numeric.MatchString(labels[len(labels)-1]) {
				return "", invalidURL
			}
			for _, label := range labels {
				if len(label) == 0 || len(label) > 63 {
					return "", invalidURL
				}
			}
			for _, domain := range []string{"localhost", "local", "onion", "facebook.com", "facebook.net", "fb.com", "fb.watch", "fb.me", "fbcdn.net"} {
				if h == domain || strings.HasSuffix(h, "."+domain) {
					return "", invalidURL
				}
			}
		}
	}
	u.Host = h
	if port != "" {
		u.Host += ":" + port
	}
	u.Fragment = ""
	return u.String(), nil
}

type dialFunc func(context.Context, string, string) (net.Conn, error)

type lookupFunc func(context.Context, string, string) ([]netip.Addr, error)

func publicDial(lookup lookupFunc, dial dialFunc) dialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, invalidURL
		}
		ips, err := lookup(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, unavailable
		}
		// Check the entire answer before dialing numeric addresses, keeping TLS on the original host.
		for _, ip := range ips {
			if !public(ip) {
				return nil, invalidURL
			}
		}
		for _, ip := range ips {
			conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, unavailable
	}
}

func Fetch(ctx context.Context, raw, kind, selector string) ([]Item, error) {
	tr := &http.Transport{
		DialContext:            publicDial(net.DefaultResolver.LookupNetIP, (&net.Dialer{Timeout: 15 * time.Second}).DialContext),
		DisableCompression:     true,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 1 << 20,
	}
	return fetch(ctx, tr, raw, kind, selector)
}

func fetch(ctx context.Context, tr http.RoundTripper, raw, kind, selector string) ([]Item, error) {
	if kind != "web" && kind != "rss" && kind != "atom" {
		return nil, errors.New("不支援的來源類型。")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for hop := 0; hop <= 4; hop++ {
		safe, err := ValidateURL(raw)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, safe, nil)
		if err != nil {
			return nil, invalidURL
		}
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("User-Agent", "Gleanleaf")
		res, err := tr.RoundTrip(req)
		if err != nil {
			return nil, connectionError(ctx)
		}
		switch res.StatusCode {
		case 301, 302, 303, 307, 308:
			res.Body.Close()
			loc := res.Header.Get("Location")
			next, err := req.URL.Parse(loc)
			if loc == "" || err != nil {
				return nil, invalidURL
			}
			raw = next.String()
			continue
		case 200:
			defer res.Body.Close()
		default:
			res.Body.Close()
			return nil, fmt.Errorf("來源回應 HTTP %d。", res.StatusCode)
		}
		for _, enc := range res.Header.Values("Content-Encoding") {
			if !strings.EqualFold(enc, "identity") {
				return nil, errors.New("不支援壓縮的來源回應。")
			}
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
		if err != nil {
			return nil, connectionError(ctx)
		}
		if len(data) > maxBytes {
			return nil, errors.New("來源內容超過大小限制。")
		}
		return parse(req.URL, data, res.Header.Get("Content-Type"), kind, selector)
	}
	return nil, errors.New("重新導向次數過多。")
}

func connectionError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("讀取來源逾時。")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return unavailable
}
