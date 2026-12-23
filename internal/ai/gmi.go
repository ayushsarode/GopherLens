// Package ai generates candidate fixes with the GMI Cloud inference API. It
// is an opt-in assistant for rules without deterministic patches: the model
// only proposes text edits, which are verified against the file content
// exactly like engine-produced fixes and shown as a diff before the user
// confirms them.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/fix"
)

// DefaultModel is the GMI Cloud model used when none is configured: a
// code-capable model whose serverless endpoint answers reliably. Model
// availability varies; -ai-model selects any other chat model from the catalog.
const DefaultModel = "deepseek-ai/deepseek-v4.1-flash-1214"

// defaultBaseURL is GMI Cloud's OpenAI-compatible inference endpoint.
const defaultBaseURL = "https://api.gmi-serving.com/v1"

// maxFileSize caps what is sent to the API: whole files only, and only small
// ones, so requests stay cheap and the model sees complete context.
const maxFileSize = 100_000

// defaultRetryDelays are the waits between attempts when the API answers
// with a transient failure: four attempts total, spaced so a serverless
// cold start has time to finish while staying inside the request deadline.
var defaultRetryDelays = []time.Duration{3 * time.Second, 10 * time.Second, 20 * time.Second}

// Client talks to GMI Cloud's chat completions endpoint. The API key travels
// in the Authorization header, never in the URL, so it cannot leak into logs
// or error text.
type Client struct {
	APIKey      string
	Model       string
	BaseURL     string // overridden in tests
	HTTP        *http.Client
	RetryDelays []time.Duration // waits between attempts; nil uses defaultRetryDelays
}

// FixRequest describes one finding and the current content of its file.
type FixRequest struct {
	Rule       string
	Message    string
	Suggestion string
	File       string
	Line       int
	Column     int
	Content    []byte
}

type aiEdit struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

type aiAnswer struct {
	Edits       []aiEdit `json:"edits"`
	Explanation string   `json:"explanation"`
}

// Fix asks the model for a minimal patch and turns it into a content-bound
// diag.Fix. Every proposed snippet must occur exactly once in the file and
// the edits must not overlap, so the result obeys the same invariants as a
// deterministic fix and can reuse fix.Apply unchanged.
func (c *Client) Fix(ctx context.Context, req FixRequest) (*diag.Fix, error) {
	if c.APIKey == "" {
		return nil, errors.New("missing API key (set GMI_API_KEY)")
	}
	if len(req.Content) == 0 {
		return nil, errors.New("empty file")
	}
	if len(req.Content) > maxFileSize {
		return nil, fmt.Errorf("file too large for an AI fix (%d bytes, limit %d)", len(req.Content), maxFileSize)
	}
	text, err := c.generate(ctx, buildPrompt(req))
	if err != nil {
		return nil, err
	}
	var answer aiAnswer
	if err := json.Unmarshal([]byte(stripFences(text)), &answer); err != nil {
		return nil, fmt.Errorf("model response is not valid JSON: %w", err)
	}
	if len(answer.Edits) == 0 {
		if answer.Explanation != "" {
			return nil, fmt.Errorf("model proposed no fix: %s", answer.Explanation)
		}
		return nil, errors.New("model proposed no fix")
	}
	content := string(req.Content)
	edits := make([]diag.Edit, 0, len(answer.Edits))
	for _, e := range answer.Edits {
		if e.OldText == "" {
			return nil, errors.New("model edit has empty oldText")
		}
		if n := strings.Count(content, e.OldText); n != 1 {
			return nil, fmt.Errorf("model snippet occurs %d times in the file (need exactly 1): %q", n, snippet(e.OldText))
		}
		start := strings.Index(content, e.OldText)
		edits = append(edits, diag.Edit{
			Start:   start,
			End:     start + len(e.OldText),
			OldText: e.OldText,
			NewText: e.NewText,
		})
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].Start < edits[j].Start })
	for i := 1; i < len(edits); i++ {
		if edits[i].Start < edits[i-1].End {
			return nil, errors.New("model edits overlap")
		}
	}
	return &diag.Fix{Edits: edits, FileHash: fix.Hash(req.Content)}, nil
}

func (c *Client) generate(ctx context.Context, prompt string) (string, error) {
	model := c.Model
	if model == "" {
		model = DefaultModel
	}
	base := c.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 90 * time.Second}
	}
	body, err := json.Marshal(chatRequest{
		Model:          model,
		Messages:       []chatMessage{{Role: "user", Content: prompt}},
		Temperature:    0,
		MaxTokens:      4096,
		ResponseFormat: &responseFormat{Type: "json_object"},
	})
	if err != nil {
		return "", err
	}
	url := base + "/chat/completions"
	delays := c.RetryDelays
	if delays == nil {
		delays = defaultRetryDelays
	}
	var lastErr error
	for attempt := 0; attempt <= len(delays); attempt++ {
		if attempt > 0 {
			wait := delays[attempt-1]
			if re, ok := lastErr.(*retryableError); ok && re.retryAfter > wait {
				wait = re.retryAfter
			}
			select {
			case <-ctx.Done():
				return "", fmt.Errorf("gmi request: %w", ctx.Err())
			case <-time.After(wait):
			}
		}
		text, err := c.requestOnce(ctx, httpClient, url, body)
		if err == nil {
			return text, nil
		}
		lastErr = err
		if _, ok := err.(*retryableError); !ok || ctx.Err() != nil {
			break
		}
	}
	if re, ok := lastErr.(*retryableError); ok {
		switch {
		case re.code >= 520 && re.code <= 524:
			return "", fmt.Errorf("%w (GMI's edge timed out reaching the model — often a serverless cold start; try again or use a different -ai-model)", lastErr)
		case re.code == http.StatusServiceUnavailable &&
			(strings.Contains(re.Error(), "no eligible worker") || strings.Contains(re.Error(), "no worker")):
			return "", fmt.Errorf("%w (GMI has no worker available for this model — it may be scaled to zero or busy; try again in a minute or use a different -ai-model)", lastErr)
		}
	}
	return "", lastErr
}

