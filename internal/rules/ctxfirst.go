package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

var ctxFirstAnalyzer = &analysis.Analyzer{
	Name: "ctxfirst",
	Doc:  "reports functions whose first context.Context parameter is not the first parameter",
	Run:  runCtxFirst,
}

func runCtxFirst(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Type == nil || fn.Type.Params == nil {
				continue
			}
			index, ok := firstContextIndex(pass, fn.Type.Params)
			if ok && index > 0 {
				pass.Reportf(fn.Name.Pos(), "context.Context should be the first parameter; it is parameter %d", index+1)
			}
		}
	}
	return nil, nil
}

// firstContextIndex returns the zero-based position of the first
// context.Context parameter, counting parameters in source order.
func firstContextIndex(pass *analysis.Pass, params *ast.FieldList) (int, bool) {
	index := 0
	for _, field := range params.List {
		if isNamedType(pass.TypesInfo.TypeOf(field.Type), "context", "Context") {
			return index, true
		}
		index += max(1, len(field.Names))
	}
	return 0, false
}
