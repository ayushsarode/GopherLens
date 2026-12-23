package fix

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

// editOf builds an edit replacing the first occurrence of old in content.
func editOf(t *testing.T, content, old, new string) diag.Edit {
	t.Helper()
	start := strings.Index(content, old)
	if start < 0 {
		t.Fatalf("substring %q not found in content", old)
	}
	return diag.Edit{Start: start, End: start + len(old), OldText: old, NewText: new}
}

func fixFor(content string, edits ...diag.Edit) *diag.Fix {
	return &diag.Fix{Edits: edits, FileHash: Hash([]byte(content))}
}

func TestApplyReplacesRangesBackToFront(t *testing.T) {
	content := "alpha beta gamma"
	f := fixFor(content,
		diag.Edit{Start: 0, End: 5, OldText: "alpha", NewText: "ALPHA"},
		diag.Edit{Start: 11, End: 16, OldText: "gamma", NewText: "GAMMA"},
	)
	got, err := Apply([]byte(content), f)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if string(got) != "ALPHA beta GAMMA" {
		t.Fatalf("Apply = %q, want %q", got, "ALPHA beta GAMMA")
	}
}

func TestApplyStaleContent(t *testing.T) {
	f := fixFor("alpha", diag.Edit{Start: 0, End: 5, OldText: "alpha", NewText: "beta"})
	if _, err := Apply([]byte("changed"), f); !errors.Is(err, ErrStale) {
		t.Fatalf("Apply on changed content = %v, want ErrStale", err)
	}
}

func TestApplyBadOldText(t *testing.T) {
	content := "alpha beta"
	// The hash matches, but the edit's recorded OldText does not: the fix
	// itself is inconsistent and must be rejected.
	f := fixFor(content, diag.Edit{Start: 0, End: 5, OldText: "wrong", NewText: "x"})
	if _, err := Apply([]byte(content), f); !errors.Is(err, ErrStale) {
		t.Fatalf("Apply with bad OldText = %v, want ErrStale", err)
	}
}

func TestApplyOutOfRange(t *testing.T) {
	content := "alpha"
	for _, e := range []diag.Edit{
		{Start: -1, End: 2, OldText: "", NewText: "x"},
		{Start: 0, End: 99, OldText: "alpha", NewText: "x"},
		{Start: 4, End: 2, OldText: "", NewText: "x"},
	} {
		f := fixFor(content, e)
		if _, err := Apply([]byte(content), f); err == nil || !strings.Contains(err.Error(), "out of range") {
			t.Fatalf("Apply with edit %+v = %v, want out-of-range error", e, err)
		}
	}
}

func TestApplyNoEdits(t *testing.T) {
	if _, err := Apply([]byte("x"), nil); err == nil {
		t.Fatal("Apply(nil) succeeded")
	}
	if _, err := Apply([]byte("x"), &diag.Fix{FileHash: Hash([]byte("x"))}); err == nil {
		t.Fatal("Apply with no edits succeeded")
	}
}

func TestApplyDropsUnusedImport(t *testing.T) {
	content := "package demo\n\nimport \"io/ioutil\"\n\nfunc f(p string) ([]byte, error) {\n\treturn ioutil.ReadFile(p)\n}\n"
	f := fixFor(content, editOf(t, content, "ioutil.ReadFile", "os.ReadFile"))
	f.DropImportIfUnused = "io/ioutil"
	got, err := Apply([]byte(content), f)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if strings.Contains(string(got), "io/ioutil") {
		t.Fatalf("unused import was not dropped:\n%s", got)
	}
	if !strings.Contains(string(got), "os.ReadFile") {
		t.Fatalf("replacement missing:\n%s", got)
	}
}

func TestApplyKeepsImportWithRemainingRefs(t *testing.T) {
	content := "package demo\n\nimport \"io/ioutil\"\n\nfunc f(p string) ([]byte, error) {\n\treturn ioutil.ReadFile(p)\n}\n\nfunc g(p string) ([]byte, error) {\n\treturn ioutil.ReadFile(p)\n}\n"
	f := fixFor(content, editOf(t, content, "ioutil.ReadFile", "os.ReadFile"))
	f.DropImportIfUnused = "io/ioutil"
	got, err := Apply([]byte(content), f)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !strings.Contains(string(got), `import "io/ioutil"`) {
		t.Fatalf("import dropped while a reference remains:\n%s", got)
	}
}

func TestApplyDropsAliasedImport(t *testing.T) {
	content := "package demo\n\nimport util \"io/ioutil\"\n\nfunc f(p string) ([]byte, error) {\n\treturn util.ReadFile(p)\n}\n"
	f := fixFor(content, editOf(t, content, "util.ReadFile", "os.ReadFile"))
	f.DropImportIfUnused = "io/ioutil"
	got, err := Apply([]byte(content), f)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if strings.Contains(string(got), "io/ioutil") {
		t.Fatalf("aliased import was not dropped by its alias:\n%s", got)
	}
}

func TestApplyDropsOneLineOfImportBlock(t *testing.T) {
	content := "package demo\n\nimport (\n\t\"fmt\"\n\t\"io/ioutil\"\n)\n\nfunc f(p string) ([]byte, error) {\n\tfmt.Println(p)\n\treturn ioutil.ReadFile(p)\n}\n"
	f := fixFor(content, editOf(t, content, "ioutil.ReadFile", "os.ReadFile"))
	f.DropImportIfUnused = "io/ioutil"
	got, err := Apply([]byte(content), f)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if strings.Contains(string(got), "io/ioutil") {
		t.Fatalf("unused import line was not dropped:\n%s", got)
	}
	if !strings.Contains(string(got), `"fmt"`) || !strings.Contains(string(got), "fmt.Println") {
		t.Fatalf("used import was disturbed:\n%s", got)
	}
}

