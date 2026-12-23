// Package rules implements GopherLens' analysis rules on top of
// golang.org/x/tools/go/analysis.
//
// Each rule is a self-contained analysis pass with no prerequisite analyzers.
// The engine runs them directly and attaches the metadata below to their
// diagnostics, so an analyzer only needs to decide when to report.
package rules

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/modernize"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// Metadata describes a rule. The analyzer decides where and how often the
// rule fires; Metadata supplies identity, severity and remediation guidance
// that the CLI renders and the engine attaches to every finding.
type Metadata struct {
	ID          string
	Title       string
	Description string
	Category    diag.Category
	Severity    diag.Severity
	Suggestion  string
	Analyzer    *analysis.Analyzer
	// Suite, when set instead of Analyzer, makes the rule a family of
	// analyzers. Each reports as ID/analyzer-name (modernize/rangeint), and
	// either the family ID or the full name can be excluded or ignored.
	Suite []*analysis.Analyzer
	// Synthetic rules have no analyzer of their own: the engine derives
	// their findings (goversion compares two modernize runs).
	Synthetic bool
	// FixDropImport names an import path that applying this rule's suggested
	// fixes may leave unused (for example io/ioutil). The fix applier removes
	// it only when no references remain after the edits.
	FixDropImport string
}

// registry is ordered alphabetically by ID so user-facing listings and the
// order in which analyzers run are stable.
var registry = []Metadata{
	{
		ID:          "ctxfirst",
		Title:       "context.Context is not the first parameter",
		Description: "Go convention places context.Context first in a parameter list, which keeps call sites uniform and makes cancellation explicit.",
		Category:    diag.CategoryStyle,
		Severity:    diag.Low,
		Suggestion:  "move ctx context.Context to the first parameter position",
		Analyzer:    ctxFirstAnalyzer,
	},
	{
		ID:          "deferinloop",
		Title:       "defer inside a loop",
		Description: "A loop can register this deferred call more than once before the function returns, potentially keeping resources open across iterations.",
		Category:    diag.CategoryBug,
		Severity:    diag.Medium,
		Suggestion:  "if cleanup belongs to each iteration, release resources explicitly or defer cleanup in a helper function",
		Analyzer:    deferInLoopAnalyzer,
	},
	{
		ID:          "errorcompare",
		Title:       "errors compared with == or !=",
		Description: "Direct comparison checks equality. Use errors.Is when a wrapped error should also match the target.",
		Category:    diag.CategoryErrorHandling,
		Severity:    diag.Low,
		Suggestion:  "use errors.Is(err, target) or !errors.Is(err, target) for wrapped errors; keep == or != for exact matches",
		Analyzer:    errorCompareAnalyzer,
	},
	{
		ID:          "errorwrap",
		Title:       "error formatted without %w",
		Description: "Formatting an error with %v or %s inside fmt.Errorf produces a new error and discards the chain, which defeats errors.Is and errors.As.",
		Category:    diag.CategoryErrorHandling,
		Severity:    diag.Low,
		Suggestion:  "use %w to wrap the error, or %v deliberately when the chain should be dropped",
		Analyzer:    errorWrapAnalyzer,
	},
	{
		ID:          "goversion",
		Title:       "newer Go features are available by raising the go directive",
		Description: "The toolchain is newer than the go version declared in go.mod, and code in this module could use features of that newer version. Raising the go directive enables them; the module then needs at least that toolchain to build.",
		Category:    diag.CategoryModernize,
		Severity:    diag.Low,
		Suggestion:  "apply the fix on go.mod to raise the go directive, rescan, then apply the modernize fixes it unlocks",
		Synthetic:   true,
	},
	{
		ID:          "httpdefaultclient",
		Title:       "HTTP request without a timeout",
		Description: "http.DefaultClient has a zero timeout, so a stalled server can block the calling goroutine forever.",
		Category:    diag.CategoryReliability,
		Severity:    diag.Medium,
		Suggestion:  "use an http.Client with an explicit Timeout, or pass a context with a deadline",
		Analyzer:    httpDefaultClientAnalyzer,
	},
	{
		ID:            "ioutil",
		Title:         "use of the deprecated io/ioutil package",
		Description:   "io/ioutil was deprecated in Go 1.16 in favor of io and os.",
		Category:      diag.CategoryStyle,
		Severity:      diag.Low,
		Suggestion:    "migrate to the corresponding API in io or os",
		Analyzer:      ioUtilAnalyzer,
		FixDropImport: "io/ioutil",
	},
	{
		ID:          "modernize",
		Title:       "code can use a newer Go feature or API",
		Description: "A newer language feature or standard library API, allowed by the go version this file is built with, expresses this more simply. These checks come from golang.org/x/tools/go/analysis/passes/modernize, the suite gopls uses.",
		Category:    diag.CategoryModernize,
		Severity:    diag.Low,
		Suggestion:  "apply the suggested rewrite; it keeps the behavior and only uses what the module's go version allows",
		Suite:       modernize.Suite,
	},
	{
		ID:          "regexpinloop",
		Title:       "regexp compiled inside a loop",
		Description: "Repeatedly compiling the same constant pattern inside a loop is avoidable work.",
		Category:    diag.CategoryPerformance,
		Severity:    diag.Low,
		Suggestion:  "compile the pattern once (package-level variable or before the loop) and reuse the *regexp.Regexp",
		Analyzer:    regexpInLoopAnalyzer,
	},
	{
		ID:          "wgadd",
		Title:       "sync.WaitGroup.Add called inside a goroutine",
		Description: "Adding to a WaitGroup from inside a goroutine can race with Wait and trigger 'WaitGroup misuse: Add called concurrently with Wait'.",
		Category:    diag.CategoryConcurrency,
		Severity:    diag.Medium,
		Suggestion:  "if the counter can be zero, call wg.Add before starting the goroutine so Wait cannot return early",
		Analyzer:    waitGroupAddAnalyzer,
	},
}

