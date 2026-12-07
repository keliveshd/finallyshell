package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// stubClient answers one stream with a canned reply and then ends.
type stubClient struct {
	mu         sync.Mutex
	calls      int
	replies    []string
	streamErrs []error
	lastReq    Request
}

func (c *stubClient) Stream(_ context.Context, req Request) (<-chan StreamEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.calls
	c.calls++
	c.lastReq = req
	ch := make(chan StreamEvent, 16)
	go func() {
		defer close(ch)
		if i < len(c.streamErrs) && c.streamErrs[i] != nil {
			ch <- StreamEvent{Err: c.streamErrs[i]}
			return
		}
		reply := "no reply"
		if i < len(c.replies) {
			reply = c.replies[i]
		}
		for _, r := range reply {
			ch <- StreamEvent{Delta: string(r)}
		}
		ch <- StreamEvent{Done: true}
	}()
	return ch, nil
}

// stubRunner records commands and returns canned output.
type stubRunner struct {
	mu      sync.Mutex
	cmds    []string
	outputs map[string]string
	errs    map[string]error
}

func (r *stubRunner) Run(_ context.Context, cmd string, _ func(string)) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cmds = append(r.cmds, cmd)
	if err := r.errs[cmd]; err != nil {
		return "", err
	}
	return r.outputs[cmd], nil
}

// roles lists the messages' roles, for assertions.
func roles(msgs []Message) string {
	var out []string
	for _, m := range msgs {
		out = append(out, string(m.Role))
	}
	return strings.Join(out, " ")
}

// The agent appends the request, streams one reply per turn, runs the
// command the reply asks for, feeds the output back, and stops when the
// reply no longer contains a command.
func TestAgentRunsCommandAndLoops(t *testing.T) {
	replies := []string{
		"Let me check.\n```shell\nuname -a\n```",
		"Here it is: ```shell\necho done\n```",
		"You are all set.",
	}
	runner := &stubRunner{
		outputs: map[string]string{"uname -a": "Linux x1e 6.8"},
	}
	ag := &Agent{
		Client: &stubClient{replies: replies},
		Model:  "m",
		Mode:   ModeAuto,
		Runner: runner,
	}
	var evs []Event
	ag.OnEvent = func(ev Event) { evs = append(evs, ev) }

	msgs, err := ag.Run(context.Background(), nil, "tell me the kernel")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(evs) == 0 {
		t.Fatalf("no events")
	}
	if n := len(msgs); n != 6 {
		t.Fatalf("messages = %d, want 6 (user + 3 assistant + 2 tool)", n)
	}
	if got := roles(msgs); got != "user assistant tool assistant tool assistant" {
		t.Fatalf("roles = %s", got)
	}
	if got := runner.cmds; strings.Join(got, "|") != "uname -a|echo done" {
		t.Fatalf("commands = %v", got)
	}
	// The loop stops because the last reply has no shell block.
	var tool []string
	for _, m := range msgs {
		if m.Role == RoleTool {
			tool = append(tool, m.Content)
		}
	}
	if strings.Join(tool, "|") != "Linux x1e 6.8|" {
		t.Fatalf("tool messages = %v", tool)
	}
	if last := msgs[len(msgs)-1]; !last.Done || last.Content != "You are all set." {
		t.Fatalf("last message = %+v", last)
	}
}

// A run continues the history it is given, rather than replacing it.
func TestAgentContinuesHistory(t *testing.T) {
	history := []Message{
		{Role: RoleUser, Content: "earlier"},
		{Role: RoleAssistant, Content: "noted"},
	}
	ag := &Agent{
		Client: &stubClient{replies: []string{"ok"}},
		Model:  "m",
		Mode:   ModeObserver,
	}
	msgs, err := ag.Run(context.Background(), history, "again")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := roles(msgs); got != "user assistant user assistant" {
		t.Fatalf("roles = %s", got)
	}
	if msgs[2].Content != "again" || msgs[3].Content != "ok" {
		t.Fatalf("messages = %+v", msgs)
	}
	// The history slice is not written through.
	if len(history) != 2 {
		t.Fatalf("history grew to %d", len(history))
	}
}

// A stream error stops the run and comes back to the caller.
func TestAgentStreamError(t *testing.T) {
	ag := &Agent{
		Client: &stubClient{
			replies:    []string{""},
			streamErrs: []error{errors.New("upstream 429")},
		},
		Model: "m",
		Mode:  ModeObserver,
	}
	var evs []Event
	ag.OnEvent = func(ev Event) { evs = append(evs, ev) }
	msgs, err := ag.Run(context.Background(), nil, "hi")
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err = %v, want the 429", err)
	}
	found := false
	for _, ev := range evs {
		if ev.Kind == EventDone {
			found = true
		}
	}
	if !found {
		t.Fatalf("no done event in %v", evs)
	}
	// The request is kept even though the reply failed.
	if got := roles(msgs); got != "user" {
		t.Fatalf("roles = %s", got)
	}
}

