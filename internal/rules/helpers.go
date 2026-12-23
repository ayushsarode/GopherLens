package rules

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

// parentMap indexes the syntactic parent of every node in files. The AST does
// not expose parent links, so rules that need surrounding context (for
// example "is this statement inside a loop?") consult this map.
func parentMap(files []*ast.File) map[ast.Node]ast.Node {
	parents := make(map[ast.Node]ast.Node)
	for _, file := range files {
		var stack []ast.Node
		ast.Inspect(file, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			if len(stack) > 0 {
				parents[n] = stack[len(stack)-1]
			}
			stack = append(stack, n)
			return true
		})
	}
	return parents
}

// calledObject returns the function or method invoked by call, or nil when the
// callee is not statically resolvable (for example a function value).
func calledObject(pass *analysis.Pass, call *ast.CallExpr) *types.Func {
	var ident *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		ident = fun
	case *ast.SelectorExpr:
		ident = fun.Sel
	default:
		return nil
	}
	fn, _ := pass.TypesInfo.Uses[ident].(*types.Func)
	return fn
}

// isPackageFunc reports whether fn is the package-level function pkgPath.name.
func isPackageFunc(fn *types.Func, pkgPath, name string) bool {
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == pkgPath && fn.Name() == name
}

// isMethodOf reports whether call invokes method of the named type
// pkgPath.typeName. Pointer receivers are accepted.
func isMethodOf(pass *analysis.Pass, call *ast.CallExpr, pkgPath, typeName, method string) bool {
	fn := calledObject(pass, call)
	if fn == nil || fn.Name() != method {
		return false
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return false
	}
	recv := types.Unalias(sig.Recv().Type())
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = ptr.Elem()
	}
	return isNamedType(recv, pkgPath, typeName)
}

// isNamedType follows aliases, but a pointer is distinct from its element.
func isNamedType(t types.Type, pkgPath, name string) bool {
	if t == nil {
		return false
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == pkgPath && obj.Name() == name
}

// packageQualifier returns the import path denoted by the package identifier
// in a qualified expression such as http.Get, or "" for anything else.
func packageQualifier(pass *analysis.Pass, expr ast.Expr) string {
	ident, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok {
		return ""
	}
	pkgName, ok := pass.TypesInfo.Uses[ident].(*types.PkgName)
	if !ok {
		return ""
	}
	return pkgName.Imported().Path()
}

// isPackageVar reports whether expr denotes the package-level variable
// pkgPath.name, for example http.DefaultClient.
func isPackageVar(pass *analysis.Pass, expr ast.Expr, pkgPath, name string) bool {
	var id *ast.Ident
	switch x := ast.Unparen(expr).(type) {
	case *ast.Ident: // dot import or a reference within the package
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return false
	}
	v, ok := pass.TypesInfo.Uses[id].(*types.Var)
	return ok && v.Pkg() != nil && v.Pkg().Path() == pkgPath && v.Pkg().Scope().Lookup(name) == v
}

// implementsError reports whether t implements the built-in error interface.
func implementsError(t types.Type) bool {
	if t == nil || isUntypedNil(t) {
		return false
	}
	t = types.Unalias(t)
	if tp, ok := t.(*types.TypeParam); ok {
		t = tp.Constraint()
	}
	if t == nil {
		return false
	}
	return types.Implements(t, errorInterface)
}

func isUntypedNil(t types.Type) bool {
	return t == types.Typ[types.UntypedNil]
}
