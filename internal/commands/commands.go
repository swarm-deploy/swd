// Package commands implements the swd command line.
package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/urfave/cli/v3"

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

// Run executes one command, reports errors to stderr and returns the process exit code.
func (a App) Run(ctx context.Context, args []string) int {
	root := a.rootCommand()
	err := root.Run(ctx, append([]string{root.Name}, args...))
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(a.diagnostics, "swd:", console.Plain(err.Error()))
	if errors.Is(err, assistant.ErrCancelled) || errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

func (a App) rootCommand() *cli.Command {
	return &cli.Command{
		Name:            "swd",
		Usage:           "Connect to swarm-deploy",
		Reader:          a.in,
		Writer:          a.out,
		ErrWriter:       a.diagnostics,
		HideHelpCommand: true,
		Commands: []*cli.Command{
			a.loginCommand(),
			a.logoutCommand(),
			a.contextCommand(),
			a.syncCommand(),
			a.deploymentCommand(),
			a.serviceCommand(),
			a.assistantCommand(),
		},
		// Keep process exit and diagnostics in Run. Parser errors can include raw input.
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		OnUsageError: func(_ context.Context, cmd *cli.Command, _ error, _ bool) error {
			return usageError(cmd)
		},
		ArgValidator: noArgs,
	}
}

func usageError(cmd *cli.Command) error {
	return fmt.Errorf("invalid arguments. See %s --help", cmd.FullName())
}

func noArgs(_ context.Context, cmd *cli.Command) error {
	if cmd.Args().Present() {
		return usageError(cmd)
	}
	return nil
}

func oneArg(_ context.Context, cmd *cli.Command) error {
	if cmd.NArg() != 1 || strings.TrimSpace(cmd.Args().First()) == "" {
		return usageError(cmd)
	}
	return nil
}

func contextFlag() *cli.StringFlag {
	return &cli.StringFlag{
		Name:      "context",
		Usage:     "Use connection `NAME`",
		Validator: config.ValidateName,
		OnlyOnce:  true,
	}
}
