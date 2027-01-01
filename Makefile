.PHONY: build build-linux release node-dist web test fmt run dev dev-hub clean check lint fmt-check web-check test-web test-preview test-frontend verify-web test-architecture test-helpers test-contract test-distributed test-distributed-only test-race verify e2e e2e-only gate

VERSION ?= 0.1.0-dev
# Target OS/arch for the local `make build` (release builds always use
# explicit linux/amd64 in `make release`). Override via GOOS/GOARCH env.
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)

web:
	cd web && pnpm install --frozen-lockfile && pnpm build
	mkdir -p internal/hub/webdist/files
	find internal/hub/webdist/files -mindepth 1 ! -name '.gitkeep' -delete
	cp -R web/dist/. internal/hub/webdist/files/
	touch internal/hub/webdist/files/.gitkeep

# Host build for local dev/tests. All flags (CGO_ENABLED=0, -trimpath,
# -buildvcs=false, ldflags) live in scripts/lib/gobuild.sh and are shared with
# build-linux, release and node-dist.
# `ag` and `agent-groups` are the same binary (#107): bin/ag is a relative
# symlink to bin/agent-groups so either name works from this checkout (the
# installer creates both names in ~/.local/bin; argv[0] does not change the CLI
# behaviour — cmd/agent-groups dispatches on os.Args[1:] only).
build: web
	GOOS="$(GOOS)" GOARCH="$(GOARCH)" ./scripts/build-binary.sh "$(VERSION)" bin/agent-groups
	ln -sfn agent-groups bin/ag

# Manual Linux x86_64 build (with embedded web) for another host, e.g. macOS.
build-linux: web
	GOOS=linux GOARCH=amd64 ./scripts/build-binary.sh "$(VERSION)" bin/agent-groups-linux-amd64

# Single release build entry (used by release.yml): explicit linux/amd64 Hub
# binary + node-dist for all platforms + checksum + deterministic build
# metadata (dist/build-info.json). Same flags as local builds.
release: web
	./scripts/build-release.sh "$(VERSION)"

# Hub-hosted node binaries + manifest for node self-update:
# dist/node/<version>/{manifest.json,agent-groups-<platform>...}.
# scripts/deploy.sh uploads the matching dist/node/<version>/ to the hub's
# <dataDir>/node-dist/<version>/ automatically when it exists.
node-dist: web
	./scripts/build-node-dist.sh "$(VERSION)"

test:
	go test ./...

# Formatting covers every Go file in the repository (cmd, internal, test,
# scripts/livecheck, fixtures), including new untracked files.
fmt:
	gofmt -w $$(git ls-files --cached --others --exclude-standard '*.go' | while IFS= read -r f; do [ -f "$$f" ] && printf '%s\n' "$$f"; done)

fmt-check:
	@files=$$(git ls-files --cached --others --exclude-standard '*.go' | while IFS= read -r f; do [ -f "$$f" ] && printf '%s\n' "$$f"; done); \
	[ -n "$$files" ] || { echo "no Go files found"; exit 1; }; \
	out=$$(gofmt -l $$files); \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint: fmt-check
	go vet ./...

web-check:
	cd web && pnpm typecheck

# W1 Vitest unit tests (in-process jsdom; no Hub, browser or credentials).
# Needs `cd web && pnpm install --frozen-lockfile` once.
test-web:
	cd web && pnpm test:unit

# Preview toolchain regression tests (local stubs; never contacts the Hub host).
test-preview:
	bash test/preview/preview_test.sh

# Repository helper self-tests (temp dirs only; need bash/git, python3,
# sqlite3 CLI, and Node matching .nvmrc: the trial harness uses node:sqlite).
test-helpers:
	@need_node=$$(sed -n 's/^[[:space:]]*v*\([0-9][0-9]*\).*/\1/p' .nvmrc 2>/dev/null | head -n 1); \
	if [ -z "$$need_node" ]; then \
		echo "test-helpers: .nvmrc must name a Node major version" >&2; \
		exit 1; \
	fi; \
	if ! command -v node >/dev/null 2>&1; then \
		echo "test-helpers: node not found; test/trials/run-tests.sh requires Node $$need_node from .nvmrc (source .dev/env.sh or activate Node $$need_node)" >&2; \
		exit 1; \
	fi; \
	got=$$(node -v 2>/dev/null | sed -n 's/^v\([0-9][0-9]*\).*/\1/p'); \
	if [ "$$got" != "$$need_node" ]; then \
		echo "test-helpers: test/trials/run-tests.sh requires Node $$need_node from .nvmrc, active node is $$(node -v 2>/dev/null || echo unknown); activate Node $$need_node or source .dev/env.sh" >&2; \
		exit 1; \
	fi
	bash scripts/test-bootstrap-watch.sh
	python3 scripts/test-check-job.py
	bash scripts/test-heavy-gate.sh
	node scripts/test-gate.mjs
	node scripts/test-e2e-shards.mjs
	bash scripts/test-verify-parallel.sh
	bash scripts/test-dev-watch.sh
	bash test/trials/run-tests.sh
	bash scripts/test-dev-task-scripts.sh
	bash scripts/test-dev-gc-worktrees.sh
	bash scripts/test-dev-migrate-repo.sh
	bash scripts/test-install-node.sh
	bash scripts/test-uninstall-node.sh
	bash scripts/test-deploy-backup.sh
	bash scripts/test-release-record.sh

