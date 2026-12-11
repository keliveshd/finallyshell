package ai

import (
	"context"
	"encoding/json"
	"fmt"
)

// anthropicClient talks to the Messages API (/v1/messages). Anthropic
// differs from OpenAI-style APIs in three ways this client handles: the
// system prompt is a top-level field, max_tokens is required, and the
// stream arrives as typed events instead of one delta shape.
type anthropicClient struct {
	clientBase
}

// NewAnthropicClient returns a client for the Anthropic Messages API.
func NewAnthropicClient(baseURL, apiKey string) Client {
	return &anthropicClient{clientBase: newClientBase(baseURL, apiKey)}
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	MaxTokens   int                `json:"max_tokens"`
	Temperature *float64           `json:"temperature,omitempty"`
	Stream      bool               `json:"stream"`
}

// Stream implements Client.
func (c *anthropicClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	body := anthropicRequest{
		Model:     req.Model,
		System:    req.System,
		Messages:  anthropicMessages(req.Messages),
		MaxTokens: maxTokens,
		Stream:    true,
	}
	if req.Temperature > 0 {
		temp := req.Temperature
		body.Temperature = &temp
	}
	rc, err := c.postPath(ctx, "/messages", map[string]string{
		"x-api-key":         c.apiKey,
		"anthropic-version": "2023-06-01",
		"Accept":            "text/event-stream",
	}, body)
	if err != nil {
		return nil, err
	}

	events := make(chan StreamEvent, 16)
	go func() {
		defer close(events)
		err := readSSE(ctx, rc, func(data []byte) (bool, error) {
			var ev struct {
				Type  string `json:"type"`
				Delta struct {
					Type       string `json:"type"`
					Text       string `json:"text"`
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(data, &ev); err != nil {
				return false, nil //nolint:nilerr
			}
			switch ev.Type {
			case "content_block_delta":
				if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
					if !send(ctx, events, StreamEvent{Delta: ev.Delta.Text}) {
						return true, nil
					}
				}
			case "message_stop":
				return true, nil
			case "error":
				if ev.Error != nil && ev.Error.Message != "" {
					return false, fmt.Errorf("%s", ev.Error.Message)
				}
				return false, fmt.Errorf("upstream error")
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

// anthropicMessages maps the conversation to the Anthropic shape: user
// and assistant turns only, consecutive same-role turns merged because
// the API rejects them.
func anthropicMessages(msgs []Message) []anthropicMessage {
	out := make([]anthropicMessage, 0, len(msgs))
	for _, m := range msgs {
		role := "user"
		if m.Role == RoleAssistant {
			role = "assistant"
		}
		if len(out) > 0 && out[len(out)-1].Role == role {
			out[len(out)-1].Content += "\n\n" + m.Content
			continue
		}
		out = append(out, anthropicMessage{Role: role, Content: m.Content})
	}
	return out
}
