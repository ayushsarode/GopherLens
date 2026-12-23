package tui

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

type pane int

const (
	listPane pane = iota
	detailPane
)

// wideThreshold is the narrowest terminal that can show the list beside the
// details without squeezing either pane.
const wideThreshold = 100

// detailTab selects the right-hand view.
type detailTab int

const (
	tabDetail detailTab = iota
	tabDiff
	tabRule
)

type model struct {
	all       []diag.Finding
	haystack  []string // lowercased search text, one per finding
	loadErrs  []string
	packages  int
	version   string
	baseDir   string
	color     bool
	scanTime  time.Duration
	hidden    int // suppressed + baselined
	goVersion string
	branch    string
	out       io.Writer

	width, height int
	cursor        int
	offset        int
	severity      diag.Severity // zero shows every severity
	fixableOnly   bool          // hide findings without an applicable fix
	query         string
	searching     bool
	focus         pane
	help          bool
	showErrors    bool
	tab           detailTab
	// autoDiff marks a Diff tab opened by the app (an AI fix arriving)
	// rather than by the user; it lasts only while that finding is selected.
	autoDiff bool
	// shown identifies the finding the detail pane last displayed, so a
	// change of selection can be told apart from a redraw.
	shown      string
	ignored    map[int]bool
	status     string
	detail     viewport.Model
	snippets   map[string][]string
	rescan     func() (ScanResult, error)
	rescanning bool
	aiFix      func(context.Context, diag.Finding) (*diag.Fix, error)
	aiModel    string
	aiBusy     bool
	aiCancel   context.CancelFunc
	aiSeq      int                // identifies the request in flight; stale answers are dropped
	aiIndex    int                // finding the request is for
	aiStart    time.Time          // when the request started, for the elapsed time
	aiFixed    map[*diag.Fix]bool // fixes that came from the AI
	spinFrame  int
	confirming bool
	applyAll   bool
	applyNote  string

	// visCache memoizes visible(): it is read several times per frame and
	// only changes when the filter inputs in visKey change.
	visCache []int
	visKey   filterKey
	visValid bool
}

// filterKey captures every input of visible(). Ignored findings are only
// ever added, so their count identifies the ignore set.
type filterKey struct {
	query       string
	severity    diag.Severity
	fixableOnly bool
	ignored     int
	// fixes counts attached fixes: an AI fix can make a finding fixable
	// without any other filter input changing.
	fixes int
}

func newModel(opts Options) *model {
	return &model{
		all:       opts.Findings,
		haystack:  buildHaystack(opts.Findings),
		rescan:    opts.Rescan,
		aiFix:     opts.AIFix,
		aiModel:   opts.AIModel,
		aiFixed:   make(map[*diag.Fix]bool),
		loadErrs:  opts.LoadErrors,
		packages:  opts.Packages,
		version:   opts.Version,
		baseDir:   opts.BaseDir,
		color:     opts.Color,
		scanTime:  opts.ScanTime,
		hidden:    opts.Suppressed + opts.Baselined,
		goVersion: opts.GoVersion,
		branch:    opts.Branch,
		detail:    viewport.New(),
		snippets:  make(map[string][]string),
		ignored:   make(map[int]bool),
	}
}

func buildHaystack(findings []diag.Finding) []string {
	haystack := make([]string, len(findings))
	for i, f := range findings {
		haystack[i] = strings.ToLower(f.Rule + " " + f.File + " " + f.Message + " " + f.Category.String())
	}
	return haystack
}

func (m *model) Init() tea.Cmd { return nil }

