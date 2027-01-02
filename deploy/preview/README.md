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
- Leader machine: `git`, `go` (the exact version pinned in `go.mod`), Node 24,
  `pnpm` 10 (the web UI is built from the PR source), `ssh`, `tar`, `curl`.
  `up` checks the local toolchain against the release toolchain (`go.mod`,
  Node 24 / pnpm 10 as in `.github/workflows/ci.yml`) and refuses to build on a
  mismatch; set `PREVIEW_ALLOW_TOOLCHAIN_MISMATCH=1` only to override.
- SSH defaults are project/team-level and strict: remote
  `root@43.153.79.19`, key `~/.ssh/agent_groups_preview`, known_hosts
  `~/.ssh/known_hosts`, with `BatchMode=yes`, `StrictHostKeyChecking=yes` and
  `ConnectTimeout=15` (`accept-new` is not used). Override
  `PREVIEW_REMOTE`, `PREVIEW_SSH_KEY`, `PREVIEW_KNOWN_HOSTS` or
  `PREVIEW_SSH_OPTS` for a different team key; put the host key in
  `known_hosts` explicitly (for example `ssh-keyscan -t ed25519 <host>`).

Environment overrides (defaults in `preview.sh`): `PREVIEW_REMOTE`,
`PREVIEW_SSH_KEY`, `PREVIEW_KNOWN_HOSTS`, `PREVIEW_SSH_OPTS`,
`PREVIEW_ORIGIN`, `PREVIEW_DOMAIN`, `PREVIEW_ROOT`, `PREVIEW_PORT_MIN`,
`PREVIEW_PORT_MAX`, `PREVIEW_BACKEND_OFFSET`, `PREVIEW_PNPM`, `PREVIEW_NODE`,
`PREVIEW_GO`, `PREVIEW_NODE_MAJOR`, `PREVIEW_PNPM_MAJOR`,
`PREVIEW_ALLOW_TOOLCHAIN_MISMATCH`, `PREVIEW_LOCK_TIMEOUT`,
`PREVIEW_LOCK_TTL`, `PREVIEW_TTL_HOURS`, `CADDYFILE`, `CADDY_PREVIEW_FILE`,
`PREVIEW_MEMORY`, `PREVIEW_CPUS`.

## Usage

```sh
# build + start a preview for an unmerged PR branch (default --script start)
deploy/preview/preview.sh up --pr issue/01-clean-start

# → https://43-153-79-19.sslip.io:9000/?token=<random>

deploy/preview/preview.sh list
deploy/preview/preview.sh url  --name <name>
deploy/preview/preview.sh logs --name <name>
deploy/preview/preview.sh down --name <name>          # stop + remove URL
deploy/preview/preview.sh down --name <name> --purge  # also data + context + image
deploy/preview/preview.sh gc                         # reclaim previews older than PREVIEW_TTL_HOURS (default 24h)
```

`up` prints the ready URL. Put it in the Leader room via `room_say`, or in
the `url` of the request part (for example a Final Rollup, Proposal or
Handback request) so the boss can click it; the `?token=` link logs the boss
in automatically.

Options: `--name NAME` (default: slugified branch name + short SHA), `--port N`
(9000-9100, default: first free port), `--script NAME` (default `start`).
Ports are allocated from the 9000-9100 range under a remote lock
(`$PREVIEW_ROOT/.lock`, stale after `PREVIEW_LOCK_TTL=300` seconds, wait up to
`PREVIEW_LOCK_TIMEOUT=30` seconds) and recorded in
`$PREVIEW_ROOT/state/<name>.reserve` until the state file is written, so
several previews can run side by side without racing for a port (memory allows
~2 on the 3.5G host with the 1G cap). An explicit `--port` is rejected if its
port is reserved/used by another preview state or its backend port is already
listening; the automatic allocator skips both.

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
- `p0.yaml`: full PRD P0 flow (F1–F4) using today's real tools and parameters;
  drives the first-round P0 acceptance links below.
- `error-unknown-tool.yaml`: E2E error case (first step calls an unknown tool).

