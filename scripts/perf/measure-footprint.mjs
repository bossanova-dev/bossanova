// Memory and CPU of bossd, its plugins and the TUI at a number of sessions, and what one session
// list costs. Each count gets its own stack with the plugins a default install loads.
//
// The memory figure is the one that does not count shared pages twice: phys_footprint on macOS
// (what Activity Monitor shows), PSS on Linux. RSS is recorded beside it for comparison. The
// agents in the panes are stubs and are never counted: a real agent's memory is not measured here.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import { performance } from 'node:perf_hooks'
import { setTimeout as sleep } from 'node:timers/promises'

import { MEASURED_PLUGINS } from './measure-build.mjs'
import {
  descendants,
  parseFootprint,
  parseProcStat,
  parseSmapsRollup,
  summarize,
  table,
} from './measure-stats.mjs'
import { measureRepo, livePane, scenarioDocument } from './measure-world.mjs'
import { psRows, waitFor } from './perf-stack.mjs'

const STUB = 'bossd-plugin-stub-runner'
const TUI_SESSION = 'measure-tui'
// The agent CLIs a released plugin might go looking for, faked so the run never starts a real one.
// Each answers at most its login check, so the TUI does not stop on a logged-out warning.
const AGENT_CLIS = {
  claude: `'auth status') echo '{"loggedIn": true}' ;;`,
  codex: `'login status') echo 'Logged in using ChatGPT' ;;`,
  agy: '',
  grok: `'models') echo 'You are logged in with grok.com.' ;;`,
}

// One session in four has a pull request the daemon polls; the rest are still being worked on.
export function footprintSessions(count) {
  return Array.from({ length: count }, (_, i) => {
    const session = {
      key: `s${String(i + 1).padStart(3, '0')}`,
      state: 'IMPLEMENTING_PLAN',
      chats: [{ key: 'build', role: 'build', title: 'build chat' }],
    }
    if (i % 4 === 3) {
      session.state = 'READY_FOR_REVIEW'
      session.pr = {
        number: i + 1,
        state: 'OPEN',
        checks: 'PASSED',
        mergeable: true,
        headSha: 'branch-head',
      }
    }
    return session
  })
}

/** Of `count` chats, one in ten is working and one in ten is asking; the rest sit idle. */
export function paneKind(index) {
  if (index % 10 === 0) return 'working'
  if (index % 10 === 1) return 'question'
  return 'idle'
}

/** Give the stack what a released install has next to bossd, and restart it to load them. */
async function installPlugins(stack) {
  const { binDir, home } = stack.state
  for (const name of MEASURED_PLUGINS) {
    const file = `bossd-plugin-${name}`
    fs.copyFileSync(path.join(stack.checkout, 'bin', file), path.join(binDir, file))
    fs.chmodSync(path.join(binDir, file), 0o700)
  }
  const fakes = path.join(home, 'bin')
  fs.mkdirSync(fakes, { recursive: true })
  const log = path.join(home, 'agent-cli-calls.log')
  for (const [name, answer] of Object.entries(AGENT_CLIS)) {
    const script = `#!/bin/sh\necho "${name} $*" >> '${log}'\ncase "$*" in\n${answer}\n*) exit 1 ;;\nesac\n`
    // `gh` in the same dir is a link the stack made; never write through one.
    fs.writeFileSync(path.join(fakes, name), script, { mode: 0o700, flag: 'wx' })
  }
  await stack.stopDaemon('SIGTERM')
  await stack.startDaemon()
  return log
}

/** The measured plugins running under `daemon`; throws unless every one of them is. */
export function loadedPlugins(rows, daemon) {
  const running = new Set(
    descendants(rows, daemon).map((row) => path.basename(row.command.split(' ')[0])),
  )
  const absent = MEASURED_PLUGINS.filter((name) => !running.has(`bossd-plugin-${name}`))
  if (absent.length > 0) throw new Error(`plugins not loaded: ${absent.join(', ')}`)
  return [...MEASURED_PLUGINS]
}

function statTicks(pid) {
  return parseProcStat(fs.readFileSync(`/proc/${pid}/stat`, 'utf8'))
}

