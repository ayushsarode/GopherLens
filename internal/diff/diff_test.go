package diff

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func kinds(h Hunk) []Kind {
	out := make([]Kind, len(h.Ops))
	for i, op := range h.Ops {
		out[i] = op.Kind
	}
	return out
}

func TestHunksIdentical(t *testing.T) {
	if h := Hunks("a\nb\n", "a\nb\n", 3); h != nil {
		t.Fatalf("identical inputs produced hunks: %+v", h)
	}
	if h := Hunks("", "", 3); h != nil {
		t.Fatalf("empty inputs produced hunks: %+v", h)
	}
}

func TestHunksSingleChangeWithContext(t *testing.T) {
	hs := Hunks("a\nb\nc\nd\ne\n", "a\nb\nX\nd\ne\n", 1)
	if len(hs) != 1 {
		t.Fatalf("hunks = %d, want 1: %+v", len(hs), hs)
	}
	h := hs[0]
	if h.OldStart != 2 || h.OldLines != 3 || h.NewStart != 2 || h.NewLines != 3 {
		t.Fatalf("hunk header = -%d,%d +%d,%d, want -2,3 +2,3", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
	}
	want := []Kind{Context, Delete, Insert, Context}
	if got := kinds(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("op kinds = %v, want %v", got, want)
	}
	wantText := []string{"b", "c", "X", "d"}
	for i, op := range h.Ops {
		if op.Text != wantText[i] {
			t.Fatalf("op %d text = %q, want %q", i, op.Text, wantText[i])
		}
	}
}

func TestHunksInsertAtTop(t *testing.T) {
	hs := Hunks("b\nc\n", "a\nb\nc\n", 3)
	if len(hs) != 1 {
		t.Fatalf("hunks = %d, want 1: %+v", len(hs), hs)
	}
	h := hs[0]
	if h.OldStart != 0 {
		t.Fatalf("OldStart = %d, want 0 for an insertion at the top", h.OldStart)
	}
	if h.Ops[0].Kind != Insert || h.Ops[0].Text != "a" || h.Ops[0].OldLine != 0 || h.Ops[0].NewLine != 1 {
		t.Fatalf("first op = %+v, want insert of a at old line 0, new line 1", h.Ops[0])
	}
	if h.OldLines != 2 || h.NewLines != 3 || h.NewStart != 1 {
		t.Fatalf("hunk header = -%d,%d +%d,%d, want -0,2 +1,3", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
	}
}

func TestHunksDistantChangesStaySeparate(t *testing.T) {
	var oldLines, newLines []string
	for i := 1; i <= 20; i++ {
		line := fmt.Sprintf("l%d", i)
		oldLines = append(oldLines, line)
		newLines = append(newLines, line)
	}
	newLines[2] = "X"
	newLines[17] = "Y"
	hs := Hunks(strings.Join(oldLines, "\n")+"\n", strings.Join(newLines, "\n")+"\n", 3)
	if len(hs) != 2 {
		t.Fatalf("hunks = %d, want 2: %+v", len(hs), hs)
	}
	if hs[0].OldStart != 1 || hs[1].OldStart != 15 {
		t.Fatalf("hunk starts = %d, %d, want 1 and 15", hs[0].OldStart, hs[1].OldStart)
	}
	for i, want := range []string{"X", "Y"} {
		found := false
		for _, op := range hs[i].Ops {
			if op.Kind == Insert && op.Text == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("hunk %d does not insert %q: %+v", i, want, hs[i])
		}
	}
}

func TestHunksLineNumbers(t *testing.T) {
	hs := Hunks("a\nb\nc\n", "a\nX\nc\n", 0)
	if len(hs) != 1 || len(hs[0].Ops) != 2 {
		t.Fatalf("want one hunk with two ops, got %+v", hs)
	}
	del, ins := hs[0].Ops[0], hs[0].Ops[1]
	if del.Kind != Delete || del.OldLine != 2 || del.NewLine != 1 {
		t.Fatalf("delete op = %+v, want old line 2, new line 1", del)
	}
	if ins.Kind != Insert || ins.OldLine != 2 || ins.NewLine != 2 {
		t.Fatalf("insert op = %+v, want old line 2 (follows the deletion), new line 2", ins)
	}
}

func TestHunksEmptySides(t *testing.T) {
	hs := Hunks("", "a\nb\n", 3)
	if len(hs) != 1 || hs[0].OldLines != 0 || hs[0].NewLines != 2 {
		t.Fatalf("insert-only diff = %+v, want one hunk -0,0 +1,2", hs)
	}
	hs = Hunks("a\nb\n", "", 3)
	if len(hs) != 1 || hs[0].OldLines != 2 || hs[0].NewLines != 0 {
		t.Fatalf("delete-only diff = %+v, want one hunk -1,2 +0,0", hs)
	}
}

func TestHunksNegativeContext(t *testing.T) {
	old, new := "a\nb\nc\n", "a\nX\nc\n"
	if a, b := Hunks(old, new, -1), Hunks(old, new, 0); !reflect.DeepEqual(a, b) {
		t.Fatalf("negative context differs from zero:\n%+v\n%+v", a, b)
	}
}
