// Package console presents a keyboard-driven Assistant session.
package console

import (
	"context"
	"errors"
	"io"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/session"
)

// Run owns the terminal until the program exits or the parent is cancelled.
func Run(ctx context.Context, in io.Reader, out io.Writer, store *config.Store, manager *session.Manager, s *session.Session, id string, restricted bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModel(ctx, store, manager, s, id, restricted)
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out))
	m.send = p.Send
	_, err := p.Run()
	if err != nil {
		return errors.New("terminal session interrupted")
	}
	return nil
}

type model struct {
	ctx              context.Context
	store            *config.Store
	manager          *session.Manager
	session          *session.Session
	initialID        string
	restricted       bool
	send             func(tea.Msg)
	width, height    int
	input            textarea.Model
	view             viewport.Model
	messages         []assistant.Message
	chat             assistant.History
	activity         []assistant.Activity
	progress, notice string
	menu             string
	options          []assistant.Option
	cursor           int
	epoch            int
	loading          bool
	cancel           context.CancelFunc
	stop             chan struct{}
	stopping         bool
}

// Every asynchronous result belongs to exactly one operation. Only Update
// mutates the model, including when a cancelled command returns late.
type event struct {
	epoch   int
	err     error
	session *session.Session
	history *assistant.History
	menu    string
	options []assistant.Option
	reply   *assistant.Reply
	final   bool
}

func newModel(ctx context.Context, store *config.Store, manager *session.Manager, s *session.Session, id string, restricted bool) *model {
	m := &model{ctx: ctx, store: store, manager: manager, session: s, initialID: id, restricted: restricted, width: 80, height: 24, view: viewport.New()}
	m.reset()
	return m
}

func (m *model) reset() {
	m.chat = assistant.History{}
	m.messages = nil
	m.activity = nil
	m.notice, m.progress = "", ""
	m.closeMenu()
	m.input = textarea.New()
	m.input.ShowLineNumbers = false
	m.input.Prompt = "› "
	m.input.Placeholder = "Ask Assistant or type /help"
	m.input.MaxHeight = 0
	m.input.MaxWidth = 0
	m.input.Focus()
	m.layout()
	m.renderHistory(true)
}

func (m *model) Init() tea.Cmd {
	if m.initialID != "" {
		return m.loadChat(m.initialID)
	}
	return textarea.Blink
}

func (m *model) begin() (context.Context, int) {
	m.invalidate()
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.loading = true
	m.notice = ""
	return ctx, m.epoch
}

func (m *model) invalidate() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.loading = false
	m.stop = nil
	m.stopping = false
	m.epoch++
}

func (m *model) loadChat(id string) tea.Cmd {
	ctx, epoch := m.begin()
	s := m.session
	return func() tea.Msg {
		h, err := s.API.History(ctx, id)
		if err == nil && h.Active == nil {
			err = s.Remember(ctx, h.ID)
		}
		return event{epoch: epoch, history: &h, err: err}
	}
}

func (m *model) start(message string) tea.Cmd {
	ctx, epoch := m.begin()
	m.loading = false
	m.stop = make(chan struct{})
	m.activity = nil
	m.progress = "Working…"
	m.closeMenu()
	if message != "" {
		m.messages = append(m.messages, assistant.Message{Role: "user", Content: message})
		m.renderHistory(true)
	}
	s, stop, send := m.session, m.stop, m.send
	t := assistant.Turn{Chat: m.chat, Message: message, ReadOnly: m.restricted}
	return func() tea.Msg {
		r, err := s.Run(ctx, t, stop, func(r assistant.Reply) { send(event{epoch: epoch, reply: &r}) })
		return event{epoch: epoch, reply: &r, err: err, final: true}
	}
}

