// Package report is written the way Go code looked a few releases ago.
// gopherlens suggests the newer forms that go.mod allows (modernize) and,
// when the toolchain is newer than go.mod, the ones an upgrade would allow
// (goversion).
package report

import (
	"errors"
	"io/fs"
	"sort"
	"strings"
	"sync"
)

// Go 1.21: min/max builtins, slices.Contains, slices.Sort.
func Clamp(v, lo, hi int) int {
	if v < lo {
		v = lo
	}
	if v > hi {
		v = hi
	}
	return v
}

func HasTag(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}

func Sorted(names []string) []string {
	sort.Strings(names)
	return names
}

// Go 1.22: range over int.
func Indexes(n int) []int {
	var out []int
	for i := 0; i < n; i++ {
		out = append(out, i)
	}
	return out
}

// Go 1.24: strings.SplitSeq and FieldsSeq avoid building a slice.
func CountWords(text string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		for range strings.Fields(line) {
			n++
		}
	}
	return n
}

// Go 1.25: sync.WaitGroup.Go.
func RunAll(jobs []func()) {
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job()
		}()
	}
	wg.Wait()
}

// Go 1.26: errors.AsType.
func MissingPath(err error) string {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Path
	}
	return ""
}

// Go 1.26: new(expr) instead of a pointer helper.
func intPtr(v int) *int { return &v }

func DefaultLimit() *int { return intPtr(50) }
