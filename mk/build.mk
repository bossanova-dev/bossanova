.PHONY: build build-all build-docs build-drift-check build-mcp plugins plugins-all macos-project macos-build macos-dev macos-tokens macos-design-world macos-parity macos-test macos-snapshots macos-ui-test macos-screens macos-icons bossanova-kit-ios ios-project ios-build ios-test ios-store-captures ios-store-pictures ios-store-upload

## build-drift-check: Fail if committed BUILD.bazel files drift from gazelle, or if
## scripts/bazel/binary-inventory.json / ledger.json no longer match the live graph.
## A second leg runs scripts/test-infra/select-affected-external-inputs.test.mjs, which re-derives every
## cross-tree bazel `data` dep from the BUILD files, so a BUILD-only `data` edit is checked
## wherever this gate runs (the affected `make test` selects it for any gazelle input).
## Deliberately does NOT depend on $(GEN_STAMP), even though generated protobuf sources
## are also gazelle inputs: $(GEN_DEPS) pulls in $(WEB_DEPS_STAMP) -> `pnpm install`, and
## bazel.yml's go-test job has no pnpm (it never installs web deps), so that edge makes
## the gate fail with exit 127 in CI while staying green locally. Generated sources are
## committed, so gazelle always has valid inputs; test-all lists $(GEN_STAMP) itself, which
## is what keeps a generate-then-check ordering available to callers that need it.
## Requires the pnpm node_modules entries in .bazelignore — `bazel query //...` treats
## pnpm's self-referential node_modules symlink as a hard BUILD error.
build-drift-check:
ifeq ($(BAZEL_USABLE),1)
	node scripts/test-infra/run-gate.mjs --label "build-drift-check" -- ./scripts/bazel/check-build-drift.sh
	node scripts/test-infra/run-gate.mjs --label "build-drift-check: external inputs" -- node --test scripts/test-infra/select-affected-external-inputs.test.mjs
else
	@echo "==> bazel unavailable (BOSS_NO_BAZEL set or bazel not on PATH) — skipping BUILD drift check (public-mirror fallback)"
endif

## build: Build service binaries (generates protos first if needed)
build: $(addprefix $(BIN_DIR)/,$(SERVICE_BINS))

$(BIN_DIR)/boss: $(GEN_STAMP) $(BOSS_SKILL_DIRS) $(BOSS_SKILL_FILES) $(BOSS_HERMES_PLUGIN_DIRS) $(BOSS_HERMES_PLUGIN_FILES) $(PROJECTCONFIG_SCHEMA)
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/boss ./services/boss/cmd/boss
	@$(CODESIGN_LOCAL) $(BIN_DIR)/boss com.bossanova.boss

$(BIN_DIR)/bossd: $(GEN_STAMP) $(BOSSD_MIGRATION_DIRS) $(BOSSD_MIGRATION_FILES) $(PROOFSEAL_LOADER_FILES)
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/bossd ./services/bossd/cmd
	@$(CODESIGN_LOCAL) $(BIN_DIR)/bossd com.bossanova.bossd

$(BIN_DIR)/mcp: $(GEN_STAMP)
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/mcp ./services/mcp/cmd
	@$(CODESIGN_LOCAL) $(BIN_DIR)/mcp com.bossanova.mcp

ifneq ($(wildcard services/bosso/go.mod),)
$(BIN_DIR)/bosso: $(GEN_STAMP) $(BOSSO_MIGRATION_DIRS) $(BOSSO_MIGRATION_FILES)
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/bosso ./services/bosso/cmd
endif

# mcp-gateway is a private, hosted-only service (stripped from the public
# mirror); guard its build rule on the module's presence like bosso so the
# public Makefile does not reference a missing module.
ifneq ($(wildcard services/mcp-gateway/go.mod),)
$(BIN_DIR)/mcp-gateway: $(GEN_STAMP)
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/mcp-gateway ./services/mcp-gateway/cmd
endif

## plugins: Build all plugin binaries
# Regenerate plugins.sum from the freshly built binaries so release builds can
# verify them before exec (lib/bossalib/kit/config, BOS-27). The
# generator excludes platform-suffixed cross-compiles, so this stays correct for
# the native `plugins` build; `plugins-all` does not touch the manifest.
plugins: $(addprefix $(BIN_DIR)/,$(PLUGIN_BINS))
	@node scripts/release/gen-plugin-sums.mjs $(BIN_DIR)

# Pattern rule for plugin binaries
$(BIN_DIR)/bossd-plugin-%: $(GEN_STAMP)
	go build -ldflags '$(LDFLAGS)' -o $@ ./plugins/bossd-plugin-$*

