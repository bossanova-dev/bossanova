#!/usr/bin/env node

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const scriptDirectory = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(scriptDirectory, '../..')
const moduleRoots = ['lib', 'services', 'plugins']

const defaultRootTargets = [
  'test',
  'test-all',
  'test-smoke',
  'test-affected',
  'test-full',
  'test-race',
  'check-race-budget',
  'test-profile',
  'test-scripts',
  'test-no-inline-stop-hooks',
  'post-rebase-check',
  'test-readme',
  'test-public-mirror',
  'test-web-e2e',
  'test-warehouse',
  'test-hermes-plugin',
]

// Hand-curated: the web suite is npm-script driven and cannot be derived from go.mod layout.
const defaultWebTargets = [
  {
    command: 'pnpm run typecheck',
    description:
      'TypeScript type-check (includes `tests` via `tsconfig.test.json` and `e2e` via `tsconfig.e2e.json`)',
    ci: 'yes',
  },
  { command: 'pnpm run lint', description: 'Biome lint + format check', ci: 'yes' },
  {
    command: 'pnpm run test',
    description:
      'Vitest unit tests (incl. `e2e/routeCoverage.test.ts`, which maps every App.tsx route to the Playwright specs that reach it)',
    ci: 'yes',
  },
  { command: 'pnpm run build', description: 'Vite production build', ci: 'yes' },
  {
    command: 'pnpm run test:e2e',
    description: 'Playwright Tier-1 faked suite (all specs under `e2e/`)',
    // Release-tier, not a feature-PR gate: test-web.yml's `web-e2e` job is
    // gated on `pull_request` into staging/production, same as the real-stack
    // suite below. The prose under this table already said so.
    ci: 'release',
  },
  {
    command: 'pnpm run test:e2e:real',
    description:
      'Playwright Tier-2 real-stack smoke — boots a real bossd + bosso + stub-runner stack. Needs the Go toolchain and an exported `BOSSO_TEST_DATABASE_URL`: BOS-1083 deleted bosso\u2019s SQLite path, and the run migrates and seeds whatever database it is handed, so it refuses to start rather than fall back to `BOSSO_DATABASE_URL`',
    ci: 'release',
  },
]

function listGoModPaths(root = repoRoot) {
  return moduleRoots.flatMap((moduleRoot) => {
    const absoluteModuleRoot = path.join(root, moduleRoot)
    if (!fs.existsSync(absoluteModuleRoot)) {
      return []
    }

    return fs
      .readdirSync(absoluteModuleRoot, { withFileTypes: true })
      .filter((entry) => entry.isDirectory())
      .map((entry) => path.posix.join(moduleRoot, entry.name, 'go.mod'))
      .filter((goModPath) => fs.existsSync(path.join(root, goModPath)))
  })
}

function targetForModule(modulePath) {
  const moduleName = path.posix.basename(modulePath)
  const targetName = modulePath.startsWith('plugins/')
    ? moduleName.replace(/^bossd-plugin-/, '')
    : moduleName

  return `test-${targetName}`
}

export function deriveModuleTargets(goModPaths) {
  const orderByRoot = new Map(moduleRoots.map((moduleRoot, index) => [moduleRoot, index]))

  return goModPaths
    .map((goModPath) => path.posix.dirname(goModPath))
    .sort((left, right) => {
      const [leftRoot] = left.split('/')
      const [rightRoot] = right.split('/')
      const rootOrder = (orderByRoot.get(leftRoot) ?? 99) - (orderByRoot.get(rightRoot) ?? 99)

      return rootOrder || left.localeCompare(right)
    })
    .map((modulePath) => ({
      path: modulePath,
      target: targetForModule(modulePath),
    }))
}

export function discoverModuleTargets(root = repoRoot) {
  return deriveModuleTargets(listGoModPaths(root))
}

function renderCommand(target) {
  return `make ${target}`
}

function padCell(value, width, align = 'left') {
  return align === 'right' ? value.padStart(width) : value.padEnd(width)
}

function renderTable(headers, rows, alignments = []) {
  const widths = headers.map((header, index) =>
    Math.max(header.length, ...rows.map((row) => row[index].length)),
  )
  const separator = widths.map((width, index) => {
    const alignment = alignments[index] ?? 'left'
    return alignment === 'right' ? `${'-'.repeat(width - 1)}:` : '-'.repeat(width)
  })
  const renderRow = (row) =>
    `| ${row.map((cell, index) => padCell(cell, widths[index], alignments[index])).join(' | ')} |`

  return [renderRow(headers), renderRow(separator), ...rows.map(renderRow)]
}

