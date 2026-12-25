// Package commands implements the swd command line.
package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/swarm-deploy/swd/internal/acp"
	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/console"
	"github.com/swarm-deploy/swd/internal/session"
)

// App dispatches CLI commands for one swd invocation.
type App struct {
	store            *config.Store
	sessions         *session.Manager
	in               io.Reader
	out, diagnostics io.Writer
	tty              bool
}

// New connects commands to the configured sessions and terminal streams.
func New(store *config.Store, sessions *session.Manager, in io.Reader, out, diagnostics io.Writer, tty bool) App {
	return App{store: store, sessions: sessions, in: in, out: out, diagnostics: diagnostics, tty: tty}
}

var usage = map[string]string{
	"": `swd — swarm-deploy command-line client

Usage: swd COMMAND [options]
  login        Connect through a browser
  logout       Remove local credentials
  context      List, select or show a connection
  assistant    Start the TUI, ask one question or serve ACP over stdio

Use swd COMMAND --help for details.`,
	"context":         "Usage: swd context list | current | use NAME",
	"context list":    "Usage: swd context list\nList saved installations. * marks the current context.",
	"context use":     "Usage: swd context use NAME\nSave the default connection.",
	"context current": "Usage: swd context current\nPrint the default context name.",
	"login":           "Usage: swd login --context NAME [--auth reverseProxy --provider pomerium HTTPS_URL]\nNew connections require all parameters. Sign in again with just the name.",
	"logout":          "Usage: swd logout [--context NAME]\nClear local access and the last chat. Keep browser SSO and connection settings.",
	"assistant": `Usage: swd assistant [--context NAME] [--continue | --chat ID] [--read-only] ["question"]
       swd assistant acp [options]
Use swd assistant acp --help for ACP clients. Use swd assistant -- acp to ask "acp".
Without a question, open the interactive terminal. Use /help for commands.
With a question, print only the answer. --continue uses this context's last chat.
--read-only creates restricted chats and refuses to send to writable ones.`,
}

// Run executes one command, reports errors to stderr and returns the process exit code.
func (a App) Run(ctx context.Context, args []string) int {
	err := a.execute(ctx, args)
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(a.diagnostics, "swd:", console.Plain(err.Error()))
	if errors.Is(err, assistant.ErrCancelled) || errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

func (a App) execute(ctx context.Context, args []string) error {
	command := ""
	if len(args) > 0 && args[0] != "--help" && args[0] != "-h" {
		command, args = args[0], args[1:]
		if command == "context" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			command += " " + args[0]
			args = args[1:]
		}
		if command == "assistant" && len(args) > 0 && args[0] == "acp" {
			command, args = "assistant acp", args[1:]
		}
	}
	help, ok := usage[command]
	var client acp.ACPClient
	if command == "assistant acp" {
		client, help, args = selectACPClient(args)
	} else if !ok {
		return errors.New("unknown command; see swd --help")
	}
	if command == "" || len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, _ = fmt.Fprintln(a.out, help)
		return nil
	}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var name, mode, provider, id string
	var resume, restricted bool
	if command == "login" || command == "logout" || command == "assistant" || client != nil {
		fs.StringVar(&name, "context", "", "connection")
	}
	if command == "login" {
		fs.StringVar(&mode, "auth", "", "authentication mode")
		fs.StringVar(&provider, "provider", "", "login provider")
	}
	if command == "assistant" {
		fs.StringVar(&id, "chat", "", "conversation ID")
		fs.BoolVar(&resume, "continue", false, "open last conversation")
	}
	if command == "assistant" || client != nil {
		fs.BoolVar(&restricted, "read-only", false, "require read-only access")
	}
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(a.out, help)
		return nil
	} else if err != nil {
		return errors.New(help)
	}
	empty := false
	fs.Visit(func(f *flag.Flag) {
		if f.Value.String() == "" {
			empty = true
		}
	})
	if empty {
		return errors.New(help)
	}
	switch command {
	case "assistant acp":
		if !client.ValidLaunch(name, fs.Args()) {
			return errors.New(help)
		}
	case "login", "assistant", "context use":
		if fs.NArg() > 1 {
			return errors.New(help)
		}
	default:
		if fs.NArg() != 0 {
			return errors.New(help)
		}
	}
	switch command {
	case "login":
		return a.login(ctx, name, mode, provider, fs.Arg(0))
	case "logout":
		return a.sessions.Logout(ctx, name)
	case "context use":
		if fs.NArg() != 1 || fs.Arg(0) == "" {
			return errors.New(help)
		}
		return a.useContext(ctx, fs.Arg(0))
	case "context list", "context current":
		return a.showContexts(command == "context current")
	case "assistant acp":
		return a.serveACP(ctx, name, restricted, client)
	case "assistant":
		return a.assistant(ctx, name, id, resume, restricted, fs.Arg(0), fs.NArg() == 1)
	default:
		return errors.New(help)
	}
}
