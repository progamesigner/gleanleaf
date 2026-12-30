package compat

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	prefix     = "/reader/api/0/"
	label      = "user/-/label/"
	state      = "user/-/state/com.google/"
	reading    = state + "reading-list"
	read       = state + "read"
	starred    = state + "starred"
	itemPrefix = "tag:google.com,2005:reader/item/"
)

func stream(s string) string {
	if rest, ok := strings.CutPrefix(s, "user/1/"); ok {
		return "user/-/" + rest
	}
	return s
}

func feedKey(id int64) string { return "feed/" + dec(id) }

func itemID(s string) int64 {
	if !strings.HasPrefix(s, itemPrefix) {
		return number(s)
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(s, itemPrefix), 16, 63)
	if err != nil {
		return -1
	}
	return int64(n)
}

func (q *request) google(path, method string) (any, int) {
	switch path {
	case "token":
		return q.token, 0
	case "user-info":
		return object{"userId": "1", "userName": "reader", "userProfileId": "1", "userEmail": "reader"}, 0
	case "subscription/list", "tag/list", "unread-count":
		return q.catalog(path)
	case "stream/items/contents":
		return q.contents()
	case "stream/items/ids", "stream/contents":
		return q.list(path, q.Get("s"))
	case "edit-tag", "mark-all-as-read", "subscription/edit", "subscription/quickadd", "rename-tag", "disable-tag":
		if method != "POST" {
			return nil, 405
		}
		if !equal(q.Get("T"), q.token) {
			return nil, 403
		}
		switch path {
		case "edit-tag":
			return "OK", q.editTag()
		case "mark-all-as-read":
			ts := q.param("ts", 0)
			if ts < 0 || q.Get("s") == "" {
				return nil, 400
			}
			if status := q.load(); status != 0 {
				return nil, status
			}
			match := q.match(q.Get("s"))
			if match == nil {
				return nil, 400
			}
			return "OK", q.markRead(func(a article) bool { return match(a) && (ts == 0 || unix(a.Published) <= ts/1e6) })
		case "rename-tag", "disable-tag":
			return "OK", q.folder(path)
		default:
			return q.subscription(path)
		}
	}
	if s, ok := strings.CutPrefix(path, "stream/contents/"); ok {
		return q.list("stream/contents", s)
	}
	return nil, 404
}

func (q *request) catalog(path string) (any, int) {
	if status := q.load(); status != 0 {
		return nil, status
	}
	tags := []object{{"id": starred}}
	subs := []object{}
	counts := []object{}
	totals := map[string]int64{reading: 0}
	updated := map[string]int64{}
	count := func(id string, n, t int64) object {
		return object{"id": id, "count": n, "newestItemTimestampUsec": dec(t)}
	}
	for _, f := range q.feeds {
		categories := []object{}
		stamp := unix(f.LastSuccess) * 1e6
		if f.Folder != "" {
			id := label + f.Folder
			categories = append(categories, object{"id": id, "label": f.Folder})
			if _, ok := totals[id]; !ok {
				tags = append(tags, object{"id": id, "type": "folder"})
			}
			totals[id] += f.Unread
			updated[id] = max(updated[id], stamp)
		}
		totals[reading] += f.Unread
		updated[reading] = max(updated[reading], stamp)
		counts = append(counts, count(feedKey(f.ID), f.Unread, stamp))
		subs = append(subs, object{"id": feedKey(f.ID), "title": f.Title, "categories": categories, "url": f.URL, "htmlUrl": f.URL, "firstitemmsec": "0"})
	}
	switch path {
	case "subscription/list":
		return object{"subscriptions": subs}, 0
	case "tag/list":
		return object{"tags": tags}, 0
	}
	for id, n := range totals {
		counts = append(counts, count(id, n, updated[id]))
	}
	return object{"max": 1000000, "unreadcounts": counts}, 0
}

func (q *request) match(raw string) filter {
	s := stream(raw)
	switch s {
	case reading:
		return func(article) bool { return true }
	case read:
		return func(a article) bool { return a.Read }
	case state + "unread":
		return func(a article) bool { return !a.Read }
	case starred:
		return func(a article) bool { return a.Starred }
	}
	if name, ok := strings.CutPrefix(s, label); ok && name != "" {
		return func(a article) bool { return q.byID[a.FeedID].Folder == name }
	}
	if id, ok := strings.CutPrefix(s, "feed/"); ok && number(id) > 0 {
		n := number(id)
		return func(a article) bool { return a.FeedID == n }
	}
	return nil
}

func (q *request) list(path, s string) (any, int) {
	if s == "" {
		s = reading
	}
	ids := path == "stream/items/ids"
	limit := q.param("n", 20)
	if ids {
		limit = min(limit, 10000)
	} else {
		limit = min(limit, 500)
	}
	c, ot, nt := q.param("c", 0), q.param("ot", 0), q.param("nt", 0)
	if limit <= 0 || min(c, ot, nt) < 0 {
		return nil, 400
	}
	if status := q.load(); status != 0 {
		return nil, status
	}
	include := q.match(s)
	if include == nil {
		return nil, 400
	}
	var exclude []filter
	for _, x := range q.Values["xt"] {
		m := q.match(x)
		if m == nil {
			return nil, 400
		}
		exclude = append(exclude, m)
	}
	asc := q.Get("r") == "o"
	rows, more, status := q.page(func(a article) bool {
		if c != 0 && (asc && a.ID <= c || !asc && a.ID >= c) || !include(a) {
			return false
		}
		for _, skip := range exclude {
			if skip(a) {
				return false
			}
		}
		t := unix(a.Published)
		return (ot == 0 || t >= ot) && (nt == 0 || t <= nt)
	}, int(limit), asc, ids, nil)
	if status != 0 {
		return nil, status
	}
	out := q.items(s, rows, ids)
	if more {
		out["continuation"] = dec(rows[len(rows)-1].ID)
	}
	return out, 0
}

