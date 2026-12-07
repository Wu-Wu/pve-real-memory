# Security Policy

## Supported versions

Only the latest release is supported. Security fixes ship in the next
release; older tags are not backported (the install one-liner and the
apt self-repair hook keep nodes on the latest release anyway).

## Reporting a vulnerability

Use GitHub's private vulnerability reporting: the "Report a
vulnerability" form on the [Security tab](../../security/advisories/new)
of this repository. Do not open a public issue, pull request or
discussion for a security problem.

Please include what version (`pve-real-memory status` prints it), the
affected component, and enough detail to reproduce. Redact any
credentials your report quotes.

## Scope

In scope:

- the collector binary itself (`cmd/`, `internal/`)
- the vmstatus patch and the embedded Perl status hook
- `install.sh` / `--install` / the apt self-repair hook
- release assets and their checksums

Out of scope (report upstream instead):

- Proxmox VE, qemu-guest-agent, Talos, or any guest OS vulnerability
- anything requiring local root on the PVE node already (the tool
  runs as root and patches PVE's own API code by design)
- credential theft from the node's filesystem once an attacker
  already owns it

The tool runs as root on the PVE host, patches `QemuServer.pm` and may
hold SSH credentials to your guests. That is its purpose, not a bug —
but it means bugs in this tool are worth reporting privately, promptly.
