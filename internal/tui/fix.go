package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/diff"
	"github.com/ayushsarode/gopherlens/internal/fix"
	"github.com/charmbracelet/x/ansi"
)

// spinnerFrames animates the in-TUI rescan indicator.
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type rescanTickMsg struct{}

type rescanDoneMsg struct {
	result ScanResult
	err    error
}

func spinTick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return rescanTickMsg{} })
}

func (m *model) absPath(file string) string {
	if filepath.IsAbs(file) {
		return file
	}
	return filepath.Join(m.baseDir, file)
}

// fixPreview computes the patched content for a finding's fix against the
// file as it is right now, so the DIFF tab and the apply action always agree.
func (m *model) fixPreview(f diag.Finding) ([]byte, []byte, error) {
	content, err := os.ReadFile(m.absPath(f.File))
	if err != nil {
		return nil, nil, err
	}
	patched, err := fix.Apply(content, f.Fix)
	if err != nil {
		return nil, nil, err
	}
	return content, patched, nil
}

// startApply asks for confirmation before touching the file. The preview is
// validated up front so the prompt never promises a patch that cannot apply.
// Findings without a deterministic fix go to the AI assistant when one is
// configured; its result still needs a separate apply confirmation.
func (m *model) startApply() tea.Cmd {
	f, ok := m.currentFinding()
	if !ok {
		return nil
	}
	if f.Fix == nil {
		if m.aiFix != nil {
			return m.startAIFix()
		}
		m.status = "no automatic fix for this rule"
		return nil
	}
	if _, _, err := m.fixPreview(f); err != nil {
		m.status = "cannot apply: " + err.Error()
		return nil
	}
	m.confirming = true
	m.status = fmt.Sprintf("apply fix to %s:%d? y/n", f.File, f.Line)
	return nil
}

type aiFixDoneMsg struct {
	seq   int
	index int
	fix   *diag.Fix
	err   error
}

// startAIFix asks the configured model for a patch for the selected finding.
// Keys stay locked until the answer arrives; the patch is then shown in the
// Diff tab for review.
func (m *model) startAIFix() tea.Cmd {
	if m.aiFix == nil || m.aiBusy {
		return nil
	}
	vis := m.visible()
	if len(vis) == 0 {
		return nil
	}
	idx := vis[m.cursor]
	f := m.all[idx]
	ctx, cancel := context.WithCancel(context.Background())
	m.aiBusy = true
	m.aiCancel = cancel
	m.aiSeq++
	m.aiIndex = idx
	m.aiStart = time.Now()
	m.spinFrame = 0
	m.status = ""
	aiFix, seq := m.aiFix, m.aiSeq
	return tea.Batch(
		func() tea.Msg {
			fx, err := aiFix(ctx, f)
			return aiFixDoneMsg{seq: seq, index: idx, fix: fx, err: err}
		},
		spinTick(),
	)
}

// endAI clears the in-flight request state.
func (m *model) endAI() {
	if m.aiCancel != nil {
		m.aiCancel()
	}
	m.aiBusy = false
	m.aiCancel = nil
}

// cancelAI abandons the request in flight. The HTTP call is cancelled
// through its context, and a late answer is dropped by its sequence number.
func (m *model) cancelAI() {
	if m.aiBusy {
		m.aiSeq++
		m.endAI()
	}
}

func (m *model) confirmApply() tea.Cmd {
	m.confirming = false
	f, ok := m.currentFinding()
	if !ok || f.Fix == nil {
		return nil
	}
	_, patched, err := m.fixPreview(f)
	if err != nil {
		m.status = "cannot apply: " + err.Error()
		return nil
	}
	if err := fix.Write(m.absPath(f.File), patched); err != nil {
		m.status = "apply failed: " + err.Error()
		return nil
	}
	delete(m.snippets, f.File)
	m.applyNote = "fix applied to " + f.File
	cmd := m.startRescan()
	if cmd == nil {
		m.status = m.applyNote
		m.applyNote = ""
		m.syncDetail()
	}
	return cmd
}

