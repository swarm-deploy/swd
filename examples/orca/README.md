# Orca Chat and Bots (experimental)

Use an isolated Orca profile with an unused Grok slot. Changing **Command** redirects **all** new Grok launches in that profile, including other chats and bots. The script leaves the system `grok` alone.

## Set up on macOS or Linux

From the repository root, build a local copy and check that `stage` points to your test installation.

```sh
dir="$HOME/.local/share/swd-orca"
mkdir -p "$dir"
go build -o "$dir/swd" ./cmd/swd
"$dir/swd" context list
cp examples/orca/swd-orca "$dir/swd-orca"
chmod +x "$dir/swd-orca"
printf '%s\n' "$dir/swd" "$dir/swd-orca"
```

If needed, renew the verified connection with `"$dir/swd" login --context stage`. For a new context, follow [first login](../../README.md#use-assistant-in-an-acp-client) with your test URL.

Edit the local script's `swd` value to the first printed path. Keep the quotes. Check `context='stage'`. The script runs `swd acp --context stage --read-only` without switching the default context.

1. Disable MCP forwarding for the test session if available. Check **Settings → MCP servers** for configured servers.
2. Save the original **Settings → Agents → Grok → Command**. Paste only the second absolute path there. Orca supplies the [launch arguments](https://github.com/stablyai/orca/blob/main/src/main/acp/launch/acp-launch-registry.ts). Leave the model at its default.
3. **Chat** — choose Chat under **Settings → Agents**, then open **New tab → Grok** in a test workspace.
4. **Bot** — separately choose **Bots → New bot**, name it **Swarm Deploy** and use Grok. With Grok as the only detected chat agent, use **Chat default**. Leave external channels disconnected. Creating a bot can send a setup message before you type.

In each chat, ask “Which services are degraded?” Expand the tool calls and check the final answer. Ask “What happened to the first one in the last hour?” in the same thread, naming a known test service if none are degraded. Stop another running request, restart Orca and continue the thread.

## Limits and rollback

- `session/new` and `session/load` require an absolute `cwd` and `mcpServers: []`. Omit `systemPrompt` and leave `additionalDirectories` empty. If Orca requires an unsupported field, record the method and field and stop.
- The [Grok slot](https://github.com/stablyai/orca/issues/38083) may keep its name and icon. A model probe (`x.ai/models/list`) can return `-32601`. Try sending a message with the default model.
- `swd` ignores Grok's `_meta.rules`. Ordinary prompt text still reaches Assistant. A reply does not verify bot instructions, memory, schedules or Orca tools.

Both flows worked in Orca 1.4.323 on Linux with a local HTTPS fixture, even when Chat runtime showed “Not installed”.

**To undo**, close the test chats, remove the test bot and restore the saved **Command** before starting Grok again.
