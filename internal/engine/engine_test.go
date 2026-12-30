package engine

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/progamesigner/gleanleaf/internal/source"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestEngine(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { exercise(t, filepath.Join(t.TempDir(), "test ?.sqlite3")) })
	t.Run("PostgreSQL", func(t *testing.T) {
		dsn := os.Getenv("GLEANLEAF_TEST_POSTGRES")
		if dsn == "" {
			t.Skip("set GLEANLEAF_TEST_POSTGRES to a disposable database")
		}
		u, err := url.Parse(dsn)
		check(t, err)
		db, err := sql.Open("postgres", dsn)
		check(t, err)
		defer db.Close()
		schema := "test_" + strings.ToLower(rand.Text())
		_, err = db.Exec("CREATE SCHEMA " + schema)
		check(t, err)
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		exercise(t, u.String())
	})
}

func exercise(t *testing.T, path string) {
	ctx := t.Context()
	open := func() *Store {
		s, err := Open(ctx, path)
		check(t, err)
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	api := s.Handler("test", "https://ui.example", nil)
	token := ""
	call := func(method, route, data string, status int, out any) {
		t.Helper()
		var buf bytes.Buffer
		mime := "application/json"
		if route == "/import" || route == "/newsletter" {
			m := multipart.NewWriter(&buf)
			part, e := m.CreateFormFile("file", "fixture")
			check(t, e)
			_, e = part.Write([]byte(data))
			check(t, e)
			check(t, m.Close())
			mime = m.FormDataContentType()
		} else {
			buf.WriteString(data)
		}
		r := httptest.NewRequest(method, prefix+route, &buf)
		r.Header.Set("Content-Type", mime)
		r.Header.Set("X-Reader", "1")
		if token == "" {
			r.SetBasicAuth("reader", "test")
		} else {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d %s, want %d", method, route, w.Code, w.Body.String(), status)
		}
		if out != nil {
			check(t, json.Unmarshal(w.Body.Bytes(), out))
		}
	}
	var device Token
	call("POST", "/devices", `{"name":"test"}`, 201, &device)
	if device.Token == "" {
		t.Fatal("missing token")
	}
	token = device.Token
	call("GET", "/devices", "", 403, nil)
	call("GET", "/feeds", "", 200, nil)
	token = ""
	call("DELETE", fmt.Sprint("/devices/", device.ID), "", 200, nil)
	token = device.Token
	call("GET", "/feeds", "", 401, nil)
	token = ""
	call("POST", "/feeds", `{"url":"http://localhost","interval":1}`, 400, nil)
	call("GET", "/articles?limit=501", "", 400, nil)
	for _, id := range []string{"", "0", "-1", "abc", "9223372036854775808"} {
		call("GET", "/articles?before_id="+id, "", 400, nil)
	}
	call("GET", "/sync?cursor=-1", "", 400, nil)
	call("PATCH", "/articles/1", `{"read":true}`, 404, nil)
	var counts Counts
	opml := `<opml><body><outline text=" A "><outline text="B"><outline type="newsletter"/><outline type="newsletter"/><outline type="rss"/></outline></outline></body></opml>`
	call("POST", "/import", opml, 200, &counts)
	if counts != (Counts{1, 1, 1}) {
		t.Fatal(counts)
	}
	var mail Newsletter
	for i := range 2 {
		call("POST", "/newsletter", "Subject: Test\r\nMessage-ID: <one@example.org>\r\n\r\nFixture", 200, &mail)
		if mail.Added != 1-i {
			t.Fatal(mail)
		}
	}
	var articles []Article
	call("GET", "/articles?folder=A&unread=1", "", 200, &articles)
	if len(articles) != 1 {
		t.Fatal(articles)
	}
	articleID := articles[0].ID
	call("GET", fmt.Sprint("/articles?before_id=", articleID), "", 200, &articles)
	if len(articles) != 0 {
		t.Fatal(articles)
	}
	call("GET", fmt.Sprint("/articles?folder=A&unread=1&before_id=", articleID+1), "", 200, &articles)
	if len(articles) != 1 || articles[0].ID != articleID {
		t.Fatal(articles)
	}
	article := fmt.Sprint("/articles/", articleID)
	feed := fmt.Sprint("/feeds/", mail.FeedID)
	call("PATCH", article, `{"read":true,"starred":true}`, 200, nil)
	call("GET", "/articles?starred=1&folder=A%2FB", "", 200, &articles)
	if len(articles) != 1 || !articles[0].Read || !articles[0].Starred {
		t.Fatal(articles)
	}
	cursor := int64(0)
	sync := func(deleted bool, n int) {
		t.Helper()
		for i := range n {
			var p Page
			call("GET", fmt.Sprint("/sync?limit=1&cursor=", cursor), "", 200, &p)
			if p.More != (i < n-1) || p.Cursor <= cursor || len(p.Changes) != 1 || p.Changes[0].Deleted != deleted || (p.Changes[0].Value == nil) != deleted {
				t.Fatalf("bad page %+v", p)
			}
			cursor = p.Cursor
		}
	}
	sync(false, 2)
	call("DELETE", article, "", 200, nil)
	call("DELETE", feed, "", 200, nil)
	sync(true, 2)
	var id ID
	sub := `{"url":"https://example.org","kind":"web"}`
	call("POST", "/feeds", sub, 201, &id)
	call("POST", "/feeds", sub, 409, nil)
	feed = fmt.Sprint("/feeds/", id.ID)
	call("PATCH", feed, `{"folder":"Archive","title":"Demo"}`, 200, nil)
	call("POST", "/refresh", fmt.Sprintf(`{"feed_id":%d}`, id.ID), 202, nil)
	check(t, s.Close())
	s = open()
	api = s.Handler("test", "", nil)
	stale, err := s.claim(ctx)
	check(t, err)
	if _, err = s.claim(ctx); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("lease not exclusive: %v", err)
	}
	_, err = s.Exec("UPDATE jobs SET available=0")
	check(t, err)
	j, err := s.claim(ctx)
	check(t, err)
	save := func(j job, uid string) { check(t, s.finish(ctx, j, []source.Item{{UID: uid, Title: uid}}, nil)) }
	save(stale, "stale")
	save(j, "A")
	if q, e := s.enqueue(ctx, nil, true); e != nil || q.Queued != 0 {
		t.Fatal(q, e)
	}
	for _, uid := range []string{"A", "B", "A"} {
		call("POST", "/refresh", "{}", 202, nil)
		j, err = s.claim(ctx)
		check(t, err)
		save(j, uid)
	}
	call("GET", "/articles", "", 200, &articles)
	if len(articles) != 3 || articles[0].Title != "A" || articles[1].Title != "B" || articles[2].Title != "A" {
		t.Fatal(articles)
	}
	call("DELETE", fmt.Sprint("/articles/", articles[0].ID), "", 404, nil)
	call("POST", "/refresh", "{}", 202, nil)
	j, err = s.claim(ctx)
	check(t, err)
	check(t, s.finish(ctx, j, nil, errors.New("private url")))
	var list []Feed
	call("GET", "/feeds", "", 200, &list)
	if len(list) != 1 || list[0].Unread != 3 || list[0].Success == "" || list[0].Error == "" || strings.Contains(list[0].Error, "private") {
		t.Fatal(list)
	}
	sync(false, 4)
	call("DELETE", feed, "", 200, nil)
	sync(true, 4)
}

