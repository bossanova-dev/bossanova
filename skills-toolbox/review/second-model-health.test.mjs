import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { SECOND_MODEL_AGENTS } from '../second-model-order.mjs'
import {
  AGENTS,
  STREAK_THRESHOLD,
  applyVerdict,
  recordVerdictFile,
} from './second-model-health.mjs'

const SCRIPT = fileURLToPath(new URL('./second-model-health.mjs', import.meta.url))
const BASE = 'a'.repeat(40)
const NOT_AUTHED =
  'claude-review: not_authed: no Claude credential is visible to this process; credentials: present=none'

// A sandbox: a fake `boss` that logs each `notes add` argv as one JSON line, a private state dir,
// and a cwd with no skill config. Nothing touches the real HOME or notes store.
function sandbox(t) {
  const dir = tempDir('second-model-health-', t)
  const notesLog = path.join(dir, 'notes.jsonl')
  const boss = path.join(dir, 'boss')
  fs.writeFileSync(
    boss,
    `#!/usr/bin/env node
require('node:fs').appendFileSync(${JSON.stringify(notesLog)}, JSON.stringify(process.argv.slice(2)) + '\\n')
process.stdout.write('{"id":"note-1"}\\n')
`,
  )
  fs.chmodSync(boss, 0o755)
  const cwd = path.join(dir, 'repo')
  fs.mkdirSync(cwd)
  const env = {
    PATH: process.env.PATH,
    HOME: path.join(dir, 'home'),
    BOSS_BIN: boss,
    BOSS_SECOND_MODEL_HEALTH_DIR: path.join(dir, 'state'),
  }
  let n = 0
  const verdictFile = (secondModel) => {
    n += 1
    const file = path.join(dir, `verdict-${n}.json`)
    const head = n.toString(16).padStart(40, '0')
    fs.writeFileSync(
      file,
      JSON.stringify({ version: 1, status: 'pass', base: BASE, head, findings: [], secondModel }),
    )
    return file
  }
  const notes = () =>
    fs.existsSync(notesLog)
      ? fs
          .readFileSync(notesLog, 'utf8')
          .trim()
          .split('\n')
          .map((line) => JSON.parse(line))
      : []
  const record = (secondModel, extraEnv = {}) => {
    const res = spawnSync(process.execPath, [SCRIPT, 'record', verdictFile(secondModel)], {
      cwd,
      env: { ...env, ...extraEnv },
      encoding: 'utf8',
    })
    assert.equal(res.status, 0, res.stderr)
    return JSON.parse(res.stdout)
  }
  const recordAsync = (secondModel) =>
    new Promise((resolve, reject) => {
      const child = spawn(process.execPath, [SCRIPT, 'record', verdictFile(secondModel)], {
        cwd,
        env,
      })
      let out = ''
      child.stdout.on('data', (chunk) => (out += chunk))
      child.on('error', reject)
      child.on('close', (code) => (code === 0 ? resolve(JSON.parse(out)) : reject(new Error(out))))
    })
  return { cwd, notes, record, recordAsync }
}

const tagsOf = (argv) => argv.flatMap((arg, i) => (argv[i - 1] === '--tag' ? [arg] : []))
const bodyOf = (argv) => argv[argv.indexOf('--') + 1]
const failed = { ran: false, reason: NOT_AUTHED }

test('three failures record one health fact; a fourth records none; a success resets and recovers', (t) => {
  const box = sandbox(t)
  assert.equal(box.record(failed).count, 1)
  assert.equal(box.record(failed).count, 2)
  assert.deepEqual(box.notes(), [])
  const third = box.record(failed)
  assert.equal(third.count, 3)
  assert.equal(third.noted, true)
  assert.equal(box.notes().length, 1)
  const [fact] = box.notes()
  assert.deepEqual(tagsOf(fact), ['health', 'second-model'])
  assert.match(bodyOf(fact), /\bclaude not_authed since \d{4}-\d\d-\d\dT[\d:.]+Z\b/)
  assert.ok(fact.includes('--idempotency-key'))

  assert.equal(box.record(failed).noted, false)
  assert.equal(box.notes().length, 1)

  const reset = box.record({ ran: true, agent: 'claude' })
  assert.equal(reset.action, 'reset')
  assert.equal(reset.noted, true)
  const recovered = box.notes()[1]
  assert.deepEqual(tagsOf(recovered), ['health', 'second-model', 'recovered'])
  assert.match(bodyOf(recovered), /claude ran again/)

  // The streak starts over: two more failures stay below the threshold.
  assert.equal(box.record(failed).count, 1)
  assert.equal(box.record(failed).count, 2)
  assert.equal(box.notes().length, 2)
})

