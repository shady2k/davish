.PHONY: dev build panel-assets panel-linux panel-macos check fork-check lint test test-integration frontend-install hooks sshd-up sshd-down sshd-keys bench

FRONTEND := frontend
COMPOSE  := docker compose -f test/sshd/compose.yml

dev:
	wails dev

build:
	wails build

# The downloadable panel serves HTTP without the desktop WebView.
panel-assets:
	cd $(FRONTEND) && npm exec -- vite build --mode panel

panel-linux: panel-assets
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags panel -trimpath -o build/bin/davish-linux-amd64 .

# Native counters on macOS use cgo and the system SDK.
panel-macos: panel-assets
	CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -tags panel -trimpath -o build/bin/davish-darwin-arm64 .
	CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -tags panel -trimpath -o build/bin/davish-darwin-amd64 .
	lipo -create build/bin/davish-darwin-arm64 build/bin/davish-darwin-amd64 -output build/bin/davish-darwin-universal

# Start time and idle memory of the built app; run `make build` first.
bench:
	./scripts/bench.sh

frontend-install:
	cd $(FRONTEND) && npm ci

# The fork boundary runs before a push, not after CI (docs/fork-boundary.md).
hooks:
	git config core.hooksPath .githooks

lint:
	go vet ./...
	golangci-lint run
	cd $(FRONTEND) && npm run check && npm run lint

test:
	go test -race ./...
	cd $(FRONTEND) && npm run test

# The fork boundary first: it fails in seconds, before lint and the test suite
# (docs/fork-boundary.md). The rules come from origin/main, so a branch cannot
# widen the boundary it has to pass.
fork-check:
	scripts/fork-gate.sh --trusted-base origin/main

check: fork-check lint test

# One package at a time: the conn tests restart the shared sshd container,
# which would drop the connections of packages running alongside.
test-integration:
	go test -race -p 1 -tags=integration ./...

# Test keys are not committed; generate a throwaway pair on first use.
sshd-keys:
	@test -f test/sshd/keys/client_ed25519 || { \
		mkdir -p test/sshd/keys && \
		ssh-keygen -q -t ed25519 -N '' -C davish-test-client -f test/sshd/keys/client_ed25519 && \
		ssh-keygen -q -t ed25519 -N '' -C davish-test-host -f test/sshd/keys/host_ed25519; }

sshd-up: sshd-keys
	$(COMPOSE) up -d --build --wait

sshd-down:
	$(COMPOSE) down
