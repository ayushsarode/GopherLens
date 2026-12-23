package deferloop

import "os"

func LoopDefer() {
	for i := 0; i < 2; i++ {
		f, err := os.Open("file")
		if err != nil {
			continue
		}
		defer f.Close() // want `defer inside a loop`
	}
}

// A defer inside a function literal runs per invocation, not at the end of
// the enclosing loop, so it is safe.
func LoopLiteral() {
	for i := 0; i < 2; i++ {
		func() {
			f, err := os.Open("file")
			if err != nil {
				return
			}
			defer f.Close()
		}()
	}
}

func RangeDefer(values []string) {
	for range values {
		defer func() {}() // want `defer inside a loop`
	}
}

// Failed attempts release their own resources. Only the successful one
// registers cleanup, and the response is consumed after leaving the loop.
func Retry(attempts []bool, cancel, closeBody, release, stream func()) {
	for _, ok := range attempts {
		if !ok {
			cancel()
			closeBody()
			continue
		}
		defer cancel()
		defer closeBody()
		defer release()
		break
	}
	stream()
}

func EarlyReturn(items []bool, done func()) {
	for _, ok := range items {
		if ok {
			defer done()
			return
		}
	}
}

func ConditionalBreak(items []bool, done func()) {
	for _, ok := range items {
		defer done() // want `defer inside a loop`
		if ok {
			break
		}
	}
}

func BreakTargets(items []int, done func()) {
outer:
	for _, n := range items {
		switch n {
		case 1:
			defer done() // want `defer inside a loop`
			break        // exits the switch, not the loop
		case 2:
			defer done()
			break outer
		}
		for {
			defer done() // want `defer inside a loop`
			break        // the outer loop can repeat
		}
	}
}

func NoLoop() {
	f, err := os.Open("file")
	if err != nil {
		return
	}
	defer f.Close()
}
