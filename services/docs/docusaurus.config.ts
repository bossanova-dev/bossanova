import type { Config } from '@docusaurus/types'
import type * as Preset from '@docusaurus/preset-classic'
import { sentryRelease } from './src/vendor/web-helpers/sentry-init'
import { sentryUploadPlugin } from './scripts/sentry-upload'
import { isStagingHost } from './scripts/generate-robots.mjs'
import agentPages from './plugins/agent-pages.mjs'
import { codeTheme } from './src/lib/codeTheme'

const posthogHost = process.env.PUBLIC_POSTHOG_HOST ?? 'https://k.bossanova.dev'
const posthogProjectToken = process.env.PUBLIC_POSTHOG_PROJECT_TOKEN
// GA4 (docs/analytics/google-analytics.md); set only by the production build.
const ga4MeasurementId = process.env.PUBLIC_GA4_MEASUREMENT_ID
const bossEnv = process.env.PUBLIC_BOSS_ENV ?? 'production'
const release = sentryRelease('docs', process.env.PUBLIC_BUILD_SHA)
const docsUrl = process.env.PUBLIC_DOCS_URL?.trim() || 'https://docs.bossanova.dev'

function isStagingUrl(url: string) {
  try {
    return isStagingHost(new URL(url).hostname)
  } catch {
    return false
  }
}

const config: Config = {
  title: 'Bossanova Docs',
  tagline: 'Run coding agents side by side on your own computers.',
  favicon: 'img/favicon.svg',

  url: docsUrl,
  baseUrl: '/',
  noIndex: isStagingUrl(docsUrl),

  organizationName: 'bossanova-dev',
  projectName: 'bossanova',

  onBrokenLinks: 'throw',
  onBrokenAnchors: 'throw',

  customFields: {
    posthogHost,
    posthogProjectToken,
    ga4MeasurementId,
    bossEnv,
    sentryRelease: release,
  },

  clientModules: ['./src/clientModule.ts'],

  markdown: {
    mermaid: true,
    hooks: {
      onBrokenMarkdownLinks: 'throw',
    },
  },

  themes: ['@docusaurus/theme-mermaid'],

  i18n: {
    defaultLocale: 'en',
    locales: ['en'],
  },

  presets: [
    [
      'classic',
      {
        docs: {
          routeBasePath: '/',
          sidebarPath: './sidebars.ts',
          editUrl: 'https://github.com/bossanova-dev/bossanova/edit/main/services/docs/',
        },
        blog: false,
        theme: {
          customCss: './src/css/custom.css',
        },
      } satisfies Preset.Options,
    ],
  ],

  plugins: [
    sentryUploadPlugin(process.env, release),
    agentPages,
    [
      require.resolve('@easyops-cn/docusaurus-search-local'),
      {
        hashed: true,
        indexBlog: false,
        docsRouteBasePath: '/',
        searchBarShortcutHint: true,
        searchResultLimits: 10,
        explicitSearchResultPath: true,
      },
    ],
  ],

  themeConfig: {
    colorMode: {
      defaultMode: 'light',
      respectPrefersColorScheme: true,
    },
    docs: {
      sidebar: { autoCollapseCategories: false },
    },
    tableOfContents: { minHeadingLevel: 2, maxHeadingLevel: 3 },
    navbar: {
      title: 'Bossanova',
      logo: {
        alt: '',
        src: 'img/logo.svg',
        width: 28,
        height: 28,
      },
      items: [
        { type: 'docSidebar', sidebarId: 'docs', label: 'Docs', position: 'left' },
        { type: 'docSidebar', sidebarId: 'reference', label: 'Reference', position: 'left' },
        { type: 'docSidebar', sidebarId: 'agents', label: 'For agents', position: 'left' },
        { type: 'search', position: 'right' },
        { href: 'https://bossanova.dev', label: 'Website', position: 'right', target: '_self' },
        { href: 'https://github.com/bossanova-dev/bossanova', label: 'GitHub', position: 'right' },
        {
          href: 'https://app.bossanova.dev',
          label: 'Sign in',
          position: 'right',
          target: '_self',
        },
        {
          href: 'https://bossanova.dev/download',
          label: 'Download',
          position: 'right',
          className: 'navbar__download',
          target: '_self',
        },
      ],
    },
    footer: {
      links: [
        {
          title: 'Start',
          items: [
            { label: 'Quick start', to: '/quick-start' },
            { label: 'Install', to: '/install' },
            { label: 'How it works', to: '/how-it-works' },
          ],
        },
        {
          title: 'Reference',
          items: [
            { label: 'Command line', to: '/reference/cli' },
            { label: 'MCP tools', to: '/reference/mcp' },
            { label: 'API', to: '/reference/api' },
          ],
        },
        {
          title: 'For agents',
          items: [
            { label: 'llms.txt', href: 'https://docs.bossanova.dev/llms.txt', target: '_self' },
            { label: 'Connect an agent', to: '/guides/mcp' },
          ],
        },
        {
          title: 'Bossanova',
          items: [
            { label: 'Website', href: 'https://bossanova.dev', target: '_self' },
            { label: 'Changelog', href: 'https://bossanova.dev/changelog', target: '_self' },
            { label: 'GitHub', href: 'https://github.com/bossanova-dev/bossanova' },
          ],
        },
      ],
      copyright: `Copyright © ${new Date().getFullYear()} Bossanova`,
    },
    prism: {
      theme: codeTheme,
      darkTheme: codeTheme,
      additionalLanguages: ['bash', 'go', 'json', 'toml', 'yaml'],
    },
  } satisfies Preset.ThemeConfig,
}

export default config