// In confirm mode a declined command is not run and the loop ends.
func TestAgentConfirmDeclined(t *testing.T) {
	runner := &stubRunner{}
	ag := &Agent{
		Client:  &stubClient{replies: []string{"```shell\nrm -rf /tmp/x\n```"}},
		Model:   "m",
		Mode:    ModeConfirm,
		Runner:  runner,
		Confirm: func(string) bool { return false },
	}
	var evs []Event
	ag.OnEvent = func(ev Event) { evs = append(evs, ev) }
	msgs, err := ag.Run(context.Background(), nil, "delete it")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	blocked := false
	for _, ev := range evs {
		if ev.Kind == EventToolBlocked {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("expected a blocked event, got %v", evs)
	}
	if len(runner.cmds) != 0 {
		t.Fatalf("declined command ran: %v", runner.cmds)
	}
	if last := msgs[len(msgs)-1]; last.Role != RoleTool || last.Content != "The command was not run." {
		t.Fatalf("last = %+v", last)
	}
}

// In observer mode a command is never run, even when confirm would agree.
func TestAgentObserverRunsNothing(t *testing.T) {
	runner := &stubRunner{}
	ag := &Agent{
		Client:  &stubClient{replies: []string{"```shell\nuptime\n```"}},
		Model:   "m",
		Mode:    ModeObserver,
		Runner:  runner,
		Confirm: func(string) bool { return true },
	}
	if _, err := ag.Run(context.Background(), nil, "how is it"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(runner.cmds) != 0 {
		t.Fatalf("observer ran %v", runner.cmds)
	}
}

// In auto mode a dangerous command still asks, and a declined one does
// not run.
func TestAgentAutoStillAsksDangerous(t *testing.T) {
	asked := 0
	runner := &stubRunner{}
	ag := &Agent{
		Client:  &stubClient{replies: []string{"```shell\nreboot\n```"}},
		Model:   "m",
		Mode:    ModeAuto,
		Runner:  runner,
		Confirm: func(string) bool { asked++; return false },
	}
	if _, err := ag.Run(context.Background(), nil, "restart it"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if asked != 1 {
		t.Fatalf("confirm called %d times", asked)
	}
	runner.mu.Lock()
	ran := len(runner.cmds)
	runner.mu.Unlock()
	if ran != 0 {
		t.Fatalf("command ran %d times", ran)
	}
}

// The default system prompt tells the model the contract.
func TestDefaultSystemPrompt(t *testing.T) {
	p := DefaultSystemPrompt()
	for _, want := range []string{"FinallyBot", "```shell", "one command"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt misses %q: %s", want, p)
		}
	}
}

// The context line is appended to the system prompt.
func TestAgentPromptContext(t *testing.T) {
	ag := &Agent{Context: "host: web1, user: root"}
	if got := ag.prompt(); !strings.Contains(got, "Context: host: web1") {
		t.Fatalf("prompt = %q", got)
	}
}

// Fenced blocks with shell tags are commands; prose and other fences are
// not.
func TestExtractCommand(t *testing.T) {
	cases := []struct {
		reply string
		want  string
	}{
		{"```shell\nuname -a\n```", "uname -a"},
		{"Let me check:\n```bash\n$ echo hi\n```", "echo hi"},
		{"```sh\nls -la\n```", "ls -la"},
		{"```zsh\npwd\n```", "pwd"},
		{"```powershell\nGet-Date\n```", "Get-Date"},
		{"```go\nfmt.Println(\"hi\")\n```", ""},
		{"No command here.", ""},
		{"```shell\n```", ""},
	}
	for _, c := range cases {
		if got := ExtractCommand(c.reply); got != c.want {
			t.Errorf("ExtractCommand(%q) = %q, want %q", c.reply, got, c.want)
		}
	}
}

// The safety check rates the dangerous patterns and lets the rest pass.
func TestAnalyzeCommand(t *testing.T) {
	dangerous := []string{
		"rm -rf /",
		"mkfs.ext4 /dev/sdb1",
		"dd if=/dev/zero of=/dev/sda bs=1M",
		"echo x > /dev/sdb",
		"shutdown -h now",
		":(){ :|:& };:",
		"chmod -R 777 /",
		"truncate -s 0 /etc/hosts",
	}
	for _, cmd := range dangerous {
		s := AnalyzeCommand(cmd)
		if !s.NeedsConfirmation() && s.Level == RiskSafe {
			t.Errorf("%q: safety = %+v, want at least caution", cmd, s)
		}
	}
	// rm -rf under the home dir is a caution, not classed dangerous.
	rm := AnalyzeCommand("rm -rf ~/tmp")
	if rm.Level != RiskCaution || rm.NeedsConfirmation() {
		t.Errorf("rm -rf ~/tmp: %+v", rm)
	}
	plain := AnalyzeCommand("ls -la")
	if plain.Level != RiskSafe || plain.NeedsConfirmation() {
		t.Errorf("ls: %+v", plain)
	}
	if got := AnalyzeCommand("  ").Level; got != RiskSafe {
		t.Errorf("blank: %v", got)
	}
}

// Cap keeps the window small and never cuts a tool/assistant exchange.
func TestSessionCap(t *testing.T) {
	s := &Session{}
	for i := 0; i < 30; i++ {
		s.Messages = append(s.Messages,
			&Message{Role: RoleUser, Content: "u"},
			&Message{Role: RoleAssistant, Content: "a"},
			&Message{Role: RoleTool, Content: "t"},
		)
	}
	s.Cap()
	if len(s.Messages) > MessageCap {
		t.Fatalf("after cap: %d messages", len(s.Messages))
	}
	for i, m := range s.Messages {
		if m.Role == RoleAssistant && i+1 < len(s.Messages) && s.Messages[i+1].Role != RoleTool {
			t.Fatalf("assistant message cut from its tool result")
		}
	}
}

// TitleFrom summarises the first line of a request.
func TestTitleFrom(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"   ", ""},
		{"how much disk is free?", "how much disk is free?"},
		{"first line\nsecond line", "first line"},
		{strings.Repeat("x", 60), strings.Repeat("x", 40) + "…"},
	}
	for _, c := range cases {
		if got := TitleFrom(c.in); got != c.want {
			t.Errorf("TitleFrom(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func now() time.Time { return time.Now() }
