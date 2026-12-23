package regexploop

import "regexp"

var identifier = regexp.MustCompile(`^[a-zA-Z_]\w*$`)

func Valid(name string) bool {
	return identifier.MatchString(name)
}

func Filter(values []string) []string {
	var out []string
	for _, v := range values {
		if regexp.MustCompile(`^\d+$`).MatchString(v) { // want `inside a loop`
			out = append(out, v)
		}
	}
	return out
}

// A function literal is a separate function scope, so the compile happens
// per call, not once per loop iteration.
func ViaClosure(values []string) []string {
	var out []string
	for _, v := range values {
		check := func(s string) bool {
			return regexp.MustCompile(`^\d+$`).MatchString(s)
		}
		if check(v) {
			out = append(out, v)
		}
	}
	return out
}

func CompileOutside(values []string) []bool {
	re := regexp.MustCompile(`^\d+$`)
	out := make([]bool, 0, len(values))
	for _, v := range values {
		out = append(out, re.MatchString(v))
	}
	return out
}

func LoopClauses(values []string) {
	const pattern = "a" + "b"
	for re := regexp.MustCompile(pattern); re.MatchString("ab"); {
		break
	}
	for range regexp.MustCompile(pattern).FindAllString("ab", -1) {
	}
	for ; regexp.MustCompile(pattern).MatchString("ab"); regexp.MustCompile(pattern) { // want `inside a loop` `inside a loop`
		break
	}
	for _, v := range values {
		_, _ = regexp.Compile(v)
		_, _ = regexp.Compile(pattern)                              // want `inside a loop`
		for re := regexp.MustCompile(pattern); re.MatchString(v); { // want `inside a loop`
			break
		}
		for range regexp.MustCompile(pattern).FindAllString(v, -1) { // want `inside a loop`
		}
	}
}
