// Package cli implements the gopherlens command line interface.
package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/ayushsarode/gopherlens/internal/ai"
	"github.com/ayushsarode/gopherlens/internal/baseline"
	"github.com/ayushsarode/gopherlens/internal/config"
	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/engine"
	"github.com/ayushsarode/gopherlens/internal/report"
	"github.com/ayushsarode/gopherlens/internal/rules"
	"github.com/ayushsarode/gopherlens/internal/tui"
)

// Version is the tool version. Release builds may override it with
//
//	go build -ldflags "-X github.com/ayushsarode/gopherlens/internal/cli.Version=1.2.3"
var Version = "0.1.0"

const usage = `gopherlens is a Go code review tool focused on correctness, concurrency,
error handling and idiomatic style.

Usage:
  gopherlens scan [flags] [packages...]   analyze packages (default: ./...)
  gopherlens rules [flags]                list available rules
  gopherlens version                      print version information
  gopherlens help                         print this help

Exit codes:
  0  scan completed without findings
  1  scan completed with findings
  2  scan failed or was incomplete (even if findings were reported)

Examples:
  gopherlens scan ./...                     interactive review (TUI is the default)
  gopherlens scan -format table ./...       static table (also the pipe fallback)
  gopherlens scan -format json -min-severity medium ./internal/...
  gopherlens rules

Silencing findings:
  //gopherlens:ignore rule1,rule2 reason   on the line above (or at the end of) the code
  //gopherlens:ignore-file rule reason      anywhere in a file
  .gopherlens.json                          shared settings and per-path ignores
  -write-baseline .gopherlens-baseline.json record today's findings; then
  -baseline .gopherlens-baseline.json       report only new ones

AI fixes are built into the review: set GMICLOUD_API_KEY to enable them and press
a on a finding. -ai-model or GMICLOUD_MODEL picks the GMI Cloud model.
The older GMI_API_KEY name for the key still works.
`

// Run executes the CLI and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "scan":
		return runScan(args[1:], stdout, stderr)
	case "rules":
		return runRules(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintf(stdout, "gopherlens %s\n", versionLine())
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		// Allow "gopherlens ./..." as a shorthand for "gopherlens scan ./...".
		return runScan(args, stdout, stderr)
	}
}

