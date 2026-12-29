# AGENTS.md: nidavellir-go

The Nidavellir realm's Go flavor: the prompt, devcontainer stack layer, template and checks for Go command-line and
desktop tools.

Follow the Yggdrasil invariants:
<https://github.com/ouroboric-dev/yggdrasil/blob/main/AGENTS.md#invariants>
This file only adds rules for this repo.

## This repo

- Build and test: `go test ./...`. Lint: `go vet ./...`.
- Interfaces live in `gungnir`, never here (spec §1).
- Architecture: `docs/architecture.md`.
- It is `helheim-go` without the API parts. A check copied from `helheim-go` names, in its header, the commit it came
  from; a fix to a check both realms share is made in both.

- Tasks: work starts with a tracker item. The lifecycle is in the umbrella's `docs/2-engineering/task-tracker.md`;
  file and claim items with the `write-task` skill, through `scripts/beads.sh`.

## Standards

This repo obeys these standards, merged from the top down. A lower one may add or tighten, never loosen.

1. [Ouroboric](https://github.com/ouroboric-dev/ouroboric/blob/main/standards/README.md)
2. [Yggdrasil](https://github.com/ouroboric-dev/yggdrasil/blob/main/standards/README.md)
