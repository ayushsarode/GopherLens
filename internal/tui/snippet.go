package tui

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

const (
	// snippetRadius is how many context lines surround the reported line.
	snippetRadius = 4
	// snippetPrefixWidth is the width of "› " plus the line-number gutter.
	snippetPrefixWidth = 9
)

// sourceLines returns the file's lines, reading and caching them on first use.
// A failed read is cached as nil so a missing file never blocks navigation.
func (m *model) sourceLines(f diag.Finding) ([]string, bool) {
	lines, ok := m.snippets[f.File]
	if !ok {
		path := f.File
		if !filepath.IsAbs(path) {
			path = filepath.Join(m.baseDir, path)
		}
		if data, err := os.ReadFile(path); err == nil {
			lines = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		}
		m.snippets[f.File] = lines
	}
	return lines, lines != nil
}

// sourceBlock renders the snippet with line numbers, a highlighted target line
// and syntax colouring. Code is wrapped to the available width so it never
// spills past the pane.
func (m *model) sourceBlock(f diag.Finding, innerWidth int) string {
	lines, ok := m.sourceLines(f)
	if !ok {
		return dimStyle.Render("source unavailable")
	}
	if f.Line < 1 || f.Line > len(lines) {
		return dimStyle.Render("line out of range")
	}

	start := max(1, f.Line-snippetRadius)
	end := min(len(lines), f.Line+snippetRadius)
	codeWidth := max(1, innerWidth-snippetPrefixWidth)
	var b strings.Builder
	for n := start; n <= end; n++ {
		raw := strings.ReplaceAll(lines[n-1], "\t", "    ")
		target := n == f.Line
		var bg color.Color
		if target {
			bg = targetBG
		}
		on := func(style lipgloss.Style) lipgloss.Style {
			if bg != nil {
				return style.Background(bg)
			}
			return style
		}
		gutter := on(mutedStyle)
		for i, part := range strings.Split(ansi.Wrap(raw, codeWidth, ""), "\n") {
			switch {
			case i == 0 && target:
				b.WriteString(on(severityStyle(f.Severity).Bold(true)).Render("›") + on(lipgloss.NewStyle()).Render(" "))
				b.WriteString(on(severityStyle(f.Severity)).Render(fmt.Sprintf("%4d │ ", n)))
			case i == 0:
				b.WriteString("  " + gutter.Faint(true).Render(fmt.Sprintf("%4d │ ", n)))
			default:
				// Continuation lines keep the gutter aligned without faking a
				// line number.
				b.WriteString(on(lipgloss.NewStyle()).Render("  ") + gutter.Faint(true).Render("     │ "))
			}
			b.WriteString(highlightLine(part, bg))
			if target {
				if pad := codeWidth - lipgloss.Width(part); pad > 0 {
					b.WriteString(on(lipgloss.NewStyle()).Render(strings.Repeat(" ", pad)))
				}
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// highlightLine colours a single Go source line. A non-nil bg is applied to
// every token so highlighted rows keep a continuous background.
func highlightLine(line string, bg color.Color) string {
	var b strings.Builder
	for _, tok := range tokenizeGo(line) {
		style := tokenStyle(tok.kind)
		if bg != nil {
			style = style.Background(bg)
		}
		b.WriteString(style.Render(tok.text))
	}
	return b.String()
}

func tokenStyle(kind goTokenKind) lipgloss.Style {
	switch kind {
	case tokKeyword:
		return lipgloss.NewStyle().Foreground(keywordColor)
	case tokType:
		return lipgloss.NewStyle().Foreground(lowColor)
	case tokString:
		return lipgloss.NewStyle().Foreground(suggestionColor)
	case tokComment:
		return lipgloss.NewStyle().Faint(true)
	case tokNumber:
		return lipgloss.NewStyle().Foreground(mediumColor)
	default:
		return lipgloss.NewStyle()
	}
}