func runScan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		format       = fs.String("format", "tui", "output format: tui, table, text or json")
		minSeverity  = fs.String("min-severity", "low", "minimum severity to report: low, medium or high")
		exclude      = fs.String("exclude", "", "comma-separated rule IDs to disable")
		includeTests = fs.Bool("tests", false, "also analyze test files")
		includeGen   = fs.Bool("include-generated", false, "also report findings in generated files (// Code generated ... DO NOT EDIT.)")
		noColor      = fs.Bool("no-color", false, "disable colored output")
		timeout      = fs.Duration("timeout", 5*time.Minute, "non-negative scan timeout (0 disables)")
		aiModel      = fs.String("ai-model", ai.DefaultModel, "GMI Cloud model for AI fixes (default from GMICLOUD_MODEL; enabled by GMICLOUD_API_KEY)")
		configPath   = fs.String("config", "", "config file (default: "+config.FileName+" in the current directory, if present)")
		baselinePath = fs.String("baseline", "", "hide findings recorded in this baseline file; report only new ones")
		writeBase    = fs.String("write-baseline", "", "record every current finding in this baseline file and exit")
		targetGo     = fs.String("target-go", "auto", "Go version to compare go.mod against for upgrade suggestions (e.g. 1.27); auto uses the go toolchain, off disables")
	)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *timeout < 0 {
		fmt.Fprintln(stderr, "gopherlens: -timeout must be non-negative (0 disables)")
		return 2
	}
	if *format != "text" && *format != "table" && *format != "json" && *format != "tui" {
		fmt.Fprintf(stderr, "gopherlens: unknown format %q (want text, table, json or tui)\n", *format)
		return 2
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	explicitFormat := setFlags["format"]

	// The config file supplies defaults; flags given explicitly win, and
	// -exclude adds to the config's list.
	var cfg *config.Config
	if *configPath != "" {
		c, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(stderr, "gopherlens: %v\n", err)
			return 2
		}
		cfg = c
	} else {
		c, _, err := config.Find(".")
		if err != nil {
			fmt.Fprintf(stderr, "gopherlens: %v\n", err)
			return 2
		}
		cfg = c
	}
	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.MinSeverity != "" && !setFlags["min-severity"] {
		*minSeverity = cfg.MinSeverity
	}
	if cfg.Tests != nil && !setFlags["tests"] {
		*includeTests = *cfg.Tests
	}
	if cfg.IncludeGenerated != nil && !setFlags["include-generated"] {
		*includeGen = *cfg.IncludeGenerated
	}
	if cfg.Baseline != "" && !setFlags["baseline"] {
		*baselinePath = cfg.Baseline
	}
	var base *baseline.Baseline
	if *baselinePath != "" && *writeBase == "" {
		b, err := baseline.Load(*baselinePath)
		if err != nil {
			fmt.Fprintf(stderr, "gopherlens: baseline: %v\n", err)
			return 2
		}
		base = b
	}

	severity, err := diag.ParseSeverity(*minSeverity)
	if err != nil {
		fmt.Fprintf(stderr, "gopherlens: %v\n", err)
		return 2
	}
	target, err := resolveTargetGo(*targetGo)
	if err != nil {
		fmt.Fprintf(stderr, "gopherlens: %v\n", err)
		return 2
	}
	excluded := append(splitList(strings.Join(cfg.Exclude, ",")), splitList(*exclude)...)
	if unknown := rules.Unknown(excluded); len(unknown) > 0 {
		fmt.Fprintf(stderr, "gopherlens: warning: unknown rule(s) in -exclude: %s\n", strings.Join(unknown, ", "))
	}

	// AI fixes are part of the interactive review and turn on automatically
	// when GMICLOUD_API_KEY is set. Nothing is sent until the user presses "a" on
	// a finding; the static formats ignore the key.
	if model := os.Getenv("GMICLOUD_MODEL"); model != "" && !setFlags["ai-model"] {
		*aiModel = model
	}
	var aiClient *ai.Client
	if key := cmp.Or(os.Getenv("GMICLOUD_API_KEY"), os.Getenv("GMI_API_KEY")); key != "" {
		aiClient = &ai.Client{APIKey: key, Model: *aiModel}
	}

	baseCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx := baseCtx
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(baseCtx, *timeout)
		defer cancel()
	}

	// Fill the otherwise-blank window while packages load for the interactive
	// format. Pipes and files get no extra output so CI bytes stay unchanged.
	var spin *spinner
	if *format == "tui" && report.IsTerminal(stdout) {
		if !*noColor {
			spin = startSpinner(stdout, "scanning packages")
		} else {
			fmt.Fprintln(stderr, "gopherlens: scanning packages…")
		}
	}

	scanStart := time.Now()
	result, err := engine.Run(ctx, engine.Options{
		Patterns:         fs.Args(),
		IncludeTests:     *includeTests,
		IncludeGenerated: *includeGen,
		Exclude:          excluded,
		MinSeverity:      severity,
		Ignore:           cfg.Ignore,
		Baseline:         base,
		TargetGoVersion:  target,
	})
	if spin != nil {
		spin.Stop()
	}
	if err != nil {
		fmt.Fprintf(stderr, "gopherlens: %v\n", err)
		return 2
	}
	scanTime := time.Since(scanStart)
	for _, e := range result.LoadErrors {
		fmt.Fprintf(stderr, "gopherlens: warning: %s\n", e)
	}
	if *writeBase != "" {
		if err := baseline.Build(result.Findings, ".").Write(*writeBase); err != nil {
			fmt.Fprintf(stderr, "gopherlens: writing baseline: %v\n", err)
			return 2
		}
		fmt.Fprintf(stderr, "gopherlens: wrote %d finding(s) to %s\n", len(result.Findings), *writeBase)
		if len(result.LoadErrors) > 0 {
			return 2 // the baseline misses whatever could not be analyzed
		}
		return 0
	}

	switch *format {
	case "json":
		err = report.WriteJSON(stdout, result.Findings, Version, result.Packages, result.LoadErrors...)
	case "tui":
		// Rescans get a fresh timeout from the signal context so a long
		// review session is not limited by the initial scan's deadline.
		patterns := fs.Args()
		rescan := func() (tui.ScanResult, error) {
			rctx := baseCtx
			if *timeout > 0 {
				var cancel context.CancelFunc
				rctx, cancel = context.WithTimeout(baseCtx, *timeout)
				defer cancel()
			}
			start := time.Now()
			r, err := engine.Run(rctx, engine.Options{
				Patterns:         patterns,
				IncludeTests:     *includeTests,
				IncludeGenerated: *includeGen,
				Exclude:          excluded,
				MinSeverity:      severity,
				Ignore:           cfg.Ignore,
				Baseline:         base,
				TargetGoVersion:  target,
			})
			if err != nil {
				return tui.ScanResult{}, err
			}
			return tui.ScanResult{
				Findings:   r.Findings,
				Packages:   r.Packages,
				LoadErrors: r.LoadErrors,
				ScanTime:   time.Since(start),
				Suppressed: r.Suppressed,
				Baselined:  r.Baselined,
			}, nil
		}
		var aiFix func(context.Context, diag.Finding) (*diag.Fix, error)
		if aiClient != nil {
			aiFix = func(ctx context.Context, f diag.Finding) (*diag.Fix, error) {
				path := f.File
				if !filepath.IsAbs(path) {
					wd, err := os.Getwd()
					if err != nil {
						return nil, err
					}
					path = filepath.Join(wd, path)
				}
				content, err := os.ReadFile(path)
				if err != nil {
					return nil, err
				}
				// ctx is cancelled by esc in the review; an interrupt
				// cancels the request too.
				rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				defer context.AfterFunc(baseCtx, cancel)()
				return aiClient.Fix(rctx, ai.FixRequest{
					Rule:       f.Rule,
					Message:    f.Message,
					Suggestion: f.Suggestion,
					File:       f.File,
					Line:       f.Line,
					Column:     f.Column,
					Content:    content,
				})
			}
		}
		err = runReview(stdout, stderr, result, !*noColor, scanTime, rescan, aiFix, *aiModel, explicitFormat)
	default:
		write := report.WriteText
		if *format == "table" {
			write = report.WriteTable
		}
		err = write(stdout, result.Findings, !*noColor && report.IsTerminal(stdout))
		if err == nil {
			err = report.WriteSummary(stderr, result.Findings, result.Packages)
		}
		if err == nil {
			writeHiddenNote(stderr, result)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "gopherlens: writing output: %v\n", err)
		return 2
	}

	if len(result.LoadErrors) > 0 {
		return 2
	}
	if len(result.Findings) > 0 {
		return 1
	}
	return 0
}

