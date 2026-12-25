package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/urfave/cli/v3"
)

func (a App) loginCommand() *cli.Command {
	name := contextFlag()
	name.Required = true
	name.Usage = "Save credentials for connection `NAME` (required)"
	return &cli.Command{
		Name:        "login",
		Usage:       "Sign in through a browser",
		ArgsUsage:   "[HTTPS_URL]",
		Description: "New connections require --auth reverseProxy, --provider pomerium and an HTTPS URL. To sign in again, pass just --context NAME.",
		Flags: []cli.Flag{
			name,
			&cli.StringFlag{Name: "auth", Usage: "Authentication mode"},
			&cli.StringFlag{Name: "provider", Usage: "Login provider"},
		},
		ArgValidator: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Present() {
				return oneArg(ctx, cmd)
			}
			return nil
		},
		Action: a.login,
	}
}

func (a App) login(ctx context.Context, cmd *cli.Command) error {
	c, err := a.store.Read()
	if err != nil {
		return err
	}
	name := cmd.String("context")
	p := c.Contexts[name]
	if cmd.Args().Present() {
		p.URL = cmd.Args().First()
	}
	if cmd.IsSet("auth") {
		p.Auth = cmd.String("auth")
	}
	if cmd.IsSet("provider") {
		p.Provider = cmd.String("provider")
	}
	if p.URL == "" || p.Auth == "" || p.Provider == "" {
		return errors.New("provide --auth, --provider and an HTTPS URL for a new connection")
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	if err = a.sessions.Login(ctx, name, p); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.Writer, "Signed in to", name)
	return err
}
