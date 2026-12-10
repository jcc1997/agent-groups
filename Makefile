.PHONY: build web test fmt run clean check lint fmt-check web-check e2e

VERSION ?= 0.1.0-dev

web:
	cd web && pnpm install --frozen-lockfile && pnpm build
	mkdir -p internal/hub/webdist/files
	find internal/hub/webdist/files -mindepth 1 ! -name '.gitkeep' -delete
	cp -R web/dist/. internal/hub/webdist/files/
	touch internal/hub/webdist/files/.gitkeep

build: web
	go build -ldflags "-X main.version=$(VERSION)" -o bin/agent-groups ./cmd/agent-groups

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

clean:
	rm -rf bin
