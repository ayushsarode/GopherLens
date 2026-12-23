package rules

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

var errorCompareAnalyzer = &analysis.Analyzer{
	Name: "errorcompare",
	Doc:  "flags direct error comparisons for review when wrapped errors should also match",
	Run:  runErrorCompare,
}

func runErrorCompare(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		imports := collectImports(file)
		ast.Inspect(file, func(n ast.Node) bool {
			bin, ok := n.(*ast.BinaryExpr)
			if !ok || (bin.Op != token.EQL && bin.Op != token.NEQ) {
				return true
			}
			left := pass.TypesInfo.TypeOf(bin.X)
			right := pass.TypesInfo.TypeOf(bin.Y)
			if left == nil || right == nil || isUntypedNil(left) || isUntypedNil(right) {
				return true
			}
			// io.Reader requires EOF itself so callers can use equality.
			if isPackageVar(pass, bin.X, "io", "EOF") || isPackageVar(pass, bin.Y, "io", "EOF") {
				return true
			}
			if implementsError(left) && implementsError(right) {
				d := analysis.Diagnostic{
					Pos:     bin.OpPos,
					Message: "Direct error comparison with " + bin.Op.String() + "; use errors.Is if wrapped errors should also match.",
				}
				if edits, ok := errorCompareFix(pass, file, imports, bin); ok {
					d.SuggestedFixes = []analysis.SuggestedFix{{
						Message:   "use errors.Is",
						TextEdits: edits,
					}}
				}
				pass.Report(d)
			}
			return true
		})
	}
	return nil, nil
}

// errorCompareFix rewrites x == y as errors.Is(x, y) and x != y as
// !errors.Is(x, y). The operands are left untouched: the call wraps them, and
// a call or unary ! binds tighter than any binary operator, so the result
// parses the same wherever the comparison stood. A comparison written
// sentinel-first (ErrX == err) gets no fix: errors.Is(ErrX, err) would
// unwrap the wrong side.
func errorCompareFix(pass *analysis.Pass, file *ast.File, imports fileImports, bin *ast.BinaryExpr) ([]analysis.TextEdit, bool) {
	if isSentinel(pass, bin.X) && !isSentinel(pass, bin.Y) {
		return nil, false
	}
	scope := pass.TypesInfo.Scopes[file]
	if scope == nil {
		return nil, false
	}
	scope = scope.Innermost(bin.Pos())
	var edits []analysis.TextEdit
	qualifier := "errors"
	if imp, ok := imports.byPath["errors"]; ok {
		if imp.name == "_" || imp.name == "." {
			return nil, false
		}
		qualifier = imp.name
		if _, obj := scope.LookupParent(qualifier, bin.Pos()); !isErrorsPkg(obj) {
			return nil, false // the import is shadowed here
		}
	} else {
		if _, obj := scope.LookupParent(qualifier, bin.Pos()); obj != nil {
			return nil, false // "errors" names something else here
		}
		edit, ok := addImportEdit(pass.Fset, file, imports, "errors")
		if !ok {
			return nil, false
		}
		edits = append(edits, edit)
	}
	call := qualifier + ".Is("
	if bin.Op == token.NEQ {
		call = "!" + call
	}
	return append(edits,
		analysis.TextEdit{Pos: bin.X.Pos(), End: bin.X.Pos(), NewText: []byte(call)},
		analysis.TextEdit{Pos: bin.X.End(), End: bin.Y.Pos(), NewText: []byte(", ")},
		analysis.TextEdit{Pos: bin.Y.End(), End: bin.Y.End(), NewText: []byte(")")},
	), true
}

func isErrorsPkg(obj types.Object) bool {
	pkg, ok := obj.(*types.PkgName)
	return ok && pkg.Imported().Path() == "errors"
}

// isSentinel reports whether e names a package-level variable, the usual
// shape of an error target such as ErrNotFound or io.ErrUnexpectedEOF.
func isSentinel(pass *analysis.Pass, e ast.Expr) bool {
	var id *ast.Ident
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return false
	}
	v, ok := pass.TypesInfo.Uses[id].(*types.Var)
	return ok && v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
}
