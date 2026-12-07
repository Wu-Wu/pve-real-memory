# Contributing

Small tool, small surface: a static Go binary that keeps Proxmox VE's
"used memory" honest by feeding a vmstatus override from QGA, SSH and
Talos meminfo endpoints. The README is the spec for user-visible
behaviour; this file is how changes get here.

## Ground rules

- One feature or fix per branch, then a pull request against `main`.
  Nothing is pushed to `main` directly; PRs are squash-merged.
- Issues, PR titles and descriptions in English. Conventional-ish
  prefixes (`feat:`, `fix:`, `docs:`) match the existing history.
- Releases are cut by the maintainer only (a `v*` tag triggers the
  release pipeline). A PR never tags or publishes anything.

## The build lives in Docker

No Go toolchain is needed (or wanted) on the host; every build and
test runs in the `golang:1.26` image through `make`:

| target        | what it does                                            |
|---------------|---------------------------------------------------------|
| `make fmt`    | `gofmt -l -w` (gofmt is law; CI checks it)              |
| `make vet`    | `go vet ./...`                                          |
| `make test`   | `go test ./...`                                         |
| `make build`  | static linux/amd64 + arm64 binaries into `./bin`        |
| `make cover`  | coverage summary                                        |
| `make shell`  | debug shell inside the builder image                    |

Before opening a PR:

```sh
make fmt vet test
```

CI runs the same gates plus native amd64/arm64 builds on every PR;
keep it green.

## Tests

Unit tests live next to the code (`go test ./...`). Parser changes in
`internal/memsrc` should extend the `*Detail` variant tests — the
derivation trail (`explain` renders it) is part of the contract.
Changes to the `status`/`explain` renderers must keep the text and
`--json` renderings in sync; both are built from the same report
structs, and the tests guard against drift.

The real gate for install/patch/hook changes is the lifecycle smoke:

```sh
make build
docker run --rm --platform linux/amd64 \
  -v $PWD/bin:/mount/bin:ro -v $PWD/scripts/trixie-smoke.sh:/smoke.sh:ro \
  debian:trixie bash /smoke.sh
```

It drives `--install`, `doctor`, `once`, the embedded Perl hook
(fresh/stale/garbage overrides), the apt self-repair hook, and
`--uninstall` against a real Proxmox QE 9 package set. It must end
with `ALL-TRIXIE-CHECKS-PASSED`.

## Known traps

- The QGA wire protocol frames replies behind a `0xFF` sentinel byte.
  A fake agent that answers with anything else leaves the client
  reading until timeout.
- Never let configured credentials reach user-facing output. Endpoint
  URLs go through `config.RedactCred` before they are printed or
  serialized; keep it that way for anything new that echoes a target.
- `install.sh` verifies `SHA256SUMS` fail-closed. Any change to release
  assets must keep the sums correct for the same release, or installs
  on existing nodes break.
- `go test` inside a bind-mounted container needs
  `GOFLAGS=-buildvcs=false` (`make` already handles it).

## What does not need a PR

Docs typos you spotted are fine as an issue; releases, tags and
repository settings are maintainer territory.
