package commands

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/session"
)

type loginCommand struct {
	store                *config.Store
	sessions             *session.Manager
	out                  io.Writer
	name, mode, provider string
}

func (l *loginCommand) configure(fs *flag.FlagSet) string {
	fs.StringVar(&l.name, "context", "", "connection")
	fs.StringVar(&l.mode, "auth", "", "authentication mode")
	fs.StringVar(&l.provider, "provider", "", "login provider")
	return "Usage: swd login --context NAME [--auth reverseProxy --provider pomerium HTTPS_URL]\nNew connections require all parameters. Sign in again with just the name."
}

func (l *loginCommand) run(ctx context.Context, args []string) error {
	if len(args) > 1 {
		return errUsage
	}
	if err := config.ValidateName(l.name); err != nil {
		return err
	}
	c, err := l.store.Read()
	if err != nil {
		return err
	}
	p := c.Contexts[l.name]
	if len(args) == 1 && args[0] != "" {
		p.URL = args[0]
	}
	if l.mode != "" {
		p.Auth = l.mode
	}
	if l.provider != "" {
		p.Provider = l.provider
	}
	if p.URL == "" || p.Auth == "" || p.Provider == "" {
		return errUsage
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	if err = l.sessions.Login(ctx, l.name, p); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(l.out, "Signed in to", l.name)
	return nil
}
