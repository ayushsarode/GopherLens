package cli

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// spinner fills the otherwise-blank window between invoking a scan and the
// review UI taking over the terminal. It draws a single animated line on the
// terminal and erases it on Stop, so nothing is left behind on the main screen
// once the alt-screen review session opens (or the scan fails).
type spinner struct {
	out   io.Writer
	label string
	start time.Time
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// startSpinner begins animating on out. The caller must Stop it before writing
// anything else to out (in particular before handing the terminal to the TUI).
func startSpinner(out io.Writer, label string) *spinner {
	s := &spinner{
		out:   out,
		label: label,
		start: time.Now(),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	go s.run()
	return s
}

func (s *spinner) run() {
	defer close(s.done)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for i := 0; ; i++ {
		select {
		case <-s.stop:
			fmt.Fprint(s.out, "\r\x1b[2K")
			return
		case <-ticker.C:
			fmt.Fprint(s.out, spinnerLine(spinnerFrames[i%len(spinnerFrames)], s.label, time.Since(s.start)))
		}
	}
}

// Stop halts the animation and erases its line. It is safe to call more than
// once and blocks until the drawing goroutine has finished, so subsequent
// writes to the same terminal cannot interleave with it.
func (s *spinner) Stop() {
	s.once.Do(func() { close(s.stop) })
	<-s.done
}

// spinnerLine renders one frame: a coloured braille glyph, the label and the
// elapsed time, prefixed by a carriage return and erase-line so each frame
// replaces the previous one in place.
func spinnerLine(frame, label string, elapsed time.Duration) string {
	return fmt.Sprintf("\r\x1b[2K\x1b[36m%s\x1b[0m %s  \x1b[2m%.1fs\x1b[0m",
		frame, label, elapsed.Seconds())
}
