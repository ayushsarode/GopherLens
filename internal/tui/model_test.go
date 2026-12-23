package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

func sampleFindings() []diag.Finding {
	return []diag.Finding{
		{Rule: "deferinloop", Category: diag.CategoryBug, Severity: diag.Low, Message: "low issue", Suggestion: "fix the low issue", File: "a.go", Line: 3, Column: 1},
		{Rule: "httpdefaultclient", Category: diag.CategoryReliability, Severity: diag.Medium, Message: "medium issue", Suggestion: "fix the medium issue", File: "b.go", Line: 9, Column: 2},
		{Rule: "wgadd", Category: diag.CategoryConcurrency, Severity: diag.High, Message: "high issue", Suggestion: "fix the high issue", File: "c.go", Line: 12, Column: 5},
	}
}

func newTestModel(t *testing.T, findings []diag.Finding, width, height int) *model {
	t.Helper()
	m := newModel(Options{
		Findings: findings,
		Packages: 2,
		Version:  "test",
		BaseDir:  t.TempDir(),
	})
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

func pressText(m *model, text string) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: rune(text[0]), Text: text})
	return cmd
}

func pressCode(m *model, code rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return cmd
}

func TestNavigation(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)

	pressText(m, "j")
	if m.cursor != 1 {
		t.Fatalf("cursor after j = %d, want 1", m.cursor)
	}
	pressText(m, "k")
	if m.cursor != 0 {
		t.Fatalf("cursor after k = %d, want 0", m.cursor)
	}
	pressCode(m, tea.KeyEnd)
	if m.cursor != 2 {
		t.Fatalf("cursor after end = %d, want 2", m.cursor)
	}
	pressCode(m, tea.KeyHome)
	if m.cursor != 0 {
		t.Fatalf("cursor after home = %d, want 0", m.cursor)
	}
}

func TestSeverityCycle(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)

	pressText(m, "f")
	if m.severity != diag.Medium || len(m.visible()) != 2 {
		t.Fatalf("medium+ filter: severity = %v, findings = %d, want medium and 2", m.severity, len(m.visible()))
	}
	pressText(m, "s")
	if m.severity != diag.High || len(m.visible()) != 1 {
		t.Fatalf("high filter: severity = %v, findings = %d, want high and 1", m.severity, len(m.visible()))
	}
	pressText(m, "f")
	if m.severity != 0 || len(m.visible()) != 3 {
		t.Fatalf("all filter: severity = %v, findings = %d", m.severity, len(m.visible()))
	}
}

func TestEscBacksOutBeforeQuitting(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	esc := func() tea.Cmd { return pressCode(m, tea.KeyEsc) }

	pressText(m, "f") // severity filter
	pressText(m, "/") // search...
	pressText(m, "w") // ...for "w"
	pressCode(m, tea.KeyEnter)
	pressCode(m, tea.KeyTab) // focus the detail pane
	if m.focus != detailPane {
		t.Fatal("tab did not focus the detail pane")
	}
	pressText(m, "?")

	steps := []struct {
		name  string
		check func() bool
	}{
		{"closes help", func() bool { return !m.help && m.query != "" }},
		{"clears search", func() bool { return m.query == "" && m.severity != 0 }},
		{"clears severity", func() bool { return m.severity == 0 && m.focus == detailPane }},
		{"returns focus to list", func() bool { return m.focus == listPane }},
	}
	for _, step := range steps {
		if cmd := esc(); cmd != nil {
			t.Fatalf("esc quit instead of: %s", step.name)
		}
		if !step.check() {
			t.Fatalf("esc did not %s (help=%v query=%q severity=%v focus=%v)",
				step.name, m.help, m.query, m.severity, m.focus)
		}
	}
	if cmd := esc(); cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Fatal("esc with nothing to undo did not quit")
	}
}

