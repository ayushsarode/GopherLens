package rules

import (
	"go/ast"
	"go/constant"
	"go/token"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
)

var errorWrapAnalyzer = &analysis.Analyzer{
	Name: "errorwrap",
	Doc:  "reports fmt.Errorf calls that format an error without %w, losing the error chain",
	Run:  runErrorWrap,
}

func runErrorWrap(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if !isPackageFunc(calledObject(pass, call), "fmt", "Errorf") {
				return true
			}
			if len(call.Args) < 2 || call.Ellipsis.IsValid() {
				return true
			}
			lit, ok := pass.TypesInfo.Types[call.Args[0]]
			if !ok || lit.Value == nil || lit.Value.Kind() != constant.String {
				return true
			}
			args := call.Args[1:]
			verbs := errorVerbs(constant.StringVal(lit.Value), len(args))
			for i, verb := range verbs {
				if verb != 'v' && verb != 's' {
					continue
				}
				arg := args[i]
				if implementsError(pass.TypesInfo.TypeOf(arg)) && !wrappedSeparately(pass, arg, args, verbs) {
					d := analysis.Diagnostic{
						Pos:     arg.Pos(),
						Message: "fmt.Errorf formats this error without %w; its chain may be lost",
					}
					if edit, ok := errorWrapFix(call.Args[0], verbs, i); ok {
						d.SuggestedFixes = []analysis.SuggestedFix{{
							Message:   "wrap the error with %w",
							TextEdits: []analysis.TextEdit{edit},
						}}
					}
					pass.Report(d)
					break
				}
			}
			return true
		})
	}
	return nil, nil
}

// A directive after '%' has flags, width, precision, an operand index and a
// verb. Both width and precision may consume an argument of their own.
const (
	fmtIndex = `\[[0-9]+\]`
	fmtSize  = `(?:` + fmtIndex + `)?\*|[0-9]*`
)

var errorfDirective = regexp.MustCompile(`^([+#0 -]*)(` + fmtSize + `)(?:\.(` + fmtSize + `))?(` + fmtIndex + `)?([a-zA-Z%])`)

// errorVerbs records the relevant verb for each argument. An indexed %w
// preserves the chain even if another directive also prints that argument.
func errorVerbs(format string, argc int) []byte {
	verbs := make([]byte, argc)
	next := 0
	for {
		_, rest, ok := strings.Cut(format, "%")
		if !ok {
			return verbs
		}
		parts := errorfDirective.FindStringSubmatch(rest)
		if parts == nil {
			return nil // Leave malformed or unsupported formats to go vet.
		}
		format = rest[len(parts[0]):]
		for _, field := range parts[2:5] { // width, precision, value index
			if strings.HasPrefix(field, "[") {
				n, err := strconv.Atoi(strings.Trim(field, "[]*"))
				if err != nil || n < 1 || n > argc {
					return nil
				}
				next = n - 1
			}
			if strings.HasSuffix(field, "*") {
				if next >= argc {
					return nil
				}
				next++
			}
		}
		verb := parts[5][0]
		if verb == '%' {
			continue
		}
		if next >= argc {
			return nil
		}
		switch verb {
		case 'w':
			verbs[next] = 'w'
		case 's', 'v':
			// %#v prints Go syntax rather than calling Error.
			goSyntax := verb == 'v' && strings.Contains(parts[1], "#")
			if !goSyntax && verbs[next] != 'w' {
				verbs[next] = verb
			}
		}
		next++
	}
}

// Repeated arguments like fmt.Errorf("%s: %w", err, err) also retain the
// chain. Do not assume two calls returning errors produce the same value.
func wrappedSeparately(pass *analysis.Pass, arg ast.Expr, args []ast.Expr, verbs []byte) bool {
	id, ok := ast.Unparen(arg).(*ast.Ident)
	if !ok {
		return false
	}
	for i, verb := range verbs {
		if verb == 'w' {
			other, ok := ast.Unparen(args[i]).(*ast.Ident)
			if ok && pass.TypesInfo.Uses[id] == pass.TypesInfo.Uses[other] {
				return true
			}
		}
	}
	return false
}

// errorWrapFix rewrites the verb that formats argument target to %w. It only
// handles the plain case: the format is a string literal written at the call,
// and the directive has no flags, width, precision or argument index, so
// swapping one byte cannot change how any other argument is consumed. The
// literal's source text must yield the same verbs as its value, which rules
// out escapes such as \x25 that would shift offsets.
func errorWrapFix(format ast.Expr, verbs []byte, target int) (analysis.TextEdit, bool) {
	lit, ok := ast.Unparen(format).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING || len(lit.Value) < 2 {
		return analysis.TextEdit{}, false
	}
	src := lit.Value[1 : len(lit.Value)-1]
	if got := errorVerbs(src, len(verbs)); string(got) != string(verbs) {
		return analysis.TextEdit{}, false
	}
	offset, ok := plainVerbOffset(src, target)
	if !ok {
		return analysis.TextEdit{}, false
	}
	pos := lit.Pos() + 1 + token.Pos(offset)
	return analysis.TextEdit{Pos: pos, End: pos + 1, NewText: []byte("w")}, true
}

// plainVerbOffset returns the byte offset in format of the verb that consumes
// argument target, provided every directive is unindexed and that one is a
// bare %v or %s.
func plainVerbOffset(format string, target int) (int, bool) {
	next, at := 0, 0
	for {
		i := strings.IndexByte(format[at:], '%')
		if i < 0 {
			return 0, false
		}
		at += i + 1
		parts := errorfDirective.FindStringSubmatch(format[at:])
		if parts == nil || parts[4] != "" || strings.Contains(parts[0], "[") {
			return 0, false
		}
		verbAt := at + len(parts[0]) - 1
		verb := parts[5][0]
		at += len(parts[0])
		if verb == '%' {
			continue
		}
		for _, size := range parts[2:4] {
			if size == "*" {
				next++
			}
		}
		if next == target {
			plain := parts[1] == "" && parts[2] == "" && parts[3] == "" && !strings.Contains(parts[0], ".")
			return verbAt, plain && (verb == 'v' || verb == 's')
		}
		next++
	}
}
