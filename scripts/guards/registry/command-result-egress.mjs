export default {
  id: 'command-result-egress',
  rule: 'Every plaintext field a CommandResult payload arm sends to bosso under encryption_required is a sealed-root identity, a stated header or a baselined pending field; the baseline only shrinks.',
  command:
    'go -C services/bossd test ./api/upstream -run TestEveryCommandResultFieldIsSealedOrStated -count=1 -v',
  wiring: {
    make: 'test-bossd',
    ci: {
      workflow: 'bazel.yml',
      job: 'go-test',
    },
  },
  scans: [
    'proto/bossanova/v1/*.proto',
    'services/bossd/api/upstream/cloud_redaction.go',
    'services/bossd/api/upstream/cloud_seal.go',
    'services/bossd/api/upstream/account_sync.go',
    'services/bossd/api/upstream/command_result_egress_test.go',
  ],
  baseline: 'services/bossd/api/upstream/testdata/command_result_egress_baseline.json',
  proof: {
    file: 'services/bossd/api/upstream/command_result_egress_test.go',
    test: 'TestCommandResultEgressReportsASeededPlaintextField',
  },
}
