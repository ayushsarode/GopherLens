package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/fix"
)

// newAIModel builds a report-only finding on a real file, with a fake AI
// provider standing in for the GMI Cloud client.
func newAIModel(t *testing.T, aiFix func(context.Context, diag.Finding) (*diag.Fix, error)) (*model, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte(fixFileContent), 0o644); err != nil {
		t.Fatal(err)
	}
	f := diag.Finding{
		Rule:     "errorwrap",
		Category: diag.CategoryErrorHandling,
		Severity: diag.Medium,
		Message:  "wrap the error",
		File:     "a.go",
		Line:     3,
		Column:   1,
	}
	m := newModel(Options{Findings: []diag.Finding{f}, Packages: 1, BaseDir: dir, AIFix: aiFix})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, path
}

func aiFixFor(content string) *diag.Fix {
	start := strings.Index(content, "var x = 1")
	return &diag.Fix{
		Edits: []diag.Edit{{
			Start:   start,
			End:     start + len("var x = 1"),
			OldText: "var x = 1",
			NewText: "var x = 2",
		}},
		FileHash: fix.Hash([]byte(content)),
	}
}

// runAIBatch executes a tea.Batch command and returns the AI result it
// carries, failing the test when there is none. The AI command runs before
// the spinner tick, so the tick is never executed here.
func runAIBatch(t *testing.T, cmd tea.Cmd) aiFixDoneMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command, got nil")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("command produced %T, want tea.BatchMsg", cmd())
	}
	for _, c := range batch {
		if msg, ok := c().(aiFixDoneMsg); ok {
			return msg
		}
	}
	t.Fatal("batch carried no aiFixDoneMsg")
	return aiFixDoneMsg{}
}

func TestAIFixGeneratesThenApplies(t *testing.T) {
	m, path := newAIModel(t, func(context.Context, diag.Finding) (*diag.Fix, error) {
		return aiFixFor(fixFileContent), nil
	})
	cmd := pressText(m, "a")
	if !m.aiBusy {
		t.Fatal("a on a report-only finding did not ask the AI")
	}
	msg := runAIBatch(t, cmd)
	m.Update(msg)
	if m.aiBusy || m.all[0].Fix == nil {
		t.Fatalf("AI result not adopted: aiBusy=%v fix=%v", m.aiBusy, m.all[0].Fix)
	}
	if m.tab != tabDiff || !strings.Contains(m.status, "review the diff") {
		t.Fatalf("AI fix not shown for review: tab=%v status=%q", m.tab, m.status)
	}
	if view := ansi.Strip(m.render()); !strings.Contains(view, "+ var x = 2") {
		t.Fatalf("diff tab does not render the AI patch:\n%s", view)
	}

	// Applying is a separate, confirmed step.
	pressText(m, "a")
	if !m.confirming {
		t.Fatal("second a did not ask for confirmation")
	}
	pressText(m, "y")
	got, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(got), "var x = 2") {
		t.Fatalf("confirmed AI fix did not write the file: %q, %v", got, err)
	}
}

func TestAIFixError(t *testing.T) {
	m, _ := newAIModel(t, func(context.Context, diag.Finding) (*diag.Fix, error) {
		return nil, errors.New("boom")
	})
	msg := runAIBatch(t, pressText(m, "a"))
	m.Update(msg)
	if m.aiBusy || m.all[0].Fix != nil {
		t.Fatalf("failed AI request left state behind: aiBusy=%v fix=%v", m.aiBusy, m.all[0].Fix)
	}
	if !strings.Contains(m.status, "AI fix failed: boom") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestAIFixLocksKeys(t *testing.T) {
	m, _ := newAIModel(t, func(context.Context, diag.Finding) (*diag.Fix, error) {
		return aiFixFor(fixFileContent), nil
	})
	pressText(m, "a")
	pressText(m, "j")
	pressText(m, "2")
	if m.cursor != 0 || m.tab != tabDetail {
		t.Fatalf("keys acted during AI generation: cursor=%d tab=%v", m.cursor, m.tab)
	}
	if cmd := pressText(m, "q"); cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Fatal("q did not quit during AI generation")
	}
}

