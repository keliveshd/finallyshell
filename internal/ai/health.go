package ai

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// ErrNoReply is a run that ended because the provider sent nothing at
// all: no delta, no error, and no finish. Some relay gateways close the
// stream silently when they are out of quota or the model is unknown,
// and without this the agent would show an empty turn and stop, which
// looks like the app hung.
var ErrNoReply = errors.New("the provider sent no reply")

// streamIdle is how long a stream may send nothing at all before the
// turn gives up. A provider that is thinking sends keep-alive comments
// or deltas well inside this; one that is gone sends nothing.
const streamIdle = 90 * time.Second

// StreamHealth is what one stream did, for the caller's diagnostics.
type StreamHealth struct {
	Deltas int // how many deltas arrived
	Bytes  int // how many bytes of reply text arrived
	// Reasoning is how many bytes of a reasoning model's notes came
	// before the reply: a turn can be alive on them alone.
	Reasoning int
	Elapsed   time.Duration
}

// Empty reports whether the stream produced no reply text at all.
func (h StreamHealth) Empty() bool { return h.Bytes == 0 }

// String is for logs.
func (h StreamHealth) String() string {
	s := fmt.Sprintf("%d deltas, %d bytes, %s", h.Deltas, h.Bytes, h.Elapsed.Round(time.Millisecond))
	if h.Reasoning > 0 {
		s += fmt.Sprintf(", %d bytes of thinking", h.Reasoning)
	}
	return s
}

// Health is the health of the last stream the agent read: how many
// deltas and bytes came, and how long it took. A caller that shows a
// turn that ended with no reply uses it to say what the stream did.
func (ag *Agent) Health() StreamHealth {
	ag.lastMu.Lock()
	defer ag.lastMu.Unlock()
	if ag.last == nil {
		return StreamHealth{}
	}
	return *ag.last
}

// setLast records what the last stream did, under the lock Health reads
// it with: the panel asks while the turn may still be ending.
func (ag *Agent) setLast(h StreamHealth) {
	ag.lastMu.Lock()
	ag.last = &h
	ag.lastMu.Unlock()
}

// idleGuard cancels a context when nothing arrives for d, so a dead
// stream cannot hold a turn open forever. The second return value
// disarms it: a turn that finished in time calls it, and the context
// then stays live until its parent ends.
func idleGuard(ctx context.Context, d time.Duration) (context.Context, func(), func()) {
	live, cancel := context.WithCancel(ctx)
	t := time.AfterFunc(d, cancel)
	// reset pushes the deadline out: every delta the turn reads calls it,
	// so a guard is "nothing for d", not "d in all". Without it a long
	// answer is cut at d however steadily it arrives.
	reset := func() { t.Reset(d) }
	disarm := func() {
		// The timer may have fired between Stop and here: cancelling
		// around it keeps the context's own cancellations intact, and
		// stops the timer for good this time.
		t.Stop()
	}
	return live, reset, disarm
}

// errStreamIdle is the error of a stream that went quiet.
type errStreamIdle struct{ d time.Duration }

func (e errStreamIdle) Error() string {
	return fmt.Sprintf("the provider went quiet for %s", e.d.Round(time.Second))
}

// debugLog is where the AI code writes what it did, when the user asks
// for it: FINALLYSHELL_AI_LOG names the file. A turn that hangs is then
// localized from the file rather than from a debugger: the last line is
// the step that did not come back.
var debugLog struct {
	once sync.Once
	f    *os.File
	mu   sync.Mutex
}

// tracef writes one line to the debug log, when it is on.
func tracef(format string, args ...any) {
	debugLog.once.Do(func() {
		path := os.Getenv("FINALLYSHELL_AI_LOG")
		if path == "" {
			return
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			debugLog.f = f
		}
	})
	if debugLog.f == nil {
		return
	}
	debugLog.mu.Lock()
	defer debugLog.mu.Unlock()
	fmt.Fprintf(debugLog.f, "%s %s\n", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, args...))
}
