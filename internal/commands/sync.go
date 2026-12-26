package commands

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/urfave/cli/v3"

	"github.com/swarm-deploy/swd/internal/session"
)

func (a App) syncCommand() *cli.Command {
	return &cli.Command{
		Name:        "sync",
		Usage:       "Queue a GitOps sync for the selected installation",
		Description: "Return once the server confirms the request was queued, without waiting for deployments.",
		Flags:       []cli.Flag{contextFlag()},
		Action:      a.sync,
	}
}

func (a App) sync(ctx context.Context, cmd *cli.Command) error {
	s, err := a.sessions.Open(cmd.String("context"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	if err := s.TriggerSync(ctx); err != nil {
		return session.Diagnostic(s.Name, err)
	}
	_, err = fmt.Fprintf(cmd.Writer, "GitOps sync queued for %s\n", s.Name)
	return err
}
