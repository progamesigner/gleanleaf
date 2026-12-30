package engine

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
	"github.com/mattn/go-sqlite3"
	"github.com/progamesigner/gleanleaf/internal/source"
)

type Settings struct {
	Title    string `json:"title"`
	URL      string `json:"url"`
	Kind     string `json:"kind"`
	Selector string `json:"selector"`
	Folder   string `json:"folder"`
	Interval int    `json:"interval"`
}

type Feed struct {
	ID int64 `json:"id"`
	Settings
	Checked string `json:"last_checked"`
	Success string `json:"last_success"`
	Error   string `json:"error"`
	Unread  int64  `json:"unread"`
}

type ID struct {
	ID int64 `json:"id"`
}

const feedsSQL = `SELECT id,title,url,kind,selector,folder,minutes,checked,success,failure,
(SELECT count(*) FROM articles WHERE feed_id=feeds.id AND NOT is_read) FROM feeds`

func scanFeed(row scanner) (Feed, error) {
	var f Feed
	err := row.Scan(&f.ID, &f.Title, &f.URL, &f.Kind, &f.Selector, &f.Folder, &f.Interval, &f.Checked, &f.Success, &f.Error, &f.Unread)
	return f, err
}

func (s *Store) feeds(r *http.Request) (any, error) {
	rows, err := s.QueryContext(r.Context(), feedsSQL+" ORDER BY folder,title,id")
	return collect(rows, err, scanFeed)
}

func clean(v string) bool {
	return utf8.RuneCountInString(v) <= 4096 && strings.IndexFunc(v, func(r rune) bool { return r < 32 || r == 0xfffe || r == 0xffff }) < 0
}

func folderPath(v string) (string, error) {
	if !clean(v) {
		return "", bad
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	parts := strings.Split(v, "/")
	if len(parts) > 64 {
		return "", bad
	}
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
		if parts[i] == "" {
			return "", bad
		}
	}
	return strings.Join(parts, "/"), nil
}

func defaults() Settings { return Settings{Kind: "rss", Interval: 60} }
func (f *Settings) validate() error {
	for _, p := range []*string{&f.Title, &f.URL, &f.Selector} {
		if !clean(*p) {
			return bad
		}
		*p = strings.TrimSpace(*p)
	}
	var err error
	if f.Folder, err = folderPath(f.Folder); err != nil {
		return err
	}
	if f.Interval < 5 || f.Interval > 525600 || f.Kind != "web" && f.Selector != "" {
		return bad
	}
	switch f.Kind {
	case "rss", "web":
		f.URL, err = source.ValidateURL(f.URL)
		if err != nil {
			return problem{400, "訂閱網址無效"}
		}
		if f.Title == "" {
			f.Title = f.URL
		}
	case "newsletter":
		if f.URL != "" {
			return bad
		}
		if f.Title == "" {
			f.Title = "電子報"
		}
	default:
		return bad
	}
	return nil
}

func addFeed(tx *sql.Tx, f Settings) (int64, error) {
	var id int64
	err := tx.QueryRow(`INSERT INTO feeds(title,url,kind,selector,folder,minutes)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`,
		f.Title, f.URL, f.Kind, f.Selector, f.Folder, f.Interval).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, duplicate
	}
	if err != nil {
		return 0, err
	}
	return id, changed(tx, "feed", id, false)
}

var duplicate = problem{409, "已訂閱這個來源"}

func (s *Store) editFeed(r *http.Request) (any, error) {
	var id int64
	var err error
	if r.Method != "POST" {
		if id, err = key(r); err != nil {
			return nil, err
		}
	}
	var patch jsonObject
	if r.Method != "DELETE" {
		patch, err = readObject(r)
		if err != nil {
			return nil, err
		}
	}
	err = s.write(r.Context(), func(tx *sql.Tx) error {
		if r.Method == "DELETE" {
			_, e := tx.Exec(`INSERT INTO changes(entity,target,deleted)
 SELECT 'article',id,TRUE FROM articles WHERE feed_id=$1`+upsertChange, id)
			if e != nil {
				return e
			}
			if e = tx.QueryRow("DELETE FROM feeds WHERE id=$1 RETURNING id", id).Scan(&id); e != nil {
				return e
			}
			return changed(tx, "feed", id, true)
		}
		old := Feed{Settings: defaults()}
		if id != 0 {
			old, err = scanFeed(tx.QueryRow(feedsSQL+" WHERE id=$1", id))
			if err != nil {
				return err
			}
		}
		f := old.Settings
		if err = patch.apply(&f); err != nil {
			return err
		}
		if err = f.validate(); err != nil {
			return err
		}
		if id == 0 {
			id, err = addFeed(tx, f)
			return err
		}
		if (old.Kind == "newsletter") != (f.Kind == "newsletter") {
			return bad
		}
		if old.URL != f.URL || old.Selector != f.Selector || old.Kind != f.Kind {
			if _, err = tx.Exec("DELETE FROM jobs WHERE feed_id=$1", id); err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE feeds SET checked='',success='',failure='',next_due=0 WHERE id=$1", id); err != nil {
				return err
			}
		} else if old.Interval != f.Interval {
			if _, err = tx.Exec("UPDATE feeds SET next_due=next_due+$1 WHERE id=$2", 60*(f.Interval-old.Interval), id); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE feeds SET title=$1,url=$2,kind=$3,selector=$4,folder=$5,minutes=$6 WHERE id=$7`,
			f.Title, f.URL, f.Kind, f.Selector, f.Folder, f.Interval, id)
		var pg *pq.Error
		var sqlite sqlite3.Error
		if errors.As(err, &pg) && pg.Code == "23505" || errors.As(err, &sqlite) && sqlite.ExtendedCode == sqlite3.ErrConstraintUnique {
			return duplicate
		}
		if err != nil {
			return err
		}
		return changed(tx, "feed", id, false)
	})
	return ID{id}, err
}
