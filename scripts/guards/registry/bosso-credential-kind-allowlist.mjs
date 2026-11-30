export default {
  id: 'bosso-credential-kind-allowlist',
  rule: 'bosso handlers and policy check CredentialKind through the shared allowlist helpers, never direct denylist comparisons.',
  command:
    "go -C services/bosso test ./api/orchestrator/ -run '^TestCredentialKindChecksUseSharedAllowlistHelper$'",
  wiring: { make: 'test-bosso', ci: { workflow: 'bazel.yml', job: 'go-test' } },
  scans: ['services/bosso/api/orchestrator/**/*.go', 'services/bosso/internal/domain/policy/*.go'],
  baseline: null,
  proof: {
    file: 'services/bosso/api/orchestrator/credential_kind_guard_test.go',
    test: 'TestCredentialKindScanReportsSeededDenylistComparison',
  },
}
