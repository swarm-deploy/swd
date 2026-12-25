package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/console"
	"github.com/swarm-deploy/swd/internal/session"
)

type assistantCommand struct {
	store              *config.Store
	sessions           *session.Manager
	in                 io.Reader
	out, diagnostics   io.Writer
	tty                bool
	name, id           string
	resume, restricted bool
}

func (a *assistantCommand) configure(fs *flag.FlagSet) string {
	fs.StringVar(&a.name, "context", "", "connection")
	fs.StringVar(&a.id, "chat", "", "conversation ID")
	fs.BoolVar(&a.resume, "continue", false, "open last conversation")
	fs.BoolVar(&a.restricted, "read-only", false, "require read-only access")
	return `Usage: swd assistant [--context NAME] [--continue | --chat ID] [--read-only] ["question"]
       swd assistant acp [options]
Use swd assistant acp --help for ACP clients. Use swd assistant -- acp to ask "acp".
Without a question, open the interactive terminal. Use /help for commands.
With a question, print only the answer. --continue uses this context's last chat.
--read-only creates restricted chats and refuses to send to writable ones.`
}

func (a *assistantCommand) run(ctx context.Context, args []string) error {
	if len(args) > 1 {
		return errUsage
	}
	id := a.id
	if a.resume && id != "" {
		return errors.New("--continue and --chat are mutually exclusive")
	}
	if len(args) == 1 && strings.TrimSpace(args[0]) == "" || len(args) == 0 && !a.tty {
		return errors.New("provide a question or run swd assistant in a terminal")
	}
	s, err := a.sessions.Open(a.name)
	if err != nil {
		return err
	}
	if a.resume {
		id = s.Profile.LastChat
		if id == "" {
			return errors.New("no last conversation in this context; start a new chat")
		}
	}
	if len(args) == 0 {
		return console.Run(ctx, a.in, a.out, a.store, a.sessions, s, id, a.restricted)
	}
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	return a.ask(ctx, s, id, args[0], interrupts)
}

func (a *assistantCommand) ask(ctx context.Context, s *session.Session, id, question string, interrupts <-chan os.Signal) error {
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
	turn := assistant.Turn{Message: question, ReadOnly: a.restricted}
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
