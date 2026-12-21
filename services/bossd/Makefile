.PHONY: all all-full format test dev clean build

## all: Clean, format, build, and test
all: clean format build test

## all-full: Clean, format, build, and the exhaustive coverage test suite (test-all)
all-full: clean format build test-all

BIN := ../../bin/bossd

LDFLAGS := -s -w \
	-X github.com/recurser/bossalib/kit/buildinfo.Version=$(or $(VERSION),dev) \
	-X github.com/recurser/bossalib/kit/buildinfo.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown) \
	-X github.com/recurser/bossalib/kit/buildinfo.Date=$(shell date -u '+%Y-%m-%dT%H:%M:%SZ')

## format: Format Go source files (gofmt).
format:
	gofmt -w .

GO_TEST_MAKEFILE := $(lastword $(MAKEFILE_LIST))
include $(dir $(lastword $(MAKEFILE_LIST)))../../mk/go-test.mk
include $(dir $(GO_TEST_MAKEFILE))../../mk/codesign.mk

## BOSSD_DEV_LOG: file the `dev` target appends bossd's stdout+stderr to, so a
## dev-mode daemon (which otherwise logs only to the terminal) leaves a durable
## record to post-mortem after a session wedges or the terminal scrolls away.
## Override to relocate, e.g. `make dev BOSSD_DEV_LOG=/tmp/bossd.log`.
BOSSD_DEV_LOG ?= $(HOME)/.bossanova/logs/bossd-dev.log

## dev: Run the bossd daemon in dev mode (generates protos first if needed).
## Builds bossd AND the co-located `mcp` binary into ../../bin, then runs the
## built bossd from there rather than via `go run`. The daemon resolves the
## trusted MCP binary relative to its own executable (config.ResolveMcpBinary
## prefers `boss-mcp`, then local-dev `mcp`, checking next-to-exe before PATH
## for each name), so a fallback `mcp` must sit next to bin/bossd or every
## spawned agent session launches with no mcp__boss__* tools. `go run` puts the
## executable in a temp dir with no sibling `mcp`, which silently disables the
## boss MCP wiring for all sessions the dev daemon spawns.
##
## Output is tee'd to $(BOSSD_DEV_LOG) (appended, so a crash's log survives the
## next start) while still streaming to the terminal. Without this, dev-mode
## logs vanish with the terminal and failures like a wedged chat cannot be
## diagnosed after the fact.
## `tee -i` ignores SIGINT so Ctrl-C reaches bossd's graceful shutdown; a
## plain tee dies first and bossd's next log write exits it on SIGPIPE.
dev:
	$(MAKE) -C ../.. generate
	$(MAKE) -C ../mcp build
	go build -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd
	@$(CODESIGN_LOCAL) $(BIN) com.bossanova.bossd
	@mkdir -p $(dir $(BOSSD_DEV_LOG))
	@echo "bossd dev log → $(BOSSD_DEV_LOG)"
	@hard=$$(ulimit -Hn); \
	if [ "$$hard" != "unlimited" ] && [ "$$hard" -lt 65536 ]; then \
		printf 'WARNING: hard FD limit is %s; this terminal was likely started under an old `ulimit -n` cap. bossd cannot exceed it (non-root). Start `make dev` from a fresh terminal to get the full 65536.\n' "$$hard" >&2; \
	fi; \
	ulimit -Sn 65536 2>/dev/null || true; \
	$(BIN) 2>&1 | tee -i -a $(BOSSD_DEV_LOG)

## build: Build the bossd binary
build:
	go build -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd
	@$(CODESIGN_LOCAL) $(BIN) com.bossanova.bossd

## clean: Remove build artifacts
clean:
	rm -f $(BIN)
