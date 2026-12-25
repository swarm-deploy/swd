# swd

Use swarm-deploy Assistant from a terminal or a script. Build on macOS or Linux with Go 1.27.5 or later.

```sh
go build -o swd ./cmd/swd
./swd --help
```

## Connect

Replace the example URLs with your HTTPS installations. The reverse proxy must support [Pomerium Programmatic Access](https://www.pomerium.com/docs/internals/programmatic-access) and allow redirects to `127.0.0.1`. The browser and CLI must share the same loopback interface. Complete sign-in within three minutes.

```sh
./swd login --context prod --auth reverseProxy --provider pomerium https://prod.example.org/swarm
./swd login --context stage --auth reverseProxy --provider pomerium https://stage.example.org/swarm
./swd context list
./swd context use prod
./swd context current
```

The first login sets the default. A single `--context` overrides it for one invocation. Login verifies access to Assistant before saving credentials in macOS Keychain or Linux Secret Service. An unlocked credential store is required. Settings and each login's last chat ID live in `~/.config/swd/config.yaml` or `$XDG_CONFIG_HOME/swd/config.yaml`. History stays on the server.

## Chat

```sh
./swd assistant
./swd assistant --continue
./swd assistant --chat "$CHAT_ID"
```

The first question starts a chat. Use `/chats` to open history, `/new` to start fresh and `/contexts` to switch installations for this session. `--continue` reopens this client's last chat in the selected context, including a pending reply.

- **Enter** sends. **Ctrl+J** adds a line. **PgUp/PgDn** scroll.
- **↑/↓** and **Enter** select. **Esc** closes the menu so you can type a free reply. `/options` reopens suggested replies.
- **Ctrl+C** requests cancellation while busy. Press again to stop local waiting. The server may still finish.
- `/help` shows shortcuts. `/exit` or idle **Ctrl+C** exits.

## Ask once

```sh
./swd assistant --context stage --read-only "Which services are unavailable?"
./swd assistant "Why did the last deployment fail?"
./swd assistant --continue "Which stack was affected?"
```

Use `--read-only` to create restricted chats. Existing chats keep their server mode. A restricted invocation refuses to send to a writable chat.

One question prints the final Markdown answer to stdout and diagnostics to stderr. It never waits for a selection. Exit status is 0 for success, 1 for errors including blocked operations, and 130 for cancellation or interruption. A blocked operation can still return an explanatory answer.

## Sign out or renew access

```sh
./swd logout --context stage
./swd login --context stage
```

Logout removes only that context's local credentials and last chat ID. It keeps the connection settings and browser SSO. A successful replacement login also clears that context's last chat ID.
