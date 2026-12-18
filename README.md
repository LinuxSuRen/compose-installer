<p align="center"><img src="docs/logo.svg" width="120" alt="compose-installer logo"></p>

# compose-installer

[![CI](https://github.com/LinuxSuRen/compose-installer/actions/workflows/ci.yml/badge.svg)](https://github.com/LinuxSuRen/compose-installer/actions/workflows/ci.yml)
[![Release](https://github.com/LinuxSuRen/compose-installer/actions/workflows/release.yml/badge.svg)](https://github.com/LinuxSuRen/compose-installer/actions/workflows/release.yml)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

**Pack and install [docker compose](https://docs.docker.com/compose/) products — offline or online, from a browser, a phone, or a terminal.**

Shipping a compose-based product to a customer machine usually means a pile of
hand-written scripts: pull every image, `docker save`, copy configs, install
docker on an air-gapped Ubuntu box, generate `.env`, pray. compose-installer
turns that experience into two buttons — or two CLI commands:

- **Pack** (on an online machine with docker): resolves the full image list
  from the compose file, pulls per target architecture, saves everything with
  the project subset and docker/compose install materials into **one tar.gz**.
- **Install** (local or over SSH): uploads the bundle, installs docker when
  missing (offline materials or `get.docker.com`), loads images, assembles
  `.env`, brings the stack up — with live logs all the way.

Zero-config: point it at any compose project and pack. A small
[`compose-installer.json`](docs/config.md) unlocks multi-product /
multi-environment projects, version manifests, required env prompts and more.

Chinese documentation: [README.zh-CN.md](README.zh-CN.md)

## Highlights

Battle-tested details, not just plumbing:

- **Offline & online bundles**, one format — the installer auto-detects
  ([format spec](docs/bundle-format.md)). Online bundles are KB-sized; the
  target pulls images itself.
- **Cross-architecture safe**: multi-arch images are pulled **by platform
  digest** and re-tagged, so `docker save` exports exactly the target platform
  (avoids the containerd-store `content digest not found` trap); the installer
  compares `uname -m` and hard-fails on mismatches before wasting an upload.
- **Profile-trimmed bundles**: selected compose profiles are baked in and the
  `profiles:` markers stripped — self-contained bundles, no `--profile` on the
  target.
- **Pragmatic SSH installs**: key/agent/password auth chain, three-tier sudo
  escalation (root → `sudo -n` → `sudo -S` via stdin), scp→SFTP fallback,
  md5-based incremental upload for GB bundles, sftp subsystem auto-enable.
- **Host conditioning**: docker ≥ 20.10 enforced on cgroup v2 hosts; NAT fix
  for `daemon.json "iptables": false`; inotify/sysctl quotas raised
  idempotently (raise-only) before `compose up`; disk-space checks.
- **Fail-closed `.env`**: template + version-manifest tags + computed defaults
  + user overrides, with `requiredEnv` keys enforced on both UI and backend —
  no silently inherited dev defaults.
- **Web UI, REST API and CLI**: the same engines run in a browser, from the
  mobile clients
  ([Android](https://github.com/LinuxSuRen/compose-installer-android),
  [HarmonyOS](https://github.com/LinuxSuRen/compose-installer-harmony)) via
  [docs/api.md](docs/api.md), or headless on a Linux server via
  [docs/cli.md](docs/cli.md).
- **`doctor` subcommand**: standalone diagnosis of container-network (NAT),
  inotify quota, kernel limits and docker/cgroup mismatches, with copy-paste
  fixes.

## Install

Three paths, same version:

```bash
# 1. go install (Go >= 1.25)
go install github.com/LinuxSuRen/compose-installer@latest

# 2. prebuilt binaries from GitHub Releases
#    https://github.com/LinuxSuRen/compose-installer/releases

# 3. container image (multi-arch, delivery form — Pack tab hidden)
#    Publish to localhost only: the HTTP API has no authentication.
#    Mount the directory holding your bundles: inside the container it is /work.
docker run --rm -p 127.0.0.1:8765:8765 -v "$PWD:/work" \
  ghcr.io/linuxsuren/compose-installer
```

Every distribution path reports the same version: `compose-installer version`
(or `-v`).

When the UI must be reachable from another machine, require a token and open
the page with it once (the UI keeps it for the tab session and sends it as a
bearer header):

```bash
COMPOSE_INSTALLER_TOKEN=$(openssl rand -hex 16) compose-installer -addr 0.0.0.0:8765
# open http://<host>:8765/?token=<the same token>
```

## Quick start

```bash
compose-installer
# compose-installer v0.1.0 started: http://127.0.0.1:8765 (browser opens)
```

1. **Pack page** — pick your compose project directory, product/env/version,
   target architecture; optionally provide a
   [docker-offline installer image](docker-offline/) so the bundle can
   bootstrap docker itself (defaults to
   `ghcr.io/linuxsuren/compose-installer/docker-offline:27.5.1-dind`); press
   **Start**. The bundle lands in `<project>/dist/`.
2. **Install page** — pick the bundle (the manifest summary and required env
   fields appear automatically), choose local or SSH, fill in the required env
   values, press **Start** and watch the logs.

Try the bundled [`example/`](example/) project first — it demonstrates version
manifests, `requiredEnv` and `envRewrites` in ~20 lines.

## CLI (headless Linux servers)

The same binary runs pack and install as subcommands: no browser or open port
needed, logs stream to stdout, and failures exit non-zero.

```bash
# on the target Linux server (as root; no passwords needed)
sudo compose-installer install /data/bundles/app-prod-1.0-linux-amd64-*.tar.gz

# over SSH from an admin machine (key/agent auth)
compose-installer install -host 192.168.1.20 -user ubuntu \
  -ssh-key ~/.ssh/id_ed25519 -env-file ./prod.env ./app-prod.tar.gz

# build a bundle, then inspect it before shipping
compose-installer pack -project ./myapp -env prod -version 1.0
compose-installer manifest ./myapp/dist/*.tar.gz
```

Passwords are read from stdin (`-ssh-password-stdin`, `-sudo-password-stdin`,
`-registry-password-stdin`) and never from command-line flags. Full flag
reference: [docs/cli.md](docs/cli.md). Running without a subcommand still
starts the web UI.

Flags: `-addr` (default `127.0.0.1:8765`, auto-falls-forward when busy),
`-open-browser=false`, `-hide-pack-tab` (delivery form),
`-auth-token` (require a bearer token, or set `COMPOSE_INSTALLER_TOKEN`),
`-v`. Diagnose a docker host:

```bash
compose-installer doctor   # exit 0 healthy / 1 issues found / 2 cannot diagnose
```

`version` prints the semantic build version (`compose-installer version`);
`-v` is the shorthand.

## Configuring your project

Without configuration, any compose project works (auto-detected compose file,
single `prod` environment). Add [`compose-installer.json`](docs/config.md) for:

```json
{
  "defaultProduct": "platform",
  "products": {
    "platform": {
      "composeFiles": {"prod": "docker-compose.yml", "test": "docker-compose.test.yml"},
      "versions": {"prod": "versions/prod.json"},
      "requiredEnv": ["JWT_SECRET"],
      "envRewrites": {"UPLOADS_HOST_PATH": "{installDir}/data/uploads"}
    }
  }
}
```

Version manifests map a major version to per-component image tags — partial
releases only bump what changed:

```json
{"latest": "1.0", "versions": {"1.0": {"backend": "0.0.23", "frontend": "0.0.23"}}}
```

## Docker offline materials

`docker-offline/` builds the companion image carrying docker/compose binaries
and systemd units, extracted into offline bundles. The
[Docker Offline Image](.github/workflows/docker-offline.yml) workflow builds
every tag in [`docker-offline/build-matrix.env`](docker-offline/build-matrix.env)
for amd64 + arm64; to build one locally:

```bash
cd docker-offline
docker buildx build --platform linux/amd64,linux/arm64 \
  -t ghcr.io/linuxsuren/compose-installer/docker-offline:27.5.1-dind --push .
```

## Documentation

- [Project configuration](docs/config.md)
- [Bundle format](docs/bundle-format.md)
- [CLI reference](docs/cli.md)
- [REST API (mobile clients)](docs/api.md)
- [Example project](example/)

## Security

- The HTTP API can write files and run privileged installs, and it has **no
  user accounts**. It binds `127.0.0.1` by default; when exposing it
  (containers, LAN access, phones) set `-auth-token` (env
  `COMPOSE_INSTALLER_TOKEN`) or put an authenticating TLS reverse proxy in
  front, and publish the container port on localhost. `POST` requests require
  `Content-Type: application/json` and same-host `Origin`, but that only stops
  drive-by browser requests.
- Bundles are treated as untrusted input: manifest names/paths are validated
  before anything is removed, chowned or executed on the target.
- Passwords (SSH, sudo, registry) are passed via stdin / the SSH transport and
  never appear as command-line arguments; the temporary sudo credential file
  on the target is 0600 and removed when the install ends.

## Contributing

Issues and pull requests are welcome. Open an issue first for larger changes;
keep PRs focused on one topic. See [LICENSE](LICENSE) (Apache-2.0).

## Origin

Distilled from a production robot-platform deployment tool that has been
packing and installing multi-arch, offline-first compose products in the field
— the hard-won behaviors (digest pulls, sudo chains, NAT fixes, quota tuning)
are preserved, the product-specific parts are now configuration.
