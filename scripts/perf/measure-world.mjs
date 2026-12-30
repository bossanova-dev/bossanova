// The sessions a measurement runs against: a spread of states and pull requests seeded with
// `scenario apply`, live stub panes in some of their chats, and sessions created through the daemon
// the way a client creates them.

import { randomUUID } from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'

import { waitFor } from './perf-stack.mjs'

const REPO = 'measure/measure'

const pr = (number, over = {}) => ({
  number,
  state: 'OPEN',
  checks: 'PASSED',
  mergeable: true,
  headSha: 'branch-head',
  ...over,
})

const chats = (...roles) => roles.map((role) => ({ key: role, role, title: `${role} chat` }))

// `panes` names, per chat role, what its stub pane does once the daemon hosts it.
export const RECOVERY_SESSIONS = [
  {
    key: 'working',
    state: 'IMPLEMENTING_PLAN',
    chats: chats('build', 'operator'),
    panes: { build: 'working', operator: 'idle' },
  },
  {
    key: 'waiting',
    state: 'IMPLEMENTING_PLAN',
    chats: chats('build'),
    panes: { build: 'question' },
  },
  {
    key: 'review',
    state: 'READY_FOR_REVIEW',
    pr: pr(11),
    chats: chats('build', 'verify', 'operator'),
    panes: { build: 'idle', verify: 'working' },
  },
  {
    key: 'draft',
    state: 'GREEN_DRAFT',
    pr: pr(12, { draft: true }),
    chats: chats('build'),
    panes: { build: 'idle' },
  },
  {
    key: 'checks',
    state: 'AWAITING_CHECKS',
    pr: pr(13, { checks: 'PENDING' }),
    chats: chats('build'),
    panes: { build: 'idle' },
  },
  {
    key: 'fixing',
    state: 'FIXING_CHECKS',
    pr: pr(14, { checks: 'FAILED' }),
    chats: chats('repair'),
    panes: { repair: 'working' },
  },
  {
    key: 'blocked',
    state: 'BLOCKED',
    blockedReason: 'needs a decision from a person',
    chats: chats('build'),
    panes: { build: 'question' },
  },
  { key: 'merged', state: 'MERGED', pr: pr(15, { state: 'MERGED' }), chats: chats('build') },
  { key: 'closed', state: 'CLOSED', pr: pr(16, { state: 'CLOSED' }) },
  { key: 'archived', state: 'READY_FOR_REVIEW', pr: pr(17), archived: true, chats: chats('build') },
  { key: 'orphaned', state: 'ORPHANED', chats: chats('build') },
  { key: 'setup-error', state: 'BLOCKED', setupError: 'setup script exited 1' },
]

export function scenarioDocument(name, sessions, operations = []) {
  const repos = [...new Set(sessions.map((session) => session.repo ?? REPO))]
  return {
    version: 1,
    name,
    repos: repos.map((key) => ({ key, displayName: key.split('/')[1] })),
    sessions: sessions.map(({ panes: _panes, key, ...session }) => ({
      key,
      repo: REPO,
      title: `${key} session`,
      ...session,
    })),
    operations,
  }
}

/** The repository the measurement's sessions belong to: the one `scenario apply` registered. */
export async function measureRepo(stack) {
  const { repos = [] } = await stack.rpc('ListRepos')
  const repo = repos.find((candidate) => candidate.displayName === REPO.split('/')[1])
  if (!repo) throw new Error('the measurement repository is not registered')
  return repo
}

const MARKERS = { working: '.stub-pane', idle: '.stub-pane', question: '.stub-question' }

/** Host a chat in a live stub pane that behaves as `kind`, and wait until the pane shows it. */
export async function livePane(
  stack,
  { sessionId, worktreePath, agentSessionId, title, role },
  kind,
) {
  const marker = path.join(worktreePath, MARKERS[kind])
  fs.writeFileSync(marker, kind === 'question' ? 'Which way should this go?' : kind)
  try {
    const { chat } = await stack.rpc('RecordChat', {
      sessionId,
      agentSessionId,
      title,
      agentName: 'stub',
      role: `CHAT_ROLE_${role.toUpperCase()}`,
    })
    const name = await waitFor(`the ${kind} pane of ${agentSessionId}`, async () => {
      const { chats: listed = [] } = await stack.rpc('ListChats', { sessionId })
      const found = listed.find((entry) => entry.agentSessionId === agentSessionId)
      const session = found?.tmuxSessionName
      return session && /stub /.test(stack.panes()[session]?.text ?? '') ? session : null
    })
    return { chat, tmuxSessionName: name }
  } finally {
    fs.rmSync(marker, { force: true })
  }
}