test('a success with no recorded fact resets silently', (t) => {
  const box = sandbox(t)
  box.record(failed)
  assert.deepEqual(box.record({ ran: true, agent: 'claude' }), {
    action: 'reset',
    noted: false,
    agent: 'claude',
    count: 0,
  })
  assert.equal(box.record(failed).count, 1)
  assert.deepEqual(box.notes(), [])
})

test('configured-off and BOSS_BS_REVIEW=0 runs neither advance nor reset the streak', (t) => {
  const box = sandbox(t)
  box.record(failed)
  box.record(failed)
  assert.equal(
    box.record({ ran: true, agent: 'claude' }, { BOSS_BS_REVIEW: '0' }).action,
    'ignored',
  )
  assert.equal(box.record(failed, { BOSS_BS_REVIEW: '0' }).action, 'ignored')
  fs.writeFileSync(
    path.join(box.cwd, '.boss-skills.json'),
    JSON.stringify({ review: { secondModel: false } }),
  )
  assert.equal(box.record({ ran: true, agent: 'claude' }).reason, 'second model configured off')
  assert.equal(box.record(failed).reason, 'second model configured off')
  fs.rmSync(path.join(box.cwd, '.boss-skills.json'))
  // Still at two: the next failure is the third and records the fact.
  assert.equal(box.record(failed).count, 3)
  assert.equal(box.notes().length, 1)
})

test('BOSS_NOTES_SUPPRESSED=1 records nothing', (t) => {
  const box = sandbox(t)
  for (let i = 0; i < 4; i += 1) box.record(failed, { BOSS_NOTES_SUPPRESSED: '1' })
  box.record({ ran: true, agent: 'claude' }, { BOSS_NOTES_SUPPRESSED: '1' })
  assert.deepEqual(box.notes(), [])
})

test('concurrent records on one host lose no increment and record the fact once', async (t) => {
  const box = sandbox(t)
  box.record(failed)
  const pair = await Promise.all([box.recordAsync(failed), box.recordAsync(failed)])
  assert.deepEqual(pair.map((r) => r.count).sort(), [2, 3])
  const more = await Promise.all(Array.from({ length: 5 }, () => box.recordAsync(failed)))
  assert.deepEqual(
    more.map((r) => r.count).sort((a, b) => a - b),
    [4, 5, 6, 7, 8],
  )
  assert.equal(box.notes().length, 1)
})

test('streaks are per agent, and transient or unattributed skips leave them alone', (t) => {
  const box = sandbox(t)
  box.record(failed)
  box.record(failed)
  // A Claude session's codex second model running fine does not reset the claude streak.
  assert.equal(box.record({ ran: true, agent: 'codex' }).agent, 'codex')
  for (const reason of ['soft budget spent', 'timed out', 'not recorded', 'not_authed: no prefix'])
    assert.equal(box.record({ ran: false, reason }).action, 'ignored', reason)
  assert.equal(
    box.record({ ran: false, reason: 'codex-review: not_installed: install codex' }).count,
    1,
  )
  assert.equal(box.record(failed).count, 3)
  assert.equal(box.notes().length, 1)
  assert.match(bodyOf(box.notes()[0]), /\bclaude not_authed\b/)
})

test('antigravity probe failures start an antigravity streak and an antigravity run resets it', (t) => {
  const box = sandbox(t)
  const agyNotAuthed = {
    ran: false,
    reason:
      'antigravity-review: not_authed: the Antigravity CLI login is missing or expired — run `agy` and sign in on this host, then re-run the review',
  }
  const agyError = {
    ran: false,
    reason: 'antigravity-review: error: the readiness check timed out after 60s',
  }
  const first = box.record(agyNotAuthed)
  assert.equal(first.action, 'failed')
  assert.equal(first.agent, 'antigravity')
  assert.equal(first.count, 1)
  const second = box.record(agyError)
  assert.equal(second.action, 'failed')
  assert.equal(second.agent, 'antigravity')
  assert.equal(second.count, 2)
  const third = box.record(agyNotAuthed)
  assert.equal(third.count, 3)
  assert.equal(third.noted, true)
  assert.match(bodyOf(box.notes()[0]), /\bantigravity not_authed\b/)

  const reset = box.record({ ran: true, agent: 'antigravity' })
  assert.equal(reset.action, 'reset')
  assert.equal(reset.agent, 'antigravity')
  assert.equal(reset.count, 0)
  assert.equal(reset.noted, true)
  assert.match(bodyOf(box.notes()[1]), /\bantigravity ran again\b/)
})

