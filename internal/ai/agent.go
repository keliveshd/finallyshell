package ai

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// PermissionMode is how much the agent may do on its own.
type PermissionMode string

const (
	// ModeObserver only reads the conversation: commands are shown in
	// the reply but never run.
	ModeObserver PermissionMode = "observer"
	// ModeConfirm asks before every command.
	ModeConfirm PermissionMode = "confirm"
	// ModeAuto runs commands without asking, except the ones the safety
	// check rates dangerous.
	ModeAuto PermissionMode = "auto"
)

// Valid reports whether the mode is one of the three.
func (m PermissionMode) Valid() bool {
	return m == ModeObserver || m == ModeConfirm || m == ModeAuto
}

// Runner runs one command in the user's terminal and returns its output.
// Implementations wait for the command to finish; onProgress receives
// the output collected so far while it runs.
type Runner interface {
	Run(ctx context.Context, cmd string, onProgress func(output string)) (string, error)
}

// EventKind is what happened during a run, for the UI.
type EventKind int

const (
	// EventDelta is a chunk of the assistant reply.
	EventDelta EventKind = iota
	// EventThinking is a reasoning model's own notes, streamed before
	// its reply: the turn is alive, but nothing of the reply has come.
	EventThinking
	// EventDone ends one assistant message; Text is the whole reply.
	EventDone
	// EventToolStart means a command is about to run.
	EventToolStart
	// EventToolOutput carries command output; Partial means still running.
	EventToolOutput
	// EventToolBlocked means the command was not run; Text says why.
	EventToolBlocked
	// EventError means the run failed; Text is the error.
	EventError
)

// Event is one step of a run.
type Event struct {
	Kind    EventKind
	Delta   string
	Text    string
	Cmd     string
	Output  string
	Partial bool
	Turn    int
}

// Agent turns one user request into a streamed reply, runs the command
// the reply asks for, and feeds the output back for another turn. It is
// the equivalent of Netcatty's cattyAgent turn driver.
type Agent struct {
	Client  Client
	Model   string
	Mode    PermissionMode
	System  string // base instructions; DefaultSystemPrompt when empty
	Context string // where the agent is (host, directory), appended to System
	Runner  Runner
	// Confirm is asked before a command runs when Mode is ModeConfirm, or
	// when the safety check rates the command dangerous. Nil means the
	// command is not run.
	Confirm func(cmd string) bool
	OnEvent func(Event)
	// MaxTurns caps how many reply → command → output rounds one request
	// may take.
	MaxTurns    int
	MaxTokens   int
	Temperature float64
	// Dump, when set, is called with every goroutine's stack once a turn
	// goes StreamStall without a byte. A hung turn writes no crash log,
	// so this is what a report of "it froze" can be checked against.
	Dump StackDumper
	// StreamStall overrides streamStall, for tests.
	StreamStall time.Duration

	// last is the health of the last stream this agent read, for a
	// caller that has to explain a turn that came back empty.
	last *StreamHealth
	/// lastMu guards last: the turn writes it, and the panel reads it
	/// while the turn is still running, to say what the stream did.
	lastMu sync.Mutex
}

func (ag *Agent) maxTurns() int {
	if ag.MaxTurns > 0 {
		return ag.MaxTurns
	}
	return 8
}

func (ag *Agent) emit(ev Event) {
	if ag.OnEvent != nil {
		ag.OnEvent(ev)
	}
}

// Run answers text and then runs the commands the reply asks for, up
// to MaxTurns rounds, as the permission mode allows. history is the
// conversation so far; Run returns it with this request's messages
// appended, so the caller keeps the only copy and Run can run on a
// goroutine of its own without locking.
func (ag *Agent) Run(ctx context.Context, history []Message, text string) ([]Message, error) {
	msgs := make([]Message, len(history), len(history)+4)
	copy(msgs, history)
	msgs = append(msgs, Message{Role: RoleUser, Content: text, Done: true, At: time.Now()})

	for turn := 1; turn <= ag.maxTurns(); turn++ {
		if err := ctx.Err(); err != nil {
			return msgs, err
		}
		reply, err := ag.stream(ctx, msgs, turn)
		if strings.TrimSpace(reply) != "" {
			msgs = append(msgs, Message{Role: RoleAssistant, Content: reply, Done: true, At: time.Now()})
		}
		ag.emit(Event{Kind: EventDone, Text: reply, Turn: turn})
		if err != nil {
			return msgs, err
		}
		cmd := ExtractCommand(reply)
		if cmd == "" {
			return msgs, nil
		}
		out, ran := ag.execute(ctx, cmd, turn)
		if !ran {
			msgs = append(msgs, Message{Role: RoleTool, Content: "The command was not run.", Done: true, At: time.Now()})
			return msgs, nil
		}
		msgs = append(msgs, Message{Role: RoleTool, Content: out, Done: true, At: time.Now()})
	}
	return msgs, nil
}

