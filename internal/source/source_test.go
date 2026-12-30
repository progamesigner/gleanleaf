package source

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const address = "https://example.org/news"

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, body string, headers http.Header) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: headers}
}

func read(t *testing.T, raw, media, kind, selector string) []Item {
	t.Helper()
	items, err := fetch(t.Context(), transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != address || r.Header.Get("Accept-Encoding") != "identity" {
			t.Fatal(r)
		}
		return response(200, raw, http.Header{"Content-Type": {media}}), nil
	}), address, kind, selector)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestURL(t *testing.T) {
	for _, s := range []string{"ftp://example.org", "http:///foo", "https://u:p@example.org", "https://example.org:0", "https://example.org:65536", "https://example.org\\@evil.org", "http://example.org\n"} {
		if _, err := ValidateURL(s); err == nil {
			t.Error(s)
		}
	}
	for _, host := range []string{"localhost", "127.0.0.1", "127.1", "2130706433", "0x7f000001", "10.0.0.1", "169.254.169.254", "100.64.0.1", "224.0.0.1", "192.0.2.1", "[::1]", "[fc00::1]", "[::ffff:127.0.0.1]", "[64:ff9b::a00:1]", "[fe80::1%25eth0]", "[2002::1]", "[2001:db8::1]", "m.facebook.com.", "FB.com", "fb.watch", "foo.local", "a..org", "-a.org", "a_b.org"} {
		if _, err := ValidateURL("https://" + host); err == nil {
			t.Error(host)
		}
	}
	for _, s := range []string{address, "http://8.8.8.8:8080/a", "https://[2606:4700:4700::1111]/", "https://例子.tw/最新"} {
		if got, err := ValidateURL(s + "#fragment"); err != nil || strings.Contains(got, "#") {
			t.Error(s, got, err)
		}
	}
}

func TestPublicDial(t *testing.T) {
	answers := []netip.Addr{netip.MustParseAddr("1.1.1.1")}
	calls := 0
	dial := publicDial(func(context.Context, string, string) ([]netip.Addr, error) { return answers, nil },
		func(_ context.Context, _, addr string) (net.Conn, error) {
			calls++
			if addr != "1.1.1.1:443" {
				t.Fatal(addr)
			}
			return nil, nil
		})
	if _, err := dial(t.Context(), "tcp", "example.org:443"); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	answers = append(answers, netip.MustParseAddr("192.168.0.1"))
	if _, err := dial(t.Context(), "tcp", "example.org:443"); err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestRedirect(t *testing.T) {
	for _, loc := range []string{"", "http://127.0.0.1", "//facebook.com", "file:///tmp", address, "/next"} {
		calls := 0
		tr := transport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Path == "/next" {
				return response(200, "done", nil), nil
			}
			return response(307, "", http.Header{"Location": {loc}}), nil
		})
		items, err := fetch(t.Context(), tr, address, "web", "")
		switch loc {
		case "/next":
			if err != nil || calls != 2 || items[0].URL != "https://example.org/next" {
				t.Error(items, err, calls)
			}
		case address:
			if err == nil || calls != 5 {
				t.Error(err, calls)
			}
		default:
			if err == nil || calls != 1 {
				t.Error(loc, err, calls)
			}
		}
	}
}

func TestDownloadErrors(t *testing.T) {
	for _, res := range []*http.Response{nil, response(404, "", nil), response(200, "x", http.Header{"Content-Encoding": {"gzip"}}), response(200, strings.Repeat("a", maxBytes+1), nil)} {
		_, err := fetch(t.Context(), transport(func(r *http.Request) (*http.Response, error) {
			if res == nil {
				return nil, errors.New(r.URL.String())
			}
			return res, nil
		}), address+"?key=secret", "web", "")
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Error(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), -time.Second)
	defer cancel()
	_, err := fetch(ctx, transport(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() }), address, "web", "")
	if err == nil || !strings.Contains(err.Error(), "逾時") {
		t.Fatal(err)
	}
	if _, err := Fetch(t.Context(), address, "newsletter", ""); err == nil {
		t.Fatal("newsletter")
	}
	read(t, "ok"+strings.Repeat(" ", maxBytes-2), "", "web", "")
}

func TestWeb(t *testing.T) {
	page := "<title>消息</title><nav>clock</nav><main><p>第一則</p><p>新 &amp; 舊<script>x</script></p><b hidden>secret</b></main>"
	item := read(t, page, "", "web", "main > p")[0]
	if item.Content != "第一則 新 & 舊" || item.Title != "消息" || item.UID == "" {
		t.Fatal(item)
	}
	if read(t, strings.ReplaceAll(page, "clock", "tick"), "", "web", "main, p")[0] != item {
		t.Fatal("overlap")
	}
	if read(t, page, "", "web", "")[0].UID == item.UID {
		t.Fatal("missing nav")
	}
	for _, input := range []struct{ page, media string }{{"<p>\xa4\xa4\xa4\xe5</p>", "text/html; charset=big5"}, {"<meta charset=big5><p>\xa4\xa4\xa4\xe5</p>", ""}} {
		if got := read(t, input.page, input.media, "web", "")[0].Content; got != "中文" {
			t.Error(got)
		}
	}
}