The entrypoint writes the preview's `config.toml`: binds `0.0.0.0:4517`,
advertises the public port URL, and disables autogit/obs.

## First-round P0 acceptance links

First-round acceptance (PRD 7.6) needs two links backed by the same scripted
P0 flow (`test/e2e/scripts/p0.yaml`). Both start a fresh empty Hub with
`--script p0`; the fake runtime script and all Hub data live only in that
preview's isolated `/opt/agent-groups-preview/data/<name>` directory, never in
production data.

**1. Walk through from scratch** (empty Hub, Boss clicks and types):

```sh
deploy/preview/preview.sh up --pr issue/10-integration --script p0 --name issue10-p0-walk
```

Open the printed URL. Complete first-run setup with the fake runtime for CoS;
then in CoS Chat send an idea (for example `我想做一个记账本，断网的时候也能记账`),
answer CoS's question (for example `断网时也要能新增和修改`), optionally open
the whiteboard link CoS sends, and send `开工`. Before `开工` Boss speaks; after
`开工` the Leader/Niuma handoffs, Handback, Final Rollup and second issue
assignment happen with no further Boss actions. CoS replies from the script
regardless of the exact wording Boss uses.

**2. Completed state** (the same P0 script already played to the end):

```sh
deploy/preview/preview.sh up --pr issue/10-integration --script p0 --name issue10-p0-done
```

`up` prints the ready URL. Pass that URL to the preplay helper *before*
sharing the link:

```sh
node test/e2e/preplay-p0.mjs 'https://43-153-79-19.sslip.io:<port>/?token=<token>'
```

`test/e2e/preplay-p0.mjs` only calls the preview Hub's boss HTTP API (it reads
the boss token from the URL, or accepts `--token` / `--timeout <sec>`, default
90s). It creates and starts the fake CoS, completes onboarding (so the Hub's
onboarding kickoff makes CoS speak first), sends the three Boss messages in
order (idea, answer, `开工`), then waits for the automatic cascade and verifies
the final state: project `记账本` with Playbook and `prd.board.jsonl`
(markdown + mermaid), Leader `小周` and Niuma `阿牛`, the first issue accepted
and the second issue open with `小周` as owner, the task done, and the
Handback / Final Rollup requests and decisions in the rooms plus CoS's final
message. On timeout or missing state it exits non-zero listing what is missing.

It never deletes or resets data and never reads/writes Hub files. Rerunning on
an already-completed preview prints the verified summary and exits 0 without
changes; a preview with a different Boss conversation is refused before
anything is written. Once it exits 0, the completed link is ready to share.

```sh
deploy/preview/preview.sh down --name issue10-p0-walk --purge
deploy/preview/preview.sh down --name issue10-p0-done --purge
```

## GitHub Actions: one-click preview (`preview.yml`)

`.github/workflows/preview.yml` wraps the same toolchain as a dispatchable
workflow, so a preview can be published from GitHub without a local checkout
(the runner has no `~/.ssh/agent_groups_preview`; the team key comes from the
`DEPLOY_SSH_KEY` secret). It calls `preview.sh` on the Hub host and never
touches production data, `internal/`, `web/` or the release pipeline.

### Dispatch

Actions → **preview** → *Run workflow* → branch **main** → fill the inputs:

| input | required | default | meaning |
| --- | --- | --- | --- |
| `name` | yes | - | Preview name, `[a-z0-9][a-z0-9._-]*`. Also the branch `preview/<name>`, the container `ag-preview-<name>` and the artifact `preview-<name>-doc`. |
| `prs` | no | empty | PR numbers (`154`), branch names (`issue/31-whiteboard-drag`), or both, comma/space separated. Empty = `origin/main` only. They are merged into `preview/<name>` in the order given. |
| `scenario` | no | `ui-pack` | Scenario manifest `deploy/preview/scenarios/<name>.json`, or `none` for an empty Hub (no fake script, no seed). |
| `action` | no | `up` | `up` = merge + build + start + verify + seed + acceptance doc; `down` = `preview.sh down --name <name> --purge`. |