// resolveTargetGo turns -target-go into a language version. "auto" asks the
// go command, which is the toolchain that will build the project (it can
// differ from the one gopherlens was built with); "off" disables upgrade
// suggestions.
func resolveTargetGo(flagValue string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(flagValue)) {
	case "off", "none", "":
		return "", nil
	case "auto":
		out, err := exec.Command("go", "env", "GOVERSION").Output()
		if v := engine.NormalizeGoVersion(string(out)); err == nil && v != "" {
			return v, nil
		}
		return engine.NormalizeGoVersion(runtime.Version()), nil
	}
	v := engine.NormalizeGoVersion(flagValue)
	if v == "" {
		return "", fmt.Errorf("invalid -target-go %q: want a version such as 1.27, auto or off", flagValue)
	}
	return v, nil
}

// writeHiddenNote says how many findings were silenced, so a short report is
// never mistaken for a clean codebase.
func writeHiddenNote(w io.Writer, r *engine.Result) {
	var parts []string
	if r.Suppressed > 0 {
		parts = append(parts, fmt.Sprintf("%d suppressed by ignore directives or config", r.Suppressed))
	}
	if r.Baselined > 0 {
		parts = append(parts, fmt.Sprintf("%d hidden by the baseline", r.Baselined))
	}
	if len(parts) > 0 {
		fmt.Fprintf(w, "%s\n", strings.Join(parts, "; "))
	}
}

