package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func mock(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	t.Setenv("GLEANLEAF_AI_ENABLED", "1")
	t.Setenv("GLEANLEAF_AI_ENDPOINT", s.URL+"/v1/chat/completions")
	t.Setenv("GLEANLEAF_AI_MODEL", "openai/example")
	t.Setenv("GLEANLEAF_AI_API_KEY", "")
}

func TestNoRequest(t *testing.T) {
	mock(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected outbound request") })
	for _, flag := range []string{"", "0", "true"} {
		t.Setenv("GLEANLEAF_AI_ENABLED", flag)
		if _, err := Ask(t.Context(), "", "", "question"); Enabled() || err != ErrDisabled {
			t.Fatal(flag, err)
		}
	}
	t.Setenv("GLEANLEAF_AI_ENABLED", "1")
	for _, q := range []string{" \n", strings.Repeat("a", 4097), "\xff"} {
		if _, err := Ask(t.Context(), "", "", q); err != ErrQuestion {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Ask(ctx, "", "", "question"); err != ErrProvider {
		t.Fatal(err)
	}
	t.Setenv("GLEANLEAF_AI_MODEL", " ")
	if _, err := Ask(t.Context(), "", "", "question"); Enabled() || err != ErrConfig {
		t.Fatal(err)
	}
}

func TestEndpoint(t *testing.T) {
	for _, raw := range []string{"", "http://example.org", "ftp://127.0.0.1", "https://user@host", "https://host?key=a", "https://host#secret", "https:///path"} {
		if validEndpoint(raw) {
			t.Error(raw)
		}
	}
	for _, raw := range []string{"http://[::1]:8080/v1/chat/completions", "https://example.org/v1/chat/completions"} {
		if !validEndpoint(raw) {
			t.Error(raw)
		}
	}
}

const success = `{"choices":[{"message":{"content":" 回答 "}}]}`

func TestAsk(t *testing.T) {
	var calls atomic.Int32
	title := strings.Repeat("頁", 341)
	content := strings.Repeat("文", 10922)
	question := strings.Repeat("?", 4096)
	mock(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.RequestURI() != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer mock" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected request")
		}
		var body struct {
			Model    string
			Messages []struct{ Role, Content string }
			Limit    int `json:"max_completion_tokens"`
		}
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if err := d.Decode(&body); err != nil || body.Model != "openai/example" || body.Limit != 1024 || len(body.Messages) != 2 {
			t.Error("invalid payload", err)
			return
		}
		m := body.Messages
		if m[0].Role != "system" || m[0].Content != instruction || m[1].Role != "user" {
			t.Error("invalid messages")
		}
		var data map[string]string
		if json.Unmarshal([]byte(m[1].Content), &data) != nil || len(data) != 3 || data["title"] != title || data["content"] != content || data["question"] != question {
			t.Error("invalid article data")
		}
		io.WriteString(w, success)
	})
	t.Setenv("GLEANLEAF_AI_API_KEY", "mock")
	if !Enabled() || calls.Load() != 0 {
		t.Fatal("status should be local")
	}
	answer, err := Ask(t.Context(), title+"頁", content+"文", question)
	if answer != "回答" || err != nil || calls.Load() != 1 {
		t.Fatal(answer, err, calls.Load())
	}
}

func TestRejectProviderResponses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"error", 429, "private details"},
		{"redirect", 307, ""},
		{"trailing", 200, success + "private details"},
		{"empty", 200, `{"choices":[]}`},
		{"blank", 200, `{"choices":[{"message":{"content":" "}}]}`},
		{"oversize", 200, success + strings.Repeat(" ", 256<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			mock(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Header.Get("Authorization") != "" {
					t.Error("unexpected credentials")
				}
				w.Header().Set("Location", "/other")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			answer, err := Ask(t.Context(), "title", "article", "question")
			if answer != "" || err != ErrProvider || calls.Load() != 1 {
				t.Fatal(answer, err, calls.Load())
			}
		})
	}
}
