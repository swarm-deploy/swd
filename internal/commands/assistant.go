package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/console"
	"github.com/swarm-deploy/swd/internal/session"
)

func (a App) assistant(ctx context.Context, name, id string, resume, restricted bool, question string, hasQuestion bool) error {
	if resume && id != "" {
		return errors.New("--continue and --chat are mutually exclusive")
	}
	if hasQuestion && strings.TrimSpace(question) == "" || !hasQuestion && !a.tty {
		return errors.New("provide a question or run swd assistant in a terminal")
	}
	s, err := a.sessions.Open(name)
	if err != nil {
		return err
	}
	if resume {
		id = s.Profile.LastChat
		if id == "" {
			return errors.New("no last conversation in this context; start a new chat")
		}
	}
	if !hasQuestion {
		return console.Run(ctx, a.in, a.out, a.store, a.sessions, s, id, restricted)
	}
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	return a.ask(ctx, s, id, question, restricted, interrupts)
}

func (a App) ask(ctx context.Context, s *session.Session, id, question string, restricted bool, interrupts <-chan os.Signal) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-interrupts:
			close(stop)
		}
		select {
		case <-ctx.Done():
		case <-interrupts:
			cancel()
		}
	}()
	turn := assistant.Turn{Message: question, ReadOnly: restricted}
	if id != "" {
		h, err := s.API.History(ctx, id)
		if err != nil {
			return session.Diagnostic(s.Name, err)
		}
		turn.Chat = h
		select {
		case <-stop:
			return context.Canceled
		default:
		}
	}
	var notice string
	r, err := s.Run(ctx, turn, stop, func(r assistant.Reply) {
		if r.Notice != "" && notice != r.Notice {
			notice = r.Notice
			_, _ = fmt.Fprintln(a.diagnostics, notice)
		}
	})
	if r.Answer != "" && (err == nil || errors.Is(err, assistant.ErrBlocked)) {
		answer := console.Plain(r.Answer)
		if !strings.HasSuffix(answer, "\n") {
			answer += "\n"
		}
		if _, writeErr := io.WriteString(a.out, answer); writeErr != nil {
			return errors.New("cannot write answer")
		}
	}
	return session.Diagnostic(s.Name, err)
}
