export default {
  id: 'macos-colours',
  rule: "The native apps draw only the web's colour tokens.",
  command: 'node scripts/guards/check-macos-colours.mjs',
  wiring: { make: 'lint-scripts', ci: { workflow: 'test-scripts.yml', job: 'scripts' } },
  scans: [
    'services/macos/Sources/BossUI/**/*.swift',
    'services/macos/App/**/*.swift',
    'services/ios/Sources/BossMobile/**/*.swift',
    'services/ios/App/**/*.swift',
    'lib/bossanova-kit/Sources/BossApp/**/*.swift',
  ],
  baseline: null,
  proof: {
    file: 'scripts/guards/check-macos-colours.test.mjs',
    test: 'a new hard-coded colour in a Mac view fails',
  },
}
