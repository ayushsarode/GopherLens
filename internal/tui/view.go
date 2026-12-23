package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// Panes have no frame. Padding gives them room and a single hairline
// separates the list from the details. Every pane style spends exactly four
// columns and two rows on padding and separator, which the size helpers in
// model.go rely on.
func listPaneStyle(wide bool) lipgloss.Style {
	style := lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderForeground(borderColor)
	if wide {
		return style.Padding(1, 1, 1, 2).BorderRight(true)
	}
	return style.Padding(1, 2, 0, 2).BorderBottom(true)
}

func detailPaneStyle() lipgloss.Style {
	return lipgloss.NewStyle().Padding(1, 2)
}

func (m *model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	return view
}

func (m *model) render() string {
	if m.width < 24 || m.height < 10 {
		return "Terminal too small for the review UI (need at least 24x10)."
	}
	var body string
	switch {
	case m.help:
		body = m.helpView()
	case m.showErrors:
		body = m.errorsView()
	case len(m.all) == 0:
		body = m.emptyView()
	default:
		body = m.bodyView()
	}
	view := m.header() + "\n" + body + "\n" + m.statusBlock() + m.footer()
	if !m.color {
		// Lip Gloss keeps attributes such as bold under the Ascii profile,
		// so drop every escape sequence to match -no-color for the table.
		return ansi.Strip(view)
	}
	return view
}

func (m *model) bodyView() string {
	listWidth, listHeight := m.listPaneSize()
	detailWidth, detailHeight := m.detailPaneSize()
	list := listPaneStyle(m.wide()).
		Width(listWidth).
		Height(listHeight).
		Render(m.listContent(listWidth-4, listHeight-2))
	detail := detailPaneStyle().
		Width(detailWidth).
		Height(detailHeight).
		Render(m.detailContent(detailWidth-4, detailHeight-2))
	if m.wide() {
		return lipgloss.JoinHorizontal(lipgloss.Top, list, detail)
	}
	return lipgloss.JoinVertical(lipgloss.Left, list, detail)
}

func (m *model) header() string {
	sep := mutedStyle.Render("  ·  ")
	left := boldStyle.Render("gopherlens") + " " + mutedStyle.Render(m.version)
	if m.width >= 110 {
		if m.goVersion != "" {
			left += sep + mutedStyle.Render(m.goVersion)
		}
		if m.branch != "" {
			left += sep + mutedStyle.Render(m.branch)
		}
	}
	if n := len(m.loadErrs); n > 0 {
		left += sep + severityStyle(diag.High).Bold(true).
			Render(fmt.Sprintf("incomplete: %d package error(s)", n))
	}

	s := diag.Summarize(m.all)
	count := func(sev diag.Severity) string {
		n := s.BySeverity[sev.String()]
		style := mutedStyle
		if n > 0 {
			style = severityStyle(sev)
		}
		return style.Render(fmt.Sprintf("%d %s", n, sev))
	}
	pace := mutedStyle.Render(fmt.Sprintf("%s · %d pkgs", formatDuration(m.scanTime), m.packages))
	if m.rescanning {
		pace = accentStyle.Render(spinnerFrames[m.spinFrame%len(spinnerFrames)]) + " " + mutedStyle.Render("rescanning…")
	} else if m.aiBusy {
		pace = aiStyle.Render(spinnerFrames[m.spinFrame%len(spinnerFrames)]) + " " +
			mutedStyle.Render(fmt.Sprintf("generating AI fix · %.0fs", time.Since(m.aiStart).Seconds()))
	}
	if m.hidden > 0 && !m.rescanning && !m.aiBusy {
		pace += mutedStyle.Render(fmt.Sprintf(" · %d hidden", m.hidden))
	}
	right := pace +
		"    " + count(diag.High) + "  " + count(diag.Medium) + "  " + count(diag.Low)
	return joinSides(" "+left, right+" ", m.width)
}

