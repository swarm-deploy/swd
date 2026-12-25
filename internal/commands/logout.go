package commands

import (
	"context"

	"github.com/urfave/cli/v3"
)

func (a App) logoutCommand() *cli.Command {
	return &cli.Command{
		Name:        "logout",
		Usage:       "Remove local credentials and the last chat pointer",
		Description: "Keep browser SSO and connection settings.",
		Flags:       []cli.Flag{contextFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return a.sessions.Logout(ctx, cmd.String("context"))
		},
	}
}
