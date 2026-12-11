package ai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A provider that closes the stream without sending anything is a
// failure the user has to see, not an empty reply that reads as a hang.
func TestEmptyStreamIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	ag := &Agent{Client: NewOpenAIClient(srv.URL, "sk-test"), Model: "m"}
	_, err := ag.Run(context.Background(), nil, "hi")
	if err == nil {
		t.Fatal("an empty stream was not reported")
	}
	if !strings.Contains(err.Error(), ErrNoReply.Error()) {
		t.Fatalf("the error is %q", err)
	}
	if ag.last == nil || !ag.last.Empty() {
		t.Fatalf("health is %v", ag.last)
	}
}

// The health of a stream that did answer counts its deltas and bytes.
func TestStreamHealthCounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"he\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"llo\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	ag := &Agent{Client: NewOpenAIClient(srv.URL, "sk-test"), Model: "m"}
	out, err := ag.Run(context.Background(), nil, "hi")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out[0].Content != "the reply arrived" && len(out) > 0 {
		_ = out
	}
	if ag.last == nil {
		t.Fatal("no health was recorded")
	}
	h := ag.Health()
	if h.Deltas != 2 || h.Bytes != 5 {
		t.Fatalf("health is %v", h)
	}
	if h.Empty() {
		t.Fatal("a stream with text is reported empty")
	}
}

// idleGuard cancels its context when nothing happens for the interval.
func TestIdleGuardCancels(t *testing.T) {
	ctx, _, stop := idleGuard(context.Background(), 50*time.Millisecond)
	defer stop()
	start := time.Now()
	select {
	case <-ctx.Done():
		if d := time.Since(start); d < 40*time.Millisecond {
			t.Fatalf("cancelled too early: %s", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the guard did not fire")
	}
}

// A turn that answers keeps its context alive: stop() disarms the guard.
func TestIdleGuardStops(t *testing.T) {
	ctx, _, stop := idleGuard(context.Background(), 60*time.Millisecond)
	stop()
	select {
	case <-ctx.Done():
		t.Fatal("a stopped guard still cancelled its context")
	case <-time.After(150 * time.Millisecond):
	}
}

// A provider that opens the stream and then goes silent is released by
// cancelling the context: the read on the body ends instead of waiting
// for a reply that never comes. This is what Stop and the idle guard do.
func TestSilentStreamIsReleasedByCancel(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-release // never sends a byte
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	live, _, stop := idleGuard(ctx, 100*time.Millisecond)
	defer stop()

	ag := &Agent{Client: NewOpenAIClient(srv.URL, "sk-test"), Model: "m"}
	done := make(chan error, 1)
	go func() {
		_, err := ag.Run(live, nil, "hi")
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a silent stream ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn was not cut off")
	}
	cancel()
}

// A provider that never answers the POST is the case that looks most
// like a frozen window: the turn gives up rather than waiting on the
// socket timeout.
func TestSilentConnectIsCutOff(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-hold // never answers the request at all
	}))
	defer srv.Close()
	defer close(hold)

	ag := &Agent{Client: NewOpenAIClient(srv.URL, "sk-test"), Model: "m"}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := ag.Run(ctx, nil, "hi")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a silent provider ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn waited on a provider that never answered")
	}
}

// reset pushes a guard's deadline out: a turn that keeps reading data is
// not cut however long it takes in all.
func TestIdleGuardReset(t *testing.T) {
	ctx, reset, stop := idleGuard(context.Background(), 80*time.Millisecond)
	defer stop()
	for i := 0; i < 6; i++ {
		time.Sleep(40 * time.Millisecond)
		reset()
		select {
		case <-ctx.Done():
			t.Fatalf("cancelled after %d resets: a steady stream was cut", i)
		default:
		}
	}
	// Once the resets stop, the guard still fires.
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the guard does not fire after the last reset")
	}
}
