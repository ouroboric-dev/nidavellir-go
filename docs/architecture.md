---
title: nidavellir-go architecture
status: draft
date: 2026-12-12
related: [https://github.com/ouroboric-dev/yggdrasil/blob/main/docs/2-engineering/specs/2026-12-12-change-graph.md]
style: reference
---

# nidavellir-go architecture

The Nidavellir realm's Go flavor: the prompt, devcontainer stack layer, template and checks for Go command-line and
desktop tools, such as the engine's own leaves (`gungnir`, `odin`, `gleipnir`, `jormungandr`).

Nidavellir is where the tools are forged. This realm is `helheim-go` without the API parts (change graph spec §3.8),
copied from `helheim-go` at `a964eba`; each copied file names that commit in its header.

## Responsibilities

- Holds the recipe of a Go tool leaf: the `implementer` prompt, the Go devcontainer stack layer, the `tool` leaf
  template and the check ladder, under the role names every build realm shares.
- Builds and checks each leaf as a Go module of its own (`GOWORK=off`): its siblings pin it by version, so a
  `go.work` above it (the umbrella's) changes nothing.
- Needs no service: a tool leaf has no database and no store.
- Holds no graph. A run takes its graph from the graph pack it names (Voluspa's `change` graph for the engine).
- Its template is copied into products, so it is MIT-licensed (`templates/`).

## What is here

- `pack.yaml`: the recipe (template, implementer prompt, the check ladder by name), the acceptance check `accept`,
  and the sandbox: a stack built from `devcontainer/`, an acceptance stack on the same build, and the hosts the checks
  reach (the Go proxy and checksum database, the vulnerability databases, the npm registry). No `needs`, no
  `contract`.
- `devcontainer/Containerfile`: the stack layer: `helheim-go`'s image without the tools of an API leaf. Go 1.26.12
  by the same digest, `golangci-lint` 2.14.0 and `osv-scanner` 2.6.0 by the same SHA-256, `govulncheck` 1.8.0, and
  `ygg-deps` built from `devcontainer/checks/lib/godeps.go`; the ladder's scripts in `/opt/ygg/checks`, read-only
  for the agent. `ygg sandbox build --realm nidavellir-go` builds it. It pins nothing `helheim-go`'s image does not,
  but `node` and `npm`: node's binary and npm's tree, copied from `midgard-react`'s Node image by the same digest
  (Node 22.23.3, npm 10.9.9), for the leaves whose tools are `.mjs` files that node runs (`gleipnir`'s converter and
  submit tool) and whose tests install a lock file with `npm ci` (`gleipnir`'s). The pack's egress adds
  `registry.npmjs.org` for it, and nothing else: `npm ci` checks every package against the lock file's integrity
  hash, which is why the registry is acceptable (the founder's rulings on the CG-T07 baseline).
- `devcontainer/checks/`: the ladder, `static`, `unit`, `tdd`, `deps`, `security` and `docs`. Each Go script
  exports `GOWORK=off`, fixes its own `PATH` to the image's root-owned folders, refuses a module cache that does
  not match `go.sum`, and writes a typed result (`ygg.check/v1`) through `lib/result.sh` when it is asked for one.
  - `go-static.sh`: the protected files (below), `gofmt`, `go vet` and `golangci-lint`. The linter reads the
    leaf's own `.golangci.yml` (or `.yaml`, `.toml`, `.json`, at its top folder, a regular file) when it has one,
    in place, and the realm's `config/golangci.yml` otherwise. The leaf's config is the one on `main`: the
    protected step refuses a task's change to it.
  - `go-unit.sh`: every test, with the race detector, none cached.
  - `go-tdd.sh`: the tests a change adds or changes fail on the commit it started from, and Go code that changed
    without a test is refused. No file is exempt: a "Code generated" header proves nothing.
  - `go-deps.sh`: the dependency policy of `config/deps-policy.json` (tagged releases only, no `replace`, the
    minimum patched versions), then the audits the policy names. One reviewed allowance: a module under
    `github.com/ouroboric-dev/` may be at a pseudo-version, because the engine's siblings pin each other that way
    until they are tagged (backlog B-408). The prefix ends in a slash, so a look-alike owner is not under it.
  - `go-security.sh`: `govulncheck` and OSV.
  - `go-docs.sh`: the docs rung. It runs `docs.sh` (every markdown file under `docs/` has front matter (`title`,
    `status`, `date`), a plain file name and links that lead somewhere) and makes one typed finding of each problem
    it names, as `helheim-go`'s `go-static.sh` does in its docs step. `docs.sh` stays byte for byte the file every
    build realm shares (`check-repos.sh --check shared`); a test pins its SHA-256 at `a964eba`.
- `devcontainer/checks/accept-go.sh`: the acceptance check, no rung of the ladder. A pointer move runs it on the
  acceptance stack at the root of the project's snapshot: each leaf `.gitmodules` lists whose folder holds a `go.mod`
  (an unlisted submodule is an empty folder there) gets `go build ./...` and `go vet ./...` in module mode, after the
  module cache is checked against its `go.sum`. Each failing leaf is one typed finding that names the leaf, the step
  and the first error. No `.gitmodules`, a listed path that leaves the snapshot, or no listed Go leaf fails it.
- `devcontainer/checks/protected-common`: the files that configure the checks of every product, one git pathspec
  a line, byte for byte `helheim-go`'s. Rung 1 adds the Go lint configs (`.golangci.*`) and refuses a task's change
  to any of them: added, changed, deleted, moved, swapped for a symlink, untracked or ignored, against `main` (the
  branch). With no `main`, a missing or empty list, or a failing `git`, the rung fails.
- `templates/tool/`: the leaf a new tool starts from: `main.go`, whose `run` is the program a test calls,
  `main_test.go`, `go.mod` with no requirement, `.gitignore`, `.golangci.yml` (a byte-for-byte copy of the baked
  `config/golangci.yml`, as in `helheim-go`'s template, so `golangci-lint run` in the leaf lints as the rung does),
  `AGENTS.md`, the rules of the leaf that the
  planners read as the realm's rules, and the MIT `LICENSE` that makes a new repo's first commit (Gungnir's pack
  schema asks every leaf recipe for one).
- `prompts/implementer.md`: what the implementer of a task in this leaf is told: `helheim-go`'s without the API
  and contract paragraphs, with the rule that a change that needs a sibling's new code answers `blocked`.
- `scripts/baseline.sh <umbrella>`: the baseline (spec §3.8): every rung of the ladder, in the realm's image on a
  container engine, on the engine leaves `gungnir`, `odin`, `gleipnir` and `jormungandr` at the commits the umbrella
  records, exported with `git archive` (nothing is fetched). Each leaf runs as a repo with one commit on `main` and a
  branch at the same commit: the rungs run in full, and `tdd`, with no change to test, checks nothing, and its line
  says `PASS <leaf> tdd (nothing to check: no change)`. It prints one `PASS` or `FAIL` line per leaf and rung, then a
  count that says how many PASS lines had nothing to check. It is not the sandbox: egress is not enforced (the rungs
  run on the engine's default network, so a rung that needs a host outside `pack.yaml`'s egress passes here and fails
  in the sandbox, backlog B-409), and it does not apply the sandbox's cap-drop ALL or no-new-privileges, or put the
  leaf at `/u/<path>` with a gitfile.
- `guardrails.yaml`: guards `devcontainer/checks/**`, `devcontainer/Containerfile` and `pack.yaml`.

## What it drops from helheim-go

- The checks `contract` (OpenAPI lint, generated code, breaking changes), `authz` (the two-tenant harness) and
  `integration` (tests that need Postgres and the store), and `sqlc-owned.sh`.
- In the checks it keeps: the binding contract step of `go-static.sh`, the generated-code exemption of `go-static.sh`
  and `go-tdd.sh`, and the runs behind the `integration` build tag (`go vet`, `govulncheck`, the TDD note).
- From the image: `sqlc`, `oasdiff`, `vacuum` and `ygg-authz`.
- From the pack: `needs` and `leaf.contract`.
- From the template and the prompt: the HTTP server, the contract, the store, the runtime names, `run.sh` and
  `release.sh`.

## Tests

`go test ./...` runs the scripts on small leaves made in a temp dir, with the real `go` and `git` and stand-ins for
the image's tools, and on the fixtures under `testdata/checks/<check>/`, whose typed results go through the
converter of the pinned `gleipnir` (downloaded with `go mod download`, run with `node`). A known vulnerability is
`govulncheck`'s output recorded against the vulnerability database and pinned in the fixture. The tests that need
`golangci-lint` use the real one when the machine has it. The template is built and run through its own ladder
(set `YGG_REQUIRE_TEMPLATES` to fail instead of skipping when the module proxy cannot be reached). The image itself
is checked on a real engine: `TestTheBaselinePassesOnTheEngineLeaves` runs `scripts/baseline.sh` when `YGG_UMBRELLA`
names a yggdrasil checkout and a container engine answers, and is skipped otherwise.

## CI

`.github/workflows/ci.yml` has one job, `test`, the required check on `main`. It runs in the Go image of the stack,
without `go.work`, and runs `gofmt`, `go vet`, `go test -race` as a non-root user, and `govulncheck`. The pr-bot
cannot change the workflow; the founder pushes changes to it.

## Depends on

- Gungnir's schemas.

## Source

The change graph spec, §3.8. When this page and the spec differ, the spec wins.
