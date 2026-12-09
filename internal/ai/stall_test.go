package ai

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A stall that reaches the threshold dumps once, not once a tick, and one
// that keeps advancing dumps nothing: the dump is for evidence of a hang,
// not a periodic report.
func TestWatchStallDumpsOncePerStall(t *testing.T) {
	var progress atomic.Int64
	var mu sync.Mutex
	var dumps []string
	dump := func(why string) {
		mu.Lock()
		dumps = append(dumps, why)
		mu.Unlock()
	}
	stop := watchStall(&progress, 60*time.Millisecond, dump, func(d time.Duration) string { return "stalled " + d.String() })
	defer stop()

	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	n := len(dumps)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("dumps = %d, want 1", n)
	}

	// Progress again resets it: a second stall dumps a second time.
	progress.Add(1)
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	n = len(dumps)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("dumps = %d after progress, want 2", n)
	}
}

// A watcher without a dumper, or with a disabled threshold, does nothing and
// its stop is safe to call: the app may run without the hook.
func TestWatchStallDisabled(t *testing.T) {
	var progress atomic.Int64
	for _, stop := range []func(){watchStall(&progress, time.Millisecond, nil, nil), watchStall(&progress, 0, func(string) {}, nil)} {
		stop()
		stop() // idempotent
	}
}
