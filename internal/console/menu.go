package console

import (
	tea "charm.land/bubbletea/v2"

	"github.com/swarm-deploy/swd/internal/assistant"
)

func (m *model) list(menu string) tea.Cmd {
	ctx, epoch := m.begin()
	s, store := m.session, m.store
	return func() tea.Msg {
		e := event{epoch: epoch, menu: menu}
		if menu == "contexts" {
			c, err := store.Read()
			e.err = err
			for _, name := range c.Names() {
				e.options = append(e.options, assistant.Option{Label: name, Value: name, Description: c.Contexts[name].URL})
			}
		} else {
			chats, err := s.API.List(ctx)
			e.err = err
			for _, chat := range chats {
				e.options = append(e.options, assistant.Option{Label: chat.Title, Value: chat.ID, Description: chat.ID})
			}
		}
		return e
	}
}

func (m *model) offer(s assistant.Selection) {
	if len(s.Options) > 0 {
		m.menu = "options"
		m.cursor = 0
		m.options = s.Options
	}
}

func (m *model) closeMenu() {
	m.menu = ""
	m.options = nil
	m.cursor = 0
}

func (m *model) choose(key string) tea.Cmd {
	if m.menu == "help" {
		if key == "enter" {
			m.closeMenu()
		}
		return nil
	}
	switch key {
	case "up":
		m.cursor = max(0, m.cursor-1)
	case "down":
		m.cursor = min(len(m.options)-1, m.cursor+1)
	case "enter", "ctrl+m":
		menu, value := m.menu, m.options[m.cursor].Value
		m.closeMenu()
		switch menu {
		case "chats":
			return m.loadChat(value)
		case "contexts":
			_, epoch := m.begin()
			manager := m.manager
			return func() tea.Msg {
				s, err := manager.Open(value)
				return event{epoch: epoch, session: s, err: err}
			}
		case "options":
			return m.question(value)
		}
	}
	return nil
}
