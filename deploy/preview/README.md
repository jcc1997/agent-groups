# Acceptance previews (Docker + Caddy + scripted fake runtime)

One isolated Hub per unmerged PR on the Hub host, reachable as
`https://43-153-79-19.sslip.io:<9000-9100>`. Every `up` wipes that preview's
data directory, so the Hub starts empty, generates a random boss token on
first start, and `preview.sh` prints a ready-to-open (logged-in) URL. The
production instance and `/var/lib/agent-groups` are never touched.

## What runs where

```
leader machine (repo checkout)                 Hub host 43.153.79.19
┌─────────────────────────────┐   ssh/docker  ┌──────────────────────────────────────┐
│ preview.sh up --pr <ref>    │ ────────────► │ docker: ag-preview-<name>             │
│  - git archive <ref>        │               │   1G / 1 cpu, 127.0.0.1:<port+10000>  │
│  - pnpm build + go build    │               │   /data = fresh throwaway dir         │
│  - docker build/run via ssh │               │   /scripts/<name>.yaml (ro, optional) │
└─────────────────────────────┘               │ Caddy: https://<domain>:<port>        │
                                              └──────────────────────────────────────┘
```

- The binary inside the image is built from the PR ref (web UI embedded), so
  `GET /api/v1/meta` reports `version=preview-<shortsha>`.
- The container listens on `4517`; Docker publishes it on the host only at
  `127.0.0.1:<port + 10000>`. Caddy terminates TLS on the public port and
  proxies to it. The 9000-9100 range is the one opened in the firewall.
- Preview data lives in `/opt/agent-groups-preview/data/<name>` (wiped on every
  `up`); the optional fake-runtime script is copied to
  `/opt/agent-groups-preview/scripts/<name>.yaml` and mounted read-only.
- Caddy state: `/etc/caddy/preview.caddy` (generated from
  `/opt/agent-groups-preview/caddy/*.caddy`, imported by `/etc/caddy/Caddyfile`).

## Prerequisites

- Hub host: Docker (`dnf install docker-ce docker-ce-cli containerd.io`),
  Caddy v2, ports 9000-9100 open, ssh key access as root.
- Leader machine: `git`, `go`, `node` + `pnpm` (the web UI is built from the PR
  source), `ssh`, `tar`, `curl`.

Environment overrides (defaults in `preview.sh`): `PREVIEW_REMOTE`,
`PREVIEW_SSH_KEY`, `PREVIEW_ORIGIN`, `PREVIEW_PORT_MIN/MAX`,
`PREVIEW_PNPM`, `PREVIEW_MEMORY`.

## Usage

```sh
# build + start a preview for an unmerged PR branch (default --script start)
deploy/preview/preview.sh up --pr issue/01-clean-start

# → https://43-153-79-19.sslip.io:9000/?token=<random>

deploy/preview/preview.sh list
deploy/preview/preview.sh url  --name <name>
deploy/preview/preview.sh logs --name <name>
deploy/preview/preview.sh down --name <name>          # stop + remove URL
deploy/preview/preview.sh down --name <name> --purge  # also data + image
```

`up` prints the ready URL. Put it in the Leader room via `room_say`, or in
the `url` of the request part (for example a Final Rollup, Proposal or
Handback request) so the boss can click it; the `?token=` link logs the boss
in automatically.

Options: `--name NAME` (default: slugified branch name + short SHA), `--port N`
(9000-9100, default: first free port), `--script NAME` (default `start`).
Ports are allocated from the 9000-9100 range by scanning the state files, so
several previews can run side by side (memory allows ~2 on the 3.5G host with
the 1G cap).

## Fresh data dir and fake-runtime script

Every `up` removes `/opt/agent-groups-preview/data/<name>` and starts the Hub
on an empty directory. On first start the Hub creates a random boss token and
logs its one-time access URL (`open: …?token=…`); `preview.sh` waits for the
Hub to answer, reads that token from the container logs, validates its shape,
and prints `https://43-153-79-19.sslip.io:<port>/?token=<token>`. Tokens are
random and differ on every `up`.

`--script <name>` (default `start`) ships `test/e2e/scripts/<name>.yaml` from
the repo, mounts it read-only at `/scripts/<name>.yaml`, and starts the
container with `AG_E2E_FAKE_RUNTIME=1`, `AG_FAKE_SCRIPT=/scripts/<name>.yaml`
and `AG_FAKE_SCRIPT_SPEED=1`. `--script none` starts a plain empty Hub without
the fake runtime or any script. Available scripts (see
[test/e2e/scripts/README.md](../../test/e2e/scripts/README.md)):

- `start.yaml`: happy start using today's tools.
- `p0.yaml`: full PRD P0 flow sketch (the format loads today; some tools are
  not implemented yet).
- `error-unknown-tool.yaml`: E2E error case (first step calls an unknown tool).

The entrypoint writes the preview's `config.toml`: binds `0.0.0.0:4517`,
advertises the public port URL, and disables autogit/obs.

## Access control

The preview reuses the app's own boss login: the random first-run boss token is
carried in the URL as `?token=`. Requests without a token get `401` (the SPA
still loads, but the API is closed). `preview.sh url --name <name>` prints the
link again. The token is a throwaway preview credential, never a production
secret.

## Input and state safety

- `--name` and `--script` are restricted to `[a-z0-9][a-z0-9._-]*`; `--script`
  must name an existing `test/e2e/scripts/<script>.yaml` (or `none`), validated
  before any remote call. `--pr` is resolved to a commit SHA with
  `git rev-parse`, and the raw ref is not stored in the state file. `--port`
  must be numeric and within 9000-9100.
- State files (`$PREVIEW_ROOT/state/<name>.env`) are parsed as data line by
  line, never sourced. `CONTAINER`/`IMAGE` read from a state file are validated
  before Docker sees them, and the boss token read from the container must be
  token-shaped (`[A-Za-z0-9][A-Za-z0-9._-]*`).
- State and Caddy files are written over stdin (not through an unquoted remote
  here-document), so the Hub host shell does not interpret their values.
- `make test-preview` (also part of `make check`) runs the regression suite in
  `test/preview/preview_test.sh`: 11 cases using stubbed
  `ssh`/`docker`/`caddy`/`curl`/`ss`/`go` and a temporary `PREVIEW_ROOT`; it
  never contacts the Hub host or reads/writes `~/.agent-groups`.

## Risks / rollback

- Caddy change is one `import` line; the original file is backed up as
  `/etc/caddy/Caddyfile.preview-backup`. `caddy validate` runs before every
  reload, so a bad preview block never replaces a working config.
- Containers are capped at 1G/1cpu and have their own data dir. Removing
  Docker entirely (`dnf remove docker-ce ...` + `rm -rf /opt/agent-groups-preview`)
  undoes the machine prep; the production hub keeps running on its own systemd
  unit throughout.
