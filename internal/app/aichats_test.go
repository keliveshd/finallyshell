package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"finallyshell/internal/ai"
	"finallyshell/locales"
)

// A chat that was never used holds nothing: opening one and leaving it
// must not fill the picker with "New chat", "New chat (2)".
func TestAIChatsKeepOnlyWhatWasSaid(t *testing.T) {
	a, _ := testApp(t)
	q := &a.aiUI
	q.loaded, q.loading = true, false
	first := ai.StartSession()
	q.chat, q.sessions = first, []*ai.Session{first}

	// Pressing New chat on a chat that says nothing keeps that one: two
	// clicks must not leave two empty chats in the picker.
	a.newAIChat()
	if q.chat != first {
		t.Fatal("New chat on an empty chat opened another one")
	}
	if len(q.sessions) != 1 {
		t.Fatalf("sessions = %d after New chat on an empty chat", len(q.sessions))
	}

	// Once it says something New chat opens one, and the chat with the
	// message stays behind it.
	first.Messages = append(first.Messages, &ai.Message{Role: ai.RoleUser, Content: "how much disk is left?"})
	first.Title = "Disk"
	a.newAIChat()
	if q.chat == first {
		t.Fatal("New chat did not open a new chat")
	}
	if len(q.sessions) != 2 || q.sessions[1] != first {
		t.Fatalf("sessions = %d, the chat with a message kept: %v", len(q.sessions), q.sessions[1] == first)
	}
	// The new one is empty and goes with the next save; the one with a
	// message stays.
	if kept := pruneAIChats(q.sessions, first); len(kept) != 1 || kept[0] != first {
		t.Fatalf("prune kept %d chats", len(kept))
	}
	awaitAISave(t)

}

// The picker labels chats by title, numbering the ones that share one,
// and each label finds its chat.
func TestAIChatLabelsNumberDuplicates(t *testing.T) {
	one := ai.StartSession()
	two := ai.StartSession()
	untitled := ai.StartSession()
	one.Title, two.Title = "Disk", "Disk"
	labels, by := aiChatLabels([]*ai.Session{one, two, untitled}, "New chat")
	want := []string{"Disk", "Disk (2)", "New chat"}
	if len(labels) != len(want) {
		t.Fatalf("labels = %v, want %v", labels, want)
	}
	for i := range want {
		if labels[i] != want[i] {
			t.Fatalf("labels = %v, want %v", labels, want)
		}
	}
	if by["Disk"] != one || by["Disk (2)"] != two || by["New chat"] != untitled {
		t.Fatal("a label does not find its chat")
	}
}

// The picker shows the chats, and picking another one shows it: the
// title of the chat shown, its rename button, and the one left out
// folded away from the transcript.
func TestAISessionsBarSwitches(t *testing.T) {
	a, _ := testApp(t)
	s := demoSession(a, "box", "10.0.0.9")
	first := ai.StartSession()
	first.Title = "Diskspace"
	first.Messages = append(first.Messages, &ai.Message{Role: ai.RoleUser, Content: "df -h"})
	second := ai.StartSession()
	second.Title = "Logs"
	second.Messages = append(second.Messages, &ai.Message{Role: ai.RoleUser, Content: "tail"})
	q := &a.aiUI
	q.loaded, q.loading = true, false
	q.sessions = []*ai.Session{second, first}
	q.chat = second

	tt := aiWindow(t, a, s)
	tt.Frame()
	if !tt.HasText(pickLabel(q)) {
		t.Fatalf("the picker does not show %q, the label of the chat shown", pickLabel(q))
	}

	a.aiSwitch(first)
	tt.Frame()
	if q.chat != first {
		t.Fatal("aiSwitch did not show the other chat")
	}
	if !tt.HasText(pickLabel(q)) {
		t.Fatalf("the picker does not show %q, the title of the chat now shown", pickLabel(q))
	}
	if !tt.HasText("df -h") {
		t.Fatal("the transcript does not show the messages of the chat now shown")
	}
	if tt.HasText("tail") {
		t.Fatal("the transcript still shows the chat left")
	}
	if q.expanded != nil {
		t.Error("the unfolded messages of the chat left are still unfolded")
	}
}

// Deleting the chat shown shows the one left; the last chat cannot be
// deleted, so the panel always has one.
func TestAIDeleteChat(t *testing.T) {
	a, _ := testApp(t)
	first := ai.StartSession()
	first.Messages = append(first.Messages, &ai.Message{Role: ai.RoleUser, Content: "one"})
	second := ai.StartSession()
	second.Messages = append(second.Messages, &ai.Message{Role: ai.RoleUser, Content: "two"})
	q := &a.aiUI
	q.loaded, q.loading = true, false
	q.sessions = []*ai.Session{second, first}
	q.chat = second

	a.deleteAIChat()
	if q.chat != first || len(q.sessions) != 1 {
		t.Fatalf("after the delete, the chat shown is the one left: %v, %d sessions", q.chat == first, len(q.sessions))
	}
	a.deleteAIChat()
	if len(q.sessions) != 1 || q.chat != first {
		t.Fatal("the last chat was deleted")
	}
	awaitAISave(t)
}

