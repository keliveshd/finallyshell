package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"finallyshell/internal/ai"
	"finallyshell/internal/config"
	"finallyshell/internal/icons"
	"finallyshell/internal/widgets"
	"finallyshell/locales"
)

// The AI tab of the bottom panel (aipanel.go): a chat with a language
// model that answers about the session it is opened beside and, as the
// permission mode allows, runs the commands it suggests over that
// session's connection. The conversation is kept in the config
// directory (ai.Store), so it is there after a restart.
//
// The panel mirrors Netcatty's AI console: a header with the chat's
// title and the New chat button, the scrolling transcript, a banner
// asking about a command the agent wants to run, and the input line
// with the permission mode and the Send button.

// aiState is the AI tab's state.
type aiState struct {
	loaded   bool          // the sessions were read from disk
	store    *ai.Store     // where they are kept
	chat     *ai.Session   // the one shown
	sessions []*ai.Session // all of them, newest first

	input  string             // what the user is typing
	scroll ui.ScrollState     // where the transcript is scrolled
	busy   bool               // a request is running
	cancel context.CancelFunc // stops it
	stream string             // the reply as it streams in
	live   *ai.Message        // the assistant message being streamed

	// asking is the command the agent waits for an answer about, and
	// answering the channel its goroutine waits on.
	asking    string
	answering chan bool

	// shown is what the transcript shows: the saved messages, then the
	// reply as it streams.
	err      error  // why the last request failed
	saveErr  error  // why the sessions could not be saved
	notice   string // a one-line note for the user
	lastTurn int

	// The sessions in the picker, and what the user is doing to one:
	// renaming it, or asking to delete it. loading says the sessions
	// are still being read, and expanded are the messages unfolded: a
	// long command output is one text node the UI lays out every frame,
	// so it is drawn folded until it is asked for.
	loading    bool
	renaming   bool
	renameText string
	confirmDel bool
	expanded   map[int]bool

	// The options page's own state: what is typed in the key field,
	// whether a key is already kept, and the model list the provider
	// answered with. It is here, not in a local of the page, because
	// the page is a function run on every frame: a local would be empty
	// again on the next one, which is what made the key field look like
	// it took no input.
	keyInput   string
	keyProbed  bool // the store was asked whether a key is kept
	keyKept    bool // it answered that one is
	models     []string
	modelsFrom string // the provider the list was fetched for
	modelsBusy bool
	modelsErr  error

	// pending is the reply text the agent has streamed but the UI has
	// not shown yet, and flushing says a frame is already on its way to
	// show it. A provider can send deltas faster than a frame can be
	// drawn; posting one redraw per delta then queues work faster than
	// the UI thread drains it and the window stops responding, so the
	// deltas are collected and one redraw follows.
	pending  string
	flushing bool
	// thinking is the reasoning model's notes as they stream in: not the
	// reply, but the sign that the model is working, shown while nothing
	// of the reply has come.
	pendingThink string
	thinking     string
	mu           sync.Mutex // guards pending, pendingThink and flushing, written from the agent's goroutine

	// Stream health of the turn in flight, for the line shown when it
	// ends with nothing.
	streamHealth string
}

// panelMessages are the messages the transcript shows.
func (q *aiState) panelMessages() []*ai.Message {
	if q.chat == nil {
		return nil
	}
	if q.live != nil {
		return append(append([]*ai.Message(nil), q.chat.Messages...), q.live)
	}
	return q.chat.Messages
}

// aiLoading is the chat the panel draws while the sessions are read: one
// of its own each time, so that what was typed into it stays with the
// read that drew it, and the next read does not find it in the list.
func aiLoading() *ai.Session { return ai.StartSession() }

// aiStore returns the store the chats are kept in, reading them the
// first time it is asked for.
func (a *App) aiStore() *ai.Store {
	q := &a.aiUI
	if q.store == nil {
		q.store = ai.NewStore(config.Dir())
	}
	return q.store
}

// loadAI reads the chats from disk once, and picks the one shown: the
// newest, or a fresh one when there is none. The file can hold years of
// output, so it is read on a goroutine: reading it on the UI thread
// stopped every frame of the app until the disk and the decoder were
// done, which on a slow disk or a large file is a freeze at the moment
// the AI tab is opened. Until it is read the panel shows an empty chat.
func (a *App) loadAI() {
	q := &a.aiUI
	if q.loaded || q.loading {
		return
	}
	q.loading = true
	// The chat the panel is on, if the user started or picked one before
	// the read: reading must not take it away under a message being
	// typed into it, so a chat with something in it is kept, and the
	// placeholder this read draws is not.
	mine := q.chat
	// The placeholder of a read before this one is not a chat the user
	// worked in, unless they typed into it: what they typed there stays.
	if mine != nil && mine.Title == "" && len(mine.Messages) == 0 {
		mine = nil
	}
	// The panel draws while the file is read: on the chat in use, or on
	// a fresh one, and the chats read join the list around it below.
	q.chat = mine
	if q.chat == nil {
		q.chat = aiLoading()
	}
	q.sessions = []*ai.Session{q.chat}
	// What the panel drew before the read answered, in case the user
	// typed into it: the chats read join the list around it.
	drawn := q.chat
	store := a.aiStore()
	go func() {
		sessions, err := store.Load()
		a.post(func() {
			q.loading = false
			q.loaded = true
			q.saveErr = err
			if mine == nil {
				mine = drawn
			}
			if mine != nil && mine.Title == "" && len(mine.Messages) == 0 {
				mine = nil // nothing was typed into it
			}
			q.sessions = pruneAIChats(sessions, mine)
			switch {
			case mine != nil:
				q.chat = mine
				if !hasAIChat(q.sessions, mine) {
					q.sessions = append([]*ai.Session{mine}, q.sessions...)
				}
			case len(q.sessions) > 0:
				q.chat = q.sessions[0]
			default:
				q.chat = ai.StartSession()
				q.sessions = []*ai.Session{q.chat}
			}
			a.redraw()
		})
	}()
}

// hasAIChat reports whether s is one of chats.
func hasAIChat(chats []*ai.Session, s *ai.Session) bool {
	for _, c := range chats {
		if c == s {
			return true
		}
	}
	return false
}

