package source

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

type Item struct{ UID, Title, URL, Content, Published string }

func fingerprint(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05-07:00") }

func parse(base *url.URL, data []byte, media, kind, selector string) ([]Item, error) {
	var r io.Reader = bytes.NewReader(data)
	_, params, _ := mime.ParseMediaType(media)
	label := params["charset"]
	if kind == "web" {
		enc, name, certain := charset.DetermineEncoding(data, media)
		// Preserve UTF-8 when the first 1024 bytes are ASCII and detection defaults to Windows-1252.
		if certain || name != "windows-1252" || !utf8.Valid(data) {
			r = enc.NewDecoder().Reader(r)
		}
		doc, err := html.Parse(r)
		if err != nil {
			return nil, errors.New("無法解析網頁。")
		}
		title := visible(doc)
		if title == "" {
			title = base.Hostname()
		}
		if selector != "" {
			sel, err := cascadia.ParseGroup(selector)
			if err != nil {
				return nil, errors.New("CSS 選擇器格式錯誤。")
			}
			var sections []string
			var collect func(*html.Node)
			collect = func(n *html.Node) {
				if n.Type == html.ElementNode && sel.Match(n) {
					if s := text(n); s != "" {
						sections = append(sections, s)
					}
					return
				}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					collect(c)
				}
			}
			collect(doc)
			return webItem(base, title, strings.Join(sections, " "))
		}
		return webItem(base, title, text(doc))
	}
	if label != "" {
		var err error
		r, err = charset.NewReaderLabel(label, r)
		if err != nil {
			return nil, badFeed
		}
	}
	decoder := xml.NewDecoder(r)
	decoder.CharsetReader = charset.NewReaderLabel
	if label != "" {
		decoder.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	}
	return feed(base, decoder)
}

func webItem(base *url.URL, title, content string) ([]Item, error) {
	if content == "" {
		return nil, errors.New("找不到可讀的網頁內容，請檢查選擇器。")
	}
	return []Item{{UID: fingerprint(content), Title: title, URL: base.String(), Content: content}}, nil
}

func visible(doc *html.Node) string {
	var title string
	for n := range doc.Descendants() {
		if n.Data == "title" && n.Type == html.ElementNode {
			title = text(n)
			break
		}
	}
	var prune func(*html.Node)
	prune = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode {
				hide := false
				switch c.Data {
				case "script", "style", "template", "noscript", "title", "head":
					hide = true
				}
				for _, attr := range c.Attr {
					if attr.Key == "hidden" {
						hide = true
					}
				}
				if hide {
					n.RemoveChild(c)
				} else {
					prune(c)
				}
			}
			c = next
		}
	}
	prune(doc)
	return title
}

