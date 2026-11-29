export default {
  id: 'proto-field-seal-marked',
  rule: 'Every field of a sealed proto message and its header-reachable submessages carries a seal mark.',
  command: "go -C services/bosso test ./api/orchestrator/ -run '^TestEverySealedFieldIsMarked$'",
  wiring: { make: 'test-bosso', ci: { workflow: 'bazel.yml', job: 'go-test' } },
  scans: [
    'proto/bossanova/v1/*.proto',
    'lib/bossalib/kit/envelope/*.go',
    'services/bosso/api/orchestrator/seal_marks_test.go',
  ],
  baseline: null,
  proof: {
    file: 'services/bosso/api/orchestrator/seal_marks_test.go',
    test: 'TestSealMarkingReportsASeededUnmarkedField',
  },
}
