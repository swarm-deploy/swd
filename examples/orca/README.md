# Orca Chat and Bots (experimental)

Use an isolated Orca profile with an unused Grok slot. Changing **Command** redirects **all** new Grok launches in that profile, including other chats and bots. The system `grok` stays unchanged.

## Set up on macOS or Linux

From the repository root, build the binary and check that `stage` points to your test installation.

```sh
go build -o swd ./cmd/swd
./swd context list
printf '"%s/swd" assistant acp orca --context stage --read-only\n' "$PWD"
```

If needed, renew the verified connection with `./swd login --context stage`. For a new context, follow [first login](../../README.md#use-assistant-in-an-acp-client) with your test URL.

1. Disable MCP forwarding if available. Check **Settings → MCP servers** for configured servers.
2. Save the original **Settings → Agents → Grok → Command**. Paste the line printed above into **Command**. Quote only the absolute executable path if it contains spaces. Leave **Arguments** and the default model alone.

   ```text
   /absolute/path/to/swd assistant acp orca --context stage --read-only
   ```

   Orca [appends](https://github.com/stablyai/orca/blob/main/src/main/acp/launch/acp-launch-registry.ts) `agent [--always-approve] [--plugin-dir DIR]… stdio`. The command requires this suffix to start ACP. These options cannot change the selected context or grant write access.
3. **Chat** — choose Chat under **Settings → Agents**, then open **New tab → Grok** in a test workspace.
4. **Bot** — choose **Bots → New bot**, name it **Swarm Deploy** and use Grok. With Grok as the only detected chat agent, use **Chat default**. Leave external channels disconnected. Creating a bot can send a setup message before you type.

In each chat, ask “Which services are degraded?” Expand the tool calls and check the final answer. Ask “What happened to the first one in the last hour?” in the same thread, naming a known test service if none are degraded. Stop another running request, restart Orca and continue the thread.

## Conversation commands

- `/compact` reports that manual compaction is unsupported. The Assistant manages context automatically. The Orca adapter keeps this command out of the server chat.
- `/clear` starts a fresh conversation in Orca. The previous chat stays in history. A new server chat is created when the first message arrives.

## Limits and rollback

- `session/new` and `session/load` require an absolute `cwd` and `mcpServers: []`. Omit `systemPrompt` and leave `additionalDirectories` empty. If Orca requires an unsupported field, record the method and field and stop.
- The [Grok slot](https://github.com/stablyai/orca/issues/38083) may keep its name and icon. The `--version` probe fails and `x.ai/models/list` can return `-32601`. Try sending a message with the default model.
- `swd` ignores Grok's `_meta.rules`. Before sending a prompt to Assistant, it strips Orca's leading first-run instructions and periodic reminder about unanswered questions. Quoted notes later in the message stay intact. A reply does not verify bot instructions, memory, schedules or Orca tools.

Both flows worked in Orca 1.4.323 on Linux with a local HTTPS fixture, even when Chat runtime showed “Not installed”.

**To undo**, close the test chats, remove the test bot and restore the saved **Command** before starting Grok again.