func TestInvalidInput(t *testing.T) {
	for _, s := range []string{"", "<html>Error</html>", "private", "<rss><channel>", "[", ".missing", "script"} {
		kind, selector := "rss", ""
		if s == "[" || s == ".missing" || s == "script" {
			kind, selector, s = "web", s, "<p>x</p><script>secret</script>"
		}
		_, err := fetch(t.Context(), transport(func(*http.Request) (*http.Response, error) { return response(200, s, nil), nil }), address, kind, selector)
		if err == nil {
			t.Error(s, selector)
		}
	}
}

func TestFeeds(t *testing.T) {
	rss := `<rss xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><item>
<title>快報 &amp; 其他</title><guid>abc</guid><link>/item</link><description>short</description>
<content:encoded><![CDATA[<p>full</p><script>hidden</script>]]></content:encoded>
<pubDate>Wed, 01 Jan 2025 08:00:00 +0800</pubDate></item>
<item><guid>abc</guid><title>edit</title></item></channel></rss>`
	got := read(t, rss, "", "rss", "")
	if len(got) != 1 || got[0] != (Item{"abc", "快報 & 其他", "https://example.org/item", "full", "2025-01-01T00:00:00+00:00"}) {
		t.Fatal(got)
	}
	atom := `<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>urn:1</id><title type="html">&lt;b&gt;Title&lt;/b&gt;</title>
<updated>2025-01-01T05:00:00-05:00</updated><link rel="self" href="/feed"/><link href="article"/>
<summary type="html">&lt;b&gt;summary&lt;/b&gt;</summary></entry></feed>`
	got = read(t, atom, "", "rss", "")
	if len(got) != 1 || got[0] != (Item{"urn:1", "Title", "https://example.org/article", "summary", "2025-01-01T10:00:00+00:00"}) {
		t.Fatal(got)
	}
	if len(read(t, "<rss><channel/></rss>", "", "rss", "")) != 0 {
		t.Fatal("empty")
	}
	data := "<rss><channel><item><description>one</description><link>javascript:alert(1)</link></item><item><title>two</title><link>/a#b</link></item></channel></rss>"
	got = read(t, data, "", "rss", "")
	if len(got) != 2 || got[0].URL != "" || got[0].Title != "one" || got[0].UID == "" || got[1].UID != "https://example.org/a#b" {
		t.Fatal(got)
	}
	for _, v := range []struct{ prefix, media string }{{`<?xml version="1.0" encoding="big5"?>`, ""}, {"", "application/xml; charset=big5"}} {
		if read(t, v.prefix+strings.ReplaceAll(data, "one", "\xa4\xa4\xa4\xe5"), v.media, "rss", "")[0].Title != "中文" {
			t.Fatal(v)
		}
	}
}

func TestEmail(t *testing.T) {
	msg := `Subject: =?UTF-8?B?5Lit5paH?=
Message-ID: <id@example.org>
Date: Wed, 01 Jan 2025 08:00:00 +0800
Content-Type: multipart/mixed; boundary=x

--x
Content-Disposition: attachment

private
--x
Content-Type: text/html

<b>html</b>
--x
Content-Type: text/plain; charset=big5
Content-Transfer-Encoding: quoted-printable

=A4=A4=A4=E5
--x--
`
	got, err := ParseEmail([]byte(msg))
	if err != nil || got != (Item{fingerprint("<id@example.org>"), "中文", "", "中文", "2025-01-01T00:00:00+00:00"}) {
		t.Fatal(got, err)
	}
	raw := []byte("Content-Type: text/html\nContent-Transfer-Encoding: base64\n\nPGI+aGk8L2I+")
	got, err = ParseEmail(raw)
	if err != nil || got.Title != "（無主旨）" || got.Content != "hi" || got.UID != fingerprint(string(raw)) {
		t.Fatal(got, err)
	}
	for _, s := range []string{"", "invalid", "Subject: secret\n\n", "Content-Type: application/pdf\n\nprivate", strings.Repeat("x", maxBytes+1)} {
		if _, err := ParseEmail([]byte(s)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error(err)
		}
	}
}

