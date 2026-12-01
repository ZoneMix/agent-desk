package server

import (
	"sync"
	"testing"
)

// Handlers publish from their own goroutines while the run loop does too;
// the last state sent is shared between them (run with -race).
func TestPublishConcurrently(t *testing.T) {
	env := newTestEnv(t)
	env.agent("block:a1")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env.eng.publish()
		}()
	}
	wg.Wait()
}
