package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// openAIClient talks to OpenAI-compatible chat completion APIs
// (/chat/completions), which covers the majority of providers: OpenAI,
// DeepSeek, Kimi, GLM, Doubao, Qwen, Ollama, OpenRouter and most
// self-hosted gateways.
type openAIClient struct {
	clientBase
}

// NewOpenAIClient returns a client for an OpenAI-style API at baseURL
// (e.g. https://api.deepseek.com/v1).
func NewOpenAIClient(baseURL, apiKey string) Client {
	return &openAIClient{clientBase: newClientBase(baseURL, apiKey)}
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Stream      bool            `json:"stream"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Temperature *float64        `json:"temperature,omitempty"`
}

// Stream implements Client.
func (c *openAIClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	body := openAIRequest{
		Model:     req.Model,
		Messages:  openAIMessages(req.System, req.Messages),
		Stream:    true,
		MaxTokens: req.MaxTokens,
	}
	if req.Temperature > 0 {
		temp := req.Temperature
		body.Temperature = &temp
	}
	rc, err := c.postPath(ctx, "/chat/completions", map[string]string{
		"Authorization": "Bearer " + c.apiKey,
		"Accept":        "text/event-stream",
	}, body)
	if err != nil {
		return nil, err
	}

	events := make(chan StreamEvent, 16)
	go func() {
		defer close(events)
		err := readSSE(ctx, rc, func(data []byte) (bool, error) {
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content          string `json:"content"`
						ReasoningContent string `json:"reasoning_content"`
					} `json:"delta"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(data, &chunk); err != nil {
				// A malformed chunk should not kill an otherwise live
				// stream; skip it.
				return false, nil //nolint:nilerr
			}
			if chunk.Error != nil && chunk.Error.Message != "" {
				return false, fmt.Errorf("%s", chunk.Error.Message)
			}
			for _, choice := range chunk.Choices {
				if text := choice.Delta.ReasoningContent; text != "" {
					if !send(ctx, events, StreamEvent{Reasoning: text}) {
						return true, nil
					}
				}
				if text := choice.Delta.Content; text != "" {
					if !send(ctx, events, StreamEvent{Delta: text}) {
						return true, nil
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

// openAIMessages maps a system prompt plus the conversation to the
// OpenAI shape: a system message first, then every message with its
// role. Tool results arrive as user turns carrying the command output,
// which every OpenAI-style provider accepts.
func openAIMessages(system string, msgs []Message) []openAIMessage {
	out := make([]openAIMessage, 0, len(msgs)+1)
	if strings.TrimSpace(system) != "" {
		out = append(out, openAIMessage{Role: "system", Content: system})
	}
	for _, m := range msgs {
		role := "user"
		switch m.Role {
		case RoleAssistant:
			role = "assistant"
		case RoleUser:
			role = "user"
		case RoleTool:
			role = "user"
		}
		out = append(out, openAIMessage{Role: role, Content: m.Content})
	}
	return out
}

// send hands ev to the reader, or gives up when the turn ends: a
// consumer that stops reading (Stop, or the agent returning on an
// error) must not leave this goroutine blocked on a send, holding the
// HTTP body open behind it.
func send(ctx context.Context, events chan<- StreamEvent, ev StreamEvent) bool {
	select {
	case events <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}
