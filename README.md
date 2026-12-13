# nidavellir-go

The Nidavellir realm for Go command-line and desktop tools: prompt, devcontainer stack layer, template and checks.

Part of [Yggdrasil](https://github.com/ouroboric-dev/yggdrasil), the agentic factory by
[Ouroboric](https://github.com/ouroboric-dev/ouroboric). Work on it from the Yggdrasil umbrella,
which holds every component as a submodule and builds them together through `go.work`.

## Build and test

```bash
go test ./...
go vet ./...
```

The required check `test` runs `gofmt`, `go vet`, `go test -race` as a non-root user, and `govulncheck`.

## What it holds

The recipe of a Go tool leaf for the factory, such as the engine's own leaves: a template, a stack image with the
check ladder's tools, the ladder's scripts and an implementer prompt. It is `helheim-go` without the API parts: no
contract, no database, no store, so it needs no service. Its image adds `node` and `npm` (`midgard-react`'s, by
digest) for the leaves whose tools are `.mjs` files and whose tests run `npm ci`, such as `gleipnir`. Each check runs
the leaf as a Go module of its own (`GOWORK=off`). A run loads it by name from the realm store and builds its leaves in
it. See [the architecture](docs/architecture.md).

## Docs

- Architecture: [docs/architecture.md](docs/architecture.md)
- Change graph spec, §3.8:
  <https://github.com/ouroboric-dev/yggdrasil/blob/main/docs/2-engineering/specs/2026-12-12-change-graph.md>

## Contributing

Run `uvx pre-commit install` once after cloning, so `gitleaks` checks each commit for secrets.

## Licence

Code is AGPL-3.0-only. `templates/` is MIT. `docs/`, this README and `AGENTS.md` are CC-BY-4.0. See `REUSE.toml`.
