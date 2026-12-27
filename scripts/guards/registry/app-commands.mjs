export default {
  id: 'app-commands',
  rule: 'The web, Mac and iPhone apps never tell a person to run a command.',
  command: 'node scripts/guards/check-app-commands.mjs',
  wiring: { make: 'lint-scripts', ci: { workflow: 'test-scripts.yml', job: 'scripts' } },
  scans: [
    'services/ios/**/*.swift',
    'services/macos/**/*.swift',
    'lib/bossanova-kit/Sources/**/*.swift',
    'services/web/src/**/*.ts',
    'services/web/src/**/*.tsx',
  ],
  baseline: null,
  proof: {
    file: 'scripts/guards/check-app-commands.test.mjs',
    test: 'a command an app would show fails',
  },
}
