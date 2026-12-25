package console

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/swarm-deploy/swd/internal/assistant"
)

var (
	accent = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("44"))
	strong = lipgloss.NewStyle().Bold(true)
	muted  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	code   = lipgloss.NewStyle().Foreground(lipgloss.Color("180"))
	inline = regexp.MustCompile("`[^`]+`|\\*\\*[^*]+\\*\\*")
)

// Plain removes terminal control sequences while preserving Markdown and line breaks.
func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(strings.ReplaceAll(s, "\r\n", "\n")))
}

func line(s string) string { return strings.NewReplacer("\n", " ", "\t", " ").Replace(Plain(s)) }

func markdown(text string, width int) string {
	lines := strings.Split(strings.ReplaceAll(Plain(text), "\t", "    "), "\n")
	block := false
	for i, s := range lines {
		trimmed := strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(trimmed, "```"):
			block = !block
			lines[i] = muted.Render(trimmed)
		case block:
			lines[i] = code.Render(ansi.Hardwrap(s, width, true))
		case strings.HasPrefix(s, "#") && strings.HasPrefix(strings.TrimLeft(s, "#"), " "):
			lines[i] = strong.Render(strings.TrimLeft(s, "# "))
		default:
			if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
				s = strings.Replace(s, trimmed[:2], "• ", 1)
			}
			lines[i] = inline.ReplaceAllStringFunc(s, func(v string) string {
				if v[0] == '`' {
					return code.Render(v[1 : len(v)-1])
				}
				return strong.Render(v[2 : len(v)-2])
			})
		}
	}
	return ansi.Wrap(strings.Join(lines, "\n"), width, "")
}

func mergeActivity(prev, snapshot []assistant.Activity) []assistant.Activity {
	out := append([]assistant.Activity(nil), prev...)
	index := make(map[string]int, len(out))
	for i, a := range out {
		index[a.ID] = i
	}
	for _, a := range snapshot {
		if i, ok := index[a.ID]; ok {
			out[i] = a
			continue
		}
		index[a.ID] = len(out)
		out = append(out, a)
	}
	return out
}

func tool(i int, a assistant.Activity) string {
	title := a.Title
	if title == "" {
		title = a.Tool
	}
	duration := ""
	if a.Duration != nil {
		duration = fmt.Sprintf(" · %d ms", *a.Duration)
	}
	return fmt.Sprintf("%d. %s · %s%s", i+1, line(title), line(a.Status), duration)
}

func (m *model) renderHistory(bottom bool) {
	bottom = bottom || m.view.AtBottom()
	var b strings.Builder
	if len(m.messages) == 0 {
		b.WriteString(accent.Render("New conversation") + "\n" + muted.Render("/chats  History    /contexts  Switch    /help  Keys"))
	}
	for _, msg := range m.messages {
		label := accent.Render("Assistant")
		if msg.Role == "user" {
			label = strong.Render("You")
		} else if msg.Role == "system" {
			label = muted.Render("System")
		}
		b.WriteString(label + "\n")
		for i, a := range msg.Activity {
			b.WriteString(muted.Render(tool(i, a)) + "\n")
		}
		b.WriteString(markdown(msg.Content, m.width) + "\n\n")
	}
	m.view.SetContent(ansi.Wrap(strings.TrimSuffix(b.String(), "\n\n"), m.width, ""))
	if bottom {
		m.view.GotoBottom()
	}
}

func (m *model) layout() {
	m.view.SetWidth(m.width)
	m.input.SetWidth(max(5, m.width))
	rows := min(3, max(1, m.height/8))
	m.input.SetHeight(rows)
	m.view.SetHeight(max(1, m.height-rows-6))
}

func (m *model) menuView() string {
	rows := m.view.Height()
	var transcript string
	if m.menu == "options" && rows >= 5 {
		// Keep the question visible while choosing a follow-up.
		preview := m.view
		preview.SetHeight(rows - min(rows/2, len(m.options)+1))
		if m.view.AtBottom() {
			preview.GotoBottom()
		}
		transcript = preview.View() + "\n"
		rows -= preview.Height()
	}
	lines := []string{accent.Render("/"+m.menu) + "  ↑↓ select · Enter accept · Esc back"}
	if m.menu == "help" {
		lines = append(lines, "/new       Empty chat", "/chats     Open history", "/contexts  Switch for this session", "/options   Suggested replies", "/exit      Leave Assistant", "Ctrl+J     New line", "PgUp/Dn    Scroll", "Ctrl+C     Cancel, then stop waiting")
	} else {
		count := max(1, rows-1)
		start := max(0, m.cursor-count+1)
		for i := start; i < min(start+count, len(m.options)); i++ {
			o := m.options[i]
			text := line(o.Label) + "  " + line(o.Description)
			if i == m.cursor {
				lines = append(lines, accent.Render("› "+text))
			} else {
				lines = append(lines, "  "+text)
			}
		}
	}
	if rows == 1 && len(lines) > 1 {
		return lines[1]
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	return transcript + strings.Join(lines[:rows], "\n")
}

func (m *model) View() tea.View {
	mode := "writable"
	if m.chat.ReadOnly != nil && *m.chat.ReadOnly || m.chat.ReadOnly == nil && m.restricted {
		mode = "read-only"
	}
	id := m.chat.ID
	if id == "" {
		id = "new"
	}
	header := accent.Render(m.session.Name) + "  " + strong.Render(mode) + "  " + muted.Render(m.session.Profile.URL)
	second := "Chat  " + line(id)
	if ansi.StringWidth(header) > m.width {
		header = accent.Render(m.session.Name) + "  " + strong.Render(mode) + "  " + line(id)
		second = m.session.Profile.URL
	}
	body := m.view.View()
	if m.menu != "" {
		body = m.menuView()
	}
	status := line(m.progress)
	if m.loading {
		status = "Loading… Esc cancels"
	}
	if m.stop != nil && status == "" {
		status = "Working…"
	}
	if m.notice != "" {
		status = line(m.notice)
	}
	activity := []string{"", ""}
	for i, a := range m.activity {
		if i >= len(m.activity)-2 {
			activity[i+2-len(m.activity)] = muted.Render(tool(i, a))
		}
	}
	tips := "Enter send · Ctrl+J newline · PgUp/Dn scroll · /help · Ctrl+C exit"
	if m.stop != nil {
		tips = "Ctrl+C cancel · PgUp/Dn scroll"
	}
	if m.menu == "options" {
		tips = "Enter choose · Esc type a free reply"
	}
	screen := strings.Join([]string{header, second, body, activity[0], activity[1], status, m.input.View(), muted.Render(tips)}, "\n")
	lines := strings.Split(screen, "\n")
	for i, s := range lines {
		lines[i] = ansi.Truncate(s, m.width, "…")
	}
	v := tea.NewView(strings.Join(lines[:min(m.height, len(lines))], "\n"))
	v.AltScreen = true
	return v
}
