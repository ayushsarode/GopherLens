package engine

import (
	"go/token"
	"sort"

	"golang.org/x/tools/go/analysis"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/fix"
)

// materializeFix converts an analyzer's suggested fix into a concrete patch
// bound to the scanned file content. It returns nil when the edits cannot be
// resolved safely, leaving the finding report-only.
func materializeFix(fset *token.FileSet, filename string, sf analysis.SuggestedFix, dropImport string, readFile func(string) ([]byte, error)) *diag.Fix {
	content, err := readFile(filename)
	if err != nil {
		return nil
	}
	edits := make([]diag.Edit, 0, len(sf.TextEdits))
	for _, te := range sf.TextEdits {
		// A fix is bound to one file's content. Edits elsewhere (some
		// rewrites touch another file of the package) cannot be verified
		// or applied with it, so such a fix stays report-only.
		if f := fset.File(te.Pos); f == nil || f.Name() != filename {
			return nil
		}
		start := fset.Position(te.Pos).Offset
		end := fset.Position(te.End).Offset
		if start < 0 || end < start || end > len(content) {
			return nil
		}
		if start == end && len(te.NewText) == 0 {
			continue // some analyzers emit empty edits; they change nothing
		}
		edits = append(edits, diag.Edit{
			Start:   start,
			End:     end,
			OldText: string(content[start:end]),
			NewText: string(te.NewText),
		})
	}
	if len(edits) == 0 {
		return nil
	}
	// Order by Start, then End, so an insertion sorts before a replacement
	// beginning at the same offset and is not mistaken for an overlap.
	sort.Slice(edits, func(i, j int) bool {
		if edits[i].Start != edits[j].Start {
			return edits[i].Start < edits[j].Start
		}
		return edits[i].End < edits[j].End
	})
	for i := 1; i < len(edits); i++ {
		if edits[i].Start < edits[i-1].End {
			return nil // overlapping edits cannot be applied safely
		}
	}
	return &diag.Fix{
		Edits:              edits,
		FileHash:           fix.Hash(content),
		DropImportIfUnused: dropImport,
	}
}
