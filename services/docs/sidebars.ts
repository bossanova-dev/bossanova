import type { SidebarsConfig } from '@docusaurus/plugin-content-docs'

const sidebars: SidebarsConfig = {
  docs: [
    {
      type: 'category',
      label: 'Get Started',
      collapsed: false,
      items: ['intro', 'install', 'upgrade', 'quick-start'],
    },
    {
      type: 'category',
      label: 'Concepts',
      collapsed: false,
      items: ['how-it-works', 'concepts/worktrees', 'plugins'],
    },
    {
      type: 'category',
      label: 'Guides',
      collapsed: false,
      items: [
        'guides/account-rotation',
        'guides/agent-plugins',
        'guides/broadcasts',
        'guides/cron-jobs',
        'guides/github-callbacks',
        'guides/hermes',
        'guides/human-tasks',
        'guides/inbound-triggers',
        'guides/logging',
        'guides/mcp',
        'guides/project-config',
        'guides/notes',
        'guides/organizations',
        'guides/pr-lifecycle',
        'guides/remote-daemons',
        'guides/setup-scripts',
        'guides/login',
        'guides/software-factory',
        'guides/web',
        'guides/webhooks',
      ],
    },
    {
      type: 'category',
      label: 'Skills',
      collapsed: false,
      items: ['skills/overview', 'skills/config', 'skills/extensions'],
    },
    {
      type: 'category',
      label: 'Configuration',
      collapsed: false,
      items: ['reference/settings', 'reference/cli-reference'],
    },
    {
      type: 'category',
      label: 'API Reference',
      collapsed: false,
      items: [
        {
          type: 'link',
          label: 'OrchestratorService (OpenAPI)',
          href: '/reference/api',
        },
        'reference/api-changelog',
      ],
    },
    {
      type: 'category',
      label: 'Security & Privacy',
      collapsed: false,
      items: ['reference/privacy', 'reference/security-and-permissions'],
    },
    {
      type: 'category',
      label: 'Help',
      collapsed: false,
      items: ['help/faq', 'help/troubleshooting', 'help/uninstall'],
    },
  ],
}

export default sidebars