func (m *model) footer() string {
	if m.confirming {
		return m.confirmFooter()
	}
	if m.aiBusy {
		left := " " + aiStyle.Render(spinnerFrames[m.spinFrame%len(spinnerFrames)]) + " " + textStyle.Render("generating AI fix…")
		return joinSides(left, hint("esc", "cancel")+"   "+hint("q", "quit")+" ", m.width)
	}
	// Hints are listed by priority. Fix actions come first because they are
	// what a review session is for; navigation is learned once. Whatever does
	// not fit is dropped whole, and ? and q always stay.
	var hints []string
	if f, ok := m.currentFinding(); ok {
		if f.Fix != nil {
			hints = append(hints, fixHint("a", "apply"))
		} else if m.aiFix != nil {
			hints = append(hints, hint("a", "ai fix"))
		}
	}
	if n := m.fixableInViewCount(); n > 1 {
		hints = append(hints, fixHint("A", fmt.Sprintf("apply all %d", n)))
	}
	hints = append(hints,
		hint("j/k", "move"),
		hint("/", "search"),
		hint("s", "severity"),
		hint("x", "fixable"),
	)
	if m.rescan != nil {
		hints = append(hints, hint("r", "rescan"))
	}
	if len(m.loadErrs) > 0 {
		hints = append(hints, hint("e", "errors"))
	}
	hints = append(hints,
		hint("tab", "focus"),
		hint("1-3", "tabs"),
		hint("o", "open"),
		hint("i", "ignore"),
		hint("y", "copy"),
	)
	tail := []string{hint("?", "help"), hint("q", "quit")}

	right := ""
	if m.status != "" && len(m.statusLines()) == 0 {
		right = accentStyle.Render(m.status) + " "
	} else if n := len(m.visible()); n > 0 {
		right = mutedStyle.Render(fmt.Sprintf("%d/%d", m.cursor+1, n)) + " "
	}

	const gap = "   "
	budget := m.width - lipgloss.Width(right) - 2
	for _, t := range tail {
		budget -= lipgloss.Width(t) + len(gap)
	}
	var kept []string
	for _, h := range hints {
		if w := lipgloss.Width(h) + len(gap); w <= budget {
			kept = append(kept, h)
			budget -= w
		}
	}
	left := " " + strings.Join(append(kept, tail...), gap)
	return joinSides(left, right, m.width)
}

// confirmFooter replaces the key hints while a y/n prompt is open, so the
// question and its two answers are the only things on the line.
func (m *model) confirmFooter() string {
	prompt := strings.TrimSuffix(m.status, " y/n")
	ask := severityStyle(diag.Medium).Bold(true).Render(" ? ") + textStyle.Render(prompt)
	keys := fixHint("y", "apply") + "   " + hint("n", "cancel") + " "
	return joinSides(ask, keys, m.width)
}

// statusLines wraps a status message that is too long to share the footer
// with the key hints. Short messages stay in the footer; long ones (such as
// AI error explanations) get their own full-width lines above it instead of
// being truncated mid-word.
func (m *model) statusLines() []string {
	if m.confirming || m.status == "" || lipgloss.Width(m.status) <= m.width/2 {
		return nil
	}
	return strings.Split(ansi.Wrap(m.status, max(1, m.width-2), ""), "\n")
}

func (m *model) statusRows() int { return len(m.statusLines()) }

func (m *model) statusBlock() string {
	lines := m.statusLines()
	if len(lines) == 0 {
		return ""
	}
	for i, ln := range lines {
		lines[i] = " " + accentStyle.Render(ln)
	}
	return strings.Join(lines, "\n") + "\n"
}

func (m *model) helpView() string {
	line := func(keys, desc string) string {
		return padRight(textStyle.Render(keys), 12) + mutedStyle.Render(desc)
	}
	lines := []string{
		heading("Keys"),
		"",
		line("j / k", "next / previous finding"),
		line("g / G", "first / last finding"),
		line("pgup/pgdn", "jump one page"),
		line("/", "search rule, file or message"),
		line("s / f", "cycle severity: all, medium and above, high"),
		line("x", "show only findings with an automatic fix"),
		line("1 / 2 / 3", "detail, diff and rule tabs"),
		line("tab", "switch list and detail focus"),
		line("i", "ignore the selected finding (this session)"),
		line("a", "apply the fix, or generate one with AI (GMICLOUD_API_KEY); confirms with y/n"),
		line("A", "apply every fix in view; confirms with y/n"),
		line("", "  narrow it first: / errorwrap then A fixes one rule"),
		line("r", "rescan with the original options"),
		line("y", "copy the suggestion (OSC 52)"),
		line("o", "open the finding in $EDITOR"),
		line("e", "list package errors (when the scan is incomplete)"),
		line("?", "close this help"),
		line("esc", "back: close overlay, clear search, filters, focus; then quit"),
		line("q", "quit"),
		"",
		mutedStyle.Render("With the detail pane focused, j/k scroll it."),
	}
	return m.panel(strings.Join(lines, "\n"))
}

