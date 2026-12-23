package wgadd

import "sync"

func BadAdd() {
	var wg sync.WaitGroup
	go func() {
		wg.Add(1) // want `WaitGroup.Add called inside a goroutine`
		defer wg.Done()
	}()
	wg.Wait()
}

func Direct(wg *sync.WaitGroup) {
	go wg.Add(1) // want `WaitGroup.Add called inside a goroutine`
	go wg.Add(0)
}

func Boundaries(wg *sync.WaitGroup) {
	go func() {
		const negative = -2
		wg.Add(negative + 1)
		wg.Add(0)
		_ = func() { wg.Add(1) }
		func() { wg.Add(1) }() // want `WaitGroup.Add called inside a goroutine`
		var wg sync.WaitGroup
		wg.Add(1)
		go func() { wg.Add(1) }() // want `WaitGroup.Add called inside a goroutine`
	}()
}

func GoodAdd(wg *sync.WaitGroup) {
	wg.Add(1)
	go func() {
		defer wg.Done()
	}()
	wg.Wait()
}

// Add on a different type is unrelated, even if it is called in a goroutine.
type counter struct{}

func (counter) Add(int) {}

func OtherType(c counter) {
	go func() {
		c.Add(1)
	}()
}

func OtherMutex(mu *sync.Mutex) {
	go func() {
		mu.Lock()
		defer mu.Unlock()
	}()
}
