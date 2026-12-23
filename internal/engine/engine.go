// Package engine loads Go packages and runs GopherLens rules over them.
package engine

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/ayushsarode/gopherlens/internal/baseline"
	"github.com/ayushsarode/gopherlens/internal/config"
	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/rules"
)

// DefaultPattern is used when the caller does not supply package patterns.
const DefaultPattern = "./..."

// Options configures a scan.
type Options struct {
	// Patterns are package patterns understood by go/packages, such as
	// "./..." or "./internal/...". It defaults to DefaultPattern.
	Patterns []string
	// Dir is the directory from which patterns are resolved and to which
	// reported filenames are made relative. It defaults to the working
	// directory.
	Dir string
	// IncludeTests also analyzes _test.go files and test-only packages.
	IncludeTests bool
	// Exclude lists rule IDs that must not run.
	Exclude []string
	// MinSeverity skips rules below this severity. Zero means low.
	MinSeverity diag.Severity
	// IncludeGenerated also reports findings in generated files (those with
	// a "// Code generated ... DO NOT EDIT." header, such as *.pb.go).
	// They are skipped by default: their code is rewritten by the generator,
	// so a finding there is noise and a fix would be overwritten.
	IncludeGenerated bool
	// Ignore silences rules on matching paths (from .gopherlens.json).
	Ignore []config.Ignore
	// Baseline drops findings that were accepted earlier.
	Baseline *baseline.Baseline
	// TargetGoVersion is the newest Go version available (normally the
	// toolchain's, such as "go1.27"). When a main module declares an older
	// go version, the goversion rule reports what upgrading would enable.
	// Empty disables the comparison.
	TargetGoVersion string
}

// Result is the outcome of a scan.
type Result struct {
	// Findings are the reported rule violations, sorted by location.
	Findings []diag.Finding
	// Packages is the number of packages that were analyzed.
	Packages int
	// LoadErrors lists package loading and type-checking errors. Packages
	// with type errors are not analyzed, because type-based rules would be
	// unreliable on them.
	LoadErrors []string
	// Suppressed counts findings silenced by inline directives or config
	// ignores; Baselined counts those dropped by the baseline.
	Suppressed int
	Baselined  int
}

// Run loads the packages selected by opts, runs every enabled rule and
// returns the findings that meet the severity threshold.
func Run(ctx context.Context, opts Options) (*Result, error) {
	if err := rules.Validate(); err != nil {
		return nil, fmt.Errorf("invalid rule registry: %w", err)
	}

	patterns := opts.Patterns
	if len(patterns) == 0 {
		patterns = []string{DefaultPattern}
	}
	selected := slices.DeleteFunc(rules.Select(opts.Exclude), func(md rules.Metadata) bool {
		return md.Severity < opts.MinSeverity
	})

	baseDir := opts.Dir
	if baseDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("resolving working directory: %w", err)
		}
		baseDir = wd
	}

	cfg := &packages.Config{
		Context: ctx,
		Dir:     opts.Dir,
		Tests:   opts.IncludeTests,
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
			packages.NeedImports | packages.NeedSyntax | packages.NeedTypes |
			packages.NeedTypesInfo | packages.NeedTypesSizes | packages.NeedModule,
	}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, fmt.Errorf("loading packages: %w", err)
	}
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no packages matched %s", strings.Join(patterns, " "))
	}

	result := &Result{Findings: []diag.Finding{}}
	analyzable := make([]*packages.Package, 0, len(pkgs))
	for _, pkg := range pkgs {
		before := len(result.LoadErrors)
		for _, e := range pkg.Errors {
			result.LoadErrors = append(result.LoadErrors, e.Error())
		}
		for _, e := range pkg.TypeErrors {
			result.LoadErrors = append(result.LoadErrors, e.Error())
		}
		if pkg.Types == nil || pkg.TypesInfo == nil || pkg.Fset == nil || pkg.TypesSizes == nil || len(pkg.Syntax) == 0 {
			if len(result.LoadErrors) == before {
				result.LoadErrors = append(result.LoadErrors,
					fmt.Sprintf("%s: skipped because the package could not be loaded", pkg.PkgPath))
			}
			continue
		}
		if pkg.IllTyped {
			if len(result.LoadErrors) == before {
				result.LoadErrors = append(result.LoadErrors,
					fmt.Sprintf("%s: skipped because the package has type errors", pkg.PkgPath))
			}
			continue
		}
		analyzable = append(analyzable, pkg)
	}
	result.LoadErrors = dedupeStrings(result.LoadErrors)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Even when all rules are filtered out, report invalid scan targets.
	result.Packages = len(analyzable)
	if len(selected) == 0 {
		return result, nil
	}

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		upgrades = map[string]*moduleUpgrade{}
	)
	sem := make(chan struct{}, maxConcurrency())
	for _, pkg := range analyzable {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, ctx.Err()
		}
		wg.Add(1)
		go func(pkg *packages.Package) {
			defer wg.Done()
			defer func() { <-sem }()

			out := analyzePackage(pkg, selected, baseDir, opts)

			mu.Lock()
			defer mu.Unlock()
			result.Findings = append(result.Findings, out.findings...)
			result.Suppressed += out.suppressed
			result.LoadErrors = append(result.LoadErrors, out.ruleErrors...)
			if len(out.upgrade) > 0 {
				up := upgrades[pkg.Module.GoMod]
				if up == nil {
					up = &moduleUpgrade{goMod: pkg.Module.GoMod, current: pkg.Module.GoVersion, sites: map[diagKey]bool{}}
					upgrades[pkg.Module.GoMod] = up
				}
				// A set, not a sum: test variants analyze the same file twice.
				for k := range out.upgrade {
					up.sites[k] = true
				}
			}
		}(pkg)
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, up := range upgrades {
		f, ok := goModFinding(*up, NormalizeGoVersion(opts.TargetGoVersion), baseDir)
		if !ok {
			continue
		}
		if ignoredByConfig(opts.Ignore, f.File, f.Rule) {
			result.Suppressed++
			continue
		}
		result.Findings = append(result.Findings, f)
	}
	result.Findings = diag.Dedupe(result.Findings)
	diag.Sort(result.Findings)
	slices.Sort(result.LoadErrors) // rule failures arrive in goroutine order
	result.Findings, result.Baselined = opts.Baseline.Filter(result.Findings, baseDir)
	return result, nil
}