// saveAI writes the chats to disk on a goroutine: the panel redraws
// meanwhile and says so when it fails.
func (a *App) saveAI() {
	q := &a.aiUI
	if q.chat == nil {
		return
	}
	// A chat the user opened and left without saying anything holds
	// nothing worth keeping: dropping it here is what keeps the picker
	// from filling with "New chat", "New chat (2)", "New chat (3)".
	q.sessions = pruneAIChats(q.sessions, q.chat)
	sessions := append([]*ai.Session(nil), q.sessions...)
	store := a.aiStore()
	go func() {
		err := store.Save(sessions)
		a.post(func() {
			a.aiUI.saveErr = err
			a.redraw()
		})
	}()
}

// newAIChat shows an empty chat. The chat before is kept in the list,
// unless it is empty too: pressing New chat again and again would
// otherwise pile up empty chats in the picker.
func (a *App) newAIChat() {
	q := &a.aiUI
	if q.chat != nil && len(q.chat.Messages) == 0 {
		a.aiResetView()
		a.redraw()
		return
	}
	a.stopAI()
	chat := ai.StartSession()
	q.chat = chat
	q.sessions = append([]*ai.Session{chat}, q.sessions...)
	a.aiResetView()
	a.saveAI()
	a.redraw()
}

// aiResetView clears what belongs to the chat being left: what is typed,
// the reply streaming in, the banners, and the messages unfolded there.
func (a *App) aiResetView() {
	q := &a.aiUI
	q.input = ""
	q.err = nil
	q.notice = ""
	q.stream = ""
	q.live = nil
	q.thinking = ""
	q.streamHealth = ""
	q.scroll.Y = 0
	q.expanded = nil
	q.renaming = false
	q.renameText = ""
	q.confirmDel = false
}

// aiSwitch shows s. The chat it leaves is saved; an empty one is
// dropped by saveAI, since it holds nothing worth keeping.
func (a *App) aiSwitch(s *ai.Session) {
	q := &a.aiUI
	if s == nil || s == q.chat {
		return
	}
	a.stopAI()
	q.chat = s
	a.aiResetView()
	a.saveAI()
	a.redraw()
}

// deleteAIChat removes the chat shown and shows the newest one left, or
// a fresh chat when that was the only one.
func (a *App) deleteAIChat() {
	q := &a.aiUI
	if q.chat == nil || len(q.sessions) <= 1 {
		return
	}
	a.stopAI()
	left := make([]*ai.Session, 0, len(q.sessions)-1)
	for _, s := range q.sessions {
		if s != q.chat {
			left = append(left, s)
		}
	}
	q.sessions = left
	q.chat = left[0]
	a.aiResetView()
	a.saveAI()
	a.redraw()
}

// commitAIRename keeps the title typed in the rename field, if it says
// anything; an empty field keeps the old one.
func (a *App) commitAIRename() {
	q := &a.aiUI
	q.renaming = false
	text := strings.TrimSpace(q.renameText)
	q.renameText = ""
	if q.chat != nil && text != "" && text != q.chat.Title {
		q.chat.Title = strings.Join(strings.Fields(text), " ")
		if r := []rune(q.chat.Title); len(r) > 80 {
			q.chat.Title = string(r[:80]) + "…"
		}
		a.saveAI()
	}
	a.redraw()
}

// aiChatTitle is the chat's title, or untitled when it has none.
func aiChatTitle(s *ai.Session, untitled string) string {
	if s == nil {
		return untitled
	}
	if t := strings.TrimSpace(s.Title); t != "" {
		return t
	}
	return untitled
}

// aiChatLabels labels the chats for the picker: each title, numbered
// when two share one, so that picking one picks the one clicked. by
// finds the chat a label stands for.
func aiChatLabels(sessions []*ai.Session, untitled string) ([]string, map[string]*ai.Session) {
	labels := make([]string, 0, len(sessions))
	by := make(map[string]*ai.Session, len(sessions))
	for _, s := range sessions {
		if s == nil {
			continue
		}
		title := aiChatTitle(s, untitled)
		label := title
		for n := 2; ; n++ {
			if _, taken := by[label]; !taken {
				break
			}
			label = fmt.Sprintf("%s (%d)", title, n)
		}
		labels = append(labels, label)
		by[label] = s
	}
	return labels, by
}

