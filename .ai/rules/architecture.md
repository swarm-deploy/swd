---
name: architecture
description: Responsibilities and external contracts of the swd CLI
apply: always
alwaysApply: true
---

# Client boundaries

- Keep process setup and process exit in `cmd/swd`. Put command dispatch, flag parsing, help, exit codes and command tests in `internal/commands`.
- Give each command and subcommand its own struct with its dependencies, flags, usage text and execution logic. Create a fresh instance for each invocation.
- Use the public swarm-deploy HTTP API. Check the [API definitions](https://github.com/swarm-deploy/swarm-deploy/tree/master/api) when changing requests or responses. Keep server dependencies, Docker access and deployment logic out of the CLI.
- Commands parse arguments and render results. Share HTTP request construction, polling and response handling between terminal and ACP callers. The server owns conversation history, tool permissions and domain validation.
- Preserve the configured base path for all swarm-deploy API calls.

## Authentication

- Keep commands, ACP and Assistant API calls independent of the authentication method. The method selected for the target handles login and attaches credentials to requests.
- In `reverseProxy` mode, `swd` authenticates to the proxy. The proxy supplies the authenticated identity to swarm-deploy. Keep provider-specific endpoints, browser flows and header formats within the corresponding authentication method.
- Scope credentials to the intended server. Store persisted secrets in the OS credential store. Never forward credentials across origins.
- Distinguish missing or invalid credentials (401) from denied access (403). Give the user a clear next step. Avoid automatic login loops and blind retries of requests that could submit a message twice.

## Output

- Send command results to stdout and diagnostics to stderr. Keep machine-readable output free of progress text and prompts.
- In Agent Client Protocol (ACP) mode, reserve stdout for protocol messages. Keep browser prompts and interactive terminal reads out of the stdio transport.
- Propagate cancellation to active requests and polling loops. Close listeners and stop background work when the operation ends.
