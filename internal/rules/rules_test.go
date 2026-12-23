package rules

import (
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func testdataDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatalf("resolving testdata directory: %v", err)
	}
	return dir
}

func TestHTTPDefaultClient(t *testing.T) {
	analysistest.Run(t, testdataDir(t), httpDefaultClientAnalyzer, "httpclient")
}

func TestDeferInLoop(t *testing.T) {
	analysistest.Run(t, testdataDir(t), deferInLoopAnalyzer, "deferloop")
}

func TestErrorWrap(t *testing.T) {
	analysistest.RunWithSuggestedFixes(t, testdataDir(t), errorWrapAnalyzer, "errorwrap")
}

func TestErrorCompare(t *testing.T) {
	analysistest.RunWithSuggestedFixes(t, testdataDir(t), errorCompareAnalyzer, "errorcompare", "errorcompareimport")
}

func TestIoutil(t *testing.T) {
	analysistest.Run(t, testdataDir(t), ioUtilAnalyzer, "ioutilpkg", "ioutilshadow")
}

func TestCtxFirst(t *testing.T) {
	analysistest.Run(t, testdataDir(t), ctxFirstAnalyzer, "ctxfirst")
}

func TestRegexpInLoop(t *testing.T) {
	analysistest.Run(t, testdataDir(t), regexpInLoopAnalyzer, "regexploop")
}

func TestWaitGroupAdd(t *testing.T) {
	analysistest.Run(t, testdataDir(t), waitGroupAddAnalyzer, "wgadd")
}

func TestRegistryValidate(t *testing.T) {
	if err := Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestRegistrySortedByID(t *testing.T) {
	all := All()
	for i := 1; i < len(all); i++ {
		if all[i-1].ID > all[i].ID {
			t.Errorf("registry is not sorted: %q before %q", all[i-1].ID, all[i].ID)
		}
	}
}

func TestAllReturnsCopy(t *testing.T) {
	all := All()
	all[0].ID = "mutated"
	if _, ok := ByID("mutated"); ok {
		t.Error("All must return a copy of the registry")
	}
}

func TestSelect(t *testing.T) {
	selected := Select([]string{"ioutil", "wgadd"})
	if len(selected) != len(All())-2 {
		t.Fatalf("Select returned %d rules, want %d", len(selected), len(All())-2)
	}
	for _, md := range selected {
		if md.ID == "ioutil" || md.ID == "wgadd" {
			t.Errorf("Select did not exclude %q", md.ID)
		}
	}
}

func TestUnknown(t *testing.T) {
	got := Unknown([]string{"ioutil", "nope", "nope", "httpdefaultclient"})
	want := []string{"nope"}
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("Unknown = %v, want %v", got, want)
	}
}

func TestErrorVerbs(t *testing.T) {
	for _, tt := range []struct {
		format string
		argc   int
		want   []byte
	}{
		{"load: %w", 1, []byte{'w'}},
		{"%v %w", 2, []byte{'v', 'w'}},
		{"%[1]v %[1]w %[1]s", 1, []byte{'w'}},
		{"%%w: %s", 1, []byte{'s'}},
		{"100%% %v", 1, []byte{'v'}},
		{"%T %#v %p %q", 4, []byte{0, 0, 0, 0}},
		{"%+08.2v %*.*s", 4, []byte{'v', 0, 0, 's'}},
		{"%[3]*.[2]*[1]s %w", 3, []byte{'s', 'w', 0}},
		{"%[2]v %s %[1]w", 3, []byte{'w', 'v', 's'}},
		{"no verbs", 1, []byte{0}},
		{"%", 1, nil},
		{"%[0]v", 1, nil},
		{"%[2]v", 1, nil},
		{"%[999999999999999999999]v", 1, nil},
		{"%[1v", 1, nil},
		{"%*v", 1, nil},
		{"%v %w", 1, nil},
	} {
		if got := errorVerbs(tt.format, tt.argc); !slices.Equal(got, tt.want) {
			t.Errorf("errorVerbs(%q, %d) = %q, want %q", tt.format, tt.argc, got, tt.want)
		}
	}
}
