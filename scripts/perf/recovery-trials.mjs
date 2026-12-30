// What a daemon restart loses: snapshot what the daemon serves and what is in its panes, stop it,
// start it the way the stack does, and compare. One function per moment the kill can land.

import { createHash, randomInt } from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'

import { compareSnapshots, summarize, tallyComparisons } from './measure-stats.mjs'
import {
  createSession,
  liveSession,
  measureRepo,
  removeSession,
  setSetupScript,
} from './measure-world.mjs'
import { waitFor } from './perf-stack.mjs'

const LIST_FIELDS = ['id', 'title', 'prNumber', 'prUrl', 'archivedAt', 'branchName']

// What the first correct list must agree on: every session, and what a person reads it by.
function listKey(sessions) {
  return JSON.stringify(
    sessions.map((session) => LIST_FIELDS.map((field) => session[field] ?? null)).sort(),
  )
}

/** Stop the daemon with `signal`, start it again, and time the first correct list. */
async function restart(stack, signal, expected) {
  const children = stack.daemonChildren()
  const stoppedAt = Date.now()
  await stack.stopDaemon(signal)
  const stopMs = Date.now() - stoppedAt
  const started = await stack.startDaemon()
  let correctMs = started.answerMs
  if (expected && listKey(started.sessions) !== expected) {
    correctMs = await waitFor(
      'a correct list',
      async () => {
        const { sessions = [] } = await stack.rpc('ListSessions', { includeArchived: true })
        return listKey(sessions) === expected ? Date.now() - started.spawnedAt : null
      },
      { timeoutMs: 30_000 },
    ).catch(() => null)
  }
  return { stopMs, spawnedAt: started.spawnedAt, answerMs: started.answerMs, correctMs, children }
}

// A chat a person would be watching: mid-turn, or waiting on them.
const LIVE_STATUSES = ['CHAT_STATUS_WORKING', 'CHAT_STATUS_QUESTION', 'CHAT_STATUS_WAITING']

/** How long until every such chat reads as it did before the restart; null if it never does. */
async function statusesBack(stack, before, from, sessionOf) {
  const wanted = Object.values(before.statuses).filter((entry) =>
    LIVE_STATUSES.includes(entry.status),
  )
  if (wanted.length === 0) return null
  const sessionIds = [...new Set(wanted.map((entry) => sessionOf[entry.agentSessionId]))]
  return waitFor(
    'live chat statuses to return',
    async () => {
      const listed = await Promise.all(
        sessionIds.map((sessionId) => stack.rpc('GetChatStatuses', { sessionId })),
      )
      const now = Object.fromEntries(
        listed.flatMap(({ statuses = [] }) =>
          statuses.map((entry) => [entry.agentSessionId, entry.status]),
        ),
      )
      return wanted.every((entry) => now[entry.agentSessionId] === entry.status)
        ? Date.now() - from
        : null
    },
    { timeoutMs: 20_000, everyMs: 100 },
  ).catch(() => null)
}

async function restartAndCompare(stack, signal, { settleMs = 1000 } = {}) {
  const before = await stack.snapshot()
  const sessionOf = Object.fromEntries(
    Object.values(before.chats).map((chat) => [chat.agentSessionId, chat.sessionId]),
  )
  const timing = await restart(stack, signal, listKey(Object.values(before.sessions)))
  const statusesMs = await statusesBack(stack, before, timing.spawnedAt, sessionOf)
  await sleep(settleMs)
  const after = await stack.snapshot()
  return {
    ...timing,
    statusesMs,
    orphans: stack.reapOrphans(timing.children),
    comparison: compareSnapshots(before, after),
    before,
    after,
  }
}

// A record small enough to keep for every trial: what was lost and what durably changed.
function trialRecord(n, { comparison, stopMs, answerMs, correctMs, statusesMs = null, orphans }) {
  return {
    n,
    stopMs,
    answerMs,
    correctMs,
    statusesMs,
    orphans,
    lost: {
      sessions: comparison.sessions.lost,
      chats: comparison.chats.lost,
      panes: comparison.panes,
    },
    changed: comparison.changes.filter((change) => change.durable),
  }
}

