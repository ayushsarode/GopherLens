package tui

import "strings"

// goTokenKind classifies a span of a Go source line for syntax colouring.
type goTokenKind int

const (
	tokPlain goTokenKind = iota
	tokKeyword
	tokType
	tokString
	tokComment
	tokNumber
)

type goToken struct {
	kind goTokenKind
	text string
}

var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
	"nil": true, "true": true, "false": true, "iota": true,
}

var goTypes = map[string]bool{
	"bool": true, "byte": true, "complex64": true, "complex128": true, "error": true,
	"float32": true, "float64": true, "int": true, "int8": true, "int16": true,
	"int32": true, "int64": true, "rune": true, "string": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"uintptr": true, "any": true,
}

// tokenizeGo splits a single source line into styled spans. It is deliberately
// small: it understands comments, strings, runes, numbers and identifiers, and
// treats everything else as plain punctuation. Per-line block comments are the
// only multi-line construct it does not carry across lines, because snippets
// highlight one line at a time.
func tokenizeGo(line string) []goToken {
	var toks []goToken
	i, n := 0, len(line)
	for i < n {
		c := line[i]
		switch {
		case c == ' ' || c == '\t':
			j := i
			for j < n && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			toks = append(toks, goToken{tokPlain, line[i:j]})
			i = j
		case c == '/' && i+1 < n && line[i+1] == '/':
			toks = append(toks, goToken{tokComment, line[i:]})
			i = n
		case c == '/' && i+1 < n && line[i+1] == '*':
			if j := strings.Index(line[i+2:], "*/"); j >= 0 {
				end := i + 2 + j + 2
				toks = append(toks, goToken{tokComment, line[i:end]})
				i = end
			} else {
				toks = append(toks, goToken{tokComment, line[i:]})
				i = n
			}
		case c == '"' || c == '`' || c == '\'':
			j := i + 1
			for j < n {
				if c != '`' && line[j] == '\\' {
					j += 2
					continue
				}
				if line[j] == c {
					j++
					break
				}
				j++
			}
			if j > n {
				j = n
			}
			toks = append(toks, goToken{tokString, line[i:j]})
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < n && (isIdentByte(line[j]) || line[j] == '.') {
				j++
			}
			toks = append(toks, goToken{tokNumber, line[i:j]})
			i = j
		case isIdentStart(c):
			j := i
			for j < n && isIdentByte(line[j]) {
				j++
			}
			word := line[i:j]
			kind := tokPlain
			switch {
			case goKeywords[word]:
				kind = tokKeyword
			case goTypes[word]:
				kind = tokType
			}
			toks = append(toks, goToken{kind, word})
			i = j
		default:
			j := i + 1
			for j < n && !isIdentStart(line[j]) && !isDigit(line[j]) &&
				line[j] != ' ' && line[j] != '\t' &&
				line[j] != '"' && line[j] != '`' && line[j] != '\'' &&
				!(line[j] == '/' && j+1 < n && (line[j+1] == '/' || line[j+1] == '*')) {
				j++
			}
			toks = append(toks, goToken{tokPlain, line[i:j]})
			i = j
		}
	}
	return toks
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentByte(c byte) bool {
	return isIdentStart(c) || isDigit(c)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