// stream sends the request and emits delta events, returning the whole
// reply.
func (ag *Agent) stream(ctx context.Context, msgs []Message, turn int) (string, error) {
	req := Request{
		Model:       ag.Model,
		System:      ag.prompt(),
		Messages:    apiMessages(msgs),
		MaxTokens:   ag.MaxTokens,
		Temperature: ag.Temperature,
	}
	// The guard starts before the request is sent: a provider that
	// never answers the POST at all is the case that looks most like a
	// frozen window, and it is the one the socket timeout alone would
	// hold open for minutes.
	live, restart, stopGuard := idleGuard(ctx, streamIdle)
	defer stopGuard()
	// The request itself counts as progress: restart it once the POST is
	// answered so the wait for the first token starts then.
	_ = restart
	// A turn that stops advancing for streamStall dumps the goroutines:
	// the window is hung by then, and nothing else will say where.
	var beats atomic.Int64
	stall := ag.StreamStall
	if stall <= 0 {
		stall = streamStall
	}
	defer watchStall(&beats, stall, ag.Dump, func(d time.Duration) string {
		return fmt.Sprintf("ai: turn %d has taken no data for %s (model %s)", turn, d, ag.Model)
	})()
	tracef("turn %d: POST model=%s msgs=%d", turn, ag.Model, len(req.Messages))
	restart()
	events, err := ag.Client.Stream(live, req)
	if err != nil {
		tracef("turn %d: stream refused: %v", turn, err)
		if live.Err() != nil && ctx.Err() == nil {
			return "", errStreamIdle{d: streamIdle}
		}
		return "", err
	}
	health := StreamHealth{}
	start := time.Now()
	var b strings.Builder
	for ev := range events {
		if ev.Err != nil {
			ag.setLast(health)
			// A stream the guard cut, or a caller that stopped the turn,
			// before any reply came is the case a user most needs put
			// into words: "the provider went quiet", not a bare
			// "context canceled".
			if health.Bytes == 0 && health.Reasoning == 0 && live.Err() != nil {
				return "", errStreamIdle{d: streamIdle}
			}
			return b.String(), ev.Err
		}
		if ev.Done {
			break
		}
		if health.Deltas == 0 {
			tracef("turn %d: first delta after %s", turn, time.Since(start).Round(time.Millisecond))
		}
		beats.Add(1)
		restart()
		if ev.Reasoning != "" {
			// Thinking is not the reply, but it is data: it keeps the
			// turn alive and shows the model is working.
			beats.Add(1)
			health.Reasoning += len(ev.Reasoning)
			ag.emit(Event{Kind: EventThinking, Delta: ev.Reasoning, Turn: turn})
		}
		if ev.Delta == "" {
			continue
		}
		b.WriteString(ev.Delta)
		health.Deltas++
		health.Bytes += len(ev.Delta)
		ag.emit(Event{Kind: EventDelta, Delta: ev.Delta, Turn: turn})
	}
	health.Elapsed = time.Since(start)
	tracef("turn %d: stream ended: %s", turn, health)
	ag.setLast(health)
	if err := live.Err(); err != nil && health.Bytes == 0 {
		return "", errStreamIdle{d: streamIdle}
	}
	if health.Empty() {
		// Nothing at all came back: say so, rather than showing an
		// empty reply that reads as a hang.
		return "", ErrNoReply
	}
	return b.String(), nil
}

// apiMessages returns the messages the API should see: everything
// except the empty ones.
func apiMessages(msgs []Message) []Message {
	out := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		out = append(out, m)
	}
	return out
}

// prompt is the system prompt for this run.
func (ag *Agent) prompt() string {
	base := ag.System
	if strings.TrimSpace(base) == "" {
		base = DefaultSystemPrompt()
	}
	if ag.Context == "" {
		return base
	}
	return base + "\n\nContext: " + ag.Context
}

