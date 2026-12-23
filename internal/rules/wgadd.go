package rules

import (
	"go/ast"
	"go/constant"

	"golang.org/x/tools/go/analysis"
)

var waitGroupAddAnalyzer = &analysis.Analyzer{
	Name: "wgadd",
	Doc:  "reports sync.WaitGroup.Add calls made inside a goroutine",
	Run:  runWaitGroupAdd,
}

func runWaitGroupAdd(pass *analysis.Pass) (any, error) {
	parents := parentMap(pass.Files)
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isMethodOf(pass, call, "sync", "WaitGroup", "Add") {
				return true
			}
			delta := pass.TypesInfo.Types[call.Args[len(call.Args)-1]].Value
			if delta != nil && constant.Sign(delta) <= 0 {
				return true
			}
			if _, direct := parents[call].(*ast.GoStmt); !direct {
				body := wgGoroutineBody(call, parents)
				if body == nil {
					return true
				}
				recv := ast.Unparen(call.Fun).(*ast.SelectorExpr).X
				if len(call.Args) == 2 { // method expression: (*sync.WaitGroup).Add(wg, delta)
					recv = call.Args[0]
				}
				if wgLocalReceiver(pass, recv, body) {
					return true
				}
			}
			pass.Reportf(call.Pos(), "sync.WaitGroup.Add called inside a goroutine; this can race with Wait")
			return true
		})
	}
	return nil, nil
}

// Cross a literal boundary only when the literal itself is invoked.
func wgGoroutineBody(n ast.Node, parents map[ast.Node]ast.Node) *ast.BlockStmt {
	for p := parents[n]; p != nil; p = parents[p] {
		lit, ok := p.(*ast.FuncLit)
		if !ok {
			continue
		}
		var fun ast.Expr = lit
		for {
			paren, ok := parents[fun].(*ast.ParenExpr)
			if !ok {
				break
			}
			fun = paren
		}
		invocation, ok := parents[fun].(*ast.CallExpr)
		if !ok || invocation.Fun != fun {
			return nil
		}
		if _, ok := parents[invocation].(*ast.GoStmt); ok {
			return lit.Body
		}
	}
	return nil
}

func wgLocalReceiver(pass *analysis.Pass, recv ast.Expr, body *ast.BlockStmt) bool {
	for {
		switch x := ast.Unparen(recv).(type) {
		case *ast.SelectorExpr:
			recv = x.X
		case *ast.StarExpr:
			recv = x.X
		case *ast.UnaryExpr:
			recv = x.X
		case *ast.IndexExpr:
			recv = x.X
		case *ast.Ident:
			obj := pass.TypesInfo.Uses[x]
			return obj != nil && body.Pos() <= obj.Pos() && obj.Pos() < body.End()
		default:
			return false
		}
	}
}