test('a failed note write is never fatal and is retried on the next failure', (t) => {
  const box = sandbox(t)
  for (let i = 0; i < 2; i += 1) box.record(failed)
  const broken = box.record(failed, { BOSS_BIN: '/nonexistent/boss', PATH: '' })
  assert.equal(broken.count, 3)
  assert.equal(broken.noted, false)
  assert.ok(broken.noteError)
  assert.equal(box.record(failed).noted, true)
  assert.equal(box.notes().length, 1)
})

test('unreadable verdicts and bad arguments never throw', (t) => {
  const box = sandbox(t)
  const res = spawnSync(process.execPath, [SCRIPT, 'record', path.join(box.cwd, 'missing.json')], {
    encoding: 'utf8',
    cwd: box.cwd,
  })
  assert.equal(res.status, 0)
  assert.equal(JSON.parse(res.stdout).action, 'error')
  for (const argv of [
    [],
    ['record'],
    ['bogus', 'x'],
    ['record', 'a', 'b'],
    ['record', '--x', 'a'],
  ]) {
    const bad = spawnSync(process.execPath, [SCRIPT, ...argv], { encoding: 'utf8', cwd: box.cwd })
    assert.equal(bad.status, 2, argv.join(' '))
    assert.match(bad.stderr, /usage:/)
  }
})

test('AGENTS re-exports SECOND_MODEL_AGENTS from second-model-order', () => {
  assert.equal(AGENTS, SECOND_MODEL_AGENTS)
})

test('a verdict running antigravity after skipping codex resets antigravity and extends codex', (t) => {
  const box = sandbox(t)
  const agyFail = {
    ran: false,
    reason: 'antigravity-review: not_authed: sign in to agy',
  }
  const codexSkipReason = 'codex-review: not_installed: install codex'
  const codexFail = { ran: false, reason: codexSkipReason }

  for (let i = 0; i < STREAK_THRESHOLD; i += 1) box.record(agyFail)
  for (let i = 0; i < STREAK_THRESHOLD - 1; i += 1) box.record(codexFail)
  assert.equal(box.notes().length, 1)
  assert.match(bodyOf(box.notes()[0]), /\bantigravity not_authed\b/)

  const combined = box.record({
    ran: true,
    agent: 'antigravity',
    skipped: [{ agent: 'codex', reason: codexSkipReason }],
    reason: `skipped codex (${codexSkipReason})`,
  })
  assert.equal(combined.action, 'reset')
  assert.equal(combined.agent, 'antigravity')
  assert.equal(combined.count, 0)
  assert.equal(combined.noted, true)
  assert.deepEqual(combined.actions, [
    { action: 'failed', agent: 'codex', count: 3, noted: true },
    { action: 'reset', agent: 'antigravity', count: 0, noted: true },
  ])

  const allNotes = box.notes()
  assert.equal(allNotes.length, 3)
  assert.deepEqual(tagsOf(allNotes[1]), ['health', 'second-model'])
  assert.match(bodyOf(allNotes[1]), /\bcodex not_installed\b/)
  assert.deepEqual(tagsOf(allNotes[2]), ['health', 'second-model', 'recovered'])
  assert.match(bodyOf(allNotes[2]), /\bantigravity ran again\b/)

  const codexFourth = box.record(codexFail)
  assert.equal(codexFourth.count, 4)
  assert.equal(codexFourth.noted, false)
  assert.equal(box.record(agyFail).count, 1)
  assert.equal(box.notes().length, 3)
})

test('per-agent lastKey deduplication ignores replaying the same base/head verdict', () => {
  const now = new Date('2026-01-01T00:00:00Z')
  const head = 'b'.repeat(40)
  const v = {
    version: 1,
    status: 'pass',
    base: BASE,
    head,
    findings: [],
    secondModel: {
      ran: true,
      agent: 'antigravity',
      skipped: [{ agent: 'codex', reason: 'codex-review: not_installed: install codex' }],
      reason: 'skipped codex (codex-review: not_installed: install codex)',
    },
  }
  const first = applyVerdict({}, v, { host: 'h1', now })
  assert.equal(first.state.agents.codex.count, 1)
  assert.equal(first.state.agents.antigravity.count, 0)
  assert.deepEqual(
    first.actions.map((a) => ({ agent: a.agent, action: a.action })),
    [
      { agent: 'codex', action: 'failed' },
      { agent: 'antigravity', action: 'reset' },
    ],
  )

  const replay = applyVerdict(first.state, v, { host: 'h1', now })
  assert.equal(replay.action, 'duplicate')
  assert.equal(replay.state.agents.codex.count, 1)
  assert.deepEqual(
    replay.actions.map((a) => ({ agent: a.agent, action: a.action })),
    [
      { agent: 'codex', action: 'duplicate' },
      { agent: 'antigravity', action: 'duplicate' },
    ],
  )
  assert.deepEqual(replay.notes, [])
})

