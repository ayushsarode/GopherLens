package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayushsarode/gopherlens/internal/fix"
)

const testContent = "package demo\n\nvar x = 1\n"

// gmiBody wraps a model answer in the OpenAI-compatible chat completion
// response shape served by GMI Cloud.
func gmiBody(answer string) string {
	text, err := json.Marshal(answer)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":%s},"finish_reason":"stop"}]}`, text)
}

// newTestServer points a client at a fake GMI Cloud endpoint and verifies the
// request shape: key in the Authorization header (never the URL), model and
// JSON mode in the body, and the file content in the prompt.
func newTestServer(t *testing.T, body string, status int) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization header = %q, want Bearer test-key", got)
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if strings.Contains(r.URL.RawQuery, "test-key") {
			t.Error("API key leaked into the URL")
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decoding request: %v", err)
		} else {
			if req.Model != DefaultModel {
				t.Errorf("model = %q, want %q", req.Model, DefaultModel)
			}
			if len(req.Messages) != 1 || req.Messages[0].Role != "user" ||
				!strings.Contains(req.Messages[0].Content, "var x = 1") {
				t.Error("prompt does not include the file content")
			}
			if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_object" {
				t.Errorf("response format = %+v, want json_object", req.ResponseFormat)
			}
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return &Client{APIKey: "test-key", BaseURL: srv.URL + "/v1", RetryDelays: []time.Duration{0, 0}}
}

func testRequest(content string) FixRequest {
	return FixRequest{Rule: "demo", Message: "change x", File: "a.go", Line: 3, Column: 1, Content: []byte(content)}
}

func TestFixSuccess(t *testing.T) {
	answer := `{"edits":[{"oldText":"var x = 1","newText":"var x = 2"}],"explanation":"bump x"}`
	c := newTestServer(t, gmiBody(answer), http.StatusOK)
	fx, err := c.Fix(context.Background(), testRequest(testContent))
	if err != nil {
		t.Fatalf("Fix: %v", err)
	}
	if len(fx.Edits) != 1 {
		t.Fatalf("edits = %+v, want one", fx.Edits)
	}
	e := fx.Edits[0]
	start := strings.Index(testContent, "var x = 1")
	if e.Start != start || e.End != start+len("var x = 1") || e.OldText != "var x = 1" || e.NewText != "var x = 2" {
		t.Fatalf("edit = %+v, want the exact range of %q", e, "var x = 1")
	}
	if fx.FileHash != fix.Hash([]byte(testContent)) {
		t.Fatal("fix is not bound to the file content")
	}
	patched, err := fix.Apply([]byte(testContent), fx)
	if err != nil || !strings.Contains(string(patched), "var x = 2") {
		t.Fatalf("generated fix does not apply: %q, %v", patched, err)
	}
}

func TestFixFencedJSON(t *testing.T) {
	answer := "```json\n{\"edits\":[{\"oldText\":\"var x = 1\",\"newText\":\"var x = 2\"}]}\n```"
	c := newTestServer(t, gmiBody(answer), http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err != nil {
		t.Fatalf("fenced JSON rejected: %v", err)
	}
}

func TestFixAmbiguousSnippet(t *testing.T) {
	content := "package demo\n\nvar x = 1\nvar y = 1\n"
	answer := `{"edits":[{"oldText":" = 1","newText":" = 2"}]}`
	c := newTestServer(t, gmiBody(answer), http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(content)); err == nil || !strings.Contains(err.Error(), "2 times") {
		t.Fatalf("ambiguous snippet = %v, want a uniqueness error", err)
	}
}

func TestFixMissingSnippet(t *testing.T) {
	answer := `{"edits":[{"oldText":"not in the file","newText":"x"}]}`
	c := newTestServer(t, gmiBody(answer), http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "0 times") {
		t.Fatalf("missing snippet = %v, want a not-found error", err)
	}
}

func TestFixOverlappingEdits(t *testing.T) {
	answer := `{"edits":[{"oldText":"var x","newText":"var z"},{"oldText":"x = 1","newText":"z = 2"}]}`
	c := newTestServer(t, gmiBody(answer), http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("overlapping edits = %v, want an overlap error", err)
	}
}

func TestFixNoEdits(t *testing.T) {
	answer := `{"edits":[],"explanation":"needs a human design decision"}`
	c := newTestServer(t, gmiBody(answer), http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "needs a human design decision") {
		t.Fatalf("empty answer = %v, want the explanation", err)
	}
}

func TestFixAPIError(t *testing.T) {
	c := newTestServer(t, `{"error":{"message":"quota exceeded"}}`, http.StatusTooManyRequests)
	_, err := c.Fix(context.Background(), testRequest(testContent))
	if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("API error = %v, want the status and the API's message", err)
	}
	if strings.Contains(err.Error(), `{"error"`) {
		t.Fatalf("raw JSON leaked into the error: %v", err)
	}
}

func TestFixNoChoices(t *testing.T) {
	c := newTestServer(t, `{"choices":[]}`, http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "no choices") {
		t.Fatalf("empty completion = %v, want a no-choices error", err)
	}
}

