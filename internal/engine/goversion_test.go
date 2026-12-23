package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/fix"
)

const loopSource = `package demo

func Indexes(n int) []int {
	var out []int
	for i := 0; i < n; i++ {
		out = append(out, i)
	}
	return out
}
`

func goModule(t *testing.T, goVersion, extra string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo "+goVersion+"\n"+extra)
	writeFile(t, dir, "demo.go", loopSource)
	return dir
}

func byRule(findings []diag.Finding, rule string) []diag.Finding {
	var out []diag.Finding
	for _, f := range findings {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

func TestModernizeFollowsGoVersion(t *testing.T) {
	// go 1.21 has no range over int: nothing to suggest without an upgrade.
	old, err := Run(context.Background(), Options{Dir: goModule(t, "1.21", "")})
	if err != nil {
		t.Fatal(err)
	}
	if got := byRule(old.Findings, "modernize/rangeint"); len(got) != 0 {
		t.Fatalf("suggested a go 1.22 feature to a go 1.21 module: %+v", got)
	}
	if got := byRule(old.Findings, "goversion"); len(got) != 0 {
		t.Fatalf("upgrade findings without a target version: %+v", got)
	}

	cur, err := Run(context.Background(), Options{Dir: goModule(t, "1.22", "")})
	if err != nil {
		t.Fatal(err)
	}
	got := byRule(cur.Findings, "modernize/rangeint")
	if len(got) != 1 || got[0].Fix == nil || got[0].Category != diag.CategoryModernize {
		t.Fatalf("modernize/rangeint on a go 1.22 module = %+v, want one fixable finding", got)
	}
}

func TestGoVersionUpgradeFlow(t *testing.T) {
	dir := goModule(t, "1.21", "")
	opts := Options{Dir: dir, TargetGoVersion: "go1.22"}
	res, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	upgrades := byRule(res.Findings, "goversion")
	var site, mod *diag.Finding
	for i := range upgrades {
		switch upgrades[i].File {
		case "demo.go":
			site = &upgrades[i]
		case "go.mod":
			mod = &upgrades[i]
		}
	}
	if site == nil || !strings.Contains(site.Message, "with go 1.22") || site.Fix != nil {
		t.Fatalf("site finding = %+v, want a report-only go 1.22 suggestion", site)
	}
	if mod == nil || mod.Fix == nil || !strings.Contains(mod.Message, "rangeint 1") {
		t.Fatalf("go.mod finding = %+v, want a fix and a per-check count", mod)
	}

	// Raising the directive turns the suggestion into a fixable finding.
	path := filepath.Join(dir, "go.mod")
	content, _ := os.ReadFile(path)
	patched, err := fix.Apply(content, mod.Fix)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(patched), "\ngo 1.22\n") {
		t.Fatalf("go.mod after fix:\n%s", patched)
	}
	if err := fix.Write(path, patched); err != nil {
		t.Fatal(err)
	}
	res, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(byRule(res.Findings, "goversion")) != 0 || len(byRule(res.Findings, "modernize/rangeint")) != 1 {
		t.Fatalf("after the upgrade: %+v", res.Findings)
	}
}

func TestGoVersionFixKeepsStyleAndDropsOldToolchain(t *testing.T) {
	dir := goModule(t, "1.21.0", "\ntoolchain go1.21.5\n")
	res, err := Run(context.Background(), Options{Dir: dir, TargetGoVersion: "go1.22.3"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range byRule(res.Findings, "goversion") {
		if f.File != "go.mod" {
			continue
		}
		content, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
		patched, err := fix.Apply(content, f.Fix)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(patched); !strings.Contains(got, "go 1.22.0\n") || strings.Contains(got, "toolchain") {
			t.Fatalf("go.mod after fix:\n%s", got)
		}
		return
	}
	t.Fatal("no go.mod finding")
}

func TestModernizeExcludeAndIgnore(t *testing.T) {
	dir := goModule(t, "1.22", "")
	for _, ex := range []string{"modernize", "modernize/rangeint"} {
		res, err := Run(context.Background(), Options{Dir: dir, Exclude: []string{ex}})
		if err != nil {
			t.Fatal(err)
		}
		if got := byRule(res.Findings, "modernize/rangeint"); len(got) != 0 {
			t.Errorf("-exclude %s left %+v", ex, got)
		}
	}
	writeFile(t, dir, "demo.go", strings.Replace(loopSource, "\tfor i", "\t//gopherlens:ignore modernize\n\tfor i", 1))
	res, err := Run(context.Background(), Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := byRule(res.Findings, "modernize/rangeint"); len(got) != 0 || res.Suppressed != 1 {
		t.Fatalf("family directive: findings %+v, suppressed %d", got, res.Suppressed)
	}
}

func TestNormalizeGoVersion(t *testing.T) {
	for in, want := range map[string]string{
		"1.27": "go1.27", "go1.27.5": "go1.27", "go1.27.5-X:nodwarf5": "go1.27",
		"go1.27.5 X:nodwarf5\n": "go1.27", "1.22.0": "go1.22", "devel": "", "": "",
	} {
		if got := NormalizeGoVersion(in); got != want {
			t.Errorf("NormalizeGoVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
