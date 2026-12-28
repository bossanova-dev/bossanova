.PHONY: feature-coverage gen-docs-reference gen-skill generate generate-swift glossary-update sweep-schedule-update merging-doc-update feature-index-update projectconfig-schema projectconfig-schema-check setup-check-ids setup-check-ids-check readme-gifs rules-table-update skill-config-validator skill-config-validator-check proof-tokens proof-tokens-check review-page-style review-page-style-check test-manifest-update

## gen-skill: Regenerate the /boss skill command reference from the CLI.
## The reference region of lib/bossalib/contract/plugin/skillpayload/skills/boss/SKILL.md is
## generated from the cobra command tree; TestSkillMatchesGenerated fails if it drifts.
gen-skill:
	node scripts/skills/skill-source-rewrite-lock.mjs --repo-root "$(CURDIR)" -- sh -c 'cd services/boss && go run ./cmd/boss gen-skill'

## gen-docs-reference: Regenerate the commands, MCP tools and API methods that the docs
## site's reference pages are made from. TestDocsReferenceMatchesGenerated fails if they drift.
gen-docs-reference:
	cd services/boss && go run ./cmd/boss gen-docs-reference

## generate: Run buf generate to produce Go code from proto definitions
generate: buf-check-version
	$(MAKE) --no-print-directory $(GEN_STAMP)

## generate-swift: Regenerate the native app's Swift bindings (lib/bossanova-kit/Sources/BossProto/gen)
## and proto descriptor set (lib/bossanova-kit/Sources/BossCrypto/Resources/bossanova.binpb)
## with the pinned buf and the protoc plugins pinned in tools/swift-protoc-plugins.
generate-swift: buf-check-version
	swift build -c release --package-path tools/swift-protoc-plugins --product protoc-gen-swift
	swift build -c release --package-path tools/swift-protoc-plugins --product protoc-gen-connect-swift
	"$(BUF)" generate --template buf.gen.swift.yaml
	mkdir -p lib/bossanova-kit/Sources/BossCrypto/Resources
	"$(BUF)" build --exclude-source-info --exclude-imports -o lib/bossanova-kit/Sources/BossCrypto/Resources/bossanova.binpb

# Make web deps and buf conditional — public repo has committed gen code and no web/
GEN_DEPS := $(PROTO_SOURCES) $(OPENAPI_SOURCES)
ifneq ($(wildcard services/web/package.json),)
GEN_DEPS += $(WEB_DEPS_STAMP)
endif

# Stage generation and formatting, then sync changed files with atomic replacement.
# An absent pin uses committed output and leaves the stamp untouched.
$(GEN_STAMP): $(GEN_DEPS)
	@sh scripts/dev/ensure-buf.sh check "$(BUF_VERSION)" "$(BUF)"; result=$$?; \
	case $$result in \
		0) ;; \
		3) echo "pinned buf absent — committed gen used (run 'make generate' to provision)"; exit 0 ;; \
		*) exit $$result ;; \
	esac; \
	set -e; \
	stage=$$(mktemp -d "$${TMPDIR:-/tmp}/bossanova-gen.XXXXXX"); \
	trap 'rm -rf "$$stage"' EXIT; \
	"$(BUF)" generate -o "$$stage"; \
	find "$$stage/lib/bossalib/gen" -name '*.go' -print0 | xargs -0 go tool goimports -w; \
	node scripts/skills/sync-generated-tree.mjs --from "$$stage/lib/bossalib/gen" --to lib/bossalib/gen --prune '**/*.go'; \
	node scripts/skills/sync-generated-tree.mjs --from "$$stage/services/web/src/gen" --to services/web/src/gen --prune '**/*_pb.ts'; \
	node scripts/skills/sync-generated-tree.mjs --from "$$stage/services/docs/openapi" --to services/docs/openapi; \
	touch $(GEN_STAMP)

## readme-gifs: Generate README GIFs from tour asciinema casts
readme-gifs:
	@if ! command -v agg >/dev/null 2>&1; then \
		echo "agg is required. Install with: brew install asciinema/agg/agg"; \
		exit 1; \
	fi
	@mkdir -p "$(README_TOUR_GIF_DIR)"
	@set -e; \
	casts=$$(find "$(README_TOUR_CAST_DIR)" -maxdepth 1 -name '*.cast' -type f | sort); \
	if [ -z "$$casts" ]; then \
		echo "No asciinema casts found in $(README_TOUR_CAST_DIR)"; \
		exit 1; \
	fi; \
	for cast in $$casts; do \
		name=$$(basename "$$cast" .cast); \
		echo "==> $$name.gif"; \
		agg \
			--text-font-family "JetBrains Mono,Fira Code,SF Mono,Menlo,Consolas,DejaVu Sans Mono,Liberation Mono" \
			--font-size 24 \
			--line-height 1.25 \
			--speed 1 \
			"$$cast" \
			"$(README_TOUR_GIF_DIR)/$$name.gif"; \
	done

## test-manifest-update: Regenerate the checked-in test command manifest.
test-manifest-update:
	mkdir -p docs/testing
	node scripts/test-infra/generate-test-command-manifest.mjs > docs/testing/test-command-manifest.md

## rules-table-update: Regenerate the guard rules tables (the generated region in AGENTS.md
## and docs/philosophy/rules.md) from scripts/guards/registry/. `make lint-scripts` fails
## when either is stale; on a rebase conflict in them, take either side and rerun this.
## feature-index-update: Regenerate the feature index from docs/features frontmatter.
feature-index-update:
	@node scripts/guards/feature-map.mjs index --write

