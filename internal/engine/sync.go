package engine

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"strings"
)

type Change struct {
	Entity  string `json:"entity"`
	ID      int64  `json:"id"`
	Deleted bool   `json:"deleted"`
	Value   any    `json:"value,omitempty"`
}

type Page struct {
	Cursor  int64    `json:"cursor"`
	More    bool     `json:"more"`
	Changes []Change `json:"changes"`
}

func (s *Store) syncPage(r *http.Request) (any, error) {
	limit, cursor, err := page(r, "cursor", 500)
	if err != nil {
		return nil, err
	}
	tx, err := s.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	p := Page{Cursor: cursor, Changes: []Change{}}
	rows, err := tx.Query("SELECT seq,entity,target,deleted FROM changes WHERE seq>$1 ORDER BY seq LIMIT $2", cursor, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(p.Changes) == limit {
			p.More = true
			break
		}
		var c Change
		if err = rows.Scan(&p.Cursor, &c.Entity, &c.ID, &c.Deleted); err != nil {
			return nil, err
		}
		p.Changes = append(p.Changes, c)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range p.Changes {
		c := &p.Changes[i]
		if c.Deleted {
			continue
		}
		if c.Entity == "article" {
			c.Value, err = scanArticle(tx.QueryRow(articlesSQL+" WHERE a.id=$1", c.ID))
		} else {
			c.Value, err = scanFeed(tx.QueryRow(feedsSQL+" WHERE id=$1", c.ID))
		}
		if err != nil {
			return nil, err
		}
	}
	return p, tx.Commit()
}

type Device struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Created string `json:"created"`
}

type DeviceName struct {
	Name string `json:"name"`
}

type Token struct {
	ID    int64  `json:"id"`
	Token string `json:"token"`
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Store) devices(r *http.Request) (any, error) {
	ctx := r.Context()
	switch r.Method {
	case "POST":
		var d DeviceName
		if err := decode(r, &d); err != nil {
			return nil, err
		}
		d.Name = strings.TrimSpace(d.Name)
		if !clean(d.Name) || d.Name == "" {
			return nil, bad
		}
		t := Token{Token: rand.Text()}
		err := s.QueryRowContext(ctx, "INSERT INTO devices(name,digest,created) VALUES($1,$2,$3) RETURNING id", d.Name, digest(t.Token), now()).Scan(&t.ID)
		return t, err
	case "DELETE":
		id, err := key(r)
		if err != nil {
			return nil, err
		}
		err = s.QueryRowContext(ctx, "DELETE FROM devices WHERE id=$1 RETURNING id", id).Scan(&id)
		return ID{id}, err
	default:
		rows, err := s.QueryContext(ctx, "SELECT id,name,created FROM devices ORDER BY id")
		return collect(rows, err, func(row scanner) (Device, error) {
			var d Device
			err := row.Scan(&d.ID, &d.Name, &d.Created)
			return d, err
		})
	}
}
