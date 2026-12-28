// One set of topics for the command line and for MCP, so a reader who knows
// where something is in one finds it in the other.

export const TOPICS = [
  {
    slug: 'sessions',
    title: 'Sessions',
    intro: 'Start sessions, look at them, label them, put them away and bring them back.',
    commands: [
      'attach',
      'ls',
      'new',
      'show',
      'rename',
      'archive',
      'merge',
      'session',
      'label',
      'trash',
    ],
  },
  {
    slug: 'chats',
    title: 'Chats',
    intro: 'Send messages to agents, wait for them and read what they said.',
    commands: ['chats', 'chat', 'tail'],
    tools: ['get_chat_statuses', 'wake_chat', 'record_chat', 'report_chat_status'],
  },
  {
    slug: 'pull-requests',
    title: 'Pull requests and review pages',
    intro: 'Wait for checks, approve, open review pages and start repairs.',
    commands: ['pr', 'proof', 'repair'],
    tools: [
      'get_proof_view_link',
      'link_session_pr',
      'refresh_session_pr',
      'list_check_snapshots',
      'merge_session',
    ],
  },
  {
    slug: 'repositories',
    title: 'Repositories',
    intro: 'Add repositories, change their settings and keep those settings in a file.',
    commands: ['repo', 'project', 'init'],
    tools: [
      'clone_and_register_repo',
      'validate_repo_path',
      'move_repo',
      'get_repo_setup',
      'list_repo_prs',
      'list_tracker_issues',
      'mark_setup_checks_reviewed',
      'open_setup_pr',
    ],
  },
  {
    slug: 'automation',
    title: 'Automation',
    intro: 'Cron jobs, triggers, GitHub callbacks and session webhooks.',
    commands: ['cron', 'trigger', 'callback', 'webhook'],
  },
  {
    slug: 'notes-and-tasks',
    title: 'Notes, human tasks and broadcasts',
    intro: 'Leave something for a later session, ask a person, or tell several agents at once.',
    commands: ['notes', 'task', 'broadcast'],
  },
  {
    slug: 'agents-and-accounts',
    title: 'Agents and accounts',
    intro: 'The coding agents on this computer, the accounts they use and what a run cost.',
    commands: ['agents', 'account', 'plugin', 'cost'],
  },
  {
    slug: 'computers',
    title: 'Computers and sign-in',
    intro: 'Sign in, manage the background service and approve devices.',
    commands: ['login', 'logout', 'auth-status', 'daemon', 'devices', 'org', 'viewer'],
  },
  {
    slug: 'setup-and-tools',
    title: 'Setup and tools',
    intro:
      'Skills, the MCP server, settings and the small commands that help when something is off.',
    commands: [
      'skills',
      'mcp',
      'hermes',
      'settings',
      'env',
      'upgrade',
      'version',
      'fix-terminal',
      'github-usage',
      'lease',
    ],
    tools: ['resolve_context', 'update_settings'],
  },
]

export function commandTopic(path) {
  const first = path.split(' ')[1]
  const topic = TOPICS.find((candidate) => candidate.commands.includes(first))
  if (!topic)
    throw new Error(
      `${path} has no topic: add "${first}" to TOPICS in scripts/reference/topics.mjs`,
    )
  return topic
}

export function toolTopic(name, operations) {
  const named = TOPICS.find((topic) => topic.tools?.includes(name))
  if (named) return named
  const operation = operations.find((candidate) => candidate.mcp === name && candidate.cli)
  if (operation) return commandTopic(operation.cli)
  const onlyMcp = operations.find((candidate) => candidate.mcp === name)
  if (onlyMcp && /session/.test(name)) return TOPICS[0]
  throw new Error(`${name} has no topic: name it in TOPICS in scripts/reference/topics.mjs`)
}
