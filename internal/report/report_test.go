package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

func sampleFindings() []diag.Finding {
	return []diag.Finding{
		{
			Rule:       "errorwrap",
			Category:   diag.CategoryErrorHandling,
			Severity:   diag.Medium,
			Message:    "fmt.Errorf formats an error without %w; the error chain is lost",
			Suggestion: "use %w to wrap the error",
			File:       "internal/server.go",
			Line:       42,
			Column:     9,
		},
	}
}

func TestWriteText(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteText(&buf, sampleFindings(), false); err != nil {
		t.Fatalf("WriteText: %v", err)
	}

	got := buf.String()
	want := "internal/server.go:42:9: medium: fmt.Errorf formats an error without %w; the error chain is lost [errorwrap]\n" +
		"    suggestion: use %w to wrap the error\n"
	if got != want {
		t.Fatalf("WriteText output:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteTextNoSuggestion(t *testing.T) {
	var buf bytes.Buffer
	findings := []diag.Finding{{Rule: "r", Severity: diag.Low, Message: "m", File: "a.go", Line: 1, Column: 1}}
	if err := WriteText(&buf, findings, false); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	if strings.Contains(buf.String(), "suggestion:") {
		t.Errorf("unexpected suggestion line: %s", buf.String())
	}
}

func TestWriteTable(t *testing.T) {
	findings := []diag.Finding{
		{File: "a.go", Line: 1, Column: 2, Severity: diag.Low, Rule: "wrap", Message: "first", Suggestion: "wrap it"},
		{File: "long.go", Line: 15, Column: 3, Severity: diag.Medium, Rule: "cleanup", Message: "second", Suggestion: "close it"},
		{File: "long.go", Line: 16, Column: 4, Severity: diag.Low, Rule: "wrap", Message: "third", Suggestion: "wrap it"},
	}
	want := "╭──────────────┬──────────┬─────────┬─────────╮\n" +
		"│ LOCATION     │ SEVERITY │ RULE    │ MESSAGE │\n" +
		"├──────────────┼──────────┼─────────┼─────────┤\n" +
		"│ a.go:1:2     │ low      │ wrap    │ first   │\n" +
		"│ long.go:15:3 │ medium   │ cleanup │ second  │\n" +
		"│ long.go:16:4 │ low      │ wrap    │ third   │\n" +
		"╰──────────────┴──────────┴─────────┴─────────╯\n" +
		"\nSuggestions:\n" +
		"  wrap     wrap it\n" +
		"  cleanup  close it\n"
	for _, color := range []bool{false, true} {
		var buf bytes.Buffer
		if err := WriteTable(&buf, findings, color); err != nil {
			t.Fatal(err)
		}
		got := buf.String()
		if color {
			if !strings.Contains(got, "\x1b[33mmedium\x1b[0m") {
				t.Errorf("missing colored severity: %q", got)
			}
			got = ansi.Strip(got)
		}
		if got != want {
			t.Errorf("WriteTable(color=%t):\n%swant:\n%s", color, got, want)
		}
	}
}

func TestTableWrapping(t *testing.T) {
	findings := []diag.Finding{
		{File: "项目/server.go", Line: 42, Column: 9, Severity: diag.High, Rule: "cleanup", Message: "first " + strings.Repeat("x", 90) + " last", Suggestion: "close the resource when the surrounding operation finishes"},
		{File: "main.go", Line: 7, Column: 3, Severity: diag.Low, Rule: "cleanup", Message: "next finding", Suggestion: "close the resource when the surrounding operation finishes"},
	}
	for _, tc := range []struct {
		width  int
		header string
	}{
		{80, "LOCATION"},
		{48, "FINDINGS"},
		{26, "FINDINGS"},
	} {
		for _, color := range []bool{false, true} {
			var buf bytes.Buffer
			if err := writeTable(&buf, findings, color, tc.width); err != nil {
				t.Fatal(err)
			}
			out := buf.String()
			if strings.Contains(out, "\x1b") != color {
				t.Errorf("unexpected styling (color=%t): %q", color, out)
			}
			plain := ansi.Strip(out)
			for line := range strings.SplitSeq(plain, "\n") {
				if w := lipgloss.Width(line); w > tc.width {
					t.Errorf("line uses %d columns, limit %d: %q", w, tc.width, line)
				}
			}
			for _, part := range []string{tc.header, "项目/server.go:42:9", "main.go:7:3", "first", "last", "next finding", "Suggestions:", "finishes"} {
				if strings.Count(plain, part) != 1 {
					t.Errorf("expected %q once at width %d:\n%s", part, tc.width, plain)
				}
			}
			if strings.Count(plain, "x") != 91 { // 90 in the long token, one in "next".
				t.Errorf("long token lost or duplicated at width %d:\n%s", tc.width, plain)
			}
		}
	}
}

func TestWriteTableNoSuggestions(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteTable(&buf, nil, false); err != nil || buf.Len() != 0 {
		t.Fatalf("empty table: output = %q, err = %v", buf.String(), err)
	}
	findings := sampleFindings()
	findings[0].Suggestion = ""
	if err := WriteTable(&buf, findings, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Suggestions:") || !strings.Contains(buf.String(), findings[0].Message) {
		t.Errorf("unexpected table: %q", buf.String())
	}
}

type failAfterWriter struct {
	remaining int
}

func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.remaining == 0 {
		return 0, io.ErrClosedPipe
	}
	w.remaining--
	return len(p), nil
}

func TestTextWriteErrors(t *testing.T) {
	for _, n := range []int{0, 1} {
		w := &failAfterWriter{remaining: n}
		if err := WriteText(w, sampleFindings(), false); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("WriteText after %d successful writes: %v, want closed pipe", n, err)
		}
	}
	if err := WriteSummary(&failAfterWriter{}, nil, 0); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("WriteSummary: %v, want closed pipe", err)
	}
}

