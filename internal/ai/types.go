package ai

import "time"

// Role is who wrote a message in a chat with the assistant.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
	RoleSystem    Role = "system"
)

// Message is one turn of a chat: what was asked, what the assistant said, or
// what a command printed.
type Message struct {
	Role    Role      `json:"role"`
	Content string    `json:"content"`
	Done    bool      `json:"done,omitempty"`
	At      time.Time `json:"at"`
}

// MessageCap is how many messages a Session keeps: the oldest are dropped, so a
// long conversation does not grow without bound.
const MessageCap = 200

// Session is one conversation with the assistant, as the history list shows it.
type Session struct {
	ID        string     `json:"id"`
	Title     string     `json:"title,omitempty"`
	Messages  []*Message `json:"messages"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

// Cap drops the oldest messages until the session holds at most MessageCap. A
// tool result is kept with the assistant message that asked for it, so the cut
// never leaves a command's output without the command.
func (s *Session) Cap() {
	extra := len(s.Messages) - MessageCap
	if extra <= 0 {
		return
	}
	cut := extra
	for cut < len(s.Messages) && s.Messages[cut].Role == RoleTool {
		cut++
	}
	s.Messages = append([]*Message(nil), s.Messages[cut:]...)
}

// Last returns the last message, or nil for an empty session.
func (s *Session) Last() *Message {
	if len(s.Messages) == 0 {
		return nil
	}
	return s.Messages[len(s.Messages)-1]
}

// Append adds a message, updating the timestamps, and trims to the cap.
func (s *Session) Append(m *Message) {
	if m.At.IsZero() {
		m.At = time.Now()
	}
	s.Messages = append(s.Messages, m)
	s.UpdatedAt = m.At
	if s.Title == "" && m.Role == RoleUser {
		s.Title = TitleFrom(m.Content)
	}
	s.Cap()
}