type packageResult struct {
	findings   []diag.Finding
	suppressed int
	// ruleErrors records rules that failed or panicked on this package.
	// They make the scan incomplete but do not stop the other rules.
	ruleErrors []string
	// upgrade counts, per modernize check, the findings that only a newer
	// go directive would allow (see Options.TargetGoVersion).
	upgrade map[diagKey]bool
}

// unit is one analyzer reporting under one rule ID: a plain rule, or one
// member of a suite (modernize/rangeint).
type unit struct {
	md       rules.Metadata
	id       string
	analyzer *analysis.Analyzer
}

func expandUnits(selected []rules.Metadata, exclude []string) []unit {
	var units []unit
	for _, md := range selected {
		switch {
		case md.Synthetic:
		case len(md.Suite) > 0:
			for _, a := range md.Suite {
				id := md.ID + "/" + a.Name
				if !excluded(exclude, id) {
					units = append(units, unit{md, id, a})
				}
			}
		default:
			units = append(units, unit{md, md.ID, md.Analyzer})
		}
	}
	return units
}

func excluded(exclude []string, id string) bool {
	for _, name := range exclude {
		if rules.Covers(name, id) {
			return true
		}
	}
	return false
}

// analyzePackage runs every selected rule against one package. Analyzers do
// not run concurrently for the same package: their diagnostics share the pass
// callback, and determinism is worth more than the small speedup.
func analyzePackage(pkg *packages.Package, selected []rules.Metadata, baseDir string, opts Options) packageResult {
	var out packageResult
	out.findings = make([]diag.Finding, 0, 4)
	fileCache := make(map[string][]byte)
	readFile := func(name string) ([]byte, error) {
		if data, ok := fileCache[name]; ok {
			return data, nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		fileCache[name] = data
		return data, nil
	}
	generated := make(map[string]bool)
	inline := make(map[string]*directives)
	for _, file := range pkg.Syntax {
		name := pkg.Fset.File(file.Pos()).Name()
		if !opts.IncludeGenerated && ast.IsGenerated(file) {
			generated[name] = true
			continue
		}
		if !hasDirective(file) {
			continue
		}
		if content, err := readFile(name); err == nil {
			inline[name] = parseDirectives(pkg.Fset, file, content)
		}
	}

	// silenced applies generated-file skipping, inline directives and
	// config ignores; it reports whether the finding was counted as
	// suppressed (generated files are skipped without counting).
	silenced := func(id string, pos token.Position) (skip bool) {
		if generated[pos.Filename] {
			return true
		}
		if inline[pos.Filename].suppresses(id, pos.Line) || ignoredByConfig(opts.Ignore, displayPath(baseDir, pos.Filename), id) {
			out.suppressed++
			return true
		}
		return false
	}

	drv := newDriver(pkg, pkg.TypesInfo, readFile)
	modernizeSeen := map[diagKey]bool{}
	var modernizeUnits []unit
	for _, u := range expandUnits(selected, opts.Exclude) {
		u := u
		var found []diag.Finding
		suppressedBefore := out.suppressed
		isModernize := len(u.md.Suite) > 0
		if isModernize {
			modernizeUnits = append(modernizeUnits, u)
		}
		err := drv.run(u.analyzer, func(d analysis.Diagnostic) {
			pos := pkg.Fset.Position(d.Pos)
			if !pos.IsValid() {
				return
			}
			if isModernize {
				modernizeSeen[diagKey{u.analyzer.Name, pos.Offset, pos.Filename, d.Message}] = true
			}
			if silenced(u.id, pos) {
				return
			}
			f := diag.Finding{
				Rule:       u.id,
				Category:   u.md.Category,
				Severity:   u.md.Severity,
				Message:    d.Message,
				Suggestion: u.md.Suggestion,
				File:       displayPath(baseDir, pos.Filename),
				Line:       pos.Line,
				Column:     pos.Column,
			}
			if len(d.SuggestedFixes) > 0 {
				f.Fix = materializeFix(pkg.Fset, pos.Filename, d.SuggestedFixes[0], u.md.FixDropImport, readFile)
			}
			found = append(found, f)
		})
		if err != nil {
			// Drop a failed rule's partial output: it may be incomplete in
			// ways that look like a clean result.
			out.suppressed = suppressedBefore
			out.ruleErrors = append(out.ruleErrors, fmt.Sprintf("rule %s failed on %s: %v", u.id, pkg.PkgPath, err))
			continue
		}
		out.findings = append(out.findings, found...)
	}

	if target, ok := upgradeTarget(pkg, selected, opts); ok && len(modernizeUnits) > 0 {
		out.upgrade = map[diagKey]bool{}
		gv, _ := rules.ByID("goversion")
		upgraded := newDriver(pkg, withGoVersion(pkg, target), readFile)
		for _, u := range modernizeUnits {
			err := upgraded.run(u.analyzer, func(d analysis.Diagnostic) {
				pos := pkg.Fset.Position(d.Pos)
				if !pos.IsValid() || modernizeSeen[diagKey{u.analyzer.Name, pos.Offset, pos.Filename, d.Message}] {
					return // allowed already, so not an upgrade opportunity
				}
				if silenced(gv.ID, pos) {
					return
				}
				out.upgrade[diagKey{u.analyzer.Name, pos.Offset, pos.Filename, d.Message}] = true
				out.findings = append(out.findings, diag.Finding{
					Rule:       gv.ID,
					Category:   gv.Category,
					Severity:   gv.Severity,
					Message:    fmt.Sprintf("with go %s: %s (%s)", strings.TrimPrefix(target, "go"), d.Message, u.analyzer.Name),
					Suggestion: gv.Suggestion,
					File:       displayPath(baseDir, pos.Filename),
					Line:       pos.Line,
					Column:     pos.Column,
				})
			})
			if err != nil {
				out.ruleErrors = append(out.ruleErrors, fmt.Sprintf("rule goversion (%s) failed on %s: %v", u.analyzer.Name, pkg.PkgPath, err))
			}
		}
	}
	return out
}

type diagKey struct {
	analyzer string
	offset   int
	file     string
	message  string
}

// runRule runs one analyzer (with its prerequisites) and turns a panic into
// an error, so a rule bug on unusual code costs that rule's results for one
// package, not the scan (or the interactive session, where a panic would
// wreck the terminal).
func runRule(md rules.Metadata, pass *analysis.Pass) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	_, err = md.Analyzer.Run(pass)
	return err
}