func (m *model) errorsView() string {
	width := max(1, m.width-4)
	lines := []string{
		heading("Package errors") + mutedStyle.Render(fmt.Sprintf("  %d", len(m.loadErrs))),
		"",
		mutedStyle.Render(ansi.Wrap("These packages could not be loaded or type-checked, or a rule failed on them, so their results are missing. The scan exits with code 2.", width, "")),
		"",
	}
	for _, e := range m.loadErrs {
		lines = append(lines, errorLines(e, width)...)
	}
	if hint := loadErrorHint(m.loadErrs); hint != "" {
		lines = append(lines, "", mutedStyle.Render(ansi.Wrap(hint, width, "")))
	}
	lines = append(lines, "", mutedStyle.Render("Press e or esc to go back."))
	return m.panel(strings.Join(clipLines(lines, width, max(0, m.bodyHeight()-2)), "\n"))
}

// errorLines renders one package error as a ✗-prefixed, wrapped block.
func errorLines(e string, width int) []string {
	wrapped := strings.Split(ansi.Wrap(e, max(1, width-2), ""), "\n")
	out := make([]string, 0, len(wrapped))
	for i, ln := range wrapped {
		prefix := "  "
		if i == 0 {
			prefix = severityStyle(diag.High).Render("✗ ")
		}
		out = append(out, prefix+ln)
	}
	return out
}

// loadErrorHint turns the most common scan-side failure into a next step.
func loadErrorHint(errs []string) string {
	for _, e := range errs {
		if strings.Contains(e, "go.mod file not found") || strings.Contains(e, "does not contain main module") {
			return "This directory is not inside a Go module: run the scan from your project root (the directory with go.mod)."
		}
	}
	return ""
}

func (m *model) emptyView() string {
	s := diag.Summarize(m.all)
	title := fixStyle.Bold(true).Render("No findings")
	if len(m.loadErrs) > 0 {
		title = severityStyle(diag.Medium).Bold(true).
			Render(fmt.Sprintf("No findings in the analyzed packages, but %d package error(s): press e", len(m.loadErrs)))
	}
	lines := []string{
		title,
		"",
		mutedStyle.Render(fmt.Sprintf("%d package(s) analyzed: %d high, %d medium, %d low",
			m.packages,
			s.BySeverity[diag.High.String()],
			s.BySeverity[diag.Medium.String()],
			s.BySeverity[diag.Low.String()])),
	}
	// Surface the cause right here: a cryptic load error hidden behind "press
	// e" reads like a broken tool rather than a wrong working directory.
	if len(m.loadErrs) > 0 {
		lines = append(lines, "")
		lines = append(lines, errorLines(m.loadErrs[0], max(1, m.width-4))...)
		if n := len(m.loadErrs) - 1; n > 0 {
			lines = append(lines, mutedStyle.Render(fmt.Sprintf("  … %d more: press e", n)))
		}
		if hint := loadErrorHint(m.loadErrs); hint != "" {
			lines = append(lines, "", mutedStyle.Render(ansi.Wrap(hint, max(1, m.width-4), "")))
		}
	}
	lines = append(lines, "", mutedStyle.Render("Press q to quit."))
	return m.panel(strings.Join(clipLines(lines, max(1, m.width-4), max(0, m.bodyHeight()-2)), "\n"))
}

func (m *model) panel(content string) string {
	return detailPaneStyle().
		Width(m.width).
		Height(m.bodyHeight()).
		Render(content)
}

// joinSides places left and right on one line of the given width, trimming
// the left side first because the right side carries counts.
func joinSides(left, right string, width int) string {
	if lipgloss.Width(right) > width-1 {
		right = ansi.Truncate(right, max(0, width-1), "")
	}
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		left = ansi.Truncate(left, max(0, width-lipgloss.Width(right)-1), "…")
		gap = max(1, width-lipgloss.Width(left)-lipgloss.Width(right))
	}
	return left + strings.Repeat(" ", gap) + right
}

// clipLines fixes a block of lines to exactly width x height, truncating with
// an ellipsis and padding with blanks.
func clipLines(lines []string, width, height int) []string {
	if height < 0 {
		height = 0
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, max(0, width), "…")
	}
	return lines
}