function orphanTally(trials) {
  const byCommand = {}
  for (const { orphans } of trials) {
    for (const orphan of orphans) {
      const name = path.basename(orphan.command.split(' ')[0])
      byCommand[name] = (byCommand[name] ?? 0) + 1
    }
  }
  return byCommand
}

/**
 * Trials with the daemon otherwise idle. Each starts with a session that is new since the last
 * restart, so the first restart's effect on a session is measured every time, not once.
 */
export async function idleTrials(stack, { trials, signal = 'SIGKILL', log }) {
  const repo = await measureRepo(stack)
  const results = []
  const comparisons = []
  let probe = null
  for (let n = 1; n <= trials; n += 1) {
    const next = await liveSession(stack, repo.id, `probe ${signal} ${n}`, {
      unattended: n % 2 === 0,
      kind: 'working',
    })
    if (probe) await removeSession(stack, probe.session.id)
    probe = next
    const outcome = await restartAndCompare(stack, signal)
    const probeState = outcome.after.sessions[probe.session.id]?.state ?? 'missing'
    results.push({
      ...trialRecord(n, outcome),
      probe: { unattended: n % 2 === 0, before: probe.session.state, after: probeState },
    })
    comparisons.push(outcome.comparison)
    log(`${signal} trial ${n}/${trials}: answered in ${outcome.answerMs} ms`)
  }
  if (probe) await removeSession(stack, probe.session.id)
  const left = await restart(stack, signal)
  await sleep(30_000)
  const orphansAfter30s = stack.reapOrphans(left.children)
  return {
    orphansAfter30s,
    signal,
    totals: tallyComparisons(comparisons),
    answerMs: summarize(results.map((result) => result.answerMs)),
    correctMs: summarize(results.map((result) => result.correctMs ?? Infinity)),
    neverCorrect: results.filter((result) => result.correctMs === null).length,
    stopMs: summarize(results.map((result) => result.stopMs)),
    statusesMs: summarize(results.map((result) => result.statusesMs ?? Infinity)),
    statusesNeverBack: results.filter((result) => result.statusesMs === null).length,
    orphans: orphanTally(results),
    trials: results,
  }
}

async function worktreeDirs(stack) {
  const { sessions = [] } = await stack.rpc('ListSessions', { includeArchived: true })
  const recorded = new Set(sessions.map((session) => session.worktreePath).filter(Boolean))
  const base = path.join(stack.state.stateDir, 'worktrees')
  const found = []
  const walk = (dir, depth) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      if (!entry.isDirectory()) continue
      const child = path.join(dir, entry.name)
      if (fs.existsSync(path.join(child, '.git'))) found.push(child)
      else if (depth > 0) walk(child, depth - 1)
    }
  }
  if (fs.existsSync(base)) walk(base, 2)
  return { found, unrecorded: found.filter((dir) => !recorded.has(dir)) }
}

async function chatlessPanes(stack, snap) {
  const owned = new Set(Object.values(snap.chats).map((chat) => chat.tmuxSessionName))
  return Object.keys(snap.panes).filter((name) => !owned.has(name))
}

// Every creation needs the pane marker; the slow one also holds the setup step open.
const PLAIN_SETUP = 'printf idle > .stub-pane'
const SLOW_SETUP = `sleep 2; ${PLAIN_SETUP}`

// Where a creation is cut: after a random delay, or as soon as a step leaves its mark.
async function creationMoment(stack, moment, baseline, durationMs) {
  if (moment === 'random') return sleep(randomInt(Math.ceil(durationMs * 1.1) + 1))
  const seen = {
    row: async () => {
      const { sessions = [] } = await stack.rpc('ListSessions', { includeArchived: true })
      return sessions.length > baseline.sessions
    },
    worktree: async () => (await worktreeDirs(stack)).found.length > baseline.worktrees,
    pane: async () => Object.keys(stack.panes()).length > baseline.panes,
  }[moment]
  await waitFor(`creation to reach its ${moment}`, seen, { timeoutMs: 20_000, everyMs: 1 })
}

