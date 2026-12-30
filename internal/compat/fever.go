package compat

import (
	"hash/fnv"
	"strings"
)

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Use a stable positive 31-bit group ID, independent of feed order.
func group(f feed) int64 {
	if f.Folder == "" {
		return 0
	}
	h := fnv.New32a()
	h.Write([]byte(f.Folder))
	return 1 + int64(h.Sum32()%2147483647)
}

func (q *request) fever() (any, int) {
	if status := q.load(); status != 0 {
		return nil, status
	}
	names := map[int64]string{}
	for _, f := range q.feeds {
		id := group(f)
		if previous, ok := names[id]; ok && previous != f.Folder {
			return nil, 409
		}
		names[id] = f.Folder
	}
	if q.Has("mark") {
		if status := q.feverMark(); status != 0 {
			return nil, status
		}
	}
	var latest int64
	for _, f := range q.feeds {
		latest = max(latest, unix(f.LastSuccess))
	}
	out := object{"api_version": 3, "auth": 1, "last_refreshed_on_time": latest}
	if q.Has("groups") || q.Has("feeds") {
		groups, feeds, links := []object{}, []object{}, []object{}
		members := map[int64][]string{}
		for _, f := range q.feeds {
			g := group(f)
			if g != 0 {
				if members[g] == nil {
					groups = append(groups, object{"id": g, "title": f.Folder})
				}
				members[g] = append(members[g], dec(f.ID))
			}
			feeds = append(feeds, object{"id": f.ID, "title": f.Title, "url": f.URL, "site_url": f.URL, "favicon_id": 0, "is_spark": 0, "last_updated_on_time": unix(f.LastSuccess)})
		}
		for id, keys := range members {
			links = append(links, object{"group_id": id, "feed_ids": strings.Join(keys, ",")})
		}
		out["feeds_groups"] = links
		if q.Has("groups") {
			out["groups"] = groups
		}
		if q.Has("feeds") {
			out["feeds"] = feeds
		}
	}
	if q.Has("favicons") {
		out["favicons"] = []object{}
	}
	if q.Has("links") {
		out["links"] = []object{}
	}
	unread, saved := q.Has("unread_item_ids"), q.Has("saved_item_ids")
	if unread || saved {
		var u, s []string
		status := q.scan(func(a article) bool {
			if unread && !a.Read {
				u = append(u, dec(a.ID))
			}
			if saved && a.Starred {
				s = append(s, dec(a.ID))
			}
			return true
		})
		if status != 0 {
			return nil, status
		}
		if unread {
			out["unread_item_ids"] = strings.Join(u, ",")
		}
		if saved {
			out["saved_item_ids"] = strings.Join(s, ",")
		}
	}
	if q.Has("items") {
		return out, q.feverItems(out)
	}
	return out, 0
}

func ids(raw string) (map[int64]bool, bool) {
	if raw == "" {
		return nil, true
	}
	set := map[int64]bool{}
	for _, s := range strings.Split(raw, ",") {
		id := number(s)
		if id <= 0 {
			return nil, false
		}
		set[id] = true
	}
	return set, true
}

func (q *request) feverItems(out object) int {
	maxID, since := q.param("max_id", 0), q.param("since_id", 0)
	if min(maxID, since) < 0 {
		return 400
	}
	with, ok := ids(q.Get("with_ids"))
	if !ok {
		return 400
	}
	feeds, ok := ids(q.Get("feed_ids"))
	if !ok && q.Get("feed_ids") != "0" {
		return 400
	}
	groups, ok := ids(q.Get("group_ids"))
	if !ok && q.Get("group_ids") != "0" {
		return 400
	}
	total := 0
	rows, _, status := q.page(func(a article) bool {
		return (maxID == 0 || a.ID < maxID) && a.ID > since && (with == nil || with[a.ID]) &&
			(feeds == nil || feeds[a.FeedID]) && (groups == nil || groups[group(q.byID[a.FeedID])])
	}, 50, q.Has("since_id") && maxID == 0, false, &total)
	if status != 0 {
		return status
	}
	items := []object{}
	for _, a := range rows {
		items = append(items, object{"id": a.ID, "feed_id": a.FeedID, "title": a.Title, "author": "", "url": a.URL,
			"html": a.html(), "is_saved": flag(a.Starred), "is_read": flag(a.Read), "created_on_time": unix(a.Published)})
	}
	out["items"], out["total_items"] = items, total
	return 0
}

func (q *request) feverMark() int {
	id := q.param("id", -1)
	kind, as := q.Get("mark"), q.Get("as")
	if kind == "item" {
		if id <= 0 {
			return 400
		}
		switch as {
		case "read", "unread":
			return q.patch(id, object{"read": as == "read"})
		case "saved", "unsaved":
			return q.patch(id, object{"starred": as == "saved"})
		}
		return 400
	}
	before := q.param("before", 0)
	if as != "read" || before < 0 || id < 0 || (kind != "feed" && kind != "group") || kind == "feed" && id == 0 {
		return 400
	}
	return q.markRead(func(a article) bool {
		if before != 0 && unix(a.Published) > before {
			return false
		}
		if kind == "feed" {
			return a.FeedID == id
		}
		return id == 0 || group(q.byID[a.FeedID]) == id
	})
}