// pruneAIChats drops the chats with no messages, except cur: they hold
// nothing worth keeping, and the picker would otherwise fill with
// empty ones. Nothing is deleted from disk but at the next save.
func pruneAIChats(sessions []*ai.Session, cur *ai.Session) []*ai.Session {
	kept := make([]*ai.Session, 0, len(sessions))
	for _, s := range sessions {
		if s == cur || (s != nil && len(s.Messages) > 0) {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 {
		return sessions
	}
	return kept
}

// stopAI cancels the request in flight, if any, and lets the chat be
// used again.
func (a *App) stopAI() {
	q := &a.aiUI
	if q.cancel != nil {
		q.cancel()
		q.cancel = nil
	}
	q.busy = false
	if q.answering != nil {
		// A confirm still waiting is answered no: the command must not
		// run once the request is cancelled.
		select {
		case q.answering <- false:
			close(q.answering)
		default:
		}
		q.answering = nil
		q.asking = ""
	}
	q.live = nil
	q.stream = ""
}

// aiSession is the session the assistant works on: the one the panel is
// opened beside, as the other tabs' panels are, or the selected one.
func (a *App) aiSession() *Session { return a.connSession() }

// aiClient makes the provider's client from the settings, reading the
// key from the credential store, then calls then with it on the UI
// thread. It returns at once.
func (a *App) aiClient(then func(client ai.Client, model string, err error)) {
	p := ai.Get(ai.ProviderID(a.settings.AIProvider))
	if p == nil {
		p = &ai.Catalog[0]
	}
	model := a.settings.AIModel
	if model == "" {
		model = p.DefaultModel
	}
	base := a.settings.AIBaseURL
	if base == "" {
		base = p.BaseURL
	}
	style := p.Style
	id := p.ID
	a.secret(aiSecretKey(id), func(key string, ok bool) {
		if !ok || strings.TrimSpace(key) == "" {
			then(nil, model, errAINoKey{provider: p.Name})
			return
		}
		var client ai.Client
		switch style {
		case ai.StyleAnthropic:
			client = ai.NewAnthropicClient(base, key)
		case ai.StyleGoogle:
			client = ai.NewGoogleClient(base, key)
		default:
			client = ai.NewOpenAIClient(base, key)
		}
		then(client, model, nil)
	})
}

// aiSecretKey is the credential store's key of p's API key.
func aiSecretKey(p ai.ProviderID) string { return "ai/" + string(p) }

// errAIDNS is a request that failed because this machine could not
// resolve the provider's name: the one failure the user has to fix
// outside the app, so it says what to check.
type errAIDNS struct{ host string }

func (e errAIDNS) Error() string {
	host := e.host
	if host == "" {
		host = "?"
	}
	return locales.AiErrorDNS(host)
}

// aiError explains err where it can: an unresolvable name is the case
// worth a sentence, the rest is shown as it came.
func aiError(err error) error {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return errAIDNS{host: dnsErr.Name}
	}
	return err
}

// errAINoKey is the error of a chat with no API key.
type errAINoKey struct{ provider string }

func (e errAINoKey) Error() string { return locales.AiMissingKey() }

// aiMode is the permission mode the settings have.
func (a *App) aiMode() ai.PermissionMode {
	m := ai.PermissionMode(a.settings.AIPermission)
	if !m.Valid() {
		return ai.ModeObserver
	}
	return m
}

// aiPrompt is the context the agent is given with the default
// instructions: which host it is on, as the files it sees.
func (a *App) aiPrompt() string {
	s := a.aiSession()
	if s == nil || s.isNewTab() {
		return locales.AiNoSession()
	}
	var b strings.Builder
	if s.Host != nil {
		fmt.Fprintf(&b, "Session: %s (%s@%s:%d)", s.Host.Title(), s.Host.User, s.Host.Addr, s.Host.Port)
	} else if s.isLocal() {
		b.WriteString("Session: the local terminal")
	} else {
		fmt.Fprintf(&b, "Session: %s", s.label())
	}
	if s.client == nil {
		b.WriteString(" (disconnected: no command can run)")
	}
	return b.String()
}

// sendAI sends the input line to the assistant.
func (a *App) sendAI() {
	q := &a.aiUI
	text := strings.TrimSpace(q.input)
	if q.busy || text == "" {
		return
	}
	if q.chat == nil {
		q.chat = ai.StartSession()
		q.sessions = append([]*ai.Session{q.chat}, q.sessions...)
	}
	q.input = ""
	q.err = nil
	q.stream = ""
	q.thinking = ""
	q.live = &ai.Message{Role: ai.RoleAssistant, At: time.Now()}
	q.busy = true
	q.chat.Append(&ai.Message{Role: ai.RoleUser, Content: text, Done: true, At: time.Now()})
	history := ai.Messages(q.chat)
	// The user's message is in the history; the agent adds it again.
	history = history[:len(history)-1]
	a.saveAI()

	chat := q.chat
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel = cancel
	mode := a.aiMode()
	prompt := a.aiPrompt()

	// The client is read on the UI thread; the turn itself runs on a
	// goroutine of its own. Running it here would read the whole HTTP
	// stream, and wait for every confirmation, on the thread that draws:
	// the window would freeze for as long as the model talks, and a
	// confirmation could never be answered, because the frame that shows
	// it cannot run while this call is inside Run.
	var runner ai.Runner
	if s := a.aiSession(); s != nil {
		runner = &ai.SSHRunner{Client: s.client}
	}
	maxTokens := a.settings.AIMaxTokens

	a.aiClient(func(client ai.Client, model string, err error) {
		if err != nil {
			q.busy = false
			q.live = nil
			q.err = err
			a.redraw()
			return
		}
		go func() {
			ag := &ai.Agent{
				Client:      client,
				Model:       model,
				Mode:        mode,
				Context:     prompt,
				Runner:      runner,
				MaxTokens:   maxTokens,
				Temperature: 0,
				// A turn that stops advancing dumps the goroutines, or a
				// frozen window leaves nothing to read.
				Dump: func(why string) { a.AIDump(why, os.Getenv("FINALLYSHELL_AI_LOG")) },
				// Confirm asks the window and waits for the answer: the
				// UI thread is free to draw the question, because the
				// turn is not running on it.
				Confirm: func(cmd string) bool { return a.aiAskConfirm(ctx, cmd) },
			}
			ag.OnEvent = func(ev ai.Event) {
				// A delta is text: it is shown with the next frame,
				// not with a frame of its own, or a fast provider
				// queues more redraws than the window can draw.
				if ev.Kind == ai.EventDelta {
					a.pushDelta(chat, ev.Delta)
					return
				}
				if ev.Kind == ai.EventThinking {
					a.pushThinking(chat, ev.Delta)
					return
				}
				a.post(func() { a.aiEvent(chat, ev) })
			}
			msgs, runErr := ag.Run(ctx, history, text)
			health := ag.Health()
			a.post(func() {
				// The whole reply came with the last event: anything
				// still pending is a duplicate of it.
				q.mu.Lock()
				q.pending = ""
				q.pendingThink = ""
				q.flushing = false
				q.mu.Unlock()
				q.thinking = ""
				q.busy = false
				q.cancel = nil
				q.live = nil
				q.stream = ""
				q.streamHealth = health.String()
				switch {
				case errors.Is(runErr, ai.ErrNoReply):
					q.err = errors.New(locales.AiErrorNoReply(q.streamHealth))
				case runErr != nil && !errors.Is(runErr, context.Canceled):
					q.err = aiError(runErr)
				}
				ai.SetMessages(chat, msgs)
				q.scroll.Y = math.MaxFloat32
				a.saveAI()
				a.redraw()
			})
		}()
	})
}

// aiAskConfirm asks the window whether cmd may run, and reports the answer
// or false when the turn ends first. Called from the turn's goroutine: the
// question is queued with a.post, which only feeds mygo's loop, so nothing
// here waits for the UI thread to finish the frame it is running.
func (a *App) aiAskConfirm(ctx context.Context, cmd string) bool {
	q := &a.aiUI
	answer := make(chan bool, 1)
	posted := make(chan struct{})
	// takeDown clears the banner, but only while it is this question's:
	// a new one can have taken its place, and its answer is not ours to
	// cancel.
	takeDown := func() {
		a.post(func() {
			if q.answering == answer {
				q.asking, q.answering = "", nil
				a.redraw()
			}
		})
	}
	go func() {
		a.post(func() {
			// The turn can have ended while the frame was drawn: then
			// the question must not stay on the window, since nothing
			// waits for its answer any more.
			if ctx.Err() != nil {
				close(posted)
				return
			}
			q.asking = cmd
			q.answering = answer
			a.redraw()
			close(posted)
		})
	}()
	select {
	case <-posted:
	case <-ctx.Done():
		return false
	case <-time.After(confirmWait):
		a.AIDump("the confirmation never reached the window", os.Getenv("FINALLYSHELL_AI_LOG"))
		return false
	}
	select {
	case ok := <-answer:
		return ok
	case <-ctx.Done():
		takeDown()
		return false
	case <-time.After(confirmWait):
		// The window showed the question but nobody answered: the UI
		// thread is wedged, or the banner was lost. Say so, rather than
		// wait for an answer that cannot come — and take the banner
		// down, whether the window drains frames again or not, so that
		// no question is left that nothing answers.
		a.AIDump("the confirmation dialog was never answered", os.Getenv("FINALLYSHELL_AI_LOG"))
		takeDown()
		return false
	}
}

// pushDelta takes reply text from the agent's goroutine and asks for one
// frame to show it, however many deltas arrive meanwhile. Called from
// the agent's goroutine.
func (a *App) pushDelta(chat *ai.Session, text string) {
	if text == "" {
		return
	}
	q := &a.aiUI
	q.mu.Lock()
	q.pending += text
	if q.flushing {
		q.mu.Unlock()
		return
	}
	q.flushing = true
	q.mu.Unlock()
	a.post(func() { a.flushDelta(chat) })
}

// flushDelta shows the text that arrived since the last frame, and lets
// the next delta ask for another one. Runs on the UI thread.
// pushThinking shows a reasoning model's notes as they come, coalesced
// into a frame as pushDelta does.
func (a *App) pushThinking(chat *ai.Session, text string) {
	if text == "" {
		return
	}
	q := &a.aiUI
	q.mu.Lock()
	q.pendingThink += text
	if q.flushing {
		q.mu.Unlock()
		return
	}
	q.flushing = true
	q.mu.Unlock()
	a.post(func() { a.flushDelta(chat) })
}

func (a *App) flushDelta(chat *ai.Session) {
	q := &a.aiUI
	q.mu.Lock()
	text := q.pending
	q.pending = ""
	think := q.pendingThink
	q.pendingThink = ""
	q.flushing = false
	q.mu.Unlock()
	if chat != q.chat {
		return
	}
	if think != "" {
		// Only the tail is kept: what the model is doing now.
		q.thinking += think
		if n := len(q.thinking); n > aiThinkingTail {
			q.thinking = "…" + q.thinking[n-aiThinkingTail:]
		}
		a.redraw()
	}
	if text == "" {
		return
	}
	q.stream += text
	if q.live == nil {
		q.live = &ai.Message{Role: ai.RoleAssistant, At: time.Now()}
	}
	q.live.Content = q.stream
	q.scroll.Y = math.MaxFloat32
	a.redraw()
}

// aiEvent applies one step of a run to the chat.
func (a *App) aiEvent(chat *ai.Session, ev ai.Event) {
	q := &a.aiUI
	if chat != q.chat {
		return
	}
	switch ev.Kind {
	case ai.EventDelta:
		q.stream += ev.Delta
		if q.live == nil {
			q.live = &ai.Message{Role: ai.RoleAssistant, At: time.Now()}
		}
		q.live.Content = q.stream
		q.scroll.Y = math.MaxFloat32
	case ai.EventDone:
		q.stream = ev.Text
		q.lastTurn = ev.Turn
		if q.live == nil {
			q.live = &ai.Message{Role: ai.RoleAssistant, At: time.Now()}
		}
		q.live.Content = ev.Text
		q.scroll.Y = math.MaxFloat32
	case ai.EventToolStart:
		q.stream = ""
		q.live = nil
		chat.Append(&ai.Message{Role: ai.RoleTool, Content: "$ " + ev.Cmd, Done: true, At: time.Now()})
		q.scroll.Y = math.MaxFloat32
	case ai.EventToolOutput:
		if ev.Partial || len(chat.Messages) == 0 {
			return
		}
		if last := chat.Last(); last != nil && last.Role == ai.RoleTool {
			// What the conversation keeps is cut here, once: this message
			// is what every later request carries.
			last.Content = ai.ToolOutput(strings.TrimPrefix(strings.SplitN(ev.Cmd, "\n", 2)[0], "$ "), ai.ClipForHistory(ev.Output))
		}
	case ai.EventToolBlocked:
		why := ev.Text
		switch why {
		case "observer":
			why = locales.AiModeObserver()
		case "declined":
			why = locales.AiCancel()
		}
		chat.Append(&ai.Message{Role: ai.RoleTool, Content: "$ " + ev.Cmd + "\n(" + why + ")", Done: true, At: time.Now()})
	case ai.EventError:
		q.err = errors.New(ev.Text)
	}
	a.redraw()
}

// answerAI answers the command the agent asked about.
func (a *App) answerAI(run bool) {
	q := &a.aiUI
	if q.answering == nil {
		return
	}
	ch := q.answering
	q.answering = nil
	q.asking = ""
	ch <- run
	a.redraw()
}

// aiPanel is the AI tab: the chat with the assistant.
func (a *App) aiPanel(c *ui.Context) {
	a.loadAI()
	// The agent runs commands over a session's connection: a local
	// terminal has none, as the Files and Processes tabs say.
	if s := a.aiSession(); s == nil || s.isNewTab() || s.isLocal() {
		localUnavailable(c)
		return
	}
	q := &a.aiUI
	ui.Column(c.Key("ai-panel")).Grow(1).MinHeight(0).Children(func() {
		a.aiHeader(c)
		a.aiSessionsBar(c)
		if q.asking != "" {
			a.aiConfirmBanner(c)
		}
		if q.confirmDel {
			a.aiDeleteBanner(c)
		}
		if q.err != nil || q.saveErr != nil {
			a.aiErrorBanner(c)
		}
		a.aiTranscript(c)
		a.aiComposer(c)
	})
}

// aiSessionsBar is the chat picker: the chats by their titles, the chat
// shown marked, and rename and delete beside it. It is a second row, not
// the header's: the header keeps the provider and the model, which have
// nothing to do with which chat is shown.
func (a *App) aiSessionsBar(c *ui.Context) {
	q := &a.aiUI
	if q.renaming {
		ui.Row(c.Key("ai-rename")).Gap(6).Padding(2, 8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.Get("pencil")).FontSize(12).Shrink(0).TextColor(theme.TextMuted)
			field := ui.TextInput(c, &q.renameText).Grow(1).MinWidth(0).AutoFocus()
			if field.Submitted() {
				a.commitAIRename()
			}
			if ui.PrimaryButton(c, locales.Save()).Clicked() {
				a.commitAIRename()
			}
			if ui.Button(c, locales.AiCancel()).Clicked() {
				q.renaming = false
				q.renameText = ""
				a.redraw()
			}
		})
		return
	}
	labels, by := aiChatLabels(q.sessions, locales.AiUntitled())
	ui.Row(c.Key("ai-sessions")).Gap(6).Padding(2, 8).AlignItems(ui.Center).Children(func() {
		picked := ""
		if q.chat != nil {
			for label, s := range by {
				if s == q.chat {
					picked = label
					break
				}
			}
		}
		if len(labels) > 1 {
			if ui.Combobox(c, &picked, labels).Grow(1).MinWidth(0).Changed() {
				if s := by[picked]; s != nil {
					a.aiSwitch(s)
				}
			}
		} else {
			ui.Text(c, picked).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(11).TextColor(theme.TextMuted)
		}
		if widgets.IconButton(c, "pencil", locales.AiRename()).Size(20, 20).Clicked() {
			q.renaming = true
			q.renameText = aiChatTitle(q.chat, locales.AiUntitled())
			a.redraw()
		}
		if widgets.IconButton(c, "trash-2", locales.AiDelete()).Size(20, 20).Disabled(len(q.sessions) <= 1).Clicked() {
			q.confirmDel = true
			a.redraw()
		}
	})
}

