package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestSpinnerLine(t *testing.T) {
	line := spinnerLine("⠋", "scanning packages", 1200*time.Millisecond)
	if !strings.HasPrefix(line, "\r\x1b[2K") {
		t.Fatalf("frame does not replace the previous line in place: %q", line)
	}
	for _, want := range []string{"⠋", "scanning packages", "1.2s"} {
		if !strings.Contains(line, want) {
			t.Fatalf("frame is missing %q: %q", want, line)
		}
	}
}

func TestSpinnerStopClearsAndIsIdempotent(t *testing.T) {
	var buf bytes.Buffer
	s := startSpinner(&buf, "scanning packages")
	time.Sleep(250 * time.Millisecond)
	s.Stop()
	s.Stop() // must not panic or double-close

	out := buf.String()
	if !strings.Contains(out, "scanning packages") {
		t.Fatalf("spinner never drew its label: %q", out)
	}
	if !strings.HasSuffix(out, "\r\x1b[2K") {
		t.Fatalf("spinner did not erase its line on stop: %q", out)
	}

	// Nothing may be written after Stop, or it would corrupt the TUI that
	// takes over the terminal next.
	n := buf.Len()
	time.Sleep(150 * time.Millisecond)
	if buf.Len() != n {
		t.Fatalf("spinner wrote after Stop: %d -> %d bytes", n, buf.Len())
	}
}
