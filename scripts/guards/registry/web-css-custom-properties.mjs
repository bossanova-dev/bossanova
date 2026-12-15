export default {
  id: 'web-css-custom-properties',
  rule: 'Web CSS custom property references resolve to defined tokens.',
  command: 'node scripts/guards/check-web-css-custom-properties.mjs',
  wiring: { make: 'lint-scripts', ci: { workflow: 'test-scripts.yml', job: 'scripts' } },
  scans: [
    'services/web/src/**/*.css',
    'services/web/src/**/*.ts',
    'services/web/src/**/*.tsx',
    'lib/ui-tokens/index.css',
    'lib/ui-tokens/app.css',
  ],
  baseline: null,
  proof: {
    file: 'scripts/guards/check-web-css-custom-properties.test.mjs',
    test: 'an undefined custom property in a web stylesheet fails naming file, line, property and nearest token',
  },
}