func TestFeedExtensions(t *testing.T) {
	rss := `<rss xmlns:x="urn:extra" xmlns:media="http://search.yahoo.com/mrss/"><channel>
<item><guid>1</guid><title>First</title><description>Original</description>
<x:id>42</x:id><media:title>Photo</media:title><media:description>Caption</media:description></item>
<item><guid>2</guid><title>Second</title><x:id>42</x:id></item>
<x:item><title>Extra</title></x:item></channel></rss>`
	got := read(t, rss, "", "rss", "")
	if len(got) != 2 || got[0] != (Item{UID: "1", Title: "First", Content: "Original"}) ||
		got[1] != (Item{UID: "2", Title: "Second"}) {
		t.Fatal(got)
	}
}

func TestAtomText(t *testing.T) {
	atom := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:x="urn:extra">
<entry><id>1</id><title>&lt;div&gt;</title><summary type="text">Use &lt;br&gt; here</summary></entry>
<entry><id>2</id><title>Example</title><x:content>Extra</x:content>
<content type="text/plain" x:type="html">A &amp;lt; B</content></entry></feed>`
	got := read(t, atom, "", "rss", "")
	if len(got) != 2 || got[0].Title != "<div>" || got[0].Content != "Use <br> here" ||
		got[1].Content != "A &lt; B" {
		t.Fatal(got)
	}
}

func TestFeedBase(t *testing.T) {
	atom := `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.net/blog/">
<entry xml:base="posts/"><link xml:base="../archive/" href="one"/></entry>
<entry xmlns:x="urn:extra"><link xml:base="http://127.0.0.1/" href="private"/>
<link href="two" x:href="extra" x:rel="self"/></entry></feed>`
	got := read(t, atom, "", "rss", "")
	if len(got) != 2 || got[0].URL != "https://example.net/blog/archive/one" ||
		got[1].URL != "https://example.net/blog/two" {
		t.Error(got)
	}
	rss := `<rss xml:base="/blog/"><channel xml:base="posts/"><item><link>one</link></item></channel></rss>`
	got = read(t, rss, "", "rss", "")
	if len(got) != 1 || got[0].URL != "https://example.org/blog/posts/one" {
		t.Error(got)
	}
}

func TestRDFFeed(t *testing.T) {
	rdf := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/">
<channel/><item><title>Article</title><link>/post</link><dc:date>2025-01-01T00:00:00Z</dc:date>
<description>&lt;p&gt;Body&lt;/p&gt;</description></item></rdf:RDF>`
	got := read(t, rdf, "", "rss", "")
	if len(got) != 1 || got[0].Title != "Article" || got[0].Content != "Body" ||
		got[0].URL != "https://example.org/post" || got[0].Published != "2025-01-01T00:00:00+00:00" {
		t.Fatal(got)
	}
}

func TestRSSAtomAlternate(t *testing.T) {
	rss := `<rss xmlns:atom="http://www.w3.org/2005/Atom" xmlns:x="urn:extra"><channel>
<item><title>Brief</title><atom:link rel="alternate" href="https://example.org/1"/></item>
<item><title>Brief</title><atom:link rel="alternate" href="https://example.org/2"/></item>
<item><title>Brief</title><atom:link rel="alternate" href="/other"/><link>/3</link></item>
<item><title>Brief</title><link>/4</link><atom:link rel="alternate" href="/other"/></item>
<item><title>Brief</title><link>javascript:void(0)</link><x:link rel="alternate" href="/extra"/>
<atom:link rel="self" href="/feed"/><atom:link href="/unspecified"/>
<atom:link rel="alternate" xml:base="/posts/" href="5"/></item>
</channel></rss>`
	got := read(t, rss, "", "rss", "")
	want := []string{"/1", "/2", "/3", "/4", "/posts/5"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, path := range want {
		if got[i].URL != "https://example.org"+path || got[i].UID != got[i].URL {
			t.Error(i, got[i])
		}
	}
}

func TestAtomContentType(t *testing.T) {
	const escaped = "Use &lt;br&gt; here"
	const xhtml = `<div xmlns="http://www.w3.org/1999/xhtml"><b>Body</b></div>`
	for _, tc := range []struct{ media, content, want string }{
		{"text", escaped, "Use <br> here"},
		{"text/plain; charset=utf-8", escaped, "Use <br> here"},
		{"html", escaped, "Use here"},
		{"Text/HTML; charset=UTF-8", escaped, "Use here"},
		{"xhtml", xhtml, "Body"},
		{"application/xhtml+xml; charset=utf-8", xhtml, "Body"},
		{"application/octet-stream; charset=utf-8", "YWJj", ""},
	} {
		t.Run(tc.media, func(t *testing.T) {
			atom := `<feed xmlns="http://www.w3.org/2005/Atom"><entry><title>Article</title>
<content type="` + tc.media + `">` + tc.content + `</content></entry></feed>`
			got := read(t, atom, "", "rss", "")
			if len(got) != 1 || got[0].Content != tc.want {
				t.Fatalf("got %v, want content %q", got, tc.want)
			}
		})
	}
}
