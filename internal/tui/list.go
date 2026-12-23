package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// paneTitle is accented when its pane has focus; that is the only focus cue
// besides the selection bar, so the frame itself can stay quiet.
func paneTitle(label string, focused bool) string {
	if focused {
		return accentStyle.Bold(true).Render(label)
	}
	return boldStyle.Render(label)
}

func (m *model) findingsCaption() string {
	return paneTitle("Findings", m.focus == listPane) + mutedStyle.Render(fmt.Sprintf("  %d", len(m.visible())))
}

func (m *model) searchLine(width int) string {
	switch {
	case m.query != "":
		line := accentStyle.Render("/ ") + textStyle.Render(m.query)
		if m.searching {
			line += accentStyle.Render("▏")
		}
		return fit(line, width)
	case m.searching:
		return fit(accentStyle.Render("/ ")+mutedStyle.Render("type to filter…"), width)
	default:
		return fit(mutedStyle.Render("/ search"), width)
	}
}

func (m *model) chipLine(width int) string {
	counts := map[diag.Severity]int{}
	for _, f := range m.all {
		counts[f.Severity]++
	}
	chip := func(label string, n int, active bool) string {
		text := fmt.Sprintf("%s %d", label, n)
		if active {
			return accentStyle.Bold(true).Underline(true).Render(text)
		}
		return mutedStyle.Render(text)
	}
	chips := []string{
		chip("all", len(m.all), m.severity == 0),
		chip("medium+", counts[diag.Medium]+counts[diag.High], m.severity == diag.Medium),
		chip("high", counts[diag.High], m.severity == diag.High),
	}
	// The fixable toggle combines with the severity chips, so it sits apart
	// and is drawn in the fix color rather than the accent.
	fixable := fmt.Sprintf("✦ fixable %d", m.fixCount())
	switch {
	case m.fixableOnly:
		fixable = fixStyle.Bold(true).Underline(true).Render(fixable)
	case m.fixCount() > 0:
		fixable = fixStyle.Render(fixable)
	default:
		fixable = mutedStyle.Render(fixable)
	}
	chips = append(chips, mutedStyle.Render("│"), fixable)
	return fit(strings.Join(chips, "   "), width)
}

func (m *model) listTopLines(width, height int) []string {
	top := []string{m.findingsCaption()}
	if height >= 8 {
		top = append(top, m.searchLine(width))
	}
	if height >= 10 {
		top = append(top, m.chipLine(width))
	}
	if len(top) > 1 {
		top = append(top, "")
	}
	return top
}

func (m *model) listContent(width, height int) string {
	top := m.listTopLines(width, height)
	rows := max(1, height-len(top))
	lines := append([]string{}, top...)
	lines = append(lines, strings.Split(m.listViewport(width, rows), "\n")...)
	return strings.Join(clipLines(lines, width, height), "\n")
}

func (m *model) listViewport(width, rows int) string {
	lines, selStart, selEnd := m.listLines(width)
	if len(lines) == 0 {
		out := []string{mutedStyle.Render("No findings match the current filter.")}
		return strings.Join(clipLines(out, width, rows), "\n")
	}
	rows = max(1, rows)
	if selStart >= 0 {
		if selStart < m.offset {
			m.offset = selStart
		}
		if selEnd > m.offset+rows {
			m.offset = selEnd - rows
		}
	}
	m.offset = max(0, min(m.offset, max(0, len(lines)-rows)))
	window := lines[m.offset:min(len(lines), m.offset+rows)]
	return strings.Join(clipLines(window, width, rows), "\n")
}

// listLines renders every visible finding, grouped by descending severity,
// and reports the line range occupied by the selected row so the viewport can
// keep it on screen.
func (m *model) listLines(width int) (lines []string, selStart, selEnd int) {
	vis := m.visible()
	groups := []diag.Severity{diag.High, diag.Medium, diag.Low}
	bySeverity := map[diag.Severity][]int{}
	for pos, index := range vis {
		sev := m.all[index].Severity
		bySeverity[sev] = append(bySeverity[sev], pos)
	}
	selStart, selEnd = -1, -1
	for _, sev := range groups {
		positions := bySeverity[sev]
		if len(positions) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, severityStyle(sev).Bold(true).Render(sev.String())+
			mutedStyle.Render(fmt.Sprintf("  %d", len(positions))), "")
		for i, pos := range positions {
			row := m.row(m.all[vis[pos]], width, pos == m.cursor)
			if pos == m.cursor {
				selStart = len(lines)
				selEnd = selStart + len(row)
			}
			lines = append(lines, row...)
			if i < len(positions)-1 {
				lines = append(lines, "")
			}
		}
	}
	return lines, selStart, selEnd
}

// row is two lines: rule and location, then the message. The selected row
// gets a bar in the gutter and brighter text; nothing else changes, so the
// list does not jump as the cursor moves.
func (m *model) row(f diag.Finding, width int, selected bool) []string {
	marker, markerStyle := "", fixStyle
	switch {
	case m.aiBusy && m.aiIndex < len(m.all) && sameFinding(m.all[m.aiIndex], f):
		marker, markerStyle = " "+spinnerFrames[m.spinFrame%len(spinnerFrames)]+" ai", aiStyle
	case m.isAIFix(f):
		marker, markerStyle = " ◆ ai", aiStyle
	case f.Fix != nil:
		marker = " ✦"
	}
	gutter := "  "
	label := f.Rule + marker
	rule, msg := textStyle.Render(f.Rule), mutedStyle
	if selected {
		bar := mutedStyle
		if m.focus == listPane {
			bar = accentStyle
		}
		gutter = bar.Render("▌") + " "
		rule, msg = boldStyle.Render(f.Rule), textStyle
	}
	rule += markerStyle.Render(marker)
	inner := max(1, width-2)
	locWidth := max(1, inner-lipgloss.Width(label)-2)
	loc := mutedStyle.Render(fitLeft(fmt.Sprintf("%s:%d", f.File, f.Line), locWidth))
	return []string{
		gutter + joinSides(rule, loc, inner),
		gutter + msg.Render(fit(f.Message, inner)),
	}
}

func sameFinding(a, b diag.Finding) bool {
	return a.File == b.File && a.Line == b.Line && a.Column == b.Column && a.Rule == b.Rule && a.Message == b.Message
}
