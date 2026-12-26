package commands

import (
	"context"
	"fmt"

	"github.com/urfave/cli/v3"

	"github.com/swarm-deploy/swd/internal/config"
)

func (a App) contextCommand() *cli.Command {
	return &cli.Command{
		Name:  "context",
		Usage: "Manage saved connections",
		Commands: []*cli.Command{
			{Name: "list", Usage: "List connections and mark the default with *", Action: a.listContexts},
			{Name: "current", Usage: "Print the default connection name", Action: a.currentContext},
			{Name: "use", Usage: "Set the default connection", ArgsUsage: "NAME", ArgValidator: oneArg, Action: a.useContext},
		},
	}
}

func (a App) useContext(ctx context.Context, cmd *cli.Command) error {
	name := cmd.Args().First()
	return a.store.Update(ctx, func(cfg *config.Config) error {
		if _, _, err := cfg.Resolve(name); err != nil {
			return err
		}
		cfg.Current = name
		return nil
	})
}

func (a App) currentContext(_ context.Context, cmd *cli.Command) error {
	cfg, err := a.store.Read()
	if err != nil {
		return err
	}
	current, _, err := cfg.Resolve("")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.Writer, current)
	return err
}

func (a App) listContexts(_ context.Context, cmd *cli.Command) error {
	cfg, err := a.store.Read()
	if err != nil {
		return err
	}
	for _, n := range cfg.Names() {
		p := cfg.Contexts[n]
		marker := " "
		if n == cfg.Current {
			marker = "*"
		}
		mode := p.Auth
		if p.Provider != "" {
			mode += "/" + p.Provider
		}
		if _, err := fmt.Fprintf(cmd.Writer, "%s %s\t%s\t%s\n", marker, n, p.URL, mode); err != nil {
			return err
		}
	}
	return nil
}