There is no `/preview` comment trigger, no run on PR open/update and no GitHub
app binding inside the Hub: a preview is always an explicit manual dispatch on
a ref that carries the workflow (normally `main`).

### What `up` does

1. Merges the requested `prs` into `preview/<name>` on top of `origin/main`
   (PR head refs `refs/pull/<N>/head` or `origin/<branch>`; nothing is pushed
   back to the repo). A merge conflict fails the job with
   `merge conflict merging <tok> ... aborting (no preview URL is published)`:
   no preview is started and no URL is printed.
2. Resolves the scenario manifest (`script`, `seed`, `covers`, ...).
3. Runs `preview.sh up --pr HEAD --name <name> --script <script>` (local build
   on the runner, docker build/run over ssh, Caddy on the shared 9000-9100 pool).
4. Verifies `GET /api/v1/health` returns 200 and `GET /api/v1/meta` reports
   `version == preview-<first 7 chars of the integration commit>`; the job fails
   on a mismatch. Then runs the scenario seed with `PREVIEW_URL` and
   `PREVIEW_TOKEN` (for `ui-pack`: project 「ui-pack 体验项目」,
   `prd.board.jsonl` with 5 nodes, `docs/ui-pack-guide.md` and
   `docs/notes/knowledge-tree.md`).
5. Writes the acceptance doc `previews/<name>.md` (PRs with their linked issues
   `#NN` from the PR body, scenario covers, cleanup/TTL) and uploads it as the
   artifact `preview-<name>-doc` (kept 14 days); the same doc is appended to the
   job summary. The doc is checked to be non-empty before the URL is published.

The one-time `?token=` login link is written **only** to that run's job summary
and log; it is never put into the doc, the artifact or the repository. The doc
records the plain base URL (`https://43-153-79-19.sslip.io:<port>`) and says
where the login link lives.

### Scenario manifests

`deploy/preview/scenarios/<name>.json` lines up a fake-runtime script with an
optional seed script:

- `script` (required, string): an existing `test/e2e/scripts/<script>.yaml`, or
  `none` for a plain empty Hub.
- `covers` (required, array of strings): rendered verbatim into the acceptance
  doc's “Scenario covers”.
- `seed` (optional): repo-relative node script run after `up` with
  `PREVIEW_URL` / `PREVIEW_TOKEN`; must exist in the repo.
- `name` / `description` (optional): shown in the doc header.

Shipped: `ui-pack` (`script: p0`, `seed: deploy/preview/scenarios/seed-ui-pack.mjs`,
see [the seed script](scenarios/seed-ui-pack.mjs) and its test).

A freshly started preview Hub's auto-started local node reports `recovering`
for its first ~15s, during which the Hub rejects agent creation (`NODE_OFFLINE`).
The `ui-pack` seed therefore polls `GET /api/v1/nodes` and waits for an `online`
node before creating the fake CoS (`PREVIEW_NODE_ONLINE_TIMEOUT_MS`, default
60000).

### Secrets and permissions

The `up`, `down` and `gc` jobs need two repository secrets:
`DEPLOY_SSH_KEY` (ssh key for `root@43.153.79.19`, written to
`~/.ssh/preview_key` on the runner) and `DEPLOY_KNOWN_HOSTS` (host key lines
for that host, written to `~/.ssh/known_hosts`). The workflow only asks for
`contents: read` and `pull-requests: read` (the latter for `gh pr view`, used
to fill the “关联 issue” column). `action=down` and `action=up` share the
`preview-<name>` concurrency group (`cancel-in-progress: false`), so dispatches
for the same name run one after another.

### TTL and garbage collection

- Manual cleanup: Actions → preview → *Run workflow* → `action=down`, same
  `name` → `preview.sh down --name <name> --purge` removes container, state,
  Caddy block, data, build context and image.
- The `gc` job runs on a schedule (cron `0 */6 * * *`, on `main`) and calls
  `preview.sh gc`, which reclaims previews older than `PREVIEW_TTL_HOURS`
  (default 24h) by state-file mtime.
