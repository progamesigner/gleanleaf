package engine

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/progamesigner/gleanleaf/internal/ai"
	"github.com/progamesigner/gleanleaf/internal/source"
)

type Article struct {
	ID        int64  `json:"id"`
	FeedID    int64  `json:"feed_id"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Content   string `json:"content"`
	Published string `json:"published"`
	Read      bool   `json:"read"`
	Starred   bool   `json:"starred"`
}

const articlesSQL = `SELECT a.id,a.feed_id,a.title,a.url,a.content,a.published,a.is_read,a.starred FROM articles a`

func scanArticle(row scanner) (Article, error) {
	var a Article
	err := row.Scan(&a.ID, &a.FeedID, &a.Title, &a.URL, &a.Content, &a.Published, &a.Read, &a.Starred)
	return a, err
}

func (s *Store) article(r *http.Request) (any, error) {
	id, err := key(r)
	if err != nil {
		return nil, err
	}
	return scanArticle(s.QueryRowContext(r.Context(), articlesSQL+" WHERE a.id=$1", id))
}

func (s *Store) articles(r *http.Request) (any, error) {
	q := r.URL.Query()
	limit, offset, err := page(r, "offset", 50)
	if err != nil {
		return nil, err
	}
	sqlText := articlesSQL + " JOIN feeds f ON f.id=a.feed_id WHERE TRUE"
	args := []any{}
	bind := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	if q.Has("before_id") {
		id, e := positive(q.Get("before_id"))
		if e != nil {
			return nil, e
		}
		sqlText += " AND a.id<" + bind(id)
	}
	if q.Has("feed") {
		id, e := positive(q.Get("feed"))
		if e != nil {
			return nil, e
		}
		sqlText += " AND a.feed_id=" + bind(id)
	}
	if q.Has("folder") {
		folder, e := folderPath(q.Get("folder"))
		if e != nil {
			return nil, e
		}
		param := bind(folder)
		sqlText += " AND (f.folder=" + param + " OR substr(f.folder,1,length(" + param + ")+1)=" + param + "||'/')"
	}
	for name, condition := range map[string]string{"starred": "a.starred", "unread": "NOT a.is_read"} {
		if q.Has(name) {
			switch q.Get(name) {
			case "1":
				sqlText += " AND " + condition
			case "0":
			default:
				return nil, bad
			}
		}
	}
	sqlText += " ORDER BY a.id DESC LIMIT " + bind(limit) + " OFFSET " + bind(offset)
	rows, err := s.QueryContext(r.Context(), sqlText, args...)
	return collect(rows, err, scanArticle)
}

type Flags struct {
	Read    *bool `json:"read"`
	Starred *bool `json:"starred"`
}

func (s *Store) editArticle(r *http.Request) (any, error) {
	id, err := key(r)
	if err != nil {
		return nil, err
	}
	del := r.Method == "DELETE"
	var f Flags
	if !del {
		if err = decode(r, &f); err != nil {
			return nil, err
		}
		if f.Read == nil && f.Starred == nil {
			return nil, bad
		}
	}
	err = s.write(r.Context(), func(tx *sql.Tx) error {
		var feed int64
		var row *sql.Row
		if del {
			row = tx.QueryRow(`DELETE FROM articles WHERE id=$1 AND feed_id IN
 (SELECT id FROM feeds WHERE kind='newsletter') RETURNING feed_id`, id)
		} else {
			row = tx.QueryRow(`UPDATE articles SET is_read=COALESCE($1,is_read),starred=COALESCE($2,starred)
 WHERE id=$3 RETURNING feed_id`, f.Read, f.Starred, id)
		}
		if e := row.Scan(&feed); e != nil {
			return e
		}
		if e := changed(tx, "article", id, del); e != nil {
			return e
		}
		if del || f.Read != nil {
			return changed(tx, "feed", feed, false)
		}
		return nil
	})
	return ID{id}, err
}

func storeArticle(tx *sql.Tx, feed int64, item source.Item, web bool) (int, error) {
	if web {
		var prev int64
		var uid string
		err := tx.QueryRow("SELECT id,uid FROM articles WHERE feed_id=$1 ORDER BY id DESC LIMIT 1", feed).Scan(&prev, &uid)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		if _, last, ok := strings.Cut(uid, ":"); ok && last == item.UID {
			return 0, nil
		}
		item.UID = strconv.FormatInt(prev, 10) + ":" + item.UID
	}
	var id int64
	err := tx.QueryRow(`INSERT INTO articles(feed_id,uid,title,url,content,published)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`,
		feed, item.UID, item.Title, item.URL, item.Content, item.Published).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return 1, changed(tx, "article", id, false)
}

type Newsletter struct {
	FeedID int64 `json:"feed_id"`
	Added  int   `json:"added"`
}

func (s *Store) newsletter(r *http.Request) (any, error) {
	raw, err := upload(r)
	if err != nil {
		return nil, err
	}
	item, err := source.ParseEmail(raw)
	if err != nil {
		return nil, problem{400, "無法解析電子報"}
	}
	var result Newsletter
	err = s.write(r.Context(), func(tx *sql.Tx) error {
		e := tx.QueryRow("SELECT id FROM feeds WHERE kind='newsletter'").Scan(&result.FeedID)
		if errors.Is(e, sql.ErrNoRows) {
			result.FeedID, e = addFeed(tx, Settings{Kind: "newsletter", Title: "電子報", Interval: 60})
		}
		if e != nil {
			return e
		}
		result.Added, e = storeArticle(tx, result.FeedID, item, false)
		if e != nil || result.Added == 0 {
			return e
		}
		return changed(tx, "feed", result.FeedID, false)
	})
	return result, err
}

type Question struct {
	ArticleID int64  `json:"article_id"`
	Question  string `json:"question"`
}

type Answer struct {
	Answer string `json:"answer"`
}

func (s *Store) ask(r *http.Request) (any, error) {
	var q Question
	if err := decode(r, &q); err != nil {
		return nil, err
	}
	if q.ArticleID <= 0 {
		return nil, bad
	}
	a, err := scanArticle(s.QueryRowContext(r.Context(), articlesSQL+" WHERE a.id=$1", q.ArticleID))
	if err != nil {
		return nil, err
	}
	answer, err := ai.Ask(r.Context(), a.Title, a.Content, q.Question)
	switch {
	case errors.Is(err, ai.ErrDisabled), errors.Is(err, ai.ErrConfig):
		return nil, problem{503, err.Error()}
	case errors.Is(err, ai.ErrQuestion):
		return nil, problem{400, err.Error()}
	case err != nil:
		return nil, problem{502, ai.ErrProvider.Error()}
	}
	return Answer{answer}, nil
}
