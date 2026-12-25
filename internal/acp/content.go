package acp

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/swarm-deploy/swd/internal/assistant"
)

type block struct {
	Type      string
	Text      *string
	Name, URI string
}

// Orca sends /compact as a single text block, optionally followed by instructions.
func isOrcaCompact(prompt []block) bool {
	if len(prompt) != 1 || prompt[0].Type != "text" || prompt[0].Text == nil {
		return false
	}
	for word := range strings.FieldsSeq(*prompt[0].Text) {
		return strings.EqualFold(word, "/compact")
	}
	return false
}

func message(blocks []block, options []assistant.Option) (string, *failure) {
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text == nil {
				return "", invalid("Missing text")
			}
			parts = append(parts, *b.Text)
		case "resource_link":
			u, err := url.Parse(b.URI)
			if err != nil || !u.IsAbs() || b.Name == "" {
				return "", invalid("Expected a resource name and URI")
			}
			parts = append(parts, fmt.Sprintf("Resource link: %s <%s>", b.Name, b.URI))
		default:
			return "", invalid("Only text and resource_link blocks are supported")
		}
	}
	text := strings.Join(parts, "\n")
	if strings.TrimSpace(text) == "" {
		return "", invalid("Provide a non-empty prompt")
	}
	if len(options) > 0 && len(parts) == 1 && strings.HasPrefix(text, "/choose ") {
		n, err := strconv.Atoi(strings.TrimPrefix(text, "/choose "))
		if err != nil || n < 1 || n > len(options) || strings.TrimSpace(options[n-1].Value) == "" {
			return "", invalid("Choose a listed option or send a free reply")
		}
		return options[n-1].Value, nil
	}
	return text, nil
}

func answer(markdown string, options []assistant.Option) string {
	if len(options) == 0 {
		return markdown
	}
	var b strings.Builder
	if markdown != "" {
		b.WriteString(markdown)
		b.WriteString("\n\n")
	}
	b.WriteString("Reply freely or send one of these commands:")
	for i, o := range options {
		fmt.Fprintf(&b, "\n- `/choose %d` %s", i+1, o.Label)
		if o.Description != "" {
			fmt.Fprintf(&b, " — %s", o.Description)
		}
	}
	return b.String()
}

func (a *agent) chunk(ctx context.Context, id, kind, text string) {
	if text != "" {
		a.send(ctx, event{id: id, update: object{"sessionUpdate": kind, "content": object{"type": "text", "text": text}}})
	}
}

type tool struct{ name, title, status string }

type stream struct {
	agent                        *agent
	id, prefix, progress, notice string
	calls                        map[string]tool
}

func (a *agent) stream(id string) *stream {
	return &stream{agent: a, id: id, prefix: rand.Text() + ":", calls: make(map[string]tool)}
}

func (s *stream) snapshot(ctx context.Context, r assistant.Reply) {
	notice := func(text string) {
		if s.agent.notices && strings.TrimSpace(text) != "" {
			s.agent.send(ctx, event{id: s.id, update: object{"sessionUpdate": "notice", "severity": "info", "title": text}})
		}
	}
	if r.Progress != s.progress {
		notice(r.Progress)
		s.progress = r.Progress
	}
	if r.Notice != s.notice {
		notice(r.Notice)
		s.notice = r.Notice
	}
	for _, call := range r.Activity {
		current := tool{call.Tool, call.Title, call.Status}
		if current.title == "" {
			current.title = current.name
		}
		previous, seen := s.calls[call.ID]
		if seen && previous == current {
			continue
		}
		s.calls[call.ID] = current
		update := object{"sessionUpdate": "tool_call", "toolCallId": s.prefix + call.ID}
		if seen {
			update["sessionUpdate"] = "tool_call_update"
		}
		if !seen || previous.name != current.name {
			update["name"] = current.name
		}
		if !seen || previous.title != current.title {
			update["title"] = current.title
		}
		if !seen || previous.status != current.status {
			switch current.status {
			case "in_progress", "completed", "failed":
				update["status"] = current.status
			default:
				// ACP v1 has no cancelled tool status.
				update["status"] = "failed"
				if current.status == "cancelled" {
					update["title"] = current.title + " (cancelled)"
				}
			}
		}
		s.agent.send(ctx, event{id: s.id, update: update})
	}
}