// aiDeleteBanner asks again before a chat goes, since a click on the
// trash icon is easy to make by accident and the chat cannot come back.
func (a *App) aiDeleteBanner(c *ui.Context) {
	q := &a.aiUI
	ui.Row(c.Key("ai-delete")).Gap(8).Padding(4, 8).AlignItems(ui.Center).Background(theme.Danger).Children(func() {
		ui.Icon(c, icons.Get("trash-2")).FontSize(13).Shrink(0)
		ui.Text(c, fmt.Sprintf("%s「%s」?", locales.AiDeleteAsk(), aiChatTitle(q.chat, locales.AiUntitled()))).FontSize(12).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		if ui.PrimaryButton(c, locales.AiDelete()).Clicked() {
			q.confirmDel = false
			a.deleteAIChat()
		}
		if ui.Button(c, locales.AiCancel()).Clicked() {
			q.confirmDel = false
			a.redraw()
		}
	})
}

// aiHeader is the chat's title, the provider it uses and the New chat
// button.
func (a *App) aiHeader(c *ui.Context) {
	q := &a.aiUI
	p := ai.Get(ai.ProviderID(a.settings.AIProvider))
	if p == nil {
		p = &ai.Catalog[0]
	}
	model := a.settings.AIModel
	if model == "" {
		model = p.DefaultModel
	}
	ui.Row(c.Key("ai-header")).Gap(8).Padding(6, 8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.Get("bot")).FontSize(13).Shrink(0).TextColor(theme.Accent)
		title := ""
		if q.chat != nil {
			title = q.chat.Title
		}
		if title == "" {
			title = locales.TabAI()
		}
		ui.Text(c, title).SingleLine().Ellipsis("…").Grow(1).MinWidth(0).Bold()
		ui.Text(c, p.Name+" · "+model).FontSize(11).TextColor(theme.TextMuted).SingleLine()
		if q.busy {
			ui.Spinner(c)
		}
		if widgets.IconButton(c, "plus", locales.AiNewChat()).Size(22, 22).Clicked() {
			a.newAIChat()
		}
	})
}

