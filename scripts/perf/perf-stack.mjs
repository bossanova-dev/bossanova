// One isolated control-boss stack, driven for measurements. Starting, seeding and cleaning up go
// through control-boss itself; this adds only what a measurement needs: killing and restarting
// the run's daemon, reading what it serves, and looking at the run's own tmux server.

import { execFile, execFileSync } from 'node:child_process'
import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'
import { performance } from 'node:perf_hooks'
import { setTimeout as sleep } from 'node:timers/promises'
import { promisify } from 'node:util'

import { stackEnv } from '../../.claude/skills/verify/lib/env.mjs'
import { callHost } from '../../.claude/skills/verify/lib/host.mjs'
import { pidStartTime, readState, stateRoot } from '../../.claude/skills/verify/lib/state.mjs'
import { daemonUnary } from '../../skills-toolbox/verify/verify-daemon-rpc.mjs'
import { expectedDaemon, orphanRefusal, readProcessFacts, signalRecorded } from './kill-guard.mjs'
import { descendants, parsePs } from './measure-stats.mjs'

const execFileAsync = promisify(execFile)

export async function waitFor(what, probe, { timeoutMs = 60_000, everyMs = 50 } = {}) {
  const deadline = performance.now() + timeoutMs
  let last
  for (;;) {
    try {
      const value = await probe()
      if (value) return value
    } catch (err) {
      last = err
    }
    if (performance.now() > deadline) {
      throw new Error(`timed out waiting for ${what}${last ? `: ${last.message}` : ''}`)
    }
    await sleep(everyMs)
  }
}

export function psRows() {
  return parsePs(
    execFileSync('ps', ['-A', '-o', 'pid=,ppid=,rss=,time=,command='], {
      encoding: 'utf8',
      maxBuffer: 64 * 1024 * 1024,
    }),
  )
}

function alive(pid) {
  try {
    process.kill(pid, 0)
    return true
  } catch (err) {
    return err.code === 'EPERM'
  }
}

export async function controlBoss(checkout, args) {
  const bin = path.join(checkout, '.claude/skills/verify/bin/control-boss')
  let stdout
  let failure
  try {
    ;({ stdout } = await execFileAsync(process.execPath, [bin, ...args, '--json'], {
      cwd: checkout,
      maxBuffer: 64 * 1024 * 1024,
    }))
  } catch (err) {
    stdout = err.stdout
    failure = err
  }
  let envelope
  try {
    envelope = JSON.parse(stdout)
  } catch {
    throw new Error(`control-boss ${args.join(' ')}: ${failure?.stderr || failure?.message}`)
  }
  if (!envelope.ok) {
    throw new Error(`control-boss ${args.join(' ')}: ${JSON.stringify(envelope.error)}`)
  }
  return envelope.result
}

export class PerfStack {
  static async up(checkout) {
    const { runId } = await controlBoss(checkout, ['stack', 'up'])
    return new PerfStack(checkout, runId)
  }

  constructor(checkout, runId) {
    this.checkout = checkout
    this.runId = runId
    this.root = stateRoot()
    this.closing = false
    this.closers = []
  }

  /**
   * Stop something the run's cleanup does not know about. An interrupt closes the stack without
   * unwinding the phase, so a `finally` alone would leave it running.
   */
  onClose(stop) {
    this.closers.push(stop)
  }

  get state() {
    return readState(this.runId, { root: this.root })
  }

  get env() {
    return stackEnv(this.state, process.env)
  }

  get tmuxSocket() {
    return path.join(this.state.socketDir, `tmux-${process.getuid()}`, 'default')
  }

  /** tmux on the run's own server only; an absent server reads as empty output. */
  tmux(args) {
    try {
      // The run's env: a server this call starts must not carry the operator's.
      return execFileSync('tmux', ['-S', this.tmuxSocket, ...args], {
        encoding: 'utf8',
        env: this.env,
        stdio: ['ignore', 'pipe', 'pipe'],
        maxBuffer: 64 * 1024 * 1024,
      })
    } catch (err) {
      if (/no server running|error connecting|can't find|no current/.test(String(err.stderr))) {
        return ''
      }
      throw err
    }
  }

