package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/diff"
	"github.com/ayushsarode/gopherlens/internal/rules"
)

func (m *model) detailContent(width, height int) string {
	if m.aiBusy {
		return strings.Join(clipLines(strings.Split(m.aiPanel(width, height), "\n"), width, height), "\n")
	}
	var lines []string
	if detailHasTabs(height) {
		lines = append(lines, m.tabsLine(width), "")
	}
	body := strings.Split(m.detail.View(), "\n")
	lines = append(lines, clipLines(body, width, m.bodyRows(height))...)
	return strings.Join(clipLines(lines, width, height), "\n")
}

func (m *model) detailBody(f diag.Finding, width int) string {
	switch m.tab {
	case tabDiff:
		return m.diffBody(f, width)
	case tabRule:
		return m.ruleBody(f, width)
	default:
		return m.mainBody(f, width)
	}
}

func (m *model) mainBody(f diag.Finding, width int) string {
	var b strings.Builder
	b.WriteString(m.titleLine(f, width))
	b.WriteString("\n")
	b.WriteString(mutedStyle.Render(fitLeft(fmt.Sprintf("%s:%d:%d", f.File, f.Line, f.Column), width)))
	b.WriteString("\n\n")
	b.WriteString(textStyle.Render(ansi.Wrap(f.Message, max(1, width), "")))
	b.WriteString("\n\n")
	b.WriteString(m.fixActions(f, width))

	if md, ok := rules.ByID(f.Rule); ok && md.Description != "" && md.Description != f.Message {
		b.WriteString("\n\n")
		b.WriteString(heading("Why it matters"))
		b.WriteString("\n")
		b.WriteString(mutedStyle.Render(ansi.Wrap(md.Description, max(1, width), "")))
	}

	if f.Suggestion != "" {
		b.WriteString("\n\n")
		b.WriteString(heading("Suggested fix"))
		b.WriteString("\n")
		b.WriteString(fixBlock(f.Suggestion, width))
	}

	b.WriteString("\n\n")
	b.WriteString(heading("Source"))
	b.WriteString("\n")
	b.WriteString(m.sourceBlock(f, max(10, width)))
	return b.String()
}

func (m *model) diffBody(f diag.Finding, width int) string {
	if f.Fix == nil {
		var b strings.Builder
		b.WriteString(mutedStyle.Render(ansi.Wrap("This rule reports a finding but does not emit a machine-applicable patch.", max(1, width), "")))
		if f.Suggestion != "" {
			b.WriteString("\n\n")
			b.WriteString(heading("Suggested change"))
			b.WriteString("\n")
			b.WriteString(fixBlock(f.Suggestion, width))
		}
		return b.String()
	}
	content, patched, err := m.fixPreview(f)
	if err != nil {
		return staleNotice(err, width)
	}
	hunks := diff.Hunks(string(content), string(patched), 3)
	if len(hunks) == 0 {
		return mutedStyle.Render("patch is empty")
	}
	var b strings.Builder
	b.WriteString(m.diffHeader(f, hunks, width))
	b.WriteString("\n\n")
	hintLine := boldStyle.Render("a") + mutedStyle.Render(" apply this fix")
	if n := m.fixableInViewCount(); n > 1 {
		hintLine += mutedStyle.Render("   ") + boldStyle.Render("A") + mutedStyle.Render(fmt.Sprintf(" apply all %d in view", n))
	}
	b.WriteString(hintLine)
	b.WriteString("\n\n")
	b.WriteString(renderHunks(hunks, width))
	return b.String()
}

// fixActions tells the user, right under the message, what fixing this
// finding takes: one key when a patch exists, the AI when one is configured,
// or why neither is available.
func (m *model) fixActions(f diag.Finding, width int) string {
	key := func(k string) string { return boldStyle.Render(k) }
	var line string
	switch {
	case f.Fix != nil && m.isAIFix(f):
		line = aiStyle.Bold(true).Render("◆ AI fix ready") +
			mutedStyle.Render("   ") + key("2") + mutedStyle.Render(" review diff   ") +
			key("a") + mutedStyle.Render(" apply")
	case f.Fix != nil:
		line = fixStyle.Bold(true).Render("✦ Auto-fix available") +
			mutedStyle.Render("   ") + key("a") + mutedStyle.Render(" apply   ") +
			key("2") + mutedStyle.Render(" preview diff")
		if n := m.fixableInViewCount(); n > 1 {
			line += mutedStyle.Render("   ") + key("A") + mutedStyle.Render(fmt.Sprintf(" apply all %d in view", n))
		}
	case m.aiFix != nil:
		line = accentStyle.Bold(true).Render("No auto-fix") +
			mutedStyle.Render("   ") + key("a") + mutedStyle.Render(" generate one with AI")
	default:
		line = mutedStyle.Render("No auto-fix for this rule · set GMICLOUD_API_KEY to generate fixes with AI")
	}
	return fit(line, width)
}

