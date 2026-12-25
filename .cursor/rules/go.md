---
name: go
description: Go implementation and testing conventions for swd
globs: ["**/*.go", "go.mod", "go.sum"]
apply: by file patterns
---

# Go development

## Design

- Keep each component focused on one responsibility. Prefer the standard library when it covers the use case.
- Pass dependencies through constructors. Validate required dependencies during setup, then use them directly. Use ordinary struct literals for request and response data.
- Define small interfaces at the point of use when behavior varies. Avoid pass-through layers and interfaces introduced solely for tests.
- Document exported types, functions, struct fields and interface methods. Explain behavior, units and defaults where callers need them.

## I/O and errors

- Pass `context.Context` as the first argument to operations that can block. Use context-aware HTTP requests, bounded waits and a reusable HTTP client. Close response bodies.
- Wrap errors with the failed operation and `%w` when callers need the cause. Return errors to the command boundary for display and exit-code handling.
- Use context-aware `log/slog` methods for structured diagnostics. Keep tokens, cookies, callback URLs, authorization headers and message bodies out of logs, traces and error text. Check wrapped errors for sensitive URLs.

## Tests

- Add regression coverage for fixes. Use table-driven tests for variations of the same behavior and verify public outcomes.
- Prefer `httptest`, temporary directories and in-memory streams for HTTP, filesystem and command tests. Keep the default suite independent of a live cluster, browser, personal credentials and paid services.
- When mocks are necessary, use generated GoMock implementations. Avoid hand-written substitutes for production interfaces.
- Cover relevant failure paths such as cancellation, timeouts, malformed responses, HTTP 401 and 403. For CLI and ACP changes, assert stdout and stderr separately.
