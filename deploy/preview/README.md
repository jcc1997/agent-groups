# Acceptance previews (Docker + Caddy + mock data)

One isolated Hub per unmerged PR on the Hub host, reachable as
`https://43-153-79-19.sslip.io:<9000-9100>` and logged in with the instance's
own boss token. The production instance and `/var/lib/agent-groups` are never
touched.

## What runs where

```
leader machine (repo checkout)                 Hub host 43.153.79.19
┌─────────────────────────────┐   ssh/docker  ┌──────────────────────────────────────┐
│ preview.sh up --pr <ref>    │ ────────────► │ docker: ag-preview-<name>             │
│  - git archive <ref>        │               │   1G / 1 cpu, 127.0.0.1:<port+10000>  │
│  - pnpm build + go build    │               │   /data = throwaway dir + fixture    │
│  - docker build/run via ssh │               │ Caddy: https://<domain>:<port>        │
└─────────────────────────────┘               └──────────────────────────────────────┘
```

- The binary inside the image is built from the PR ref (web UI embedded), so
  `GET /api/v1/meta` reports `version=preview-<shortsha>`.
- The container listens on `4517`; Docker publishes it on the host only at
  `127.0.0.1:<port + 10000>`. Caddy terminates TLS on the public port and
  proxies to it. The 9000-9100 range is the one opened in the firewall.
- Preview data lives in `/opt/agent-groups-preview/data/<name>`; the fixture is
  mounted read-only from `/opt/agent-groups-preview/fixtures/<scenario>`.
- Caddy state: `/etc/caddy/preview.caddy` (generated from
  `/opt/agent-groups-preview/caddy/*.caddy`, imported by `/etc/caddy/Caddyfile`).

## Prerequisites

- Hub host: Docker (`dnf install docker-ce docker-ce-cli containerd.io`),
  Caddy v2, ports 9000-9100 open, ssh key access as root.
- Leader machine: `git`, `go`, `node` + `pnpm` (the web UI is built from the PR
  source), `ssh`, `tar`, `curl`.

Environment overrides (defaults in `preview.sh`): `PREVIEW_REMOTE`,
`PREVIEW_SSH_KEY`, `PREVIEW_ORIGIN`, `PREVIEW_ROOT`, `PREVIEW_PORT_MIN/MAX`,
`PREVIEW_PNPM`, `PREVIEW_MEMORY`.

## Usage

```sh
# build + start a preview for an unmerged PR branch
deploy/preview/preview.sh up --pr req/req_20261218T042700_ec32ff06-chat-padding --scenario demo

# → https://43-153-79-19.sslip.io:9000/?token=agb_preview_demo&scenario=demo

deploy/preview/preview.sh list
deploy/preview/preview.sh url  --name chat-padding
deploy/preview/preview.sh logs --name chat-padding
deploy/preview/preview.sh down --name chat-padding          # stop + remove URL
deploy/preview/preview.sh down --name chat-padding --purge  # also data + image
```

`up` prints the ready URL. Put it in the acceptance card/room
(`platform_acceptance_submit` evidence, or `room_say`) so the boss can click it;
the `?token=` link logs the boss in automatically. The `scenario` query
parameter only labels which mock-data fixture is running - a preview instance
serves one scenario, chosen at `up` time (`--scenario`).

Ports are allocated from the 9000-9100 range by scanning the state files, so
several previews can run side by side (memory allows ~2 on the 3.5G host with
the 1G cap).

## Mock data / fixtures

A fixture is a snapshot of a throwaway Hub data directory plus the boss token
it was pinned to:

```
deploy/preview/fixtures/demo/
├── data.tar.gz   # hub.db + file state (projects, boards, knowledge, agents)
├── token         # fixed boss token, e.g. agb_preview_demo
└── README.md
```

Regenerate it (needs `go` + `node`; starts a throwaway hub on a random port,
seeds it through the public HTTP/MCP API, then snapshots it):

```sh
deploy/preview/make-fixture.sh demo
```

Seed scenarios live in `deploy/preview/seed/<scenario>.mjs`; add one file per
new scenario. Fixtures are committed so a given PR SHA + fixture reproduces the
same preview everywhere.

The snapshot's `config.toml` is replaced by the entrypoint: the preview always
binds `0.0.0.0:4517`, advertises the public port URL, and disables autogit/obs.

## Access control

The preview reuses the app's own boss login: the fixture pins a boss token and
the URL carries it as `?token=`. Requests without a token get `401` (the SPA
still loads, but the API is closed). To hand out a preview without sharing the
token, rotate it in the preview UI - but note the fixture token is a mock-data
token, never a production secret.

## Input and state safety

- `--name` and `--scenario` are restricted to `[a-z0-9][a-z0-9._-]*`; the
  scenario must also name an existing `fixtures/<scenario>/data.tar.gz`.
  `--pr` is resolved to a commit SHA with `git rev-parse`, and the raw ref is
  no longer stored in the state file.
- State files (`$PREVIEW_ROOT/state/<name>.env`) are parsed as data line by
  line, never sourced. `CONTAINER`/`IMAGE` read from a state file are validated
  before Docker sees them, and the boss token read from the container must be
  token-shaped (`[A-Za-z0-9][A-Za-z0-9._-]*`).
- State and Caddy files are written over stdin (not through an unquoted remote
  here-document), so the Hub host shell does not interpret their values.
- `make test-preview` (also part of `make check`) runs the regression suite in
  `test/preview/preview_test.sh`. It uses stubbed `ssh`/`docker`/`caddy`/`curl`/
  `ss`/`go` and a temporary `PREVIEW_ROOT`; it never contacts the Hub host.

## Risks / rollback

- Caddy change is one `import` line; the original file is backed up as
  `/etc/caddy/Caddyfile.preview-backup`. `caddy validate` runs before every
  reload, so a bad preview block never replaces a working config.
- Containers are capped at 1G/1cpu and have their own data dir. Removing
  Docker entirely (`dnf remove docker-ce ...` + `rm -rf /opt/agent-groups-preview`)
  undoes the machine prep; the production hub keeps running on its own systemd
  unit throughout.
