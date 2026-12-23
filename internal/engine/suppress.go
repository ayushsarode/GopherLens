package engine

import (
	"go/ast"
	"go/token"
	"strings"

	"github.com/ayushsarode/gopherlens/internal/rules"
)

// directivePrefix starts an inline suppression:
//
//	//gopherlens:ignore errorcompare,errorwrap reason for the exception
//	//gopherlens:ignore-file ctxfirst reason
//
// A directive on its own line covers the next line and, when a statement or
// declaration starts there, all of it. A directive after code on a line
// covers that line only. "all" names every rule.
const directivePrefix = "//gopherlens:"

type lineRange struct {
	from, to int
	rules    []string
}

// directives holds one file's inline suppressions.
type directives struct {
	file   []string
	ranges []lineRange
}

func (d *directives) suppresses(rule string, line int) bool {
	if d == nil {
		return false
	}
	if namesRule(d.file, rule) {
		return true
	}
	for _, r := range d.ranges {
		if line >= r.from && line <= r.to && namesRule(r.rules, rule) {
			return true
		}
	}
	return false
}

func namesRule(names []string, rule string) bool {
	for _, name := range names {
		if rules.Covers(name, rule) {
			return true
		}
	}
	return false
}

// parseDirectives finds the gopherlens directives in file. content is the
// file's source, used to tell a directive on its own line from one trailing
// code. It returns nil when the file has none, which is the common case.
func parseDirectives(fset *token.FileSet, file *ast.File, content []byte) *directives {
	var d *directives
	targets := map[int]int{} // directive target line -> index in d.ranges
	for _, group := range file.Comments {
		for _, c := range group.List {
			if !strings.HasPrefix(c.Text, directivePrefix) {
				continue
			}
			fields := strings.Fields(strings.TrimPrefix(c.Text, directivePrefix))
			if len(fields) < 2 {
				continue // a directive must name its rules
			}
			rules := strings.Split(strings.ToLower(fields[1]), ",")
			if d == nil {
				d = &directives{}
			}
			switch fields[0] {
			case "ignore-file":
				d.file = append(d.file, rules...)
			case "ignore":
				pos := fset.Position(c.Pos())
				if ownLine(content, pos.Offset) {
					target := fset.Position(group.End()).Line + 1
					targets[target] = len(d.ranges)
					d.ranges = append(d.ranges, lineRange{from: target, to: target, rules: rules})
				} else {
					d.ranges = append(d.ranges, lineRange{from: pos.Line, to: pos.Line, rules: rules})
				}
			}
		}
	}
	if len(targets) == 0 {
		return d
	}
	// Widen each own-line directive to the outermost node that starts on
	// its target line, so a directive above a multi-line call or a whole
	// function covers every finding inside it.
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		if _, ok := n.(*ast.File); ok {
			return true
		}
		if _, ok := n.(*ast.CommentGroup); ok {
			return false
		}
		start := fset.Position(n.Pos()).Line
		if i, ok := targets[start]; ok {
			if end := fset.Position(n.End()).Line; end > d.ranges[i].to {
				d.ranges[i].to = end
			}
		}
		return true
	})
	return d
}

// ownLine reports whether only whitespace precedes offset on its line.
func ownLine(content []byte, offset int) bool {
	if offset > len(content) {
		return false
	}
	for i := offset - 1; i >= 0 && content[i] != '\n'; i-- {
		if content[i] != ' ' && content[i] != '\t' {
			return false
		}
	}
	return true
}
