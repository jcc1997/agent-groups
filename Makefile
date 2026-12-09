.PHONY: build test fmt run clean

VERSION ?= 0.1.0-dev

build:
	go build -ldflags "-X main.version=$(VERSION)" -o bin/agent-groups ./cmd/agent-groups

test:
	go test ./...

fmt:
	gofmt -w $$(find cmd internal -name '*.go')

run: build
	./bin/agent-groups hub --data-dir ./data

clean:
	rm -rf bin