// fileFixes groups the fixes destined for one file.
type fileFixes struct {
	file  string
	fixes []*diag.Fix
}

// fixableInView groups the visible findings that carry a fix by file, in
// report order. Bulk apply respects the current search, severity filter and
// session ignores: it only touches what the user can see.
func (m *model) fixableInView() []fileFixes {
	at := make(map[string]int)
	var out []fileFixes
	for _, i := range m.visible() {
		f := m.all[i]
		if f.Fix == nil {
			continue
		}
		if j, ok := at[f.File]; ok {
			out[j].fixes = append(out[j].fixes, f.Fix)
		} else {
			at[f.File] = len(out)
			out = append(out, fileFixes{file: f.File, fixes: []*diag.Fix{f.Fix}})
		}
	}
	return out
}

// fixableInViewCount is the number of visible findings that carry a fix.
func (m *model) fixableInViewCount() int {
	n := 0
	for _, i := range m.visible() {
		if m.all[i].Fix != nil {
			n++
		}
	}
	return n
}

// isAIFix reports whether the finding's current fix came from the AI.
func (m *model) isAIFix(f diag.Finding) bool { return f.Fix != nil && m.aiFixed[f.Fix] }

func (m *model) aiFixesInView() int {
	n := 0
	for _, i := range m.visible() {
		if m.isAIFix(m.all[i]) {
			n++
		}
	}
	return n
}

// fixRuleBreakdown summarizes the fixes in view by rule, most first, for the
// apply-all confirmation: "errorwrap 8, ioutil 3".
func (m *model) fixRuleBreakdown() string {
	counts := map[string]int{}
	var order []string
	for _, i := range m.visible() {
		f := m.all[i]
		if f.Fix == nil {
			continue
		}
		if counts[f.Rule] == 0 {
			order = append(order, f.Rule)
		}
		counts[f.Rule]++
	}
	sort.SliceStable(order, func(a, b int) bool { return counts[order[a]] > counts[order[b]] })
	parts := make([]string, len(order))
	for i, r := range order {
		parts[i] = fmt.Sprintf("%s %d", r, counts[r])
	}
	return strings.Join(parts, ", ")
}

// startApplyAll offers every fix in the current view at once. Generating new
// AI fixes stays per-finding: a bulk request would be slow, costly and
// unreviewed. Fixes already attached (deterministic or AI-generated) apply.
func (m *model) startApplyAll() tea.Cmd {
	groups := m.fixableInView()
	n := 0
	for _, g := range groups {
		n += len(g.fixes)
	}
	if n == 0 {
		if m.aiFix != nil {
			m.status = "no automatic fixes in view; press a on a finding to ask AI"
		} else {
			m.status = "no automatic fixes in view"
		}
		return nil
	}
	m.confirming = true
	m.applyAll = true
	m.status = fmt.Sprintf("apply %d fix(es) across %d file(s) (%s)? y/n", n, len(groups), m.fixRuleBreakdown())
	if ai := m.aiFixesInView(); ai > 0 {
		m.status = fmt.Sprintf("apply %d fix(es) across %d file(s) (%s; %d AI-generated)? y/n", n, len(groups), m.fixRuleBreakdown(), ai)
	}
	return nil
}

func (m *model) confirmApplyAll() tea.Cmd {
	m.confirming = false
	m.applyAll = false
	applied, written, total := 0, 0, 0
	var firstErr error
	for _, g := range m.fixableInView() {
		total += len(g.fixes)
		path := m.absPath(g.file)
		content, err := os.ReadFile(path)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		patched, n := fix.ApplyAll(content, g.fixes)
		if n == 0 {
			continue
		}
		if err := fix.Write(path, patched); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		delete(m.snippets, g.file)
		applied += n
		written++
	}
	if applied == 0 {
		if firstErr != nil {
			m.status = "apply failed: " + firstErr.Error()
		} else {
			m.status = "no fixes could be applied (stale or overlapping edits); press r to rescan"
		}
		return nil
	}
	m.applyNote = fmt.Sprintf("applied %d fix(es) across %d file(s)", applied, written)
	if skipped := total - applied; skipped > 0 {
		m.applyNote += fmt.Sprintf(" · %d skipped (stale or overlapping)", skipped)
	}
	cmd := m.startRescan()
	if cmd == nil {
		m.status = m.applyNote
		m.applyNote = ""
		m.syncDetail()
	}
	return cmd
}

