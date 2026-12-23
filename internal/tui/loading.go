package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// aiPanel fills the detail pane while an AI fix is being generated: what is
// being fixed, by which model, how long it has taken, and how to back out.
// It is redrawn on every spinner tick, so the bar and the clock move.
func (m *model) aiPanel(width, height int) string {
	if m.aiIndex >= len(m.all) {
		return ""
	}
	f := m.all[m.aiIndex]
	spin := accentStyle.Bold(true).Render(spinnerFrames[m.spinFrame%len(spinnerFrames)])
	elapsed := time.Since(m.aiStart)

	model := m.aiModel
	if model == "" {
		model = "AI model"
	}
	lines := []string{
		spin + "  " + boldStyle.Render("Generating a fix with AI"),
		"   " + mutedStyle.Render(fit(model, max(1, width-3))),
		"",
		"   " + progressBar(m.spinFrame, min(36, max(8, width-14))) + "  " + textStyle.Render(fmt.Sprintf("%.1fs", elapsed.Seconds())),
		"",
		"   " + boldStyle.Render(f.Rule) + "  " + mutedStyle.Render(fitLeft(fmt.Sprintf("%s:%d", f.File, f.Line), max(1, width-6-len(f.Rule)))),
		"   " + textStyle.Render(fit(f.Message, max(1, width-3))),
		"",
		"   " + mutedStyle.Render(aiStage(elapsed)),
		"",
	}
	note := "The file and this finding are sent to the model. Nothing is written until you review the diff and confirm with y."
	for _, ln := range strings.Split(ansi.Wrap(note, max(1, width-3), ""), "\n") {
		lines = append(lines, "   "+mutedStyle.Render(ln))
	}
	lines = append(lines, "", "   "+boldStyle.Render("esc")+" "+mutedStyle.Render("cancel"))
	return strings.Join(clipLines(lines, width, height), "\n")
}

// aiStage gives the wait a sense of progress. The request is one call, so
// these are honest phases by elapsed time rather than reported steps.
func aiStage(elapsed time.Duration) string {
	switch {
	case elapsed < 2*time.Second:
		return "sending the file and finding…"
	case elapsed < 20*time.Second:
		return "waiting for the model to write a patch…"
	case elapsed < 60*time.Second:
		return "still working; larger files take longer…"
	default:
		return "this is taking a while; esc cancels, the limit is 2 minutes"
	}
}

// progressBar draws an indeterminate bar: a short block that sweeps back
// and forth, since the model reports no real progress.
func progressBar(frame, width int) string {
	const block = 6
	if width <= block {
		return accentStyle.Render(strings.Repeat("━", width))
	}
	span := width - block
	pos := frame % (2 * span)
	if pos > span {
		pos = 2*span - pos
	}
	return mutedStyle.Render(strings.Repeat("─", pos)) +
		accentStyle.Bold(true).Render(strings.Repeat("━", block)) +
		mutedStyle.Render(strings.Repeat("─", span-pos))
}