// runReview opens the interactive viewer when stdout is a terminal. Pipes and
// files get the table rendering instead so CI logs and redirects stay usable;
// that fallback is silent unless -format tui was requested explicitly.
func runReview(stdout, stderr io.Writer, result *engine.Result, color bool, scanTime time.Duration, rescan func() (tui.ScanResult, error), aiFix func(context.Context, diag.Finding) (*diag.Fix, error), aiModel string, explicitTUI bool) error {
	out, ok := stdout.(*os.File)
	if !ok || !report.IsTerminal(out) {
		if explicitTUI {
			fmt.Fprintln(stderr, "gopherlens: warning: -format tui needs a terminal; using table output")
		}
		if err := report.WriteTable(stdout, result.Findings, false); err != nil {
			return err
		}
		if err := report.WriteSummary(stderr, result.Findings, result.Packages); err != nil {
			return err
		}
		writeHiddenNote(stderr, result)
		return nil
	}
	baseDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolving working directory: %w", err)
	}
	if err := tui.Run(out, tui.Options{
		Findings:   result.Findings,
		Packages:   result.Packages,
		LoadErrors: result.LoadErrors,
		BaseDir:    baseDir,
		Version:    Version,
		ScanTime:   scanTime,
		GoVersion:  runtime.Version(),
		Branch:     gitBranch(baseDir),
		Color:      color,
		Rescan:     rescan,
		AIFix:      aiFix,
		AIModel:    aiModel,
		Suppressed: result.Suppressed,
		Baselined:  result.Baselined,
	}); err != nil {
		return err
	}
	if err := report.WriteSummary(stderr, result.Findings, result.Packages); err != nil {
		return err
	}
	writeHiddenNote(stderr, result)
	return nil
}

// gitBranch reads the current branch from a local checkout, following the
// indirection used by linked worktrees. Any problem just yields an empty
// string so the header can omit it.
func gitBranch(dir string) string {
	gitPath := filepath.Join(dir, ".git")
	if info, err := os.Stat(gitPath); err == nil && info.IsDir() {
		return branchFromHEAD(filepath.Join(gitPath, "HEAD"))
	}
	data, err := os.ReadFile(gitPath)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(data))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return ""
	}
	gitDir := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	return branchFromHEAD(filepath.Join(gitDir, "HEAD"))
}

func branchFromHEAD(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(data))
	const prefix = "ref: refs/heads/"
	if after, ok := strings.CutPrefix(line, prefix); ok {
		return after
	}
	if len(line) >= 8 {
		return line[:8]
	}
	return ""
}

func runRules(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("rules", flag.ContinueOnError)
	fs.SetOutput(stderr)
	minSeverity := fs.String("min-severity", "low", "minimum severity to list: low, medium or high")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	severity, err := diag.ParseSeverity(*minSeverity)
	if err != nil {
		fmt.Fprintf(stderr, "gopherlens: %v\n", err)
		return 2
	}

	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tSEVERITY\tCATEGORY\tTITLE")
	for _, md := range rules.All() {
		if md.Severity < severity {
			continue
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", md.ID, md.Severity, md.Category, md.Title)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintf(stderr, "gopherlens: writing output: %v\n", err)
		return 2
	}
	for _, md := range rules.All() {
		if len(md.Suite) == 0 || md.Severity < severity {
			continue
		}
		names := make([]string, len(md.Suite))
		for i, a := range md.Suite {
			names[i] = a.Name
		}
		fmt.Fprintf(stdout, "\n%s checks (exclude or ignore one as %s/NAME):\n  %s\n", md.ID, md.ID, strings.Join(names, ", "))
	}
	return 0
}

func splitList(value string) []string {
	var out []string
	for part := range strings.SplitSeq(value, ",") {
		if part = strings.TrimSpace(strings.ToLower(part)); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func versionLine() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return Version
	}
	var revision string
	var modified bool
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	switch {
	case revision != "" && modified:
		return fmt.Sprintf("%s (%s, %s, modified)", Version, shortRevision(revision), info.GoVersion)
	case revision != "":
		return fmt.Sprintf("%s (%s, %s)", Version, shortRevision(revision), info.GoVersion)
	default:
		return fmt.Sprintf("%s (%s)", Version, info.GoVersion)
	}
}

func shortRevision(revision string) string {
	if len(revision) > 12 {
		return revision[:12]
	}
	return revision
}