function footprintOf(pids, scratch) {
  const file = path.join(scratch, 'footprint.json')
  execFileSync('footprint', ['--json', file, ...pids.flatMap((pid) => ['-p', String(pid)])], {
    stdio: 'ignore',
  })
  const parsed = parseFootprint(JSON.parse(fs.readFileSync(file, 'utf8')))
  fs.rmSync(file, { force: true })
  return parsed
}

/** The processes a sample covers, by name: the daemon, each of its plugins, the TUI, tmux. */
function processSet(stack, rows) {
  const byPid = new Map(rows.map((row) => [row.pid, row]))
  const daemon = stack.daemonPid()
  const set = { bossd: daemon }
  for (const row of descendants(rows, daemon)) {
    const name = path.basename(row.command.split(' ')[0])
    if (name.startsWith('bossd-plugin-')) set[name] = row.pid
  }
  const tui = stack.tuiPid()
  if (tui && byPid.has(tui)) set.boss = tui
  const tmux = Number(stack.tmux(['display-message', '-p', '#{pid}']).trim())
  if (tmux) set.tmux = tmux
  return set
}

const COUNTED = (name) => name !== 'tmux' && name !== STUB

function readSample(stack, scratch) {
  const rows = psRows()
  const byPid = new Map(rows.map((row) => [row.pid, row]))
  const set = processSet(stack, rows)
  const processes = {}
  const counted = Object.entries(set).filter(([name]) => COUNTED(name))
  let totalBytes = 0
  if (process.platform === 'darwin') {
    const together = footprintOf(
      counted.map(([, pid]) => pid),
      scratch,
    )
    totalBytes = together.totalBytes
    const apart = footprintOf(
      Object.entries(set)
        .filter(([name]) => !COUNTED(name))
        .map(([, pid]) => pid),
      scratch,
    )
    const perPid = { ...together.perPid, ...apart.perPid }
    for (const [name, pid] of Object.entries(set)) {
      processes[name] = {
        memoryBytes: perPid[pid],
        rssBytes: byPid.get(pid).rssBytes,
        cpuSeconds: byPid.get(pid).cpuSeconds,
      }
    }
  } else {
    const hertz = Number(execFileSync('getconf', ['CLK_TCK'], { encoding: 'utf8' }))
    for (const [name, pid] of Object.entries(set)) {
      const memory = parseSmapsRollup(fs.readFileSync(`/proc/${pid}/smaps_rollup`, 'utf8'))
      const ticks = statTicks(pid)
      processes[name] = {
        memoryBytes: memory.pssBytes,
        rssBytes: memory.rssBytes,
        cpuSeconds: ticks.ownTicks / hertz,
        childCpuSeconds: ticks.childTicks / hertz,
      }
    }
    totalBytes = counted.reduce((sum, [name]) => sum + processes[name].memoryBytes, 0)
  }
  return {
    at: performance.now(),
    processes,
    totalBytes,
    totalRssBytes: counted.reduce((sum, [name]) => sum + processes[name].rssBytes, 0),
    otherChildren: descendants(rows, set.bossd).length - (Object.keys(set).length - 1),
  }
}

// CPU is the growth of a process's cumulative time between samples, as a percentage of one core.
function percents(samples, read) {
  const values = []
  for (let i = 1; i < samples.length; i += 1) {
    const before = read(samples[i - 1])
    const after = read(samples[i])
    if (before === undefined || after === undefined) continue
    values.push(((after - before) * 100 * 1000) / (samples[i].at - samples[i - 1].at))
  }
  return values
}

export function reduceSamples(samples) {
  const names = [...new Set(samples.flatMap((sample) => Object.keys(sample.processes)))]
  const processes = {}
  for (const name of names) {
    const read = (field) => (sample) => sample.processes[name]?.[field]
    const childCpu = percents(samples, read('childCpuSeconds'))
    processes[name] = {
      counted: COUNTED(name),
      memoryBytes: summarize(samples.map(read('memoryBytes'))),
      rssBytes: summarize(samples.map(read('rssBytes'))),
      cpuPercent: summarize(percents(samples, read('cpuSeconds'))),
      ...(childCpu.length && { childCpuPercent: summarize(childCpu) }),
    }
  }
  const totalCpu = (sample) =>
    Object.entries(sample.processes)
      .filter(([name]) => COUNTED(name))
      .reduce((sum, [, entry]) => sum + entry.cpuSeconds, 0)
  return {
    samples: samples.length,
    processes,
    total: {
      memoryBytes: summarize(samples.map((sample) => sample.totalBytes)),
      rssBytes: summarize(samples.map((sample) => sample.totalRssBytes)),
      cpuPercent: summarize(percents(samples, totalCpu)),
    },
    loadAverage: os.loadavg(),
  }
}