// retryableError marks a failure worth another attempt: a rate limit, a
// server error, or a Cloudflare edge failure such as 522 (the edge could not
// reach the inference origin, e.g. during a serverless cold start).
type retryableError struct {
	err        error
	code       int
	retryAfter time.Duration
}

func (e *retryableError) Error() string { return e.err.Error() }
func (e *retryableError) Unwrap() error { return e.err }

// transientStatus reports whether an HTTP status is worth retrying.
func transientStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return code >= 520 && code <= 524
}

// parseRetryAfter reads a Retry-After header expressed in seconds. Other
// formats (HTTP dates) are ignored, and the wait is capped so a mistaken
// header cannot stall the review session.
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs <= 0 {
		return 0
	}
	d := time.Duration(secs) * time.Second
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

func (c *Client) requestOnce(ctx context.Context, httpClient *http.Client, url string, body []byte) (string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("gmi request: %w", err)
		}
		return "", &retryableError{err: fmt.Errorf("gmi request: %w", err)}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", &retryableError{err: fmt.Errorf("reading gmi response: %w", err)}
	}
	if resp.StatusCode != http.StatusOK {
		msg := apiErrorMessage(data)
		apiErr := fmt.Errorf("gmi: %s: %s", resp.Status, msg)
		// GMI's router can wrap a backend auth rejection in a 5xx; retrying
		// a rejected key only wastes the review session's time.
		if authFailure(msg) || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return "", fmt.Errorf("%w (GMI rejected the request for this model — check GMI_API_KEY credits and model access in the GMI Cloud console, or try a different -ai-model)", apiErr)
		}
		if transientStatus(resp.StatusCode) {
			return "", &retryableError{err: apiErr, code: resp.StatusCode, retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
		}
		return "", apiErr
	}
	var cr chatResponse
	if err := json.Unmarshal(data, &cr); err != nil {
		return "", fmt.Errorf("decoding gmi response: %w", err)
	}
	if len(cr.Choices) == 0 {
		return "", errors.New("gmi returned no choices")
	}
	choice := cr.Choices[0]
	if choice.FinishReason == "length" {
		return "", errors.New("gmi response was truncated (max_tokens reached); the patch would be incomplete")
	}
	if choice.Message.Content == "" {
		return "", fmt.Errorf("gmi returned empty content (finish reason %q)", choice.FinishReason)
	}
	return choice.Message.Content, nil
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

func buildPrompt(req FixRequest) string {
	var b strings.Builder
	b.WriteString("You are a Go code repair tool. Fix exactly one reported finding with a minimal, compile-safe patch.\n\n")
	fmt.Fprintf(&b, "Rule: %s\nFinding at %s:%d:%d: %s\n", req.Rule, req.File, req.Line, req.Column, req.Message)
	if req.Suggestion != "" {
		fmt.Fprintf(&b, "Suggestion: %s\n", req.Suggestion)
	}
	fmt.Fprintf(&b, "\nCurrent content of %s:\n```go\n%s\n```\n\n", req.File, req.Content)
	b.WriteString(`Respond with JSON only, in this exact shape:
{"edits":[{"oldText":"...","newText":"..."}],"explanation":"one sentence"}

Rules:
- Each oldText must be an exact, contiguous snippet of the file that occurs exactly once.
- Make the smallest change that fixes the finding; keep everything else byte-identical.
- The patched file must compile: include import additions or removals as edits when needed.
- Do not refactor unrelated code, rename identifiers, or change formatting elsewhere.
- If no safe fix exists, return {"edits":[],"explanation":"why"}.`)
	return b.String()
}

// stripFences removes markdown code fences in case the model adds them
// despite the JSON response format.
func stripFences(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}

// authFailure reports whether an API error message describes a rejected key
// rather than a capacity problem, even when the router wraps it in a 5xx.
func authFailure(msg string) bool {
	m := strings.ToLower(msg)
	for _, s := range []string{"unauthorized", "unauthenticated", "invalid api key", "invalid_api_key", "incorrect api key"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

// apiErrorMessage extracts the human-readable message from GMI's JSON error
// body so the status line shows the cause instead of truncated raw JSON.
func apiErrorMessage(data []byte) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &body); err == nil && body.Error.Message != "" {
		return snippet(body.Error.Message)
	}
	return snippet(string(data))
}

// snippet shortens text for error messages.
func snippet(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}