// aiConfirmBanner asks whether to run the command the agent suggests.
func (a *App) aiConfirmBanner(c *ui.Context) {
	q := &a.aiUI
	ui.Row(c.Key("ai-confirm")).Gap(8).Padding(5, 8).AlignItems(ui.Center).Background(theme.Warning).Children(func() {
		ui.Icon(c, icons.Get("triangle-alert")).FontSize(13).Shrink(0)
		ui.Text(c, locales.AiConfirm()).FontSize(12).Shrink(0)
		ui.Text(c, q.asking).Font("monospace").FontSize(11).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		if ui.PrimaryButton(c, locales.AiRun()).Clicked() {
			a.answerAI(true)
		}
		if ui.Button(c, locales.AiCancel()).Clicked() {
			a.answerAI(false)
		}
	})
}

// aiErrorBanner says why the chat failed.
func (a *App) aiErrorBanner(c *ui.Context) {
	q := &a.aiUI
	msg := ""
	if q.err != nil {
		msg = q.err.Error()
	} else if q.saveErr != nil {
		msg = q.saveErr.Error()
	}
	ui.Row(c.Key("ai-error")).Gap(8).Padding(4, 8).AlignItems(ui.Center).Background(theme.Danger).Children(func() {
		ui.Icon(c, icons.Get("triangle-alert")).FontSize(13).Shrink(0)
		ui.Text(c, msg).FontSize(11).Grow(1).MinWidth(0).MaxLines(2)
		if widgets.IconButton(c, "x", locales.Close()).Size(20, 20).Clicked() {
			q.err = nil
			q.saveErr = nil
		}
	})
}

// What the transcript draws. The runner caps a command's output at
// OutputLimit bytes, and one text node holding a megabyte is laid out by
// the UI thread on every frame, so an answer that ran a few commands
// would make each frame slower than the last. Old messages therefore
// fold into one row, and the rest of a long message is drawn only once
// it is asked for.
const (
	aiShowMessages = 60       // messages drawn; older ones fold away
	aiShowBytes    = 16 << 10 // a message this long or shorter draws whole
	aiShowHead     = 12 << 10 // bytes of its head when it folds
	aiShowTail     = 2 << 10  // bytes of its tail when it folds
)

