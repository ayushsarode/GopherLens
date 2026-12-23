// Package baseline records the findings a project has accepted, so that a
// scan only reports new ones. It is how an existing codebase adopts
// gopherlens in CI without fixing everything first.
//
// A finding is identified by a fingerprint of its rule, file, message and
// the text of its source line, not by its line number: adding code above a
// baselined finding must not make it reappear. Identical fingerprints are
// counted, so a second copy of a baselined problem is still reported.
package baseline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

const version = 1

// Entry is one accepted finding. Line and Message are kept for people
// reading the file; only Fingerprint is used for matching.
type Entry struct {
	Rule        string `json:"rule"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Message     string `json:"message"`
	Fingerprint string `json:"fingerprint"`
}

// Baseline is the set of accepted findings.
type Baseline struct {
	Version  int     `json:"version"`
	Findings []Entry `json:"findings"`
}

// Load reads a baseline file.
func Load(name string) (*Baseline, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if b.Version != version {
		return nil, fmt.Errorf("%s: unsupported baseline version %d", name, b.Version)
	}
	return &b, nil
}

// Build creates a baseline from findings. Paths are resolved against
// baseDir to read source lines.
func Build(findings []diag.Finding, baseDir string) *Baseline {
	lines := newLineReader(baseDir)
	b := &Baseline{Version: version, Findings: make([]Entry, 0, len(findings))}
	for _, f := range findings {
		b.Findings = append(b.Findings, Entry{
			Rule:        f.Rule,
			File:        filepath.ToSlash(f.File),
			Line:        f.Line,
			Message:     f.Message,
			Fingerprint: Fingerprint(f, lines.line(f.File, f.Line)),
		})
	}
	sort.SliceStable(b.Findings, func(i, j int) bool {
		a, c := b.Findings[i], b.Findings[j]
		if a.File != c.File {
			return a.File < c.File
		}
		if a.Line != c.Line {
			return a.Line < c.Line
		}
		return a.Rule < c.Rule
	})
	return b
}

// Write saves the baseline as indented JSON, so changes review well.
func (b *Baseline) Write(name string) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(data, '\n'), 0o644)
}

// Filter drops the findings the baseline accepts and returns the rest with
// the number dropped.
func (b *Baseline) Filter(findings []diag.Finding, baseDir string) ([]diag.Finding, int) {
	if b == nil || len(b.Findings) == 0 {
		return findings, 0
	}
	budget := make(map[string]int, len(b.Findings))
	for _, e := range b.Findings {
		budget[e.Fingerprint]++
	}
	lines := newLineReader(baseDir)
	kept := make([]diag.Finding, 0, len(findings))
	dropped := 0
	for _, f := range findings {
		fp := Fingerprint(f, lines.line(f.File, f.Line))
		if budget[fp] > 0 {
			budget[fp]--
			dropped++
			continue
		}
		kept = append(kept, f)
	}
	return kept, dropped
}

// Fingerprint identifies a finding independently of its line number.
// Whitespace in the source line is normalized so reindenting does not count
// as a change.
func Fingerprint(f diag.Finding, sourceLine string) string {
	h := sha256.New()
	for _, part := range []string{f.Rule, filepath.ToSlash(f.File), f.Message, strings.Join(strings.Fields(sourceLine), " ")} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

type lineReader struct {
	baseDir string
	files   map[string][]string
}

func newLineReader(baseDir string) *lineReader {
	return &lineReader{baseDir: baseDir, files: make(map[string][]string)}
}

func (r *lineReader) line(file string, n int) string {
	lines, ok := r.files[file]
	if !ok {
		p := file
		if !filepath.IsAbs(p) {
			p = filepath.Join(r.baseDir, p)
		}
		if data, err := os.ReadFile(p); err == nil {
			lines = strings.Split(string(data), "\n")
		}
		r.files[file] = lines
	}
	if n < 1 || n > len(lines) {
		return ""
	}
	return lines[n-1]
}
