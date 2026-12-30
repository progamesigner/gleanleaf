package engine

import (
	"bytes"
	"database/sql"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type outline struct {
	Text     string     `xml:"text,attr"`
	Title    string     `xml:"title,attr,omitempty"`
	Kind     string     `xml:"type,attr,omitempty"`
	URL      *string    `xml:"xmlUrl,attr,omitempty"`
	Selector string     `xml:"selector,attr,omitempty"`
	Interval string     `xml:"interval,attr,omitempty"`
	Children []*outline `xml:"outline"`
}

type body struct {
	Children []*outline `xml:"outline"`
}
type document struct {
	XMLName xml.Name `xml:"opml"`
	Version string   `xml:"version,attr"`
	Title   string   `xml:"head>title"`
	Body    *body    `xml:"body"`
}

type Counts struct {
	Added      int `json:"added"`
	Duplicates int `json:"duplicates"`
	Failed     int `json:"failed"`
}

func upload(r *http.Request) ([]byte, error) {
	file, _, err := r.FormFile("file")
	if err != nil {
		return nil, inputError(err)
	}
	defer file.Close()
	return io.ReadAll(file)
}

func (s *Store) importOPML(r *http.Request) (any, error) {
	raw, err := upload(r)
	if err != nil {
		return nil, err
	}
	var d document
	if bytes.Contains(raw, []byte("<!DOCTYPE")) || xml.Unmarshal(raw, &d) != nil || d.Body == nil {
		return nil, bad
	}
	var c Counts
	err = s.write(r.Context(), func(tx *sql.Tx) error { return c.visit(tx, d.Body.Children, "") })
	return c, err
}

func (c *Counts) visit(tx *sql.Tx, nodes []*outline, folder string) error {
	for _, n := range nodes {
		f := defaults()
		f.Title = n.Title
		if f.Title == "" {
			f.Title = n.Text
		}
		kind := strings.ToLower(n.Kind)
		if n.URL == nil && kind != "web" && kind != "newsletter" && kind != "rss" && kind != "atom" {
			path, err := folderPath(folder + f.Title)
			if err != nil || path == "" || kind == "link" || kind == "include" {
				c.Failed++
				continue
			}
			if len(n.Children) == 0 {
				_, err = tx.Exec("INSERT INTO empty_folders(path) VALUES($1) ON CONFLICT DO NOTHING", path)
			} else {
				err = c.visit(tx, n.Children, path+"/")
			}
			if err != nil {
				return err
			}
			continue
		}
		f.Folder = strings.TrimSuffix(folder, "/")
		if kind == "web" || kind == "newsletter" {
			f.Kind = kind
		}
		if n.URL != nil {
			f.URL = *n.URL
		}
		f.Selector = n.Selector
		if n.Interval != "" {
			f.Interval, _ = strconv.Atoi(n.Interval)
		}
		if f.validate() != nil {
			c.Failed++
			continue
		}
		_, err := addFeed(tx, f)
		switch {
		case errors.Is(err, duplicate):
			c.Duplicates++
		case err != nil:
			return err
		default:
			c.Added++
		}
	}
	return nil
}

func (s *Store) exportOPML(r *http.Request) (any, error) {
	d := document{Version: "2.0", Title: "拾頁 Gleanleaf"}
	d.Body = &body{}
	folders := map[string]*[]*outline{"": &d.Body.Children}
	ensure := func(folder string) *[]*outline {
		path := ""
		children := folders[path]
		if folder != "" {
			for _, name := range strings.Split(folder, "/") {
				path += "/" + name
				if folders[path] == nil {
					n := &outline{Text: name}
					*children = append(*children, n)
					folders[path] = &n.Children
				}
				children = folders[path]
			}
		}
		return children
	}
	rows, err := s.QueryContext(r.Context(), "SELECT path FROM empty_folders ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err = rows.Scan(&path); err != nil {
			return nil, err
		}
		ensure(path)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	list, err := s.feeds(r)
	if err != nil {
		return nil, err
	}
	for _, f := range list.([]Feed) {
		parent := ensure(f.Folder)
		n := &outline{Text: f.Title, Kind: f.Kind, Selector: f.Selector, Interval: strconv.Itoa(f.Interval)}
		if f.URL != "" {
			n.URL = &f.URL
		}
		*parent = append(*parent, n)
	}
	return xml.Marshal(d)
}