func TestVisibleCacheTracksFilters(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	if a, b := m.visible(), m.visible(); &a[0] != &b[0] {
		t.Fatal("visible() recomputed without a filter change")
	}
	m.query = "WGADD" // search is case-insensitive
	if vis := m.visible(); len(vis) != 1 || m.all[vis[0]].Rule != "wgadd" {
		t.Fatalf("cache not refreshed after query change: %v", vis)
	}
	m.query = ""
	pressText(m, "i")
	if len(m.visible()) != 2 {
		t.Fatalf("cache not refreshed after ignore: %v", m.visible())
	}
}

func TestLoadErrorsAreShown(t *testing.T) {
	m := newModel(Options{
		Findings:   sampleFindings(),
		Packages:   1,
		Version:    "test",
		BaseDir:    t.TempDir(),
		LoadErrors: []string{"broken/broken.go:2:9: undefined: missingName"},
	})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	view := m.render()
	if !strings.Contains(view, "incomplete: 1 package error(s)") {
		t.Fatalf("header does not flag the incomplete scan:\n%s", view)
	}
	pressText(m, "e")
	if view := m.render(); !strings.Contains(view, "missingName") {
		t.Fatalf("errors view does not list the load error:\n%s", view)
	}
	pressCode(m, tea.KeyEsc)
	if m.showErrors {
		t.Fatal("esc did not close the errors view")
	}

	clean := newTestModel(t, sampleFindings(), 140, 30)
	pressText(clean, "e")
	if clean.showErrors {
		t.Fatal("e opened an errors view with no errors")
	}
}

func TestSearchTyping(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	pressText(m, "/")
	if !m.searching {
		t.Fatal("search did not open")
	}
	for _, r := range "wgadd" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if len(m.visible()) != 1 || m.all[m.visible()[0]].Rule != "wgadd" {
		t.Fatalf("search did not narrow to wgadd: %v", m.visible())
	}
	pressCode(m, tea.KeyBackspace)
	if m.query != "wgad" {
		t.Fatalf("query after backspace = %q", m.query)
	}
	pressCode(m, tea.KeyEnter)
	if m.searching {
		t.Fatal("enter did not close search")
	}
	pressText(m, "/")
	pressCode(m, tea.KeyEsc)
	if m.searching || m.query != "" {
		t.Fatalf("esc did not clear search: %q", m.query)
	}
}

func TestTabsSwitch(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)

	pressText(m, "2")
	if m.tab != tabDiff {
		t.Fatalf("tab = %v, want diff", m.tab)
	}
	if view := m.render(); !strings.Contains(view, "Suggested change") {
		t.Fatalf("diff tab is missing its explanation:\n%s", view)
	}
	pressText(m, "3")
	if m.tab != tabRule {
		t.Fatalf("tab = %v, want rule", m.tab)
	}
	if view := m.render(); !strings.Contains(view, "Description") {
		t.Fatalf("rule tab is missing metadata:\n%s", view)
	}
	pressText(m, "1")
	if m.tab != tabDetail {
		t.Fatalf("tab = %v, want detail", m.tab)
	}
}

func TestQuitKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  tea.KeyPressMsg
	}{
		{"q", tea.KeyPressMsg{Code: 'q', Text: "q"}},
		{"esc", tea.KeyPressMsg{Code: tea.KeyEsc}},
		{"ctrl+c", tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t, sampleFindings(), 120, 30)
			_, cmd := m.Update(tc.msg)
			if cmd == nil || cmd() != (tea.QuitMsg{}) {
				t.Fatalf("%s did not request a quit", tc.name)
			}
		})
	}
}

func TestInterruptQuits(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	_, cmd := m.Update(tea.InterruptMsg{})
	if cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Fatal("interrupt did not request a quit")
	}
}

func TestHelpToggle(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	if strings.Contains(m.render(), "Keys") {
		t.Fatalf("help is visible before pressing ?:\n%s", m.render())
	}
	pressText(m, "?")
	if view := m.render(); !strings.Contains(view, "Keys") || !strings.Contains(view, "search rule") {
		t.Fatalf("help view is missing key bindings:\n%s", view)
	}
	pressText(m, "?")
	if view := m.render(); strings.Contains(view, "Keys") {
		t.Fatalf("help did not close:\n%s", view)
	}
}

