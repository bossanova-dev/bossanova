.PHONY: all all-full format format-unlocked test dev clean build

## all: Clean, format, build, and test
all: clean format build test

## all-full: Clean, format, build, and the exhaustive coverage test suite (test-all)
all-full: clean format build test-all

# Suppress clang deployment-version warnings from CGO dependencies
export MACOSX_DEPLOYMENT_TARGET ?= $(shell sw_vers -productVersion 2>/dev/null)

BIN := ../../bin/boss
PRETTIER := ../../node_modules/.bin/prettier

LDFLAGS := -s -w \
	-X github.com/recurser/bossalib/kit/buildinfo.Version=$(or $(VERSION),dev) \
	-X github.com/recurser/bossalib/kit/buildinfo.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown) \
	-X github.com/recurser/bossalib/kit/buildinfo.Date=$(shell date -u '+%Y-%m-%dT%H:%M:%SZ')

## format: Format Go and JS/TS source files (gofmt + prettier).
format:
	@if [ -n "$${BOSS_SKILL_SOURCE_REWRITE_LOCK_HELD:-}" ]; then \
		$(MAKE) format-unlocked; \
	else \
		node ../../scripts/skills/skill-source-rewrite-lock.mjs --repo-root "../.." --repairs-payload -- $(MAKE) -C services/boss format-unlocked; \
	fi

# The complete module formatter is a payload repair: it rewrites every JS/TS
# source below services/boss, including the canonical embedded skill toolboxes.
# Keep this target private to the locked wrapper above so a formatter cannot
# leave a snapshotter observing the sequential Prettier writes.
format-unlocked:
	gofmt -w .
	@files=$$(find . -type f \( -name '*.js' -o -name '*.jsx' -o -name '*.ts' -o -name '*.tsx' \) -not -path './node_modules/*' -print); \
	if [ -n "$$files" ]; then \
		if [ ! -x "$(PRETTIER)" ]; then \
			echo "prettier not found at $(PRETTIER); run npm install from the repo root" >&2; \
			exit 1; \
		fi; \
		find . -type f \( -name '*.js' -o -name '*.jsx' -o -name '*.ts' -o -name '*.tsx' \) -not -path './node_modules/*' -exec "$(PRETTIER)" --write {} +; \
	fi

GO_TEST_MAKEFILE := $(lastword $(MAKEFILE_LIST))
include $(dir $(lastword $(MAKEFILE_LIST)))../../mk/go-test.mk
include $(dir $(GO_TEST_MAKEFILE))../../mk/codesign.mk

## dev: Run the boss CLI TUI in dev mode (generates protos first if needed)
dev:
	$(MAKE) -C ../.. generate
	go run -ldflags '$(LDFLAGS)' ./cmd/boss

## build: Build the boss binary
build:
	go build -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/boss
	@$(CODESIGN_LOCAL) $(BIN) com.bossanova.boss

## clean: Remove build artifacts
clean:
	rm -f $(BIN)
