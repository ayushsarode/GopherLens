package tui

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// editorDoneMsg carries the result of a suspended editor session back into the
// event loop so the footer can report it.
type editorDoneMsg struct{ err error }

func (m *model) currentFinding() (diag.Finding, bool) {
	vis := m.visible()
	if len(vis) == 0 {
		return diag.Finding{}, false
	}
	return m.all[vis[max(0, min(m.cursor, len(vis)-1))]], true
}

// copyFix places the suggested fix on the clipboard with OSC 52, which works
// over SSH and needs no platform clipboard library. Terminals without OSC 52
// support simply ignore the sequence.
func (m *model) copyFix() {
	f, ok := m.currentFinding()
	if !ok {
		return
	}
	if strings.TrimSpace(f.Suggestion) == "" {
		m.status = "no suggested fix to copy"
		return
	}
	if m.out != nil {
		payload := base64.StdEncoding.EncodeToString([]byte(f.Suggestion))
		fmt.Fprintf(m.out, "\x1b]52;c;%s\x07", payload)
	}
	m.status = "suggested fix copied to clipboard"
}

func (m *model) openEditor() tea.Cmd {
	f, ok := m.currentFinding()
	if !ok {
		return nil
	}
	editor := firstNonEmpty(os.Getenv("VISUAL"), os.Getenv("EDITOR"), "vi")
	path := f.File
	if !filepath.IsAbs(path) {
		path = filepath.Join(m.baseDir, path)
	}
	cmd := exec.Command(editor, editorArgs(editor, path, f.Line)...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editorDoneMsg{err: err} })
}

// editorArgs adapts the position flag to the common editors; anything unknown
// just gets the file.
func editorArgs(editor, path string, line int) []string {
	name := filepath.Base(editor)
	switch {
	case strings.Contains(name, "vim"), name == "vi", name == "nano", name == "emacs":
		return []string{"+" + strconv.Itoa(line), path}
	case strings.HasPrefix(name, "code"), name == "codium":
		return []string{"-g", fmt.Sprintf("%s:%d", path, line)}
	default:
		return []string{path}
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
