package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/swarm-deploy/swd/internal/config"
)

func (a App) login(ctx context.Context, name, mode, provider, address string) error {
	if err := config.ValidateName(name); err != nil {
		return err
	}
	c, err := a.store.Read()
	if err != nil {
		return err
	}
	p := c.Contexts[name]
	if address != "" {
		p.URL = address
	}
	if mode != "" {
		p.Auth = mode
	}
	if provider != "" {
		p.Provider = provider
	}
	if p.URL == "" || p.Auth == "" || p.Provider == "" {
		return errors.New(usage["login"])
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	if err = a.sessions.Login(ctx, name, p); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(a.out, "Signed in to", name)
	return nil
}
