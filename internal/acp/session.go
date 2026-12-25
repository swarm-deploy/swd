package acp

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"

	"github.com/swarm-deploy/swd/internal/assistant"
)

func (a *agent) list(ctx context.Context, filter *string, dirs map[string]string) (object, *failure) {
	summaries, err := a.session.API.List(ctx)
	if err != nil {
		return nil, a.diagnostic("", err)
	}
	sessions := make([]object, 0, len(summaries))
	for _, s := range summaries {
		if a.restricted && (s.ReadOnly == nil || !*s.ReadOnly) {
			continue
		}
		cwd := dirs[s.ID]
		if cwd == "" {
			cwd = a.cwd
		}
		if filter != nil && filepath.Clean(*filter) != filepath.Clean(cwd) {
			continue
		}
		entry := object{"sessionId": s.ID, "cwd": cwd, "title": s.Title}
		if s.UpdatedAt != "" {
			entry["updatedAt"] = s.UpdatedAt
		}
		sessions = append(sessions, entry)
	}
	return object{"sessions": sessions}, nil
}

func (a *agent) load(ctx context.Context, id string, c *chat, stop <-chan struct{}) (object, *failure) {
	h, err := a.session.API.History(ctx, id)
	if err != nil {
		return nil, a.diagnostic(id, err)
	}
	if a.restricted && !*h.ReadOnly {
		return nil, a.diagnostic(id, assistant.ErrWritable)
	}
	c.saved, c.readOnly = true, h.ReadOnly
	var last *assistant.Message
	for i := range h.Messages {
		m := &h.Messages[i]
		if ctx.Err() != nil {
			return nil, a.diagnostic(id, ctx.Err())
		}
		switch m.Role {
		case "user":
			a.chunk(ctx, id, "user_message_chunk", m.Content)
			c.options = nil
		case "assistant":
			a.stream(id).snapshot(ctx, assistant.Reply{Activity: m.Activity})
			a.chunk(ctx, id, "agent_message_chunk", answer(m.Content, m.Selection.Options))
			c.options = m.Selection.Options
		default:
			continue
		}
		last = m
	}
	if h.Active != nil {
		h.Messages = nil
		_, failure := a.run(ctx, id, c, assistant.Turn{Chat: h, ReadOnly: a.restricted}, stop, last)
		if failure != nil {
			return nil, failure
		}
	}
	return object{}, nil
}

func (a *agent) prompt(ctx context.Context, id string, c *chat, question string, stop <-chan struct{}) (object, *failure) {
	t := assistant.Turn{Message: question, ReadOnly: a.restricted, RequestID: rand.Text()}
	if !c.saved {
		t.NewChatID = id
	} else {
		t.Chat = assistant.History{ID: id, ReadOnly: c.readOnly}
		// A reply may omit the mode. Never infer it from the launch flag.
		if a.restricted && c.readOnly == nil {
			h, err := a.session.API.History(ctx, id)
			if err != nil {
				return nil, a.diagnostic(id, err)
			}
			c.readOnly = h.ReadOnly
			t.Chat = h
		}
	}
	return a.run(ctx, id, c, t, stop, nil)
}

func (a *agent) run(ctx context.Context, id string, c *chat, t assistant.Turn, stop <-chan struct{}, last *assistant.Message) (object, *failure) {
	stream := a.stream(id)
	accept := func(r assistant.Reply) {
		if r.ID == id && (r.Status == "in_progress" || r.Status == "completed" || r.Status == "cancelled") {
			c.saved = true
			c.options = nil
			if r.ReadOnly != nil {
				c.readOnly = r.ReadOnly
			}
		}
		stream.snapshot(ctx, r)
	}
	r, err := a.session.API.Run(ctx, t, stop, accept)
	// An overlapping history snapshot can already contain the final answer.
	if last != nil && last.Role == "assistant" && sameAnswer(last, r) && (err == nil || errors.Is(err, assistant.ErrBlocked)) {
		c.options = last.Selection.Options
		return object{}, nil
	}
	accept(r)
	reason := "end_turn"
	switch {
	case errors.Is(err, assistant.ErrCancelled):
		reason = "cancelled"
	case errors.Is(err, assistant.ErrBlocked):
		reason = "refusal"
	case err != nil:
		failure := a.diagnostic(id, err)
		select {
		case <-stop:
			failure.Message = "Cancellation unconfirmed. " + failure.Message
		default:
		}
		return nil, failure
	}
	if reason != "cancelled" {
		c.options = r.Selection.Options
		a.chunk(ctx, id, "agent_message_chunk", answer(r.Answer, c.options))
	}
	return object{"stopReason": reason}, nil
}

func sameAnswer(m *assistant.Message, r assistant.Reply) bool {
	if m.Sequence != nil && r.AnswerSequence != nil {
		return *m.Sequence == *r.AnswerSequence
	}
	return m.Content == r.Answer && slices.Equal(m.Selection.Options, r.Selection.Options)
}
