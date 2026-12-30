// The same crash under the supervisor a Linux install gets: bossd in a systemd user unit with the
// properties `boss daemon install` writes. By default systemd stops everything a dead unit started,
// the tmux server with every chat in it included; the installed unit sets KillMode=process so that
// it does not.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import { setTimeout as sleep } from 'node:timers/promises'

import { pidStartTime } from '../../.claude/skills/verify/lib/state.mjs'
import { signalRecorded } from './kill-guard.mjs'
import { liveSession, measureRepo, removeSession } from './measure-world.mjs'
import { waitFor } from './perf-stack.mjs'

const systemctl = (...args) =>
  execFileSync('systemctl', ['--user', ...args], { encoding: 'utf8' }).trim()

const mainPid = (unit) => Number(systemctl('show', '--value', '--property=MainPID', unit)) || null

/** The user service manager: the only parent a supervised daemon may have. */
function userManagerPid() {
  const args = ['show', '--value', '--property=MainPID', `user@${process.getuid()}.service`]
  return Number(execFileSync('systemctl', args, { encoding: 'utf8' }).trim()) || null
}

const cgroup = (pid) => fs.readFileSync(`/proc/${pid}/cgroup`, 'utf8').trim()

function environmentOf(pid) {
  return fs.readFileSync(`/proc/${pid}/environ`, 'utf8').split('\0').filter(Boolean)
}

function startUnit(unit, { state, environment, killMode }) {
  execFileSync(
    'systemd-run',
    [
      '--user',
      '--collect',
      `--unit=${unit}`,
      // What services/boss/internal/daemonlife/systemd.go puts in the installed unit.
      '--property=Restart=always',
      '--property=RestartSec=5',
      '--property=TimeoutStopSec=90',
      '--property=LimitNOFILE=65536',
      ...(killMode ? [`--property=KillMode=${killMode}`] : []),
      `--working-directory=${state.stateDir}`,
      ...environment.map((entry) => `--setenv=${entry}`),
      state.binaries.bossd,
    ],
    { stdio: ['ignore', 'ignore', 'pipe'] },
  )
}

const serving = (stack) =>
  waitFor('the daemon to answer', () => stack.rpc('ListSessions', {}, { timeoutMs: 2000 }), {
    timeoutMs: 60_000,
    everyMs: 20,
  })

/**
 * `how` is `kill` (SIGKILL, as a crash) or `restart` (`systemctl restart`, as an upgrade does).
 * `killMode` `process` is the installed unit. Null sets none, as units installed before #5335 did,
 * and shows what the setting is worth.
 */
export async function supervisedKills(stack, { trials, killMode, how, log }) {
  const unit = `bos3062-${stack.runId.toLowerCase()}-${how}-${killMode ?? 'default'}.service`
  const environment = environmentOf(stack.daemonPid())
  const repo = await measureRepo(stack)
  await stack.stopDaemon('SIGTERM')
  // The next tmux server must be one the supervised daemon starts, as after a reboot.
  stack.tmux(['kill-server'])
  const results = []
  let stopped = false
  const stopUnit = () => {
    if (stopped) return
    stopped = true
    try {
      systemctl('stop', unit)
    } catch (err) {
      log(`could not stop ${unit}: ${err.message}`)
    }
  }
  stack.onClose(stopUnit)
  try {
    startUnit(unit, { state: stack.state, environment, killMode })
    await serving(stack)
    for (let n = 1; n <= trials; n += 1) {
      const probe = await liveSession(stack, repo.id, `supervised ${how} ${n}`, { kind: 'working' })
      const panes = stack.panes()
      const server = Number(stack.tmux(['display-message', '-p', '#{pid}']).trim())
      const pid = mainPid(unit)
      const serverInUnit = cgroup(server) === cgroup(pid)
      const started = Date.now()
      if (how === 'kill') {
        const expected = {
          pid,
          startTime: pidStartTime(pid),
          executable: fs.realpathSync(stack.state.binaries.bossd),
          home: stack.state.home,
          ppid: userManagerPid(),
        }
        signalRecorded(expected, 'SIGKILL')
      } else {
        systemctl('restart', unit)
      }
      await waitFor('systemd to start a new daemon', () => mainPid(unit) && mainPid(unit) !== pid, {
        timeoutMs: 180_000,
      })
      await serving(stack)
      const answerMs = Date.now() - started
      await sleep(3000)
      const after = stack.panes()
      const lost = Object.keys(panes).filter((name) => after[name]?.pid !== panes[name].pid)
      const { statuses = [] } = await stack.rpc('GetChatStatuses', { sessionId: probe.session.id })
      const result = {
        n,
        answerMs,
        serverInUnit,
        panesBefore: Object.keys(panes).length,
        panesLost: lost.length,
        chatStatusAfter: statuses.map((entry) => entry.status),
      }
      results.push(result)
      log(`supervised ${how} ${killMode ?? 'default'} ${n}/${trials}: ${JSON.stringify(result)}`)
      await removeSession(stack, probe.session.id)
    }
  } finally {
    stopUnit()
    // Leave the run as cleanup expects it: its own host owns a daemon again.
    await stack.startDaemon()
  }
  return { unit, how, killMode: killMode ?? 'unset (before #5335)', trials: results }
}
