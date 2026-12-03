#!/usr/bin/env node
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'

import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { collect, cronErrorSummary, failingCrons } from './orchestrate-snapshot.mjs'
import { printTable } from './orchestrate-table.mjs'

const NOW = Date.parse('2026-12-02T01:30:00Z')

// The fire error bossd logged 49 times on delta while every codex cron failed at agent start.
const AUTH_FIRE_ERROR =
  'start session 7537b946802ea033: start tmux chat: agent start failed after 1 attempts: first input not confirmed (agent-exited): the agent exited before submitting its first input; diagnosis: input-file=consumed pane tail: Error: account/read failed during TUI bootstrap: account/read failed: workspace routing discovery unauthorized (401) (code -32603)'

// A daemon whose codex build cron has failed every fire, and so has no session at all.
const cronList = [
  {
    id: 'ab4946269cef9e75',
    repo_id: 'r-bs',
    name: 'bs-build',
    enabled: true,
    agent_name: 'codex',
    last_run_outcome: 'fire_failed',
    consecutive_failed_fire_count: 3,
    last_fire_error: AUTH_FIRE_ERROR,
    last_fire_failed_at: '2026-12-02T01:00:00Z',
  },
  // Paused on purpose: its failures are not news.
  {
    id: 'off',
    name: 'fc-build',
    enabled: false,
    consecutive_failed_fire_count: 9,
    last_fire_error: 'boom',
  },
  { id: 'ok', name: 'bs-verify', enabled: true, consecutive_failed_fire_count: 0 },
  // A daemon too old to count failed fires.
  { id: 'old', name: 'hb-plan', enabled: true, last_run_outcome: 'fire_failed' },
]

const fakeBoss = (crons, { cronFails = false } = {}) => `#!/usr/bin/env node
const [cmd] = process.argv.slice(2)
if (cmd === 'cron' && ${cronFails}) { process.stderr.write('unknown flag: --json'); process.exit(1) }
const out = { cron: ${JSON.stringify(crons)}, ls: { sessions: [] }, notes: [] }[cmd]
process.stdout.write(JSON.stringify(out))
`

function writeBoss(t, source) {
  const dir = tempDir('orchestrate-crons-', t)
  const boss = path.join(dir, 'boss')
  fs.writeFileSync(boss, source, { mode: 0o755 })
  return { dir, boss }
}

test('a cron that fails every fire before any session exists is reported for the operator', (t) => {
  const { dir, boss } = writeBoss(t, fakeBoss(cronList))
  const result = collect({ hosts: [], local: true, bossBin: boss, now: NOW, root: dir })
  assert.deepEqual(result.errors, [])
  assert.deepEqual(result.rows, [])
  assert.deepEqual(
    result.cronFailures.map((c) => [c.host, c.cron, c.name, c.failures]),
    [['local', 'ab4946269cef9e75', 'bs-build', 3]],
  )
  const [failing] = result.cronFailures
  assert.match(failing.why, /^cron bs-build failed 3 fire\(s\) in a row/)
  assert.match(failing.why, /workspace routing discovery unauthorized \(401\)/)
  assert.match(failing.why, /agent start failed/)
  assert.match(failing.next, /^boss cron show ab4946269cef9e75 --json/)
})

test('an unreadable cron list is an error, not a healthy factory', (t) => {
  const { dir, boss } = writeBoss(t, fakeBoss(cronList, { cronFails: true }))
  const result = collect({ hosts: [], local: true, bossBin: boss, now: NOW, root: dir })
  assert.deepEqual(result.cronFailures, [])
  assert.equal(result.errors.length, 1)
  assert.match(result.errors[0], /^local: cron jobs: /)
})

test('a remote host’s failing crons come from its one dump and name the host', () => {
  const calls = []
  const dump = (host) => {
    calls.push(host)
    return { sessions: [], residuals: [], crons: cronList, errors: [] }
  }
  const result = collect({
    hosts: ['delta'],
    local: false,
    bossBin: 'boss',
    now: NOW,
    root: '/nonexistent',
    dump,
  })
  assert.deepEqual(calls, ['delta'])
  assert.deepEqual(
    result.cronFailures.map((c) => [c.host, c.name]),
    [['delta', 'bs-build']],
  )
  assert.match(result.cronFailures[0].next, /^boss --host delta cron show ab4946269cef9e75/)
})

test('failing crons lead the printed snapshot and its summary', () => {
  const written = []
  const write = process.stdout.write
  process.stdout.write = (chunk) => written.push(String(chunk)) > 0
  try {
    printTable({ rows: [], errors: [], cronFailures: failingCrons(cronList) })
  } finally {
    process.stdout.write = write
  }
  const text = written.join('')
  assert.match(text, /^failing-cron +local +ab4946269cef9e75 bs-build\n {4}why: cron bs-build/)
  assert.match(text, /summary: failing-cron=1/)
})

test('a long fire error keeps its head and its tail on one line', () => {
  const summary = cronErrorSummary(AUTH_FIRE_ERROR)
  assert.ok(summary.length < AUTH_FIRE_ERROR.length)
  assert.ok(summary.startsWith('start session 7537b946802ea033'))
  assert.ok(summary.endsWith('unauthorized (401) (code -32603)'))
  assert.equal(cronErrorSummary('a\n  b'), 'a b')
})
