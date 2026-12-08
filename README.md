# pve-real-memory

Real guest memory usage in Proxmox VE — for VMs that don't (or can't)
report it through the balloon driver: FreeBSD/OPNsense/pfSense, Windows
without the balloon service, Talos nodes, anything with ballooning
disabled.

## Why

Proxmox VE 9 shows the **host-side** view of VM memory (`memhost`
accounting) whenever a guest doesn't report its own usage through the
ballooning device. That view includes page cache charged to the VM and
can show absurd values — even over 100%. Since PVE 9 keeps the host view
in a separate `memhost` field, replacing the reported `mem` with what
the guest actually uses loses nothing.

## How it works

One static Go binary per Proxmox node plus one YAML config:

1. **Patch** — `--install` inserts a small marker-bounded block into
   `PVE::QemuServer::vmstatus()` (verified with `perl -c`, backed up,
   exactly reversible). The block replaces a VM's `mem` with the content
   of `/run/pve-real-memory/<vmid>.mem` when that file is fresh (≤ 120
   s old, age checked via `stat`/`time()` so it is exact even inside
   long-running daemons). The store is a `0755` runtime dir with `0644`
   files (only root writes; the hook must stay readable by the
   `www-data` pveproxy workers that serve the GUI), on tmpfs — stale
   data ages out on its own and nothing survives a reboot.
2. **Daemon** — fetches real usage from every VM (5 s cadence, parallel)
   over the best transport:

   | transport | guests | what runs where |
   |---|---|---|
   | `qga` | Linux, FreeBSD, Windows, Talos (detected → endpoint-based) | `guest-exec` via `/run/qemu-server/<vmid>.qga` (resync-framed, collision-safe) |
   | `ssh` | Linux, FreeBSD | `cat /proc/meminfo` / `sysctl` with strict host-key pinning, per-VM user/port/key |
   | `http` | Talos Linux | [`meminfo-service`](https://github.com/Wu-Wu/meminfo-service) extension endpoint `http://<node>:1027/meminfo` |

3. **Visibility** — the hook lives inside `vmstatus()` itself, which
   `pveproxy` evaluates on every `status/current` call, so the GUI
   reflects changes within its normal 1–2 s polling; RRD graphs follow
   `pvestatd`'s next collection. Because pveproxy pre-forks its workers,
   installs and repairs restart `pvestatd`, `pvedaemon` and `pveproxy`
   together.
4. **Used math** — every OS measures "used" its own way; the collector
   follows the guest's definition, never a host-side guess (the
   common thread: page cache is not "used"):

   | OS | OS-specific math |
   |---|---|
   | Linux | `MemTotal − MemAvailable` |
   | FreeBSD | `(active + wired) × page_size` |
   | Windows | `TotalVisibleMemorySize − FreePhysicalMemory` from `Get-CimInstance Win32_OperatingSystem` (PowerShell; `wmic` is gone from current Windows 11 builds) |
   | Talos | the endpoint's own numbers: its `used` if it reports one, otherwise `total − avail` — as on Linux |

## Deploy

One line (root, on the Proxmox host):

```sh
bash -c "$(curl -fsSL https://raw.githubusercontent.com/Wu-Wu/pve-real-memory/main/install.sh)"
```

It detects the architecture, installs the latest release binary and
runs `--install`. The binary's checksum is verified against the
release's `SHA256SUMS` asset before anything is written (no sums → no
install). The manual equivalent — Proxmox 9.2+ supports both amd64 and
arm64, pick by `uname -m` (`x86_64` → amd64, `aarch64` → arm64):

```sh
uname -m                                  # x86_64 or aarch64
curl -LO https://github.com/Wu-Wu/pve-real-memory/releases/latest/download/pve-real-memory-linux-amd64   # or -linux-arm64
install -m 0755 pve-real-memory-linux-* /usr/local/bin/pve-real-memory
/usr/local/bin/pve-real-memory --install
```

`--install` is a no-hassle round trip:

- writes `/etc/pve-real-memory/config.yaml` (sane defaults, auto-discovery
  on) — edits are picked up live, no restart;
- generates an ed25519 monitoring key and prints the `authorized_keys`
  line for SSH-monitored guests;
- applies the Perl patch (an older block from a previous release is
  rewritten in place), installs the systemd unit and an apt Post-Invoke
  hook, restarts `pvestatd`/`pvedaemon`/`pveproxy`;