// aiCut cuts s at the first rune boundary at or after n bytes.
func aiCut(s string, n int) (string, string) {
	if n >= len(s) {
		return s, ""
	}
	for i := range s {
		if i >= n {
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// aiTranscript is the conversation: the user's messages, the assistant's
// replies and the commands it ran with their output.
func (a *App) aiTranscript(c *ui.Context) {
	q := &a.aiUI
	msgs := q.panelMessages()
	shown, hidden := msgs, 0
	if len(msgs) > aiShowMessages {
		hidden = len(msgs) - aiShowMessages
		shown = msgs[hidden:]
	}
	ui.Scroll(c).Grow(1).MinHeight(0).Padding(6, 8).Gap(6).TrackScroll(&q.scroll).Children(func() {
		if len(msgs) == 0 {
			a.aiEmpty(c)
			return
		}
		if hidden > 0 {
			ui.Row(c.Key("ai-older")).Padding(2, 4).Children(func() {
				ui.Text(c, locales.AiOlder(hidden)).FontSize(11).TextColor(theme.TextMuted)
			})
		}
		for i, m := range shown {
			if m == nil || strings.TrimSpace(m.Content) == "" {
				continue
			}
			a.aiMessage(c, hidden+i, m)
		}
		if q.busy && q.live == nil && q.stream == "" {
			ui.Row(c.Key("ai-thinking")).Gap(6).Padding(2, 4).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, locales.AiThinking()).FontSize(11).TextColor(theme.TextMuted)
			})
			// A reasoning model writes its notes before its reply: they
			// scroll here, so a turn that sends nothing but thinking for
			// half a minute reads as work, not as a frozen window.
			if tail := aiThinkingLine(q.thinking); tail != "" {
				ui.Text(c, tail).FontSize(11).TextColor(theme.TextMuted).Padding(2, 4)
			}
		}
	})
}

// aiEmpty is the transcript before the first message.
func (a *App) aiEmpty(c *ui.Context) {
	ui.Column(c.Key("ai-empty")).Gap(6).Padding(8, 4).Children(func() {
		ui.Text(c, locales.AiHint()).FontSize(12).TextColor(theme.TextMuted)
		p := ai.Get(ai.ProviderID(a.settings.AIProvider))
		if p == nil {
			p = &ai.Catalog[0]
		}
		ui.Text(c, fmt.Sprintf("%s · %s", p.Name, locales.AiModeObserver())).FontSize(11).TextColor(theme.TextMuted)
	})
}

// aiMessage is one message: who said it, and what it says. A message
// longer than aiShowBytes draws folded, its head and its tail, and the
// rest only once Show all is clicked: a text node the size of a
// command's whole output is laid out again every frame, and folding it
// keeps the frame short without hiding anything the user does not ask
// for.
func (a *App) aiMessage(c *ui.Context, i int, m *ai.Message) {
	q := &a.aiUI
	who, color := "", theme.TextMuted
	switch m.Role {
	case ai.RoleUser:
		who, color = locales.AiYou(), theme.Accent
	case ai.RoleAssistant:
		who, color = locales.AiAssistant(), theme.Accent
	case ai.RoleTool:
		who, color = locales.AiToolOutput(), theme.TextMuted
	}
	ui.Column(c.Key(fmt.Sprintf("ai-msg-%d", i))).Gap(2).Children(func() {
		if who != "" {
			ui.Text(c, who).FontSize(10).Bold().TextColor(color).SingleLine()
		}
		content := m.Content
		open := q.expanded[i]
		// What is drawn, and what is left out: the head alone while the
		// message folds, the whole of it once Show all is clicked.
		head, rest := content, ""
		if !open && len(content) > aiShowBytes {
			head, _ = aiCut(content, aiShowHead)
			if aiShowTail > 0 {
				_, rest = aiCut(content, len(content)-aiShowTail)
			}
		}
		style := func(el ui.Element) ui.Element {
			el = el.FontSize(12).Selectable()
			switch m.Role {
			case ai.RoleTool:
				el = el.Font("monospace").FontSize(11).TextColor(theme.TextMuted).Background(theme.Background)
			case ai.RoleUser:
				el = el.Padding(4, 8).Radius(6).Background(theme.Surface)
			}
			return el
		}
		style(ui.Text(c, head))
		if !open && len(content) > aiShowBytes {
			kb := (len(content) - aiShowHead + 1023) / 1024
			ui.Row(c.Key(fmt.Sprintf("ai-more-%d", i))).Gap(6).Padding(2, 4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.AiMore(kb)).FontSize(11).TextColor(theme.TextMuted)
				if ui.Button(c, locales.AiShowAll()).Clicked() {
					if q.expanded == nil {
						q.expanded = map[int]bool{}
					}
					q.expanded[i] = true
					a.redraw()
				}
			})
		}
		if rest != "" {
			style(ui.Text(c, rest))
		}
		if open && len(content) > aiShowBytes {
			ui.Row(c.Key(fmt.Sprintf("ai-less-%d", i))).Padding(2, 4).Children(func() {
				if ui.Button(c, locales.AiCollapse()).Clicked() {
					delete(q.expanded, i)
					a.redraw()
				}
			})
		}
	})
}

// aiComposer is the input line, the mode and the Send and Stop
// buttons.
func (a *App) aiComposer(c *ui.Context) {
	q := &a.aiUI
	modes := []string{locales.AiModeObserver(), locales.AiModeConfirm(), locales.AiModeAuto()}
	mode := max(slices.Index(modes, a.aiModeLabel()), 0)
	ui.Row(c.Key("ai-composer")).Gap(6).Padding(6, 8).AlignItems(ui.Center).Children(func() {
		if ui.Segmented(c, &mode, modes...).Changed() {
			m := []string{config.AIPermissionObserver, config.AIPermissionConfirm, config.AIPermissionAuto}[mode]
			a.changeSettings(func() { a.settings.AIPermission = m })
		}
		input := ui.TextInput(c, &q.input).Placeholder(locales.AiInputPlaceholder()).Grow(1).MinWidth(0)
		if q.busy {
			if ui.Button(c, locales.AiCancel()).Clicked() {
				a.stopAI()
				a.redraw()
			}
			return
		}
		send := ui.PrimaryButton(c, locales.AiSend()).Disabled(strings.TrimSpace(q.input) == "")
		if send.Clicked() || input.Submitted() {
			a.sendAI()
		}
	})
}

// aiModeLabel is the mode's label, for the segmented control.
func (a *App) aiModeLabel() string {
	switch a.aiMode() {
	case ai.ModeConfirm:
		return locales.AiModeConfirm()
	case ai.ModeAuto:
		return locales.AiModeAuto()
	default:
		return locales.AiModeObserver()
	}
}

