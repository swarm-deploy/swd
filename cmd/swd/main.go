// Command swd connects a terminal or a script to swarm-deploy.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"golang.org/x/term"

	"github.com/swarm-deploy/swd/internal/auth"
	"github.com/swarm-deploy/swd/internal/commands"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/session"
)

func main() {
	store, err := config.NewStore()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	manager := session.NewManager(store, http.DefaultTransport, auth.SystemBrowser{})
	tty := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	app := commands.New(store, manager, os.Stdin, os.Stdout, os.Stderr, tty)
	os.Exit(app.Run(context.Background(), os.Args[1:]))
}
