package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayushsarode/gopherlens/internal/diag"
	"github.com/ayushsarode/gopherlens/internal/fix"
)

const ioutilSource = `package demo

import "io/ioutil"

func Read(p string) ([]byte, error) {
	return ioutil.ReadFile(p)
}

func Tmp() (string, error) {
	return ioutil.TempDir("", "x")
}
`

func ioutilFindings(res *Result) []diag.Finding {
	var out []diag.Finding
	for _, f := range res.Findings {
		if f.Rule == "ioutil" {
			out = append(out, f)
		}
	}
	return out
}

func TestRunAttachesFixes(t *testing.T) {
	dir := writeModule(t, ioutilSource)
	res, err := Run(context.Background(), Options{Dir: dir})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	findings := ioutilFindings(res)
	if len(findings) != 2 {
		t.Fatalf("ioutil findings = %d, want 2: %+v", len(findings), res.Findings)
	}
	content, err := os.ReadFile(filepath.Join(dir, "demo.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Fix == nil {
			t.Fatalf("finding at line %d has no fix", f.Line)
		}
		if f.Fix.FileHash != fix.Hash(content) {
			t.Fatalf("finding at line %d: hash does not match the scanned file", f.Line)
		}
		if f.Fix.DropImportIfUnused != "io/ioutil" {
			t.Fatalf("DropImportIfUnused = %q, want io/ioutil", f.Fix.DropImportIfUnused)
		}
		for _, e := range f.Fix.Edits {
			if e.Start < 0 || e.End > len(content) || string(content[e.Start:e.End]) != e.OldText {
				t.Fatalf("edit %+v does not match the file content", e)
			}
		}
	}
}

func TestRunReadDirHasNoFix(t *testing.T) {
	src := "package demo\n\nimport \"io/ioutil\"\n\nfunc L(p string) { _, _ = ioutil.ReadDir(p) }\n"
	dir := writeModule(t, src)
	res, err := Run(context.Background(), Options{Dir: dir})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	findings := ioutilFindings(res)
	if len(findings) != 1 {
		t.Fatalf("ioutil findings = %d, want 1: %+v", len(findings), res.Findings)
	}
	if findings[0].Fix != nil {
		t.Fatalf("ReadDir must stay report-only, got fix %+v", findings[0].Fix)
	}
}

// TestApplyThenRescan mirrors the review UI flow: apply one fix, rescan so
// sibling fixes refresh, then apply the next. The ioutil import must survive
// the first apply (ReadDir-free but still referenced) and disappear with the
// last reference.
func TestApplyThenRescan(t *testing.T) {
	dir := writeModule(t, ioutilSource)
	path := filepath.Join(dir, "demo.go")

	scan := func() *Result {
		t.Helper()
		res, err := Run(context.Background(), Options{Dir: dir})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(res.LoadErrors) != 0 {
			t.Fatalf("load errors: %v", res.LoadErrors)
		}
		return res
	}
	applyFirst := func(res *Result) {
		t.Helper()
		for _, f := range ioutilFindings(res) {
			if f.Fix == nil {
				continue
			}
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			patched, err := fix.Apply(content, f.Fix)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if err := fix.Write(path, patched); err != nil {
				t.Fatalf("Write: %v", err)
			}
			return
		}
		t.Fatal("no fixable finding to apply")
	}

	res := scan()
	if n := len(ioutilFindings(res)); n != 2 {
		t.Fatalf("initial findings = %d, want 2", n)
	}
	staleFix := ioutilFindings(res)[1].Fix
	applyFirst(res)

	// The sibling fix from the old scan is now stale and must be rejected.
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fix.Apply(content, staleFix); !errors.Is(err, fix.ErrStale) {
		t.Fatalf("stale sibling fix applied with %v, want ErrStale", err)
	}

	res = scan()
	remaining := ioutilFindings(res)
	if len(remaining) != 1 || remaining[0].Fix == nil {
		t.Fatalf("after first apply: findings = %+v, want one fixable finding", remaining)
	}
	applyFirst(res)

	res = scan()
	if n := len(res.Findings); n != 0 {
		t.Fatalf("after second apply: findings = %d, want 0: %+v", n, res.Findings)
	}
	final, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"os.ReadFile", "os.MkdirTemp", `"os"`} {
		if !strings.Contains(string(final), want) {
			t.Fatalf("final file missing %q:\n%s", want, final)
		}
	}
	if strings.Contains(string(final), "io/ioutil") {
		t.Fatalf("ioutil import survived the last reference:\n%s", final)
	}
}