func TestTableWriteErrors(t *testing.T) {
	// The table, suggestion heading and first suggestion are separate writes.
	for n := range 3 {
		w := &failAfterWriter{remaining: n}
		if err := WriteTable(w, sampleFindings(), false); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("WriteTable after %d successful writes: %v, want closed pipe", n, err)
		}
	}
}

func TestWriteJSON(t *testing.T) {
	var buf bytes.Buffer
	wantErrors := []string{"bad package", "missing package"}
	if err := WriteJSON(&buf, sampleFindings(), "0.1.0", 3, wantErrors...); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}

	var doc JSONDocument
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if doc.Tool != ToolName {
		t.Errorf("Tool = %q, want %q", doc.Tool, ToolName)
	}
	if doc.Version != "0.1.0" {
		t.Errorf("Version = %q", doc.Version)
	}
	if len(doc.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(doc.Findings))
	}
	if doc.Summary.Findings != 1 || doc.Summary.Files != 1 {
		t.Errorf("Summary = %+v", doc.Summary)
	}
	if doc.Packages != 3 {
		t.Errorf("Packages = %d, want 3", doc.Packages)
	}
	if !strings.Contains(buf.String(), `"loadErrors"`) || !slices.Equal(doc.LoadErrors, wantErrors) {
		t.Errorf("unexpected loadErrors:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), `"severity": "medium"`) {
		t.Errorf("severity should serialize as a name:\n%s", buf.String())
	}
}

func TestWriteJSONEmptyFindingsIsArray(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSON(&buf, nil, "dev", 0); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	if strings.Contains(buf.String(), `"loadErrors"`) {
		t.Errorf("empty loadErrors must be omitted, got:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), `"findings": []`) {
		t.Errorf("empty findings must serialize as [], got:\n%s", buf.String())
	}
}

func TestSummarizeEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteSummary(&buf, nil, 2); err != nil {
		t.Fatalf("WriteSummary: %v", err)
	}
	if !strings.Contains(buf.String(), "0 finding(s)") {
		t.Errorf("summary output = %q", buf.String())
	}
	if !strings.Contains(buf.String(), "2 package(s)") {
		t.Errorf("summary output lacks package count: %q", buf.String())
	}
}
