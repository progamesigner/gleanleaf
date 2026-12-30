package compat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	api = "/reader/api/0/"
	key = "d86e2552797d076a6178f7b038ad6b69"
)

type fixture struct {
	t           *testing.T
	mux         *http.ServeMux
	feeds       []feed
	articles    []article
	auth, token string
	calls       int
	fail        int
}

func setup(t *testing.T, n int) *fixture {
	f := &fixture{t: t, mux: http.NewServeMux(), feeds: []feed{
		{ID: 7, Title: "拾頁", URL: "https://example.org/rss", Folder: "台灣/科技", LastSuccess: "2024-01-01T00:00:00Z"},
		{ID: 8, Title: "Mail"},
	}}
	for i := n; i > 0; i-- {
		id := int64(i)
		f.articles = append(f.articles, article{ID: id, FeedID: 7 + id%2, Title: "測試", Content: "<script>&\n測試", Published: time.Unix(1700000000+id, 0).UTC().Format(time.RFC3339)})
	}
	Register(f.mux, http.HandlerFunc(f.native), "secret")
	return f
}

func (f *fixture) native(w http.ResponseWriter, r *http.Request) {
	f.calls++
	u, p, ok := r.BasicAuth()
	if !ok || u != "reader" || p != "secret" || r.Method != "GET" && r.Header.Get("X-Reader") != "1" {
		f.t.Fatal("bad internal credentials or header")
	}
	if f.fail != 0 {
		http.Error(w, "private failure", f.fail)
		return
	}
	enc := json.NewEncoder(w)
	path := r.URL.Path
	switch r.Method + " " + path {
	case "GET /api/v1/feeds":
		feeds := slices.Clone(f.feeds)
		for i, feed := range feeds {
			for _, a := range f.articles {
				if a.FeedID == feed.ID && !a.Read {
					feeds[i].Unread++
				}
			}
		}
		enc.Encode(feeds)
	case "GET /api/v1/articles":
		offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
		if err != nil || r.URL.Query().Get("limit") != "500" {
			f.t.Fatal("bad native pagination")
		}
		enc.Encode(f.articles[min(offset, len(f.articles)):min(offset+500, len(f.articles))])
	case "POST /api/v1/feeds":
		var data map[string]string
		if json.NewDecoder(r.Body).Decode(&data) != nil || data["kind"] != "rss" || data["url"] == "" {
			f.t.Fatal("bad subscription")
		}
		id := int64(7 + len(f.feeds))
		f.feeds = append(f.feeds, feed{ID: id, Title: data["title"], Folder: data["folder"], URL: data["url"]})
		enc.Encode(object{"id": id})
	default:
		for i, a := range f.articles {
			if path != "/api/v1/articles/"+dec(a.ID) {
				continue
			}
			if r.Method == "GET" {
				enc.Encode(a)
				return
			}
			var change map[string]bool
			if r.Method != "PATCH" || json.NewDecoder(r.Body).Decode(&change) != nil {
				f.t.Fatal("bad patch")
			}
			for k, v := range change {
				switch k {
				case "read":
					f.articles[i].Read = v
				case "starred":
					f.articles[i].Starred = v
				default:
					f.t.Fatal(k)
				}
			}
			w.WriteHeader(204)
			return
		}
		for i, feed := range f.feeds {
			if path != "/api/v1/feeds/"+dec(feed.ID) {
				continue
			}
			if r.Method == "DELETE" {
				f.feeds = slices.Delete(f.feeds, i, i+1)
				return
			}
			if r.Method != "PATCH" || json.NewDecoder(r.Body).Decode(&f.feeds[i]) != nil {
				f.t.Fatal("bad feed patch")
			}
			return
		}
		http.NotFound(w, r)
	}
}

func (f *fixture) do(path string, form url.Values, status int) string {
	f.t.Helper()
	method := "GET"
	if form != nil {
		method = "POST"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", f.auth)
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		f.t.Fatalf("%s got %d want %d: %.100s", path, w.Code, status, w.Body.String())
	}
	return w.Body.String()
}

func (f *fixture) get(path string, form url.Values) object {
	f.t.Helper()
	var v object
	if err := json.Unmarshal([]byte(f.do(path, form, 200)), &v); err != nil {
		f.t.Fatal(err)
	}
	return v
}

func (f *fixture) login() {
	raw := f.do("/accounts/ClientLogin", url.Values{"Email": {"reader"}, "Passwd": {"secret"}}, 200)
	_, auth, ok := strings.Cut(raw, "\nAuth=")
	if !ok || strings.Contains(raw, "secret") {
		f.t.Fatal("bad login response")
	}
	f.auth = "GoogleLogin auth=" + strings.TrimSpace(auth)
	f.token = f.do(api+"token", nil, 200)
}

func (f *fixture) write(path string, v url.Values) {
	f.t.Helper()
	v.Set("T", f.token)
	if f.do(api+path, v, 200) != "OK" {
		f.t.Fatal("expected OK")
	}
}

func (f *fixture) fever(path string) object {
	f.t.Helper()
	return f.get("/fever/?api&"+path, url.Values{"api_key": {key}})
}