func TestIgnoreHidesFinding(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	before := len(m.visible())
	pressText(m, "i")
	if len(m.visible()) != before-1 {
		t.Fatalf("visible after ignore = %d, want %d", len(m.visible()), before-1)
	}
	if m.status == "" {
		t.Error("ignore did not set a status message")
	}
}

func TestRenderLayouts(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		present       []string
		absent        []string
	}{
		{
			"wide", 120, 30,
			[]string{"Findings", "Detail", "Diff", "Rule", "gopherlens", "a.go:3", "deferinloop", "1 high"},
			[]string{"incomplete"},
		},
		{
			"stacked", 70, 24,
			[]string{"Findings", "Detail", "gopherlens"},
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t, sampleFindings(), tc.width, tc.height)
			view := m.render()
			for _, want := range tc.present {
				if !strings.Contains(view, want) {
					t.Errorf("view is missing %q:\n%s", want, view)
				}
			}
			for _, unwanted := range tc.absent {
				if strings.Contains(view, unwanted) {
					t.Errorf("view unexpectedly contains %q:\n%s", unwanted, view)
				}
			}
		})
	}
}

func TestListKeepsFileNameAndLineVisible(t *testing.T) {
	findings := []diag.Finding{
		{Rule: "deferinloop", Category: diag.CategoryBug, Severity: diag.Medium, Message: "issue", File: "internal/rules/testdata/src/deferloop/deferloop.go", Line: 11, Column: 3},
		{Rule: "deferinloop", Category: diag.CategoryBug, Severity: diag.Medium, Message: "issue", File: "internal/rules/testdata/src/deferloop/deferloop.go", Line: 82, Column: 4},
	}
	m := newTestModel(t, findings, 120, 30)
	view := m.render()
	if !strings.Contains(view, "deferloop.go:11") || !strings.Contains(view, "deferloop.go:82") {
		t.Fatalf("list rows hide the file name or line number:\n%s", view)
	}
}

func TestFitLeft(t *testing.T) {
	for _, tc := range []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{"fits", "a.go:3", 10, "a.go:3"},
		{"exact", "a.go:3", 6, "a.go:3"},
		{"trims prefix", "pkg/dir/a.go:3", 10, "…ir/a.go:3"},
		{"one cell", "pkg/dir/a.go:3", 1, "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fitLeft(tc.in, tc.width); got != tc.want {
				t.Fatalf("fitLeft(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
			}
		})
	}
}

func TestNoColorStripsStyling(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	m.color = false
	if view := m.render(); strings.Contains(view, "\x1b[") {
		t.Fatalf("color-disabled render contains escape sequences:\n%q", view)
	}
}

func TestTerminalTooSmall(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 20, 6)
	if view := m.render(); !strings.Contains(view, "too small") {
		t.Fatalf("view = %q, want a size warning", view)
	}
}

func TestNoFindingsView(t *testing.T) {
	m := newTestModel(t, nil, 120, 30)
	view := m.render()
	if !strings.Contains(view, "No findings") || !strings.Contains(view, "2 package(s)") {
		t.Fatalf("empty view does not describe the clean scan:\n%s", view)
	}
}

func TestHighlightKeepsText(t *testing.T) {
	line := `func f() { return "x" } // note`
	got := ansi.Strip(highlightLine(line, nil))
	if got != line {
		t.Fatalf("highlighting changed the text:\n got %q\nwant %q", got, line)
	}
}

