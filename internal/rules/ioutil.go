package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
)

var ioUtilAnalyzer = &analysis.Analyzer{
	Name: "ioutil",
	Doc:  "reports use of the deprecated io/ioutil package",
	Run:  runIoutil,
}

// ioUtilReplacements maps deprecated io/ioutil identifiers to their
// replacements so the diagnostic can name the exact fix.
var ioUtilReplacements = map[string]string{
	"ReadAll":   "io.ReadAll",
	"ReadFile":  "os.ReadFile",
	"WriteFile": "os.WriteFile",
	"ReadDir":   "os.ReadDir (returns []fs.DirEntry instead of []fs.FileInfo and may return partial results on error; use entry.Info() for metadata)",
	"TempFile":  "os.CreateTemp",
	"TempDir":   "os.MkdirTemp",
	"NopCloser": "io.NopCloser",
	"Discard":   "io.Discard",
}

// ioUtilSafeFixes lists the replacements that are signature-compatible, so a
// call-site swap cannot break compilation and can be applied automatically.
// ReadDir is deliberately absent: os.ReadDir returns []fs.DirEntry rather
// than []fs.FileInfo, which needs a human decision at each call site.
var ioUtilSafeFixes = map[string]string{
	"ReadAll":   "io.ReadAll",
	"ReadFile":  "os.ReadFile",
	"WriteFile": "os.WriteFile",
	"TempFile":  "os.CreateTemp",
	"TempDir":   "os.MkdirTemp",
	"NopCloser": "io.NopCloser",
	"Discard":   "io.Discard",
}

func runIoutil(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		imports := collectImports(file)
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if packageQualifier(pass, sel.X) != "io/ioutil" {
				return true
			}
			replacement, ok := ioUtilReplacements[sel.Sel.Name]
			if !ok {
				replacement = "its io or os replacement"
			}
			d := analysis.Diagnostic{
				Pos:     sel.Pos(),
				Message: fmt.Sprintf("io/ioutil.%s is deprecated; use %s", sel.Sel.Name, replacement),
			}
			if edits, ok := ioutilFixEdits(pass.Fset, file, imports, sel); ok {
				d.SuggestedFixes = []analysis.SuggestedFix{{
					Message:   "use " + ioUtilSafeFixes[sel.Sel.Name],
					TextEdits: edits,
				}}
			}
			pass.Report(d)
			return true
		})
	}
	return nil, nil
}

// fileImport is one import spec with its resolved path and local qualifier.
type fileImport struct {
	spec *ast.ImportSpec
	path string
	name string
}

type fileImports struct {
	byPath map[string]fileImport
	decls  []*ast.GenDecl
}

func collectImports(file *ast.File) fileImports {
	fi := fileImports{byPath: make(map[string]fileImport)}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			continue
		}
		fi.decls = append(fi.decls, gd)
		for _, spec := range gd.Specs {
			is, ok := spec.(*ast.ImportSpec)
			if !ok {
				continue
			}
			p, err := strconv.Unquote(is.Path.Value)
			if err != nil {
				continue
			}
			name := path.Base(p)
			if is.Name != nil {
				name = is.Name.Name
			}
			fi.byPath[p] = fileImport{spec: is, path: p, name: name}
		}
	}
	return fi
}

// ioutilFixEdits builds the text edits that migrate one ioutil usage: the
// selector swap, plus an import for the replacement package when the file
// does not already import it. Removing the ioutil import is left to the fix
// applier, which can see whether other usages remain at apply time.
func ioutilFixEdits(fset *token.FileSet, file *ast.File, imports fileImports, sel *ast.SelectorExpr) ([]analysis.TextEdit, bool) {
	replacement, ok := ioUtilSafeFixes[sel.Sel.Name]
	if !ok {
		return nil, false
	}
	pkgPath, fn, _ := strings.Cut(replacement, ".")
	qualifier := pkgPath // io and os are single-element import paths
	var edits []analysis.TextEdit
	if imp, present := imports.byPath[pkgPath]; present {
		if imp.name == "_" || imp.name == "." {
			return nil, false // no usable qualifier for the replacement
		}
		qualifier = imp.name
	} else {
		edit, ok := addImportEdit(fset, file, imports, pkgPath)
		if !ok {
			return nil, false
		}
		edits = append(edits, edit)
	}
	edits = append(edits, analysis.TextEdit{
		Pos:     sel.Pos(),
		End:     sel.End(),
		NewText: []byte(qualifier + "." + fn),
	})
	return edits, true
}

// addImportEdit inserts an import for pkgPath, keeping the diff minimal:
// into an existing parenthesized block when there is one, by rewriting a
// lone import declaration into a block, or as a fresh declaration.
func addImportEdit(fset *token.FileSet, file *ast.File, imports fileImports, pkgPath string) (analysis.TextEdit, bool) {
	quoted := strconv.Quote(pkgPath)
	for _, gd := range imports.decls {
		if !gd.Lparen.IsValid() {
			continue
		}
		pos := gd.Rparen
		for _, spec := range gd.Specs {
			is, ok := spec.(*ast.ImportSpec)
			if !ok {
				continue
			}
			if p, err := strconv.Unquote(is.Path.Value); err == nil && p > pkgPath {
				pos = is.Pos()
				break
			}
		}
		at := lineStartPos(fset, pos)
		return analysis.TextEdit{Pos: at, End: at, NewText: []byte("\t" + quoted + "\n")}, true
	}
	switch len(imports.decls) {
	case 0:
		at := afterLinePos(fset, file.Name.End())
		return analysis.TextEdit{Pos: at, End: at, NewText: []byte("\nimport " + quoted + "\n")}, true
	case 1:
		gd := imports.decls[0]
		is, ok := gd.Specs[0].(*ast.ImportSpec)
		if !ok || len(gd.Specs) != 1 {
			return analysis.TextEdit{}, false
		}
		existing := is.Path.Value
		if is.Name != nil {
			existing = is.Name.Name + " " + existing
		}
		oldPath, _ := strconv.Unquote(is.Path.Value)
		lines := []string{"\t" + existing, "\t" + quoted}
		if pkgPath < oldPath {
			lines[0], lines[1] = lines[1], lines[0]
		}
		block := "import (\n" + lines[0] + "\n" + lines[1] + "\n)"
		return analysis.TextEdit{Pos: gd.Pos(), End: gd.End(), NewText: []byte(block)}, true
	default:
		last := imports.decls[len(imports.decls)-1]
		at := afterLinePos(fset, last.End())
		return analysis.TextEdit{Pos: at, End: at, NewText: []byte("import " + quoted + "\n")}, true
	}
}

func lineStartPos(fset *token.FileSet, pos token.Pos) token.Pos {
	f := fset.File(pos)
	return f.LineStart(f.Position(pos).Line)
}

// afterLinePos returns the start of the line following pos, or the end of the
// file when pos is on the last line.
func afterLinePos(fset *token.FileSet, pos token.Pos) token.Pos {
	f := fset.File(pos)
	line := f.Position(pos).Line + 1
	if line > f.LineCount() {
		return token.Pos(f.Base() + f.Size())
	}
	return f.LineStart(line)
}
