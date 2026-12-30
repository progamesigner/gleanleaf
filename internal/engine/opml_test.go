package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOPMLLongTitlesRoundTrip(t *testing.T) {
	const feeds = 500
	title := strings.Repeat("頁", 3600)
	var input bytes.Buffer
	input.WriteString(`<opml><body>`)
	for i := range feeds {
		fmt.Fprintf(&input, `<outline text="%s" xmlUrl="https://a.test/%d"/>`, title, i)
	}
	input.WriteString(`</body></opml>`)

	restore := func(data []byte) *Store {
		t.Helper()
		s := queueStore(t, nil)
		var buf bytes.Buffer
		m := multipart.NewWriter(&buf)
		part, err := m.CreateFormFile("file", "feeds.opml")
		check(t, err)
		_, err = part.Write(data)
		check(t, err)
		check(t, m.Close())
		r := httptest.NewRequest("POST", prefix+"/import", &buf)
		r.SetBasicAuth("reader", "test")
		r.Header.Set("X-Reader", "1")
		r.Header.Set("Content-Type", m.FormDataContentType())
		w := httptest.NewRecorder()
		s.Handler("test", "", nil).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("import %d bytes: %d %s", len(data), w.Code, w.Body)
		}
		var counts Counts
		check(t, json.Unmarshal(w.Body.Bytes(), &counts))
		if counts != (Counts{Added: feeds}) {
			t.Fatal(counts)
		}
		return s
	}
	s := restore(input.Bytes())
	exported, err := s.exportOPML(httptest.NewRequest("GET", prefix+"/export", nil))
	check(t, err)
	restored := restore(exported.([]byte))
	var count int
	check(t, restored.QueryRow("SELECT COUNT(*) FROM feeds WHERE title=$1", title).Scan(&count))
	if count != feeds {
		t.Fatalf("preserved %d of %d titles", count, feeds)
	}
}
