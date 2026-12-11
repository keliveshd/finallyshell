package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"finallyshell/internal/ai"
	"finallyshell/internal/config"
	"finallyshell/locales"
)

// aiWindow draws the AI tab for a session the panel can use: the panel
// is the tabs' page, so it takes its session from the app's current one,
// and a local terminal has none. It draws the app's own view, which is
// what lets a click in the test reach the panel and redraw it.
func aiWindow(t *testing.T, a *App, s *Session) *ui.Tester {
	t.Helper()
	if s != nil {
		a.sessions = append(a.sessions, s)
		a.active = len(a.sessions) - 1
	}
	a.bottomTab = tabAI
	tt := ui.NewTester(a.View, 900, 600)
	tt.SetScale(2)
	return tt
}

// awaitAISave waits for the chats to reach the disk: a save runs on a
// goroutine, and the test's temporary folder must not be removed under
// it.
func awaitAISave(t *testing.T) {
	t.Helper()
	path := filepath.Join(config.Dir(), "ai-sessions.json")
	for i := 0; i < 500; i++ {
		if _, err := os.Stat(path); err == nil {
			time.Sleep(20 * time.Millisecond)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pickLabel is the label the picker gives the chat shown: its title,
// numbered the way it numbers the ones that share a title.
func pickLabel(q *aiState) string {
	labels, by := aiChatLabels(q.sessions, locales.AiUntitled())
	for i, s := range by {
		if s == q.chat {
			return i
		}
	}
	return labels[0]
}

// longestText is the length of the longest text the window shows.
func longestText(tt *ui.Tester) int {
	n := 0
	for _, t := range tt.Texts() {
		n = max(n, len(t))
	}
	return n
}

// hasChatTitle reports whether one of chats has title. The store makes a
// Session of its own when it reads the file, so a chat read is found by
// its title, not by the pointer of the one saved.
func hasChatTitle(chats []*ai.Session, title string) bool {
	for _, c := range chats {
		if c != nil && c.Title == title {
			return true
		}
	}
	return false
}
