# AGENTS.md: odin

The orchestrator: the graph engine and the `ygg` CLI, with routing and the ledger as packages.

Follow the Yggdrasil invariants:
<https://github.com/ouroboric-dev/yggdrasil/blob/main/AGENTS.md#invariants>
This file only adds rules for this repo.

## This repo

- Build and test: `go test ./...`. Lint: `go vet ./...`.
- One test (OU-WI-10): `go test -run '^TestName$' ./pkg/` (add `/Sub$` after the test name for one subtest); the full run stays the CI verdict.
- Parallel tests: in `internal/engine`, `internal/cli` and `internal/run`, every top-level test calls `t.Parallel()` as
  its first statement, or has a `// serial: <why>` line in its doc comment. These suites run past `go test`'s ten
  minutes when serial, so `internal/testguard` fails the unit check on a test that does neither. A new test there is
  written this way from the start.
- Run the packages you changed, not `./...`: the whole suite takes minutes under `-race` and the factory runs it after
  every attempt.
- Interfaces live in `gungnir`, never here (spec §1).
- Architecture: `docs/architecture.md`.
- `PRODUCT.md` and `DESIGN.md` are the graph editor's (`ygg graph`, `internal/graphserve/runpage`), not all of
  Odin's. They are Impeccable's context files, in its formats, so they carry no docs front matter: DESIGN.md's
  front matter is its design tokens, and `.impeccable/design.json` follows it (exception `EX-2026-002`, in
  Ouroboric's `standards/urd/exceptions.yaml`).
- Impeccable's critiques and audits of the graph editor are records in `.impeccable/records/`, made with
  Ouroboric's `scripts/impeccable-record.py` in the pull request of the work they measured. The rest of
  `.impeccable/` is Impeccable's local state, and `.gitignore` keeps it out.

- Tasks: work starts with a tracker item. The lifecycle is in the umbrella's `docs/2-engineering/task-tracker.md`;
  file and claim items with the `write-task` skill, through `scripts/beads.sh`.

## Standards

This repo obeys these standards, merged from the top down. A lower one may add or tighten, never loosen.

1. [Ouroboric](https://github.com/ouroboric-dev/ouroboric/blob/main/standards/README.md)
2. [Yggdrasil](https://github.com/ouroboric-dev/yggdrasil/blob/main/standards/README.md)