func TestEmptyViewShowsLoadErrorAndHint(t *testing.T) {
	m := newModel(Options{
		Packages: 0,
		BaseDir:  t.TempDir(),
		LoadErrors: []string{
			"-: pattern ./...: directory prefix . does not contain main module or its selected dependencies",
			"broken/broken.go:2:9: undefined: missingName",
		},
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := ansi.Strip(m.render())
	for _, want := range []string{"does not contain main module", "1 more: press e", "not inside a Go module", "go.mod"} {
		if !strings.Contains(view, want) {
			t.Fatalf("empty view hides the load error or hint (missing %q):\n%s", want, view)
		}
	}
	if n := strings.Count(view, "\n") + 1; n != m.height {
		t.Fatalf("render is %d lines, want %d:\n%s", n, m.height, view)
	}
}

func TestSourceBlockWrapsLongLines(t *testing.T) {
	dir := t.TempDir()
	long := "// alpha beta gamma delta epsilon zeta eta theta"
	content := "package demo\n\n" + long + "\n"
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := []diag.Finding{{Rule: "x", Severity: diag.Low, File: "a.go", Line: 3}}
	m := newModel(Options{Findings: findings, Packages: 1, BaseDir: dir})

	out := ansi.Strip(m.sourceBlock(findings[0], 30))
	for _, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > 30 {
			t.Errorf("source line exceeds width 30 (%d): %q", w, line)
		}
	}
	if !strings.Contains(out, "     │ ") {
		t.Errorf("wrapped source has no aligned continuation gutter:\n%s", out)
	}
	for _, word := range strings.Fields(long) {
		if !strings.Contains(out, word) {
			t.Errorf("source lost word %q:\n%s", word, out)
		}
	}
}

func TestSourceUnavailable(t *testing.T) {
	m := newTestModel(t, sampleFindings(), 120, 30)
	m.syncDetail()
	if view := m.render(); !strings.Contains(view, "source unavailable") {
		t.Fatalf("missing file is not reported:\n%s", view)
	}
}

func TestFilterHidesEverything(t *testing.T) {
	findings := []diag.Finding{sampleFindings()[0]} // low only
	m := newTestModel(t, findings, 120, 30)
	pressText(m, "f") // high
	view := m.render()
	if !strings.Contains(view, "No findings match") {
		t.Fatalf("empty filter state is missing:\n%s", view)
	}
}

func TestRenderFitsTerminalWidth(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("word ", 40) + "end"
	content := "package demo\n\n// " + long + "\n\nfunc demo() { defer demo() }\n"
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := []diag.Finding{{
		Rule:       "deferinloop",
		Category:   diag.CategoryBug,
		Severity:   diag.Medium,
		Message:    strings.Repeat("long message text ", 20),
		Suggestion: strings.Repeat("suggested fix ", 20),
		File:       "a.go",
		Line:       3,
		Column:     1,
	}}
	for _, width := range []int{40, 70, 100, 120} {
		m := newModel(Options{Findings: findings, Packages: 1, Version: "test", BaseDir: dir})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		for _, line := range strings.Split(m.render(), "\n") {
			if w := lipgloss.Width(line); w > width {
				t.Errorf("width %d: rendered line is %d cells: %q", width, w, ansi.Strip(line))
			}
		}
	}
}

func TestCursorFollowsSeverityGroups(t *testing.T) {
	// Report order interleaves severities, as findings sorted by file do.
	findings := []diag.Finding{
		{Rule: "a", Severity: diag.Medium, File: "a.go", Line: 1, Message: "m1"},
		{Rule: "b", Severity: diag.Low, File: "a.go", Line: 2, Message: "l1"},
		{Rule: "c", Severity: diag.Medium, File: "b.go", Line: 1, Message: "m2"},
		{Rule: "d", Severity: diag.High, File: "c.go", Line: 1, Message: "h1"},
		{Rule: "e", Severity: diag.Low, File: "c.go", Line: 2, Message: "l2"},
		{Rule: "f", Severity: diag.Medium, File: "d.go", Line: 1, Message: "m3"},
	}
	m := newTestModel(t, findings, 120, 40)
	var got []string
	for i := 0; i < len(findings); i++ {
		f, _ := m.currentFinding()
		got = append(got, f.Message)
		pressText(m, "j")
	}
	want := []string{"h1", "m1", "m2", "m3", "l1", "l2"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("j visits %v, want %v", got, want)
	}
	// The highlighted row is the one the cursor names.
	lines, start, _ := m.listLines(80)
	if f, _ := m.currentFinding(); !strings.Contains(ansi.Strip(lines[start+1]), f.Message) {
		t.Fatalf("selected row %q does not show the current finding %q", ansi.Strip(lines[start+1]), f.Message)
	}
}
