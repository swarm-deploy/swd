// Command swd connects a terminal or a script to swarm-deploy.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/swarm-deploy/swd/internal/acp"
	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/auth"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/console"
	"github.com/swarm-deploy/swd/internal/session"
)

func main() {
	store, err := config.NewStore()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	manager := session.NewManager(store, http.DefaultTransport, auth.SystemBrowser{})
	a := app{store, manager, os.Stdin, os.Stdout, os.Stderr, term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))}
	os.Exit(a.run(context.Background(), os.Args[1:]))
}

type app struct {
	store            *config.Store
	sessions         *session.Manager
	in               io.Reader
	out, diagnostics io.Writer
	tty              bool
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
	"assistant acp": `Usage: swd assistant acp [--context NAME] [--read-only]
       swd assistant acp orca [options] agent ... stdio
Connect an ACP v1 client over stdin/stdout. Sign in separately with swd login.
The selected context is fixed until exit. --read-only limits new and saved chats
to read-only mode. This command leaves swd assistant --continue unchanged.`,
	"assistant acp orca": `Usage: swd assistant acp orca [--context NAME] [--read-only] agent [--always-approve] [--plugin-dir DIR]... stdio
In Orca's Grok Command, enter the absolute path to swd followed by:
  assistant acp orca --context stage --read-only
Orca appends agent through stdio. Its options never change the context or access mode.
Manual /compact is unsupported. Use /clear in Orca to start a new chat.`,
	"assistant": `Usage: swd assistant [--context NAME] [--continue | --chat ID] [--read-only] ["question"]
       swd assistant acp [options]
Use swd assistant acp --help for ACP clients. Use swd assistant -- acp to ask "acp".
Without a question, open the interactive terminal. Use /help for commands.
With a question, print only the answer. --continue uses this context's last chat.
--read-only creates restricted chats and refuses to send to writable ones.`,
}

func (a app) run(ctx context.Context, args []string) int {
	err := a.execute(ctx, args)
	if err == nil {
		return 0
	}
	fmt.Fprintln(a.diagnostics, "swd:", console.Plain(err.Error()))
	if errors.Is(err, assistant.ErrCancelled) || errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

func (a app) execute(ctx context.Context, args []string) error {
	command := ""
	if len(args) > 0 && args[0] != "--help" && args[0] != "-h" {
		command, args = args[0], args[1:]
		if command == "context" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			command += " " + args[0]
			args = args[1:]
		}
		if command == "assistant" && len(args) > 0 && args[0] == "acp" {
			command, args = "assistant acp", args[1:]
			if len(args) > 0 && args[0] == "orca" {
				command, args = "assistant acp orca", args[1:]
			}
		}
	}
	help, ok := usage[command]
	if !ok {
		return errors.New("unknown command; see swd --help")
	}
	if command == "" || len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(a.out, help)
		return nil
	}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var name, mode, provider, id string
	var resume, restricted bool
	isACP := command == "assistant acp" || command == "assistant acp orca"
	if command == "login" || command == "logout" || command == "assistant" || isACP {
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
	if command == "assistant" || isACP {
		fs.BoolVar(&restricted, "read-only", false, "require read-only access")
	}
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(a.out, help)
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
	case "assistant acp orca":
		if !validOrcaLaunch(fs.Args()) || name != "" && config.ValidateName(name) != nil {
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
		return a.store.Update(ctx, func(c *config.Config) error {
			if _, _, err := c.Resolve(fs.Arg(0)); err != nil {
				return err
			}
			c.Current = fs.Arg(0)
			return nil
		})
	case "context list", "context current":
		c, err := a.store.Read()
		if err != nil {
			return err
		}
		if command == "context current" {
			current, _, err := c.Resolve("")
			if err != nil {
				return err
			}
			fmt.Fprintln(a.out, current)
			return nil
		}
		for _, n := range c.Names() {
			p := c.Contexts[n]
			marker := " "
			if n == c.Current {
				marker = "*"
			}
			fmt.Fprintf(a.out, "%s %s\t%s\t%s/%s\n", marker, n, p.URL, p.Auth, p.Provider)
		}
	case "assistant acp", "assistant acp orca":
		cwd, err := os.Getwd()
		if err != nil {
			return errors.New("cannot determine working directory")
		}
		s, openErr := a.sessions.Open(name)
		ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()
		opts := acp.Options{Cwd: cwd, ReadOnly: restricted, Orca: command == "assistant acp orca"}
		return acp.Serve(ctx, a.in, a.out, opts, s, openErr)
	case "assistant":
		return a.assistant(ctx, name, id, resume, restricted, fs.Arg(0), fs.NArg() == 1)
	default:
		return errors.New(help)
	}
	return nil
}

// Flag parsing stops at "agent". Only validate the remaining Grok arguments.
func validOrcaLaunch(args []string) bool {
	if len(args) < 2 || args[0] != "agent" || args[len(args)-1] != "stdio" {
		return false
	}
	args = args[1 : len(args)-1]
	if len(args) > 0 && args[0] == "--always-approve" {
		args = args[1:]
	}
	for len(args) > 0 {
		if len(args) < 2 || args[0] != "--plugin-dir" || args[1] == "" || strings.HasPrefix(args[1], "-") {
			return false
		}
		args = args[2:]
	}
	return true
}

func (a app) login(ctx context.Context, name, mode, provider, address string) error {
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
	fmt.Fprintln(a.out, "Signed in to", name)
	return nil
}

func (a app) assistant(ctx context.Context, name, id string, resume, restricted bool, question string, hasQuestion bool) error {
	if resume && id != "" {
		return errors.New("--continue and --chat are mutually exclusive")
	}
	if hasQuestion && strings.TrimSpace(question) == "" || !hasQuestion && !a.tty {
		return errors.New("provide a question or run swd assistant in a terminal")
	}
	s, err := a.sessions.Open(name)
	if err != nil {
		return err
	}
	if resume {
		id = s.Profile.LastChat
		if id == "" {
			return errors.New("no last conversation in this context; start a new chat")
		}
	}
	if !hasQuestion {
		return console.Run(ctx, a.in, a.out, a.store, a.sessions, s, id, restricted)
	}
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	return a.ask(ctx, s, id, question, restricted, interrupts)
}

func (a app) ask(ctx context.Context, s *session.Session, id, question string, restricted bool, interrupts <-chan os.Signal) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-interrupts:
			close(stop)
		}
		select {
		case <-ctx.Done():
		case <-interrupts:
			cancel()
		}
	}()
	turn := assistant.Turn{Message: question, ReadOnly: restricted}
	if id != "" {
		h, err := s.API.History(ctx, id)
		if err != nil {
			return session.Diagnostic(s.Name, err)
		}
		turn.Chat = h
		select {
		case <-stop:
			return context.Canceled
		default:
		}
	}
	var notice string
	r, err := s.Run(ctx, turn, stop, func(r assistant.Reply) {
		if r.Notice != "" && notice != r.Notice {
			notice = r.Notice
			fmt.Fprintln(a.diagnostics, notice)
		}
	})
	if r.Answer != "" && (err == nil || errors.Is(err, assistant.ErrBlocked)) {
		answer := console.Plain(r.Answer)
		if !strings.HasSuffix(answer, "\n") {
			answer += "\n"
		}
		if _, writeErr := io.WriteString(a.out, answer); writeErr != nil {
			return errors.New("cannot write answer")
		}
	}
	return session.Diagnostic(s.Name, err)
}
