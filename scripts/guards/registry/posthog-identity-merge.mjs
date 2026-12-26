export default {
  id: 'posthog-identity-merge',
  rule: 'Neither PostHog init sets a persistence option that splits the shared anonymous id, and the workflows agree on one PostHog token and host.',
  command: 'node --test scripts/guards/check-posthog-identity-merge.test.mjs',
  wiring: { make: 'test-scripts', ci: { workflow: 'test-scripts.yml', job: 'scripts' } },
  scans: [
    'services/marketing/src/components/Analytics.astro',
    'services/docs/src/theme/Root.tsx',
    '.github/workflows/**',
  ],
  baseline: null,
  proof: {
    file: 'scripts/guards/check-posthog-identity-merge.test.mjs',
    test: 'a quoted option key is detected',
  },
}
