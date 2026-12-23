// Package diff computes line diffs for rendering machine-applicable patches.
// It is intentionally small: equal prefixes and suffixes are trimmed before
// an LCS pass, so localized edits diff in time proportional to the changed
// region rather than the whole file.
package diff

import "strings"

// Kind classifies a diff line.
type Kind int

const (
	Context Kind = iota
	Insert
	Delete
)

// Op is one line of a diff. OldLine and NewLine are 1-based. For an insert,
// OldLine is the old line the insertion follows (0 at the top of the file);
// for a delete, NewLine is the new line the deletion follows.
type Op struct {
	Kind    Kind
	Text    string
	OldLine int
	NewLine int
}

// Hunk is a run of changes with up to a fixed number of context lines.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	Ops                []Op
}

// Hunks diffs old against new and groups the changes into hunks with up to
// context surrounding lines. Identical inputs produce no hunks.
func Hunks(old, new string, context int) []Hunk {
	if context < 0 {
		context = 0
	}
	a, b := splitLines(old), splitLines(new)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	midA, midB := a[p:len(a)-s], b[p:len(b)-s]
	if len(midA) == 0 && len(midB) == 0 {
		return nil
	}
	var all []Op
	for i := max(0, p-context); i < p; i++ {
		all = append(all, Op{Kind: Context, Text: a[i], OldLine: i + 1, NewLine: i + 1})
	}
	all = append(all, diffMiddle(midA, midB, p)...)
	delta := len(midB) - len(midA)
	for i := len(a) - s; i < min(len(a), len(a)-s+context); i++ {
		all = append(all, Op{Kind: Context, Text: a[i], OldLine: i + 1, NewLine: i + 1 + delta})
	}
	return group(all, context)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// diffMiddle diffs the trimmed changed region. base is the number of equal
// prefix lines, so line numbers stay absolute.
func diffMiddle(a, b []string, base int) []Op {
	if len(a)*len(b) > 4_000_000 {
		// Degenerate fallback for huge changed regions: show the region
		// replaced instead of allocating an enormous LCS table.
		var ops []Op
		for i, text := range a {
			ops = append(ops, Op{Kind: Delete, Text: text, OldLine: base + i + 1, NewLine: base})
		}
		for j, text := range b {
			ops = append(ops, Op{Kind: Insert, Text: text, OldLine: base + len(a), NewLine: base + j + 1})
		}
		return ops
	}
	n, m := len(a), len(b)
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var ops []Op
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, Op{Kind: Context, Text: a[i], OldLine: base + i + 1, NewLine: base + j + 1})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, Op{Kind: Delete, Text: a[i], OldLine: base + i + 1, NewLine: base + j})
			i++
		default:
			ops = append(ops, Op{Kind: Insert, Text: b[j], OldLine: base + i, NewLine: base + j + 1})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, Op{Kind: Delete, Text: a[i], OldLine: base + i + 1, NewLine: base + j})
	}
	for ; j < m; j++ {
		ops = append(ops, Op{Kind: Insert, Text: b[j], OldLine: base + i, NewLine: base + j + 1})
	}
	return ops
}

// group merges changes whose context regions touch into single hunks.
func group(ops []Op, context int) []Hunk {
	var changes []int
	for i, op := range ops {
		if op.Kind != Context {
			changes = append(changes, i)
		}
	}
	var hunks []Hunk
	for k := 0; k < len(changes); {
		hi := changes[k]
		end := k + 1
		for end < len(changes) && changes[end]-hi <= 2*context+1 {
			hi = changes[end]
			end++
		}
		lo := max(0, changes[k]-context)
		stop := min(len(ops), hi+context+1)
		h := Hunk{Ops: ops[lo:stop]}
		for _, op := range h.Ops {
			if op.Kind != Insert {
				h.OldLines++
			}
			if op.Kind != Delete {
				h.NewLines++
			}
		}
		h.OldStart = h.Ops[0].OldLine
		h.NewStart = h.Ops[0].NewLine
		hunks = append(hunks, h)
		k = end
	}
	return hunks
}
