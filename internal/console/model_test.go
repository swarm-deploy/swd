package console

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/auth/authtest"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/session"
)

func terminal(t *testing.T) *model {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, err := config.NewStore()
	require.NoError(t, err)
	manager := session.NewManager(store, http.DefaultTransport, authtest.NewMockBrowser(gomock.NewController(t)))
	return newModel(t.Context(), store, manager, &session.Session{Name: "lab", Profile: config.Profile{URL: "https://lab.invalid"}}, "", false)
}

func enter(m *model, s string) tea.Cmd {
	m.input.SetValue(s)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func TestKeyboardAndLateResults(t *testing.T) {
	m := terminal(t)
	assert.Nil(t, enter(m, " "))
	m.Update(tea.PasteMsg{Content: "猫\nВопрос"})
	m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	assert.Equal(t, "猫\nВопрос\n", m.input.Value())
	assert.Empty(t, m.messages)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, cmd)
	require.Len(t, m.messages, 1)
	epoch := m.epoch
	for _, command := range []string{"/chats", "/contexts", "/new"} {
		assert.Nil(t, enter(m, command))
		assert.Contains(t, m.notice, "Ctrl+C")
	}
	stop := m.stop
	ctrl := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	m.Update(ctrl)
	select {
	case <-stop:
	default:
		t.Fatal("missing server cancellation")
	}
	m.Update(ctrl)
	assert.Nil(t, m.stop)
	m.Update(event{epoch: epoch, final: true, reply: &assistant.Reply{ID: "late", Answer: "secret"}})
	assert.Empty(t, m.chat.ID)
	assert.NotContains(t, m.View().Content, "secret")
	m.activity = []assistant.Activity{{Title: "old activity"}}
	m.input.SetValue("draft")
	m.Update(event{epoch: m.epoch, session: &session.Session{Name: "stage", Profile: config.Profile{URL: "https://stage.invalid"}}})
	assert.Empty(t, m.activity)
	assert.Empty(t, m.messages)
	assert.Empty(t, m.input.Value())
	assert.Contains(t, m.View().Content, "stage")
	m.Update(event{epoch: epoch, history: &assistant.History{ID: "old"}})
	assert.Empty(t, m.chat.ID)
	_, cmd = m.Update(ctrl)
	require.NotNil(t, cmd)
	assert.IsType(t, tea.QuitMsg{}, cmd())
}

func TestChoiceAndHistory(t *testing.T) {
	m := terminal(t)
	selection := assistant.Selection{Options: []assistant.Option{{Label: "First", Value: "1"}, {Label: "Second", Value: "exact"}}}
	enter(m, "hello")
	m.Update(event{epoch: m.epoch, final: true, reply: &assistant.Reply{ID: "chat", Answer: "choose", Selection: selection}})
	assert.Equal(t, "options", m.menu)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	assert.Empty(t, m.menu)
	enter(m, "/options")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	assert.Equal(t, "chat", m.chat.ID)
	assert.Equal(t, "exact", m.messages[len(m.messages)-1].Content)
	m.Update(event{epoch: m.epoch, final: true, err: errors.New("network error"), reply: &assistant.Reply{}})
	assert.Contains(t, m.View().Content, "network error")
	assert.Nil(t, m.stop)
	enter(m, "/new")
	assert.Empty(t, m.chat.ID)
	assert.Empty(t, m.messages)
	m.restricted = true
	writable := false
	m.Update(event{epoch: m.epoch, history: &assistant.History{ID: "existing", ReadOnly: &writable}})
	assert.Nil(t, enter(m, "no"))
	assert.Contains(t, m.notice, "writable")
	_, cmd := m.Update(event{epoch: m.epoch, history: &assistant.History{ID: "existing", ReadOnly: &writable, Active: &assistant.Reply{ID: "existing", RequestID: "r"}}})
	assert.NotNil(t, cmd)
	assert.NotNil(t, m.stop)
}

func TestResizeAndSnapshots(t *testing.T) {
	m := terminal(t)
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 16})
	enter(m, "test")
	activity := []assistant.Activity{{ID: "a", Title: "Поиск", Status: "in_progress"}, {ID: "b", Title: "Поиск", Status: "in_progress"}}
	for range 2 {
		m.Update(event{epoch: m.epoch, reply: &assistant.Reply{ID: "x", Activity: activity, Progress: "Подождите"}})
	}
	assert.Len(t, m.activity, 2)
	assert.Contains(t, m.View().Content, "Подождите")
	duration := int64(0)
	activity[0].Duration = &duration
	activity[0].Status = "completed"
	m.Update(event{epoch: m.epoch, reply: &assistant.Reply{ID: "x", Activity: activity, Answer: strings.Repeat("### Title\n- Привет 世界 👨‍👨‍👦\n```\n  preserve  spaces\n```\n", 12)}, final: true})
	assert.Empty(t, m.activity)
	assert.Equal(t, 1, strings.Count(m.view.GetContent(), "1. Поиск"))
	assert.Equal(t, 1, strings.Count(m.view.GetContent(), "2. Поиск"))
	assert.Contains(t, m.view.GetContent(), "0 ms")
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	assert.False(t, m.view.AtBottom())
	offset := m.view.YOffset()
	m.Update(event{epoch: m.epoch, reply: &assistant.Reply{Answer: "next"}, final: true})
	assert.Equal(t, offset, m.view.YOffset())
	for _, width := range []int{32, 20, 12, 6} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 16})
		lines := strings.Split(m.View().Content, "\n")
		assert.Len(t, lines, 16)
		for _, line := range lines {
			assert.LessOrEqual(t, ansi.StringWidth(line), width)
		}
	}
}

func TestMenuAndEsc(t *testing.T) {
	m := terminal(t)
	require.NoError(t, m.store.Update(t.Context(), func(c *config.Config) error {
		c.Contexts["other"] = config.Profile{URL: "https://other.invalid", Auth: "reverseProxy", Provider: "pomerium"}
		return nil
	}))
	cmd := enter(m, "/contexts")
	require.NotNil(t, cmd)
	m.Update(cmd())
	assert.Equal(t, "contexts", m.menu)
	assert.Contains(t, m.View().Content, "other")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	assert.Empty(t, m.menu)
	cmd = enter(m, "/contexts")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(cmd())
	assert.Empty(t, m.menu)
}

func TestPlain(t *testing.T) {
	assert.Equal(t, "**yes**\n猫", Plain("\x1b]0;title\x07**yes**\r\n\x1b[31m猫\x1b[0m\x00"))
}
