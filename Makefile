.PHONY: build build-linux node-dist web test fmt run dev dev-hub clean check lint fmt-check web-check e2e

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

# PR gate (D6 §5.1): gofmt/vet + unit tests + frontend typecheck.
check: lint test web-check
	@echo "PR gate OK"

# main gate (D6 §5.2): build the real binary, then run Playwright E1–E10.
e2e: build
	cd test/e2e && E2E_HUB_PORT=45990 npx playwright test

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
