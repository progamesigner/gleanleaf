package engine

import (
	"bytes"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/progamesigner/gleanleaf/internal/ai"
	"github.com/progamesigner/gleanleaf/internal/compat"
)

type problem struct {
	code    int
	message string
}

func (p problem) Error() string { return p.message }

var bad = problem{400, "請求格式有誤"}

type failure struct {
	Error string `json:"error"`
}

type Status struct {
	AI bool `json:"ai"`
}

type route struct {
	method, path  string
	status        int
	input, output any
	run           func(*http.Request) (any, error)
}

func (s *Store) routes() []route {
	return []route{
		{"GET", "/status", 200, nil, Status{}, func(*http.Request) (any, error) { return Status{ai.Enabled()}, nil }},
		{"GET", "/feeds", 200, nil, []Feed{}, s.feeds},
		{"POST", "/feeds", 201, Settings{}, ID{}, s.editFeed},
		{"PATCH", "/feeds/{id}", 200, Settings{}, ID{}, s.editFeed},
		{"DELETE", "/feeds/{id}", 200, nil, ID{}, s.editFeed},
		{"GET", "/articles", 200, nil, []Article{}, s.articles},
		{"GET", "/articles/{id}", 200, nil, Article{}, s.article},
		{"PATCH", "/articles/{id}", 200, Flags{}, ID{}, s.editArticle},
		{"DELETE", "/articles/{id}", 200, nil, ID{}, s.editArticle},
		{"POST", "/newsletter", 200, uploadBody{}, Newsletter{}, s.newsletter},
		{"POST", "/import", 200, uploadBody{}, Counts{}, s.importOPML},
		{"GET", "/export", 200, nil, []byte{}, s.exportOPML},
		{"POST", "/ask", 200, Question{}, Answer{}, s.ask},
		{"POST", "/refresh", 202, Refresh{}, Queued{}, s.refresh},
		{"GET", "/sync", 200, nil, Page{}, s.syncPage},
		{"GET", "/devices", 200, nil, []Device{}, s.devices},
		{"POST", "/devices", 201, DeviceName{}, Token{}, s.devices},
		{"DELETE", "/devices/{id}", 200, nil, ID{}, s.devices},
	}
}

type uploadBody struct{}

const prefix = "/api/v1"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	var p problem
	if errors.Is(err, sql.ErrNoRows) {
		p = problem{404, "找不到資料"}
	} else if !errors.As(err, &p) {
		p = problem{500, "無法處理請求"}
	}
	writeJSON(w, p.code, failure{p.message})
}

func (s *Store) Handler(password, origin string, spa http.Handler) http.Handler {
	mux := http.NewServeMux()
	native := http.NewServeMux()
	for _, rt := range s.routes() {
		native.HandleFunc(rt.method+" "+prefix+rt.path, func(w http.ResponseWriter, r *http.Request) {
			u, p, ok := r.BasicAuth()
			basic := ok && u == "reader" && password != "" && subtle.ConstantTimeCompare([]byte(p), []byte(password)) == 1
			if !basic {
				token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
				var id int64
				if !bearer || token == "" || s.QueryRowContext(r.Context(), "SELECT id FROM devices WHERE digest=$1", digest(token)).Scan(&id) != nil {
					w.Header().Set("WWW-Authenticate", `Basic realm="Gleanleaf", charset="UTF-8"`)
					fail(w, problem{401, "請先登入"})
					return
				}
				if strings.HasPrefix(rt.path, "/devices") {
					fail(w, problem{403, "請使用帳號密碼管理裝置"})
					return
				}
			}
			if rt.method != "GET" && r.Header.Get("X-Reader") != "1" {
				fail(w, problem{403, "請求未通過驗證"})
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
			v, err := rt.run(r)
			if err != nil {
				fail(w, err)
				return
			}
			if data, ok := v.([]byte); ok {
				w.Header().Set("Content-Type", "application/xml")
				w.Header().Set("Content-Disposition", `attachment; filename="gleanleaf.opml"`)
				io.WriteString(w, xml.Header)
				w.Write(data)
				return
			}
			writeJSON(w, rt.status, v)
		})
	}
	native.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, sql.ErrNoRows) })
	mux.Handle("/api/", native)
	compat.Register(mux, native, password)
	if spa != nil {
		mux.Handle("/", spa)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'none'")
		h.Add("Vary", "Origin")
		if o := r.Header.Get("Origin"); o != "" {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			if o != scheme+"://"+r.Host && o != origin {
				fail(w, problem{403, "不允許這個來源"})
				return
			}
			h.Set("Access-Control-Allow-Origin", o)
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Reader")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE")
			if r.Method == "OPTIONS" {
				w.WriteHeader(204)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func inputError(err error) error {
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return problem{413, "檔案太大"}
	}
	return bad
}

func decode(r *http.Request, dst any) error {
	data, err := readObject(r)
	if err != nil {
		return err
	}
	return data.apply(dst)
}

type jsonObject []byte

func readObject(r *http.Request) (jsonObject, error) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, inputError(err)
	}
	if len(bytes.TrimSpace(data)) == 0 && r.URL.Path == prefix+"/refresh" {
		return jsonObject("{}"), nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return nil, bad
	}
	for _, v := range fields {
		if string(v) == "null" {
			return nil, bad
		}
	}
	return data, nil
}

func (data jsonObject) apply(dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil {
		return bad
	}
	return nil
}

func positive(v string) (int64, error) {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 {
		return 0, bad
	}
	return n, nil
}

func key(r *http.Request) (int64, error) { return positive(r.PathValue("id")) }
func page(r *http.Request, name string, limit int) (int, int64, error) {
	q := r.URL.Query()
	var offset int64
	var err error
	if q.Has(name) {
		offset, err = strconv.ParseInt(q.Get(name), 10, 64)
		if err != nil || offset < 0 {
			return 0, 0, bad
		}
	}
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 500 {
			return 0, 0, bad
		}
	}
	return limit, offset, nil
}
