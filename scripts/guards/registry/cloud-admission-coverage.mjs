export default {
  id: 'cloud-admission-coverage',
  rule: 'Every OrchestratorCommand and TerminalClientMessage arm has an admission class, and with encryption required each unsigned or unsealed one is refused before its handler runs.',
  command:
    "go -C lib/bossalib test ./kit/daemoncaps/ -run '^TestAdmissionClassifiesEveryArm$' && go -C services/bossd test ./api/upstream/ -run '^TestEvery(CommandArm|TerminalMessage)PassesAdmission$'",
  wiring: { make: 'test', ci: { workflow: 'bazel.yml', job: 'go-test' } },
  scans: [
    'proto/bossanova/v1/stream.proto',
    'lib/bossalib/kit/daemoncaps/admission*.go',
    'services/bossd/api/upstream/admission*.go',
    'services/bossd/api/upstream/command_dispatcher.go',
    'services/bossd/api/upstream/terminal_stream.go',
  ],
  baseline: null,
  proof: {
    file: 'lib/bossalib/kit/daemoncaps/admission_coverage_test.go',
    test: 'TestAdmissionCoverageReportsSeededUnclassifiedArm',
  },
}
