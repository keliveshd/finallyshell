package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sseServer answers every request with the given event payloads as an
// SSE stream, and records the last request.
type sseServer struct {
	*httptest.Server
	body   []string
	got    *http.Request
	gotRaw []byte
}

func newSSEServer(t *testing.T, events ...string) *sseServer {
	t.Helper()
	s := &sseServer{body: events}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.got = r
		raw, _ := io.ReadAll(r.Body)
		s.gotRaw = raw
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, ev := range events {
			_, _ = io.WriteString(w, "data: "+ev+"\n\n")
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// collect drains a client stream into the joined text.
func collect(t *testing.T, c Client, req Request) string {
	t.Helper()
	ch, err := c.Stream(context.Background(), req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	var b strings.Builder
	var done bool
	for ev := range ch {
		if ev.Err != nil {
			t.Fatalf("stream event: %v", ev.Err)
		}
		if ev.Done {
			done = true
			continue
		}
		b.WriteString(ev.Delta)
	}
	if !done {
		t.Fatalf("stream ended without a Done event")
	}
	return b.String()
}

// The OpenAI client sends the system prompt as the first message, the
// conversation after it, and joins the delta chunks.
func TestOpenAIStream(t *testing.T) {
	srv := newSSEServer(t,
		`{"choices":[{"delta":{"content":"Hel"}}]}`,
		`{"choices":[{"delta":{"content":"lo"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`[DONE]`,
	)
	c := NewOpenAIClient(srv.URL+"/v1", "sk-test")
	got := collect(t, c, Request{
		Model:  "gpt-4o-mini",
		System: "be brief",
		Messages: []Message{
			{Role: RoleUser, Content: "hi"},
			{Role: RoleAssistant, Content: "hello"},
			{Role: RoleTool, Content: "out"},
		},
		MaxTokens: 128,
	})
	if got != "Hello" {
		t.Fatalf("text = %q, want Hello", got)
	}
	if p := srv.got.URL.Path; p != "/v1/chat/completions" {
		t.Fatalf("path = %q", p)
	}
	if h := srv.got.Header.Get("Authorization"); h != "Bearer sk-test" {
		t.Fatalf("authorization = %q", h)
	}
	var body struct {
		Model    string `json:"model"`
		Stream   bool   `json:"stream"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(srv.gotRaw, &body); err != nil {
		t.Fatalf("request body: %v\n%s", err, srv.gotRaw)
	}
	if body.Model != "gpt-4o-mini" || !body.Stream {
		t.Fatalf("model/stream = %q/%v", body.Model, body.Stream)
	}
	wantRoles := []string{"system", "user", "assistant", "user"}
	if len(body.Messages) != len(wantRoles) {
		t.Fatalf("messages = %+v", body.Messages)
	}
	for i, role := range wantRoles {
		if body.Messages[i].Role != role {
			t.Fatalf("message %d role = %q, want %q", i, body.Messages[i].Role, role)
		}
	}
	if body.Messages[0].Content != "be brief" {
		t.Fatalf("system = %q", body.Messages[0].Content)
	}
}

// The Anthropic client uses the system field, requires max_tokens, and
// merges consecutive same-role turns.
func TestAnthropicStream(t *testing.T) {
	srv := newSSEServer(t,
		`{"type":"message_start","message":{"id":"m1"}}`,
		`{"type":"content_block_start","index":0}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi "}}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":"there"}}`,
		`{"type":"content_block_stop"}`,
		`{"type":"message_stop"}`,
	)
	c := NewAnthropicClient(srv.URL, "sk-ant")
	got := collect(t, c, Request{
		Model:  "claude-sonnet-4",
		System: "be brief",
		Messages: []Message{
			{Role: RoleUser, Content: "hi"},
			{Role: RoleUser, Content: "again"},
			{Role: RoleTool, Content: "out"},
		},
	})
	if got != "Hi there" {
		t.Fatalf("text = %q", got)
	}
	if h := srv.got.Header.Get("x-api-key"); h != "sk-ant" {
		t.Fatalf("x-api-key = %q", h)
	}
	if v := srv.got.Header.Get("anthropic-version"); v == "" {
		t.Fatalf("missing anthropic-version")
	}
	var body struct {
		System    string `json:"system"`
		MaxTokens int    `json:"max_tokens"`
		Messages  []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(srv.gotRaw, &body); err != nil {
		t.Fatalf("body: %v\n%s", err, srv.gotRaw)
	}
	if body.System != "be brief" || body.MaxTokens != 4096 {
		t.Fatalf("system/max tokens = %q/%d", body.System, body.MaxTokens)
	}
	if len(body.Messages) != 1 || body.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v", body.Messages)
	}
	if !strings.Contains(body.Messages[0].Content, "again") || !strings.Contains(body.Messages[0].Content, "out") {
		t.Fatalf("merged content = %q", body.Messages[0].Content)
	}
}

// The Google client puts the key in the query, the system in
// systemInstruction and the turns in contents as user/model.
func TestGoogleStream(t *testing.T) {
	srv := newSSEServer(t,
		`{"candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"!"}]}}]}`,
	)
	c := NewGoogleClient(srv.URL, "g-key")
	got := collect(t, c, Request{
		Model:  "gemini-2.0-flash",
		System: "be brief",
		Messages: []Message{
			{Role: RoleUser, Content: "hi"},
			{Role: RoleAssistant, Content: "yo"},
		},
	})
	if got != "ok!" {
		t.Fatalf("text = %q", got)
	}
	if p := srv.got.URL.Path; !strings.HasSuffix(p, "/models/gemini-2.0-flash:streamGenerateContent") {
		t.Fatalf("path = %q", p)
	}
	if q := srv.got.URL.Query(); q.Get("key") != "g-key" || q.Get("alt") != "sse" {
		t.Fatalf("query = %v", q)
	}
	var body struct {
		SystemInstruction struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"systemInstruction"`
		Contents []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(srv.gotRaw, &body); err != nil {
		t.Fatalf("body: %v\n%s", err, srv.gotRaw)
	}
	if body.SystemInstruction.Parts[0].Text != "be brief" {
		t.Fatalf("system = %+v", body.SystemInstruction)
	}
	if len(body.Contents) != 2 || body.Contents[0].Role != "user" || body.Contents[1].Role != "model" {
		t.Fatalf("contents = %+v", body.Contents)
	}
}

// A non-2xx answer becomes an HTTPError with the status text.
func TestClientHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"bad key"}}`)
	}))
	defer srv.Close()
	c := NewOpenAIClient(srv.URL, "x")
	_, err := c.Stream(context.Background(), Request{Model: "m", Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if err == nil {
		t.Fatalf("expected an error")
	}
	var he *HTTPError
	if !asHTTPError(err, &he) || he.Status != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("err text = %q", err)
	}
}

func asHTTPError(err error, target **HTTPError) bool {
	he, ok := err.(*HTTPError)
	if ok {
		*target = he
	}
	return ok
}

// Terminators come in both spellings in the wild: the standard "data:
// [DONE]" and, from relays that write the field without a space,
// "data:[DONE]". Both end the stream where they appear, so text after one
// is not read: a provider that answers with one and then hangs has nothing
// more to send.
func TestOpenAIStreamDoneWithoutSpace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data:{\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data:[DONE]\n\n")
		_, _ = io.WriteString(w, "data:{\"choices\":[{\"delta\":{\"content\":\"late\"}}]}\n\n")
	}))
	defer srv.Close()
	c := NewOpenAIClient(srv.URL+"/v1", "sk-test")
	got := collect(t, c, Request{Model: "m", Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if got != "ok" {
		t.Fatalf("text = %q, want ok", got)
	}
}

// A stream that ends without a blank line after the terminator still ends
// there: some relays close right behind "[DONE]".
func TestOpenAIStreamDoneAtEOF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data:{\"choices\":[{\"delta\":{\"content\":\"tail\"}}]}\n\n")
		_, _ = io.WriteString(w, "data:[DONE]")
	}))
	defer srv.Close()
	c := NewOpenAIClient(srv.URL+"/v1", "sk-test")
	got := collect(t, c, Request{Model: "m", Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if got != "tail" {
		t.Fatalf("text = %q, want tail", got)
	}
}

// A reasoning model streams its notes in reasoning_content before any
// content: they come out as Reasoning, not as reply text.
func TestOpenAIStreamReasoning(t *testing.T) {
	srv := newSSEServer(t,
		`{"choices":[{"delta":{"reasoning_content":"let me think"}}]}`,
		`{"choices":[{"delta":{"content":"42"}}]}`,
		`[DONE]`,
	)
	c := NewOpenAIClient(srv.URL+"/v1", "sk-test")
	var think, text strings.Builder
	for ev := range mustStream(t, c, Request{Model: "m", Messages: []Message{{Role: RoleUser, Content: "q"}}}) {
		if ev.Err != nil {
			t.Fatalf("stream: %v", ev.Err)
		}
		think.WriteString(ev.Reasoning)
		text.WriteString(ev.Delta)
	}
	if think.String() != "let me think" {
		t.Fatalf("reasoning = %q", think.String())
	}
	if text.String() != "42" {
		t.Fatalf("text = %q", text.String())
	}
}

func mustStream(t *testing.T, c Client, req Request) <-chan StreamEvent {
	t.Helper()
	ev, err := c.Stream(context.Background(), req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	return ev
}