/** Seed `sessions` and give the chats that ask for one a live pane. Returns ids by key. */
export async function seedWorld(stack, sessions, operations = []) {
  const applied = await stack.apply(scenarioDocument('recovery', sessions, operations))
  const ids = applied.keys.sessions
  for (const spec of sessions) {
    if (!spec.panes) continue
    const { session } = await stack.rpc('GetSession', { id: ids[spec.key] })
    for (const [role, kind] of Object.entries(spec.panes)) {
      await livePane(
        stack,
        {
          sessionId: ids[spec.key],
          worktreePath: session.worktreePath,
          agentSessionId: `${ids[spec.key]}-${role}`,
          title: `${role} chat`,
          role,
        },
        kind,
      )
    }
  }
  return ids
}

export async function setSetupScript(stack, repoId, script) {
  await stack.rpc('UpdateRepo', { id: repoId, setupScript: script })
}

/**
 * Create a session the way a client does. An attended one gets its chat from a RecordChat, as
 * attaching the TUI does; an unattended one is started by the daemon itself, and its pane comes
 * from the repository's setup script.
 */
export async function createSession(stack, repoId, title, { unattended = false } = {}) {
  const messages = await stack.stream('CreateSession', {
    repoId,
    title,
    plan: `measure ${title}`,
    agentName: 'stub',
    force: true,
    // The stack's fake GitHub opens no pull requests, so none is attempted.
    deferPr: true,
    ...(unattended ? { isTmuxUnattended: true } : {}),
  })
  const created = messages.findLast((message) => message.sessionCreated)?.sessionCreated
  const session = created?.session
  if (!session) throw new Error(`CreateSession returned no session: ${JSON.stringify(messages)}`)
  return (await stack.rpc('GetSession', { id: session.id })).session
}

/** A session with a live chat of the given kind, attended or unattended. */
export async function liveSession(
  stack,
  repoId,
  title,
  { unattended = false, kind = 'idle' } = {},
) {
  if (unattended) {
    await setSetupScript(stack, repoId, `printf ${kind} > .stub-pane`)
    const session = await createSession(stack, repoId, title, { unattended })
    const agentSessionId = await waitFor(`the chat of ${title}`, async () => {
      const { chats: listed = [] } = await stack.rpc('ListChats', { sessionId: session.id })
      const chat = listed.find((entry) => entry.tmuxSessionName)
      return chat && /stub /.test(stack.panes()[chat.tmuxSessionName]?.text ?? '')
        ? chat.agentSessionId
        : null
    })
    await setSetupScript(stack, repoId, '')
    return { session, agentSessionId }
  }
  const session = await createSession(stack, repoId, title)
  const agentSessionId = randomUUID()
  await livePane(
    stack,
    {
      sessionId: session.id,
      worktreePath: session.worktreePath,
      agentSessionId,
      title,
      role: 'build',
    },
    kind,
  )
  return { session, agentSessionId }
}

export async function removeSession(stack, id) {
  await stack.rpc('RemoveSession', { id, shouldDiscardFiles: true })
}

/** Wait until the daemon serves the same durable state twice, `gapMs` apart. */
export async function settle(stack, { gapMs = 3000, timeoutMs = 240_000 } = {}) {
  const durable = (sessions) =>
    JSON.stringify(
      sessions
        .map(({ id, state, prNumber, archivedAt, title }) => [
          id,
          state,
          prNumber,
          archivedAt,
          title,
        ])
        .sort(),
    )
  let previous = null
  return waitFor(
    'the world to settle',
    async () => {
      const { sessions = [] } = await stack.rpc('ListSessions', { includeArchived: true })
      const current = durable(sessions)
      if (current === previous) return true
      previous = current
      await sleep(gapMs)
      return false
    },
    { timeoutMs },
  )
}
