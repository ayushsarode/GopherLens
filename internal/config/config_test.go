package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, tt := range []struct {
		pattern, name string
		want          bool
	}{
		{"*.pb.go", "api/v1/user.pb.go", true},
		{"*.pb.go", "user.go", false},
		{"internal/legacy/**", "internal/legacy/a/b.go", true},
		{"internal/legacy/**", "internal/legacy", true},
		{"internal/legacy/**", "internal/legacyx/a.go", false},
		{"**/testdata/**", "pkg/x/testdata/in.go", true},
		{"**/testdata/**", "testdata/in.go", true},
		{"cmd/*/main.go", "cmd/tool/main.go", true},
		{"cmd/*/main.go", "cmd/a/b/main.go", false},
		{"./internal/**", "internal/x.go", true},
	} {
		if got := Match(tt.pattern, tt.name); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pattern, tt.name, got, tt.want)
		}
	}
}

func TestIgnoreMatches(t *testing.T) {
	all := Ignore{Paths: []string{"gen/**"}}
	if !all.Matches("gen/x.go", "errorwrap") {
		t.Error("an entry without rules must cover every rule")
	}
	one := Ignore{Paths: []string{"gen/**"}, Rules: []string{"ctxfirst"}}
	if one.Matches("gen/x.go", "errorwrap") || !one.Matches(filepath.FromSlash("gen/x.go"), "ctxfirst") {
		t.Error("rule list not respected")
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, FileName)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	c, err := Load(write(`{"exclude":["ctxfirst"],"baseline":"base.json","ignore":[{"paths":["*.pb.go"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Baseline != filepath.Join(dir, "base.json") {
		t.Errorf("baseline not resolved against the config: %q", c.Baseline)
	}
	if _, err := Load(write(`{"exlude":["x"]}`)); err == nil || !strings.Contains(err.Error(), "exlude") {
		t.Errorf("typo not reported: %v", err)
	}
	if _, err := Load(write(`{"ignore":[{"rules":["x"]}]}`)); err == nil {
		t.Error("ignore without paths accepted")
	}
	if c, _, err := Find(t.TempDir()); c != nil || err != nil {
		t.Errorf("Find without a file = %v, %v", c, err)
	}
}