async function window(stack, scratch, { windowSeconds, intervalSeconds }) {
  const samples = [readSample(stack, scratch)]
  const end = performance.now() + windowSeconds * 1000
  while (performance.now() < end) {
    await sleep(intervalSeconds * 1000)
    samples.push(readSample(stack, scratch))
  }
  return reduceSamples(samples)
}

async function listCost(stack, times) {
  const samples = []
  for (let i = 0; i < times; i += 1) samples.push(await stack.timedProtoCall('ListSessions'))
  return {
    ms: summarize(samples.map((sample) => sample.ms)),
    bytes: summarize(samples.map((sample) => sample.bytes)),
  }
}

const screen = (stack) => stack.tmux(['capture-pane', '-p', '-t', `=${TUI_SESSION}:`])

function launchTui(stack) {
  const environment = Object.entries(stack.env).map(([key, value]) => `${key}=${value}`)
  stack.tmux([
    'new-session',
    ...['-d', '-s', TUI_SESSION, '-x', '200', '-y', '50', '-c', stack.state.stateDir],
    'env',
    '-i',
    ...environment,
    'TERM=xterm-256color',
    path.join(stack.checkout, 'bin', 'boss'),
  ])
}

/** Start the released TUI on the run's tmux server and time it to its first drawn list. */
async function startTui(stack, marker) {
  const started = performance.now()
  launchTui(stack)
  await waitFor('the TUI to draw its list', () => marker.test(screen(stack)), {
    timeoutMs: 120_000,
    everyMs: 10,
  }).catch((err) => {
    throw new Error(`${err.message}; the screen reads:\n${screen(stack)}`)
  })
  return performance.now() - started
}

// A first launch with agent plugins loaded asks which to use. Answer it once, with the
// defaults, so the timed launches are the ones a set-up install gets.
async function firstLaunch(stack, marker) {
  launchTui(stack)
  await waitFor(
    'the TUI to finish setting up',
    async () => {
      const shown = screen(stack)
      if (marker.test(shown)) return true
      if (/\[enter\]|press enter/i.test(shown)) {
        stack.tmux(['send-keys', '-t', `=${TUI_SESSION}:`, 'Enter'])
        await sleep(1000)
      }
      return false
    },
    { timeoutMs: 120_000, everyMs: 200 },
  ).catch((err) => {
    throw new Error(`${err.message}; the screen reads:\n${screen(stack)}`)
  })
  stopTui(stack)
}

function stopTui(stack) {
  stack.tmux(['kill-session', '-t', `=${TUI_SESSION}`])
}

function pprof(stack, file, route) {
  return new Promise((resolve, reject) => {
    http
      .get({ socketPath: stack.state.sockets.bossd, path: `/debug/pprof/${route}` }, (response) => {
        const chunks = []
        response.on('error', reject)
        response.on('data', (chunk) => chunks.push(chunk))
        response.on('end', () => {
          if (response.statusCode !== 200) {
            reject(new Error(`pprof ${route}: HTTP ${response.statusCode}`))
            return
          }
          fs.writeFileSync(file, Buffer.concat(chunks))
          resolve(path.basename(file))
        })
      })
      .on('error', reject)
  })
}

async function profiles(stack, options, name) {
  const file = (suffix) => path.join(options.out, `pprof-${process.platform}-${name}.${suffix}`)
  return [
    await pprof(stack, file('heap'), 'heap?gc=1'),
    await pprof(stack, file('goroutine.txt'), 'goroutine?debug=1'),
    await pprof(stack, file('cpu'), `profile?seconds=${options.profileSeconds}`),
  ]
}

