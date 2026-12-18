# CLI mode

The binary runs the same pack and install engines from the command line, for
headless Linux servers where no browser is available. Running the binary
without a subcommand still starts the web UI, so existing deployments are
unchanged.

```text
compose-installer [flags]                     start the web UI (default)
compose-installer pack [flags]                build a bundle on a docker host
compose-installer install [flags] <bundle>    install a bundle (local or SSH)
compose-installer manifest [flags] <bundle>   print a bundle's manifest
compose-installer doctor                      diagnose the docker host
compose-installer version                     print the version
```

All logs stream to stdout with timestamps; failures exit non-zero and print the
cause to stderr. `Ctrl-C` / `SIGTERM` cancels the job and runs cleanup (remote
sessions, temporary files, the sudo credential file).

## Install on the local Linux server

Copy the bundle to the server and run it there. As root no passwords are
needed:

```bash
sudo ./compose-installer install /data/bundles/app-prod-1.0-linux-amd64-*.tar.gz
```

A non-root user needs either direct docker access (docker group / Docker
Desktop) or `-sudo-password-stdin`:

```bash
./compose-installer install -dir ~/app -sudo-password-stdin ./app-prod.tar.gz
```

Common flags:

| Flag | Meaning |
|---|---|
| `-dir` | install directory (default `/opt/<name>` for root, `~/<name>` otherwise) |
| `-env KEY=VALUE` | requiredEnv value (repeatable) |
| `-env-file FILE` | file with `KEY=VALUE` requiredEnv values; `-env` wins |
| `-docker-install` | `auto` (default), `offline`, `skip` |
| `-docker-force` | reinstall docker even when a healthy one exists |
| `-nat-fix` | `restart` (default), `manual`, `skip` |
| `-install-script` / `-install-script-arg` | docker-offline entry point / arguments (default `install.sh` / `--yes`) |
| `-registry`, `-registry-user`, `-registry-password-stdin` | registry login for online bundles |
| `-bundle` | bundle path as a flag instead of the positional argument |

## Install on a remote host over SSH

```bash
# key/agent auth (the default ~/.ssh keys and SSH agent are tried)
./compose-installer install \
  -host 192.168.1.20 -user ubuntu -ssh-key ~/.ssh/id_ed25519 \
  -dir /opt/app -env-file ./prod.env ./app-prod.tar.gz

# password auth: read the password from stdin (prompted without echo on a TTY)
printf '%s\n' "$SSH_PASSWORD" | \
  ./compose-installer install -host 192.168.1.20 -user ubuntu -ssh-password-stdin ./app-prod.tar.gz
```

`-host` implies `-mode remote`. When the login user cannot use passwordless
sudo, the SSH password is reused for sudo by default; for key-only auth add
`-sudo-password-stdin`.

## Build a bundle (pack)

On a machine with docker and network access:

```bash
./compose-installer pack -project ./myapp -env prod -version 1.0
# -> ./myapp/dist/myapp-prod-1.0-linux-amd64-*.tar.gz
```

- `-project` defaults to the current directory; `-env` defaults to `prod` when
  the product defines it, otherwise the only environment.
- Offline bundles extract docker/compose install materials from
  `-installer-image` (default
  `ghcr.io/linuxsuren/compose-installer/docker-offline:27.5.1-dind`). Pass
  `-installer-image ''` to ship no docker materials.
- `-online` produces a KB–MB bundle; the target pulls images and installs
  docker from the network when missing.
- `-profile NAME` is repeatable; selected profiles are baked into the bundle.
- `-platform linux/arm64` cross-packs for another architecture (default: this
  machine).
- Registry credentials: `-registry`, `-registry-user`,
  `-registry-password-stdin` (prompted without echo on a terminal).

## Inspect a bundle

```bash
./compose-installer manifest ./app-prod.tar.gz
./compose-installer manifest -json ./app-prod.tar.gz
```

This reads only `manifest.json` from the archive (no extraction) and is handy
for checking product/env/version/platform/requiredEnv before installing.

## Passwords and secrets

Passwords never belong on a command line. The CLI reads them from stdin:

- `-ssh-password-stdin`
- `-sudo-password-stdin`
- `-registry-password-stdin`

On an interactive terminal the CLI prompts with echo disabled; on piped input
it reads one line per flag (in the same order the flags are processed). The
sudo password is kept on the target in a 0600 temporary file and removed when
the job ends.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | success |
| 1 | pack/install failed (details on stderr) |
| 2 | usage error (unknown flag, missing bundle, invalid mode) |

`doctor` keeps its own contract: 0 healthy, 1 issues found, 2 cannot diagnose.
