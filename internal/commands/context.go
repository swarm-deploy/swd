package commands

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swd/internal/config"
)

func (a App) useContext(ctx context.Context, name string) error {
	return a.store.Update(ctx, func(c *config.Config) error {
		if _, _, err := c.Resolve(name); err != nil {
			return err
		}
		c.Current = name
		return nil
	})
}

func (a App) showContexts(currentOnly bool) error {
	c, err := a.store.Read()
	if err != nil {
		return err
	}
	if currentOnly {
		current, _, err := c.Resolve("")
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintln(a.out, current)
		return nil
	}
	for _, n := range c.Names() {
		p := c.Contexts[n]
		marker := " "
		if n == c.Current {
			marker = "*"
		}
		_, _ = fmt.Fprintf(a.out, "%s %s\t%s\t%s/%s\n", marker, n, p.URL, p.Auth, p.Provider)
	}
	return nil
}