// visible returns the indexes of findings that pass the current severity,
// search, fixable and ignore filters, in display order: highest severity
// first, then report order. The severity filter is a threshold, like
// -min-severity: "medium" also shows high findings. The result is cached and
// must not be modified by callers.
func (m *model) visible() []int {
	key := filterKey{
		query:       strings.ToLower(strings.TrimSpace(m.query)),
		severity:    m.severity,
		fixableOnly: m.fixableOnly,
		ignored:     len(m.ignored),
	}
	if m.fixableOnly {
		key.fixes = m.fixCount()
	}
	if m.visValid && key == m.visKey {
		return m.visCache
	}
	out := make([]int, 0, len(m.all))
	for i, f := range m.all {
		if m.ignored[i] {
			continue
		}
		if m.severity != 0 && f.Severity < m.severity {
			continue
		}
		if m.fixableOnly && f.Fix == nil {
			continue
		}
		if key.query != "" && !strings.Contains(m.haystack[i], key.query) {
			continue
		}
		out = append(out, i)
	}
	// The list is drawn grouped by severity, highest first. The cursor
	// indexes this slice, so it must be in the same order as the screen or
	// j/k would jump between groups following the file order instead.
	sort.SliceStable(out, func(a, b int) bool { return m.all[out[a]].Severity > m.all[out[b]].Severity })
	m.visCache, m.visKey, m.visValid = out, key, true
	return out
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if mm, ok := next.(*model); ok {
		// A long status claims its own line, shrinking the body; keep the
		// detail viewport in step without disturbing its scroll position.
		mm.detail.SetHeight(max(1, mm.bodyRows(mm.bodyHeight())))
	}
	return next, cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
	case tea.InterruptMsg:
		return m, tea.Quit
	case editorDoneMsg:
		if msg.err != nil {
			m.status = "editor: " + msg.err.Error()
		} else {
			m.status = "returned from editor"
		}
	case rescanTickMsg:
		if m.rescanning || m.aiBusy {
			m.spinFrame++
			return m, spinTick()
		}
	case aiFixDoneMsg:
		if !m.aiBusy || msg.seq != m.aiSeq {
			return m, nil // cancelled; the answer is no longer wanted
		}
		m.endAI()
		switch {
		case msg.err != nil:
			m.status = "AI fix failed: " + msg.err.Error()
		case msg.index >= len(m.all):
			m.status = "AI fix arrived for a stale selection"
		default:
			m.all[msg.index].Fix = msg.fix
			m.aiFixed[msg.fix] = true
			m.setTab(tabDiff)
			m.autoDiff = true
			m.status = "AI fix ready: review the diff, then press a to apply"
		}
	case rescanDoneMsg:
		m.rescanning = false
		if msg.err != nil {
			m.status = "rescan failed: " + msg.err.Error()
		} else {
			m.adoptScan(msg.result)
		}
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.status = ""
	if m.rescanning || m.aiBusy {
		switch msg.String() {
		case "q", "ctrl+c":
			m.cancelAI()
			return m, tea.Quit
		case "esc":
			if m.aiBusy {
				m.cancelAI()
				m.status = "AI fix cancelled"
				m.syncDetail()
			}
		}
		return m, nil
	}
	if m.confirming {
		switch msg.String() {
		case "y", "enter":
			if m.applyAll {
				return m, m.confirmApplyAll()
			}
			return m, m.confirmApply()
		case "n", "esc":
			m.confirming = false
			m.applyAll = false
			m.status = "apply cancelled"
		case "q", "ctrl+c":
			return m, tea.Quit
		}
		return m, nil
	}
	if m.searching {
		return m.handleSearchKey(msg)
	}
	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc":
		if m.back() {
			return m, nil
		}
		return m, tea.Quit
	case "?":
		m.help = !m.help
		m.showErrors = false
		return m, nil
	case "e":
		if len(m.loadErrs) > 0 {
			m.showErrors = !m.showErrors
			m.help = false
		}
		return m, nil
	}
	if m.help || m.showErrors {
		return m, nil
	}
	switch msg.String() {
	case "/":
		m.searching = true
		return m, nil
	case "s", "f":
		m.cycleSeverity()
		return m, nil
	case "x":
		m.fixableOnly = !m.fixableOnly
		m.resetCursor()
		if m.fixableOnly && len(m.visible()) == 0 {
			m.status = "no findings with an automatic fix"
		}
		return m, nil
	case "1":
		m.setTab(tabDetail)
		return m, nil
	case "2":
		m.setTab(tabDiff)
		return m, nil
	case "3":
		m.setTab(tabRule)
		return m, nil
	case "tab":
		if m.focus == listPane {
			m.focus = detailPane
		} else {
			m.focus = listPane
		}
		return m, nil
	case "i":
		m.ignoreCurrent()
		return m, nil
	case "y":
		m.copyFix()
		return m, nil
	case "o":
		return m, m.openEditor()
	case "a":
		return m, m.startApply()
	case "A":
		return m, m.startApplyAll()
	case "r":
		return m, m.startRescan()
	}
	if m.focus == detailPane {
		var cmd tea.Cmd
		m.detail, cmd = m.detail.Update(msg)
		return m, cmd
	}
	m.moveCursor(msg.String())
	return m, nil
}

func (m *model) handleSearchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		m.searching = false
		return m, nil
	case "esc":
		m.searching = false
		m.query = ""
		m.resetCursor()
		return m, nil
	case "ctrl+c":
		return m, tea.Quit
	case "backspace":
		if r := []rune(m.query); len(r) > 0 {
			m.query = string(r[:len(r)-1])
			m.resetCursor()
		}
		return m, nil
	}
	if msg.Text != "" {
		m.query += msg.Text
		m.resetCursor()
	}
	return m, nil
}

// back undoes the most recent layer of state, innermost first: an overlay,
// the search, the severity filter, then detail focus. It reports false when
// there was nothing to undo, which makes esc quit.
func (m *model) back() bool {
	switch {
	case m.help || m.showErrors:
		m.help, m.showErrors = false, false
	case m.query != "":
		m.query = ""
		m.resetCursor()
	case m.severity != 0:
		m.severity = 0
		m.resetCursor()
	case m.fixableOnly:
		m.fixableOnly = false
		m.resetCursor()
	case m.focus == detailPane:
		m.focus = listPane
	default:
		return false
	}
	return true
}