// execute runs the command if the mode allows it and reports whether it
// ran.
func (ag *Agent) execute(ctx context.Context, cmd string, turn int) (string, bool) {
	if ag.Mode == ModeObserver {
		ag.emit(Event{Kind: EventToolBlocked, Cmd: cmd, Text: "observer", Turn: turn})
		return "", false
	}
	safety := AnalyzeCommand(cmd)
	if ag.Mode == ModeConfirm || safety.NeedsConfirmation() {
		ok := ag.Confirm != nil && ag.Confirm(cmd)
		if !ok {
			ag.emit(Event{Kind: EventToolBlocked, Cmd: cmd, Text: "declined", Turn: turn})
			return "", false
		}
	}
	if ag.Runner == nil {
		ag.emit(Event{Kind: EventToolBlocked, Cmd: cmd, Text: "no terminal", Turn: turn})
		return "", false
	}
	tracef("turn %d: run %q", turn, cmd)
	ag.emit(Event{Kind: EventToolStart, Cmd: cmd, Turn: turn})
	out, err := ag.Runner.Run(ctx, cmd, func(partial string) {
		ag.emit(Event{Kind: EventToolOutput, Cmd: cmd, Output: partial, Partial: true, Turn: turn})
	})
	if err != nil {
		out = strings.TrimRight(out, "\n")
		if out != "" {
			out += "\n"
		}
		out += "error: " + err.Error()
	}
	tracef("turn %d: done, %d bytes, err=%v", turn, len(out), err)
	ag.emit(Event{Kind: EventToolOutput, Cmd: cmd, Output: out, Turn: turn})
	return out, true
}

// fenceRe matches a fenced code block tagged as a shell: the contract
// between the model and the client.
var fenceRe = regexp.MustCompile("(?s)```(?:shell|sh|bash|zsh|console|powershell|pwsh)\\s*\\n(.*?)```")

// ExtractCommand returns the first shell command in the reply, or "".
func ExtractCommand(reply string) string {
	m := fenceRe.FindStringSubmatch(reply)
	if len(m) < 2 {
		return ""
	}
	cmd := m[1]
	// Strip a leading prompt character the model sometimes copies:
	// "$ ", "% " or a bare "> ".
	cmd = strings.TrimSpace(cmd)
	for _, prefix := range []string{"$ ", "% ", "> "} {
		cmd = strings.TrimPrefix(cmd, prefix)
	}
	// Trailing prompt characters mean the model wrapped up; a command
	// never ends with a naked prompt marker.
	return strings.TrimSpace(cmd)
}

// DefaultSystemPrompt is the instruction the agent gives every model.
// It matches Netcatty's: answer briefly, one command per reply, in a
// shell-tagged fence, and explain rather than act when unsure.
func DefaultSystemPrompt() string {
	return strings.Join([]string{
		"You are FinallyBot, the assistant built into FinallyShell, an SSH and SFTP client.",
		"You help the user operate remote servers, local shells and files.",
		"",
		"Rules:",
		"- Answer briefly, in the language the user writes in. The user is an engineer in a terminal.",
		"- To run a command, put exactly one command in a single fenced block tagged shell:",
		"```shell",
		"uptime",
		"```",
		"- One command per reply. The client runs it and sends you the output; then continue.",
		"- Prefer inspecting before changing: read the current state first, then act.",
		"- Do not repeat a command that already ran. If it failed, read the error and adjust.",
		"- When no command is needed, answer in prose without a shell block.",
	}, "\n")
}

// Same reports whether two events describe the same step, for tests that
// compare traces.
func (e Event) Same(o Event) bool {
	return reflect.DeepEqual(e, o)
}

// String is for logs.
func (e Event) String() string {
	switch e.Kind {
	case EventDelta:
		return fmt.Sprintf("delta(%q)", e.Delta)
	case EventThinking:
		return fmt.Sprintf("thinking(%q)", e.Delta)
	case EventDone:
		return "done"
	case EventToolStart:
		return "start: " + e.Cmd
	case EventToolOutput:
		return "output: " + e.Output
	case EventToolBlocked:
		return "blocked: " + e.Text
	default:
		return "error: " + e.Text
	}
}
