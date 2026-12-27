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
	name.Usage = "Save connection `NAME` (required)"
	return &cli.Command{
		Name:        "login",
		Usage:       "Verify and save a connection",
		ArgsUsage:   "[URL]",
		Description: "Use --auth none for direct access, --auth cookie to enter one or more session cookies (name=value; name2=value2) on stdin, or --auth reverseProxy --provider pomerium for browser sign-in. Credentials require HTTPS. To reconnect, pass just --context NAME.",
		Flags: []cli.Flag{
			name,
			&cli.StringFlag{Name: "auth", Usage: "Authentication mode (none, cookie or reverseProxy)"},
			&cli.StringFlag{Name: "provider", Usage: "Login provider for reverseProxy (pomerium)"},
			&cli.BoolFlag{Name: "insecure", Usage: "Allow plaintext HTTP with --auth none (TLS certificates are still verified)", OnlyOnce: true, HideDefault: true},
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
		// A replacement URL needs its own opt-in to plaintext HTTP.
		p.Insecure = false
	}
	if cmd.IsSet("auth") && p.Auth != cmd.String("auth") {
		p.Provider = ""
		p.Insecure = false
		p.Auth = cmd.String("auth")
	}
	if cmd.IsSet("provider") {
		p.Provider = cmd.String("provider")
	}
	if cmd.IsSet("insecure") {
		p.Insecure = cmd.Bool("insecure")
	}
	if p.URL == "" {
		return errors.New("provide an installation URL for a new connection")
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	if err = a.sessions.Login(ctx, name, p, a.readSecret); err != nil {
		return err
	}
	message := "Signed in to"
	if p.Auth == "none" {
		message = "Connected to"
	}
	_, err = fmt.Fprintln(cmd.Writer, message, name)
	return err
}
