package commands

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/urfave/cli/v3"

	"github.com/swarm-deploy/swd/internal/acp"
)

func (a App) acpCommand() *cli.Command {
	standard, orca := acp.DefaultClient{}, acp.OrcaClient{}
	return &cli.Command{
		Name:         "acp",
		Usage:        "Serve an ACP v1 client over stdin and stdout",
		Description:  "Sign in separately with swd login. The connection is fixed until exit. ACP leaves the last terminal chat unchanged.",
		ArgValidator: validateLaunch(standard),
		Action:       a.serveACP(standard),
		Commands: []*cli.Command{
			{
				Name:        "orca",
				Usage:       "Connect Orca through its Grok slot",
				ArgsUsage:   "agent [--always-approve] [--plugin-dir DIR]... stdio",
				Description: "Orca appends the arguments from agent through stdio. Use /clear to start a new chat. Manual /compact is unsupported.",
				// Everything after agent belongs to Orca, including flag-like arguments.
				StopOnNthArg: new(1),
				ArgValidator: validateLaunch(orca),
				Action:       a.serveACP(orca),
			},
		},
	}
}

func (a App) serveACP(client acp.ACPClient) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		cwd, err := os.Getwd()
		if err != nil {
			return errors.New("cannot determine working directory")
		}
		s, openErr := a.sessions.Open(cmd.String("context"))
		ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()
		opts := acp.Options{Cwd: cwd, ReadOnly: cmd.Bool("read-only"), Client: client}
		return acp.Serve(ctx, cmd.Reader, cmd.Writer, opts, s, openErr)
	}
}

func validateLaunch(client acp.ACPClient) cli.ArgValidatorFunc {
	return func(_ context.Context, cmd *cli.Command) error {
		if !client.ValidLaunch(cmd.String("context"), cmd.Args().Slice()) {
			return usageError(cmd)
		}
		return nil
	}
}