func at(v object, k string, i int) object { return v[k].([]any)[i].(object) }

func TestCredentialsAndFailures(t *testing.T) {
	f := setup(t, 1)
	f.do("/accounts/ClientLogin", url.Values{"Email": {"reader"}, "Passwd": {"wrong"}}, 403)
	f.do(api+"token", nil, 401)
	for _, path := range []string{"/fever?api&items", "/fever/?api&api_key=" + key + "&mark=item&as=read&id=1"} {
		if v := f.get(path, url.Values{}); v["auth"] != float64(0) || len(v) != 2 {
			t.Fatal(v)
		}
	}
	f.login()
	f.do(api+"edit-tag", url.Values{"a": {read}, "i": {"1"}}, 403)
	f.do(api+"mark-all-as-read?s="+reading+"&T="+f.token, nil, 405)
	f.do(api+"edit-tag", url.Values{"T": {f.token}, "i": {"1", "bad"}, "a": {read}}, 400)
	f.do(api+"stream/items/ids?n=-1", nil, 400)
	f.do(api+"unknown", nil, 404)
	if f.calls != 0 {
		t.Fatal("unexpected native call")
	}
	f.fail = 409
	if strings.Contains(f.do(api+"edit-tag", url.Values{"T": {f.token}, "a": {read}, "i": {"1"}}, 409), "private") {
		t.Fatal("native error leaked")
	}
	f.fail = 503
	f.do("/fever", url.Values{"api_key": {key}}, 503)
}

func TestCrossProtocol(t *testing.T) {
	f := setup(t, 12)
	f.login()
	id := "tag:google.com,2005:reader/item/000000000000000c"
	f.write("edit-tag", url.Values{"i": {id, "11"}, "a": {read, starred}})
	v := f.fever("items&with_ids=11,12&unread_item_ids&saved_item_ids")
	if v["saved_item_ids"] != "12,11" || v["unread_item_ids"] != "10,9,8,7,6,5,4,3,2,1" || at(v, "items", 0)["is_saved"] != float64(1) {
		t.Fatal(v)
	}
	f.fever("mark=item&as=unread&id=12")
	f.fever("mark=item&as=unsaved&id=12")
	v = f.get(api+"stream/items/contents", url.Values{"i": {"12", "999", "11"}})
	a := at(v, "items", 0)
	if a["id"] != id || a["summary"].(object)["content"] != "&lt;script&gt;&amp;<br>測試" || a["origin"].(object)["streamId"] != "feed/7" || len(a["categories"].([]any)) != 2 || len(v["items"].([]any)) != 2 {
		t.Fatal(v)
	}
	f.fever("mark=item&as=saved&id=12")
	f.fever("mark=item&as=read&id=12")
	f.write("edit-tag", url.Values{"i": {"11"}, "r": {read, starred}})
	v = f.get(api+"stream/items/ids?s="+starred, nil)
	if len(v["itemRefs"].([]any)) != 1 || at(v, "itemRefs", 0)["id"] != "12" {
		t.Fatal(v)
	}
	v = f.get(api+"unread-count", nil)
	if at(v, "unreadcounts", 0)["count"] != float64(5) {
		t.Fatal(v)
	}
}

func TestPagination(t *testing.T) {
	f := setup(t, 1103)
	f.login()
	f.articles[0].Read = true
	v := f.get(api+"stream/contents/"+reading+"?xt="+read+"&n=2", nil)
	if v["continuation"] != "1101" {
		t.Fatal(v)
	}
	f.articles = append([]article{{ID: 1104, FeedID: 7}}, f.articles...)
	v = f.get(api+"stream/items/ids?s="+reading+"&n=700&c=1101", nil)
	if at(v, "itemRefs", 0)["id"] != "1100" || v["continuation"] != "401" {
		t.Fatal("wrong continuation")
	}
	v = f.get(api+"stream/items/ids?s=feed/7&r=o&n=3&c=4", nil)
	if at(v, "itemRefs", 0)["id"] != "6" || v["continuation"] != "10" {
		t.Fatal(v)
	}
	v = f.get(api+"stream/contents/"+url.PathEscape(label+"台灣/科技")+"?ot=1700000010&nt=1700000013", nil)
	if len(v["items"].([]any)) != 2 || v["continuation"] != nil {
		t.Fatal(v)
	}
	for path, want := range map[string]int{"items": 1104, "items&max_id=501": 500, "items&since_id=500": 501, "items&since_id=0": 1} {
		v = f.fever(path)
		if v["total_items"] != float64(1104) || len(v["items"].([]any)) != 50 || at(v, "items", 0)["id"] != float64(want) {
			t.Fatal(path)
		}
	}
}