export async function creationKills(stack, { trials, log }) {
  const repo = await measureRepo(stack)
  const durations = {}
  for (const [name, script] of [
    ['plain', PLAIN_SETUP],
    ['slowSetup', SLOW_SETUP],
  ]) {
    await setSetupScript(stack, repo.id, script)
    const started = Date.now()
    const made = await createSession(stack, repo.id, `timing ${name}`, { unattended: true })
    durations[name] = Date.now() - started
    await removeSession(stack, made.id)
  }
  const moments = ['row', 'worktree', 'pane', 'random']
  const results = []
  for (let n = 1; n <= trials; n += 1) {
    const moment = moments[(n - 1) % moments.length]
    const setup = Math.floor((n - 1) / moments.length) % 2 ? 'slowSetup' : 'plain'
    const unattended = moment === 'pane' || n % 2 === 0
    await setSetupScript(stack, repo.id, setup === 'slowSetup' ? SLOW_SETUP : PLAIN_SETUP)
    const before = await stack.snapshot()
    const baseline = {
      sessions: Object.keys(before.sessions).length,
      worktrees: (await worktreeDirs(stack)).found.length,
      panes: Object.keys(before.panes).length,
    }
    let client = 'completed'
    const create = createSession(stack, repo.id, `cut ${n}`, { unattended }).catch((err) => {
      client = err.message
    })
    let reached = true
    await creationMoment(stack, moment, baseline, durations[setup]).catch(() => {
      reached = false
    })
    const timing = await restart(stack, 'SIGKILL')
    await create
    // The stranded-bootstrap reaper runs after the daemon starts serving.
    await sleep(8000)
    const orphans = stack.reapOrphans(timing.children)
    const after = await stack.snapshot()
    const comparison = compareSnapshots(before, after)
    const added = comparison.sessions.added.map((id) => {
      const session = after.sessions[id]
      return {
        state: session.state,
        blockedReason: session.blockedReason ?? null,
        setupError: session.setupError ?? null,
        worktreeExists: Boolean(session.worktreePath) && fs.existsSync(session.worktreePath),
        chats: Object.values(after.chats).filter((chat) => chat.sessionId === id).length,
        livePanes: Object.values(after.chats).filter(
          (chat) => chat.sessionId === id && after.panes[chat.tmuxSessionName],
        ).length,
      }
    })
    results.push({
      ...trialRecord(n, { ...timing, orphans, comparison }),
      moment,
      reached,
      setup,
      unattended,
      client,
      added,
      unrecordedWorktrees: (await worktreeDirs(stack)).unrecorded.length,
      chatlessPanes: (await chatlessPanes(stack, after)).length,
    })
    log(`creation trial ${n}/${trials} (${moment}, ${setup}): ${JSON.stringify(added)}`)
    for (const id of comparison.sessions.added) await removeSession(stack, id)
  }
  await setSetupScript(stack, repo.id, '')
  return { durationsMs: durations, trials: results }
}

// Enough ignored files that removing a worktree takes long enough to be cut.
const BULKY_SETUP =
  'mkdir -p .bulk && echo ".bulk/" >> "$(git rev-parse --git-path info/exclude)" && ' +
  'i=0; while [ $i -lt 4000 ]; do : > .bulk/$i; i=$((i+1)); done'

function archive(stack, id) {
  return stack.rpc('ArchiveSession', { id, shouldForce: true, shouldDiscardFiles: true })
}

async function bulkySession(stack, repoId, title) {
  await setSetupScript(stack, repoId, BULKY_SETUP)
  const made = await liveSession(stack, repoId, title)
  await setSetupScript(stack, repoId, '')
  return made
}

async function observeArchive(stack, id, agentSessionId) {
  const snap = await stack.snapshot()
  const session = snap.sessions[id]
  const chat = snap.chats[agentSessionId]
  return {
    listed: Boolean(session),
    archived: Boolean(session?.archivedAt),
    state: session?.state ?? null,
    worktreeExists: Boolean(session?.worktreePath) && fs.existsSync(session.worktreePath),
    chatListed: Boolean(chat),
    paneAlive: Boolean(chat && snap.panes[chat.tmuxSessionName]),
  }
}

/** What the person can still do with what the cut archive left behind. */
async function recoverArchive(stack, id, agentSessionId, observed) {
  const recovery = {}
  if (!observed.archived && !observed.paneAlive) {
    recovery.wake = await stack
      .rpc('WakeChat', { agentSessionId })
      .then((response) => response.outcome ?? 'OUTCOME_UNSPECIFIED')
      .catch(async () => `failed: ${await stack.errorMessage('WakeChat', { agentSessionId })}`)
  }
  if (!observed.archived) {
    recovery.archiveAgain = await archive(stack, id)
      .then(() => 'archived')
      .catch((err) => `failed: ${err.message} ${err.code ?? ''}`.trim())
  }
  return recovery
}