func text(n *html.Node) string {
	var b strings.Builder
	for child := range n.Descendants() {
		if child.Type == html.TextNode {
			b.WriteString(child.Data)
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func plain(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return strings.TrimSpace(s)
	}
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return ""
	}
	visible(doc)
	return text(doc)
}

var badFeed = errors.New("無法辨識 RSS 或 Atom 來源。")

type body struct {
	Type  string `xml:"-"`
	Atom  bool   `xml:"-"`
	Value string `xml:",chardata"`
	Inner string `xml:",innerxml"`
}

func (b body) read() string {
	media := strings.ToLower(b.Type)
	if b.Atom && strings.Contains(b.Type, "/") {
		var err error
		media, _, err = mime.ParseMediaType(b.Type)
		if err != nil {
			return ""
		}
	}
	switch media {
	case "xhtml", "application/xhtml+xml":
		return plain(b.Inner)
	case "", "text", "text/plain":
		if b.Atom {
			return strings.TrimSpace(b.Value)
		}
		fallthrough
	case "html", "text/html":
		if strings.TrimSpace(b.Value) == "" {
			return plain(b.Inner)
		}
		return plain(b.Value)
	}
	return ""
}

func attribute(el xml.StartElement, space, name string) string {
	for _, attr := range el.Attr {
		if attr.Name.Space == space && attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

func xmlBase(parent *url.URL, el xml.StartElement) *url.URL {
	ref := attribute(el, "http://www.w3.org/XML/1998/namespace", "base")
	if ref != "" {
		if base, err := parent.Parse(strings.TrimSpace(ref)); err == nil {
			return base
		}
	}
	return parent
}

func articleLink(base *url.URL, el xml.StartElement, value string) string {
	if rel := attribute(el, "", "rel"); rel != "" && rel != "alternate" {
		return ""
	}
	ref := strings.TrimSpace(attribute(el, "", "href"))
	if ref == "" {
		ref = strings.TrimSpace(value)
	}
	if ref == "" {
		return ""
	}
	target, err := xmlBase(base, el).Parse(ref)
	if err != nil {
		return ""
	}
	if _, err := ValidateURL(target.String()); err != nil {
		return ""
	}
	return target.String()
}

type entry struct {
	ID, GUID, Published, PubDate, Updated, Date string
	Title, Encoded, Summary, Description        body
	Content                                     []body
	URL                                         string
}

func (e *entry) decode(d *xml.Decoder, start xml.StartElement, base *url.URL) error {
	base = xmlBase(base, start)
	var alternate string
	for {
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch el := token.(type) {
		case xml.EndElement:
			if e.URL == "" {
				e.URL = alternate
			}
			return nil
		case xml.StartElement:
			name := el.Name.Local
			if el.Name.Space != start.Name.Space &&
				!(name == "encoded" && el.Name.Space == "http://purl.org/rss/1.0/modules/content/") &&
				!(name == "date" && el.Name.Space == "http://purl.org/dc/elements/1.1/") {
				if start.Name.Local == "item" && name == "link" &&
					el.Name.Space == "http://www.w3.org/2005/Atom" &&
					attribute(el, "", "rel") == "alternate" && e.URL == "" && alternate == "" {
					alternate = articleLink(base, el, "")
				}
				if err := d.Skip(); err != nil {
					return err
				}
				continue
			}
			var b body
			if err := d.DecodeElement(&b, &el); err != nil {
				return err
			}
			b.Atom = start.Name.Local == "entry"
			b.Type = attribute(el, "", "type")
			switch name {
			case "id":
				e.ID = b.Value
			case "guid":
				e.GUID = b.Value
			case "title":
				e.Title = b
			case "link":
				if e.URL == "" {
					e.URL = articleLink(base, el, b.Value)
				}
			case "encoded":
				e.Encoded = b
			case "content":
				e.Content = append(e.Content, b)
			case "summary":
				e.Summary = b
			case "description":
				e.Description = b
			case "published":
				e.Published = b.Value
			case "pubDate":
				e.PubDate = b.Value
			case "updated":
				e.Updated = b.Value
			case "date":
				e.Date = b.Value
			}
		}
	}
}

func feed(base *url.URL, d *xml.Decoder) ([]Item, error) {
	items := []Item{}
	seen := make(map[string]bool)
	var root, namespace string
	var rootBase *url.URL
	var channel, complete bool
	depth := 0
	for {
		token, err := d.Token()
		if err == io.EOF && complete && (root != "rss" || channel) {
			return items, nil
		}
		if err != nil {
			return nil, badFeed
		}
		switch el := token.(type) {
		case xml.StartElement:
			name := el.Name.Local
			if depth == 0 {
				if complete || (name != "rss" && name != "feed" && name != "RDF") {
					return nil, badFeed
				}
				root = name
				namespace = el.Name.Space
				if root == "RDF" {
					namespace = "http://purl.org/rss/1.0/"
				}
				rootBase = xmlBase(base, el)
				base = rootBase
				depth++
				continue
			}
			native := el.Name.Space == namespace || (root == "RDF" && el.Name.Space == "")
			if native && root == "rss" && depth == 1 && name == "channel" {
				channel = true
				base = xmlBase(rootBase, el)
				depth++
				continue
			}
			isItem := name == "item" && ((root == "rss" && depth == 2) || (root == "RDF" && depth == 1))
			isEntry := root == "feed" && depth == 1 && name == "entry"
			if !native || (!isItem && !isEntry) {
				if d.Skip() != nil {
					return nil, badFeed
				}
				continue
			}
			var e entry
			if e.decode(d, el, base) != nil {
				return nil, badFeed
			}
			item := e.article()
			if item.Title != "" && !seen[item.UID] {
				seen[item.UID] = true
				items = append(items, item)
			}
		case xml.EndElement:
			depth--
			complete = depth == 0
		}
	}
}

func (e entry) article() Item {
	item := Item{URL: e.URL, UID: strings.TrimSpace(e.ID), Title: e.Title.read(), Content: e.Encoded.read()}
	if item.UID == "" {
		item.UID = strings.TrimSpace(e.GUID)
	}
	for _, b := range append(e.Content, e.Summary, e.Description) {
		if item.Content != "" {
			break
		}
		item.Content = b.read()
	}
	if item.Title == "" {
		runes := []rune(item.Content)
		item.Title = string(runes[:min(100, len(runes))])
		if item.Title == "" {
			item.Title = item.URL
		}
	}
	if item.Title == "" {
		return Item{}
	}
	for _, s := range []string{e.Published, e.PubDate, e.Updated, e.Date} {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t, err = mail.ParseDate(s)
		}
		if err == nil {
			item.Published = timestamp(t)
			break
		}
	}
	if item.UID == "" {
		item.UID = item.URL
	}
	if item.UID == "" {
		item.UID = fingerprint(item.Title + "\x00" + item.Content + "\x00" + item.Published)
	}
	return item
}
