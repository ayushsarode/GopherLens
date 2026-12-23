package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayushsarode/gopherlens/internal/report"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

func tempModule(t *testing.T, source string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo 1.25\n")
	writeFile(t, dir, "demo.go", source)
	return dir
}

func TestVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "gopherlens ") {
		t.Errorf("version output = %q", stdout.String())
	}
}

func TestRulesListing(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"rules"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	for _, id := range []string{"ctxfirst", "deferinloop", "httpdefaultclient", "wgadd"} {
		if !strings.Contains(stdout.String(), id) {
			t.Errorf("rules output does not contain %q:\n%s", id, stdout.String())
		}
	}
}

func TestRulesMinSeverity(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"rules", "-min-severity", "medium"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if strings.Contains(stdout.String(), "ctxfirst") {
		t.Errorf("low-severity rule ctxfirst should be filtered:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "httpdefaultclient") {
		t.Errorf("medium rule httpdefaultclient should be listed:\n%s", stdout.String())
	}
}

func TestHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stdout.String(), "Usage:") {
		t.Errorf("help output = %q", stdout.String())
	}
}

func TestRulesHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"rules", "-h"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stderr.String(), "Usage of rules:") || stdout.Len() != 0 {
		t.Errorf("exit code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestScanFlags(t *testing.T) {
	t.Chdir(tempModule(t, "package demo\n"))
	for _, tc := range []struct {
		flag    string
		code    int
		message string
	}{
		{"-h", 0, "Usage of scan:"},
		{"-unknown", 2, "-unknown"},
		{"-timeout=-1s", 2, "-timeout"},
		{"-timeout=0", 0, "1 package(s) analyzed"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"scan", tc.flag}, &stdout, &stderr)
			if code != tc.code || !strings.Contains(stderr.String(), tc.message) || stdout.Len() != 0 {
				t.Errorf("exit code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestScanInvalidFormat(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"scan", "-format", "yaml"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unknown format") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestScanCleanPackageJSON(t *testing.T) {
	dir := tempModule(t, "package demo\n\nfunc Add(a, b int) int { return a + b }\n")
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"scan", "-format", "json", "./..."}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	var doc report.JSONDocument
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, stdout.String())
	}
	if doc.Tool != report.ToolName {
		t.Errorf("tool = %q", doc.Tool)
	}
	if doc.Packages != 1 {
		t.Errorf("packages = %d, want 1", doc.Packages)
	}
	if len(doc.Findings) != 0 {
		t.Errorf("findings = %+v, want none", doc.Findings)
	}
}

func TestScanReportsFindings(t *testing.T) {
	dir := tempModule(t, "package demo\n\nimport \"net/http\"\n\nfunc Fetch(url string) { http.Get(url) }\n")
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"scan", "./..."}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "httpdefaultclient") {
		t.Errorf("stdout does not mention the rule:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "finding(s)") {
		t.Errorf("stderr has no summary:\n%s", stderr.String())
	}
}

const deferInLoopSource = "package demo\n\nfunc f(done func()) { for range 2 { defer done() } }\n"

func TestScanTable(t *testing.T) {
	dir := tempModule(t, deferInLoopSource)
	writeFile(t, dir, "broken/broken.go", "package broken\nvar _ = missingName\n")
	t.Chdir(dir)

	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"-format", "table", "."}, 1},
		{[]string{"scan", "-format=table", "-no-color", "./..."}, 2},
		{[]string{"scan", "-format", "table", "-exclude", "deferinloop", "."}, 0},
	} {
		var stdout, stderr bytes.Buffer
		code := Run(tc.args, &stdout, &stderr)
		if code != tc.code || !strings.Contains(stderr.String(), "package(s) analyzed") {
			t.Errorf("%v: exit code = %d, stderr = %q", tc.args, code, stderr.String())
		}
		if tc.code == 0 {
			if stdout.Len() != 0 {
				t.Errorf("expected no table for a clean scan, got %q", stdout.String())
			}
			continue
		}
		out := stdout.String()
		if !strings.HasPrefix(out, "╭") || !strings.Contains(out, "│ LOCATION") || !strings.Contains(out, "demo.go:3:") || !strings.Contains(out, "deferinloop") || strings.Contains(out, "\x1b") {
			t.Errorf("%v: unexpected table: %q", tc.args, out)
		}
		if tc.code == 2 && (!strings.Contains(stderr.String(), "missingName") || strings.Contains(out, "missingName")) {
			t.Errorf("expected load error only on stderr: stdout = %q, stderr = %q", out, stderr.String())
		}
	}
}

