package commands

import (
	"context"
	"flag"

	"github.com/swarm-deploy/swd/internal/session"
)

type logoutCommand struct {
	sessions *session.Manager
	name     string
}

func (l *logoutCommand) configure(fs *flag.FlagSet) string {
	fs.StringVar(&l.name, "context", "", "connection")
	return "Usage: swd logout [--context NAME]\nClear local access and the last chat. Keep browser SSO and connection settings."
}

func (l *logoutCommand) run(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	return l.sessions.Logout(ctx, l.name)
}
