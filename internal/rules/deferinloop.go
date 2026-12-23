package rules

import (
	"go/ast"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/cfg"
)

var deferInLoopAnalyzer = &analysis.Analyzer{
	Name: "deferinloop",
	Doc:  "reports loop defers that can register multiple calls before the function returns",
	Run:  runDeferInLoop,
}

func runDeferInLoop(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		byBody := make(map[*ast.BlockStmt]map[*ast.DeferStmt]bool)
		ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
			stmt, ok := n.(*ast.DeferStmt)
			if !ok {
				return true
			}
			if body := loopDeferBody(stack); body != nil {
				if byBody[body] == nil {
					byBody[body] = make(map[*ast.DeferStmt]bool)
				}
				byBody[body][stmt] = true
			}
			return true
		})
		for body, candidates := range byBody {
			reportLoopDefers(pass, body, candidates)
		}
	}
	return nil, nil
}

// A function literal starts a new lifetime for defers, even inside a loop.
func loopDeferBody(stack []ast.Node) *ast.BlockStmt {
	var body *ast.BlockStmt
	inLoop := false
	for _, parent := range stack {
		switch n := parent.(type) {
		case *ast.FuncDecl:
			body = n.Body
		case *ast.FuncLit:
			body, inLoop = n.Body, false
		case *ast.ForStmt, *ast.RangeStmt:
			inLoop = true
		}
	}
	if !inLoop {
		return nil
	}
	return body
}

func reportLoopDefers(pass *analysis.Pass, body *ast.BlockStmt, candidates map[*ast.DeferStmt]bool) {
	graph := cfg.New(body, func(*ast.CallExpr) bool { return true })
	for _, block := range graph.Blocks {
		if !block.Live {
			continue
		}
		var defers []*ast.DeferStmt
		for _, node := range block.Nodes {
			if stmt, ok := node.(*ast.DeferStmt); ok && candidates[stmt] {
				defers = append(defers, stmt)
			}
		}
		if len(defers) == 0 || !blockRepeats(block) {
			continue
		}
		for _, stmt := range defers {
			pass.Reportf(stmt.Pos(), "defer inside a loop can accumulate pending calls until the function returns")
		}
	}
}

// Start at the successors: a defer can accumulate only if a nonempty path
// leads back to its block, possibly through an outer loop.
func blockRepeats(start *cfg.Block) bool {
	seen := make(map[*cfg.Block]bool)
	work := slices.Clone(start.Succs)
	for len(work) > 0 {
		b := work[len(work)-1]
		work = work[:len(work)-1]
		if b == start {
			return true
		}
		if !seen[b] {
			seen[b] = true
			work = append(work, b.Succs...)
		}
	}
	return false
}
