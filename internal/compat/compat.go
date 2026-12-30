// Package compat translates Google Reader and Fever requests to the native Gleanleaf API.
package compat

import (
	"bytes"
	"cmp"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type object = map[string]any
type feed struct {
	ID, Unread         int64
	Title, URL, Folder string
	LastSuccess        string `json:"last_success"`
}
type article struct {
	ID                             int64
	FeedID                         int64 `json:"feed_id"`
	Title, URL, Content, Published string
	Read, Starred                  bool
}
type server struct {
	native                     http.Handler
	password, auth, token, key string
}
type request struct {
	*server
	ctx context.Context
	url.Values
	feeds []feed
	byID  map[int64]feed
}

// Register mounts both protocols alongside the authenticated native API.
func Register(mux *http.ServeMux, native http.Handler, password string) {
	// Fever specifies MD5 of the literal username:password as its wire credential.
	s := &server{native, password, rand.Text(), rand.Text(), fmt.Sprintf("%x", md5.Sum([]byte("reader:"+password)))}
	for _, path := range []string{"/accounts/ClientLogin", prefix, "/fever", "/fever/{$}"} {
		mux.HandleFunc(path, s.handle)
	}
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if s.password == "" {
		http.Error(w, "disabled", 403)
		return
	}
	path := r.URL.Path
	if r.Method != "POST" && (r.Method != "GET" || !strings.HasPrefix(path, prefix)) {
		http.Error(w, "method", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		err = r.ParseMultipartForm(1 << 20)
	} else {
		err = r.ParseForm()
	}
	if err != nil {
		http.Error(w, "invalid form", 400)
		return
	}
	q := request{server: s, ctx: r.Context(), Values: r.Form}
	var result any
	var status int
	switch {
	case path == "/accounts/ClientLogin":
		if r.PostForm.Get("Email") != "reader" || !equal(r.PostForm.Get("Passwd"), s.password) {
			http.Error(w, "Error=BadAuthentication", 403)
			return
		}
		result = "SID=" + s.auth + "\nLSID=" + s.auth + "\nAuth=" + s.auth + "\n"
	case strings.HasPrefix(path, prefix):
		if !equal(r.Header.Get("Authorization"), "GoogleLogin auth="+s.auth) {
			http.Error(w, "Unauthorized", 401)
			return
		}
		result, status = q.google(strings.TrimPrefix(path, prefix), r.Method)
	default:
		if !equal(strings.ToLower(r.PostForm.Get("api_key")), s.key) {
			result = object{"api_version": 3, "auth": 0}
		} else {
			result, status = q.fever()
		}
	}
	if status != 0 {
		http.Error(w, http.StatusText(status), status)
		return
	}
	if str, ok := result.(string); ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, str)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// Only forward the context. Credentials and mutation headers belong to the internal request.
func (q *request) call(method, path string, in, out any) int {
	if q.ctx.Err() != nil {
		return 408
	}
	body, err := json.Marshal(in)
	if err != nil {
		return 500
	}
	if in == nil {
		body = nil
	}
	r, err := http.NewRequestWithContext(q.ctx, method, "/api/v1/"+path, bytes.NewReader(body))
	if err != nil {
		return 500
	}
	r.SetBasicAuth("reader", q.password)
	if method != "GET" {
		r.Header.Set("X-Reader", "1")
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	q.native.ServeHTTP(w, r)
	if w.Code >= 400 {
		return w.Code
	}
	if w.Code >= 300 || out != nil && json.Unmarshal(w.Body.Bytes(), out) != nil {
		return 502
	}
	return 0
}

func (q *request) load() int {
	if q.byID != nil {
		return 0
	}
	if status := q.call("GET", "feeds", nil, &q.feeds); status != 0 {
		return status
	}
	q.byID = make(map[int64]feed)
	for _, f := range q.feeds {
		q.byID[f.ID] = f
	}
	return 0
}

func dec(i int64) string { return strconv.FormatInt(i, 10) }

func number(s string) int64 {
	n, e := strconv.ParseUint(s, 10, 63)
	if e != nil {
		return -1
	}
	return int64(n)
}

func (q *request) param(key string, fallback int64) int64 {
	if !q.Has(key) {
		return fallback
	}
	return number(q.Get(key))
}

func unix(s string) int64 {
	t, e := time.Parse(time.RFC3339, s)
	if e != nil {
		return 0
	}
	return t.Unix()
}

func (a article) html() string { return strings.ReplaceAll(html.EscapeString(a.Content), "\n", "<br>") }

func (q *request) patch(id int64, data object) int {
	return q.call("PATCH", "articles/"+dec(id), data, nil)
}

// Keep descending ID order even if concurrent inserts shift native offsets.
func (q *request) scan(visit func(article) bool) int {
	var last int64
	for offset := 0; ; offset += 500 {
		var page []article
		if status := q.call("GET", "articles?limit=500&offset="+strconv.Itoa(offset), nil, &page); status != 0 {
			return status
		}
		for _, a := range page {
			if last != 0 && a.ID >= last {
				continue
			}
			last = a.ID
			if !visit(a) {
				return 0
			}
		}
		if len(page) < 500 {
			return 0
		}
	}
}

type filter func(article) bool

func (q *request) markRead(match filter) int {
	var status int
	err := q.scan(func(a article) bool {
		if !a.Read && match(a) {
			status = q.patch(a.ID, object{"read": true})
		}
		return status == 0
	})
	if err != 0 {
		return err
	}
	return status
}

// Ascending pages need the oldest matches, even when the native API returns newest first.
func (q *request) page(match filter, limit int, ascending, idsOnly bool, count *int) ([]article, bool, int) {
	rows := make([]article, 0, limit+1)
	seen := 0
	status := q.scan(func(a article) bool {
		if count != nil {
			*count++
		}
		if !match(a) {
			return true
		}
		if idsOnly {
			a.Content, a.Title, a.URL = "", "", ""
		}
		if len(rows) < cap(rows) {
			rows = append(rows, a)
		} else if ascending {
			rows[seen%len(rows)] = a
		}
		seen++
		return ascending || count != nil || seen <= limit
	})
	if ascending {
		slices.SortFunc(rows, func(a, b article) int { return cmp.Compare(a.ID, b.ID) })
	}
	return rows[:min(limit, len(rows))], seen > limit, status
}