export async function archiveKills(stack, { trials, log }) {
  const repo = await measureRepo(stack)
  const timed = await bulkySession(stack, repo.id, 'archive timing')
  const started = Date.now()
  await archive(stack, timed.session.id)
  const durationMs = Date.now() - started
  await removeSession(stack, timed.session.id)

  const moments = ['pane-gone', 'worktree-going', 'random']
  const results = []
  for (let n = 1; n <= trials; n += 1) {
    const moment = moments[(n - 1) % moments.length]
    const { session, agentSessionId } = await bulkySession(stack, repo.id, `archive cut ${n}`)
    const { chats = [] } = await stack.rpc('ListChats', { sessionId: session.id })
    const pane = chats.find((chat) => chat.agentSessionId === agentSessionId)?.tmuxSessionName
    const bulk = path.join(session.worktreePath, '.bulk')
    const before = await stack.snapshot()
    let client = 'completed'
    const call = archive(stack, session.id).catch((err) => {
      client = err.message
    })
    const probes = {
      'pane-gone': () => !stack.panes()[pane],
      'worktree-going': () => !fs.existsSync(bulk) || fs.readdirSync(bulk).length < 4000,
    }
    if (moment === 'random') await sleep(randomInt(durationMs + 1))
    else await waitFor(moment, probes[moment], { timeoutMs: 30_000, everyMs: 1 })
    const timing = await restart(stack, 'SIGKILL')
    await call
    await sleep(3000)
    const orphans = stack.reapOrphans(timing.children)
    const observed = await observeArchive(stack, session.id, agentSessionId)
    const after = await stack.snapshot()
    const comparison = compareSnapshots(before, after)
    const recovery = await recoverArchive(stack, session.id, agentSessionId, observed)
    results.push({
      ...trialRecord(n, { ...timing, orphans, comparison }),
      moment,
      client,
      observed,
      recovery,
    })
    log(`archive trial ${n}/${trials} (${moment}): ${JSON.stringify(observed)}`)
    await removeSession(stack, session.id)
  }
  return { durationMs, trials: results }
}

/**
 * An archive asked for while the chat is working is put off until the chat goes quiet. Ask,
 * optionally cut the daemon, then make the chat quiet by ending its pane and watch.
 */
export async function deferredArchive(stack, { cut, log }) {
  const repo = await measureRepo(stack)
  const { session, agentSessionId } = await liveSession(stack, repo.id, `deferred cut=${cut}`, {
    kind: 'working',
  })
  await waitFor(
    'the chat to read as working',
    async () => {
      const { statuses = [] } = await stack.rpc('GetChatStatuses', { sessionId: session.id })
      return statuses.some((status) => status.status === 'CHAT_STATUS_WORKING')
    },
    { timeoutMs: 60_000 },
  )
  const response = await stack.rpc('ArchiveSession', { id: session.id })
  let timing = null
  if (cut) {
    timing = await restart(stack, 'SIGKILL')
    stack.reapOrphans(timing.children)
  }
  const { chats = [] } = await stack.rpc('ListChats', { sessionId: session.id })
  const pane = chats.find((chat) => chat.agentSessionId === agentSessionId)?.tmuxSessionName
  stack.tmux(['kill-session', '-t', `=${pane}`])
  const archivedMs = await waitFor(
    'the deferred archive',
    async () => {
      const got = await stack.rpc('GetSession', { id: session.id })
      return got.session.archivedAt ? 1 : null
    },
    { timeoutMs: 90_000, everyMs: 500 },
  ).then(
    () => true,
    () => false,
  )
  const result = {
    cut,
    deferred: response.isDeferred === true,
    answerMs: timing?.answerMs ?? null,
    archivedOnceQuiet: archivedMs,
  }
  log(`deferred archive: ${JSON.stringify(result)}`)
  await removeSession(stack, session.id)
  return result
}

export const holdName = (key) =>
  `merge-${createHash('sha256').update(key).digest('hex').slice(0, 24)}`

