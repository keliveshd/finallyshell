package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// googleClient talks to the Gemini API (/models/{model}:streamGenerateContent
// ?alt=sse). Gemini's message shape is its own: contents, parts, roles
// "user"/"model", a separate systemInstruction, and the key passed as a
// query parameter rather than a header.
type googleClient struct {
	clientBase
}

// NewGoogleClient returns a client for the Gemini API.
func NewGoogleClient(baseURL, apiKey string) Client {
	return &googleClient{clientBase: newClientBase(baseURL, apiKey)}
}

type googlePart struct {
	Text string `json:"text"`
}

type googleContent struct {
	Role  string       `json:"role"`
	Parts []googlePart `json:"parts"`
}

type googleRequest struct {
	Contents          []googleContent `json:"contents"`
	SystemInstruction *googleContent  `json:"systemInstruction,omitempty"`
	GenerationConfig  *struct {
		MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
		Temperature     *float64 `json:"temperature,omitempty"`
	} `json:"generationConfig,omitempty"`
}

// Stream implements Client.
func (c *googleClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	body := googleRequest{Contents: googleContents(req.Messages)}
	if strings.TrimSpace(req.System) != "" {
		body.SystemInstruction = &googleContent{
			Parts: []googlePart{{Text: req.System}},
		}
	}
	if req.MaxTokens > 0 || req.Temperature > 0 {
		cfg := struct {
			MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
			Temperature     *float64 `json:"temperature,omitempty"`
		}{MaxOutputTokens: req.MaxTokens}
		if req.Temperature > 0 {
			temp := req.Temperature
			cfg.Temperature = &temp
		}
		body.GenerationConfig = &cfg
	}

	endpoint, err := url.Parse(c.baseURL + "/models/" + url.PathEscape(req.Model) + ":streamGenerateContent")
	if err != nil {
		return nil, err
	}
	q := endpoint.Query()
	q.Set("alt", "sse")
	q.Set("key", c.apiKey)
	endpoint.RawQuery = q.Encode()

	rc, err := c.post(ctx, endpoint.String(), map[string]string{
		"Accept": "text/event-stream",
	}, body)
	if err != nil {
		return nil, err
	}

	events := make(chan StreamEvent, 16)
	go func() {
		defer close(events)
		err := readSSE(ctx, rc, func(data []byte) (bool, error) {
			var chunk struct {
				Candidates []struct {
					Content struct {
						Parts []googlePart `json:"parts"`
					} `json:"content"`
				} `json:"candidates"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(data, &chunk); err != nil {
				return false, nil //nolint:nilerr
			}
			if chunk.Error != nil && chunk.Error.Message != "" {
				return false, fmt.Errorf("%s", chunk.Error.Message)
			}
			for _, cand := range chunk.Candidates {
				for _, part := range cand.Content.Parts {
					if part.Text != "" {
						if !send(ctx, events, StreamEvent{Delta: part.Text}) {
							return true, nil
						}
					}
				}
			}
			return false, nil
		})
		if err != nil {
			send(ctx, events, StreamEvent{Err: err})
			return
		}
		send(ctx, events, StreamEvent{Done: true})
	}()
	return events, nil
}

// googleContents maps the conversation to Gemini's shape: user and model
// turns, consecutive same-role turns merged.
func googleContents(msgs []Message) []googleContent {
	out := make([]googleContent, 0, len(msgs))
	for _, m := range msgs {
		role := "user"
		if m.Role == RoleAssistant {
			role = "model"
		}
		if len(out) > 0 && out[len(out)-1].Role == role {
			out[len(out)-1].Parts[0].Text += "\n\n" + m.Content
			continue
		}
		out = append(out, googleContent{Role: role, Parts: []googlePart{{Text: m.Content}}})
	}
	return out
}
