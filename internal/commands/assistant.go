package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/console"
	"github.com/swarm-deploy/swd/internal/session"
)

func (a App) assistantCommand() *cli.Command {
	return &cli.Command{
		Name:           "assistant",
		Usage:          "Chat in the terminal, ask one question or connect an ACP client",
		DefaultCommand: "chat",
		Flags: []cli.Flag{
			contextFlag(),
			&cli.BoolFlag{Name: "read-only", Usage: "Require a read-only chat", OnlyOnce: true, HideDefault: true},
		},
		Commands: []*cli.Command{
			{
				Name:                   "chat",
				Usage:                  "Open the interactive terminal (default)",
				Description:            "To ask one question from a script, use swd assistant ask QUESTION.",
				MutuallyExclusiveFlags: chatFlags(),
				Action:                 a.chat,
			},
			{
				Name:                   "ask",
				Usage:                  "Print the answer to one question",
				ArgsUsage:              "QUESTION",
				MutuallyExclusiveFlags: chatFlags(),
				ArgValidator:           oneArg,
				Action:                 a.ask,
			},
			a.acpCommand(),
		},
	}
}

func chatFlags() []cli.MutuallyExclusiveFlags {
	resume := &cli.BoolFlag{Name: "continue", Usage: "Resume the last chat in this context", HideDefault: true}
	chat := &cli.StringFlag{Name: "chat", Usage: "Open chat by `ID`", OnlyOnce: true}
	return []cli.MutuallyExclusiveFlags{
		{Category: "Choose at most one", Flags: [][]cli.Flag{{resume}, {chat}}},
	}
}

func (a App) openChat(cmd *cli.Command) (*session.Session, string, error) {
	id := cmd.String("chat")
	if cmd.IsSet("chat") && strings.TrimSpace(id) == "" {
		return nil, "", usageError(cmd)
	}
	s, err := a.sessions.Open(cmd.String("context"))
	if err != nil {
		return nil, "", err
	}
	if cmd.Bool("continue") {
		id = s.Profile.LastChat
		if id == "" {
			return nil, "", errors.New("no last conversation in this context; start a new chat")
		}
	}
	return s, id, nil
}

func (a App) chat(ctx context.Context, cmd *cli.Command) error {
	if !a.tty {
		return errors.New("interactive chat requires a terminal. Use swd assistant ask QUESTION")
	}
	s, id, err := a.openChat(cmd)
	if err != nil {
		return err
	}
	return console.Run(ctx, cmd.Reader, cmd.Writer, a.store, a.sessions, s, id, cmd.Bool("read-only"))
}

func (a App) ask(ctx context.Context, cmd *cli.Command) error {
	s, id, err := a.openChat(cmd)
	if err != nil {
		return err
	}
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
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
	turn := assistant.Turn{Message: cmd.Args().First(), ReadOnly: cmd.Bool("read-only")}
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
			_, _ = fmt.Fprintln(cmd.ErrWriter, notice)
		}
	})
	if r.Answer != "" && (err == nil || errors.Is(err, assistant.ErrBlocked)) {
		answer := console.Plain(r.Answer)
		if !strings.HasSuffix(answer, "\n") {
			answer += "\n"
		}
		if _, writeErr := io.WriteString(cmd.Writer, answer); writeErr != nil {
			return errors.New("cannot write answer")
		}
	}
	return session.Diagnostic(s.Name, err)
}