func (m *model) moveCursor(key string) {
	n := len(m.visible())
	if n == 0 {
		return
	}
	switch key {
	case "down", "j":
		m.cursor++
	case "up", "k":
		m.cursor--
	case "pgdown":
		m.cursor += m.listViewportRows()
	case "pgup":
		m.cursor -= m.listViewportRows()
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = n - 1
	default:
		return
	}
	m.cursor = max(0, min(m.cursor, n-1))
	m.syncDetail()
}

func (m *model) resetCursor() {
	m.cursor = 0
	m.offset = 0
	m.syncDetail()
}

// cycleSeverity steps all -> medium and above -> high -> all.
func (m *model) cycleSeverity() {
	switch m.severity {
	case 0, diag.Low:
		m.severity = diag.Medium
	case diag.Medium:
		m.severity = diag.High
	default:
		m.severity = 0
	}
	m.resetCursor()
}

func (m *model) setTab(tab detailTab) {
	m.tab = tab
	m.autoDiff = false
	m.detail.GotoTop()
	m.syncDetail()
}

func (m *model) ignoreCurrent() {
	vis := m.visible()
	if len(vis) == 0 {
		return
	}
	m.ignored[vis[m.cursor]] = true
	n := len(m.visible())
	if n > 0 {
		m.cursor = max(0, min(m.cursor, n-1))
	} else {
		m.cursor = 0
	}
	m.syncDetail()
	m.status = "finding ignored for this session"
}

func (m *model) layout() {
	width, height := m.detailInnerSize()
	m.detail.SetWidth(max(1, width))
	m.detail.SetHeight(max(1, m.bodyRows(height)))
	m.syncDetail()
}

func (m *model) bodyHeight() int { return max(0, m.height-2-m.statusRows()) }

func (m *model) wide() bool { return m.width >= wideThreshold }

// listPaneSize returns the outer width and height of the list pane.
func (m *model) listPaneSize() (int, int) {
	body := m.bodyHeight()
	if m.wide() {
		return max(30, min(56, m.width*2/5)), body
	}
	height := min(max(4, body/2), max(4, body-4))
	return m.width, height
}

// detailPaneSize returns the outer width and height of the detail pane.
func (m *model) detailPaneSize() (int, int) {
	body := m.bodyHeight()
	if m.wide() {
		listWidth, _ := m.listPaneSize()
		return max(0, m.width-listWidth), body
	}
	_, listHeight := m.listPaneSize()
	return m.width, max(0, body-listHeight)
}

// listInnerSize is the list pane's usable content area (padding and
// separator removed).
func (m *model) listInnerSize() (int, int) {
	width, height := m.listPaneSize()
	return max(1, width-4), max(1, height-2)
}

// detailInnerSize is the detail pane's usable content area.
func (m *model) detailInnerSize() (int, int) {
	width, height := m.detailPaneSize()
	return max(1, width-4), max(1, height-2)
}

// detailHasTabs reports whether the tab bar fits above the detail body.
func detailHasTabs(height int) bool { return height >= 5 }

// bodyRows is the number of rows the scrollable detail body gets.
func (m *model) bodyRows(height int) int {
	if detailHasTabs(height) {
		height -= 2 // tab bar + spacer
	}
	return max(1, height)
}

func (m *model) listViewportRows() int {
	_, height := m.listInnerSize()
	return max(1, height-len(m.listTopLines(1, height)))
}

// syncDetail reloads the detail pane for the selected finding and returns the
// viewport to the top so a new selection never starts mid-snippet.
func (m *model) syncDetail() {
	vis := m.visible()
	if len(vis) == 0 {
		m.detail.SetContent(mutedStyle.Render("No findings match the current filter."))
		m.detail.GotoTop()
		return
	}
	m.cursor = max(0, min(m.cursor, len(vis)-1))
	f := m.all[vis[m.cursor]]
	if key := findingKey(f); key != m.shown {
		m.shown = key
		m.onSelectionChange(f)
	}
	m.detail.SetContent(m.detailBody(f, m.detail.Width()))
	m.detail.GotoTop()
}

// fitLeft shortens path-like text from the left, so the file name and line
// number stay visible. Findings in one package share a long prefix, and
// truncating the tail would make every row look identical.
func fitLeft(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	return ansi.TruncateLeft(s, lipgloss.Width(s)-width+1, "…")
}

// fixCount is the number of findings, in or out of view, that carry a fix.
func (m *model) fixCount() int {
	n := 0
	for _, f := range m.all {
		if f.Fix != nil {
			n++
		}
	}
	return n
}

// onSelectionChange returns to the Detail tab when the newly selected finding
// has nothing to show in Diff: a diff opened automatically for an AI fix
// belongs to that finding only, and an unsolved finding is best read as
// its details. A Diff tab the user chose stays for findings that have a fix,
// so stepping through patches still works.
func (m *model) onSelectionChange(f diag.Finding) {
	if m.tab != tabDiff {
		return
	}
	if m.autoDiff || f.Fix == nil {
		m.tab = tabDetail
		m.autoDiff = false
	}
}

func findingKey(f diag.Finding) string {
	return fmt.Sprintf("%s\x00%d\x00%d\x00%s\x00%s", f.File, f.Line, f.Column, f.Rule, f.Message)
}