// The list marks its rows by title, and says so when it has none.
const drawn = (count) => (count === 0 ? /no active sessions/i : /s\d{3} session/)

async function wakeChats(stack, sessions, ids) {
  for (const [index, spec] of sessions.entries()) {
    const { session } = await stack.rpc('GetSession', { id: ids[spec.key] })
    await livePane(
      stack,
      {
        sessionId: session.id,
        worktreePath: session.worktreePath,
        agentSessionId: `${session.id}-build`,
        title: 'build chat',
        role: 'build',
      },
      paneKind(index),
    )
  }
}

export async function footprintAt(stack, count, options, log) {
  const scratch = stack.state.stateDir
  const sessions = footprintSessions(count)
  let ids = {}
  if (count > 0) {
    const applied = await stack.apply(scenarioDocument(`footprint-${count}`, sessions))
    ids = applied.keys.sessions
    log(`${count} sessions seeded`)
  }
  const cliLog = await installPlugins(stack)
  // Read from the processes: the daemon also lists the plugins it left off.
  const plugins = await waitFor('every plugin to run', () =>
    loadedPlugins(psRows(), stack.daemonPid()),
  )
  if (count === 0) await measureRepo(stack).catch(() => null)
  const result = {
    sessions: count,
    plugins,
    loadAverage: os.loadavg(),
  }
  const settle = () => sleep(options.settleSeconds * 1000)

  if (count > 0) {
    log(`${count}: sessions stopped, settling`)
    await settle()
    result.stopped = await window(stack, scratch, options)
    await wakeChats(stack, sessions, ids)
    result.livePanes = Object.keys(stack.panes()).length
    log(`${count}: ${result.livePanes} chats live, settling`)
  }
  await settle()
  result.idle = await window(stack, scratch, options)
  result.list = await listCost(stack, options.latencySamples)
  log(`${count}: idle measured`)

  await firstLaunch(stack, drawn(count))
  // A login check missing from the fakes' log means a real agent CLI answered it.
  const faked = readLines(cliLog)
  const missed = ['claude auth status', 'codex login status', 'grok models'].filter(
    (call) => !faked.includes(call),
  )
  if (missed.length > 0) throw new Error(`no fake CLI answered: ${missed.join(', ')}`)
  const firstDraw = []
  for (let i = 0; i < 5; i += 1) {
    firstDraw.push(await startTui(stack, drawn(count)))
    stopTui(stack)
  }
  result.tuiFirstDrawMs = summarize(firstDraw)
  await startTui(stack, drawn(count))
  await settle()
  result.tui = await window(stack, scratch, options)
  result.listWhileTui = await listCost(stack, options.latencySamples)
  log(`${count}: TUI measured`)
  result.profiles = await profiles(stack, options, `${count}`)
  stopTui(stack)
  result.agentCliCalls = callCounts(readLines(cliLog))
  return result
}

function readLines(file) {
  return fs.existsSync(file) ? fs.readFileSync(file, 'utf8').split('\n').filter(Boolean) : []
}

function callCounts(lines) {
  const counts = {}
  for (const line of lines) counts[line] = (counts[line] ?? 0) + 1
  return counts
}

const megabytes = (bytes) => (bytes === null ? null : (bytes / 1024 ** 2).toFixed(1))
const rounded = (value) => (value === null || value === undefined ? null : value.toFixed(1))

/** Median and highest of each counted process and their total, per count and condition. */
export function footprintTable(results) {
  const rows = []
  for (const result of results) {
    for (const condition of ['stopped', 'idle', 'tui']) {
      const measured = result[condition]
      if (!measured) continue
      for (const [name, entry] of [
        ...Object.entries(measured.processes),
        ['TOTAL (without tmux, stub)', measured.total],
      ]) {
        rows.push([
          result.sessions,
          condition,
          name,
          megabytes(entry.memoryBytes.median),
          megabytes(entry.memoryBytes.max),
          megabytes(entry.rssBytes.median),
          rounded(entry.cpuPercent.median),
          rounded(entry.cpuPercent.max),
        ])
      }
    }
  }
  return table(
    ['sessions', 'state', 'process', 'MiB', 'MiB max', 'RSS MiB', 'CPU %', 'CPU % max'],
    rows,
  )
}