// Renaming keeps what was typed, trimmed, and drops an empty one.
func TestAIRenameChat(t *testing.T) {
	a, _ := testApp(t)
	chat := ai.StartSession()
	q := &a.aiUI
	q.loaded, q.loading = true, false
	q.chat, q.sessions = chat, []*ai.Session{chat}

	q.renaming, q.renameText = true, "  Disk   space  "
	a.commitAIRename()
	if chat.Title != "Disk space" {
		t.Fatalf("title = %q", chat.Title)
	}
	q.renaming, q.renameText = true, "   "
	a.commitAIRename()
	if chat.Title != "Disk space" {
		t.Fatalf("an empty rename changed the title to %q", chat.Title)
	}
	if q.renaming {
		t.Fatal("the rename field is still open")
	}
	awaitAISave(t)
}

// A command's output reaches a megabyte; a message that large draws
// folded, so the UI does not lay out a megabyte of text on every frame,
// and Show all draws the rest.
func TestAILongMessageDrawsFolded(t *testing.T) {
	a, _ := testApp(t)
	s := demoSession(a, "box", "10.0.0.9")
	chat := ai.StartSession()
	var b strings.Builder
	for b.Len() < 200<<10 {
		b.WriteString("line of a command's output, as a command prints it\n")
	}
	big := b.String()
	chat.Messages = append(chat.Messages, &ai.Message{Role: ai.RoleTool, Content: big})
	q := &a.aiUI
	q.loaded, q.loading = true, false
	q.chat, q.sessions = chat, []*ai.Session{chat}

	tt := aiWindow(t, a, s)
	tt.Frame()
	// Folded, the window holds the head and the tail, not the whole.
	if got := longestText(tt); got > aiShowHead+aiShowTail+1024 {
		t.Fatalf("a text of %d bytes was drawn, folded is at most %d", got, aiShowHead+aiShowTail)
	}
	if _, ok := tt.Find(locales.AiShowAll()); !ok {
		t.Fatalf("the folded message offers no way to see it all: %v", tt.Texts())
	}

	q.expanded = map[int]bool{0: true}
	tt.Frame()
	if !tt.HasText(big) {
		t.Fatal("Show all did not draw the whole message")
	}
	if !tt.HasText(locales.AiCollapse()) {
		t.Fatalf("the drawn message offers no way to fold it again: %v", tt.Texts())
	}
}

// The transcript draws the messages worth drawing and says how many
// older ones it folded away: a chat of years of output must not put
// every message into one frame.
func TestAITranscriptFoldsOlderMessages(t *testing.T) {
	a, _ := testApp(t)
	s := demoSession(a, "box", "10.0.0.9")
	chat := ai.StartSession()
	for i := range 200 {
		chat.Messages = append(chat.Messages, &ai.Message{Role: ai.RoleUser, Content: "message " + strconv.Itoa(i)})
	}
	q := &a.aiUI
	q.loaded, q.loading = true, false
	q.chat, q.sessions = chat, []*ai.Session{chat}

	tt := aiWindow(t, a, s)
	tt.Frame()
	if tt.HasText("message 0") {
		t.Fatal("the oldest message was drawn")
	}
	if want := locales.AiOlder(200 - aiShowMessages); !tt.HasText(want) {
		t.Fatalf("the transcript does not say %q: %v", want, tt.Texts())
	}
	if !tt.HasText("message 199") {
		t.Fatal("the newest message was not drawn")
	}
}

// The sessions are read on a goroutine: the panel draws at once, and the
// chats arrive when the file has been read, so a large one does not stop
// every frame of the app while it is decoded.
func TestAILoadsOffTheUIThread(t *testing.T) {
	a, p := testApp(t)
	s := demoSession(a, "box", "10.0.0.9")
	chat := ai.StartSession()
	chat.Title = "kept"
	chat.Messages = append(chat.Messages, &ai.Message{Role: ai.RoleUser, Content: "hello"})
	if err := a.aiStore().Save([]*ai.Session{chat}); err != nil {
		t.Fatal(err)
	}

	q := &a.aiUI
	a.loadAI()
	if q.loaded {
		t.Fatal("loadAI returned with the chats already read")
	}
	if !q.loading {
		t.Fatal("loadAI does not say the chats are being read")
	}
	// The panel draws meanwhile, on a chat of its own.
	tt := aiWindow(t, a, s)
	tt.Frame()

	p.until(t, "the chats read", func() bool { return a.aiUI.loaded })
	if got := a.aiUI.chat.Title; got != "kept" {
		t.Fatalf("the chat read is %q", got)
	}
	tt.Frame()
	if !tt.HasText("kept") || !tt.HasText("hello") {
		t.Fatal("the panel does not show the chat read")
	}
}

