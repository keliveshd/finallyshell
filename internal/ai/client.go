package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Request is one chat completion request, already mapped to the wire
// style's message shape by the caller (system prompt separate from the
// conversation).
type Request struct {
	Model       string
	System      string
	Messages    []Message // RoleUser, RoleAssistant or RoleTool
	MaxTokens   int
	Temperature float64
}

// StreamEvent is one event of a streaming reply: Delta text, then Done,
// or Err at any point.
type StreamEvent struct {
	Delta string
	Done  bool
	Err   error
}

// Client streams assistant replies for one provider.
type Client interface {
	Stream(ctx context.Context, req Request) (<-chan StreamEvent, error)
}

// HTTPError is a non-2xx answer from a provider, with the status and a
// snippet of the body, for the UI.
type HTTPError struct {
	Status int
	Body   string
	URL    string
}

func (e *HTTPError) Error() string {
	msg := strings.TrimSpace(e.Body)
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	return fmt.Sprintf("%s (%s)", msg, e.URL)
}

// clientBase is the shared HTTP bits of a client.
type clientBase struct {
	http    *http.Client
	baseURL string
	apiKey  string
	timeout time.Duration
}

func newClientBase(baseURL, apiKey string) clientBase {
	return clientBase{
		http:    &http.Client{Timeout: 5 * time.Minute},
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		timeout: 5 * time.Minute,
	}
}

// post starts a streaming POST request and returns the body on success.
func (b *clientBase) post(ctx context.Context, url string, headers map[string]string, body any) (io.ReadCloser, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		bodyData, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, &HTTPError{Status: resp.StatusCode, Body: string(bodyData), URL: url}
	}
	return resp.Body, nil
}

// readSSE decodes a Server-Sent-Events stream, calling handle for every
// "data:" payload. An empty payload ends the stream.
func readSSE(ctx context.Context, body io.ReadCloser, handle func(data []byte) (done bool, err error)) error {
	defer body.Close()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			return nil
		}
		done, err := handle([]byte(payload))
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// joinErrors reports the first error of the events, "" for none.
func joinErrors(events []StreamEvent) error {
	for _, ev := range events {
		if ev.Err != nil {
			return ev.Err
		}
	}
	return nil
}
