package ai

import (
	"context"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

// SSHRunner runs the agent's commands over an SSH session's exec channel,
// as the Commands tab does (see runCommandsScript in package app): one
// command per exec, its stdout and stderr together, cut at the output
// limit so a chatty command cannot fill memory.
type SSHRunner struct {
	// Client is the connection to run on; nil means there is none, and
	// Run reports ErrNoConnection.
	Client *ssh.Client
}

// ErrNoConnection is what Run returns without a connection.
var ErrNoConnection = errNoConn{}

type errNoConn struct{}

func (errNoConn) Error() string { return "not connected: open a session first" }

// OutputLimit is how much output one command may print, in bytes.
const OutputLimit = 1 << 20

// Run runs cmd on the connection and returns what it printed.
func (r *SSHRunner) Run(ctx context.Context, cmd string, onProgress func(string)) (string, error) {
	if r == nil || r.Client == nil {
		return "", ErrNoConnection
	}
	sess, err := r.Client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { sess.Close() })
	defer stop()
	out, err := sess.StdoutPipe()
	if err != nil {
		return "", err
	}
	// stderr joins stdout: a command's error message is what the model
	// needs most, and x/crypto/ssh sends it to io.Discard when Stderr is
	// nil — a failing command would then read as one that printed
	// nothing at all.
	var errBuf stderrBuffer
	sess.Stderr = &errBuf
	if err := sess.Start(cmd); err != nil {
		return "", err
	}
	var b strings.Builder
	buf := make([]byte, 32<<10)
	for {
		n, readErr := out.Read(buf)
		if n > 0 {
			if room := OutputLimit - b.Len(); room > 0 {
				if n > room {
					n = room
				}
				b.Write(buf[:n])
			}
			if onProgress != nil {
				onProgress(b.String())
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			if ctx.Err() != nil {
				break
			}
			return b.String(), readErr
		}
	}
	waitErr := sess.Wait()
	if ctx.Err() != nil {
		return b.String(), ctx.Err()
	}
	// The error text comes after: what the command printed, then what it
	// said went wrong.
	if e := errBuf.String(); e != "" {
		b.WriteString(e)
	}
	if b.Len() >= OutputLimit {
		b.WriteString("\n[output truncated]")
	}
	return b.String(), waitErr
}

// stderrBuffer collects a command's stderr, which x/crypto/ssh fills on
// its own goroutine while the stdout loop runs.
type stderrBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *stderrBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	room := OutputLimit - s.b.Len()
	if room <= 0 {
		return len(p), nil
	}
	if len(p) > room {
		p = p[:room]
	}
	s.b.Write(p)
	return len(p), nil
}

func (s *stderrBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.b.Len() == 0 {
		return ""
	}
	return "\n[stderr]\n" + strings.TrimRight(s.b.String(), "\n")
}

// historyLimit is how much of one command's output is kept in the
// conversation the next request sends. The transcript may show
// OutputLimit, but a `cat` of a large file would otherwise put megabytes
// into every later request: slow at best, refused with 413 at worst.
const historyLimit = 256 << 10

// ClipForHistory cuts a command's output to what the conversation keeps,
// on a rune boundary, and says it did.
func ClipForHistory(s string) string {
	if len(s) <= historyLimit {
		return s
	}
	cut := historyLimit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n[output truncated for the conversation]"
}

// ToolOutput is a command and what it printed, as the chat shows it.
func ToolOutput(cmd, out string) string {
	if strings.TrimSpace(out) == "" {
		return "$ " + cmd + "\n(no output)"
	}
	return "$ " + cmd + "\n" + strings.TrimRight(out, "\n")
}

// StartSession starts an empty chat, its id the current time to the
// microsecond so two started in a row differ.
func StartSession() *Session {
	now := time.Now()
	return NewSession(now.Format("20060102-150405.000000"), now)
}

// Messages returns the session's messages as the agent's history.
func Messages(s *Session) []Message {
	if s == nil {
		return nil
	}
	out := make([]Message, 0, len(s.Messages))
	for _, m := range s.Messages {
		if m != nil {
			out = append(out, *m)
		}
	}
	return out
}

// SetMessages replaces the session's messages with msgs, keeping the
// pointers the chat view shows.
func SetMessages(s *Session, msgs []Message) {
	if s == nil {
		return
	}
	out := make([]*Message, 0, len(msgs))
	for i := range msgs {
		m := msgs[i]
		out = append(out, &m)
	}
	s.Messages = out
	s.Cap()
	if len(out) > 0 {
		s.UpdatedAt = out[len(out)-1].At
	}
}