func TestApplyKeepsBlankImport(t *testing.T) {
	content := "package demo\n\nimport _ \"io/ioutil\"\n\nvar x = 1\n"
	f := fixFor(content, editOf(t, content, "var x = 1", "var x = 2"))
	f.DropImportIfUnused = "io/ioutil"
	got, err := Apply([]byte(content), f)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !strings.Contains(string(got), `_ "io/ioutil"`) {
		t.Fatalf("blank import was dropped:\n%s", got)
	}
}

func TestWritePreservesMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("new")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode after Write = %v, want 0640", info.Mode().Perm())
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "new" {
		t.Fatalf("content after Write = %q, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "a.go" {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestWriteMissingFile(t *testing.T) {
	if err := Write(filepath.Join(t.TempDir(), "missing.go"), []byte("x")); err == nil {
		t.Fatal("Write to a missing file succeeded")
	}
}

func TestApplyAllMergesSiblingFixes(t *testing.T) {
	content := "package demo\n\nvar a = 1\nvar b = 1\n"
	f1 := fixFor(content, editOf(t, content, "var a = 1", "var a = 2"))
	f2 := fixFor(content, editOf(t, content, "var b = 1", "var b = 2"))
	got, n := ApplyAll([]byte(content), []*diag.Fix{f1, f2})
	if n != 2 {
		t.Fatalf("applied = %d, want 2", n)
	}
	if string(got) != "package demo\n\nvar a = 2\nvar b = 2\n" {
		t.Fatalf("ApplyAll = %q", got)
	}
}

func TestApplyAllDeduplicatesIdenticalEdits(t *testing.T) {
	content := "package demo\n\nvar a = 1\n"
	e := editOf(t, content, "var a = 1", "var a = 2")
	got, n := ApplyAll([]byte(content), []*diag.Fix{fixFor(content, e), fixFor(content, e)})
	if n != 2 || string(got) != "package demo\n\nvar a = 2\n" {
		t.Fatalf("ApplyAll = %q, n=%d; duplicate edit applied twice?", got, n)
	}
}

func TestApplyAllSkipsStaleAndOverlapping(t *testing.T) {
	content := "alpha beta gamma"
	good := fixFor(content, diag.Edit{Start: 0, End: 5, OldText: "alpha", NewText: "ALPHA"})
	stale := fixFor("other content", diag.Edit{Start: 0, End: 5, OldText: "alpha", NewText: "X"})
	overlap := fixFor(content, diag.Edit{Start: 3, End: 10, OldText: "ha beta", NewText: "Y"})
	got, n := ApplyAll([]byte(content), []*diag.Fix{stale, good, overlap})
	if n != 1 || string(got) != "ALPHA beta gamma" {
		t.Fatalf("ApplyAll = %q, n=%d; want only the non-overlapping fix", got, n)
	}
}

func TestApplyAllInsertionAtReplacementStart(t *testing.T) {
	content := "ab"
	ins := diag.Edit{Start: 0, End: 0, OldText: "", NewText: "X"}
	rep := diag.Edit{Start: 0, End: 1, OldText: "a", NewText: "A"}
	got, n := ApplyAll([]byte(content), []*diag.Fix{fixFor(content, rep), fixFor(content, ins)})
	if n != 2 || string(got) != "XAb" {
		t.Fatalf("ApplyAll = %q, n=%d; want XAb", got, n)
	}
}

func TestApplyAllMergesImportInsertions(t *testing.T) {
	content := "package demo\n\nimport \"io/ioutil\"\n\nvar a, _ = ioutil.ReadFile(\"x\")\nvar b, _ = ioutil.ReadAll(nil)\n"
	at := len("package demo\n\n")
	ins := func(pkg string) diag.Edit {
		return diag.Edit{Start: at, End: at, OldText: "", NewText: "import \"" + pkg + "\"\n\n"}
	}
	f1 := fixFor(content, ins("os"), editOf(t, content, "ioutil.ReadFile", "os.ReadFile"))
	f2 := fixFor(content, ins("io"), editOf(t, content, "ioutil.ReadAll", "io.ReadAll"))
	f1.DropImportIfUnused, f2.DropImportIfUnused = "io/ioutil", "io/ioutil"
	got, n := ApplyAll([]byte(content), []*diag.Fix{f1, f2})
	if n != 2 {
		t.Fatalf("applied = %d, want 2", n)
	}
	s := string(got)
	if strings.Contains(s, "io/ioutil") || !strings.Contains(s, "os.ReadFile") || !strings.Contains(s, "io.ReadAll") ||
		!strings.Contains(s, `import "os"`) || !strings.Contains(s, `import "io"`) {
		t.Fatalf("merged patch wrong:\n%s", s)
	}
}

func TestApplyAllNothingApplies(t *testing.T) {
	content := "alpha"
	got, n := ApplyAll([]byte(content), nil)
	if n != 0 || string(got) != content {
		t.Fatalf("ApplyAll(nil) = %q, n=%d; want unchanged content", got, n)
	}
	stale := fixFor("other", diag.Edit{Start: 0, End: 5, OldText: "alpha", NewText: "X"})
	got, n = ApplyAll([]byte(content), []*diag.Fix{stale})
	if n != 0 || string(got) != content {
		t.Fatalf("ApplyAll(stale) = %q, n=%d; want unchanged content", got, n)
	}
}
