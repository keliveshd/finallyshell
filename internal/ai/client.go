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
	// Reasoning is text the provider streamed before the reply, as a
	// reasoning model's own notes. It is not part of the reply: it shows
	// that the turn is alive while the model thinks.
	Reasoning string
	Done      bool
	Err       error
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

// basesFor are the base URLs to try for one API: the one given, then the
// same with /v1 added when it lacks it. Relay gateways put their API on
// either side of /v1, and typing "...:22443" for "...:22443/v1" is an
// easy mistake to make, so a 404 on the first is retried on the second.
func basesFor(base string) []string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return []string{""}
	}
	if strings.HasSuffix(base, "/v1") {
		return []string{base}
	}
	return []string{base, base + "/v1"}
}

// postPath starts a streaming POST at path, retrying it under /v1 when the
// base URL lacks one and the first answer is 404.
func (b *clientBase) postPath(ctx context.Context, path string, headers map[string]string, body any) (io.ReadCloser, error) {
	var first error
	for _, base := range basesFor(b.baseURL) {
		rc, err := b.post(ctx, base+path, headers, body)
		if err == nil {
			return rc, nil
		}
		if first == nil {
			first = err
		}
		var he *HTTPError
		if !errors.As(err, &he) || he.Status != http.StatusNotFound {
			return nil, err
		}
	}
	return nil, first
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
	// The context closes the body as it is cancelled: a provider that
	// opened the stream and then went silent holds a blocked read, and
	// Cancel only reaches that read when the body underneath is closed.
	stop := context.AfterFunc(ctx, func() { body.Close() })
	defer stop()
	defer body.Close()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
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
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return err
	}
	return ctx.Err()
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
