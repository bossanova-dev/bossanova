import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'

import {
  expectedDaemon,
  KillRefused,
  killRefusal,
  orphanRefusal,
  readProcessFacts,
  signalRecorded,
} from './kill-guard.mjs'

const EXPECTED = Object.freeze({
  pid: 4242,
  startTime: 'Sat Dec 26 07:00:00 2026',
  executable: '/st/run/bin/bossd',
  home: '/st/run/home',
  ppid: 4000,
})
const FACTS = Object.freeze({
  startTime: EXPECTED.startTime,
  executable: EXPECTED.executable,
  home: EXPECTED.home,
  ppid: EXPECTED.ppid,
})

function refusedKill(expected, facts) {
  const signals = []
  assert.throws(
    () =>
      signalRecorded(expected, 'SIGKILL', {
        readFacts: () => facts,
        kill: (pid, signal) => signals.push([pid, signal]),
      }),
    KillRefused,
  )
  assert.deepEqual(signals, [])
}

test('a daemon matching every recorded fact is signalled by pid', () => {
  const signals = []
  signalRecorded(EXPECTED, 'SIGKILL', {
    readFacts: () => FACTS,
    kill: (pid, signal) => signals.push([pid, signal]),
  })
  assert.deepEqual(signals, [[4242, 'SIGKILL']])
})

test("another bossd is refused: the operator's executable, HOME or parent, or a reused pid", () => {
  for (const wrong of [
    { executable: '/Users/someone/Library/Application Support/bossanova/bin/bossd' },
    { home: '/Users/someone' },
    { ppid: 1 },
    { startTime: 'Sat Dec 26 08:00:00 2026' },
  ]) {
    refusedKill(EXPECTED, { ...FACTS, ...wrong })
  }
})

test('an unreadable fact, a missing record and an unrecorded pid are refused', () => {
  for (const name of Object.keys(FACTS)) {
    refusedKill(EXPECTED, { ...FACTS, [name]: null })
    refusedKill({ ...EXPECTED, [name]: null }, { ...FACTS, [name]: null })
  }
  refusedKill(null, FACTS)
  refusedKill({ ...EXPECTED, pid: 1 }, FACTS)
  assert.match(
    killRefusal({ pid: 4243, facts: FACTS, expected: EXPECTED }),
    /never recorded pid 4243/,
  )
  assert.match(
    killRefusal({ pid: process.pid, facts: FACTS, expected: { ...EXPECTED, pid: process.pid } }),
    /not signallable/,
  )
})

test("a left-behind child is signalled only when it is the run's own and its daemon is gone", () => {
  const record = { pid: 5151, startTime: EXPECTED.startTime }
  const facts = { ...FACTS, executable: '/st/run/bin/bossd-plugin-stub-runner', ppid: 1 }
  const ask = (over) =>
    orphanRefusal({
      record,
      facts,
      binDir: '/st/run/bin',
      home: EXPECTED.home,
      parentAlive: false,
      ...over,
    })
  assert.equal(ask(), null)
  assert.match(ask({ parentAlive: true }), /still running/)
  assert.match(ask({ facts: { ...facts, startTime: 'later' } }), /not the process/)
  assert.match(ask({ facts: { ...facts, executable: '/st/run/bin-other/x' } }), /outside the run/)
  assert.match(ask({ facts: { ...facts, home: '/Users/someone' } }), /HOME is/)
  assert.match(ask({ record: { pid: 1, startTime: EXPECTED.startTime } }), /no recorded pid/)
})

test('a live process the run did not start survives, read through the real OS', async () => {
  const run = fs.mkdtempSync(path.join(os.tmpdir(), 'perf-kill-guard-'))
  // Node, not a system binary: macOS hides a platform binary's environment from `ps -E`.
  const child = spawn(process.execPath, ['-e', 'setTimeout(() => {}, 60_000)'], {
    stdio: 'ignore',
    env: { HOME: run },
  })
  try {
    await new Promise((resolve) => child.once('spawn', resolve))
    const facts = readProcessFacts(child.pid)
    assert.equal(facts.home, run)
    assert.equal(facts.ppid, process.pid)
    assert.equal(facts.executable, fs.realpathSync(process.execPath))
    // The run's record names this pid and everything about it but the executable.
    const state = {
      hostPid: process.pid,
      home: run,
      binaries: { bossd: '/bin/sh' },
      children: [{ role: 'bossd', pid: child.pid, startTime: facts.startTime }],
    }
    assert.throws(() => signalRecorded(expectedDaemon(state), 'SIGKILL'), /executable is/)
    assert.equal(child.exitCode, null)
    assert.equal(child.signalCode, null)
    process.kill(child.pid, 0)
  } finally {
    const exited = new Promise((resolve) => child.once('exit', resolve))
    child.kill()
    await exited
    fs.rmSync(run, { recursive: true, force: true, maxRetries: 5 })
  }
})
