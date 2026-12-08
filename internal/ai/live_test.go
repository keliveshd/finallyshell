package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// liveEndpoint is a real HTTP endpoint that speaks the OpenAI chat API.
// The default is a local stub the test starts itself; set AI_LIVE_BASE_URL
// (and AI_LIVE_KEY, AI_LIVE_MODEL) to drive a real provider instead.
func liveEndpoint(t *testing.T) (baseURL, apiKey, model string, closeFn func()) {
	if u := os.Getenv("AI_LIVE_BASE_URL"); u != "" {
		return strings.TrimRight(u, "/"), os.Getenv("AI_LIVE_KEY"), envOr("AI_LIVE_MODEL", "gpt-4o-mini"), func() {}
	}
	return stubOpenAI(t)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// stubOpenAI is an httptest server that answers the way a provider does:
// SSE chunks first, then an optional shell fence, then the command's
// output is fed back and it answers with a summary. It records what it
// was sent so the test can check the wire format.
func stubOpenAI(t *testing.T) (string, string, string, func()) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	turn := 0

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		n := turn
		turn++
		mu.Unlock()

		var reply string
		if n == 0 {
			reply = "I'll check the host.\n\n```shell\nuname -sr\n```"
		} else {
			reply = "The host runs Linux."
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		fl := w.(http.Flusher)
		for _, piece := range chunkSplit(reply, 7) {
			payload, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-x", "object": "chat.completion.chunk",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": piece}, "finish_reason": nil}},
			})
			fmt.Fprintf(w, "data: %s\n\n", payload)
			fl.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		fl.Flush()
	})
	srv := httptest.NewServer(mux)
	return srv.URL + "/v1", "sk-stub", "stub-model", srv.Close
}

func chunkSplit(s string, n int) []string {
	var out []string
	for len(s) > n {
		out = append(out, s[:n])
		s = s[n:]
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

// localRunner runs a command in this machine's shell: the same contract
// SSHRunner has, so the loop under test is the production one.
type localRunner struct{ t *testing.T }

func (lr localRunner) Run(ctx context.Context, cmd string, onProgress func(string)) (string, error) {
	lr.t.Logf("runner: %q", cmd)
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	out, err := c.CombinedOutput()
	if onProgress != nil {
		onProgress(string(out))
	}
	if err != nil && len(out) == 0 {
		return "", err
	}
	return ToolOutput(cmd, strings.ToValidUTF8(string(out), "")), nil
}

// TestLiveTurnOverRealHTTP drives the production Agent against a real HTTP
// endpoint: stream parsing, the command fence, the tool loop and the
// second turn all go through the wire.
func TestLiveTurnOverRealHTTP(t *testing.T) {
	base, key, model, closeFn := liveEndpoint(t)
	defer closeFn()

	ag := &Agent{
		Client:   NewOpenAIClient(base, key),
		Model:    model,
		Mode:     ModeAuto,
		Runner:   localRunner{t: t},
		MaxTurns: 4,
	}
	var events []Event
	ag.OnEvent = func(e Event) { events = append(events, e) }

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	msgs, err := ag.Run(ctx, nil, "Which kernel is this host running?")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// user, assistant(fence), tool(stdout), assistant(summary)
	if len(msgs) != 4 {
		t.Fatalf("want 4 messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != RoleUser {
		t.Errorf("first message is %s, want user", msgs[0].Role)
	}
	if !strings.Contains(msgs[1].Content, "```shell") {
		t.Errorf("assistant asked for no command: %q", msgs[1].Content)
	}
	if msgs[2].Role != RoleTool || !strings.Contains(msgs[2].Content, "uname") || !strings.Contains(msgs[2].Content, "$") {
		t.Errorf("tool output is %q", msgs[2].Content)
	}
	if msgs[3].Role != RoleAssistant || strings.TrimSpace(msgs[3].Content) == "" {
		t.Errorf("summary is %q", msgs[3].Content)
	}

	var deltas, tools, done int
	for _, e := range events {
		switch e.Kind {
		case EventDelta:
			deltas++
		case EventToolStart:
			tools++
		case EventDone:
			done++
		}
	}
	if deltas < 2 || tools != 1 || done != 2 {
		t.Errorf("events: %d deltas, %d tool starts, %d dones", deltas, tools, done)
	}
	if os.Getenv("AI_LIVE_BASE_URL") != "" {
		t.Logf("ran against %s with %s", base, model)
	}
}

// TestLiveObserverTouchesNothing is the same wire, in the mode that must
// not run the command.
func TestLiveObserverTouchesNothing(t *testing.T) {
	base, key, model, closeFn := liveEndpoint(t)
	defer closeFn()
	ag := &Agent{Client: NewOpenAIClient(base, key), Model: model, Mode: ModeObserver, Runner: localRunner{t: t}, MaxTurns: 2}
	var blocked int
	ag.OnEvent = func(e Event) {
		if e.Kind == EventToolBlocked {
			blocked++
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	msgs, err := ag.Run(ctx, nil, "Which kernel is this host running?")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if blocked != 1 {
		t.Errorf("blocked %d commands, want 1", blocked)
	}
	for _, m := range msgs {
		if m.Role == RoleTool && strings.Contains(m.Content, "Linux") {
			t.Errorf("observer ran the command: %q", m.Content)
		}
	}
}