func (m *model) result(e event) tea.Cmd {
	if e.epoch != m.epoch {
		return nil
	}
	if e.reply != nil {
		r := e.reply
		if assistant.ValidID(r.ID) {
			m.chat.ID = r.ID
		}
		if r.ReadOnly != nil {
			m.chat.ReadOnly = r.ReadOnly
		}
		if r.Activity != nil {
			m.activity = mergeActivity(m.activity, r.Activity)
		}
		if r.Notice != "" {
			m.notice = r.Notice
		}
		if !e.final {
			m.progress = r.Progress
			return nil
		}
		m.progress = ""
		m.chat.Active = nil
		if r.Answer != "" || len(m.activity) > 0 || len(r.Selection.Options) > 0 {
			m.messages = append(m.messages, assistant.Message{Role: "assistant", Content: r.Answer, Activity: m.activity, Selection: r.Selection})
			m.renderHistory(false)
			m.activity = nil
		}
		if e.err == nil {
			m.notice = ""
			m.offer(r.Selection)
		}
	}
	m.invalidate()
	if e.err != nil {
		m.notice = session.Diagnostic(m.session.Name, e.err).Error()
		return nil
	}
	switch {
	case e.session != nil:
		m.session = e.session
		m.reset()
	case e.history != nil:
		m.reset()
		m.chat = *e.history
		m.messages = m.chat.Messages
		m.renderHistory(true)
		if m.chat.Active != nil {
			return m.start("")
		}
		if n := len(m.messages); n > 0 {
			m.offer(m.messages[n-1].Selection)
		}
	case e.menu != "":
		if len(e.options) == 0 {
			m.notice = "No " + e.menu
			return nil
		}
		m.menu, m.options, m.cursor = e.menu, e.options, 0
	}
	return nil
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		bottom := m.view.AtBottom()
		m.width, m.height = max(1, msg.Width), max(1, msg.Height)
		m.layout()
		m.renderHistory(bottom)
		return m, nil
	case event:
		return m, m.result(msg)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			if m.stop == nil {
				m.invalidate()
				return m, tea.Quit
			}
			if m.stopping {
				m.invalidate()
				m.progress = ""
				m.chat.Active = nil
				m.activity = nil
				m.notice = "Stopped waiting locally; server status unknown. Reopen the chat to check."
				return m, nil
			}
			close(m.stop)
			m.stopping = true
			m.notice = "Requesting stop… Ctrl+C again stops local waiting"
			return m, nil
		case "esc":
			if m.loading {
				m.invalidate()
			}
			m.closeMenu()
			return m, nil
		case "pgup":
			m.view.PageUp()
			return m, nil
		case "pgdown":
			m.view.PageDown()
			return m, nil
		}
		if m.menu != "" {
			return m, m.choose(msg.String())
		}
		switch msg.String() {
		case "enter", "ctrl+m":
			return m, m.submit()
		case "ctrl+j":
			m.input.InsertString("\n")
			return m, nil
		}
	case tea.PasteMsg:
		if m.menu != "" {
			return m, nil
		}
		msg.Content = Plain(msg.Content)
		m.input.InsertString(msg.Content)
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m *model) submit() tea.Cmd {
	raw := m.input.Value()
	command := strings.TrimSpace(raw)
	if command == "" {
		m.input.Reset()
		return nil
	}
	if m.stop != nil {
		if command == "/new" || command == "/contexts" || command == "/chats" {
			m.input.Reset()
		}
		m.notice = "Wait for this reply or press Ctrl+C before sending or switching."
		return nil
	}
	if m.loading {
		m.notice = ""
		return nil
	}
	m.input.Reset()
	m.notice = ""
	switch command {
	case "/exit":
		return tea.Quit
	case "/new":
		m.invalidate()
		m.reset()
		return textarea.Blink
	case "/help":
		m.menu = "help"
		return nil
	case "/contexts", "/chats":
		return m.list(command[1:])
	case "/options":
		if n := len(m.messages); n > 0 {
			m.offer(m.messages[n-1].Selection)
		}
		if m.menu == "" {
			m.notice = "No suggested replies"
		}
		return nil
	}
	return m.question(raw)
}

func (m *model) question(text string) tea.Cmd {
	if m.restricted && m.chat.ID != "" && (m.chat.ReadOnly == nil || !*m.chat.ReadOnly) {
		m.notice = assistant.ErrWritable.Error()
		return nil
	}
	return m.start(text)
}