  panes() {
    const format = '#{session_name}\t#{pane_pid}\t#{pane_dead}'
    const panes = {}
    for (const line of this.tmux(['list-panes', '-a', '-F', format]).split('\n')) {
      const [name, pid, dead] = line.split('\t')
      if (!name || dead === '1') continue
      const text = this.tmux(['capture-pane', '-p', '-S', '-2000', '-t', `=${name}:`])
      panes[name] = { pid: Number(pid), text }
    }
    return panes
  }

  tuiPid() {
    const format = '#{session_name}\t#{pane_pid}'
    const line = this.tmux(['list-panes', '-a', '-F', format])
      .split('\n')
      .find((entry) => entry.startsWith('measure-tui\t'))
    return line ? Number(line.split('\t')[1]) : null
  }

  rpc(method, message = {}, { timeoutMs = 60_000 } = {}) {
    return daemonUnary(this.state.sockets.bossd, method, message, { timeoutMs })
  }

  /** What a client is told when a call fails: the daemon's own message, or null if it succeeds. */
  errorMessage(method, message) {
    const socketPath = this.state.sockets.bossd
    const token = fs.readFileSync(path.join(path.dirname(socketPath), 'bossd.token'), 'utf8').trim()
    const body = JSON.stringify(message)
    return new Promise((resolve, reject) => {
      const request = http.request(
        {
          socketPath,
          method: 'POST',
          path: `/bossanova.v1.DaemonService/${method}`,
          signal: AbortSignal.timeout(60_000),
          headers: {
            'content-type': 'application/json',
            'connect-protocol-version': '1',
            authorization: `Bearer ${token}`,
          },
        },
        (response) => {
          const chunks = []
          response.on('error', reject)
          response.on('data', (chunk) => chunks.push(chunk))
          response.on('end', () => {
            if (response.statusCode === 200) resolve(null)
            else resolve(JSON.parse(Buffer.concat(chunks).toString('utf8')).message ?? null)
          })
        },
      )
      request.on('error', reject)
      request.end(body)
    })
  }

  /** Consume a server stream (CreateSession) to its end. */
  stream(method, message, { timeoutMs = 120_000 } = {}) {
    const socketPath = this.state.sockets.bossd
    const token = fs.readFileSync(path.join(path.dirname(socketPath), 'bossd.token'), 'utf8').trim()
    const json = Buffer.from(JSON.stringify(message))
    const prefix = Buffer.alloc(5)
    prefix.writeUInt32BE(json.length, 1)
    return new Promise((resolve, reject) => {
      const request = http.request(
        {
          socketPath,
          method: 'POST',
          path: `/bossanova.v1.DaemonService/${method}`,
          signal: AbortSignal.timeout(timeoutMs),
          headers: {
            'content-type': 'application/connect+json',
            'connect-protocol-version': '1',
            authorization: `Bearer ${token}`,
          },
        },
        (response) => {
          const chunks = []
          response.on('error', reject)
          response.on('data', (chunk) => chunks.push(chunk))
          response.on('end', () => {
            const body = Buffer.concat(chunks)
            if (response.statusCode !== 200) {
              reject(new Error(`${method}: HTTP ${response.statusCode} ${body}`))
              return
            }
            const messages = []
            let end = null
            for (let at = 0; at + 5 <= body.length;) {
              const length = body.readUInt32BE(at + 1)
              const parsed = JSON.parse(body.subarray(at + 5, at + 5 + length).toString('utf8'))
              if (body[at] & 2) end = parsed
              else messages.push(parsed)
              at += 5 + length
            }
            if (!end) reject(new Error(`${method}: the stream was cut off`))
            else if (end.error) reject(new Error(`${method}: ${end.error.message}`))
            else resolve(messages)
          })
        },
      )
      request.on('error', reject)
      request.end(Buffer.concat([prefix, json]))
    })
  }