// Make the fake GitHub report a pull request as merged, as it would had the merge landed.
function landPullRequest(home, number) {
  const file = path.join(home, 'gh.json')
  const spec = JSON.parse(fs.readFileSync(file, 'utf8'))
  let changed = 0
  for (const response of spec.responses) {
    if (!response.args.includes(`number=${number}`)) continue
    const body = JSON.parse(response.stdout)
    const pullRequest = body.data?.repository?.pullRequest
    if (!pullRequest?.state) continue
    pullRequest.state = 'MERGED'
    response.stdout = JSON.stringify(body)
    changed += 1
  }
  if (changed === 0) throw new Error(`no pull request status to mark merged for #${number}`)
  fs.writeFileSync(file, JSON.stringify(spec), { mode: 0o600 })
}

const holdFile = (home, key, suffix) => path.join(home, 'holds', `${holdName(key)}.${suffix}`)

/** The merges `scenario apply` left waiting on GitHub, all cut by one kill. */
export async function killWithMergesInFlight(stack, held, { log }) {
  // `scenario apply` takes the run's state dir as its home: gh.json and the holds live there.
  const home = stack.state.stateDir
  await waitFor('every merge to reach GitHub', () =>
    held.every(({ key }) => fs.existsSync(holdFile(home, key, 'entered'))),
  )
  const before = await stack.snapshot()
  const timing = await restart(stack, 'SIGKILL', listKey(Object.values(before.sessions)))
  for (const { key } of held) fs.writeFileSync(holdFile(home, key, 'release'), '')
  await sleep(3000)
  const orphans = stack.reapOrphans(timing.children)
  const after = await stack.snapshot()
  const result = {
    ...trialRecord(0, { ...timing, orphans, comparison: compareSnapshots(before, after) }),
    inFlight: held.length,
    states: held.map(({ id }) => after.sessions[id]?.state ?? 'missing'),
  }
  log(`${held.length} merges in flight cut: ${result.states.join(', ')}`)
  return result
}

/** Kill the daemon while a merge is waiting on GitHub; `held` is `[{key, id, prNumber, headSha}]`. */
export async function mergeKills(stack, held, { trials, landed, log }) {
  const results = []
  const home = stack.state.stateDir
  for (let n = 1; n <= trials; n += 1) {
    const target = held[(n - 1) % held.length]
    // `released` stays: cleanup waits for it on every hold, and only the keeper writes it.
    for (const suffix of ['entered', 'release']) {
      fs.rmSync(holdFile(home, target.key, suffix), { force: true })
    }
    const before = await stack.snapshot()
    let client = 'completed'
    const merge = stack
      .rpc('MergeSession', { id: target.id, expectedHeadSha: target.headSha })
      .catch((err) => {
        client = `${err.message} ${err.code ?? ''}`.trim()
      })
    await waitFor('the merge to reach GitHub', () =>
      fs.existsSync(holdFile(home, target.key, 'entered')),
    )
    const timing = await restart(stack, 'SIGKILL', listKey(Object.values(before.sessions)))
    await merge
    // Let the orphaned gh finish, as the request it stands for would.
    fs.writeFileSync(holdFile(home, target.key, 'release'), '')
    if (landed) landPullRequest(home, target.prNumber)
    await sleep(3000)
    const orphans = stack.reapOrphans(timing.children)
    const after = await stack.snapshot()
    /** @type {Record<string, any>} */
    const result = {
      ...trialRecord(n, { ...timing, orphans, comparison: compareSnapshots(before, after) }),
      key: target.key,
      client,
      before: before.sessions[target.id].state,
      after: after.sessions[target.id]?.state ?? 'missing',
    }
    if (landed) {
      const from = Date.now()
      result.shownMergedAfterMs = await waitFor(
        'the merged state',
        async () => {
          const got = await stack.rpc('GetSession', { id: target.id })
          return got.session.state === 'SESSION_STATE_MERGED' ? Date.now() - from : null
        },
        { timeoutMs: 300_000, everyMs: 1000 },
      ).catch(() => null)
    }
    log(`merge trial ${n}/${trials} (${target.key}): ${result.before} -> ${result.after}`)
    results.push(result)
  }
  return results
}