// All returns every registered rule. The result is a copy; callers may modify
// it without affecting the registry.
func All() []Metadata {
	return append([]Metadata(nil), registry...)
}

// ByID looks up a rule by its identifier. A suite member such as
// modernize/rangeint returns its family's metadata with the member's own ID
// and title.
func ByID(id string) (Metadata, bool) {
	family, member, isMember := strings.Cut(id, "/")
	for _, md := range registry {
		if md.ID == id {
			return md, true
		}
		if isMember && md.ID == family {
			for _, a := range md.Suite {
				if a.Name == member {
					md.ID = id
					md.Analyzer = a
					md.Suite = nil
					if title, _, _ := strings.Cut(strings.TrimSpace(a.Doc), "\n"); title != "" {
						md.Title = title
					}
					return md, true
				}
			}
		}
	}
	return Metadata{}, false
}

// Covers reports whether a rule name given by the user (in -exclude, a
// directive or the config) covers the finding rule id: the same rule, its
// family (modernize covers modernize/rangeint), or "all".
func Covers(name, id string) bool {
	return name == id || name == "all" || strings.HasPrefix(id, name+"/")
}

// Select returns the rules that are not listed in exclude. Unknown IDs in
// exclude are ignored; use Unknown to surface them to the user.
func Select(exclude []string) []Metadata {
	skip := make(map[string]bool, len(exclude))
	for _, id := range exclude {
		skip[id] = true
	}
	selected := make([]Metadata, 0, len(registry))
	for _, md := range registry {
		if !skip[md.ID] {
			selected = append(selected, md)
		}
	}
	return selected
}

// Unknown returns the identifiers in ids that do not name a registered rule,
// preserving input order and dropping duplicates.
func Unknown(ids []string) []string {
	var unknown []string
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, ok := ByID(id); !ok {
			unknown = append(unknown, id)
		}
	}
	return unknown
}

// Validate checks that the registry is internally consistent and that every
// analyzer is acceptable to the analysis package. The engine calls it once
// before running anything; tests assert it too.
func Validate() error {
	analyzers := make([]*analysis.Analyzer, 0, len(registry))
	seen := make(map[string]bool, len(registry))
	for _, md := range registry {
		switch {
		case md.ID == "":
			return errors.New("rule with empty ID")
		case seen[md.ID]:
			return fmt.Errorf("duplicate rule ID %q", md.ID)
		case md.Synthetic:
			if md.Analyzer != nil || len(md.Suite) > 0 {
				return fmt.Errorf("synthetic rule %q has analyzers", md.ID)
			}
		case len(md.Suite) > 0:
			if md.Analyzer != nil {
				return fmt.Errorf("rule %q has both an analyzer and a suite", md.ID)
			}
			analyzers = append(analyzers, md.Suite...)
		case md.Analyzer == nil:
			return fmt.Errorf("rule %q has no analyzer", md.ID)
		case md.Analyzer.Name != md.ID:
			return fmt.Errorf("rule %q: analyzer name is %q", md.ID, md.Analyzer.Name)
		default:
			analyzers = append(analyzers, md.Analyzer)
		}
		seen[md.ID] = true
	}
	return analysis.Validate(analyzers)
}
