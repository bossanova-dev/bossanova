.PHONY: dev build test

ROOT := ../..

## dev: Build and launch Bossanova.app, then rebuild and relaunch it on every source change
dev:
	$(MAKE) -C $(ROOT) macos-dev

## build: Build Bossanova.app (Debug) into build/
build:
	$(MAKE) -C $(ROOT) macos-build

## test: Run the Swift package tests and the layout width check
test:
	$(MAKE) -C $(ROOT) macos-test
