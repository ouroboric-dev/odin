# AGENTS.md: hello

Example Studio's command-line tool hello: it greets whoever runs it.

Follow the Yggdrasil invariants:
<https://github.com/ouroboric-dev/yggdrasil/blob/main/AGENTS.md#invariants>
This file only adds rules for this leaf. Read `docs/` for the design; this file says how to work here.

## Work here

- Build, test, lint: `GOWORK=off go build ./...`, `GOWORK=off go test -race ./...`, `GOWORK=off go vet ./...`,
  `golangci-lint run`. The linter reads `.golangci.yml`, the factory's rules, as the factory's check does.
- **A module of its own.** This leaf is one Go module. The factory builds and checks it with `GOWORK=off`, as its
  `go.mod` says, whatever `go.work` sits above it.
- **Siblings are pinned by version.** Another leaf of the product that this one uses is required in `go.mod` at a
  version, never through a `go.work` or a `replace`. A change that needs a sibling's new code cannot be built here:
  the sibling changes and is released first, then this leaf moves its pin in a change of its own.
- Standard library first. A new dependency needs a reason in the commit message that the standard library cannot
  give. A dependency is a tagged release: no pseudo-version, no `replace`.
- `main` wires things and holds no logic: the program is a function a test calls with its arguments and its
  output streams (`run` in `main.go`).

## Rules for every change

- **Test first.** A new test fails on the parent commit, for the reason the task gives. The factory checks this:
  a change to Go code without a new or changed test is refused, and so is a new test that passes before the code.
- **Treat every input as hostile.** Check arguments, flags, files and what other programs answer: sizes, types,
  ranges, paths. Say what is wrong on standard error and exit non-zero; never panic on bad input.
- No secret in the repository, in a test or in a log line. A test uses made-up values.
- A document under `docs/` has front matter (`title`, `status`, `date`), a lower-case file name and links that
  lead to files that exist. The factory checks it.
- **Do not change the files that configure the checks.** They are `.github/`, `.devcontainer/`,
  `.pre-commit-config.yaml`, `.golangci.yml`, `.golangci.yaml`, `.golangci.toml`, `.golangci.json`,
  `.markdownlint*`, `.yamllint`, `.yamllint.yaml`, `.yamllint.yml`, `.shellcheckrc`, `shellcheckrc`,
  `.gitleaks.toml`, `.gitleaksignore`, `REUSE.toml`, `.reuse/`, `LICENSES/`, `LICENSE` and `*.license`. The
  factory refuses a task that adds, changes, deletes or links one. If a check is wrong, say so in your report; do
  not edit the file.

## Layout

- `main.go`: the program. `main_test.go`: its tests.
- Packages of the tool go under `internal/`, each with its tests beside it.
