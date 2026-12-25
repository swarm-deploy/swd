---
name: architecture
description: Responsibilities and external contracts of the swd CLI
apply: always
alwaysApply: true
---

# Client boundaries

- Keep process setup, command registration and exit handling in `cmd/swd`. Put implementation packages under `internal/` as they become necessary.
- Use the public swarm-deploy HTTP API. Check the [API definitions](https://github.com/swarm-deploy/swarm-deploy/tree/master/api) when changing requests or responses. Keep server dependencies, Docker access and deployment logic out of the CLI.
- Commands parse arguments and render results. Share HTTP request construction, polling and response handling between terminal and ACP callers. The server owns conversation history, tool permissions and domain validation.
- Keep authentication separate from Assistant requests. Apply credentials only to the intended server. Preserve the configured base path for API calls, including installations under `/swarm`.

## Login and sessions

For Pomerium Programmatic Access, resolve `/.pomerium/api/v1/login` at the origin root. Use a short-lived loopback listener for the browser callback. Treat the returned session token as opaque. Send it as `Authorization: Pomerium <token>` and keep persisted tokens in the OS credential store. Never forward credentials across origins.

Distinguish an expired or missing session (401) from insufficient permissions (403). Give the user a clear next step. Avoid automatic login loops and blind retries of requests that could submit a message twice.

## Output

- Send command results to stdout and diagnostics to stderr. Keep machine-readable output free of progress text and prompts.
- In Agent Client Protocol (ACP) mode, reserve stdout for protocol messages. Keep browser prompts and interactive terminal reads out of the stdio transport.
- Propagate cancellation to active requests and polling loops. Close listeners and stop background work when the operation ends.
