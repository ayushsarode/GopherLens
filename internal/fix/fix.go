// Package fix applies machine-applicable patches produced by the engine.
// Every application is verified against the scanned content first: a fix is
// only ever applied to a file that has not changed since the scan, so stale
// offsets can never corrupt a file.
package fix

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// ErrStale means the file no longer matches the content the fix was computed
// against. The caller should rescan instead of applying.
var ErrStale = errors.New("file changed since scan")

// Hash identifies file content for staleness checks.
func Hash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// Apply verifies content against f and returns the patched bytes. It never
// touches the filesystem; use Write to persist the result.
func Apply(content []byte, f *diag.Fix) ([]byte, error) {
	if f == nil || len(f.Edits) == 0 {
		return nil, errors.New("fix has no edits")
	}
	if Hash(content) != f.FileHash {
		return nil, ErrStale
	}
	out := content
	// Edits are sorted and non-overlapping; applying them back to front keeps
	// every earlier offset valid.
	for i := len(f.Edits) - 1; i >= 0; i-- {
		e := f.Edits[i]
		if e.Start < 0 || e.End > len(content) || e.Start > e.End {
			return nil, fmt.Errorf("edit [%d:%d] out of range", e.Start, e.End)
		}
		if string(content[e.Start:e.End]) != e.OldText {
			return nil, ErrStale
		}
		next := make([]byte, 0, len(out)-(e.End-e.Start)+len(e.NewText))
		next = append(next, out[:e.Start]...)
		next = append(next, e.NewText...)
		next = append(next, out[e.End:]...)
		out = next
	}
	if f.DropImportIfUnused != "" {
		out = dropUnusedImport(out, f.DropImportIfUnused)
	}
	return out, nil
}

// ApplyAll applies several fixes computed against the same content in one
// pass, so sibling findings in one file do not invalidate each other's
// offsets. Identical edits are applied once; fixes that are stale, out of
// range or overlap an already accepted edit are skipped whole. It returns
// the patched bytes and the number of fixes included.
func ApplyAll(content []byte, fixes []*diag.Fix) ([]byte, int) {
	hash := Hash(content)
	var merged []diag.Edit
	var drops []string
	applied := 0
	for _, f := range fixes {
		if f == nil || len(f.Edits) == 0 || f.FileHash != hash {
			continue
		}
		add, ok := mergeEdits(content, merged, f.Edits)
		if !ok {
			continue
		}
		merged = append(merged, add...)
		applied++
		if p := f.DropImportIfUnused; p != "" && !slices.Contains(drops, p) {
			drops = append(drops, p)
		}
	}
	if applied == 0 {
		return content, 0
	}
	// Sort by Start, then End: applied back to front, a replacement runs
	// before an insertion at the same offset, keeping earlier offsets valid.
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].Start != merged[j].Start {
			return merged[i].Start < merged[j].Start
		}
		return merged[i].End < merged[j].End
	})
	out := content
	for i := len(merged) - 1; i >= 0; i-- {
		e := merged[i]
		next := make([]byte, 0, len(out)-(e.End-e.Start)+len(e.NewText))
		next = append(next, out[:e.Start]...)
		next = append(next, e.NewText...)
		next = append(next, out[e.End:]...)
		out = next
	}
	for _, p := range drops {
		out = dropUnusedImport(out, p)
	}
	return out, applied
}

// mergeEdits validates one fix's edits against the file content and the
// edits already accepted for it. It returns the edits to add (identical
// duplicates dropped) and reports false when the fix must be skipped whole.
func mergeEdits(content []byte, accepted, edits []diag.Edit) ([]diag.Edit, bool) {
	var add []diag.Edit
	for _, e := range edits {
		if e.Start < 0 || e.End > len(content) || e.Start > e.End || string(content[e.Start:e.End]) != e.OldText {
			return nil, false
		}
		dup := false
		for _, a := range accepted {
			if e == a {
				dup = true
				break
			}
			if e.Start < a.End && a.Start < e.End {
				return nil, false
			}
		}
		for _, a := range add {
			if e == a {
				dup = true
				break
			}
		}
		if !dup {
			add = append(add, e)
		}
	}
	return add, true
}

// Write replaces the file's content atomically, preserving its permissions.
func Write(filename string, content []byte) error {
	info, err := os.Stat(filename)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(filename), ".gopherlens-fix-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filename)
}

// dropUnusedImport removes the import of pkgPath when no references to it
// remain after the edits. It is conservative: parse failures, blank or dot
// imports, and any remaining reference leave the content untouched.
func dropUnusedImport(content []byte, pkgPath string) []byte {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", content, parser.ParseComments)
	if err != nil {
		return content
	}
	var spec *ast.ImportSpec
	var decl *ast.GenDecl
	for _, d := range file.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			continue
		}
		for _, s := range gd.Specs {
			is, ok := s.(*ast.ImportSpec)
			if !ok {
				continue
			}
			if p, err := strconv.Unquote(is.Path.Value); err == nil && p == pkgPath {
				spec, decl = is, gd
			}
		}
	}
	if spec == nil {
		return content
	}
	name := path.Base(pkgPath)
	if spec.Name != nil {
		name = spec.Name.Name
	}
	if name == "_" || name == "." {
		return content
	}
	refs := 0
	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name && id != spec.Name {
			refs++
		}
		return true
	})
	if refs > 0 {
		return content
	}
	tf := fset.File(spec.Pos())
	var start, end int
	if decl.Lparen.IsValid() && len(decl.Specs) > 1 {
		line := tf.Position(spec.Pos()).Line
		start = lineOffset(tf, line)
		end = lineOffset(tf, line+1)
	} else {
		start = lineOffset(tf, tf.Position(decl.Pos()).Line)
		end = lineOffset(tf, tf.Position(decl.End()).Line+1)
	}
	if start >= end || end > len(content) {
		return content
	}
	out := make([]byte, 0, len(content)-(end-start))
	out = append(out, content[:start]...)
	out = append(out, content[end:]...)
	return out
}

func lineOffset(tf *token.File, line int) int {
	if line < 1 {
		return 0
	}
	if line > tf.LineCount() {
		return tf.Size()
	}
	return tf.Offset(tf.LineStart(line))
}