# G2 architecture boundaries + workflow/CI gate structure (non-cached).
test-architecture:
	go test ./test/architecture -count=1

# PR gate (D6 §5.1 + G3 + ENG-12): gofmt/vet + Go unit tests + architecture
# contract + helper self-tests + frontend typecheck + web unit tests + preview
# toolchain regression tests.
check: lint test test-architecture test-helpers web-check test-web test-preview
	@echo "PR gate OK"

# Contract suites (G2 architecture boundaries, R1 runtime conformance ×3).
# No browser or built binary needed.
test-contract: test-architecture
	go test ./internal/runtime -run TestRuntimeConformance -count=3

# Distributed harness against the real binary: F1–F11 in strict mode (a SKIP
# fails too). Single runner; do not run alongside `make e2e`.
test-distributed: build
	$(MAKE) test-distributed-only

test-distributed-only:
	node test/distributed/run.mjs --strict --bin ./bin/agent-groups

# Race detector over Node lifecycle, all runtime packages, and the control
# plane packages that handle delivery, concurrency and SQLite persistence.
# Give the run headroom on loaded or slow machines (`go test`'s default 10m
# timeout has tripped `make verify` under load); package coverage is unchanged.
test-race:
	go test -race ./internal/node ./internal/runtime/... ./internal/app ./internal/hub ./internal/infra/sqlite -count=1 -timeout=20m

# main gate (D6 §5.2): build the real binary, then run every Playwright spec in
# parallel shards (default 4; each shard has its own hub and Vite port).
# Override with E2E_SHARDS=N E2E_PORT_BASE=P.
e2e: build
	$(MAKE) e2e-only

e2e-only:
	node test/e2e/run-shards.mjs --shards $${E2E_SHARDS:-4} --base-port $${E2E_PORT_BASE:-46400}

# Unified frontend verification entry (issue #68 T2): one shared `make build`
# (web/dist + bin/agent-groups), then typecheck + Vitest + Playwright with a
# single log directory and summary (`.dev/test-frontend/<ts>/summary.md`).
#   make test-frontend                               # full: build + Vitest + Playwright
#   make test-frontend SMALL=1 CHANGED="web/src/..." # changed-paths quick set
#   make test-frontend LIST=1                        # print the plan only
#   make test-frontend ONLY=e2e SKIP_BUILD=1         # reuse existing build artifacts
#   make test-frontend PARALLEL=1 SHARDS=2           # Vitest + e2e concurrently
#   make test-frontend WITH_PREVIEW=1                # also run preview toolchain suite
# `make build` runs `vue-tsc --noEmit` via `pnpm build`, so a full run reports
# typecheck as covered by the build; with SKIP_BUILD=1 (or a quick set without
# e2e) the script runs `pnpm typecheck` separately.
test-frontend:
	node scripts/test-frontend.mjs \
		$(if $(CHANGED),--changed "$(CHANGED)") \
		$(if $(SMALL),--small) \
		$(if $(SKIP_BUILD),--skip-build) \
		$(if $(ONLY),--only "$(ONLY)") \
		$(if $(SHARDS),--shards $(SHARDS)) \
		$(if $(BASE_PORT),--base-port $(BASE_PORT)) \
		$(if $(PARALLEL),--parallel) \
		$(if $(WITH_PREVIEW),--with-preview) \
		$(if $(LIST),--list)

# Alias for the unified frontend verification entry.
verify-web: test-frontend

# Full local verification ladder for a candidate SHA (G3): independent stages
# run in parallel (stage 1), then build the binary once and run distributed ->
# e2e serially (stage 2); fail-fast with per-stage logs and timing in
# .dev/evidence/verify-<sha>-<utc>/. The e2e stage goes through the unified
# `test-frontend SKIP_BUILD=1 ONLY=e2e` entry (#68) so it reuses the build from
# test-distributed. Prerequisites: docs/engineering/ci.md.
verify:
	./scripts/verify-parallel.sh

# Unified verification entry (issue #67 Phase 1, plan B): builds the check plan
# from changed paths (`scripts/changed-checks.mjs --json`), runs every planned
# command through the heavy-gate mutex (`scripts/heavy-gate.sh`) fail-fast, and
# records one TSV row per check under `.dev/evidence/gates/`.
#   make gate                  # plan + run for the current diff vs origin/main
#   GATE_BASE=<ref> make gate  # diff against another base
#   GATE_DRY=1 make gate       # print the plan only (no checks run)
gate:
	GATE_BASE="$(GATE_BASE)" GATE_DRY="$(GATE_DRY)" node scripts/gate.mjs

run: build
	./bin/agent-groups hub --data-dir ./data

# Development loop: Vite HMR for the SPA plus a hub that rebuilds and restarts
# on cmd/ and internal/ changes (Go sources and embedded assets; `.dev/` is
# gitignored; data goes to `.dev/data`).
dev:
	./scripts/dev.sh

# Backend only: hot-reloaded hub, no Vite (open the page served by the hub, or
# your own frontend build via `--web-dir`).
dev-hub:
	./scripts/dev.sh --hub-only

clean:
	rm -rf bin
