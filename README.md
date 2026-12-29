# swd

Inspect deployments and live services, trigger a GitOps sync or use swarm-deploy Assistant from a terminal or script. You can also use Assistant through an ACP client. Build on macOS or Linux with Go 1.27.5 or later.

```sh
go build -o swd ./cmd/swd
./swd --help
```

## Connect

### Without client credentials

Use `--auth none` when the installation is open or a proxy already recognizes your device. This mode skips browser sign-in and needs no OS credential store. Omit `--provider`.

```sh
./swd login --context lab --auth none https://lab.example.org/swarm
./swd login --context home --auth none --insecure http://swarm.home.lan
./swd sync --context home
```

HTTPS is the default. For plaintext HTTP, supply both `--auth none` and `--insecure`. Only use HTTP on a trusted network. Anyone on the network path can read or modify requests and responses, including chats. The flag never disables TLS certificate verification.

The context remembers the HTTP setting for deployments, services, sync, Assistant, ACP and `swd login --context home`. When supplying an HTTP URL again, include `--insecure` again. If the server requires authentication, check proxy access from this device or configure a supported provider. The CLI does not follow login redirects.

### With session cookies

Use `--auth cookie` if your proxy accepts an existing browser session over HTTPS.

```sh
./swd login --context home --auth cookie https://home.example.org/swarm
```

At the hidden prompt, enter only the required session cookies on one line. For a single cookie, enter `session=VALUE`. For a split session, enter all parts in order, for example `session_0=FIRST; session_1=SECOND`. Omit the `Cookie:` prefix and any `Set-Cookie` attributes. A password manager can also pipe the line to stdin. Keep session values out of command arguments and shell history.

After verifying access, `swd` saves the cookies together in macOS Keychain or Linux Secret Service. It sends them only to the configured installation's HTTPS API. The session itself may grant wider access. The CLI ignores `Set-Cookie` responses and does not refresh cookies. When the session expires, run `./swd login --context home` and enter the new values.

### With Pomerium