export function renderManifest({ rootTargets, modules, webTargets = defaultWebTargets }) {
  const ladderRows = [
    ['Fast local confidence', '`make test-smoke`'],
    ['Default edit-loop (affected)', '`make test`'],
    ['Changed-file selection', '`make test-affected`'],
    ['Full/exhaustive suite', '`make test-all`'],
    ['Race detector pass', '`make test-race`'],
    ['Race wall-clock budgets', '`make check-race-budget`'],
    ['Slow-test profiling', '`make test-profile`'],
  ]
  const moduleRows = modules.map((module) => [
    `\`${module.path}\``,
    `\`${renderCommand(module.target)}\``,
  ])
  const webRows = webTargets.map((target) => [
    `\`${target.command}\``,
    target.description,
    target.ci,
  ])
  const lines = [
    '---',
    'summary: Test commands derived from repository Make targets and module layout.',
    '---',
    '',
    '# Test Command Manifest',
    '',
    'Generated from repository Make targets and module layout. Update with `make test-manifest-update`.',
    '',
    '## Agent Command Ladder',
    '',
    ...renderTable(['Use case', 'Command'], ladderRows),
    '',
    '## Root Test Targets',
    '',
    ...rootTargets.map((target) => `- \`${renderCommand(target)}\``),
    '',
    '### Coverage gaps worth knowing (BOS-768)',
    '',
    // This manifest is byte-for-byte generated and `scripts/guards/check-test-command-manifest.mjs`
    // fails if the checked-in file differs, so prose belongs HERE and nowhere else. Editing
    // docs/testing/test-command-manifest.md by hand turns that gate red on the next run.
    '`make test-smoke` runs `node --test scripts/bs-*-skill.test.mjs scripts/sweeps/bs-*-skill.test.mjs`, which covers only the sweep gate suites. `make test-scripts` (the `test` target in `scripts/Makefile`) runs every `scripts/*.test.mjs` and the verify skill control CLI suite (`node --test .claude/skills/verify/lib/*.test.mjs`), along with the `check-vacuous-regions.mjs` gate, which reads `scripts/` and `skills-toolbox/` only. `make lint-scripts` reaches `scripts/Makefile` `lint`, which runs the checks listed in `scripts/lint/lint-checks.txt` concurrently (`BOSS_LINT_JOBS=N` bounds the pool), including `node scripts/guards/check-exec-waitdelay.mjs`, the BOS-927 full-tree Go exec captured-output gate. Each gate prints its own scope and residual with its success line — read that line, not this sentence, for what a given run actually covered.',
    '',
    '`codex-skills-check` (the `.codex` mirror staleness check) is a prerequisite of `make test-smoke` and `make test-all`, but **not** of `make test` / `make test-affected` — those run only the commands `scripts/test-infra/select-affected-tests.mjs` picked, and reach `test-smoke` only when the selection is empty. A change that leaves a `.codex` mirror stale can therefore pass `make test`. The per-skill `assertMirrorRegenerated` checks in the `bs-sweep-*` suites close this for those skills by regenerating the mirror in memory and comparing exactly; size is never the discriminator, because the generated header makes a healthy mirror larger than its source.',
    '',
    '`scripts/test-infra/select-affected-routing.test.mjs` compares workflow `paths:` filters with the local affected selector and keeps intentional divergences in its `workflowRouteExemptions` ledger. This is the mechanical guard for the false-green class described in `docs/guides/agent-shell-traps.md`; update the ledger when a workflow path is intentionally broader than the local edit loop.',
    '',
    '### Where `-race` actually runs (BOS-1022)',
    '',
    // Same rule as the BOS-768 block above: this file is byte-for-byte generated, so
    // prose belongs here and nowhere else.
    "The race detector is **opt-in locally** (`make test-race`, or `RACE=1` on a module target) and **not** part of the per-PR gate: `bazel.yml`'s `go-test` job is deliberately plain. The only whole-graph plain+race pass in this repo is `bazel-linux-smoke.yml`, and it runs on the release tier only — `push` to `staging`/`production`, `pull_request` into those branches, and `workflow_dispatch`; `main` is deliberately absent. `bazel.yml`'s `release-gates` job adds `make test-native-ledger RACE=1`, which is the only race coverage the native ledger rows get. `ci.yml` is `workflow_dispatch:`-only here and survives as the public mirror's source; `test-go.yml` does set `RACE: \"1\"` on every non-`main` push, but is gated to `github.repository == 'bossanova-dev/bossanova'`, so on the private repo it is a no-op skip. Read those `on:` blocks before claiming a change is race-covered — a green feature PR has not run the race detector at all.",
    '',
    "`-race` also enables Go's `checkptr` instrumentation, which is brutal for the pure-Go SQLite driver (`modernc.org/sqlite`): a package that replays goose migrations once per test pays that tax on every replay, which is how `//services/bossd/internal/db` reached 512s and `//services/bossd/api/daemon` 400s. `make check-race-budget` is the ratchet that keeps them down. It re-runs the targets in `scripts/guards/race-budgets.json` under `--config=race` and scores each against its `budgetSeconds` via `scripts/guards/check-race-budget.mjs`; CI runs the same pair as the final step of `bazel-linux-smoke.yml`'s race leg. Two rules decide whether a run means anything: shard durations are **summed, never maxed** (a sharded target that is slow everywhere must not read as fast), and any shard Bazel reports as cache-served is a hard failure, so `--nocache_test_results` is load-bearing rather than belt-and-braces — without it a cached result from an older commit scores a pass. Durations come from the Build Event Protocol stream (`--build_event_json_file`), not from JUnit `test.xml`: rules_go writes an empty `<testsuites></testsuites>` for a target that **passes**, so a `test.xml`-based gate could never score a green run.",
    '',
    '### Test gate cache and uncached misses (BOS-1021)',
    '',
    // Same rule as the BOS-768 block above: this file is byte-for-byte generated, so
    // prose belongs here and nowhere else.
    'Cache-eligible test gates are keyed on the whole working-tree content hash, the fully resolved command, the merge-base commit, and a fingerprint of toolchain versions plus expansion-affecting variables (`RACE`, `BOSS_NO_BAZEL`, `BAZEL_TEST_FLAGS`, `BAZEL_TEST_EXTRA_FLAGS`, `MAKEFLAGS`, `MAKEOVERRIDES`). A cache hit skips the gate and prints `cached` with a 12-character tree hash; a miss prints `fresh` and records a stamp only after a zero exit. Different commit messages over an identical tree therefore hit, while a changed command, changed base, race/plain switch, Make override, or Bazel flag switch misses. The cache is opt-in: undeclared gates, gates reading outside the whole-tree corpus, nondeterministic gates, unusable stamp directories, unresolvable bases, and failing git reads all fail open to a real run.',
    '',
    'When the branch adds or renames a file, including an uncommitted or untracked one, a cache miss forces an uncached runner path. For Bazel targets that means `--nocache_test_results`; for the native fallback it means `GO_TEST_COUNT=1`, which expands to `go test -count=1`. The repo opts into that behavior with `commands.testUncached` in `.boss-skills.json`; tools must consult that key rather than inventing a runner flag. The ordering is deliberate: check the exact gate cache first, then apply the uncached rule only on a miss.',
    '',
    '### Keeping a bossd package off the ratchet',
    '',
    'Two idioms came out of that work and are worth reaching for before adding a test to a slow package. **Build the schema once per binary**: `services/bossd/internal/dbtest` replays the migrations a single time, captures the resulting schema as a script, and builds every later database from it — `dbtest.New(t)` for an ordinary migrated database, `dbtest.NewMigrated(t)` for tests that assert on migration behaviour itself and so must not read back the output of the thing under test. It also owns the goose mutex: `migrate.Run`/`RunUpTo`/`RunDownTo` all write goose\'s package-level `SetBaseFS`/`SetDialect` globals, so two tests migrating concurrently race even on unrelated databases, and routing every goose entry point through `dbtest` gives callers that guarantee by construction. **Wait on the outcome you are about to assert**, never on a fixed settle sleep: a sleep tuned to be "long enough" without the race detector is either flaky or wasteful under it, and a poll against the same condition the assertion checks still fails when the outcome never arrives — just at a deadline instead of instantly.',
    '',
    '### Go clone lint sub-gate',
    '',
    '`node scripts/guards/check-go-dupl.mjs [--module <dir>] [--write-baseline]` checks intra-module',
    'Go token clones against `scripts/guards/go-dupl-baseline.json`; `lint-affected.mjs` runs it after',
    'golangci for each uncached module. Its hermetic tests run in `make test-scripts` and can be',
    'selected with `node --test --test-reporter=tap scripts/guards/check-go-dupl.test.mjs scripts/lint/lint-affected.test.mjs`.',
    '',
    '## Web Targets (`services/web`)',
    '',
    'Frontend Biome lint authoring traps are documented in',
    '[`docs/testing/frontend-lint-gates.md`](frontend-lint-gates.md).',
    '',
    ...renderTable(['Command', 'Description', 'CI?'], webRows),
    '',
    'Run from `services/web/`. `test:e2e:real` requires `E2E_REAL=1` (the pnpm script sets it) and boots its own bossd+bosso stack; locally it also needs `BOSSO_TEST_DATABASE_URL` exported \u2014 `eval "$(make -s postgres-test-up)"` starts or reuses the per-worktree owned instance and exports its connection URLs in the current shell. In CI it is release-tier and merge-blocking there, not on feature PRs: `.github/workflows/test-web-real-stack.yml` runs it only on `pull_request` into `staging`/`production`, against its own `postgres:16` service.',
    '',
    "The repo-root `make test-web-e2e` target delegates to this module's Tier-1 `pnpm run test:e2e` (the Playwright faked suite). It first does a best-effort `playwright install chromium-headless-shell` (non-fatal; fallback: `pnpm run test:e2e:install`), then runs `make -C services/web test-e2e`. It is opt-in / release-tier — NOT a per-feature-PR gate and NOT part of the default `make test` graph (the release-only `web-e2e` CI job invokes Playwright directly).",
    '',
    '## Go Module Targets',
    '',
    ...renderTable(['Module', 'Target'], moduleRows),
    '',
    '### The bosso Postgres suites (BOS-1081)',
    '',
    // Same rule as the BOS-768 block above: this file is byte-for-byte generated, so
    // prose belongs here and nowhere else.
    'Most of `services/bosso` now tests against a real Postgres and nothing else: BOS-1083 deleted the SQLite server-side path, so `internal/db`, `internal/dbtest`, `migrations_postgres` (the withheld-column guard), `internal/billing`, `internal/webhook`, `internal/loadtest`, `cmd`, and every `internal/server` suite built on `internal/testharness` need a database. Without one they **skip** — they no longer fall back to an in-process dialect. Two environment variables decide, read by `services/bosso/internal/dbtest`:',
    '',
    '- `BOSSO_TEST_DATABASE_URL` — a Postgres connection string for a server the run may freely create and drop schemas on (each test gets its own throwaway schema). Set: the Postgres legs run. Unset: they **skip**.',
    '- `BOSSO_REQUIRE_POSTGRES_TESTS` — fail-closed switch. When it is set to anything other than an explicit off value (`0`, `false`, `no`, `off`, or empty) **and** `BOSSO_TEST_DATABASE_URL` is empty, the Postgres legs **fail** instead of skipping. A typo therefore still means "required", which is the direction that fails loudly.',
    '',
    "The skip is the whole risk here: a suite that skips its way to green is indistinguishable from one that proved something. So CI sets **both** — `bazel.yml`'s `go-test` job (every feature-branch push) and `bazel-linux-smoke.yml`'s `smoke` matrix (the release tier, which runs `//...`) each own a `postgres:16` service container and set the two variables at JOB level. Never set `BOSSO_REQUIRE_POSTGRES_TESTS` at workflow level: a job without a Postgres service container would inherit it and go red on a database it never had.",
    '',
    'Bazel injects no environment into tests, so both names are passed through by `--test_env` lines in `.bazelrc`. Without those the suites would skip under every `bazel test`, CI included.',
    '',
    'Locally, `make test-bosso` alone skips every suite listed above, which since BOS-1083 is the bulk of the module rather than a side leg. `make test-bosso-postgres` re-invokes `make test-bosso` with both variables set, and `make test-bosso-scale` does the same for the `internal/loadtest` scale smoke. The affected selector uses `test-bosso-postgres` for bosso changes and proto consumers in make mode, preserving `GO_TEST_PACKAGES`; Bazel-mode selection is unchanged. Without a healthy supplied URL, the wrapper starts or reuses this worktree’s owned instance on loopback with an automatically allocated non-5432 port: a labelled `postgres:16` Docker container when `docker info` answers, otherwise a native PostgreSQL 16+ cluster under `~/.cache/bossanova/test-postgres/` (`BOSS_TEST_PG_PROVIDER=docker|native` forces one). `make postgres-test-down` removes only that worktree’s owned instances. When the affected selection includes a Postgres target, `make test` resolves the database once before its first command. For direct test commands, run `eval "$(make -s postgres-test-up)"` to export the emitted connection URLs into the current shell; `BOSSO_TEST_PG_PORT` can select an explicit non-5432 port.',
    '',
    'A supplied `BOSSO_TEST_DATABASE_URL` is probed first through `test-postgres ensure --supplied` and used unchanged when healthy: `make test-bosso-postgres BOSSO_TEST_DATABASE_URL=postgres://...` works with an existing server. The probe checks connectivity and, when host `psql` is available, recovery and write health before any suite runs; without `psql`, it reports that only TCP reachability was checked. A loopback supplied server that refuses connections, stays in recovery or lacks its database falls back to the owned instance outside CI, with one stderr line naming the redacted `host:port`. Rejected credentials, a read-only or full server, a non-loopback host, or any failure under `CI` is an environment failure (exit 75) with a class-specific remedy. Both Postgres variables are passed as sub-make overrides: `MAKEOVERRIDES` is part of the gate-cache fingerprint, so a Postgres run cannot reuse a stamp recorded by a `make test-bosso` that skipped those suites.',
    '',
    '### The warehouse dbt project (BOS-1317)',
    '',
    // Same rule as the BOS-768 block above: this file is byte-for-byte generated, so
    // prose belongs here and nowhere else.
    '`services/warehouse` is a uv-managed dbt-postgres project, not a Go module, so no module target covers it. `make test-warehouse` runs `services/warehouse/scripts/test.sh` against a throwaway Postgres: it applies the real bosso goose migrations, grants the `warehouse_ci` role its reads minus the withheld credential columns, runs the Python unit and denial-probe tests with `WAREHOUSE_REQUIRE_DB=1` (so they fail rather than skip without a database), then `dbt parse`, `dbt build` as that role, and the schema-placement check. Like `make test-bosso-postgres`, it resolves `WAREHOUSE_TEST_ADMIN_URL` through `test-postgres ensure --supplied`, falling back to the same per-worktree owned instance and automatically allocated non-5432 port. `eval "$(make -s postgres-test-up)"` exports both the bosso and warehouse connection URLs for direct commands. The database-free unit tests alone are `cd services/warehouse && uv run python -m unittest discover -s tests/unit -t . -v`. `.github/workflows/test-warehouse.yml` runs the same script on a push touching the project, the bosso migrations or the withheld-column list, and the affected selector routes those paths to `test-warehouse` locally.',
    '',
    '### The Hermes plugin',
    '',
    '`services/boss/internal/hermes/plugin` is the native Hermes Agent plugin the `boss` binary embeds: standard-library Python with no syntax newer than 3.10, so no Go target runs its tests. `make test-hermes-plugin` runs its `unittest` suite (`plugin/tests/`) against a fake stdio MCP server — registration without I/O, tool round trips, error mapping, restart after a crash, timeouts and config precedence — and needs only `python3`. The Go renderer beside it (`internal/hermes`, which embeds the plugin) stays in `make test-boss`. `.github/workflows/test-hermes-plugin.yml` runs the suite on Python 3.10 on a push touching the plugin, and the affected selector routes the plugin directory to `test-hermes-plugin` (plus `test-boss`, because the files are embedded) locally.',
    '',
  ]

  return lines.join('\n')
}

export function buildManifest({ root = repoRoot } = {}) {
  return renderManifest({
    rootTargets: defaultRootTargets,
    modules: discoverModuleTargets(root),
  })
}

import { isMainModule } from '../../skills-toolbox/main-module.mjs'

if (isMainModule(import.meta.url)) {
  process.stdout.write(buildManifest())
}
