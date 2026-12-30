package engine

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/progamesigner/gleanleaf/internal/source"
)

type Refresh struct {
	FeedID *int64 `json:"feed_id"`
}
type Queued struct {
	Queued int64 `json:"queued"`
}

func (s *Store) refresh(r *http.Request) (any, error) {
	var f Refresh
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	if f.FeedID != nil && *f.FeedID <= 0 {
		return nil, bad
	}
	return s.enqueue(r.Context(), f.FeedID, false)
}
func (s *Store) enqueue(ctx context.Context, id *int64, scheduled bool) (Queued, error) {
	var result Queued
	err := s.write(ctx, func(tx *sql.Tx) error {
		query := "INSERT INTO jobs(feed_id,available) SELECT id,$1 FROM feeds WHERE kind<>'newsletter'"
		args := []any{time.Now().Unix()}
		if id != nil {
			var kind string
			if err := tx.QueryRow("SELECT kind FROM feeds WHERE id=$1", *id).Scan(&kind); err != nil {
				return err
			}
			if kind == "newsletter" {
				return bad
			}
			query += " AND id=$2"
			args = append(args, *id)
		} else if scheduled {
			query += " AND next_due<=$1"
		}
		query += " ON CONFLICT(feed_id) DO "
		if scheduled {
			query += "NOTHING"
		} else {
			query += `UPDATE SET attempts=0,
 available=CASE WHEN jobs.available < excluded.available THEN jobs.available ELSE excluded.available END
 WHERE jobs.lease=''`
		}
		res, err := tx.Exec(query, args...)
		if err != nil {
			return err
		}
		result.Queued, err = res.RowsAffected()
		return err
	})
	return result, err
}

type job struct {
	id                        int64
	lease                     string
	attempt                   int
	url, kind, selector, host string
}

const maxFetches = 5

type activeFeed struct {
	store *Store
	id    int64
}

var fetching = struct {
	sync.Mutex
	hosts map[string]activeFeed
}{hosts: make(map[string]activeFeed)}

func (s *Store) reserve(j job) bool {
	fetching.Lock()
	defer fetching.Unlock()
	if len(fetching.hosts) >= maxFetches {
		return false
	}
	key := activeFeed{s, j.id}
	if _, busy := fetching.hosts[j.host]; busy {
		return false
	}
	for _, active := range fetching.hosts {
		if active == key {
			return false
		}
	}
	fetching.hosts[j.host] = key
	return true
}

func (j job) release() {
	fetching.Lock()
	delete(fetching.hosts, j.host)
	fetching.Unlock()
}

func (s *Store) claim(ctx context.Context) (job, error) {
	return s.claimReady(ctx, false)
}

func (s *Store) claimReady(ctx context.Context, reserve bool) (job, error) {
	t := time.Now().Unix()
	rows, err := s.QueryContext(ctx, `SELECT feed_id,url FROM jobs JOIN feeds ON id=feed_id
 WHERE available<=$1 ORDER BY available,feed_id`, t)
	if err != nil {
		return job{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.id, &j.url); err != nil {
			return job{}, err
		}
		if reserve {
			if u, err := url.Parse(j.url); err == nil {
				j.host = strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
			}
			if !s.reserve(j) {
				continue
			}
		}
		// SQLite has one connection. Release the cursor before competing for the lease.
		rows.Close()
		j.lease = rand.Text()
		err = s.QueryRowContext(ctx, `UPDATE jobs SET lease=$1,available=$2,attempts=attempts+1
 WHERE feed_id=$3 AND available<=$4 AND EXISTS (SELECT 1 FROM feeds WHERE id=$3 AND url=$5)
 RETURNING attempts`, j.lease, t+120, j.id, t, j.url).Scan(&j.attempt)
		if err == nil {
			err = s.QueryRowContext(ctx, `SELECT kind,selector FROM feeds JOIN jobs ON id=feed_id
 WHERE id=$1 AND lease=$2`, j.id, j.lease).Scan(&j.kind, &j.selector)
		}
		if err != nil && reserve {
			j.release()
		}
		return j, err
	}
	if err := rows.Err(); err != nil {
		return job{}, err
	}
	return job{}, sql.ErrNoRows
}
func (s *Store) finish(ctx context.Context, j job, items []source.Item, fetchErr error) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var minutes int
		err := tx.QueryRow("SELECT minutes FROM feeds JOIN jobs ON id=feed_id WHERE id=$1 AND lease=$2", j.id, j.lease).Scan(&minutes)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		checked := now()
		next := time.Now().Unix() + int64(minutes)*60
		if fetchErr == nil {
			for i := len(items) - 1; i >= 0; i-- {
				if _, err = storeArticle(tx, j.id, items[i], j.kind == "web"); err != nil {
					return err
				}
			}
			_, err = tx.Exec("UPDATE feeds SET checked=$1,success=$1,failure='',next_due=$2 WHERE id=$3", checked, next, j.id)
		} else {
			_, err = tx.Exec("UPDATE feeds SET checked=$1,failure='無法更新來源',next_due=$2 WHERE id=$3", checked, next, j.id)
		}
		if err != nil {
			return err
		}
		if err = changed(tx, "feed", j.id, false); err != nil {
			return err
		}
		if fetchErr != nil && j.attempt < 3 {
			_, err = tx.Exec("UPDATE jobs SET lease='',available=$1 WHERE feed_id=$2", time.Now().Unix()+int64(30*j.attempt), j.id)
		} else {
			_, err = tx.Exec("DELETE FROM jobs WHERE feed_id=$1", j.id)
		}
		return err
	})
}
func (s *Store) Run(ctx context.Context, schedule bool) {
	if schedule {
		s.run(ctx, true, nil)
		return
	}
	s.work(ctx, source.Fetch)
}

type fetchFunc func(context.Context, string, string, string) ([]source.Item, error)

func (s *Store) work(ctx context.Context, fetch fetchFunc) {
	var workers sync.WaitGroup
	for range maxFetches {
		workers.Go(func() { s.run(ctx, false, fetch) })
	}
	workers.Wait()
}

func (s *Store) run(ctx context.Context, schedule bool, fetch fetchFunc) {
	for ctx.Err() == nil {
		var err error
		pause := time.Second
		if schedule {
			_, err = s.enqueue(ctx, nil, true)
			pause = time.Minute
		} else {
			var j job
			j, err = s.claimReady(ctx, true)
			if err == nil {
				req, cancel := context.WithTimeout(ctx, 60*time.Second)
				items, fetchErr := fetch(req, j.url, j.kind, j.selector)
				cancel()
				err = s.finish(ctx, j, items, fetchErr)
				j.release()
				if err == nil {
					continue
				}
			}
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
			log.Print("資料庫工作失敗，稍後重試")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}