// aiOptionsPage is the AI page of the options: the provider, the model,
// the base URL, the permission mode, the reply's token cap and the API
// key.
func (a *App) aiOptionsPage(c *ui.Context) {
	s := &a.settings
	ui.Fieldset(c, locales.OptionsAI(), func() {
		ui.Field(c, locales.OptionAIProvider(), func() {
			names := make([]string, len(ai.Catalog))
			for i, p := range ai.Catalog {
				names[i] = p.Name
			}
			cur := ai.Get(ai.ProviderID(s.AIProvider))
			if cur == nil {
				cur = &ai.Catalog[0]
			}
			chosen := cur.Name
			if ui.Select(c, &chosen, names).Width(220).Changed() {
				p := ai.Catalog[max(slices.Index(names, chosen), 0)]
				a.changeSettings(func() {
					s.AIProvider = string(p.ID)
					// The model and the base URL default to the
					// provider's: clear them so the new provider's
					// apply. A model list belongs to the provider it
					// came from, too.
					s.AIModel = ""
					s.AIBaseURL = ""
				})
				a.aiUI.models = nil
				a.aiUI.modelsErr = nil
				a.aiUI.modelsFrom = ""
				a.aiUI.keyProbed = false
				a.aiUI.keyKept = false
			}
		})
		ui.Field(c, locales.OptionAIModel(), func() {
			p := ai.Get(ai.ProviderID(s.AIProvider))
			placeholder := ""
			if p != nil {
				placeholder = p.DefaultModel
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				model := s.AIModel
				// Once the provider has answered with its models, the
				// field is a combobox over them: type to filter, or pick
				// from the drop-down. Before that there is nothing to
				// drop down, so it is a plain field.
				// A list belongs to the provider it came from: after a
				// switch, or a late answer for the one before, it would
				// offer another provider's models.
				models := a.aiUI.models
				if a.aiUI.modelsFrom != s.AIProvider {
					models = nil
				}
				if len(models) > 0 {
					if ui.Combobox(c, &model, models).Placeholder(placeholder).Width(320).Changed() {
						a.changeSettings(func() { s.AIModel = strings.TrimSpace(model) })
					}
				} else if ui.TextInput(c, &model).Placeholder(placeholder).Width(320).Changed() {
					a.changeSettings(func() { s.AIModel = strings.TrimSpace(model) })
				}
				label := locales.AiFetchModels()
				if a.aiUI.modelsBusy {
					label = locales.AiFetchingModels()
				}
				if ui.Button(c, label).Disabled(a.aiUI.modelsBusy).Clicked() {
					a.fetchAIModels()
				}
			})
			if err := a.aiUI.modelsErr; err != nil {
				widgets.Muted(c, err.Error()).FontSize(12)
			}
		})
		ui.Field(c, locales.OptionAIBaseURL(), func() {
			base := s.AIBaseURL
			p := ai.Get(ai.ProviderID(s.AIProvider))
			placeholder := ""
			if p != nil {
				placeholder = p.BaseURL
			}
			in := ui.TextInput(c, &base).Placeholder(placeholder).Width(320)
			if in.Changed() {
				a.changeSettings(func() { s.AIBaseURL = strings.TrimSpace(base) })
			}
		})
		ui.Field(c, locales.OptionAIKey(), func() {
			a.aiKeyField(c)
		})
		ui.Field(c, locales.OptionAIPermission(), func() {
			modes := []ai.PermissionMode{ai.ModeObserver, ai.ModeConfirm, ai.ModeAuto}
			labels := []string{locales.AiModeObserver(), locales.AiModeConfirm(), locales.AiModeAuto()}
			cur := a.aiMode()
			var on int
			for i, m := range modes {
				if m == cur {
					on = i
				}
			}
			picked := on
			ui.RadioGroup(c, func() {
				for i, l := range labels {
					ui.Radio(c, &picked, i, l)
				}
			}).Row().Gap(16)
			if picked != on {
				m := string(modes[picked])
				a.changeSettings(func() { s.AIPermission = m })
			}
		})
		ui.Field(c, locales.OptionAIMaxTokens(), func() {
			raw := ""
			if s.AIMaxTokens > 0 {
				raw = strconv.Itoa(s.AIMaxTokens)
			}
			in := ui.TextInput(c, &raw).Width(120)
			if in.Changed() {
				n, err := strconv.Atoi(strings.TrimSpace(raw))
				if err == nil && n >= 0 {
					a.changeSettings(func() { s.AIMaxTokens = n })
				}
			}
		})
		widgets.Muted(c, locales.OptionAINote()).FontSize(12)
		widgets.Muted(c, locales.OptionAIKeyNote()).FontSize(12)
	})
}

// aiKeyField is the API key: a password input whose text lives in the
// panel's state (the page redraws every frame, so a local would forget
// it), a button that saves it, and a line saying whether one is already
// kept. The key never passes through the settings: it is kept in the
// system's credential store, under the provider's own key.
func (a *App) aiKeyField(c *ui.Context) {
	q := &a.aiUI
	p := ai.Get(ai.ProviderID(a.settings.AIProvider))
	if p == nil {
		p = &ai.Catalog[0]
	}
	if a.secretsUnavailable() {
		ui.Text(c, locales.AiNoSession()).FontSize(12).TextColor(theme.TextMuted)
		return
	}
	// Ask the store once whether a key is kept, so the line under the
	// input can say so.
	if !q.keyProbed {
		q.keyProbed = true
		a.secret(aiSecretKey(p.ID), func(value string, ok bool) {
			// A save may have landed while the read was in flight: a
			// key kept is kept, whatever the read saw.
			q.keyKept = q.keyKept || (ok && strings.TrimSpace(value) != "")
			a.redraw()
		})
	}

	save := func() {
		key := strings.TrimSpace(q.keyInput)
		if key == "" {
			return
		}
		a.setSecret(aiSecretKey(p.ID), key)
		q.keyInput = ""
		q.keyKept = true
		// A new key may unlock a different model list than the one
		// fetched with the old.
		q.models = nil
		q.modelsErr = nil
		a.redraw()
	}

	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		// Enter saves, the way every other field on the page commits on
		// Enter: one path, so that a submit is not saved twice.
		ui.TextInput(c, &q.keyInput).Password().Width(320).
			Placeholder(locales.OptionAIKey()).
			OnSubmit(save)
		if ui.Button(c, locales.AiSaveKey()).Clicked() {
			save()
		}
	})
	if q.keyKept {
		widgets.Muted(c, locales.AiKeySaved()).FontSize(12)
	}
}

// errAINoModels is the answer of a provider that listed none.
type errAINoModels struct{}

func (errAINoModels) Error() string { return locales.AiModelsEmpty() }

