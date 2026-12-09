package ai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A base URL without /v1 is retried with it: a gateway that mounts its
// API under /v1 answers 404 to the bare host, and that is the mistake
// this covers.
func TestListModelsFallsBackToV1(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"group/free"},{"id":"group/free"},{"id":"gpt-4o"}]}`)
	}))
	defer srv.Close()

	got, err := ListModels(context.Background(), StyleOpenAI, srv.URL, "sk-test")
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if want := "gpt-4o group/free"; strings.Join(got, " ") != want {
		t.Fatalf("models are %v, want %q", got, want)
	}
}

// The same for the chat: the request lands on /v1/chat/completions even
// when the base URL stopped at the host.
func TestChatFallsBackToV1(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	c := NewOpenAIClient(srv.URL, "sk-test")
	events, err := c.Stream(context.Background(), Request{Model: "m", Messages: []Message{{Role: RoleUser, Content: "ping"}}})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	var text string
	for ev := range events {
		if ev.Err != nil {
			t.Fatalf("event: %v", ev.Err)
		}
		text += ev.Delta
	}
	if text != "hi" {
		t.Fatalf("reply is %q", text)
	}
	if want := "/chat/completions /v1/chat/completions"; strings.Join(paths, " ") != want {
		t.Fatalf("paths are %v, want %q", paths, want)
	}
}

// A base URL that already ends with /v1 is used as it is: no second try.
func TestV1BaseIsNotRetried(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	if _, err := ListModels(context.Background(), StyleOpenAI, srv.URL+"/v1", "sk-test"); err == nil {
		t.Fatal("a 404 was not reported")
	}
	if want := "/v1/models"; strings.Join(paths, " ") != want {
		t.Fatalf("paths are %v, want %q", paths, want)
	}
}

// An Anthropic base gets its own headers, and Google its key in the query.
func TestListModelsPerStyle(t *testing.T) {
	var sawKey, sawVersion, sawBearer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey = r.Header.Get("x-api-key")
		sawVersion = r.Header.Get("anthropic-version")
		sawBearer = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"claude-x"}]}`)
		case "/v1beta/models":
			fmt.Fprint(w, `{"models":[{"name":"models/gemini-2.0-flash"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	got, err := ListModels(context.Background(), StyleAnthropic, srv.URL+"/v1", "sk-ant")
	if err != nil || len(got) != 1 || got[0] != "claude-x" {
		t.Fatalf("anthropic: %v %v", got, err)
	}
	if sawKey != "sk-ant" || sawVersion == "" || sawBearer != "" {
		t.Fatalf("anthropic headers: key=%q version=%q bearer=%q", sawKey, sawVersion, sawBearer)
	}

	got, err = ListModels(context.Background(), StyleGoogle, srv.URL+"/v1beta", "gk")
	if err != nil || len(got) != 1 || got[0] != "gemini-2.0-flash" {
		t.Fatalf("google: %v %v", got, err)
	}
	if sawBearer != "" {
		t.Fatalf("google sent a bearer header: %q", sawBearer)
	}
}