func (m *model) startRescan() tea.Cmd {
	if m.rescan == nil {
		m.status = "rescan is not available in this session"
		return nil
	}
	if m.rescanning || m.aiBusy {
		return nil
	}
	m.rescanning = true
	m.spinFrame = 0
	rescan := m.rescan
	return tea.Batch(
		func() tea.Msg {
			r, err := rescan()
			return rescanDoneMsg{result: r, err: err}
		},
		spinTick(),
	)
}

// adoptScan replaces the session's findings after a rescan. The selection
// stays on the same finding when it still exists, and otherwise near where
// the user was. Session ignores are reset: they refer to the old scan.
func (m *model) adoptScan(r ScanResult) {
	prev, hadPrev := m.currentFinding()
	prevCursor := m.cursor
	m.all = r.Findings
	m.haystack = buildHaystack(r.Findings)
	m.loadErrs = r.LoadErrors
	m.packages = r.Packages
	m.hidden = r.Suppressed + r.Baselined
	if r.ScanTime > 0 {
		m.scanTime = r.ScanTime
	}
	m.ignored = make(map[int]bool)
	m.aiFixed = make(map[*diag.Fix]bool)
	m.snippets = make(map[string][]string)
	m.visValid = false
	vis := m.visible()
	m.cursor = min(prevCursor, max(0, len(vis)-1))
	if hadPrev {
		for pos, idx := range vis {
			f := m.all[idx]
			if f.File == prev.File && f.Rule == prev.Rule && f.Line == prev.Line {
				m.cursor = pos
				break
			}
		}
	}
	m.offset = 0
	m.syncDetail()
	note := m.applyNote
	m.applyNote = ""
	if note != "" {
		m.status = fmt.Sprintf("%s · %d finding(s) remain", note, len(m.all))
	} else {
		m.status = fmt.Sprintf("rescan complete: %d finding(s)", len(m.all))
	}
}

// renderHunks draws diff hunks with red deletions, green insertions and muted
// context, in the palette's existing severity colors.
func renderHunks(hunks []diff.Hunk, width int) string {
	var lines []string
	for i, h := range hunks {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, mutedStyle.Render(fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines)))
		// The gutter shows the new line number for kept and added lines and
		// the old one for removed lines, so it matches the file you open.
		oldLine, newLine := h.OldStart, h.NewStart
		for _, op := range h.Ops {
			text := strings.ReplaceAll(op.Text, "\t", "    ")
			var n int
			switch op.Kind {
			case diff.Delete:
				n = oldLine
				oldLine++
			case diff.Insert:
				n = newLine
				newLine++
			default:
				n = newLine
				oldLine++
				newLine++
			}
			gutter := dimStyle.Render(fmt.Sprintf("%4d ", n))
			rest := max(1, width-5)
			switch op.Kind {
			case diff.Insert:
				lines = append(lines, gutter+fixStyle.Render(fit("+ "+text, rest)))
			case diff.Delete:
				lines = append(lines, gutter+severityStyle(diag.High).Render(fit("- "+text, rest)))
			default:
				lines = append(lines, gutter+mutedStyle.Render(fit("  "+text, rest)))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// staleNotice explains why a patch cannot be shown or applied right now.
func staleNotice(err error, width int) string {
	msg := "cannot show patch: " + err.Error()
	if errors.Is(err, fix.ErrStale) {
		msg = "File changed since the scan. Press r to rescan and refresh the patch."
	}
	return mutedStyle.Render(ansi.Wrap(msg, max(1, width), ""))
}
