package tui

import (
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

const fixFileContent = "package demo\n\nvar x = 1\n"

// newFixModel builds a one-finding session whose fix replaces "var x = 1"
// with "var x = 2" in a real file under the model's base directory.
func newFixModel(t *testing.T, rescan func() (ScanResult, error)) (*model, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte(fixFileContent), 0o644); err != nil {
		t.Fatal(err)
	}
	start := strings.Index(fixFileContent, "var x = 1")
	f := diag.Finding{
		Rule:     "ioutil",
		Category: diag.CategoryStyle,
		Severity: diag.Low,
		Message:  "deprecated call",
		File:     "a.go",
		Line:     3,
		Column:   1,
		Fix: &diag.Fix{
			Edits: []diag.Edit{{
				Start:   start,
				End:     start + len("var x = 1"),
				OldText: "var x = 1",
				NewText: "var x = 2",
			}},
			FileHash: fix.Hash([]byte(fixFileContent)),
		},
	}
	m := newModel(Options{Findings: []diag.Finding{f}, Packages: 1, BaseDir: dir, Rescan: rescan})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, path
}

// runBatch executes a tea.Batch command and returns the rescan result it
// carries, failing the test when there is none.
func runBatch(t *testing.T, cmd tea.Cmd) rescanDoneMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command, got nil")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("command produced %T, want tea.BatchMsg", cmd())
	}
	for _, c := range batch {
		if msg, ok := c().(rescanDoneMsg); ok {
			return msg
		}
	}
	t.Fatal("batch carried no rescanDoneMsg")
	return rescanDoneMsg{}
}

func TestDiffTabRendersPatch(t *testing.T) {
	m, _ := newFixModel(t, nil)
	pressText(m, "2")
	view := ansi.Strip(m.render())
	for _, want := range []string{"a apply this fix", "+ var x = 2", "- var x = 1", "@@"} {
		if !strings.Contains(view, want) {
			t.Fatalf("diff tab missing %q:\n%s", want, view)
		}
	}
}