# bossd-plugin-claude embeds the same skillpayload tree as the boss CLI; list the
# payload exactly as $(BIN_DIR)/boss does so a skill edit relinks the plugin
# (BOS-676). Prerequisite-only (no recipe) so the pattern rule above builds it.
$(BIN_DIR)/bossd-plugin-claude: $(BOSS_SKILL_DIRS) $(BOSS_SKILL_FILES)

# bossd-plugin-opencode embeds its question hook; list it so an edit relinks the
# binary. Prerequisite-only (no recipe) so the pattern rule above still builds it.
$(BIN_DIR)/bossd-plugin-opencode: $(OPENCODE_HOOK_FILES)

build-docs:
	$(MAKE) -C services/docs build

## Per-module build targets (no generate dep — CI uses committed gen code)
build-boss:
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/boss ./services/boss/cmd/boss
	@$(CODESIGN_LOCAL) $(BIN_DIR)/boss com.bossanova.boss

build-bossd:
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/bossd ./services/bossd/cmd
	@$(CODESIGN_LOCAL) $(BIN_DIR)/bossd com.bossanova.bossd

build-mcp:
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/mcp ./services/mcp/cmd
	@$(CODESIGN_LOCAL) $(BIN_DIR)/mcp com.bossanova.mcp

ifneq ($(wildcard services/mcp-gateway/go.mod),)
build-mcp-gateway:
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/mcp-gateway ./services/mcp-gateway/cmd
endif

ifneq ($(wildcard services/bosso/go.mod),)
build-bosso:
	go build -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/bosso ./services/bosso/cmd
endif

# Auto-generate per-plugin build targets from detected modules
define define-plugin-build
build-$(2):
	go build -ldflags '$$(LDFLAGS)' -o $$(BIN_DIR)/$(notdir $(1)) ./$(1)
endef
$(foreach p,$(PLUGIN_MODULES),$(eval \
  $(call define-plugin-build,$(p),$(patsubst bossd-plugin-%,%,$(notdir $(p))))))

## build-all: Cross-platform builds for distribution (generates protos first if needed)
PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64
# Only boss and bossd are distributed to users (bosso deploys as a GKE service)
DIST_BINS := boss bossd
# Plugins for distribution (auto-detected)
DIST_PLUGINS := $(PLUGIN_BINS)

build-all: $(GEN_STAMP)
	@for platform in $(PLATFORMS); do \
		os=$${platform%%/*}; \
		arch=$${platform##*/}; \
		for bin in $(DIST_BINS); do \
			echo "==> Building $$bin ($$os/$$arch)"; \
			GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' \
				-o $(BIN_DIR)/$$bin-$$os-$$arch ./services/$$bin/cmd; \
		done; \
	done
	@if [ -d services/bosso ]; then \
		echo "==> Building bosso (linux/amd64 only)"; \
		GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' \
			-o $(BIN_DIR)/bosso-linux-amd64 ./services/bosso/cmd; \
	fi

## plugins-all: Cross-platform plugin builds for distribution
plugins-all: $(GEN_STAMP)
	@for platform in $(PLATFORMS); do \
		os=$${platform%%/*}; \
		arch=$${platform##*/}; \
		for plugin in $(DIST_PLUGINS); do \
			echo "==> Building $$plugin ($$os/$$arch)"; \
			GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -ldflags '$(LDFLAGS)' \
				-o $(BIN_DIR)/$$plugin-$$os-$$arch ./plugins/$$plugin; \
		done; \
	done


## macos-project: Generate services/macos's Xcode project from project.yml with the pinned XcodeGen
macos-project:
	swift build -c release --package-path tools/xcodegen-tool --product xcodegen
	tools/xcodegen-tool/.build/release/xcodegen generate --spec services/macos/project.yml --project services/macos

# An ad-hoc signature changes on every build, so the keychain forgets "Always Allow" for the app's
# cloud sign-in each time. A developer certificate gives every build one identity to remember.
MACOS_SIGN_IDENTITY = $(shell security find-identity -v -p codesigning 2>/dev/null | grep -m1 -o '"Apple Development: [^"]*"')
MACOS_SIGN_FLAGS = $(if $(MACOS_SIGN_IDENTITY),CODE_SIGN_STYLE=Manual CODE_SIGN_IDENTITY=$(MACOS_SIGN_IDENTITY))

## macos-build: Build Bossanova.app (Debug) into services/macos/build
macos-build: macos-project
	xcodebuild -project services/macos/Bossanova.xcodeproj -scheme Bossanova -configuration Debug -derivedDataPath services/macos/build -skipMacroValidation -skipPackagePluginValidation -quiet build $(MACOS_SIGN_FLAGS)

## macos-dev: Rebuild and relaunch Bossanova.app whenever its or BossanovaKit's sources change
macos-dev:
	node --no-warnings scripts/dev/macos-dev.mjs

