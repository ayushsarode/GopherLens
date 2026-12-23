// Package tui renders scan results as an interactive review session.
//
// The program is a thin Bubble Tea layer over the findings already produced
// by internal/engine. It owns no analysis logic and never changes a finding;
// it only makes the existing report easier to browse.
package tui

import (
	"context"
	"errors"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// Options configures a review session.
type Options struct {
	// Findings are the scan results, in report order.
	Findings []diag.Finding
	// Packages is the number of packages that were analyzed.
	Packages int
	// LoadErrors are package load and type-check errors. The scan is
	// incomplete when there are any, so the header says so and the user can
	// list them.
	LoadErrors []string
	// BaseDir is the directory that finding paths are relative to. It is
	// used to load source snippets.
	BaseDir string
	// Version is shown in the header.
	Version string
	// ScanTime is how long the analysis took, shown in the header/summary.
	ScanTime time.Duration
	// GoVersion is the toolchain used for the scan (runtime.Version()).
	GoVersion string
	// Branch is the current git branch, if one could be determined.
	Branch string
	// Color enables styling. When false, the renderer uses the Ascii
	// color profile, which drops ANSI styling but keeps the layout.
	Color bool
	// Rescan re-runs the scan with the original options. When set, r
	// refreshes the session and applying a fix rescans automatically.
	Rescan func() (ScanResult, error)
	// AIFix generates a candidate patch for a finding that has no
	// deterministic fix. When set, a on a report-only finding asks for one;
	// the result is shown as a diff and confirmed before it is applied.
	// The context is cancelled when the user presses esc while waiting.
	AIFix func(context.Context, diag.Finding) (*diag.Fix, error)
	// AIModel names the model in the loading panel.
	AIModel string
	// Suppressed and Baselined count findings hidden by ignore directives
	// or config and by the baseline. The header shows them so a short list
	// is not mistaken for a clean codebase.
	Suppressed int
	Baselined  int
}

// ScanResult carries a fresh scan into the review session.
type ScanResult struct {
	Findings   []diag.Finding
	Packages   int
	LoadErrors []string
	ScanTime   time.Duration
	Suppressed int
	Baselined  int
}

// Run blocks until the user quits. An interrupt (Ctrl+C or SIGINT) is a
// normal exit: the caller still decides the process exit code from the scan
// result, exactly as for the non-interactive formats.
func Run(out *os.File, opts Options) error {
	options := []tea.ProgramOption{tea.WithOutput(out)}
	if !opts.Color {
		options = append(options, tea.WithColorProfile(colorprofile.Ascii))
	}
	m := newModel(opts)
	m.out = out
	_, err := tea.NewProgram(m, options...).Run()
	if errors.Is(err, tea.ErrInterrupted) || errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}
	return err
}
