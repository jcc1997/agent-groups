.PHONY: build web test fmt run clean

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

run: build
	./bin/agent-groups hub --data-dir ./data

clean:
	rm -rf bin
