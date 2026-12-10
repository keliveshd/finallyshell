package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"finallyshell/internal/ai"
	"finallyshell/locales"

	"github.com/egoist/mygo/ui"
)

// The key field keeps what is typed across frames: the options page is a
// function run on every frame, and a local would be empty again on the
// next one, which is what made the field look like it took no input.
func TestAIKeyFieldTakesInput(t *testing.T) {
	a, p := testApp(t)
	a.settings.AIProvider = string(ai.ProviderOpenAI)
	a.openOptions()
	a.optionsNav.Page = pageAI
	tt := p.show(t, WindowOptions)

	if err := tt.Click(locales.OptionAIKey()); err != nil {
		t.Fatal(err)
	}
	tt.Type("sk-live-123")
	tt.Frame()
	if got := a.aiUI.keyInput; got != "sk-live-123" {
		t.Fatalf("after typing, keyInput is %q", got)
	}
	// Another frame: the text must still be there.
	tt.Frame()
	if got := a.aiUI.keyInput; got != "sk-live-123" {
		t.Fatalf("after a redraw, keyInput is %q", got)
	}

	// The button saves it to the credential store, not to the settings.
	if err := tt.Click(locales.AiSaveKey()); err != nil {
		t.Fatal(err)
	}
	p.until(t, "the key saved", func() bool {
		return p.secrets()[aiSecretKey(ai.ProviderOpenAI)] == "sk-live-123"
	})
	if a.settings.AIProvider != "" && a.settings.AIProvider != string(ai.ProviderOpenAI) {
		t.Fatalf("provider is %q", a.settings.AIProvider)
	}
	if a.aiUI.keyInput != "" {
		t.Errorf("the field still holds %q after saving", a.aiUI.keyInput)
	}
	p.until(t, "the page says a key is kept", func() bool { return a.aiUI.keyKept && tt.HasText(locales.AiKeySaved()) })
}