// fetchAIModels asks the provider which models the saved key may use and
// keeps the answer in the panel's state, where the options page reads it.
// It returns at once: the request runs off the UI thread, as a chat's
// does, and redraws the page when it answers.
func (a *App) fetchAIModels() {
	q := &a.aiUI
	if q.modelsBusy {
		return
	}
	p := ai.Get(ai.ProviderID(a.settings.AIProvider))
	if p == nil {
		p = &ai.Catalog[0]
	}
	base := a.settings.AIBaseURL
	if base == "" {
		base = p.BaseURL
	}
	style, id, name := p.Style, p.ID, p.Name
	q.modelsBusy = true
	q.modelsErr = nil
	a.redraw()

	// The key typed but not saved yet counts: the answer is what the
	// user wants to see before deciding to keep it.
	ask := func(key string) {
		go func() {
			models, err := ai.ListModels(context.Background(), style, base, key)
			a.post(func() {
				q.modelsBusy = false
				q.modelsFrom = string(id)
				switch {
				case err != nil:
					q.models = nil
					q.modelsErr = aiError(err)
				case len(models) == 0:
					q.models = nil
					q.modelsErr = errAINoModels{}
				default:
					q.models = models
					q.modelsErr = nil
				}
				a.redraw()
			})
		}()
	}
	if typed := strings.TrimSpace(q.keyInput); typed != "" {
		ask(typed)
		return
	}
	a.secret(aiSecretKey(id), func(key string, ok bool) {
		if !ok || strings.TrimSpace(key) == "" {
			q.modelsBusy = false
			q.modelsErr = errAINoKey{provider: name}
			a.redraw()
			return
		}
		ask(key)
	})
}

// dumpLimit is how large dump.log may grow before it is moved aside.
const dumpLimit = 8 << 20

// AIDump writes why, and every goroutine where it waits, to dump.log — in
// dir when one is given, so that a test writes its own, or in the app's
// logs folder — then shows the file. A turn that hangs writes no crash
// log, so this is what a report of "it froze while the assistant was
// answering" can be checked against. logPath is where tracef
// (FINALLYSHELL_AI_LOG) writes, or "".
func (a *App) AIDump(why, logPath string, dir ...string) {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	folder := ""
	if len(dir) > 0 {
		folder = dir[0]
	}
	if folder == "" {
		if d, err := mygo.App.Path(mygo.PathLogs); err == nil {
			folder = d
		}
	}
	if folder == "" {
		return
	}
	path := filepath.Join(folder, "dump.log")
	// A freeze writes about a megabyte, and a freeze that repeats would
	// fill the disk: past the cap the file is moved aside once, and the
	// one before it goes.
	if st, err := os.Stat(path); err == nil && st.Size() > dumpLimit {
		_ = os.Remove(path + ".old")
		_ = os.Rename(path, path+".old")
	}
	if st, err := os.Stat(path); err == nil && st.Size() > dumpLimit {
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "\n=== %s\n%s\n%s\n", time.Now().Format(time.RFC3339), why, buf)
	if logPath != "" {
		fmt.Fprintf(f, "ai trace: %s\n", logPath)
	}
}

// How long the main thread may fail to run posted work before its goroutines
// are dumped, and how often it is asked to: long enough that a slow paint or
// a big paste is not taken for a hang, short enough to catch a freeze while
// the user is still watching it.
const (
	// aiThinkingTail is how much of a reasoning model's notes is kept for
	// the line under the spinner: enough for the last few words, not the
	// whole essay.
	aiThinkingTail = 120

	mainStall    = 15 * time.Second
	mainProbeGap = 5 * time.Second
	// maxStallDumps is how many stacks one freeze is worth: the first
	// catches it, the second says whether it is still the same wait.
	maxStallDumps = 2
	// confirmWait is how long a command waits for its confirmation before
	// the turn treats it as denied: long enough to answer a dialog, short
	// enough that a wedged window does not hang the turn all night.
	confirmWait = 5 * time.Minute
)

// WatchMainThread writes the goroutines' stacks to dump.log when the main
// thread stops running posted work. A hung window ends no process, so the
// runtime writes no crash log for one, and a report of "it froze" would
// otherwise leave nothing to read.
func (a *App) WatchMainThread() {
	go func() {
		var dumps atomic.Int64
		var round atomic.Pointer[context.Context]
		for {
			ran := make(chan struct{}, 1)
			start := time.Now()
			// round is done when this round stops waiting: the probe
			// goroutine above checks it before it tries to answer.
			roundCtx, roundDone := context.WithCancel(context.Background())
			round.Store(&roundCtx)
			// RunOnMain, not Post: the probe redraws nothing, so a
			// waiting app draws no frames it has no reason to draw. The
			// channel is buffered and the send is not blocking, so the
			// probe never waits for this goroutine, and this goroutine
			// never waits for the thread: an unbuffered one would pile
			// up a goroutine per stalled round, each waiting for a
			// thread that may never run again.
			go func() {
				mygo.RunOnMain(func() {
					dumps.Store(0)
					// The round's timer is gone by the time the thread
					// answers on the stalled path: this send then has to
					// find the round over, or the goroutine stays here.
					if c := round.Load(); c != nil && (*c).Err() == nil {
						select {
						case ran <- struct{}{}:
						default:
						}
					}
				})
			}()
			select {
			case <-ran:
			case <-time.After(mainStall):
				// Two dumps, not one: the first freeze of a turn also
				// wedges the dump, so the next round comes while the
				// thread is still stuck and shows whether the same
				// stack is still the one holding it, or whether the
				// first stack was a caller already unwound and the wait
				// is somewhere else now.
				n := dumps.Add(1)
				if n <= maxStallDumps {
					a.AIDump(fmt.Sprintf("the main thread has been wedged for over %s (dump %d of %d, stack of this goroutine at %s)",
						time.Since(start).Round(time.Second), n, maxStallDumps,
						time.Now().Format("15:04:05")), os.Getenv("FINALLYSHELL_AI_LOG"))
					// Do not wait for the thread: the next round measures
					// again, and the dump already names it.
				}
			}
			roundDone()
			time.Sleep(mainProbeGap)
		}
	}()
}

// aiThinkingLine is the last line of a reasoning model's notes, for the row
// under the spinner: one line, nowrap whitespace, ending at a word.
func aiThinkingLine(thinking string) string {
	tail := strings.TrimSpace(thinking)
	if tail == "" {
		return ""
	}
	if n := len(tail); n > aiThinkingTail {
		tail = "…" + tail[n-aiThinkingTail:]
	}
	tail = strings.Join(strings.Fields(tail), " ")
	if r := []rune(tail); len(r) > aiThinkingTail {
		tail = "…" + string(r[len(r)-aiThinkingTail:])
	}
	return tail
}