func TestDiffTabStaleFile(t *testing.T) {
	m, path := newFixModel(t, nil)
	if err := os.WriteFile(path, []byte(fixFileContent+"// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pressText(m, "2")
	if view := ansi.Strip(m.render()); !strings.Contains(view, "File changed since the scan.") {
		t.Fatalf("stale file not explained:\n%s", view)
	}
	pressText(m, "a")
	if m.confirming || !strings.Contains(m.status, "cannot apply") {
		t.Fatalf("apply on stale file: confirming=%v status=%q", m.confirming, m.status)
	}
}

func TestDiffTabWithoutFix(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	pressText(m, "2")
	view := ansi.Strip(m.render())
	// The full sentence wraps at pane width, so assert wrap-safe fragments.
	if !strings.Contains(view, "does not emit a machine-applicable") || !strings.Contains(view, "Suggested change") {
		t.Fatalf("report-only diff tab lost its placeholder:\n%s", view)
	}
}

func TestApplyCancel(t *testing.T) {
	m, path := newFixModel(t, nil)
	pressText(m, "a")
	if !m.confirming || !strings.Contains(m.status, "y/n") {
		t.Fatalf("a did not ask for confirmation: confirming=%v status=%q", m.confirming, m.status)
	}
	pressText(m, "n")
	if m.confirming || m.status != "apply cancelled" {
		t.Fatalf("n did not cancel: confirming=%v status=%q", m.confirming, m.status)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != fixFileContent {
		t.Fatalf("cancelled apply touched the file: %q, %v", got, err)
	}
}

func TestApplyWritesAndRescans(t *testing.T) {
	called := false
	rescan := func() (ScanResult, error) {
		called = true
		return ScanResult{Packages: 1, ScanTime: time.Millisecond}, nil
	}
	m, path := newFixModel(t, rescan)
	pressText(m, "a")
	cmd := pressText(m, "y")

	got, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(got), "var x = 2") {
		t.Fatalf("confirmed apply did not write the patch: %q, %v", got, err)
	}
	if !m.rescanning {
		t.Fatal("apply did not start a rescan")
	}
	msg := runBatch(t, cmd)
	if msg.err != nil {
		t.Fatalf("rescan failed: %v", msg.err)
	}
	m.Update(msg)
	if !called {
		t.Fatal("rescan closure was never invoked")
	}
	if m.rescanning || len(m.all) != 0 {
		t.Fatalf("rescan result not adopted: rescanning=%v findings=%d", m.rescanning, len(m.all))
	}
	if !strings.Contains(m.status, "fix applied to a.go") || !strings.Contains(m.status, "0 finding(s) remain") {
		t.Fatalf("status = %q, want the apply note and remaining count", m.status)
	}
}

func TestApplyWithoutFix(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	pressText(m, "a")
	if m.confirming || m.status != "no automatic fix for this rule" {
		t.Fatalf("a on a report-only finding: confirming=%v status=%q", m.confirming, m.status)
	}
}

func TestRescanError(t *testing.T) {
	m, _ := newFixModel(t, func() (ScanResult, error) {
		return ScanResult{}, errors.New("boom")
	})
	cmd := pressText(m, "r")
	if !m.rescanning {
		t.Fatal("r did not start a rescan")
	}
	msg := runBatch(t, cmd)
	m.Update(msg)
	if m.rescanning || !strings.Contains(m.status, "rescan failed: boom") {
		t.Fatalf("rescan error not surfaced: rescanning=%v status=%q", m.rescanning, m.status)
	}
	if len(m.all) != 1 {
		t.Fatal("failed rescan replaced the findings")
	}
}

func TestRescanUnavailable(t *testing.T) {
	m, _ := newFixModel(t, nil)
	if cmd := pressText(m, "r"); cmd != nil {
		t.Fatal("r started a rescan without a Rescan option")
	}
	if m.status != "rescan is not available in this session" {
		t.Fatalf("status = %q", m.status)
	}
}

func TestKeysLockedDuringRescan(t *testing.T) {
	m, _ := newFixModel(t, func() (ScanResult, error) { return ScanResult{}, nil })
	pressText(m, "r")
	pressText(m, "j")
	pressText(m, "a")
	if m.cursor != 0 || m.confirming {
		t.Fatalf("keys acted during rescan: cursor=%d confirming=%v", m.cursor, m.confirming)
	}
	if cmd := pressText(m, "q"); cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Fatal("q did not quit during rescan")
	}
}

func TestAdoptScanKeepsSelection(t *testing.T) {
	a := diag.Finding{Rule: "deferinloop", Severity: diag.Low, File: "a.go", Line: 3}
	b := diag.Finding{Rule: "httpdefaultclient", Severity: diag.Medium, File: "b.go", Line: 9}
	c := diag.Finding{Rule: "wgadd", Severity: diag.High, File: "c.go", Line: 1}
	m := newTestModel(t, []diag.Finding{a, b}, 120, 30)
	pressText(m, "j") // select b
	m.ignored[0] = true
	m.visValid = false

	m.adoptScan(ScanResult{Findings: []diag.Finding{c, b}, Packages: 2})
	if f, ok := m.currentFinding(); !ok || f.File != "b.go" {
		t.Fatalf("selection lost after rescan: %+v", f)
	}
	if len(m.ignored) != 0 {
		t.Fatal("session ignores survived the rescan")
	}

	m.adoptScan(ScanResult{Findings: []diag.Finding{c}, Packages: 1})
	if m.cursor != 0 {
		t.Fatalf("cursor = %d, want 0 when the selected finding is gone", m.cursor)
	}
	if !strings.Contains(m.status, "rescan complete: 1 finding(s)") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestFixMarkerHintsAndSpinner(t *testing.T) {
	for _, frame := range spinnerFrames {
		if frame == "" {
			t.Fatal("spinner frame is empty")
		}
	}
	m, _ := newFixModel(t, func() (ScanResult, error) { return ScanResult{}, nil })
	view := ansi.Strip(m.render())
	if !strings.Contains(view, "✦") {
		t.Fatalf("fixable finding has no marker:\n%s", view)
	}
	footer := ansi.Strip(m.footer())
	if !strings.Contains(footer, "apply") || !strings.Contains(footer, "rescan") {
		t.Fatalf("footer missing apply/rescan hints: %q", footer)
	}
	m.rescanning = true
	if header := ansi.Strip(m.header()); !strings.Contains(header, "rescanning…") {
		t.Fatalf("header missing the rescan indicator: %q", header)
	}

	plain := newTestModel(t, sampleFindings(), 120, 30)
	if footer := ansi.Strip(plain.footer()); strings.Contains(footer, "apply") {
		t.Fatalf("apply hint shown without a fix: %q", footer)
	}
}

// newFixAllModel builds a session with two fixable findings in a.go and one
// in b.go, all bound to real files under the model's base directory.
func newFixAllModel(t *testing.T, rescan func() (ScanResult, error)) (*model, string, string) {
	t.Helper()
	dir := t.TempDir()
	aContent := "package demo\n\nvar x = 1\nvar y = 1\n"
	bContent := "package demo\n\nvar z = 1\n"
	aPath := filepath.Join(dir, "a.go")
	bPath := filepath.Join(dir, "b.go")
	for _, f := range []struct{ path, content string }{{aPath, aContent}, {bPath, bContent}} {
		if err := os.WriteFile(f.path, []byte(f.content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkFix := func(content, file, old, new string, line int) diag.Finding {
		start := strings.Index(content, old)
		return diag.Finding{
			Rule: "ioutil", Category: diag.CategoryStyle, Severity: diag.Low,
			Message: "deprecated call", File: file, Line: line, Column: 1,
			Fix: &diag.Fix{
				Edits:    []diag.Edit{{Start: start, End: start + len(old), OldText: old, NewText: new}},
				FileHash: fix.Hash([]byte(content)),
			},
		}
	}
	findings := []diag.Finding{
		mkFix(aContent, "a.go", "var x = 1", "var x = 2", 3),
		mkFix(aContent, "a.go", "var y = 1", "var y = 2", 4),
		mkFix(bContent, "b.go", "var z = 1", "var z = 2", 3),
	}
	m := newModel(Options{Findings: findings, Packages: 1, BaseDir: dir, Rescan: rescan})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, aPath, bPath
}

func TestApplyAllWritesEveryFileAndRescans(t *testing.T) {
	rescan := func() (ScanResult, error) { return ScanResult{Packages: 1}, nil }
	m, aPath, bPath := newFixAllModel(t, rescan)
	pressText(m, "A")
	if !m.confirming || !m.applyAll || !strings.Contains(m.status, "apply 3 fix(es) across 2 file(s)") {
		t.Fatalf("A did not ask for confirmation: confirming=%v status=%q", m.confirming, m.status)
	}
	cmd := pressText(m, "y")
	gotA, err := os.ReadFile(aPath)
	if err != nil || string(gotA) != "package demo\n\nvar x = 2\nvar y = 2\n" {
		t.Fatalf("a.go not patched: %q, %v", gotA, err)
	}
	gotB, err := os.ReadFile(bPath)
	if err != nil || string(gotB) != "package demo\n\nvar z = 2\n" {
		t.Fatalf("b.go not patched: %q, %v", gotB, err)
	}
	msg := runBatch(t, cmd)
	m.Update(msg)
	if !strings.Contains(m.status, "applied 3 fix(es) across 2 file(s)") {
		t.Fatalf("status = %q, want the bulk apply note", m.status)
	}
}

func TestApplyAllCancel(t *testing.T) {
	m, aPath, bPath := newFixAllModel(t, nil)
	pressText(m, "A")
	pressText(m, "n")
	if m.confirming || m.applyAll || m.status != "apply cancelled" {
		t.Fatalf("n did not cancel: confirming=%v status=%q", m.confirming, m.status)
	}
	for _, p := range []string{aPath, bPath} {
		got, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(got), "= 1") {
			t.Fatalf("cancelled bulk apply touched %s: %q, %v", p, got, err)
		}
	}
}

func TestApplyAllWithoutFixes(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	pressText(m, "A")
	if m.confirming || m.status != "no automatic fixes in view" {
		t.Fatalf("A without fixes: confirming=%v status=%q", m.confirming, m.status)
	}
}

func TestApplyAllFooterHint(t *testing.T) {
	m, _, _ := newFixAllModel(t, nil)
	if footer := ansi.Strip(m.footer()); !strings.Contains(footer, "apply all") {
		t.Fatalf("footer missing the apply-all hint: %q", footer)
	}
	single, _ := newFixModel(t, nil)
	if footer := ansi.Strip(single.footer()); strings.Contains(footer, "apply all") {
		t.Fatalf("apply-all hint shown for a single fix: %q", footer)
	}
}

func TestApplyAllRespectsIgnore(t *testing.T) {
	m, aPath, _ := newFixAllModel(t, nil)
	m.ignored[0] = true // hide the first a.go finding
	m.visValid = false
	pressText(m, "A")
	if !strings.Contains(m.status, "apply 2 fix(es)") {
		t.Fatalf("ignored finding included: %q", m.status)
	}
	pressText(m, "y")
	got, err := os.ReadFile(aPath)
	if err != nil || !strings.Contains(string(got), "var x = 1") || !strings.Contains(string(got), "var y = 2") {
		t.Fatalf("ignored fix was applied: %q, %v", got, err)
	}
}

func TestApplyAllStaleFile(t *testing.T) {
	m, aPath, bPath := newFixAllModel(t, nil)
	if err := os.WriteFile(aPath, []byte("package demo\n\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pressText(m, "A")
	pressText(m, "y")
	// b.go is still current: its fix applies, a.go's are skipped.
	got, err := os.ReadFile(bPath)
	if err != nil || !strings.Contains(string(got), "var z = 2") {
		t.Fatalf("current file skipped: %q, %v", got, err)
	}
	if !strings.Contains(m.status, "2 skipped") {
		t.Fatalf("status = %q, want the skipped count", m.status)
	}
}

func TestFixableFilter(t *testing.T) {
	m, _, _ := newFixAllModel(t, nil)
	m.all = append(m.all, diag.Finding{Rule: "ctxfirst", Severity: diag.Low, File: "c.go", Line: 1, Message: "no fix"})
	m.haystack = buildHaystack(m.all)
	m.visValid = false
	total := len(m.visible())
	pressText(m, "x")
	if got := len(m.visible()); got != total-1 {
		t.Fatalf("fixable filter shows %d of %d, want %d", got, total, total-1)
	}
	if !m.back() || m.fixableOnly {
		t.Fatal("esc did not clear the fixable filter")
	}
}

func TestConfirmFooterShowsChoices(t *testing.T) {
	m, _, _ := newFixAllModel(t, nil)
	pressText(m, "A")
	footer := ansi.Strip(m.footer())
	for _, want := range []string{"apply 3 fix(es)", "y apply", "n cancel"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("confirm footer missing %q: %q", want, footer)
		}
	}
	if len(m.statusLines()) != 0 {
		t.Fatal("confirm prompt also wrapped above the footer")
	}
}

func TestDetailShowsFixActions(t *testing.T) {
	m, _, _ := newFixAllModel(t, nil)
	body := ansi.Strip(m.mainBody(m.all[0], 80))
	if !strings.Contains(body, "Auto-fix available") || !strings.Contains(body, "apply all 3 in view") {
		t.Fatalf("detail missing fix actions:\n%s", body)
	}
}

func TestDiffTabFollowsSelection(t *testing.T) {
	m, _, _ := newFixAllModel(t, nil)
	m.all = append(m.all, diag.Finding{Rule: "ctxfirst", Severity: diag.Low, File: "z.go", Line: 1, Message: "no fix"})
	m.haystack = buildHaystack(m.all)
	m.visValid = false
	last := len(m.visible()) - 1

	// A Diff tab the user picked stays while the findings have patches...
	pressText(m, "2")
	pressText(m, "j")
	if m.tab != tabDiff {
		t.Fatal("chosen Diff tab dropped on a finding with a fix")
	}
	// ...and gives way to Detail on one without.
	for m.cursor < last {
		pressText(m, "j")
	}
	if m.tab != tabDetail {
		t.Fatalf("unsolved finding shown in tab %d, want Detail", m.tab)
	}

	// A Diff opened for an AI fix lasts only for that finding.
	pressText(m, "g")
	m.tab, m.autoDiff = tabDiff, true
	pressText(m, "j")
	if m.tab != tabDetail || m.autoDiff {
		t.Fatalf("automatic Diff tab followed the selection: tab=%d", m.tab)
	}
}