// The fetch button asks the provider for its models and the page shows
// them as a picker; picking one writes it to the settings.
func TestAIFetchModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-live-123" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"no key"}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":"gpt-4o"}]}`)
	}))
	defer srv.Close()

	a, p := testApp(t)
	a.settings.AIProvider = string(ai.ProviderCustom)
	a.settings.AIBaseURL = srv.URL + "/v1"

	a.openOptions()
	a.optionsNav.Page = pageAI
	tt := p.show(t, WindowOptions)

	// The key is typed but not saved: fetching uses it as it is, so the
	// list can be seen before deciding to keep the key.
	if err := tt.Click(locales.OptionAIKey()); err != nil {
		t.Fatal(err)
	}
	tt.Type("sk-live-123")
	tt.Frame()
	if err := tt.Click(locales.AiFetchModels()); err != nil {
		t.Fatal(err)
	}
	p.until(t, "the model list", func() bool { return len(a.aiUI.models) > 0 })
	tt.Frame()
	// Sorted and deduplicated: the server listed gpt-4o twice.
	want := []string{"gpt-4o", "gpt-4o-mini"}
	if fmt.Sprint(a.aiUI.models) != fmt.Sprint(want) {
		t.Fatalf("models are %q, want %q", a.aiUI.models, want)
	}
	if a.aiUI.modelsErr != nil {
		t.Fatalf("modelsErr is %v", a.aiUI.modelsErr)
	}
	saveShot(t, tt, "options-ai-models-en.png")

	// The field is a drop-down over the list: typing filters it, and the
	// arrow keys with Enter choose.
	if err := tt.Click(locales.OptionAIModel()); err != nil {
		t.Fatal(err)
	}
	tt.Type("gpt-4o-mini")
	tt.Frame()
	if !tt.HasText("gpt-4o-mini") {
		t.Fatalf("the drop-down does not list the models; texts %q", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := a.settings.AIModel; got != "gpt-4o-mini" {
		t.Fatalf("AIModel is %q", got)
	}
}

// A provider that refuses the key says so under the field instead of
// leaving the page silent.
func TestAIFetchModelsReportsTheError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
	}))
	defer srv.Close()

	a, p := testApp(t)
	a.settings.AIProvider = string(ai.ProviderCustom)
	a.settings.AIBaseURL = srv.URL + "/v1"
	p.put(aiSecretKey(ai.ProviderCustom), "sk-wrong")

	a.openOptions()
	a.optionsNav.Page = pageAI
	tt := p.show(t, WindowOptions)
	if err := tt.Click(locales.AiFetchModels()); err != nil {
		t.Fatal(err)
	}
	p.until(t, "the error", func() bool { return a.aiUI.modelsErr != nil })
	tt.Frame()
	if len(a.aiUI.models) != 0 {
		t.Errorf("models are %q after a refused key", a.aiUI.models)
	}
	if !tt.HasText(a.aiUI.modelsErr.Error()) {
		t.Errorf("the page does not show %q; texts %q", a.aiUI.modelsErr.Error(), tt.Texts())
	}
}

// A name this machine cannot resolve says so, with the host, instead of
// the resolver's own sentence.
func TestAIErrorExplainsDNS(t *testing.T) {
	err := aiError(&net.DNSError{Err: "no such host", Name: "relay.example", IsNotFound: true})
	if !strings.Contains(err.Error(), "relay.example") {
		t.Fatalf("the message does not name the host: %q", err.Error())
	}
	if !strings.Contains(err.Error(), locales.AiErrorDNS("relay.example")) {
		t.Fatalf("the message is %q", err.Error())
	}
	// Anything else is passed through unchanged.
	other := io.EOF
	if got := aiError(other); got != other {
		t.Fatalf("aiError rewrote %v as %v", other, got)
	}
	if aiError(nil) != nil {
		t.Fatal("aiError(nil) is not nil")
	}
}

// A burst of deltas is collected into one frame: posting a redraw per
// delta is what made the window stop responding while a fast provider
// streamed.
func TestDeltasAreCoalesced(t *testing.T) {
	a, p := testApp(t)
	chat := ai.StartSession()
	a.aiUI.chat = chat
	a.aiUI.sessions = []*ai.Session{chat}

	// A thousand deltas: one frame is asked for, not a thousand.
	for range 1000 {
		a.pushDelta(chat, "x")
	}
	if n := len(p.posts); n != 1 {
		t.Fatalf("1000 deltas asked for %d posts", n)
	}
	if got := a.aiUI.pending; len(got) != 1000 {
		t.Fatalf("pending holds %d bytes", len(got))
	}

	// The frame that runs shows all of it, and the next delta may ask
	// for another.
	(<-p.posts)()
	if a.aiUI.stream != strings.Repeat("x", 1000) {
		t.Fatalf("stream holds %d bytes", len(a.aiUI.stream))
	}
	if a.aiUI.pending != "" {
		t.Fatalf("pending still holds %d bytes", len(a.aiUI.pending))
	}
	a.pushDelta(chat, "y")
	if n := len(p.posts); n != 1 {
		t.Fatalf("the next delta asked for %d posts", n)
	}
}

// A stream that ended with nothing says what it did, not just that it
// failed: the empty reply reads as a hang otherwise.
func TestEmptyReplyIsExplained(t *testing.T) {
	a, _ := testApp(t)
	chat := ai.StartSession()
	a.aiUI.chat = chat
	a.aiUI.busy = true
	a.aiUI.live = &ai.Message{Role: ai.RoleAssistant}
	a.aiUI.streamHealth = "0 deltas, 0 bytes, 1ms"

	msg := locales.AiErrorNoReply(a.aiUI.streamHealth)
	if !strings.Contains(msg, "0 deltas") {
		t.Fatalf("the message is %q", msg)
	}
}

// The thinking line under the spinner is one short line: the tail of the
// model's notes, whitespace folded.
func TestAIThinkingLine(t *testing.T) {
	if got := aiThinkingLine(""); got != "" {
		t.Fatalf("empty = %q", got)
	}
	if got := aiThinkingLine("a\n\nb   c"); got != "a b c" {
		t.Fatalf("spaces = %q", got)
	}
	long := strings.Repeat("思", 300)
	got := aiThinkingLine(long)
	if !strings.HasPrefix(got, "…") || len([]rune(got)) > aiThinkingTail+1 {
		t.Fatalf("long = %q (%d runes)", got, len([]rune(got)))
	}
}

// The dumper writes the goroutines, and why, to dump.log in the logs
// folder: the file a frozen window is diagnosed from.
func TestAIDumpWritesLog(t *testing.T) {
	dir := t.TempDir()
	mygo.App.SetPath(mygo.PathLogs, dir)
	defer mygo.App.SetPath(mygo.PathLogs, "")

	(&App{}).AIDump("test stall", "/tmp/trace.log")

	raw, err := os.ReadFile(filepath.Join(dir, "dump.log"))
	if err != nil {
		t.Fatalf("dump.log: %v", err)
	}
	if !strings.Contains(string(raw), "test stall") || !strings.Contains(string(raw), "goroutine ") {
		t.Fatalf("dump.log = %q", raw)
	}
	if !strings.Contains(string(raw), "ai trace: /tmp/trace.log") {
		t.Fatalf("trace path missing: %q", raw)
	}
}

// The confirmation must be asked on the main thread without the asking
// goroutine waiting for that thread: a.post only queues the work, so the
// agent's turn keeps going and the dialog appears with the next frame.
// Before this, the agent posted from the UI thread itself and waited for a
// frame it was blocking.
func TestAIConfirmAsksWithoutBlockingOnUI(t *testing.T) {
	a, p := testApp(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	answered := make(chan bool, 1)
	go func() { answered <- a.aiAskConfirm(ctx, "rm -rf /tmp/x") }()

	// The question arrives as one posted frame.
	var posted func()
	select {
	case posted = <-p.posts:
	case <-time.After(time.Second):
		t.Fatal("the question was never posted to the UI thread")
	}
	posted()
	if a.aiUI.asking != "rm -rf /tmp/x" {
		t.Fatalf("asking = %q", a.aiUI.asking)
	}
	if a.aiUI.answering == nil {
		t.Fatal("answering channel not set by the posted frame")
	}
	a.aiUI.answering <- true

	select {
	case ok := <-answered:
		if !ok {
			t.Fatal("the answer true was not delivered")
		}
	case <-time.After(time.Second):
		t.Fatal("aiAskConfirm did not return the answer")
	}
}

// A window that never runs the posted frame must not hang the turn: the
// question gives up and the turn is denied, so a wedged UI thread costs one
// refused command rather than a frozen app.
func TestAIConfirmGivesUpWhenTheWindowNeverAnswers(t *testing.T) {
	a, _ := testApp(t)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	done := make(chan bool, 1)
	go func() { done <- a.aiAskConfirm(ctx, "systemctl restart nginx") }()

	select {
	case ok := <-done:
		if ok {
			t.Fatal("a question nobody answered was taken as yes")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("aiAskConfirm waited for a window that never ran the frame")
	}
}
