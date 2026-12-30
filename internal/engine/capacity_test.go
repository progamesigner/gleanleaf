package engine

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime/multipart"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/gleanleaf/internal/source"
)

// go test -exec "env TMPDIR=/dev/shm" ./internal/engine -run TestCapacitySQLite -count=2 -v
func TestCapacitySQLite(t *testing.T) {
	const feeds = 150
	const entries = 20
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(path string) *Store {
		t.Helper()
		s, err := Open(ctx, path)
		must(err)
		t.Cleanup(func() { must(s.Close()) })
		return s
	}
	path := filepath.Join(t.TempDir(), "reader.sqlite3")
	s := open(path)
	api := s.Handler("offline", "", nil)
	call := func(method, route, data string, out any) string {
		t.Helper()
		var buf bytes.Buffer
		mime := "application/json"
		if route == "/import" {
			w := multipart.NewWriter(&buf)
			part, err := w.CreateFormFile("file", "feeds.opml")
			must(err)
			_, err = part.Write([]byte(data))
			must(err)
			must(w.Close())
			mime = w.FormDataContentType()
		} else {
			buf.WriteString(data)
		}
		r := httptest.NewRequest(method, prefix+route, &buf)
		r.SetBasicAuth("reader", "offline")
		r.Header.Set("X-Reader", "1")
		r.Header.Set("Content-Type", mime)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code/100 != 2 {
			t.Fatalf("%s %s: %d %s", method, route, w.Code, w.Body)
		}
		if out != nil {
			must(json.Unmarshal(w.Body.Bytes(), out))
			return ""
		}
		return w.Body.String()
	}

	var opml strings.Builder
	opml.WriteString(`<opml version="2.0"><body><outline text="拾頁 &amp; RSS">`)
	want := make(map[string]Settings)
	for i := range feeds {
		url := fmt.Sprintf("https://gleanleaf.invalid/%d", i)
		title := fmt.Sprintf("來源 %d", i)
		fmt.Fprintf(&opml, `<outline text="%s" type="rss" xmlUrl="%s" interval="45"/>`, title, url)
		want[url] = Settings{Title: title, URL: url, Kind: "rss", Interval: 45, Folder: "拾頁 & RSS"}
	}
	opml.WriteString(`</outline></body></opml>`)
	importFeeds := func(xml string) map[int64]string {
		t.Helper()
		var counts Counts
		call("POST", "/import", xml, &counts)
		if counts != (Counts{Added: feeds}) {
			t.Fatalf("import: %+v", counts)
		}
		var list []Feed
		call("GET", "/feeds", "", &list)
		ids := make(map[int64]string)
		got := make(map[string]Settings)
		for _, f := range list {
			got[f.URL] = f.Settings
			ids[f.ID] = f.URL
		}
		if len(ids) != feeds || !maps.Equal(got, want) {
			t.Fatalf("OPML settings mismatch across %d feeds", len(ids))
		}
		return ids
	}
	importFeeds(opml.String())
	exported := call("GET", "/export", "", nil)
	must(s.Close())
	path = filepath.Join(t.TempDir(), "restored.sqlite3")
	s = open(path)
	api = s.Handler("offline", "", nil)
	urls := importFeeds(exported)

	content := strings.Repeat("拾頁離線測試文章。", 40)
	refresh := func(round int) {
		t.Helper()
		start := time.Now()
		var q Queued
		call("POST", "/refresh", "{}", &q)
		if q.Queued != feeds {
			t.Fatalf("queued %d feeds", q.Queued)
		}
		pending := maps.Clone(urls)
		for range feeds {
			j, err := s.claim(ctx)
			must(err)
			if url, ok := pending[j.id]; !ok || j.url != url || j.kind != "rss" {
				t.Fatalf("unexpected claim %d %q", j.id, j.url)
			}
			delete(pending, j.id)
			items := make([]source.Item, entries)
			for i := range items {
				uid := fmt.Sprint(i)
				items[i] = source.Item{UID: uid, Title: "文章 " + uid, URL: j.url + "/" + uid, Content: content}
			}
			must(s.finish(ctx, j, items, nil))
		}
		if _, err := s.claim(ctx); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("expected empty queue, got %v", err)
		}
		t.Logf("SQLite refresh %d (%d × %d): %s", round, feeds, entries, time.Since(start))
	}
	articles := func(filter string) []Article {
		t.Helper()
		var rows []Article
		for len(rows) <= feeds*entries {
			var batch []Article
			call("GET", fmt.Sprintf("/articles?limit=50&offset=%d%s", len(rows), filter), "", &batch)
			rows = append(rows, batch...)
			if len(batch) < 50 {
				return rows
			}
		}
		t.Fatal("too many articles")
		return nil
	}
	refresh(1)
	rows := articles("")
	expected := make(map[string]int64)
	for id, url := range urls {
		for i := range entries {
			expected[fmt.Sprintf("%s/%d", url, i)] = id
		}
	}
	for i, a := range rows {
		if a.ID <= 0 || (i > 0 && a.ID >= rows[i-1].ID) || expected[a.URL] != a.FeedID || a.FeedID <= 0 || a.Content != content || a.Read || a.Starred {
			t.Fatalf("unexpected article %d %q", a.ID, a.URL)
		}
		delete(expected, a.URL)
	}
	if len(expected) != 0 {
		t.Fatalf("missing %d articles", len(expected))
	}

	var cursor int64
	syncChanges := func() []Change {
		t.Helper()
		var changes []Change
		for {
			var p Page
			call("GET", fmt.Sprintf("/sync?cursor=%d&limit=500", cursor), "", &p)
			if len(p.Changes) > 500 || (p.More || len(p.Changes) > 0) && p.Cursor <= cursor {
				t.Fatalf("invalid sync page after %d", cursor)
			}
			cursor = p.Cursor
			changes = append(changes, p.Changes...)
			if !p.More {
				return changes
			}
		}
	}
	if n := len(syncChanges()); n != feeds+len(rows) {
		t.Fatalf("initial sync: %d changes", n)
	}
	marked := &rows[0]
	route := fmt.Sprint("/articles/", marked.ID)
	call("PATCH", route, `{"read":true,"starred":true}`, nil)
	marked.Read, marked.Starred = true, true
	must(s.Close())
	s = open(path)
	api = s.Handler("offline", "", nil)
	delta := syncChanges()
	if len(delta) != 2 {
		t.Fatalf("reading state sync: %d changes", len(delta))
	}
	var article Article
	var feed Feed
	for _, c := range delta {
		raw, err := json.Marshal(c.Value)
		must(err)
		switch {
		case !c.Deleted && c.Entity == "article" && c.ID == marked.ID:
			must(json.Unmarshal(raw, &article))
		case !c.Deleted && c.Entity == "feed" && c.ID == marked.FeedID:
			must(json.Unmarshal(raw, &feed))
		default:
			t.Fatalf("unexpected change %s %d", c.Entity, c.ID)
		}
	}
	if article != *marked || feed.ID != marked.FeedID || feed.Unread != entries-1 || len(syncChanges()) != 0 {
		t.Fatal("incorrect reading state after restart")
	}
	refresh(2)
	if !slices.Equal(articles(""), rows) || !slices.Equal(articles("&unread=1"), rows[1:]) {
		t.Fatal("repeat refresh changed articles or unread state")
	}
	var list []Feed
	call("GET", "/feeds", "", &list)
	if len(list) != feeds {
		t.Fatalf("got %d feeds", len(list))
	}
	for _, f := range list {
		unread := int64(entries)
		if f.ID == marked.FeedID {
			unread--
		}
		if f.Success == "" || f.Error != "" || f.Unread != unread {
			t.Fatalf("unexpected feed state: %+v", f)
		}
	}
	call("PATCH", route, `{"read":false}`, nil)
	marked.Read = false
	if !slices.Equal(articles("&unread=1"), rows) {
		t.Fatal("mark unread did not restore all articles")
	}
}
