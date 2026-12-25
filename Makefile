.PHONY: build build-linux node-dist web test fmt run dev dev-hub clean check lint fmt-check web-check test-web test-preview test-contract test-distributed test-race verify e2e

VERSION ?= 0.1.0-dev

web:
	cd web && pnpm install --frozen-lockfile && pnpm build
	mkdir -p internal/hub/webdist/files
	find internal/hub/webdist/files -mindepth 1 ! -name '.gitkeep' -delete
	cp -R web/dist/. internal/hub/webdist/files/
	touch internal/hub/webdist/files/.gitkeep

build: web
	go build -ldflags "-X main.version=$(VERSION)" -o bin/agent-groups ./cmd/agent-groups

# Manual deploy helper: build the Linux x86_64 binary (with embedded web) on a
# different host, e.g. macOS. CI (ubuntu-latest) can use `make build` directly.
build-linux: web
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-X main.version=$(VERSION)" -o bin/agent-groups-linux-amd64 ./cmd/agent-groups

# Hub-hosted node binaries + manifest for node self-update:
# dist/node/<version>/{manifest.json,agent-groups-<platform>...}.
# scripts/deploy.sh uploads the matching dist/node/<version>/ to the hub's
# <dataDir>/node-dist/<version>/ automatically when it exists.
node-dist: web
	./scripts/build-node-dist.sh "$(VERSION)"

test:
	go test ./...

fmt:
	gofmt -w $$(find cmd internal -name '*.go')

fmt-check:
	@files=$$(gofmt -l cmd internal); \
	if [ -n "$$files" ]; then echo "gofmt needed:"; echo "$$files"; exit 1; fi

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

# PR gate (D6 §5.1 + G3): gofmt/vet + Go unit tests + frontend typecheck +
# web unit tests + preview toolchain regression tests.
check: lint test web-check test-web test-preview
	@echo "PR gate OK"

# Contract suites (G2 architecture boundaries, R1 runtime conformance ×3,
# A1 acceptance behavior contract). No browser or built binary needed.
test-contract:
	go test ./test/architecture -count=1
	go test ./internal/runtime -run TestRuntimeConformance -count=3
	go test ./internal/app -run 'TestAcceptanceContract' -count=1

# Distributed harness against the real binary: F1–F11 in strict mode (a SKIP
# fails too). Single runner; do not run alongside `make e2e`.
test-distributed: build
	node test/distributed/run.mjs --strict --bin ./bin/agent-groups

# Race detector over Node lifecycle + all runtime packages.
test-race:
	go test -race ./internal/node ./internal/runtime/... -count=1

# main gate (D6 §5.2): build the real binary, then run every Playwright spec in
# parallel shards (default 4; each shard has its own hub and Vite port).
# Override with E2E_SHARDS=N E2E_PORT_BASE=P.
e2e: build
	node test/e2e/run-shards.mjs --shards $${E2E_SHARDS:-4} --base-port $${E2E_PORT_BASE:-46400}

# Full local verification ladder for a candidate SHA (G3): sequential and
# fail-fast, since the distributed harness and E2E both assume a single runner
# (shared ports/temp state). Prerequisites: docs/engineering/ci.md.
verify:
	$(MAKE) check
	$(MAKE) test-contract
	$(MAKE) test-race
	$(MAKE) test-distributed
	$(MAKE) e2e
	@echo "VERIFY OK"

run: build
	./bin/agent-groups hub --data-dir ./data

# Development loop: Vite HMR for the SPA plus a hub that rebuilds and restarts
# on Go changes (`.dev/` is gitignored; data goes to `.dev/data`).
dev:
	./scripts/dev.sh

# Backend only: hot-reloaded hub, no Vite (open the page served by the hub, or
# your own frontend build via `--web-dir`).
dev-hub:
	./scripts/dev.sh --hub-only

clean:
	rm -rf bin