test('all-skipped verdicts extend every skipped agent and track emitted independently on partial note failure', (t) => {
  const box = sandbox(t)
  const codexReason = 'codex-review: not_installed: install codex'
  const allSkipped = {
    ran: false,
    skipped: [
      { agent: 'codex', reason: codexReason },
      { agent: 'claude', reason: NOT_AUTHED },
    ],
    reason: `no second-model candidate ready: skipped codex (${codexReason}); skipped claude (${NOT_AUTHED})`,
  }
  assert.equal(box.record(allSkipped).noted, false)
  assert.equal(box.record(allSkipped).noted, false)
  assert.equal(box.notes().length, 0)

  const third = box.record(allSkipped)
  assert.equal(third.action, 'failed')
  assert.equal(third.noted, true)
  assert.deepEqual(third.actions, [
    { action: 'failed', agent: 'codex', count: 3, noted: true },
    { action: 'failed', agent: 'claude', count: 3, noted: true },
  ])
  assert.equal(box.notes().length, 2)
  assert.match(bodyOf(box.notes()[0]), /\bcodex not_installed\b/)
  assert.match(bodyOf(box.notes()[1]), /\bclaude not_authed\b/)

  const dir = tempDir('second-model-partial-', t)
  const stateDir = path.join(dir, 'state')
  const cwd = path.join(dir, 'repo')
  fs.mkdirSync(cwd)
  const env = { BOSS_SECOND_MODEL_HEALTH_DIR: stateDir }
  const writeVerdict = (i) => {
    const file = path.join(dir, `v-${i}.json`)
    fs.writeFileSync(
      file,
      JSON.stringify({
        version: 1,
        status: 'pass',
        base: BASE,
        head: i.toString(16).padStart(40, '0'),
        findings: [],
        secondModel: allSkipped,
      }),
    )
    return file
  }
  const seenNotes = []
  let failClaude = true
  const addNote = (note) => {
    if (failClaude && note.body.includes('claude')) throw new Error('notes store down')
    seenNotes.push(note.body)
  }
  recordVerdictFile(writeVerdict(1), { env, cwd, host: 'h1', addNote })
  recordVerdictFile(writeVerdict(2), { env, cwd, host: 'h1', addNote })
  const partial = recordVerdictFile(writeVerdict(3), { env, cwd, host: 'h1', addNote })
  assert.equal(partial.noted, true)
  assert.match(partial.noteError, /notes store down/)
  assert.equal(seenNotes.length, 1)
  assert.match(seenNotes[0], /\bcodex not_installed\b/)

  failClaude = false
  const retry = recordVerdictFile(writeVerdict(4), { env, cwd, host: 'h1', addNote })
  assert.equal(retry.noted, true)
  assert.equal(seenNotes.length, 2)
  assert.match(seenNotes[1], /\bclaude not_authed\b/)
})

test('picked candidate failing during run after skips updates both agents without double-counting', () => {
  const now = new Date('2026-01-01T00:00:00Z')
  const v = {
    version: 1,
    status: 'pass',
    base: BASE,
    head: 'c'.repeat(40),
    findings: [],
    secondModel: {
      ran: false,
      agent: 'antigravity',
      skipped: [
        { agent: 'codex', reason: 'codex-review: not_installed: install codex' },
        { agent: 'codex', reason: 'codex-review: not_installed: duplicate entry' },
      ],
      reason: 'antigravity-review: error: CLI exited 1',
    },
  }
  const res = applyVerdict({}, v, { host: 'h1', now })
  assert.equal(res.state.agents.codex.count, 1)
  assert.equal(res.state.agents.antigravity.count, 1)
  assert.equal(res.state.agents.antigravity.classification, 'error')
  assert.equal(res.actions.length, 2)
})

test('legacy verdict without skipped takes the unchanged single-agent path', () => {
  const now = new Date('2026-01-01T00:00:00Z')
  const v = {
    version: 1,
    status: 'pass',
    base: BASE,
    head: 'd'.repeat(40),
    findings: [],
    secondModel: { ran: false, reason: NOT_AUTHED },
  }
  const res = applyVerdict({}, v, { host: 'h1', now })
  assert.deepEqual(Object.keys(res).sort(), ['action', 'agent', 'count', 'note', 'state'])
  assert.equal(res.action, 'failed')
  assert.equal(res.agent, 'claude')
  assert.equal(res.count, 1)
  assert.equal(res.note, null)
})