func TestAIFixHintAndSpinner(t *testing.T) {
	m, _ := newAIModel(t, func(context.Context, diag.Finding) (*diag.Fix, error) {
		return aiFixFor(fixFileContent), nil
	})
	if footer := ansi.Strip(m.footer()); !strings.Contains(footer, "ai fix") {
		t.Fatalf("footer missing the ai fix hint: %q", footer)
	}
	m.aiBusy, m.aiStart = true, time.Now()
	if header := ansi.Strip(m.header()); !strings.Contains(header, "generating AI fix") {
		t.Fatalf("header missing the AI indicator: %q", header)
	}
	m.aiBusy = false
	m.all[0].Fix = aiFixFor(fixFileContent)
	if footer := ansi.Strip(m.footer()); !strings.Contains(footer, "apply") || strings.Contains(footer, "ai fix") {
		t.Fatalf("footer did not switch to apply once a fix exists: %q", footer)
	}
}

func TestLongStatusWrapsInsteadOfTruncating(t *testing.T) {
	m, _ := newAIModel(t, func(context.Context, diag.Finding) (*diag.Fix, error) {
		return aiFixFor(fixFileContent), nil
	})
	long := "gmi: 522 : error code: 522 (GMI's edge timed out reaching the model — often a serverless cold start; try again or use a different -ai-model)"
	m.aiBusy, m.aiSeq = true, 1
	m.Update(aiFixDoneMsg{seq: 1, index: 0, err: errors.New(long)})
	view := ansi.Strip(m.render())
	if !strings.Contains(view, "-ai-model)") {
		t.Fatalf("long status was truncated mid-word:\n%s", view)
	}
	if n := strings.Count(view, "\n") + 1; n != m.height {
		t.Fatalf("render is %d lines, want %d (status must not overflow the screen):\n%s", n, m.height, view)
	}
}

func TestAILoadingPanel(t *testing.T) {
	m, _ := newAIModel(t, func(context.Context, diag.Finding) (*diag.Fix, error) {
		return aiFixFor(fixFileContent), nil
	})
	m.aiModel = "test-model"
	pressText(m, "a")
	view := ansi.Strip(m.render())
	for _, want := range []string{"Generating a fix with AI", "test-model", "errorwrap", "a.go:3", "esc cancel"} {
		if !strings.Contains(view, want) {
			t.Fatalf("loading view missing %q:\n%s", want, view)
		}
	}
	m.Update(rescanTickMsg{})
	if m.spinFrame != 1 {
		t.Fatal("spinner did not advance while generating")
	}
}

func TestAIFixCancel(t *testing.T) {
	var gotCtx context.Context
	m, _ := newAIModel(t, func(ctx context.Context, _ diag.Finding) (*diag.Fix, error) {
		gotCtx = ctx
		return aiFixFor(fixFileContent), nil
	})
	cmd := pressText(m, "a")
	pressCode(m, tea.KeyEscape)
	if m.aiBusy || m.status != "AI fix cancelled" {
		t.Fatalf("esc did not cancel: busy=%v status=%q", m.aiBusy, m.status)
	}
	// The request finishes after the cancel: its context is done and its
	// answer must not be attached.
	msg := runAIBatch(t, cmd)
	if gotCtx.Err() == nil {
		t.Fatal("request context was not cancelled")
	}
	m.Update(msg)
	if m.all[0].Fix != nil {
		t.Fatal("a cancelled request still attached its fix")
	}
}

func TestAIFixIsLabelled(t *testing.T) {
	m, _ := newAIModel(t, func(context.Context, diag.Finding) (*diag.Fix, error) {
		return aiFixFor(fixFileContent), nil
	})
	m.Update(runAIBatch(t, pressText(m, "a")))
	view := ansi.Strip(m.render())
	if !strings.Contains(view, "AI-generated") || !strings.Contains(view, "◆ ai") {
		t.Fatalf("AI fix not labelled:\n%s", view)
	}
}
