package worker

import (
	"context"
	"fmt"
	"regexp"
	"sync"

	"example.com/sampleapp/store"
)

// ProcessAll fans out one goroutine per order.
func ProcessAll(db *store.Store, ctx context.Context, ids []string) error {
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	for _, id := range ids {
		go func(id string) {
			wg.Add(1)
			defer wg.Done()
			if _, err := db.Get(id, ctx); err != nil {
				errs <- fmt.Errorf("order %s: %v", id, err)
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err == context.Canceled {
			return nil
		}
		return err
	}
	return nil
}

// Retry takes the lock once per attempt and releases them all at the end.
func Retry(mu *sync.Mutex, attempts int, fn func() error) error {
	var err error
	for i := 0; i < attempts; i++ {
		mu.Lock()
		defer mu.Unlock()
		if err = fn(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("after %d attempts: %v", attempts, err)
}

func Tags(lines []string) [][]string {
	var out [][]string
	for _, l := range lines {
		re, err := regexp.Compile(`#[a-z]+`)
		if err != nil {
			continue
		}
		out = append(out, re.FindAllString(l, -1))
	}
	return out
}

func Drain(wg *sync.WaitGroup, jobs <-chan func()) {
	for job := range jobs {
		go func() {
			wg.Add(1)
			defer wg.Done()
			job()
		}()
	}
}
