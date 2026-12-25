package commands

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/swarm-deploy/swd/internal/config"
)

type contextCommand struct{}

func (contextCommand) configure(*flag.FlagSet) string {
	return "Usage: swd context list | current | use NAME"
}

func (contextCommand) run(context.Context, []string) error {
	return errUsage
}

type contextUseCommand struct {
	store *config.Store
}

func (contextUseCommand) configure(*flag.FlagSet) string {
	return "Usage: swd context use NAME\nSave the default connection."
}

func (c contextUseCommand) run(ctx context.Context, args []string) error {
	if len(args) != 1 || args[0] == "" {
		return errUsage
	}
	name := args[0]
	return c.store.Update(ctx, func(cfg *config.Config) error {
		if _, _, err := cfg.Resolve(name); err != nil {
			return err
		}
		cfg.Current = name
		return nil
	})
}

type contextCurrentCommand struct {
	store *config.Store
	out   io.Writer
}

func (contextCurrentCommand) configure(*flag.FlagSet) string {
	return "Usage: swd context current\nPrint the default context name."
}

func (c contextCurrentCommand) run(_ context.Context, args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	cfg, err := c.store.Read()
	if err != nil {
		return err
	}
	current, _, err := cfg.Resolve("")
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(c.out, current)
	return nil
}

type contextListCommand struct {
	store *config.Store
	out   io.Writer
}

func (contextListCommand) configure(*flag.FlagSet) string {
	return "Usage: swd context list\nList saved installations. * marks the current context."
}

func (c contextListCommand) run(_ context.Context, args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	cfg, err := c.store.Read()
	if err != nil {
		return err
	}
	for _, n := range cfg.Names() {
		p := cfg.Contexts[n]
		marker := " "
		if n == cfg.Current {
			marker = "*"
		}
		_, _ = fmt.Fprintf(c.out, "%s %s\t%s\t%s/%s\n", marker, n, p.URL, p.Auth, p.Provider)
	}
	return nil
}
