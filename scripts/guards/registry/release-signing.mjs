export default {
  id: 'release-signing',
  rule: 'Darwin release binaries are signed and notarized or the release fails: no signing step is conditional and no job ships an unsigned darwin artifact.',
  command: 'node --test scripts/guards/check-release-signing.test.mjs',
  wiring: { make: 'test-scripts', ci: { workflow: 'test-scripts.yml', job: 'scripts' } },
  scans: ['.github/workflows/**'],
  baseline: null,
  proof: {
    file: 'scripts/guards/check-release-signing.test.mjs',
    test: 'a signing step skipped when secrets are missing fails',
  },
}
