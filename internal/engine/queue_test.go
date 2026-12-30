package engine

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/progamesigner/gleanleaf/internal/source"
)

func queueStore(t *testing.T, urls []string) *Store {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	s := &Store{DB: db}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, raw := range urls {
		if _, err := s.Exec("INSERT INTO feeds(title,url,kind,selector,folder,minutes) VALUES('',$1,'rss','','',60)", raw); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.enqueue(ctx, nil, false); err != nil {
		t.Fatal(err)
	}

	return s
}

func TestQueueLeaseReclaim(t *testing.T) {
	s := queueStore(t, []string{"https://a.test/"})
	ctx := t.Context()
	old, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.claim(ctx); err != sql.ErrNoRows {
		t.Fatalf("live lease reclaimed: %v", err)
	}
	if _, err = s.Exec("UPDATE jobs SET available=0"); err != nil {
		t.Fatal(err)
	}
	current, err := s.claim(ctx)
	if err != nil || current.attempt != 2 || current.lease == old.lease {
		t.Fatalf("reclaim attempt %d: %v", current.attempt, err)
	}
	if err = s.finish(ctx, old, nil, nil); err != nil {
		t.Fatal(err)
	}
	var lease string
	if err = s.QueryRow("SELECT lease FROM jobs").Scan(&lease); err != nil || lease != current.lease {
		t.Fatalf("stale finish changed lease: %v", err)
	}
}

func TestQueueConcurrency(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	urls := []string{"https://a.test/1", "http://A.test:8080/2"}
	for i := 3; i <= 12; i++ {
		urls = append(urls, fmt.Sprintf("https://a.test/%d", i))
	}
	for _, host := range []string{"b", "c", "d", "e", "f"} {
		urls = append(urls, "https://"+host+".test/")
	}
	s := queueStore(t, urls)
	const delay = 100 * time.Millisecond
	ready := make(chan string)
	start := time.Now()
	release := make(map[string]chan struct{})
	for _, raw := range urls {
		release[raw] = make(chan struct{})
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.work(ctx, func(req context.Context, raw, kind, selector string) ([]source.Item, error) {
			select {
			case <-time.After(delay):
			case <-req.Done():
				return nil, req.Err()
			}
			select {
			case ready <- raw:
			case <-req.Done():
				return nil, req.Err()
			}
			select {
			case <-release[raw]:
				return nil, nil
			case <-req.Done():
				return nil, req.Err()
			}
		})
	}()
	defer func() { cancel(); <-done }()
	next := func() string {
		select {
		case raw := <-ready:
			return raw
		case <-ctx.Done():
			t.Fatal("timed out waiting for the next eligible host")
			return ""
		}
	}
	want := map[string]bool{urls[0]: true}
	for _, raw := range urls[12:16] {
		want[raw] = true
	}
	for range 5 {
		raw := next()
		if !want[raw] {
			t.Fatalf("unexpected concurrent fetch %s", raw)
		}
		delete(want, raw)
	}
	if q, err := s.enqueue(ctx, nil, false); err != nil || q.Queued != int64(len(urls)-5) {
		t.Fatal(q, err)
	}
	t.Logf("five %v fake fetch delays completed in %v (serial delay %v)", delay, time.Since(start), 5*delay)
	close(release[urls[12]])
	if raw := next(); raw != urls[16] {
		t.Fatalf("expected sixth host while a.test is busy, got %s", raw)
	}
	close(release[urls[0]])
	if raw := next(); raw != urls[1] {
		t.Fatalf("expected next a.test feed, got %s", raw)
	}
}

func TestQueueReadyOrder(t *testing.T) {
	for _, scheduled := range []bool{true, false} {
		t.Run(fmt.Sprintf("scheduled=%t", scheduled), func(t *testing.T) {
			ctx := t.Context()
			s := queueStore(t, nil)
			for i := 1; i <= 13; i++ {
				_, err := s.Exec("INSERT INTO feeds(title,url,kind,selector,folder,minutes) VALUES('',$1,'rss','','',5)", fmt.Sprintf("https://a.test/%d", i))
				check(t, err)
			}
			// A retry and an expired lease are already waiting when the next batch arrives.
			now := time.Now().Unix()
			_, err := s.Exec(`INSERT INTO jobs(feed_id,available,attempts,lease)
 VALUES(13,$1,1,''),(12,$2,1,'expired'),(11,$3,1,'')`, now-60, now-30, now+3600)
			check(t, err)
			_, err = s.enqueue(ctx, nil, scheduled)
			check(t, err)
			for _, id := range []int64{13, 12, 1} {
				j, err := s.claim(ctx)
				check(t, err)
				if j.id != id {
					t.Fatalf("claimed feed %d, want %d", j.id, id)
				}
			}
			var available int64
			var attempts int
			check(t, s.QueryRow("SELECT available,attempts FROM jobs WHERE feed_id=11").Scan(&available, &attempts))
			if scheduled && (available != now+3600 || attempts != 1) {
				t.Fatal("scheduler changed retry backoff")
			}
			if !scheduled && (available < now || available > time.Now().Unix() || attempts != 0) {
				t.Fatal("manual refresh did not reset retry backoff to enqueue time")
			}
		})
	}
}