func TestAuth(t *testing.T) {
	api := (&Store{}).Handler("test", "https://ui.example", nil)
	for _, test := range []struct {
		origin, method string
		auth           bool
		status         int
	}{
		{"", "GET", false, 401}, {"", "POST", true, 403}, {"https://other.example", "POST", true, 403}, {"https://ui.example", "OPTIONS", false, 204},
	} {
		r := httptest.NewRequest(test.method, prefix+"/feeds", nil)
		if test.auth {
			r.SetBasicAuth("reader", "test")
		}
		r.Header.Set("Origin", test.origin)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Errorf("%+v got %d", test, w.Code)
		}
	}
}

func TestInvalidMutations(t *testing.T) {
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "input.db"))
	check(t, err)
	defer s.Close()
	h := s.Handler("test", "", nil)
	for _, test := range []struct{ route, body string }{
		{"/refresh", `{"feed_id":null}`},
		{"/feeds", `{"kind":"newsletter","title":null}`},
		{"/import", "bad multipart"},
	} {
		r := httptest.NewRequest("POST", prefix+test.route, strings.NewReader(test.body))
		r.SetBasicAuth("reader", "test")
		r.Header.Set("X-Reader", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Errorf("%s %s got %d", test.route, test.body, w.Code)
		}
	}
}

func TestOpenAPI(t *testing.T) {
	var b bytes.Buffer
	check(t, OpenAPI(&b))
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	check(t, json.Unmarshal(b.Bytes(), &spec))
	for _, rt := range (&Store{}).routes() {
		if spec.Paths[prefix+rt.path][strings.ToLower(rt.method)] == nil {
			t.Errorf("missing %s %s", rt.method, rt.path)
		}
	}
}

func TestConcurrentSQLiteStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reader.sqlite3")
	for round := range 3 {
		start := make(chan struct{})
		results := make(chan error, 8)
		for range cap(results) {
			go func() {
				<-start
				s, err := Open(t.Context(), path)
				if err == nil {
					err = s.Close()
				}
				results <- err
			}()
		}
		close(start)
		for range cap(results) {
			if err := <-results; err != nil {
				t.Errorf("round %d: %v", round, err)
			}
		}
	}
}
