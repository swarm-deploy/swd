# swd

`swd` is the command-line client for [swarm-deploy](https://github.com/swarm-deploy/swarm-deploy). This repository owns the client and its release cycle. The existing `sd lint` command stays in the server repository.

## Before editing

- Read [Architecture and CLI behavior](.cursor/rules/architecture.md) for every change. For Go code, tests or module changes, also read [Go development](.cursor/rules/go.md).
- Check the existing command behavior and the relevant HTTP contract. Keep changes focused on the requested behavior. Preserve unrelated work.
- Add a dependency only when it solves a current problem. Explain the choice and check the changes to `go.mod` and `go.sum`.

## Verification

- For Go changes, format the files you touched with `gofmt`. Run `go test ./...` and `go vet ./...` from the module root once the project has Go packages.
- For changes to concurrent code, cancellation or session handling, also run `go test -race ./...` on a supported platform.
- For module-only changes, check `go mod edit -json`. Once packages exist, use `go mod tidy -diff` to check dependency metadata.
- Report which checks ran and explain any skipped or failed checks.

## Contributions

Write code comments and documentation in English. Use Conventional Commits. Describe observable changes and verification in pull requests. Update command help and examples when flags, defaults, output or exit behavior change.
