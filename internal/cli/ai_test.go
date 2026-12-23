package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestScanWorksWithoutAIKey(t *testing.T) {
	t.Setenv("GMICLOUD_API_KEY", "")
	t.Setenv("GMI_API_KEY", "")
	t.Chdir(tempModule(t, deferInLoopSource))
	var stdout, stderr bytes.Buffer
	code := Run([]string{"scan", "-format", "json", "./..."}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if strings.Contains(stderr.String(), "GMICLOUD_API_KEY") {
		t.Fatalf("a missing key must be silent, got: %q", stderr.String())
	}
}

func TestAIKeyIgnoredOutsideTUI(t *testing.T) {
	t.Setenv("GMI_API_KEY", "test-key")
	t.Chdir(tempModule(t, deferInLoopSource))
	var stdout, stderr bytes.Buffer
	code := Run([]string{"scan", "-format", "json", "./..."}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if strings.Contains(stderr.String(), "warning") {
		t.Fatalf("the key must be ignored silently outside the TUI, got: %q", stderr.String())
	}
}
