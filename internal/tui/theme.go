package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// The palette is deliberately small: plain text, one muted grey, one accent
// for focus and selection, and a hue per severity. Structure comes from
// spacing and weight rather than boxes and badges, so the colors that remain
// carry meaning.
var (
	accentColor     = lipgloss.Color("#7aa2f7")
	suggestionColor = lipgloss.Color("#9ece6a")
	highColor       = lipgloss.Color("#f7768e")
	mediumColor     = lipgloss.Color("#e0af68")
	lowColor        = lipgloss.Color("#7dcfff")
	keywordColor    = lipgloss.Color("#bb9af7")
	textColor       = lipgloss.Color("#c0caf5")
	mutedColor      = lipgloss.Color("#828bb8")
	borderColor     = lipgloss.Color("#3b4261")
	targetBG        = lipgloss.Color("#3b2330")

	textStyle   = lipgloss.NewStyle().Foreground(textColor)
	boldStyle   = lipgloss.NewStyle().Bold(true).Foreground(textColor)
	dimStyle    = lipgloss.NewStyle().Faint(true)
	mutedStyle  = lipgloss.NewStyle().Foreground(mutedColor)
	accentStyle = lipgloss.NewStyle().Foreground(accentColor)
	fixStyle    = lipgloss.NewStyle().Foreground(suggestionColor)
	aiStyle     = lipgloss.NewStyle().Foreground(keywordColor)
)

func severityColor(s diag.Severity) color.Color {
	switch s {
	case diag.High:
		return highColor
	case diag.Medium:
		return mediumColor
	default:
		return lowColor
	}
}

func severityStyle(s diag.Severity) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(severityColor(s))
}

// heading is a section title: bold text, no icon, no rule.
func heading(label string) string {
	return boldStyle.Render(label)
}

// hint pairs a key with a muted description for the footer.
func hint(keys, label string) string {
	return textStyle.Render(keys) + " " + mutedStyle.Render(label)
}

// fixHint is a footer hint for a fix action, keyed in the fix color.
func fixHint(keys, label string) string {
	return fixStyle.Bold(true).Render(keys) + " " + mutedStyle.Render(label)
}

// fit shortens plain or styled text to width, using an ellipsis.
func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// formatDuration prints scan time compactly.
func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "0.00s"
	}
	if d < time.Minute {
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
	minutes := int(d / time.Minute)
	seconds := int((d % time.Minute) / time.Second)
	return fmt.Sprintf("%dm%02ds", minutes, seconds)
}

// padRight pads a styled string to width using its visible width.
func padRight(s string, width int) string {
	if gap := width - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s + " "
}