- detects and tears down a legacy `proxmox-rmem` install automatically
  (its files are archived under `/var/lib/pve-real-memory/legacy-backup/`,
  nothing is restored over newer PVE files; the legacy **config stays in
  place** — saving it is `proxmox-rmem-helper`'s job, see below).

Check it:

```sh
pve-real-memory doctor          # config/keys/hooks, read-only
pve-real-memory once            # one fetch pass, per-VM report
pve-real-memory status          # patch/service + per-source verdict table
pve-real-memory status --json   # the same for scripts (state enums, exit codes)
pve-real-memory explain 101     # one VM: source, raw payload, math, override
pve-real-memory repair          # re-verify/re-apply the patch by hand
journalctl -u pve-real-memory -f
```

`explain` fetches that one VM for real through the exact collector code
path and prints the derivation: which source answers for it (explicit
config or auto-discovery), the concrete target (endpoint URL or
in-guest command), the raw payload, the arithmetic behind the number,
and the override file with its verdict against the hook TTL. When the
GUI shows a stale figure, this tells you which stage went wrong.

`status --json` and `explain --json` emit the same information as one
compact JSON line on stdout (pretty-print with `jq` when reading by
hand) — machine-stable `state` enums (`fresh`, `stale-running`,
`expired-stopped`, `disabled`, …) for alerting, and failures carried in
the payload with a non-zero exit code, so a cron job can `jq` a verdict
out of `ssh node pve-real-memory status --json` without parsing a
table.

Remove it:

```sh
pve-real-memory --uninstall     # reverses patch/unit/hook, keeps config
pve-real-memory --uninstall --purge
```

## Configuration

`/etc/pve-real-memory/config.yaml`, hot-reloaded every cycle:

```yaml
interval: 5s
maxParallel: 8
logLevel: info

autoDiscovery:          # every VM with a QGA socket on this node
  enabled: true
  scanInterval: 60s
  exclude: []

ssh:
  user: root
  privateKey: /etc/pve-real-memory/id_ed25519
  knownHosts: /var/lib/pve-real-memory/known_hosts
  strictHostKeys: true  # never silently trust; see below
  timeout: 10s

sources:                # explicit wins over auto-discovery
  - vmid: 101
    method: ssh
    os: freebsd         # linux | freebsd | windows | talos | auto (qga only)
    host: 10.10.10.11
    user: monitor       # per-VM ssh user (root is often forbidden)
    port: 2022          # per-VM port; privateKey works too
  - vmid: 303
    os: talos           # meminfo endpoint; host: is required unless the
    host: 192.168.2.30  # agent reports the node's IPv4 (see below)
```

### Talos guests

Talos nodes need two system extensions: `qemu-guest-agent` (identity,
discovery) and [`meminfo-service`](https://github.com/Wu-Wu/meminfo-service)
(the numbers). Collection uses **only** the meminfo endpoint —
`http://<node-ip>:1027/meminfo` — because the guest has no shell and the
agent allows no `guest-exec`. Identity comes from
`guest-get-osinfo` (`kernel-release: X-talos`), so a node with the agent
but no `sources:` entry is auto-detected; the endpoint address, however,
comes from `guest-get-network-interfaces` — which many Talos agent
builds do not serve. When the address cannot be derived the daemon says
so and writes nothing (the hook's TTL leaves the host view in place);
pin the node explicitly instead:

```yaml
sources:
  - vmid: 781
    os: talos
    host: 10.0.5.23        # → http://10.0.5.23:1027/meminfo
```

The listen port is configurable in meminfo-service ≥ v0.1.5 (a `PORT`
environment variable via an `ExtensionServiceConfig` document, no image
rebuild). Write the port into the host when a cluster uses one other
than the default — `host: 10.0.5.23:1127` — plain hosts fall back to
1027. `url:` overrides the endpoint wholesale (custom port, TLS, token
via `headers:`); `method: http` with `host:`/`url:` is the same channel
for nodes declared without `os:`.

> Note: agent builds differ in supported RPCs — real-world examples:
> Talos 1.13 reports only `kernel-release` (detected via the `-talos`
> suffix) and no network interfaces; some Windows agent builds lack
> `guest-get-osinfo` entirely (they need an explicit `os: windows` on
> the source). Auto-discovery skips guests whose identity the agent
> cannot report; the skipped VM is visible with `logLevel: debug`.

### SSH host keys

Strict verification is on by default. Pin a guest once:

```sh
pve-real-memory trust-host 10.10.10.11        # records the key, prints fingerprint
pve-real-memory forget-host 10.10.10.11       # after a deliberate key rotation
```

The fetch error for an unknown key tells you exactly this command.
Group/world-readable private keys and passphrase-protected keys are
refused with an actionable message rather than skipped.

Each `ssh` source may carry its own `user:` / `port:` / `privateKey:` —
useful where root login is forbidden: point the source at a dedicated
monitor user (both collectors, `cat /proc/meminfo` and the FreeBSD
`sysctl`s, are world-readable).

### Keeping the patch across Proxmox upgrades

`/etc/apt/apt.conf.d/99-pve-real-memory` re-applies the hook after any
apt transaction that overwrote `QemuServer.pm`; the daemon's watchdog is
a second line of defense — every minute it verifies the block against
the current release's render and refreshes it if it is stale or gone
(locked, `perl -c`-verified, auto-reverts on a failed check). The hook
never returns non-zero — apt can't break because of it.

### proxmox-rmem-helper

A second, tiny binary shipped from this repo saves and restores the
legacy `proxmox-rmem` configuration around a migration. The installer
deliberately leaves `/etc/proxmox-rmem/` in place, so you own the
safety copy:

```sh
proxmox-rmem-helper --backup    # BEFORE installing pve-real-memory,
                                # if you may want to roll back later
proxmox-rmem-helper --restore   # when rolling back: unpacks the saved
                                # directory (survives a purge of the
                                # old package; restart proxmox-rmem
                                # afterwards)
proxmox-rmem-helper --purge     # final cleanup once the migration is
                                # confirmed good: removes
                                # /etc/proxmox-rmem from the host
```

`--backup` tars the **whole** `/etc/proxmox-rmem` directory —
`config.json`, the `id_rsa_monitor` key (losing it means redeploying
authorized_keys on every guest) and the install stamp — into
`/var/backups/proxmox-rmem/etc-proxmox-rmem.tar.gz` (mode 0600, since
it holds a private key); `--restore` unpacks it back with the original
permission bits. The PVE patch itself is deliberately not part of any
snapshot: copying `QemuServer.pm` over a possibly-newer installed file
is the old `.bak` downgrade defect — each project's installer applies
its own patch on the live module.
If the source is missing (no config dir / no archive) each prints
"nothing to do" and exits 0 — that is a success, not an error.
`--purge` refuses to delete without an existing backup (the dir may
hold the only copy of the monitoring SSH key) — run `--backup` first,
or `--purge --now` to override; the backup archive itself is never
deleted. All messages go to stdout; a successful run reports paths,
file/byte counts and a sha256 prefix, and notes whether it replaced an
existing backup/config. Writes are atomic (temp+rename); archive
entries with unsafe paths are refused.

## Development

Everything runs in local docker, no host Go toolchain needed:

```sh
make test    # go test ./... inside golang:1.26 (perl -c tests included)
make vet
make build   # static linux/amd64 + linux/arm64 binaries:
             #   bin/pve-real-memory-linux-{amd64,arm64}
             #   bin/proxmox-rmem-helper-linux-{amd64,arm64}
```

Tested against the `vmstatus()` source of Proxmox qemu-server 9.2 and
9.3 (fixtures in `internal/patch/testdata/`); the patcher refuses to
touch a file it can't anchor with a clear error instead of guessing.

The contribution flow — one branch per feature, the PR gates, the
known traps — is in [CONTRIBUTING.md](CONTRIBUTING.md).

### Versioning

There is no version file to keep in sync: every build stamps
`git describe --tags --always` (`-dirty` suffix when the tree is
unclean) into both binaries via ldflags. It is shown by
`pve-real-memory version` / `--version`, as the first line of
`pve-real-memory status`, in the daemon's startup log, and via
`go version -m <binary>`. Cutting a release is one annotated tag:

```sh
make tag TAG=v1.0.0    # git tag -a v1.0.0
make build             # bin/*-linux-* now report "v1.0.0"
```

`make version` prints what the next build will embed. Pushing a `v*`
tag makes `.github/workflows/build-release.yml` run the same checks,
build both architectures (arm64 natively) and publish the GitHub
release with its binaries and changelog.

## Security notes

- Override store is a `0755` tmpfs runtime dir with `0644` files —
  only this daemon writes them (atomically, no `/tmp`, no symlink
  race); the read side is world-readable on purpose because the Perl
  hook runs as `www-data` in pveproxy workers. Values are plain
  integers validated at both ends.
- SSH: strict host keys by default, key permissions enforced, overall
  deadline on every dial/handshake/command.
- HTTP: TLS verified unless you opt in per source; response size capped;
  malformed/negative/float payloads rejected, never written as overrides.
- The binary itself only needs root for lifecycle verbs; the patch is
  explicit, marker-bounded and reversible to the byte.
- install.sh fails closed on checksums: the binary must match the
  release's `SHA256SUMS` (missing sums or a mismatch stop the install).
  Over HTTPS that removes corrupted/substituted release assets from the
  threat model; a compromised GitHub itself is out of reach of same-origin
  checksums — compare the hash out-of-band if you care about that.
- Found a security issue? Report it privately through the form on the
  Security tab, not as a public issue — scope and process in
  [SECURITY.md](SECURITY.md).