func TestScanPackageErrors(t *testing.T) {
	dir := tempModule(t, deferInLoopSource)
	writeFile(t, dir, "broken/broken.go", "package broken\n\nvar _ = missingName\n")
	t.Chdir(dir)

	for _, tc := range []struct {
		target      string
		diagnostic  string
		wantFinding bool
	}{
		{"./broken", "missingName", false},
		{"./...", "missingName", true},
		{"./missing", "missing", false},
	} {
		t.Run(tc.target+"/text", func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"scan", "-format", "text", tc.target}, &stdout, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.diagnostic) {
				t.Errorf("exit code = %d, want 2; stderr = %q", code, stderr.String())
			}
			if tc.wantFinding {
				if !strings.Contains(stdout.String(), "[deferinloop]") {
					t.Errorf("missing finding from valid package: %q", stdout.String())
				}
			} else if stdout.Len() != 0 {
				t.Errorf("unexpected findings: %q", stdout.String())
			}
		})
		t.Run(tc.target+"/json", func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"scan", "-format", "json", tc.target}, &stdout, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.diagnostic) {
				t.Errorf("exit code = %d, want 2; stderr = %q", code, stderr.String())
			}
			var doc report.JSONDocument
			if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
				t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
			}
			if !strings.Contains(strings.Join(doc.LoadErrors, "\n"), tc.diagnostic) {
				t.Errorf("loadErrors = %q, want diagnostic containing %q", doc.LoadErrors, tc.diagnostic)
			}
			if doc.Findings == nil || doc.Summary.Findings != len(doc.Findings) {
				t.Errorf("findings = %#v, summary = %+v", doc.Findings, doc.Summary)
			}
			if tc.wantFinding {
				if doc.Packages != 1 || len(doc.Findings) != 1 || doc.Findings[0].Rule != "deferinloop" {
					t.Errorf("expected one finding from the valid package: %+v", doc)
				}
			} else if doc.Packages != 0 || len(doc.Findings) != 0 {
				t.Errorf("expected no analyzed packages or findings: %+v", doc)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestScanWriteFailure(t *testing.T) {
	t.Chdir(tempModule(t, deferInLoopSource))
	for _, format := range []string{"text", "table", "tui"} {
		args := []string{"scan", "-format", format}
		var stderr bytes.Buffer
		code := Run(args, failingWriter{}, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), io.ErrClosedPipe.Error()) {
			t.Errorf("%s finding write: exit code = %d, stderr = %q", format, code, stderr.String())
		}
		if code := Run(args, io.Discard, failingWriter{}); code != 2 {
			t.Errorf("%s summary write: exit code = %d, want 2", format, code)
		}
	}
}

func TestScanDefaultIsTUIWithSilentFallback(t *testing.T) {
	dir := tempModule(t, deferInLoopSource)
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"scan", "./..."}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stderr: %s)", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "needs a terminal") {
		t.Errorf("default fallback must be silent: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "deferinloop") {
		t.Errorf("default fallback lost the finding: %q", stdout.String())
	}
}

func TestScanTUIFallback(t *testing.T) {
	dir := tempModule(t, deferInLoopSource)
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"scan", "-format", "tui", "./..."}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "needs a terminal") {
		t.Errorf("missing fallback warning: %q", stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "deferinloop") || !strings.Contains(out, "╭") {
		t.Errorf("tui fallback did not render the table: %q", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("piped output must not contain ANSI styling: %q", out)
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"scan", "-format", "tui", "-exclude", "deferinloop", "./..."}, &stdout, &stderr); code != 0 {
		t.Fatalf("clean fallback exit code = %d, want 0", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("clean fallback wrote findings: %q", stdout.String())
	}
}

func TestScanTUIReportsPackageErrors(t *testing.T) {
	dir := tempModule(t, deferInLoopSource)
	writeFile(t, dir, "broken/broken.go", "package broken\n\nvar _ = missingName\n")
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"scan", "-format", "tui", "./..."}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "missingName") {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "deferinloop") {
		t.Errorf("fallback lost the valid finding: %q", stdout.String())
	}
}

func TestScanExcludeAllRules(t *testing.T) {
	dir := tempModule(t, "package demo\n\nimport \"net/http\"\n\nfunc Fetch(url string) { http.Get(url) }\n")
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	const all = "ctxfirst,deferinloop,errorcompare,errorwrap,httpdefaultclient,ioutil,regexpinloop,wgadd"
	code := Run([]string{"scan", "-exclude", all, "./..."}, &stdout, &stderr)
	if code != 0 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "1 package(s) analyzed") {
		t.Fatalf("exit code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	stderr.Reset()
	code = Run([]string{"scan", "-exclude", all, "./missing"}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "missing") {
		t.Errorf("missing target: exit code = %d, stderr = %q", code, stderr.String())
	}
}

func TestUnknownExcludedRuleWarns(t *testing.T) {
	dir := tempModule(t, "package demo\n")
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	if code := Run([]string{"scan", "-exclude", "nope", "./..."}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stderr.String(), "unknown rule") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestBaselineWorkflow(t *testing.T) {
	dir := tempModule(t, deferInLoopSource)
	t.Chdir(dir)
	var out, errOut bytes.Buffer
	if code := Run([]string{"scan", "-write-baseline", "base.json"}, &out, &errOut); code != 0 {
		t.Fatalf("write-baseline exit %d: %s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"scan", "-format", "text", "-baseline", "base.json"}, &out, &errOut); code != 0 {
		t.Fatalf("scan with baseline exit %d, want 0: %s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "hidden by the baseline") {
		t.Fatalf("summary does not mention hidden findings: %q", errOut.String())
	}
}

func TestConfigFile(t *testing.T) {
	dir := tempModule(t, deferInLoopSource)
	t.Chdir(dir)
	writeFile(t, dir, ".gopherlens.json", `{"exclude":["deferinloop"]}`)
	var out, errOut bytes.Buffer
	if code := Run([]string{"scan", "-format", "text"}, &out, &errOut); code != 0 {
		t.Fatalf("config exclude ignored: exit %d: %s", code, out.String())
	}
	writeFile(t, dir, ".gopherlens.json", `{"exlude":["deferinloop"]}`)
	if code := Run([]string{"scan", "-format", "text"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "exlude") {
		t.Fatalf("bad config: exit %d, stderr %q", code, errOut.String())
	}
}
