package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

var regexpInLoopAnalyzer = &analysis.Analyzer{
	Name: "regexpinloop",
	Doc:  "reports regexp.Compile and regexp.MustCompile calls inside loops",
	Run:  runRegexpInLoop,
}

func runRegexpInLoop(pass *analysis.Pass) (any, error) {
	parents := parentMap(pass.Files)
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn := calledObject(pass, call)
			if !isPackageFunc(fn, "regexp", "MustCompile") && !isPackageFunc(fn, "regexp", "Compile") {
				return true
			}
			// Only constant patterns are safe candidates for reuse.
			if len(call.Args) != 1 || pass.TypesInfo.Types[call.Args[0]].Value == nil || !inRepeatedLoopClause(call, parents) {
				return true
			}
			pass.Reportf(call.Pos(), "regexp.%s inside a loop can compile the same pattern repeatedly", fn.Name())
			return true
		})
	}
	return nil, nil
}

func inRepeatedLoopClause(n ast.Node, parents map[ast.Node]ast.Node) bool {
	for p := parents[n]; p != nil; n, p = p, parents[p] {
		switch loop := p.(type) {
		case *ast.FuncLit, *ast.FuncDecl:
			return false
		case *ast.ForStmt:
			if n != loop.Init {
				return true
			}
		case *ast.RangeStmt:
			if n != loop.X {
				return true
			}
		}
		// Setup runs once for this loop, but may be inside another.
	}
	return false
}