func TestFoldersAndSubscriptions(t *testing.T) {
	f := setup(t, 10)
	f.login()
	v := f.fever("feeds&groups")
	gid := fmt.Sprintf("%.0f", at(v, "groups", 0)["id"])
	if at(v, "feeds_groups", 0)["feed_ids"] != "7" || at(v, "groups", 0)["title"] != "台灣/科技" {
		t.Fatal(v)
	}
	f.fever("mark=group&as=read&id=" + gid + "&before=1700000004")
	f.write("mark-all-as-read", url.Values{"s": {"feed/8"}, "ts": {"1700000005000000"}})
	if got := f.fever("unread_item_ids")["unread_item_ids"]; got != "10,9,8,7,6" {
		t.Fatal(got)
	}
	f.fever("mark=feed&as=read&id=7")
	if got := f.fever("unread_item_ids")["unread_item_ids"]; got != "9,7" {
		t.Fatal(got)
	}
	f.write("subscription/edit", url.Values{"ac": {"subscribe"}, "s": {"feed/https://example.org/new"}, "t": {"New"}, "a": {label + "News"}})
	v = f.get(api+"subscription/list", nil)
	if a := at(v, "subscriptions", 2); a["id"] != "feed/9" || at(a, "categories", 0)["label"] != "News" {
		t.Fatal(a)
	}
	f.write("subscription/edit", url.Values{"ac": {"edit"}, "s": {"feed/9"}, "t": {"Changed"}, "r": {label + "News"}, "a": {label + "Next"}})
	f.write("rename-tag", url.Values{"s": {label + "Next"}, "dest": {label + "新"}})
	if at(f.get(api+"tag/list", nil), "tags", 2)["id"] != label+"新" || f.feeds[2].Title != "Changed" {
		t.Fatal(f.feeds)
	}
	f.write("disable-tag", url.Values{"s": {label + "新"}})
	if f.feeds[2].Folder != "" {
		t.Fatal(f.feeds)
	}
	f.write("subscription/edit", url.Values{"ac": {"unsubscribe"}, "s": {"feed/9"}})
	if len(f.feeds) != 2 {
		t.Fatal(f.feeds)
	}
	v = f.get(api+"subscription/quickadd", url.Values{"T": {f.token}, "quickadd": {"https://example.org/quick"}})
	if v["streamId"] != "feed/9" {
		t.Fatal(v)
	}
}

func TestEveryPage(t *testing.T) {
	const n = 509
	f := setup(t, n)
	f.login()
	for _, asc := range []bool{false, true} {
		for _, google := range []bool{false, true} {
			cursor := "0"
			seen := 0
			for {
				var rows []any
				next := ""
				if google {
					order := "d"
					if asc {
						order = "o"
					}
					v := f.get(api+"stream/items/ids?n=47&r="+order+"&c="+cursor, nil)
					rows = v["itemRefs"].([]any)
					next, _ = v["continuation"].(string)
				} else {
					bound := "max_id"
					if asc {
						bound = "since_id"
					}
					rows = f.fever("items&" + bound + "=" + cursor)["items"].([]any)
					if len(rows) > 0 {
						next = fmt.Sprint(rows[len(rows)-1].(object)["id"])
					}
				}
				for _, row := range rows {
					want := n - seen
					if asc {
						want = seen + 1
					}
					got := fmt.Sprint(row.(object)["id"])
					if seen >= n || got != strconv.Itoa(want) {
						t.Fatalf("google=%t asc=%t got %s want %d", google, asc, got, want)
					}
					seen++
				}
				if next == "" {
					break
				}
				if len(rows) == 0 || cursor == next {
					t.Fatal("non-advancing page")
				}
				cursor = next
			}
			if seen != n {
				t.Fatalf("got %d want %d", seen, n)
			}
		}
	}
}

func TestEmptyAndMalformed(t *testing.T) {
	f := setup(t, 0)
	f.login()
	if v := f.fever("items&saved_item_ids&unread_item_ids"); v["saved_item_ids"] != "" || v["unread_item_ids"] != "" || len(v["items"].([]any)) != 0 {
		t.Fatal(v)
	}
	if v := f.get(api+"stream/items/ids", nil); len(v["itemRefs"].([]any)) != 0 || v["continuation"] != nil {
		t.Fatal(v)
	}
	for _, query := range []string{"items&with_ids=1,bad", "items&since_id=-1", "mark=group&as=read", "mark=item&id=1&as=other"} {
		f.do("/fever?api&"+query, url.Values{"api_key": {key}}, 400)
	}
	for _, path := range []string{"stream/items/ids?c=invalid", "stream/contents/unknown", "stream/items/ids?xt=invalid", "stream/items/contents?i=" + itemPrefix + "xyz"} {
		f.do(api+path, nil, 400)
	}
}

func TestNewsboatRead(t *testing.T) {
	f := setup(t, 1)
	f.login()
	for _, want := range []bool{true, false} {
		add, remove := "user/-/state/com.google/read", "user/-/state/com.google/kept-unread"
		if !want {
			add, remove = remove, add
		}
		f.write("edit-tag", url.Values{"ac": {"edit"}, "i": {"tag:google.com,2005:reader/item/0000000000000001"}, "a": {add}, "r": {remove}})
		if f.articles[0].Read != want {
			t.Fatalf("read = %v want %v", f.articles[0].Read, want)
		}
	}
}
