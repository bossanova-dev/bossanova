// The recovery measurement: which stack each kind of trial runs on, and what it reports.

import { seedWorld, settle, RECOVERY_SESSIONS, liveSession, measureRepo } from './measure-world.mjs'
import { table } from './measure-stats.mjs'
import {
  archiveKills,
  creationKills,
  deferredArchive,
  idleTrials,
  killWithMergesInFlight,
  mergeKills,
} from './recovery-trials.mjs'
import { supervisedKills } from './supervised-kills.mjs'

// Sessions made the way a user or a schedule makes them, alongside the seeded states.
async function addRealSessions(stack, log) {
  const repo = await measureRepo(stack)
  await liveSession(stack, repo.id, 'attended working', { kind: 'working' })
  await liveSession(stack, repo.id, 'unattended working', { unattended: true, kind: 'working' })
  await liveSession(stack, repo.id, 'unattended idle', { unattended: true })
  await stack.rpc('UpdateRepo', { id: repo.id, setupScript: 'printf working > .stub-pane' })
  const { cronJob } = await stack.rpc('CreateCronJob', {
    repoId: repo.id,
    name: 'measure cron',
    prompt: 'measure',
    schedule: '0 0 1 1 *',
    isEnabled: true,
    agentName: 'stub',
  })
  await stack.rpc('RunCronJobNow', { id: cronJob.id }, { timeoutMs: 120_000 })
  log('real and cron sessions created')
}

async function world(stack, log, { real }) {
  await seedWorld(stack, RECOVERY_SESSIONS)
  if (real) await addRealSessions(stack, log)
  await settle(stack)
  const snap = await stack.snapshot()
  return {
    sessions: Object.values(snap.sessions).map((session) => ({
      title: session.title,
      state: session.state,
      archived: Boolean(session.archivedAt),
    })),
    chats: Object.keys(snap.chats).length,
    livePanes: Object.keys(snap.panes).length,
  }
}

// A held merge needs a head the daemon has already observed, so it is named outright:
// `branch-head` leaves the seeded observation without one and the merge is refused.
const MERGE_HEAD = 'a1'.repeat(20)

// Merges are serialized per repository, so each held one gets its own. The first is merged again
// and again; every merge that lands uses up one of the others.
function mergeSessions(count) {
  return Array.from({ length: count }, (_, i) => ({
    key: `merge-${i + 1}`,
    repo: `measure/merge-${i + 1}`,
    state: 'READY_FOR_REVIEW',
    pr: { number: 21 + i, state: 'OPEN', checks: 'PASSED', mergeable: true, headSha: MERGE_HEAD },
    chats: [{ key: 'build', role: 'build', title: 'build chat' }],
    panes: { build: 'idle' },
  }))
}

async function mergePhase(stack, options, log) {
  const sessions = mergeSessions(1 + options.landedTrials)
  const ids = await seedWorld(
    stack,
    sessions,
    sessions.map(({ key }) => ({ op: 'holdMerge', session: key })),
  )
  const held = sessions.map(({ key, pr }) => ({
    key,
    id: ids[key],
    prNumber: pr.number,
    headSha: pr.headSha,
  }))
  const allAtOnce = await killWithMergesInFlight(stack, held, { log })
  const notLanded = await mergeKills(stack, held.slice(0, 1), {
    trials: options.mergeTrials,
    landed: false,
    log,
  })
  const landed = await mergeKills(stack, held.slice(1), {
    trials: options.landedTrials,
    landed: true,
    log,
  })
  return { allAtOnce, notLanded, landed }
}

// Each group gets its own stack, so what one leaves behind cannot colour another's numbers.
const GROUPS = [
  {
    phases: ['idle', 'clean'],
    async run(stack, wanted, options, log) {
      const results = { world: await world(stack, log, { real: true }) }
      if (wanted.has('idle')) {
        results.idle = await idleTrials(stack, { trials: options.trials, log })
      }
      if (wanted.has('clean')) {
        results.clean = await idleTrials(stack, {
          trials: options.cleanTrials,
          signal: 'SIGTERM',
          log,
        })
      }
      return results
    },
  },
  {
    phases: ['creation', 'archive', 'deferred'],
    async run(stack, wanted, options, log) {
      await world(stack, log, { real: false })
      const results = {}
      if (wanted.has('creation')) {
        results.creation = await creationKills(stack, { trials: options.creationTrials, log })
      }
      if (wanted.has('archive')) {
        results.archive = await archiveKills(stack, { trials: options.archiveTrials, log })
      }
      if (wanted.has('deferred')) {
        results.deferred = [
          await deferredArchive(stack, { cut: false, log }),
          await deferredArchive(stack, { cut: true, log }),
        ]
      }
      return results
    },
  },
  {
    phases: ['merge'],
    async run(stack, _wanted, options, log) {
      return { merge: await mergePhase(stack, options, log) }
    },
  },
  {
    phases: ['supervised'],
    platform: 'linux',
    async run(stack, _wanted, options, log) {
      // The one session registers the repository the trials create theirs in.
      await seedWorld(stack, RECOVERY_SESSIONS.slice(0, 1))
      const supervised = []
      const trials = options.supervisedTrials
      for (const how of ['kill', 'restart']) {
        for (const killMode of [null, 'process']) {
          supervised.push(await supervisedKills(stack, { trials, killMode, how, log }))
        }
      }
      return { supervised }
    },
  },
]

export const RECOVERY_PHASES = GROUPS.flatMap((group) => group.phases)

/** Run the wanted phases; `save` is given everything so far after each stack, so a later failure loses nothing. */
export async function measureRecovery(withStack, options, log, save = (_results) => {}) {
  const wanted = new Set(options.phases)
  const unknown = options.phases.filter((phase) => !RECOVERY_PHASES.includes(phase))
  if (unknown.length) throw new Error(`unknown phases: ${unknown.join(', ')}`)
  const results = {}
  for (const group of GROUPS) {
    if (!group.phases.some((phase) => wanted.has(phase))) continue
    if (group.platform && group.platform !== process.platform) {
      log(`skipping ${group.phases.join(', ')}: needs ${group.platform}`)
      continue
    }
    await withStack(async (stack) => {
      Object.assign(results, await group.run(stack, wanted, options, log))
    })
    save(results)
  }
  return results
}

export function recoveryTable(results) {
  const rows = []
  for (const name of ['idle', 'clean']) {
    const phase = results[name]
    if (!phase) continue
    const { totals, correctMs, neverCorrect, statusesNeverBack } = phase
    rows.push([
      name === 'idle' ? 'kill -9, idle' : 'clean stop',
      totals.trials,
      totals.sessionsLost,
      totals.chatsLost,
      `${totals.panesLost}/${totals.panesReplaced}/${totals.panesEmptied}`,
      totals.fields['session.state']?.count ?? 0,
      // The times below cover only the restarts that came back, so say how many did not.
      `${neverCorrect}/${statusesNeverBack}`,
      correctMs.median,
      correctMs.p95,
      correctMs.max,
    ])
  }
  return table(
    [
      'phase',
      'trials',
      'sessions lost',
      'chats lost',
      'panes lost/replaced/emptied',
      'state changes',
      'never correct/status never back',
      'median ms',
      'p95 ms',
      'worst ms',
    ],
    rows,
  )
}