- `down` is not triggered by merging a PR: until the next `gc`, an abandoned
  preview keeps serving its URL.

### Boundaries

- Manual `workflow_dispatch` only; no comment trigger, no PR-event trigger.
- It runs on a GitHub-hosted runner (Node 24 / pnpm 10 / the Go version in
  `go.mod`, installed by the workflow) and shares the 9000-9100 preview pool
  and remote lock with local `preview.sh` runs.
- It is an acceptance environment, not a CI gate: it does not run tests,
  `make check` or the pr-gate, and it cannot block a merge.
- It never touches production data or the production systemd unit, and adds no
  GitHub coupling to the Hub itself.
- Artifacts are retained 14 days (GitHub default retention applies to the run
  logs/summary). A merged PR leaves nothing behind besides the preview until
  `down`/`gc`.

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
  must be numeric and within 9000-9100; an explicit `--port` whose port is used
  by another preview state or whose backend port is already listening is
  rejected before building, and the default allocation skips both under the
  port lock.
- `up` installs a single `EXIT` trap: on any failure (build error, port/token
  failure, Caddy validate/reload failure, or interruption) it removes the new
  container, state file and Caddy block (re-syncing Caddy), the port
  reservation, the remote context/data directories and the preview image, plus
  the local temp dir. The boss token must have the expected shape before any
  state or Caddy file is written. A preview that never reached `state` still
  leaves a `.reserve` marker only if the remote connection dropped mid-reserve;
  `down --name <name>` and `gc` clean those too.
- `down` removes the container, state file, Caddy block and the
  `scripts/<script>.yaml` file when no remaining preview references that
  script; `--purge` also removes data, context and the image. `gc`
  (`--max-age-hours N`, default `PREVIEW_TTL_HOURS=24`, or `--keep-data`)
  reclaims expired previews by state-file mtime, including stale reservations;
  run it periodically (for example from cron) so the host does not accumulate
  containers, images, contexts and data dirs.
- State files (`$PREVIEW_ROOT/state/<name>.env`) are parsed as data line by
  line, never sourced. `CONTAINER`/`IMAGE`/`SCRIPT` read from a state file are
  validated before Docker or paths see them, and the boss token read from the
  container must be token-shaped (`[A-Za-z0-9][A-Za-z0-9._-]*`).
- State and Caddy files are written over stdin (not through an unquoted remote
  here-document), so the Hub host shell does not interpret their values.
- State files hold the throwaway preview boss token and are written with
  `umask 077` / `chmod 600` (state directory and `$PREVIEW_ROOT` 0700; reserve
  files 0600), readable only by the remote owner. The printed `?token=` URL is
  only the one-time SPA login link: the app stores the token and strips it from
  the address bar, and API/SSE requests send it in the `Authorization: Bearer`
  header, never in the query string.
- `deploy/preview/Dockerfile` pin
  `alpine:3.20@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc`
  (the multi-arch manifest-list digest verified against Docker Hub / the
  registry); update tag and digest together. The Caddy validate
  log uses a unique `mktemp` file that is removed on exit.
- `make test-preview` (also part of `make check`) runs the regression suite in
  `test/preview/preview_test.sh`: 25 cases using stubbed
  `ssh`/`docker`/`caddy`/`curl`/`ss`/`go`/`node`/`pnpm` and a temporary
  `PREVIEW_ROOT`; it never contacts the Hub host or reads/writes
  `~/.agent-groups`.

## Risks / rollback

- Caddy change is one `import` line; the original file is backed up as
  `/etc/caddy/Caddyfile.preview-backup`. `caddy validate` runs before every
  reload, so a bad preview block never replaces a working config.
- Containers are capped at 1G/1cpu and have their own data dir. Removing
  Docker entirely (`dnf remove docker-ce ...` + `rm -rf /opt/agent-groups-preview`)
  undoes the machine prep; the production hub keeps running on its own systemd
  unit throughout.
- Expired previews are reclaimed only when `preview.sh gc` runs (no host-side
  timer is installed by this repo); schedule it if previews are left running.