// diffHeader names the file and the size of the change, and says plainly
// when the patch was written by a model rather than by the rule.
func (m *model) diffHeader(f diag.Finding, hunks []diff.Hunk, width int) string {
	added, removed := 0, 0
	for _, h := range hunks {
		for _, op := range h.Ops {
			switch op.Kind {
			case diff.Insert:
				added++
			case diff.Delete:
				removed++
			}
		}
	}
	stat := fixStyle.Render(fmt.Sprintf("+%d", added)) + " " + severityStyle(diag.High).Render(fmt.Sprintf("−%d", removed))
	source := fixStyle.Render("✦ rule fix")
	if m.isAIFix(f) {
		source = aiStyle.Bold(true).Render("◆ AI-generated") + mutedStyle.Render(" · review before applying")
	}
	file := boldStyle.Render(fitLeft(f.File, max(1, width/2)))
	return fit(file+"  "+stat+"   "+source, width)
}

func (m *model) ruleBody(f diag.Finding, width int) string {
	md, ok := rules.ByID(f.Rule)
	if !ok {
		return mutedStyle.Render(fmt.Sprintf("no metadata for rule %q", f.Rule))
	}
	var b strings.Builder
	b.WriteString(boldStyle.Render(md.ID))
	b.WriteString("\n")
	b.WriteString(textStyle.Render(ansi.Wrap(md.Title, max(1, width), "")))
	b.WriteString("\n\n")
	b.WriteString(kv("category", categoryLabel(md.Category)))
	b.WriteString("\n")
	b.WriteString(kv("severity", severityStyle(md.Severity).Render(md.Severity.String())))
	if md.Description != "" {
		b.WriteString("\n\n")
		b.WriteString(heading("Description"))
		b.WriteString("\n")
		b.WriteString(mutedStyle.Render(ansi.Wrap(md.Description, max(1, width), "")))
	}
	if md.Suggestion != "" {
		b.WriteString("\n\n")
		b.WriteString(heading("Suggestion"))
		b.WriteString("\n")
		b.WriteString(fixBlock(md.Suggestion, width))
	}
	return b.String()
}

// titleLine is "rule · severity · category": one line, three weights, no
// badges.
func (m *model) titleLine(f diag.Finding, width int) string {
	sep := mutedStyle.Render(" · ")
	line := boldStyle.Render(f.Rule) + sep + severityStyle(f.Severity).Render(f.Severity.String())
	if cat := categoryLabel(f.Category); cat != "" {
		line += sep + mutedStyle.Render(cat)
	}
	return fit(line, width)
}

// fixBlock shows suggestion text behind a thin green bar, which marks it as
// the actionable part without boxing it in.
func fixBlock(text string, width int) string {
	bar := fixStyle.Render("│") + " "
	parts := strings.Split(ansi.Wrap(strings.TrimRight(text, "\n"), max(1, width-2), ""), "\n")
	for i := range parts {
		parts[i] = bar + fixStyle.Render(parts[i])
	}
	return strings.Join(parts, "\n")
}

func kv(label, value string) string {
	return padRight(mutedStyle.Render(label), 10) + textStyle.Render(value)
}

func categoryLabel(c diag.Category) string {
	return strings.ReplaceAll(c.String(), "-", " ")
}

func (m *model) tabsLine(width int) string {
	type tabDef struct {
		name string
		tab  detailTab
	}
	defs := []tabDef{{"Detail", tabDetail}, {"Diff", tabDiff}, {"Rule", tabRule}}
	var parts []string
	for _, d := range defs {
		switch {
		case m.tab == d.tab && m.focus == detailPane:
			parts = append(parts, accentStyle.Bold(true).Underline(true).Render(d.name))
		case m.tab == d.tab:
			parts = append(parts, boldStyle.Underline(true).Render(d.name))
		default:
			parts = append(parts, mutedStyle.Render(d.name))
		}
	}
	return fit(strings.Join(parts, "   "), width)
}
