// The one place a measured daemon is signalled. The operator's own bossd runs on the same machine
// with the same executable name, so a pid is signalled only when the run recorded it and the live
// process behind it still is what was recorded: same start time, the run's own bossd executable,
// the run's own HOME and the parent that started it. An unreadable fact refuses, like a wrong one.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'

import { pidStartTime } from '../../.claude/skills/verify/lib/state.mjs'

const FACTS = ['startTime', 'executable', 'home', 'ppid']

export class KillRefused extends Error {
  constructor(reason) {
    super(`refusing to signal: ${reason}`)
    this.name = 'KillRefused'
  }
}

/** Why `pid` must not be signalled, or null when every fact matches what the run recorded. */
export function killRefusal({ pid, facts, expected, self = process.pid }) {
  if (!Number.isInteger(pid) || pid <= 1 || pid === self) return `pid ${pid} is not signallable`
  if (!expected || expected.pid !== pid) return `the run never recorded pid ${pid}`
  for (const name of FACTS) {
    const want = expected[name]
    const have = facts?.[name]
    if (want === null || want === undefined || want === '') return `no recorded ${name}`
    if (have === null || have === undefined || have === '') return `pid ${pid}: ${name} unreadable`
    if (have !== want) return `pid ${pid}: ${name} is ${have}, the run recorded ${want}`
  }
  return null
}

function orNull(read) {
  try {
    return read() ?? null
  } catch {
    return null
  }
}

/** What the OS says about a live pid; a fact it cannot read is null. */
export function readProcessFacts(pid, { platform = process.platform, exec = execFileSync } = {}) {
  const run = (command, args) =>
    exec(command, args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] })
  const executable = orNull(() => {
    if (platform === 'linux') return fs.realpathSync(`/proc/${pid}/exe`)
    const names = run('lsof', ['-a', '-p', String(pid), '-d', 'txt', '-Fn'])
    const first = names.split('\n').find((line) => line.startsWith('n'))
    return first ? fs.realpathSync(first.slice(1)) : null
  })
  const home = orNull(() => {
    if (platform === 'linux') {
      return fs
        .readFileSync(`/proc/${pid}/environ`, 'utf8')
        .split('\0')
        .find((entry) => entry.startsWith('HOME='))
        ?.slice('HOME='.length)
    }
    // `ps -E` appends the environment to the command; the run's HOME holds no spaces.
    return run('ps', ['-wwE', '-o', 'command=', '-p', String(pid)]).match(/(?:^|\s)HOME=(\S+)/)?.[1]
  })
  const ppid = orNull(() => Number(run('ps', ['-o', 'ppid=', '-p', String(pid)]).trim()) || null)
  return { startTime: orNull(() => pidStartTime(pid)), executable, home, ppid }
}

/** What a daemon the run's supervisor started must look like before it may be signalled. */
export function expectedDaemon(state, { parentPid = state.hostPid } = {}) {
  const record = (state.children ?? []).findLast((child) => child.role === 'bossd')
  if (!record) return null
  return {
    pid: record.pid,
    startTime: record.startTime,
    executable: orNull(() => fs.realpathSync(state.binaries.bossd)),
    home: state.home,
    ppid: parentPid,
  }
}

/**
 * Why a child the daemon left behind must not be signalled. `record` was taken while it was the
 * daemon's child; its parent has since died, so the run's own bin dir and HOME identify it.
 */
export function orphanRefusal({ record, facts, binDir, home, parentAlive }) {
  if (!Number.isInteger(record?.pid) || record.pid <= 1) return 'no recorded pid'
  if (parentAlive) return `pid ${record.pid}: its daemon is still running`
  if (!record.startTime || facts?.startTime !== record.startTime) {
    return `pid ${record.pid}: not the process the run recorded`
  }
  if (!facts.executable?.startsWith(`${binDir}${path.sep}`)) {
    return `pid ${record.pid}: executable is ${facts.executable}, outside the run`
  }
  if (!home || facts.home !== home) return `pid ${record.pid}: HOME is ${facts.home}`
  return null
}

/** Signal the recorded daemon, or throw KillRefused without signalling anything. */
export function signalRecorded(
  expected,
  signal,
  { readFacts = readProcessFacts, kill = (pid, name) => process.kill(pid, name) } = {},
) {
  if (!expected) throw new KillRefused('the run has no recorded daemon')
  const refusal = killRefusal({ pid: expected.pid, facts: readFacts(expected.pid), expected })
  if (refusal) throw new KillRefused(refusal)
  kill(expected.pid, signal)
  return expected.pid
}
