export default {
  boundary: true,
  id: 'bossalib-contract-subgroups',
  rule: 'Every Go package under lib/bossalib/contract/ lives inside cloud/, daemon/, or plugin/.',
  command: 'node scripts/guards/bossalib-contract-subgroups.mjs',
  wiring: { make: 'lint-scripts', ci: { workflow: 'test-scripts.yml', job: 'scripts' } },
  scans: ['lib/bossalib/contract/**/*.go'],
  baseline: null,
  proof: {
    file: 'scripts/guards/bossalib-contract-subgroups.test.mjs',
    test: 'bossalib-contract-subgroups rejects packages outside cloud, daemon, or plugin',
  },
}