// The watcher does not pile up goroutines while the main thread is
// wedged: each round's probe gives up instead of waiting for it, so a
// freeze costs no memory.
func TestWatchMainThreadDoesNotLeak(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the stall")
	}
	a, _ := testApp(t)
	t.Setenv("FINALLYSHELL_AI_LOG", filepath.Join(t.TempDir(), "dump.log"))
	base := runtime.NumGoroutine()
	a.WatchMainThread()
	// mygo's main thread never runs in a test, so every round stalls:
	// an unbuffered probe would leave four goroutines waiting per round.
	time.Sleep(mainProbeGap*2 + mainStall*2)
	if got, limit := runtime.NumGoroutine(), base+8; got > limit {
		t.Fatalf("%d goroutines after two stalled rounds, %d before", got, base)
	}
}

// The dump log is where a freeze leaves something to read.
func TestAIDumpLogPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dump.log")
	a, _ := testApp(t)
	a.AIDump("a wedge", path, filepath.Dir(path))
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "a wedge") {
		t.Fatalf("dump.log says %q", body)
	}
}

// Reading the chats must not take away the one a message is being
// typed into: a chat started, or picked, while the file is read stays
// the one shown, and the chats read join the list.
func TestAILoadKeepsChatStartedMeanwhile(t *testing.T) {
	a, p := testApp(t)
	saved := ai.StartSession()
	saved.Title = "on disk"
	saved.Messages = append(saved.Messages, &ai.Message{Role: ai.RoleUser, Content: "from the file"})
	if err := a.aiStore().Save([]*ai.Session{saved}); err != nil {
		t.Fatal(err)
	}

	// The app read the chats when it started, before this test wrote any:
	// ask for another read, as a panel opening again does.
	q := &a.aiUI
	q.loaded, q.loading = false, false
	a.loadAI()
	// What the panel drew before the read answered: the placeholder the
	// user types into.
	if placeholder := q.chat; placeholder == nil {
		t.Fatal("loadAI drew no chat to type into")
	}
	// The user types into a chat of their own before the file is read.
	q.chat.Messages = append(q.chat.Messages, &ai.Message{Role: ai.RoleUser, Content: "typed meanwhile"})
	mine := q.chat

	p.until(t, "the chats read", func() bool { return q.loaded })
	if q.chat != mine {
		for i, c := range q.sessions {
			t.Logf("session %d: title=%q msgs=%d", i, c.Title, len(c.Messages))
		}
		t.Fatalf("the chat being typed into was replaced by the one read: chat=%q list=%d", q.chat.Title, len(q.sessions))
	}
	if !hasChatTitle(q.sessions, "on disk") {
		t.Fatal("the chat read was dropped")
	}
	if !hasAIChat(q.sessions, mine) || q.sessions[0] != mine {
		t.Fatal("the chat typed into is not at the top of the picker")
	}
}

// The delete asks again, and Cancel leaves the chat alone: a click on
// the bin is a click away from the transcript.
func TestAIDeleteAsksAgain(t *testing.T) {
	a, _ := testApp(t)
	s := demoSession(a, "box", "10.0.0.9")
	one := ai.StartSession()
	one.Messages = append(one.Messages, &ai.Message{Role: ai.RoleUser, Content: "one"})
	two := ai.StartSession()
	two.Messages = append(two.Messages, &ai.Message{Role: ai.RoleUser, Content: "two"})
	q := &a.aiUI
	q.loaded, q.loading = true, false
	q.chat, q.sessions = two, []*ai.Session{two, one}
	q.confirmDel = true

	tt := aiWindow(t, a, s)
	tt.Frame()
	if !tt.HasText(locales.AiDeleteAsk()) {
		t.Fatalf("the banner does not ask: %v", tt.Texts())
	}
	if _, ok := tt.Find(locales.AiCancel()); !ok {
		t.Fatal("the banner offers no Cancel")
	}
	// Cancel closes the banner and keeps the chat.
	if err := tt.Click(locales.AiCancel()); err != nil {
		t.Fatal(err)
	}
	if q.confirmDel || len(q.sessions) != 2 {
		t.Fatalf("Cancel left confirmDel=%v and %d chats", q.confirmDel, len(q.sessions))
	}
}