func (q *request) contents() (any, int) {
	keys := q.Values["i"]
	if len(keys) == 0 || len(keys) > 500 {
		return nil, 400
	}
	if status := q.load(); status != 0 {
		return nil, status
	}
	rows := []article{}
	for _, key := range keys {
		id := itemID(key)
		if id <= 0 {
			return nil, 400
		}
		var a article
		status := q.call("GET", "articles/"+dec(id), nil, &a)
		if status == 404 {
			continue
		}
		if status != 0 {
			return nil, status
		}
		rows = append(rows, a)
	}
	return q.items(reading, rows, false), 0
}

func (q *request) items(s string, rows []article, ids bool) object {
	items := make([]object, 0, len(rows))
	for _, a := range rows {
		f := q.byID[a.FeedID]
		origin := feedKey(a.FeedID)
		stamp := unix(a.Published)
		if ids {
			items = append(items, object{"id": dec(a.ID), "timestampUsec": dec(stamp * 1e6), "directStreamIds": []string{origin}})
			continue
		}
		cats := []string{reading}
		if f.Folder != "" {
			cats = append(cats, label+f.Folder)
		}
		if a.Read {
			cats = append(cats, read)
		}
		if a.Starred {
			cats = append(cats, starred)
		}
		links := []object{{"href": a.URL, "type": "text/html"}}
		items = append(items, object{
			"id": fmt.Sprintf("%s%016x", itemPrefix, a.ID), "title": a.Title, "author": "",
			"published": stamp, "updated": stamp, "crawlTimeMsec": dec(stamp * 1000), "timestampUsec": dec(stamp * 1e6),
			"alternate": links, "canonical": links, "categories": cats, "summary": object{"content": a.html(), "direction": "ltr"},
			"origin": object{"streamId": origin, "title": f.Title, "htmlUrl": f.URL},
		})
	}
	if ids {
		return object{"itemRefs": items}
	}
	return object{"id": s, "title": "Gleanleaf 拾頁", "direction": "ltr", "updated": time.Now().Unix(), "items": items}
}

func (q *request) editTag() int {
	data := object{}
	for _, op := range []string{"a", "r"} {
		for _, raw := range q.Values[op] {
			switch stream(raw) {
			case read:
				data["read"] = op == "a"
			case starred:
				data["starred"] = op == "a"
			case state + "tracking-kept-unread", state + "kept-unread":
				if op == "a" {
					data["read"] = false
				}
			default:
				return 400
			}
		}
	}
	keys := q.Values["i"]
	if len(data) == 0 || len(keys) == 0 || len(keys) > 10000 {
		return 400
	}
	for _, key := range keys {
		if itemID(key) <= 0 {
			return 400
		}
	}
	for _, key := range keys {
		if status := q.patch(itemID(key), data); status != 0 {
			return status
		}
	}
	return 0
}

func folderName(s string) string { return strings.TrimPrefix(stream(s), label) }

func (q *request) folder(path string) int {
	old := folderName(q.Get("s"))
	name := ""
	if path == "rename-tag" {
		name = folderName(q.Get("dest"))
		if name == "" {
			return 400
		}
	}
	if old == "" {
		return 400
	}
	if status := q.load(); status != 0 {
		return status
	}
	for _, f := range q.feeds {
		if f.Folder == old {
			if status := q.call("PATCH", "feeds/"+dec(f.ID), object{"folder": name}, nil); status != 0 {
				return status
			}
		}
	}
	return 0
}

func (q *request) subscription(path string) (any, int) {
	s, action := q.Get("s"), q.Get("ac")
	quick := path == "subscription/quickadd"
	if quick {
		s, action = q.Get("quickadd"), "subscribe"
	}
	if len(q.Values["a"]) > 1 || len(q.Values["r"]) > 1 {
		return nil, 400
	}
	data := object{}
	if q.Has("t") {
		data["title"] = q.Get("t")
	}
	if q.Has("a") {
		data["folder"] = folderName(q.Get("a"))
	}
	if action == "subscribe" {
		address := strings.TrimPrefix(s, "feed/")
		if address == "" {
			return nil, 400
		}
		data["kind"] = "rss"
		data["url"] = address
		var created struct{ ID int64 }
		if status := q.call("POST", "feeds", data, &created); status != 0 {
			return nil, status
		}
		if quick {
			return object{"query": s, "numResults": 1, "streamId": feedKey(created.ID)}, 0
		}
		return "OK", 0
	}
	id := number(strings.TrimPrefix(s, "feed/"))
	if id <= 0 {
		return nil, 400
	}
	endpoint := "feeds/" + dec(id)
	switch action {
	case "unsubscribe":
		return "OK", q.call("DELETE", endpoint, nil, nil)
	case "edit":
		if q.Has("r") && !q.Has("a") {
			if status := q.load(); status != 0 {
				return nil, status
			}
			if q.byID[id].Folder == folderName(q.Get("r")) {
				data["folder"] = ""
			}
		}
		if len(data) == 0 {
			return nil, 400
		}
		return "OK", q.call("PATCH", endpoint, data, nil)
	}
	return nil, 400
}
