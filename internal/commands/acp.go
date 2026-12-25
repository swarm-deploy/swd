package commands

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/swarm-deploy/swd/internal/acp"
	"github.com/swarm-deploy/swd/internal/session"
)

const acpHelp = `Usage: swd assistant acp [--context NAME] [--read-only]
       swd assistant acp orca [options] agent ... stdio
Connect an ACP v1 client over stdin/stdout. Sign in separately with swd login.
The selected context is fixed until exit. --read-only limits new and saved chats
to read-only mode. This command leaves swd assistant --continue unchanged.`

const orcaHelp = `Usage: swd assistant acp orca [--context NAME] [--read-only] agent [--always-approve] [--plugin-dir DIR]... stdio
In Orca's Grok Command, enter the absolute path to swd followed by:
  assistant acp orca --context stage --read-only
Orca appends agent through stdio. Its options never change the context or access mode.
Manual /compact is unsupported. Use /clear in Orca to start a new chat.`

type acpCommand struct {
	sessions   *session.Manager
	in         io.Reader
	out        io.Writer
	name       string
	restricted bool
}

func (a *acpCommand) configure(fs *flag.FlagSet) string {
	fs.StringVar(&a.name, "context", "", "connection")
	fs.BoolVar(&a.restricted, "read-only", false, "require read-only access")
	return acpHelp
}

func (a *acpCommand) run(ctx context.Context, args []string) error {
	return a.serve(ctx, args, acp.DefaultClient{})
}

type orcaCommand struct {
	acpCommand
}

func (o *orcaCommand) configure(fs *flag.FlagSet) string {
	o.acpCommand.configure(fs)
	return orcaHelp
}

func (o *orcaCommand) run(ctx context.Context, args []string) error {
	return o.serve(ctx, args, acp.OrcaClient{})
}

func (a *acpCommand) serve(ctx context.Context, args []string, client acp.ACPClient) error {
	if !client.ValidLaunch(a.name, args) {
		return errUsage
	}
	cwd, err := os.Getwd()
	if err != nil {
		return errors.New("cannot determine working directory")
	}
	s, openErr := a.sessions.Open(a.name)
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	opts := acp.Options{Cwd: cwd, ReadOnly: a.restricted, Client: client}
	return acp.Serve(ctx, a.in, a.out, opts, s, openErr)
}