func ignoredByConfig(ignores []config.Ignore, file, rule string) bool {
	for _, ig := range ignores {
		if ig.Matches(file, rule) {
			return true
		}
	}
	return false
}

// hasDirective is a cheap check that skips parsing for the files without any
// gopherlens comment.
func hasDirective(file *ast.File) bool {
	for _, g := range file.Comments {
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, directivePrefix) {
				return true
			}
		}
	}
	return false
}

// maxConcurrency bounds how many packages are analyzed at once. Each pass
// holds the package's syntax trees and type information in memory, so a small
// cap keeps peak memory predictable on large repositories.
func maxConcurrency() int {
	n := runtime.GOMAXPROCS(0)
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	return n
}

func displayPath(baseDir, filename string) string {
	if baseDir == "" || filename == "" {
		return filename
	}
	rel, err := filepath.Rel(baseDir, filename)
	if err != nil || rel == "" || strings.HasPrefix(rel, "..") {
		return filename
	}
	return rel
}

func analysisModule(m *packages.Module) *analysis.Module {
	if m == nil {
		return nil
	}
	am := &analysis.Module{
		Path:      m.Path,
		Version:   m.Version,
		Main:      m.Main,
		Indirect:  m.Indirect,
		Dir:       m.Dir,
		GoMod:     m.GoMod,
		GoVersion: m.GoVersion,
		Time:      m.Time,
	}
	if m.Replace != nil {
		am.Replace = analysisModule(m.Replace)
	}
	if m.Error != nil {
		am.Error = &analysis.ModuleError{Err: m.Error.Err}
	}
	return am
}

func dedupeStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	seen := make(map[string]struct{}, len(values))
	out := values[:0]
	for _, v := range values {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