## macos-tokens: Regenerate the Mac app's copy of the web's colour tokens from lib/ui-tokens/app.css
macos-tokens:
	node --no-warnings scripts/dev/macos-web-tokens.mjs

## macos-design-world: Re-record the web's design fixture for the Mac's fake backend (lib/bossanova-kit/Sources/BossClient/Resources/design-world.json)
macos-design-world:
	node --no-warnings scripts/dev/macos-design-world.mjs

## macos-parity: Capture every screen pair in services/macos/parity/screens.json on the web and the Mac, side by side in .verify-evidence/macos-parity/index.html
macos-parity:
	node --no-warnings scripts/dev/macos-parity.mjs

## macos-test: Run the native app's Swift package tests (BossanovaKit and the Mac layer) and check the real window at every layout width, failing if a test shows a window or takes focus
MACOS_WINDOW_WATCH = swift run --package-path services/macos bossanova-window-watch
macos-test:
	node --no-warnings scripts/dev/macos-web-icons.mjs --check
	node --no-warnings scripts/dev/macos-web-tokens.mjs --check
	swift test --package-path lib/bossanova-kit
	$(MACOS_WINDOW_WATCH) swift test --package-path services/macos
	$(MACOS_WINDOW_WATCH) swift run --package-path services/macos bossanova-snapshots --check-widths

## macos-icons: Regenerate the Mac app's copy of the web's icons from services/web/src/shared/ui/iconParts.ts
macos-icons:
	node --no-warnings scripts/dev/macos-web-icons.mjs

## macos-snapshots: Render every app screen and state, light and dark, plain and with Increase Contrast, into $(MACOS_SNAPSHOTS)
MACOS_SNAPSHOTS ?= $(CURDIR)/.verify-evidence/macos-snapshots
macos-snapshots:
	swift run --package-path services/macos bossanova-snapshots --out "$(MACOS_SNAPSHOTS)" --contrast

## macos-ui-test: Drive the built app through XCUITest (needs UI automation enabled)
macos-ui-test: macos-project
	xcodebuild -project services/macos/Bossanova.xcodeproj -scheme Bossanova -derivedDataPath services/macos/build -skipMacroValidation -skipPackagePluginValidation test

## macos-screens: Regenerate services/macos/native-screens.json, the native screens the parity guard resolves
macos-screens:
	swift run --package-path services/macos bossanova-snapshots --list > services/macos/native-screens.json

## ios-project: Generate services/ios's Xcode project from project.yml with the pinned XcodeGen
ios-project:
	swift build -c release --package-path tools/xcodegen-tool --product xcodegen
	tools/xcodegen-tool/.build/release/xcodegen generate --spec services/ios/project.yml --project services/ios

IOS_SIMULATOR ?= iPhone 17 Pro
IOS_XCODEBUILD = xcodebuild -project services/ios/BossanovaPhone.xcodeproj -scheme BossanovaPhone -derivedDataPath services/ios/build -skipMacroValidation -skipPackagePluginValidation -quiet

## ios-build: Build the iPhone app (Debug, for the simulator) into services/ios/build
ios-build: ios-project
	$(IOS_XCODEBUILD) -destination 'generic/platform=iOS Simulator' ARCHS=arm64 build

## ios-test: Run the iPhone app's tests on the simulator named by IOS_SIMULATOR
ios-test: ios-project
	$(IOS_XCODEBUILD) -destination 'platform=iOS Simulator,name=$(IOS_SIMULATOR)' ARCHS=arm64 test

IOS_STORE = services/ios/tools/store-screenshots

## ios-store-captures: Take the captures the App Store pictures are made from, on simulators of its own
ios-store-captures: ios-build
	node $(IOS_STORE)/review/build.mjs $(IOS_STORE)/captures/review
	$(IOS_STORE)/capture.sh $(IOS_STORE)/captures/review $(IOS_STORE)/captures

## ios-store-pictures: Draw the App Store pictures from the captures, and check them and the listing
ios-store-pictures:
	node $(IOS_STORE)/compose.mjs
	node $(IOS_STORE)/check.mjs

## ios-store-upload: Fill in the next App Store version with the words and pictures; VERSION=1.254.0 [BUILD=22489]
ios-store-upload:
	node $(IOS_STORE)/check.mjs
	node $(IOS_STORE)/upload.mjs --version "$(VERSION)" $(if $(BUILD),--build "$(BUILD)")

## bossanova-kit-ios: Build the shared Swift package for iOS, which it must always support
IOS_SDK = $(shell xcrun --sdk iphoneos --show-sdk-path 2>/dev/null)
bossanova-kit-ios:
	swift build --package-path lib/bossanova-kit --triple arm64-apple-ios26.0 --sdk "$(IOS_SDK)"
