package rules

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

var httpDefaultClientAnalyzer = &analysis.Analyzer{
	Name: "httpdefaultclient",
	Doc:  "reports HTTP requests that use http.DefaultClient, which has no timeout",
	Run:  runHTTPDefaultClient,
}

// packageLevelHTTPRequests are the net/http package functions that issue a
// request through http.DefaultClient.
var packageLevelHTTPRequests = map[string]bool{
	"Get":      true,
	"Head":     true,
	"Post":     true,
	"PostForm": true,
}

// clientHTTPRequests are the *http.Client methods worth reporting when the
// receiver is http.DefaultClient.
var clientHTTPRequests = map[string]bool{
	"Do":       true,
	"Get":      true,
	"Head":     true,
	"Post":     true,
	"PostForm": true,
}

func runHTTPDefaultClient(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn := calledObject(pass, call)
			if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "net/http" {
				return true
			}
			sig, ok := fn.Type().(*types.Signature)
			if !ok {
				return true
			}
			switch {
			case sig.Recv() == nil && packageLevelHTTPRequests[fn.Name()]:
				// http.Get, http.Post, ... all use http.DefaultClient.
				pass.Reportf(call.Pos(), "HTTP request uses http.DefaultClient, which has no timeout; a stalled request can block indefinitely")
			case sig.Recv() != nil && clientHTTPRequests[fn.Name()]:
				sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
				if !ok || !isPackageVar(pass, sel.X, "net/http", "DefaultClient") {
					return true
				}
				pass.Reportf(call.Pos(), "HTTP request uses http.DefaultClient, which has no timeout; a stalled request can block indefinitely")
			}
			return true
		})
	}
	return nil, nil
}