sweep-schedule-update:
	@node scripts/guards/sweep-schedule.mjs --write

merging-doc-update:
	@node scripts/guards/merging-doc.mjs --write

glossary-update:
	@node scripts/guards/glossary.mjs --write

rules-table-update:
	node scripts/guards/rules-table.mjs --write

## projectconfig-schema: Regenerate $(PROJECTCONFIG_SCHEMA) from the Go types in
## lib/bossalib/kit/projectconfig (the TestSchemaGenerated golden test with -update).
projectconfig-schema:
	cd lib/bossalib && go test -count=1 -run '^TestSchemaGenerated$$' ./kit/projectconfig -update

## projectconfig-schema-check: Fail if $(PROJECTCONFIG_SCHEMA) is stale against the Go types.
projectconfig-schema-check:
	cd lib/bossalib && go test -count=1 -run '^TestSchemaGenerated$$' ./kit/projectconfig

## setup-check-ids: Regenerate services/bossd/internal/setupcheck/ids.json from
## setupcheck.IDs() (the TestIDsGenerated golden test with -update).
setup-check-ids:
	cd services/bossd && go test -count=1 -run '^TestIDsGenerated$$' ./internal/setupcheck -update

## setup-check-ids-check: Fail if services/bossd/internal/setupcheck/ids.json is stale against setupcheck.IDs().
setup-check-ids-check:
	cd services/bossd && go test -count=1 -run '^TestIDsGenerated$$' ./internal/setupcheck

## skill-config-validator: Regenerate skills-toolbox/skill-config-validate.generated.mjs (the
## dependency-free .boss-skills.json validator) from scripts/skills/skill-config-schema/schema.mjs, then
## vendor it into every core that ships skill-config.mjs with `make vendor-toolbox`.
skill-config-validator:
	node scripts/skills/skill-config-schema/build.mjs

## skill-config-validator-check: Fail if the generated .boss-skills.json validator is stale.
skill-config-validator-check:
	node scripts/skills/skill-config-schema/build.mjs --check

## proof-tokens: Regenerate skills-toolbox/verify/verify-proof-tokens.mjs (the proof page theme)
## from lib/ui-tokens/index.css, then vendor it with `make vendor-toolbox`.
proof-tokens:
	node scripts/skills/proof-tokens/build.mjs

## proof-tokens-check: Fail if the generated proof page theme is stale against lib/ui-tokens.
proof-tokens-check:
	node scripts/skills/proof-tokens/build.mjs --check

## review-page-style: Regenerate the web and Mac apps' copies of the hosted review page stylesheet
review-page-style:
	node scripts/skills/review-page-style/build.mjs

## review-page-style-check: Fail if the apps' review page stylesheet copies are stale against PROOF_STYLE.
review-page-style-check:
	node scripts/skills/review-page-style/build.mjs --check

.PHONY: sqlc-bin sqlc-generate sqlc-diff sqlc-vet sqlc-check store-only-sql-update

## sqlc-bin: Build the pinned standalone sqlc tool
sqlc-bin:
	GOWORK=off go build -C tools/sqlc -o $(CURDIR)/bin/sqlc github.com/sqlc-dev/sqlc/cmd/sqlc

## sqlc-generate: Regenerate both services' SQL bindings
sqlc-generate: sqlc-bin
	bin/sqlc generate -f services/bossd/sqlc.yaml
	bin/sqlc generate -f services/bosso/sqlc.yaml

## sqlc-diff: Check committed SQL bindings for drift
sqlc-diff: sqlc-bin
	bin/sqlc diff -f services/bossd/sqlc.yaml
	bin/sqlc diff -f services/bosso/sqlc.yaml

## sqlc-vet: Prepare SQL queries against migrated scratch databases
sqlc-vet: sqlc-bin
	go run ./services/bossd/internal/dbtest/migratedb -- $(CURDIR)/services/bossd/sqlc.vet.yaml
	go run ./services/bosso/internal/dbtest/migratedb -- $(CURDIR)/services/bosso/sqlc.vet.yaml

## sqlc-check: Check generated SQL freshness and query preparation
sqlc-check: sqlc-diff sqlc-vet

## store-only-sql-update: Refresh the SQL import baseline and depguard exclusions
store-only-sql-update:
	node scripts/guards/store-only-sql.mjs --write

.PHONY: doors-no-store-update
## doors-no-store-update: Refresh the door store-import baseline and depguard exclusions
doors-no-store-update:
	node scripts/guards/doors-no-store.mjs --write

.PHONY: proto-at-the-edge-update
## proto-at-the-edge-update: Refresh the protobuf edge baseline and depguard exclusions
proto-at-the-edge-update:
	node scripts/guards/proto-at-the-edge.mjs --write

.PHONY: boss-connect-only-in-adapters-update
## boss-connect-only-in-adapters-update: Refresh the boss Connect boundary baseline and exclusions
boss-connect-only-in-adapters-update:
	node scripts/guards/boss-connect-only-in-adapters.mjs --write

.PHONY: docs-index-update
## docs-index-update: Regenerate the tracked docs index in AGENTS.md.
docs-index-update:
	node scripts/guards/docs-index.mjs --write

.PHONY: boundaries-doc-update
## boundaries-doc-update: Regenerate the boundary guard reference and baseline counts.
boundaries-doc-update:
	node scripts/guards/boundaries-doc.mjs --write

## feature-coverage: Print automated acceptance criterion proof coverage as Markdown.
feature-coverage:
	@node scripts/guards/feature-coverage.mjs page
