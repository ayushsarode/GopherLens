package baseline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ayushsarode/gopherlens/internal/diag"
)

func TestFilterSurvivesLineShiftsAndCountsCopies(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.go")
	write := func(body string) {
		if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	finding := func(line int) diag.Finding {
		return diag.Finding{Rule: "errorwrap", File: "a.go", Line: line, Message: "m"}
	}

	write("package a\n\nbad()\n")
	b := Build([]diag.Finding{finding(3)}, dir)
	name := filepath.Join(dir, "base.json")
	if err := b.Write(name); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(name)
	if err != nil {
		t.Fatal(err)
	}

	// Code added above, the line reindented, and a second copy added.
	write("package a\n\n// new\n\n    bad()\nbad()\nother()\n")
	kept, dropped := loaded.Filter([]diag.Finding{finding(5), finding(6), finding(7)}, dir)
	if dropped != 1 || len(kept) != 2 || kept[0].Line != 6 || kept[1].Line != 7 {
		t.Fatalf("Filter kept %+v, dropped %d; want lines 6 and 7 kept, 1 dropped", kept, dropped)
	}
}

func TestNilBaselineKeepsEverything(t *testing.T) {
	var b *Baseline
	in := []diag.Finding{{Rule: "x"}}
	if kept, n := b.Filter(in, "."); len(kept) != 1 || n != 0 {
		t.Fatalf("nil baseline filtered: %v, %d", kept, n)
	}
}
