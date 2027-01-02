.PHONY: build install test model-check run lint check vuln secrets hooks

# The sqlite-vec-go-bindings cgo package #includes "sqlite3ext.h", which it
# doesn't ship itself; it relies on that header being reachable on the C
# include path. mattn/go-sqlite3 vendors it. This happens to already be
# discoverable on the Linux and macOS GitHub-hosted runner images (likely via
# a preinstalled system sqlite3-dev package), but not on Windows, where the
# build fails with "sqlite3ext.h: No such file or directory". Point CGO at
# go-sqlite3's module directory explicitly so the build is portable rather
# than relying on that platform-specific coincidence.
# $(subst) normalizes to forward slashes: on Windows, `go list` returns a
# backslash-separated path, and an unquoted backslash gets eaten as a shell
# escape character when this expands into a recipe's command line (the
# include path silently collapses, reproducing the same "not found" error).
# Forward slashes are accepted by MinGW GCC on Windows too, so this is safe
# on every platform.
export CGO_CFLAGS := -I$(subst \,/,$(shell go list -m -f '{{.Dir}}' github.com/mattn/go-sqlite3))

# memory_query's keyword search needs SQLite's FTS5, which go-sqlite3 only
# compiles in with this tag. GOFLAGS covers build, test, vet and golangci-lint.
export GOFLAGS := -tags=sqlite_fts5

build:
	CGO_ENABLED=1 go build -o bin/hivemindd ./cmd/hivemindd
	CGO_ENABLED=1 go build -o bin/hivemind ./cmd/hivemind

# Where `make install` puts the binaries; it should be on your PATH.
BINDIR ?= $(HOME)/bin
EXE := $(shell go env GOEXE)

# Builds, swaps in the new binaries and restarts the daemon. A failed stop is
# tolerated (a crashed daemon leaves a stale pid file), but a daemon that still
# answers is not: it would go on running the old code.
install: build
	mkdir -p "$(BINDIR)"
	-bin/hivemind daemon stop
	@if bin/hivemind daemon status >/dev/null; then \
		echo "a hivemindd is still running; stop it (a service: brew services stop hivemindd) and run make install again"; \
		exit 1; \
	fi
	install -m 755 bin/hivemindd "$(BINDIR)/hivemindd$(EXE)"
	install -m 755 bin/hivemind "$(BINDIR)/hivemind$(EXE)"
	"$(BINDIR)/hivemind$(EXE)" daemon start

test:
	go test ./...

# Runs the real embedding model, whose files must already be there (`hivemind
# model download`). It shows that its vectors have not changed.
data_dir = $(if $(HIVEMIND_DATA_DIR),$(abspath $(dir $(HIVEMIND_DATA_DIR))),$(HOME)/.hivemind)
export HIVEMIND_MODEL_DIR ?= $(data_dir)/models
model-check:
	go test -count=1 -tags 'sqlite_fts5 modelfiles' ./internal/localmodel

run: build
	./bin/hivemindd

lint:
	go vet ./...
	golangci-lint run ./...

check: lint test

# Known vulnerabilities in the code paths this module uses, the Go standard
# library's included. Needs the network.
GOVULNCHECK_VERSION ?= v1.11.0
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

# Scans the history of the current branch for secrets.
secrets:
	scripts/betterleaks.sh git . --ignore-file .betterleaksignore --redact=100 --no-banner

# Adds the pre-commit secret scan, leaving other hooks alone.
hooks:
	@hook="$$(git rev-parse --git-path hooks)/pre-commit"; \
	if [ -e "$$hook" ] && ! cmp -s scripts/pre-commit "$$hook"; then \
		echo "$$hook exists and differs; add the lines of scripts/pre-commit to it yourself"; exit 1; \
	fi; \
	mkdir -p "$$(dirname "$$hook")" && install -m 755 scripts/pre-commit "$$hook" && echo "installed $$hook"
	scripts/betterleaks.sh version
