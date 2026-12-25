// Package commands implements the swd command line.
package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/console"
	"github.com/swarm-deploy/swd/internal/session"
)

// App dispatches CLI commands for one swd invocation.
type App struct {
	store            *config.Store
	sessions         *session.Manager
	in               io.Reader
	out, diagnostics io.Writer
	tty              bool
}

// New connects commands to the configured sessions and terminal streams.
func New(store *config.Store, sessions *session.Manager, in io.Reader, out, diagnostics io.Writer, tty bool) App {
	return App{store: store, sessions: sessions, in: in, out: out, diagnostics: diagnostics, tty: tty}
}

const rootHelp = `swd — swarm-deploy command-line client

Usage: swd COMMAND [options]
  login        Connect through a browser
  logout       Remove local credentials
  context      List, select or show a connection
  assistant    Start the TUI, ask one question or serve ACP over stdio

Use swd COMMAND --help for details.`

// Run executes one command, reports errors to stderr and returns the process exit code.
func (a App) Run(ctx context.Context, args []string) int {
	err := a.execute(ctx, args)
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(a.diagnostics, "swd:", console.Plain(err.Error()))
	if errors.Is(err, assistant.ErrCancelled) || errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

type command interface {
	// configure registers flags and returns the command's usage text.
	configure(*flag.FlagSet) string
	run(context.Context, []string) error
}

var errUsage = errors.New("invalid arguments")

func (a App) execute(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "" || args[0] == "--help" || args[0] == "-h" {
		_, _ = fmt.Fprintln(a.out, rootHelp)
		return nil
	}
	name, args := args[0], args[1:]
	if name == "context" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = "context "+args[0], args[1:]
	}
	if name == "assistant" && len(args) > 0 && args[0] == "acp" {
		name, args = "assistant acp", args[1:]
		if len(args) > 0 && args[0] == "orca" {
			name, args = "assistant acp orca", args[1:]
		}
	}
	cmd := a.command(name)
	if cmd == nil {
		return errors.New("unknown command; see swd --help")
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	help := cmd.configure(fs)
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(a.out, help)
		return nil
	} else if err != nil {
		return errors.New(help)
	}
	empty := false
	fs.Visit(func(f *flag.Flag) {
		if f.Value.String() == "" {
			empty = true
		}
	})
	if empty {
		return errors.New(help)
	}
	err := cmd.run(ctx, fs.Args())
	if errors.Is(err, errUsage) {
		return errors.New(help)
	}
	return err
}

func (a App) command(name string) command {
	switch name {
	case "login":
		return &loginCommand{store: a.store, sessions: a.sessions, out: a.out}
	case "logout":
		return &logoutCommand{sessions: a.sessions}
	case "context":
		return contextCommand{}
	case "context list":
		return contextListCommand{store: a.store, out: a.out}
	case "context current":
		return contextCurrentCommand{store: a.store, out: a.out}
	case "context use":
		return contextUseCommand{store: a.store}
	case "assistant":
		return &assistantCommand{
			store: a.store, sessions: a.sessions, in: a.in,
			out: a.out, diagnostics: a.diagnostics, tty: a.tty,
		}
	case "assistant acp":
		return &acpCommand{sessions: a.sessions, in: a.in, out: a.out}
	case "assistant acp orca":
		return &orcaCommand{acpCommand{sessions: a.sessions, in: a.in, out: a.out}}
	default:
		return nil
	}
}
