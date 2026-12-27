// External inputs: files that live OUTSIDE any Go module but that a test INSIDE one
// reads at run time. They are the reason a path cannot be waved through as "irrelevant"
// just because it holds no Go code.
//
// This list is load-bearing and must stay exhaustive. The bazel half is mechanically
// derivable — a sandboxed test can only read what its target declares in `data` — and
// scripts/test-infra/select-affected-external-inputs.test.mjs re-derives every cross-tree `data` dep
// from the BUILD files and fails if one is not covered here. The ledger half cannot be
// derived that way (those targets are `manual`, so they run unsandboxed and read straight
// from the worktree), so each entry below cites the test that does the reading.
//
// `ledgerModules` is listed separately from `patterns` because the two selections answer
// different questions: bazel needs the target pattern to test, the native ledger needs the
// `module` value of the row to run. A file can feed one and not the other.

/**
 * @typedef {{
 *   match: (file: string) => boolean,
 *   samplePath: string,
 *   patterns: string[],
 *   ledgerModules: string[],
 * }} ExternalInputRule
 */

/** @type {ExternalInputRule[]} */
export const externalInputRules = [
  {
    // services/bossd/internal/contentkeys and services/boss/internal/adapter/cloudrpc
    // conformance tests read the shared content-key vectors fixture.
    match: (f) => f.startsWith('lib/bossalib/contract/cloud/contentkey/'),
    samplePath: 'lib/bossalib/contract/cloud/contentkey/testdata/vectors.json',
    patterns: [
      '//services/bossd/internal/contentkeys/...',
      '//services/boss/internal/adapter/cloudrpc/...',
    ],
    ledgerModules: [],
  },
  {
    // services/bossd/internal/status/background_hold_poller_test.go reads the shared pane fixture.
    match: (f) => f.startsWith('lib/bossalib/contract/plugin/statusdetect/'),
    samplePath:
      'lib/bossalib/contract/plugin/statusdetect/testdata/claude_turn_done_background_shell_plain.txt',
    patterns: ['//services/bossd/internal/status/...'],
    ledgerModules: [],
  },
  {
    match: (f) => f.startsWith('lib/bossalib/contract/cloud/deviceroster/'),
    samplePath: 'lib/bossalib/contract/cloud/deviceroster/testdata/vectors.json',
    patterns: [
      '//services/bossd/internal/deviceroster/...',
      '//services/bosso/internal/deviceroster/...',
    ],
    ledgerModules: [],
  },
  {
    match: (f) => f.startsWith('lib/bossalib/contract/cloud/devicesig/'),
    samplePath: 'lib/bossalib/contract/cloud/devicesig/testdata/vectors.json',
    patterns: ['//services/bossd/api/upstream/...', '//services/bosso/api/auth/...'],
    ledgerModules: [],
  },
  {
    match: (f) => f.startsWith('lib/bossalib/contract/cloud/orgroster/'),
    samplePath: 'lib/bossalib/contract/cloud/orgroster/testdata/vectors.json',
    patterns: ['//services/bossd/api/upstream/...', '//services/bosso/api/orchestrator/...'],
    ledgerModules: [],
  },
  {
    // Every runner's conformance test imports the shared suite. Suite-only changes
    // must rerun those callers as well as the suite's owning module.
    match: (f) => f.startsWith('lib/bossalib/contract/plugin/plugin/agentrunnertest/'),
    samplePath: 'lib/bossalib/contract/plugin/plugin/agentrunnertest/agentrunnertest.go',
    patterns: [
      '//plugins/bossd-plugin-acp/...',
      '//plugins/bossd-plugin-antigravity/...',
      '//plugins/bossd-plugin-claude/...',
      '//plugins/bossd-plugin-codex/...',
      '//plugins/bossd-plugin-grok/...',
      '//plugins/bossd-plugin-opencode/...',
      '//plugins/bossd-plugin-stub-runner/...',
    ],
    ledgerModules: [],
  },
  {
    // services/bosso/api/orchestrator/seal_marks_test.go (guard proto-field-seal-marked)
    // and services/bossd/api/upstream/cloud_redaction_marks_test.go import kit/envelope;
    // services/boss/internal/adapter/cloudrpc/sealed_test.go reads testdata/sealed-session.json;
    // services/mcp-gateway/internal/adapter/proxybackend/tracker_issues_content_test.go reads
    // testdata/legacy-tracker-issue.json.
    match: (f) => f.startsWith('lib/bossalib/kit/envelope/'),
    samplePath: 'lib/bossalib/kit/envelope/marking.go',
    patterns: [
      '//services/bossd/api/upstream/...',
      '//services/bosso/api/orchestrator/...',
      '//services/boss/internal/adapter/cloudrpc/...',
      '//services/mcp-gateway/internal/adapter/proxybackend/...',
    ],
    ledgerModules: [],
  },
  {
    // //lib/bossalib/kit/telemetry:telemetry_test `data` deps; client_test.go reads the
    // docs to assert doc/Go analytics-event parity.
    match: (f) => f.startsWith('docs/analytics/'),
    samplePath: 'docs/analytics/events.md',
    patterns: ['//lib/bossalib/...'],
    ledgerModules: [],
  },
  {
    // lib/bossalib/apiversion/webversion_test.go reads services/web/src/shared/lib/api/api.ts. That row is
    // bazel-`manual` (it escapes the module), so this feeds the LEDGER, not the graph.
    match: (f) => f === 'services/web/src/shared/lib/api/api.ts',
    samplePath: 'services/web/src/shared/lib/api/api.ts',
    patterns: [],
    ledgerModules: ['lib/bossalib'],
  },
  {
    // lib/bossalib/apiversion/openapiversion_test.go reads services/docs/openapi/*.yaml.
    // That row is bazel-`manual` (it escapes the module), so this feeds the LEDGER, not the graph.
    match: (f) => f.startsWith('services/docs/openapi/'),
    samplePath: 'services/docs/openapi/base.openapi.yaml',
    patterns: [],
    ledgerModules: ['lib/bossalib'],
  },
  {
    // //services/bosso/internal/productparity:productparity_test `data` deps; trial_test.go reads these
    // cross-surface sources to keep checkout, web, marketing, and TUI trial copy in sync, and
    // free_daemon_limit_test.go reads the free machine limit declared in pricing.ts.
    match: (f) =>
      f === 'lib/web-helpers/src/pricing.ts' ||
      f.startsWith('services/boss/api/tui/settings/') ||
      f.startsWith('services/bosso/api/orchestrator/') ||
      f.startsWith('services/marketing/src/components/pricing/') ||
      f.startsWith('services/marketing/src/pages/') ||
      f.startsWith('services/web/src/pages/') ||
      f.startsWith('services/web/src/features/billing/'),
    samplePath: 'services/web/src/pages/Billing.tsx',
    patterns: ['//services/bosso/internal/productparity/...'],
    ledgerModules: [],
  },
  {
    // services/boss reads the published skills' prose surfaces. Both the graph target and
    // the manual row consume these.
    match: (f) => f.startsWith('docs/skills/') || f.startsWith('services/docs/docs/skills/'),
    samplePath: 'docs/skills/README.md',
    patterns: ['//services/boss/...'],
    ledgerModules: ['services/boss'],
  },
  {
    // services/bossd/testharness spawns plugins/bossd-plugin-codex/testdata fakes.
    match: (f) => f.startsWith('plugins/bossd-plugin-codex/testdata/'),
    samplePath: 'plugins/bossd-plugin-codex/testdata/fake_codex_tui.sh',
    patterns: ['//services/bossd/...'],
    ledgerModules: ['services/bossd'],
  },
  {
    // //services/bossd/internal/accountwiring:accountwiring_test declares
    // //plugins/bossd-plugin-codex:unavailable.go as a `data` dep;
    // TestRunnerUnavailableMarkersMatchPluginSource reads that source so the plugin's
    // non-execution sentinel and the host's runnerUnavailableMarkers cannot drift apart
    // unnoticed (BOS-1172). That reader is an ordinary sandboxed graph target, not a
    // bazel-`manual` ledger row, so it feeds `patterns` and adds no ledger module.
    //
    // The match is the whole plugin directory because that IS the bazel package the label
    // points at: plugins/bossd-plugin-codex has no sub-BUILD files, so testdata/ and the
    // root sources are one package and a change anywhere in it can move the exported file.
    match: (f) => f.startsWith('plugins/bossd-plugin-codex/'),
    samplePath: 'plugins/bossd-plugin-codex/unavailable.go',
    patterns: ['//services/bossd/...'],
    ledgerModules: [],
  },
  {
    // //services/bosso/api/auth:auth_test declares //services/bossd/cmd:main.go and
    // //services/bossd/internal/notesync:worker.go as `data` deps;
    // TestDaemonTokenProceduresCoverBossdDaemonTokenCalls scans them for orchestrator calls
    // bossd makes with its daemon token, so bosso's daemonTokenProcedures allowlist cannot
    // fall behind bossd (BOS-1553). An ordinary sandboxed graph target: patterns only. The
    // match is each label's bazel package, excluding sub-packages such as cmd/apiversioncheck.
    match: (f) =>
      ['services/bossd/cmd/', 'services/bossd/internal/notesync/'].some(
        (dir) => f.startsWith(dir) && !f.slice(dir.length).includes('/'),
      ),
    samplePath: 'services/bossd/internal/notesync/worker.go',
    patterns: ['//services/bosso/...'],
    ledgerModules: [],
  },
  {
    // //lib/bossalib/kit/envelope:envelope_test declares
    // //services/web/src/features/terminal-encryption/testdata:sealed-request.json
    // as a `data` dep; TestOpensTypeScriptSealedRequest reads that fixture.
    match: (f) => f.startsWith('services/web/src/features/terminal-encryption/testdata/'),
    samplePath: 'services/web/src/features/terminal-encryption/testdata/sealed-request.json',
    patterns: ['//lib/bossalib/kit/envelope/...'],
    ledgerModules: [],
  },
  {
    // //services/boss/internal/adapter/cloudrpc:cloudrpc_test and
    // //services/mcp-gateway/internal/adapter/proxybackend:proxybackend_test declare
    // //services/bosso/api/orchestrator:testdata/web-command-arms.json as a `data` dep;
    // services/boss/internal/adapter/cloudrpc/viewer_command_control_arms_test.go and
    // services/mcp-gateway/internal/adapter/proxybackend/command_arms_fixture_test.go read it.
    match: (f) =>
      f.startsWith('services/bosso/api/orchestrator/') &&
      (!f.slice('services/bosso/api/orchestrator/'.length).includes('/') ||
        f.startsWith('services/bosso/api/orchestrator/testdata/')),
    samplePath: 'services/bosso/api/orchestrator/testdata/web-command-arms.json',
    patterns: [
      '//services/boss/internal/adapter/cloudrpc/...',
      '//services/mcp-gateway/internal/adapter/proxybackend/...',
    ],
    ledgerModules: [],
  },
]