Use an HTTPS installation with [Pomerium Programmatic Access](https://www.pomerium.com/docs/internals/programmatic-access) and allow redirects to `127.0.0.1`. The browser and CLI must share the same loopback interface. Complete sign-in within three minutes. Unlock macOS Keychain or Linux Secret Service to store the token.

```sh
./swd login --context prod --auth reverseProxy --provider pomerium https://prod.example.org/swarm
./swd login --context stage --auth reverseProxy --provider pomerium https://stage.example.org/swarm
```

### Select a context

Login verifies access to Assistant before saving the connection. The first login sets the default. A single `--context` overrides it for one invocation.

```sh
./swd context list
./swd context use prod
./swd context current
```

Settings and each login's last chat ID live in `~/.config/swd/config.yaml` or `$XDG_CONFIG_HOME/swd/config.yaml`. History stays on the server.

## Trigger a GitOps sync

```sh
./swd sync
./swd sync --context stage
```

The command requests a sync for the entire selected installation. It exits with status 0 once the server confirms the request was queued. Deployments may still be pending. A rejected request (`queued: false`) or other error writes a diagnostic to stderr and returns status 1. Ctrl+C stops waiting and returns 130. The server may still process the request.

## Inspect deployments

```sh
./swd deployment ls --context prod
./swd deployment list --stack backend --service api --limit 30
./swd deployment show "$DEPLOYMENT_ID"
./swd deployment show --latest --stack backend --watch
```

The list shows the newest 20 deployments by default. Set `--limit` from 1 to 100. Use the exact stack name and the service name within the stack. A service matches if any attempt targeted it.

Copy a full ID from the list to inspect stages, changes, attempts, init jobs, skipped services and diagnostics. With `--latest`, each refresh selects the newest deployment matching the optional stack and service filters. Use an ID to keep watching the same deployment. An empty list is valid. Asking for the latest deployment with no matches returns an error.

## Inspect live services

```sh
./swd service ls
./swd service list --node "$NODE_ID"
./swd service ls --stack backend --under-replicated
./swd service ps backend_api --watch
./swd service show backend_api
./swd service show backend_api -o json
```

The list reads Swarm through the server, including services outside GitOps. Replicas are running/desired counts for the whole service. The node filter selects services with tasks on that node. `--under-replicated` selects replicated and global services with fewer running than desired tasks. Jobs and services scaled to zero are excluded from this filter.

Use the full Docker name from the list or a service ID with `ps` and `show`. The task list includes current and recent tasks retained by Realtime. A rejected task may already have a running replacement.

`show` combines the live service and tasks with catalog sync status and the latest deployment targeting that service. These are separate reads. A successful deployment can be followed by a replica failure. The image comes from the current service spec and may differ from individual tasks during an update. Standalone services skip catalog and history lookups.

## Output and watching

All deployment and service commands accept `--context NAME`. Tables are the default. Use `--no-trunc` for full values or `-o json` (`--output json`) for a JSON object with unshortened fields. List objects contain `deployments`, `services` or `tasks`. Service details include `service`, `tasks`, `gitops` and `last_deployment`. Missing catalog and history entries are JSON null. Deployment output omits raw configuration YAML and redacted change values. For public changes, an empty string appears as `""`. A missing value appears as `-` in the table and is omitted from JSON.

`-w` (`--watch`) refreshes three seconds after each snapshot until interrupted or a request fails. Interactive tables redraw in place. Redirected output appends snapshots. JSON mode emits one object per line. A completed read returns 0 even when it reports a failed deployment. Errors go to stderr and return 1. Ctrl+C returns 130. If a pipe stops reading and blocks output, press Ctrl+C again to force termination.

## Chat

```sh
./swd assistant
./swd assistant --continue
./swd assistant --chat "$CHAT_ID"
```

`swd assistant` opens `swd assistant chat` by default. The first question starts a chat. Use `/chats` to open history, `/new` to start fresh and `/contexts` to switch installations for this session. `--continue` reopens this client's last chat in the selected context, including a pending reply.

- **Enter** sends. **Ctrl+J** adds a line. **PgUp/PgDn** scroll.
- **↑/↓** and **Enter** select. **Esc** closes the menu so you can type a free reply. `/options` reopens suggested replies.
- **Ctrl+C** requests cancellation while busy. Press again to stop local waiting. The server may still finish.
- `/help` shows shortcuts. `/exit` or idle **Ctrl+C** exits.

## Ask once

```sh
./swd assistant ask --context stage --read-only "Which services are unavailable?"
./swd assistant ask "Why did the last deployment fail?"
./swd assistant ask --continue "Which stack was affected?"
```

Use `--read-only` to create restricted chats. Existing chats keep their server mode. A restricted invocation refuses to send to a writable chat.

Pass the question as one argument to `ask`. Use `swd assistant ask acp` to ask about “acp” or `swd assistant ask -- "--help"` for text starting with a dash.

One question prints the final Markdown answer to stdout and diagnostics to stderr. It never waits for a selection. Exit status is 0 for success, 1 for errors including blocked operations, and 130 for cancellation or interruption. A blocked operation can still return an explanatory answer.

## Use Assistant in an ACP client

Put the same `swd` binary on the client's `PATH` or use its absolute path. Sign in from a terminal on the machine that runs the agent. For an existing profile, `swd login --context stage` renews access. For a first login, [connect](#connect) with the appropriate authentication mode.

```sh
swd login --context stage --auth reverseProxy --provider pomerium https://stage.example.org/swarm
```

Have the client launch one of these commands. `swd assistant acp` speaks [ACP v1](https://agentclientprotocol.com/protocol/v1/overview) over stdin and stdout. It waits for JSON-RPC messages without opening a browser or terminal prompt.

```sh
swd assistant acp
swd assistant acp --context prod
swd assistant acp --context stage --read-only
```

For example, merge this [custom agent entry](https://zed.dev/docs/ai/external-agents#custom-agents) into Zed's settings. Leave MCP servers disabled for this agent. The settings follow Zed's documented format. The command and arguments were tested with the ACP TypeScript SDK and a local test server, outside the IDE.

```json
{
  "agent_servers": {
    "swarm-deploy": {
      "type": "custom",
      "command": "swd",
      "args": ["assistant", "acp", "--context", "stage", "--read-only"]
    }
  }
}
```

[Try Orca Chat and Bots with an unused Grok slot (experimental)](examples/orca/README.md) using `/absolute/path/to/swd assistant acp orca --context stage --read-only` in the Command field. Orca appends the remaining launch arguments.

The process keeps its startup connection even if another terminal switches contexts. Restart it after signing in again or changing the target. ACP leaves the default context and the terminal's `--continue` pointer alone. `--read-only` creates restricted chats and only lists and opens confirmed read-only chats. Without it, saved chats retain their server mode.

**Check the connection**

1. Start a thread and ask which services are unavailable. Watch tool calls and the final Markdown answer. If Assistant offers choices, send `/choose 1` to select the first or type a free reply. Only an explicit choice sends the corresponding option value.
2. Restart the agent, open the thread from history and ask a follow-up. Loading an unfinished chat waits for the existing reply. Server history includes chats from the web UI and terminal. Empty threads stay local until the server accepts a question.
3. Stop a running question, then ask another. Cancellation is confirmed only by a final server status. A completed answer can win the race. If the connection drops or the wait times out, check history before resubmitting. The server may still finish.

Assistant has no project directory. For listing and filtering, `swd` uses the `cwd` supplied when a session was created or loaded in this process. Other server chats use the agent process's working directory, including after a restart. A directory filter can therefore hide older chats. The directory is never sent as workspace metadata to Assistant.

Prompts accept text and resource links. The link's name and URI are sent as text, so include only links you want to share with the server. `swd` never opens them, reads project files or runs IDE commands. Other attachments and nonempty MCP server lists are rejected. Clients that support notices can also display live progress.

## Sign out or renew access

```sh
./swd logout --context stage
./swd login --context stage
```

Logout removes only that context's local credentials and last chat ID. It keeps the connection settings and browser SSO. With `--auth none`, logout clears the last chat ID and the connection remains usable. A successful replacement login also clears that context's last chat ID.
