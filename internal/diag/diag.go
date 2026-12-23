// Package diag defines the finding model shared by the analysis engine,
// the rule set and the output formatters.
package diag

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Category groups findings by the class of problem they report.
type Category string

const (
	CategoryBug           Category = "bug"
	CategoryConcurrency   Category = "concurrency"
	CategoryErrorHandling Category = "error-handling"
	CategoryPerformance   Category = "performance"
	CategoryReliability   Category = "reliability"
	// CategoryModernize marks code that a newer Go feature or API, allowed
	// by the module's go version (or by an upgrade of it), expresses better.
	CategoryModernize Category = "modernize"
	CategoryStyle     Category = "style"
)

func (c Category) String() string { return string(c) }

// Severity ranks how urgent a finding is. Zero is invalid on purpose so that
// unset option values can be normalized by callers.
type Severity int

const (
	Low Severity = iota + 1
	Medium
	High
)

func (s Severity) String() string {
	switch s {
	case Low:
		return "low"
	case Medium:
		return "medium"
	case High:
		return "high"
	default:
		return "unknown"
	}
}

// MarshalJSON renders a severity as its lowercase name.
func (s Severity) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.String())
}

// UnmarshalJSON parses a severity from its lowercase name.
func (s *Severity) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err != nil {
		return err
	}
	parsed, err := ParseSeverity(name)
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}

// ParseSeverity converts a user-supplied severity name into a Severity.
func ParseSeverity(name string) (Severity, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "low":
		return Low, nil
	case "medium":
		return Medium, nil
	case "high":
		return High, nil
	default:
		return 0, fmt.Errorf("invalid severity %q: expected low, medium or high", name)
	}
}

// Edit replaces the byte range [Start, End) of a file with NewText. OldText
// is the exact content of that range at scan time and is re-verified before
// the edit is applied.
type Edit struct {
	Start   int    `json:"start"`
	End     int    `json:"end"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

// Fix is a machine-applicable patch for a finding. Edits are sorted by Start
// and must not overlap. FileHash is the SHA-256 of the file content the edits
// were computed against: a fix may only be applied while the file is
// unchanged, which keeps patches from ever landing on stale offsets.
type Fix struct {
	Edits    []Edit `json:"edits"`
	FileHash string `json:"fileHash"`
	// DropImportIfUnused names an import path to remove after the edits when
	// no references to it remain (for example io/ioutil after its last use).
	DropImportIfUnused string `json:"dropImportIfUnused,omitempty"`
}

// Finding is a single rule violation reported at a source position.
type Finding struct {
	Rule       string   `json:"rule"`
	Category   Category `json:"category"`
	Severity   Severity `json:"severity"`
	Message    string   `json:"message"`
	Suggestion string   `json:"suggestion,omitempty"`
	File       string   `json:"file"`
	Line       int      `json:"line"`
	Column     int      `json:"column"`
	// Fix is the machine-applicable patch, when the rule can emit one. It is
	// excluded from JSON so the report format stays unchanged.
	Fix *Fix `json:"-"`
}

// Sort orders findings deterministically by location, then rule and message.
func Sort(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		switch {
		case a.File != b.File:
			return a.File < b.File
		case a.Line != b.Line:
			return a.Line < b.Line
		case a.Column != b.Column:
			return a.Column < b.Column
		case a.Rule != b.Rule:
			return a.Rule < b.Rule
		default:
			return a.Message < b.Message
		}
	})
}

// Dedupe removes findings that are identical in every field. Duplicates occur
// when test variants of a package are loaded, since the same file is then
// analyzed more than once. It filters in place and returns the shortened
// slice, so callers must not retain the original slice afterwards.
func Dedupe(findings []Finding) []Finding {
	seen := make(map[Finding]struct{}, len(findings))
	out := findings[:0]
	for _, f := range findings {
		// The fix is derived from the finding's location and file content, so
		// it adds no identity; test-variant duplicates materialize separate
		// Fix pointers for the same violation.
		key := f
		key.Fix = nil
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, f)
	}
	return out
}

// Summary aggregates counts for reporting.
type Summary struct {
	Files      int            `json:"files"`
	Findings   int            `json:"findings"`
	BySeverity map[string]int `json:"bySeverity"`
}

// Summarize computes the aggregate counts for a set of findings.
func Summarize(findings []Finding) Summary {
	files := make(map[string]struct{}, len(findings))
	bySeverity := map[string]int{
		Low.String():    0,
		Medium.String(): 0,
		High.String():   0,
	}
	for _, f := range findings {
		files[f.File] = struct{}{}
		bySeverity[f.Severity.String()]++
	}
	return Summary{
		Files:      len(files),
		Findings:   len(findings),
		BySeverity: bySeverity,
	}
}