func TestFixTruncated(t *testing.T) {
	body := `{"choices":[{"message":{"role":"assistant","content":"{\"edits\":[{\"oldText\":\"var x"},"finish_reason":"length"}]}`
	c := newTestServer(t, body, http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("truncated completion = %v, want a truncation error", err)
	}
}

func TestFixInvalidJSON(t *testing.T) {
	c := newTestServer(t, gmiBody("sorry, I cannot help with that"), http.StatusOK)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("prose answer = %v, want a JSON error", err)
	}
}

func TestFixGuards(t *testing.T) {
	if _, err := (&Client{}).Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "GMICLOUD_API_KEY") {
		t.Fatalf("missing key = %v", err)
	}
	c := &Client{APIKey: "k"}
	if _, err := c.Fix(context.Background(), testRequest("")); err == nil || !strings.Contains(err.Error(), "empty file") {
		t.Fatalf("empty file = %v", err)
	}
	big := strings.Repeat("a", maxFileSize+1)
	if _, err := c.Fix(context.Background(), testRequest(big)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized file = %v", err)
	}
}

// transientServer answers with the given statuses in order, then serves a
// valid completion, counting the attempts it received.
func transientServer(t *testing.T, statuses []int, answer string) (*Client, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		if n <= len(statuses) {
			w.WriteHeader(statuses[n-1])
			fmt.Fprintf(w, "error code: %d", statuses[n-1])
			return
		}
		fmt.Fprint(w, gmiBody(answer))
	}))
	t.Cleanup(srv.Close)
	c := &Client{APIKey: "k", BaseURL: srv.URL + "/v1", RetryDelays: []time.Duration{0, 0}}
	return c, &calls
}

func TestFixRetriesTransient(t *testing.T) {
	answer := `{"edits":[{"oldText":"var x = 1","newText":"var x = 2"}]}`
	c, calls := transientServer(t, []int{522, 522}, answer)
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err != nil {
		t.Fatalf("Fix after transient 522s: %v", err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
}

func TestFixRetriesExhausted(t *testing.T) {
	c, calls := transientServer(t, []int{522, 522, 522}, "")
	_, err := c.Fix(context.Background(), testRequest(testContent))
	if err == nil || !strings.Contains(err.Error(), "522") || !strings.Contains(err.Error(), "cold start") {
		t.Fatalf("persistent 522 = %v, want the status and a cold-start hint", err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
}

func TestFixPersistent503(t *testing.T) {
	body := `{"error":{"message":"routing: framework forward exhausted: no eligible worker after retries","type":"server_error","code":503}}`
	c := newTestServer(t, body, http.StatusServiceUnavailable)
	_, err := c.Fix(context.Background(), testRequest(testContent))
	if err == nil || !strings.Contains(err.Error(), "no eligible worker after retries") {
		t.Fatalf("persistent 503 = %v, want the API's message", err)
	}
	if strings.Contains(err.Error(), `{"error"`) {
		t.Fatalf("raw JSON leaked into the error: %v", err)
	}
	if !strings.Contains(err.Error(), "no worker available") || !strings.Contains(err.Error(), "-ai-model") {
		t.Fatalf("persistent 503 = %v, want an actionable hint", err)
	}
}

func TestFixAuthFailureNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":{"message":"routing: framework forward exhausted: Unauthorized","type":"server_error"}}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{APIKey: "k", BaseURL: srv.URL + "/v1", RetryDelays: []time.Duration{0, 0}}
	_, err := c.Fix(context.Background(), testRequest(testContent))
	if err == nil || !strings.Contains(err.Error(), "Unauthorized") || !strings.Contains(err.Error(), "GMICLOUD_API_KEY") {
		t.Fatalf("auth failure = %v, want the cause and a key hint", err)
	}
	if strings.Contains(err.Error(), "no worker available") {
		t.Fatalf("auth failure got the capacity hint: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1 (auth failures must not be retried)", got)
	}
}

func TestFix503WithoutWorkerCause(t *testing.T) {
	c := newTestServer(t, `{"error":{"message":"upstream connect error"}}`, http.StatusServiceUnavailable)
	_, err := c.Fix(context.Background(), testRequest(testContent))
	if err == nil || !strings.Contains(err.Error(), "upstream connect error") {
		t.Fatalf("503 = %v, want the API's message", err)
	}
	if strings.Contains(err.Error(), "no worker available") {
		t.Fatalf("503 without a worker cause got the capacity hint: %v", err)
	}
}

func TestFixNoRetryOnClientError(t *testing.T) {
	c, calls := transientServer(t, []int{400}, "")
	if _, err := c.Fix(context.Background(), testRequest(testContent)); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("client error = %v, want the status surfaced", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1 (4xx must not be retried)", got)
	}
}

func TestParseRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want time.Duration
	}{
		{"2", 2 * time.Second},
		{"0", 0},
		{"-1", 0},
		{"abc", 0},
		{"", 0},
		{"9999", 30 * time.Second},
	} {
		if got := parseRetryAfter(tc.in); got != tc.want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
