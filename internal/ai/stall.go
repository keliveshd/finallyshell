package ai

import (
	"sync"
	"sync/atomic"
	"time"
)

// StackDumper writes why, and every goroutine where it waits, somewhere
// the user can find it. The ai package cannot know the app's logs
// directory, so the app supplies one.
type StackDumper func(why string)

// streamStall is how long a turn may go without a byte before the
// goroutines are dumped. It sits below streamIdle so the evidence is
// written while the turn still waits, not after it has already given up.
const streamStall = 15 * time.Second

// watchStall calls dump once each time progress stops advancing for stall,
// until stop is called. It watches a stall short of a failure because a
// hung app is the case that leaves no crash log: the dump is the only
// record of where it hung.
//
// progress is read at intervals; why says how long the stall lasted, for
// the dump's first line.
func watchStall(progress *atomic.Int64, stall time.Duration, dump StackDumper, why func(time.Duration) string) (stop func()) {
	if dump == nil || stall <= 0 || progress == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(stall / 3)
		defer tick.Stop()
		last := progress.Load()
		since := time.Now()
		reported := false
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if n := progress.Load(); n != last {
					last, since, reported = n, time.Now(), false
					continue
				}
				if reported || time.Since(since) < stall {
					continue
				}
				reported = true
				dump(why(time.Since(since).Round(time.Second)))
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}