  /** One unary call in the binary encoding the CLI uses: how long it took and how big it was. */
  timedProtoCall(method, body = Buffer.alloc(0)) {
    const socketPath = this.state.sockets.bossd
    const token = fs.readFileSync(path.join(path.dirname(socketPath), 'bossd.token'), 'utf8').trim()
    const started = performance.now()
    return new Promise((resolve, reject) => {
      const request = http.request(
        {
          socketPath,
          method: 'POST',
          path: `/bossanova.v1.DaemonService/${method}`,
          signal: AbortSignal.timeout(60_000),
          headers: {
            'content-type': 'application/proto',
            'connect-protocol-version': '1',
            'content-length': body.length,
            authorization: `Bearer ${token}`,
          },
        },
        (response) => {
          let bytes = 0
          response.on('error', reject)
          response.on('data', (chunk) => {
            bytes += chunk.length
          })
          response.on('end', () => {
            if (response.statusCode !== 200) {
              reject(new Error(`${method}: HTTP ${response.statusCode}`))
            } else resolve({ ms: performance.now() - started, bytes })
          })
        },
      )
      request.on('error', reject)
      request.end(body)
    })
  }

  /** Everything a client can ask about sessions and chats, plus what is in each live pane. */
  async snapshot() {
    const { sessions = [] } = await this.rpc('ListSessions', { includeArchived: true })
    const snap = { sessions: {}, chats: {}, statuses: {}, panes: this.panes() }
    for (const session of sessions) snap.sessions[session.id] = session
    await Promise.all(
      sessions.map(async ({ id }) => {
        const [listed, statuses] = await Promise.all([
          this.rpc('ListChats', { sessionId: id }),
          this.rpc('GetChatStatuses', { sessionId: id }),
        ])
        for (const chat of listed.chats ?? []) snap.chats[chat.agentSessionId] = chat
        for (const status of statuses.statuses ?? []) snap.statuses[status.agentSessionId] = status
      }),
    )
    return snap
  }

  async apply(document) {
    const file = path.join(this.state.stateDir, 'measure-scenario.json')
    fs.writeFileSync(file, JSON.stringify(document))
    return controlBoss(this.checkout, ['scenario', 'apply', file, '--run', this.runId])
  }

  daemonPid() {
    return expectedDaemon(this.state)?.pid ?? null
  }

  /** The daemon's child processes, identified well enough to be checked again later. */
  daemonChildren() {
    const pid = this.daemonPid()
    return descendants(psRows(), pid)
      .filter((row) => row.ppid === pid)
      .map((row) => ({ pid: row.pid, startTime: pidStartTime(row.pid), command: row.command }))
  }

  /** Signal the run's own daemon (the guard refuses any other) and wait until it is gone. */
  async stopDaemon(signal) {
    const pid = signalRecorded(expectedDaemon(this.state), signal)
    await waitFor(`daemon ${pid} to exit`, () => !alive(pid), { timeoutMs: 120_000, everyMs: 5 })
    return pid
  }

  /** Start it the way the stack does; resolves once it answers, with how long that took. */
  async startDaemon() {
    if (this.closing) throw new Error('the stack is closing')
    const { spawnedAt } = await callHost(this.runId, 'stack.start-daemon', {}, { root: this.root })
    const list = await waitFor(
      'the daemon to answer',
      () => this.rpc('ListSessions', { includeArchived: true }, { timeoutMs: 5000 }),
      { everyMs: 10, timeoutMs: 120_000 },
    )
    return { spawnedAt, answerMs: Date.now() - spawnedAt, sessions: list.sessions ?? [] }
  }

  /** Children that outlived their daemon, then stopped by checked pid so they cannot pile up. */
  reapOrphans(children) {
    const { binDir, home } = this.state
    const outlived = []
    for (const record of children) {
      if (!alive(record.pid) || pidStartTime(record.pid) !== record.startTime) continue
      const refusal = orphanRefusal({
        record,
        facts: readProcessFacts(record.pid),
        binDir: fs.realpathSync(binDir),
        home,
        parentAlive: false,
      })
      outlived.push({ command: record.command, stopped: refusal === null, refusal })
      if (refusal === null) process.kill(record.pid, 'SIGKILL')
    }
    return outlived
  }

  async close() {
    this.closing = true
    for (const stop of this.closers.splice(0)) stop()
    const { runs } = await controlBoss(this.checkout, ['cleanup', '--run', this.runId])
    return runs
  }
}
