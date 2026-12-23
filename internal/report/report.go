// Package report renders findings as text, an aligned table or JSON.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// ToolName is the canonical name written into machine-readable output.
const ToolName = "gopherlens"

// JSONDocument is the machine-readable output written by WriteJSON.
type JSONDocument struct {
	Tool       string         `json:"tool"`
	Version    string         `json:"version"`
	Packages   int            `json:"packages"`
	LoadErrors []string       `json:"loadErrors,omitempty"`
	Findings   []diag.Finding `json:"findings"`
	Summary    diag.Summary   `json:"summary"`
}

// WriteJSON writes findings and any package errors as a single, indented JSON document.
func WriteJSON(w io.Writer, findings []diag.Finding, version string, packages int, loadErrors ...string) error {
	if findings == nil {
		findings = []diag.Finding{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	doc := JSONDocument{
		Tool:       ToolName,
		Version:    version,
		Packages:   packages,
		LoadErrors: loadErrors,
		Findings:   findings,
		Summary:    diag.Summarize(findings),
	}
	return enc.Encode(doc)
}

// WriteText writes one line per finding followed by an indented suggestion.
func WriteText(w io.Writer, findings []diag.Finding, color bool) error {
	for _, f := range findings {
		severity := f.Severity.String()
		if color {
			severity = colorize(f.Severity)
		}
		if _, err := fmt.Fprintf(w, "%s:%d:%d: %s: %s [%s]\n", f.File, f.Line, f.Column, severity, f.Message, f.Rule); err != nil {
			return err
		}
		if f.Suggestion != "" {
			if _, err := fmt.Fprintf(w, "    suggestion: %s\n", f.Suggestion); err != nil {
				return err
			}
		}
	}
	return nil
}

// WriteTable uses the output terminal's width, or a stable width for pipes and files.
func WriteTable(w io.Writer, findings []diag.Finding, color bool) error {
	width := 120
	if f, ok := w.(*os.File); ok {
		if cols, _, err := term.GetSize(f.Fd()); err == nil && cols > 0 {
			width = cols
		}
	}
	return writeTable(w, findings, color, width)
}

func writeTable(w io.Writer, findings []diag.Finding, color bool, width int) error {
	if len(findings) == 0 {
		return nil
	}

	heading, border := lipgloss.NewStyle(), lipgloss.NewStyle()
	if color {
		heading = heading.Bold(true).Foreground(lipgloss.Cyan)
		border = border.Foreground(lipgloss.BrightBlack)
	}
	grid := table.New().Border(lipgloss.RoundedBorder()).BorderStyle(border).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return heading.Padding(0, 1)
			}
			return lipgloss.NewStyle().Padding(0, 1)
		})

	locations := make([]string, len(findings))
	locWidth, ruleWidth := len("LOCATION"), len("RULE")
	for i, f := range findings {
		locations[i] = fmt.Sprintf("%s:%d:%d", f.File, f.Line, f.Column)
		locWidth = max(locWidth, lipgloss.Width(locations[i]))
		ruleWidth = max(ruleWidth, lipgloss.Width(f.Rule))
	}

	// Reserve five vertical borders and two spaces per cell. Wrap only the
	// message so file:line:column stays intact for terminal links.
	messageWidth := width - locWidth - len("SEVERITY") - ruleWidth - (5 + 4*2)
	stacked := messageWidth < 24
	if stacked {
		grid.Headers("FINDINGS").BorderRow(true).Width(max(width, 12))
	} else {
		grid.Headers("LOCATION", "SEVERITY", "RULE", "MESSAGE")
	}
	for i, f := range findings {
		severity := f.Severity.String()
		if color {
			severity = colorize(f.Severity)
		}
		if stacked {
			grid.Row(locations[i] + "\n" + severity + "  " + f.Rule + "\n" + f.Message)
		} else {
			grid.Row(locations[i], severity, f.Rule, ansi.Wrap(f.Message, messageWidth, ""))
		}
	}
	if _, err := fmt.Fprintln(w, grid.Render()); err != nil {
		return err
	}

	seen := make(map[string]bool)
	for _, f := range findings {
		if f.Suggestion == "" || seen[f.Rule] {
			continue
		}
		if len(seen) == 0 {
			if _, err := fmt.Fprintln(w, "\n"+heading.Render("Suggestions:")); err != nil {
				return err
			}
		}
		seen[f.Rule] = true
		indent := ruleWidth + 4
		prefix := "  " + heading.Width(ruleWidth).Render(f.Rule) + "  "
		if width-indent < 20 {
			indent = 4
			prefix = "  " + heading.Render(ansi.Wrap(f.Rule, max(1, width-2), "")) + "\n    "
		}
		body := ansi.Wrap(f.Suggestion, max(1, width-indent), "")
		body = strings.ReplaceAll(body, "\n", "\n"+strings.Repeat(" ", indent))
		if _, err := fmt.Fprintln(w, prefix+body); err != nil {
			return err
		}
	}
	return nil
}

// WriteSummary prints an aggregate line.
func WriteSummary(w io.Writer, findings []diag.Finding, packages int) error {
	s := diag.Summarize(findings)
	_, err := fmt.Fprintf(w, "\n%d package(s) analyzed: %d finding(s) in %d file(s): %d high, %d medium, %d low\n",
		packages,
		s.Findings,
		s.Files,
		s.BySeverity[diag.High.String()],
		s.BySeverity[diag.Medium.String()],
		s.BySeverity[diag.Low.String()],
	)
	return err
}

func colorize(s diag.Severity) string {
	switch s {
	case diag.High:
		return "\x1b[31m" + s.String() + "\x1b[0m"
	case diag.Medium:
		return "\x1b[33m" + s.String() + "\x1b[0m"
	default:
		return "\x1b[36m" + s.String() + "\x1b[0m"
	}
}

// IsTerminal reports whether w refers to a terminal. The CLI uses it to
// enable color only when it makes sense.
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}
