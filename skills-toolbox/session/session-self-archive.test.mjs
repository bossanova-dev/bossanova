import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import path from 'node:path'
import { describe, it } from 'node:test'
import { setTimeout as sleep } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { existsSync, mkdirSync, utimesSync, writeFileSync } from 'node:fs'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { reapPlanScratch, STALE_PLAN_PIN_TTL_MS } from '../plan/plan-scratch-reap.mjs'

import {
  EXIT_USAGE,
  FINISHED_OUTCOMES,
  UsageError,
  decideSelfArchive,
  finishesThroughDaemon,
  isUnattended,
  isZeroOutput,
  parseArgs,
  runSelfArchive,
} from './session-self-archive.mjs'

const SELF = 'chat-self'
const WORKTREE = '/work/tree'
const BOSS = '/opt/boss/bin/boss'

const baseEnv = (over = {}) => ({
  BOSS_SESSION_ID: 'sess-1',
  BOSS_AGENT_SESSION_ID: SELF,
  BOSS_WORKTREE: WORKTREE,
  BOSS_UNATTENDED: 'true',
  BOSS_CRON: 'true',
  ...over,
})

// An input that reaches `archive` when nothing is overridden.
const eligible = (over = {}) => ({
  env: baseEnv(),
  outcome: 'planned',
  runScratchExists: false,
  session: { id: 'sess-1', archived_at: '', pr_number: null },
  chats: [{ agent_session_id: SELF, status: 'WORKING' }],
  worktreeClean: true,
  confirmed: false,
  suppressed: false,
  ...over,
})

const reasonOf = (input) => {
  const d = decideSelfArchive(input)
  return `${d.verdict}:${d.reason}`
}

describe('decideSelfArchive — one test per table row', () => {
  it('the eligible baseline archives', () => {
    assert.deepEqual(decideSelfArchive(eligible()), { verdict: 'archive', reason: '' })
  })

  it('BOSS_SESSION_ID unset ⇒ skip not-managed', () => {
    assert.equal(reasonOf(eligible({ env: baseEnv({ BOSS_SESSION_ID: '' }) })), 'skip:not-managed')
  })

  it('BOSS_SELF_ARCHIVE_SUPPRESSED=1 ⇒ skip caller-owns-session', () => {
    assert.equal(
      reasonOf(eligible({ env: baseEnv({ BOSS_SELF_ARCHIVE_SUPPRESSED: '1' }) })),
      'skip:caller-owns-session',
    )
  })

  it('--suppressed ⇒ skip caller-owns-session', () => {
    assert.equal(reasonOf(eligible({ suppressed: true })), 'skip:caller-owns-session')
  })

  it('a finished worktree cron run ⇒ finish, whatever the session and worktree reads say', () => {
    const env = baseEnv({ BOSS_CRON_JOB_ID: 'job-1' })
    assert.equal(reasonOf(eligible({ env })), 'finish:')
    // bossd owns the guards for a finish, so nothing read from the session can turn it into a skip.
    assert.equal(reasonOf(eligible({ env, session: null, chats: null })), 'finish:')
    assert.equal(reasonOf(eligible({ env, worktreeClean: false })), 'finish:')
  })

  it('a finished zero-output run ⇒ finish, cron or not, whatever state the shared checkout is in', () => {
    for (const env of [
      baseEnv({ BOSS_CRON_JOB_ID: 'job-1', BOSS_ZERO_OUTPUT: 'true' }),
      baseEnv({ BOSS_ZERO_OUTPUT: 'true' }),
    ]) {
      assert.equal(reasonOf(eligible({ env })), 'finish:')
      assert.equal(reasonOf(eligible({ env, worktreeClean: false })), 'finish:')
      assert.equal(reasonOf(eligible({ env, worktreeClean: null })), 'finish:')
    }
  })

  it('an unfinished outcome or retained scratch still skips a finishing run, keeping it for inspection', () => {
    for (const env of [
      baseEnv({ BOSS_CRON_JOB_ID: 'job-1' }),
      baseEnv({ BOSS_ZERO_OUTPUT: 'true' }),
    ]) {
      assert.equal(reasonOf(eligible({ env, outcome: 'blocked' })), 'skip:outcome-blocked')
      assert.equal(reasonOf(eligible({ env, outcome: 'failed' })), 'skip:outcome-failed')
      assert.equal(reasonOf(eligible({ env, runScratchExists: true })), 'skip:scratch-retained')
    }
  })

  it('plain unattended and attended runs keep the archive path', () => {
    assert.equal(reasonOf(eligible()), 'archive:')
    const attended = baseEnv({ BOSS_UNATTENDED: undefined, BOSS_CRON: undefined })
    assert.equal(reasonOf(eligible({ env: attended, confirmed: true })), 'archive:')
    // BOSS_ZERO_OUTPUT is only meaningful on an unattended run.
    assert.equal(
      reasonOf(eligible({ env: { ...attended, BOSS_ZERO_OUTPUT: 'true' }, confirmed: true })),
      'archive:',
    )
  })

  it('a job id without the unattended marker never archives itself', () => {
    const env = baseEnv({
      BOSS_CRON_JOB_ID: 'job-1',
      BOSS_UNATTENDED: undefined,
      BOSS_CRON: undefined,
    })
    assert.equal(reasonOf(eligible({ env, confirmed: true })), 'skip:cron-finalize-owns-cleanup')
  })

  it('every finished outcome is eligible; any other outcome skips as outcome-<value>', () => {
    for (const outcome of FINISHED_OUTCOMES)
      assert.equal(reasonOf(eligible({ outcome })), 'archive:')
    for (const outcome of ['blocked', 'failed', 'drift']) {
      assert.equal(reasonOf(eligible({ outcome })), `skip:outcome-${outcome}`)
    }
  })

  it('a retained run scratch ⇒ skip scratch-retained', () => {
    assert.equal(reasonOf(eligible({ runScratchExists: true })), 'skip:scratch-retained')
  })

  it('an unreadable show or chats read ⇒ skip session-unreadable', () => {
    assert.equal(reasonOf(eligible({ session: null })), 'skip:session-unreadable')
    assert.equal(reasonOf(eligible({ chats: null })), 'skip:session-unreadable')
  })

  it('archived_at non-empty ⇒ skip already-archived', () => {
    assert.equal(
      reasonOf(eligible({ session: { archived_at: '2026-10-05T16:00:00Z', pr_number: null } })),
      'skip:already-archived',
    )
  })

  it('pr_number non-null ⇒ skip session-has-pr', () => {
    assert.equal(
      reasonOf(eligible({ session: { archived_at: '', pr_number: 42 } })),
      'skip:session-has-pr',
    )
  })

  it('this chat missing from the session chats ⇒ skip self-chat-unknown', () => {
    assert.equal(
      reasonOf(eligible({ chats: [{ agent_session_id: 'someone-else', status: 'STOPPED' }] })),
      'skip:self-chat-unknown',
    )
    assert.equal(
      reasonOf(eligible({ env: baseEnv({ BOSS_AGENT_SESSION_ID: '' }) })),
      'skip:self-chat-unknown',
    )
  })

  it('another chat that is not STOPPED ⇒ skip other-live-chats', () => {
    for (const status of ['WORKING', 'IDLE', 'QUESTION', 'WAITING', 'LIMITED']) {
      const chats = [
        { agent_session_id: SELF, status: 'WORKING' },
        { agent_session_id: 'other', status },
      ]
      assert.equal(reasonOf(eligible({ chats })), 'skip:other-live-chats', status)
    }
  })

  it('an UNSPECIFIED or unknown other-chat status counts as live', () => {
    for (const status of ['UNSPECIFIED', 'SOMETHING_NEW', '', undefined]) {
      const chats = [
        { agent_session_id: SELF, status: 'WORKING' },
        { agent_session_id: 'other', status },
      ]
      assert.equal(reasonOf(eligible({ chats })), 'skip:other-live-chats', String(status))
    }
  })

  it('other chats that are all STOPPED do not block (enum-prefixed spelling too)', () => {
    const chats = [
      { agent_session_id: SELF, status: 'WORKING' },
      { agent_session_id: 'a', status: 'STOPPED' },
      { agent_session_id: 'b', status: 'CHAT_STATUS_STOPPED' },
    ]
    assert.equal(reasonOf(eligible({ chats })), 'archive:')
  })

  it('a dirty worktree ⇒ skip worktree-dirty; a git failure ⇒ skip worktree-unreadable', () => {
    assert.equal(reasonOf(eligible({ worktreeClean: false })), 'skip:worktree-dirty')
    assert.equal(reasonOf(eligible({ worktreeClean: null })), 'skip:worktree-unreadable')
  })

  it('an attended chat without --confirmed ⇒ ask attended-confirm', () => {
    const env = baseEnv({ BOSS_UNATTENDED: undefined, BOSS_CRON: undefined })
    assert.deepEqual(decideSelfArchive(eligible({ env })), {
      verdict: 'ask',
      reason: 'attended-confirm',
    })
  })

  it('ask becomes archive with --confirmed', () => {
    const env = baseEnv({ BOSS_UNATTENDED: undefined, BOSS_CRON: undefined })
    assert.equal(reasonOf(eligible({ env, confirmed: true })), 'archive:')
  })
})

describe('decideSelfArchive — rule order', () => {
  it('a finishing run is decided before any session rule, but after outcome and scratch', () => {
    const env = baseEnv({ BOSS_CRON_JOB_ID: 'job-1' })
    assert.equal(
      reasonOf(eligible({ env, session: { pr_number: 7, archived_at: 'x' } })),
      'finish:',
    )
    assert.equal(
      reasonOf(eligible({ env, runScratchExists: true, outcome: 'blocked' })),
      'skip:outcome-blocked',
    )
  })

  it('suppression beats every rule after not-managed', () => {
    const everythingWrong = eligible({
      env: baseEnv({ BOSS_SELF_ARCHIVE_SUPPRESSED: '1', BOSS_CRON_JOB_ID: 'job-1' }),
      outcome: 'failed',
      runScratchExists: true,
      session: null,
      chats: null,
      worktreeClean: false,
    })
    assert.equal(reasonOf(everythingWrong), 'skip:caller-owns-session')
    assert.equal(
      reasonOf({ ...everythingWrong, env: { ...everythingWrong.env, BOSS_SESSION_ID: '' } }),
      'skip:not-managed',
    )
  })

  it('each later rule only fires once every earlier one passes', () => {
    // Walk the table bottom-up: each step makes one more earlier rule fail and expects it to win.
    const cases = [
      [
        {
          worktreeClean: false,
          env: baseEnv({ BOSS_CRON: undefined, BOSS_UNATTENDED: undefined }),
        },
        'skip:worktree-dirty',
      ],
      [
        {
          worktreeClean: false,
          chats: [{ agent_session_id: SELF }, { agent_session_id: 'o', status: 'IDLE' }],
        },
        'skip:other-live-chats',
      ],
      [{ chats: [{ agent_session_id: 'o', status: 'IDLE' }] }, 'skip:self-chat-unknown'],
      [{ chats: [], session: { pr_number: 7 } }, 'skip:session-has-pr'],
      [{ session: { pr_number: 7, archived_at: 'x' } }, 'skip:already-archived'],
      [{ session: null, runScratchExists: false }, 'skip:session-unreadable'],
      [{ session: null, runScratchExists: true }, 'skip:scratch-retained'],
      [{ session: null, runScratchExists: true, outcome: 'blocked' }, 'skip:outcome-blocked'],
    ]
    for (const [over, want] of cases)
      assert.equal(reasonOf(eligible(over)), want, JSON.stringify(over))
  })
})

describe('finishesThroughDaemon', () => {
  it('is an unattended scheduled job or an unattended zero-output run', () => {
    assert.equal(finishesThroughDaemon(baseEnv({ BOSS_CRON_JOB_ID: 'j' })), true)
    assert.equal(finishesThroughDaemon(baseEnv({ BOSS_ZERO_OUTPUT: 'true' })), true)
    assert.equal(finishesThroughDaemon(baseEnv()), false)
    assert.equal(finishesThroughDaemon({ BOSS_CRON_JOB_ID: 'j', BOSS_ZERO_OUTPUT: 'true' }), false)
    assert.equal(finishesThroughDaemon(), false)
  })
})

describe('isUnattended', () => {
  it('accepts BOSS_UNATTENDED=true and the legacy BOSS_CRON=true spelling', () => {
    assert.equal(isUnattended({ BOSS_UNATTENDED: 'true' }), true)
    assert.equal(isUnattended({ BOSS_CRON: 'true' }), true)
    assert.equal(isUnattended({}), false)
    assert.equal(isUnattended({ BOSS_UNATTENDED: '1', BOSS_CRON: 'yes' }), false)
  })

  it('either spelling alone archives without --confirmed', () => {
    assert.equal(reasonOf(eligible({ env: baseEnv({ BOSS_CRON: undefined }) })), 'archive:')
    assert.equal(reasonOf(eligible({ env: baseEnv({ BOSS_UNATTENDED: undefined }) })), 'archive:')
  })
})

describe('parseArgs', () => {
  it('parses every flag', () => {
    assert.deepEqual(parseArgs(['--outcome', 'planned', '--run-scratch', 'd']), {
      outcome: 'planned',
      runScratch: 'd',
      confirmed: false,
      suppressed: false,
    })
    const all = parseArgs([
      '--outcome',
      'noop',
      '--run-scratch',
      'd',
      '--confirmed',
      '--suppressed',
    ])
    assert.equal(all.confirmed, true)
    assert.equal(all.suppressed, true)
  })

  it('rejects missing, unknown and malformed arguments as usage errors', () => {
    for (const argv of [
      [],
      ['--outcome', 'planned'],
      ['--run-scratch', 'd'],
      ['--outcome', 'planned', '--run-scratch', 'd', '--bogus'],
      ['--outcome', '--run-scratch', 'd'],
    ]) {
      assert.throws(() => parseArgs(argv), UsageError, JSON.stringify(argv))
    }
  })
})

// ---------------------------------------------------------------------------------------------
// runSelfArchive — injected execFile / spawn / fs, never a real daemon, PATH or repo.
// ---------------------------------------------------------------------------------------------

function harness({
  env = baseEnv({ BOSS_BIN: BOSS }),
  scratchExists = false,
  show = { session: { id: 'sess-1', archived_at: '', pr_number: null } },
  chats = { chats: [{ agent_session_id: SELF, status: 'WORKING' }] },
  showFails = false,
  porcelain = '',
  gitFails = false,
  bossExecutable = true,
  spawnError = null,
  finishReply = { outcome: 'pending', blocking_agent_session_id: SELF },
  finishError = null,
  archiveReply = { outcome: 'pending', blocking_chat_id: SELF },
  archiveExit = 0,
  archiveLog = '',
} = {}) {
  const calls = { execFile: [], execOptions: [], spawn: [], opened: [], closed: [] }
  const fs = {
    existsSync: (p) => scratchExists && p.endsWith('run-abc'),
    statSync: (p) => {
      const bin = env.BOSS_BIN || BOSS
      if ((p === BOSS || p === bin) && bossExecutable) return { isFile: () => true, mode: 0o755 }
      const error = new Error('ENOENT')
      error.code = 'ENOENT'
      throw error
    },
    accessSync: () => {},
    openSync: (p) => {
      calls.opened.push(p)
      return 98 + calls.opened.length
    },
    closeSync: (fd) => calls.closed.push(fd),
    readFileSync: (p) => {
      if (!p.endsWith('.json')) return archiveLog
      return typeof archiveReply === 'string' ? archiveReply : JSON.stringify(archiveReply)
    },
  }
  const execFile = (file, args, options, cb) => {
    calls.execFile.push([file, ...args])
    calls.execOptions.push(options)
    if (args[0] === 'session' && args[1] === 'finish') {
      if (finishError) return cb(new Error('exit 1'), '', finishError)
      return cb(
        null,
        typeof finishReply === 'string' ? finishReply : JSON.stringify(finishReply),
        '',
      )
    }
    if (file === 'git') {
      if (gitFails) return cb(new Error('not a git repo'), '')
      return cb(null, porcelain)
    }
    if (showFails) return cb(new Error('exit 1'), '')
    if (args[0] === 'show') return cb(null, JSON.stringify(show))
    if (args[0] === 'chats') return cb(null, JSON.stringify(chats))
    return cb(new Error(`unexpected ${args[0]}`), '')
  }
  const spawn = (file, args, options) => {
    const child = {
      unrefCalled: false,
      unref() {
        this.unrefCalled = true
      },
      // Like a real ChildProcess, the outcome arrives asynchronously after spawn() returns.
      // archiveExit null is a child that never answers.
      once(event, cb) {
        if (event === 'error' && spawnError) queueMicrotask(() => cb(spawnError))
        if (event === 'exit' && !spawnError && archiveExit !== null)
          queueMicrotask(() => cb(archiveExit, null))
        return this
      },
    }
    calls.spawn.push({ file, args, options, child })
    return child
  }
  const deps = { env, fs, execFile, spawn, tmpdir: '/tmp/os-tmp', cwd: WORKTREE, now: 1234 }
  return { deps, calls }
}

const OPTS = {
  outcome: 'planned',
  runScratch: '.linear-plans/run-abc',
  confirmed: false,
  suppressed: false,
}

describe('runSelfArchive', () => {
  it('releases completed planning pins while retaining confirmation waits and unfinished runs', async () => {
    for (const [name, options, overrides, scratchExists, released] of [
      ['confirmed', { confirmed: true }, { BOSS_UNATTENDED: '', BOSS_CRON: '' }, false, true],
      ['unmanaged', {}, { BOSS_SESSION_ID: '' }, false, true],
      ['suppressed', { suppressed: true }, {}, false, true],
      ['daemon', {}, { BOSS_CRON_JOB_ID: 'cron-1' }, false, true],
      ['waiting', {}, { BOSS_UNATTENDED: '', BOSS_CRON: '' }, false, false],
      ['unfinished', { outcome: 'blocked' }, {}, false, false],
      ['retained', {}, {}, true, false],
    ]) {
      const root = tempDir('plan-pin-terminal-')
      const pin = path.join(root, 'pin-' + name)
      mkdirSync(path.join(pin, 'boss-plan'), { recursive: true })
      writeFileSync(path.join(pin, 'boss-plan/.boss-skill-pin.json'), '{}')
      const { deps } = harness({
        env: baseEnv({ BOSS_BIN: BOSS, BOSS_SKILLS_HOME: pin, ...overrides }),
        scratchExists,
      })
      const now = Date.now()
      deps.now = now
      const fakeExists = deps.fs.existsSync
      deps.fs = {
        ...deps.fs,
        existsSync: (p) => (p.startsWith(root) ? existsSync(p) : fakeExists(p)),
        writeFileSync,
        utimesSync,
      }
      await runSelfArchive({ ...OPTS, ...options }, deps)
      assert.equal(existsSync(pin), true, name)
      const reaped = reapPlanScratch(root, { now: now + STALE_PLAN_PIN_TTL_MS + 1000 })
      assert.equal(existsSync(pin), !released, name)
      assert.equal(reaped.removed.length, released ? 1 : 0, name)
    }
  })

  it('archive runs the resolved binary detached outside the worktree and reports the daemon answer', async () => {
    const { deps, calls } = harness()
    const result = await runSelfArchive(OPTS, deps)
    assert.deepEqual(result, {
      verdict: 'archive',
      reason: '',
      archiveOutcome: 'pending',
      sessionId: 'sess-1',
      log: '/tmp/os-tmp/boss-self-archive-sess-1-1234.log',
    })
    assert.equal(calls.spawn.length, 1)
    const [{ file, args, options, child }] = calls.spawn
    assert.equal(file, BOSS)
    assert.deepEqual(args, ['archive', 'sess-1', '--json'])
    assert.equal(options.detached, true)
    assert.equal(options.cwd, '/tmp/os-tmp')
    assert.ok(!path.resolve(options.cwd).startsWith(WORKTREE), 'cwd must be outside BOSS_WORKTREE')
    assert.equal(options.env.BOSS_AGENT_SESSION_ID, SELF, 'the daemon learns who asked')
    assert.ok(child.unrefCalled)
    assert.deepEqual(options.stdio, ['ignore', 99, 100])
    assert.deepEqual(calls.closed, [99, 100])
  })

  it('a refused archive is a skip carrying what the daemon said', async () => {
    const message = 'session sess-1 not archived. Archiving would permanently delete files'
    const { deps } = harness({
      archiveExit: 1,
      archiveReply: { error: { connect_code: 'failed_precondition', message } },
    })
    const result = await runSelfArchive(OPTS, deps)
    assert.equal(`${result.verdict}:${result.reason}`, 'skip:archive-refused')
    assert.equal(result.detail, message)
    assert.equal(result.sessionId, 'sess-1')
  })

  it('any other archive failure is a skip:archive-failed with the best detail there is', async () => {
    for (const [over, detail] of [
      [
        { archiveReply: { error: { connect_code: 'unavailable', message: 'daemon gone' } } },
        /daemon gone/,
      ],
      [{ archiveReply: '', archiveLog: 'boss: unknown flag: --json' }, /unknown flag/],
      [{ archiveReply: 'not json' }, /exited 1/],
    ]) {
      const { deps } = harness({ archiveExit: 1, ...over })
      const result = await runSelfArchive(OPTS, deps)
      assert.equal(`${result.verdict}:${result.reason}`, 'skip:archive-failed', String(detail))
      assert.match(result.detail, detail)
    }
  })

  it('a daemon that never answers is reported unconfirmed and the child is left running', async () => {
    const { deps, calls } = harness({ archiveExit: null })
    const result = await runSelfArchive(OPTS, { ...deps, archiveTimeoutMs: 1 })
    assert.equal(`${result.verdict}:${result.reason}`, 'skip:archive-unconfirmed')
    assert.ok(calls.spawn[0].child.unrefCalled)
    assert.deepEqual(calls.closed, [99, 100])
  })

  it('reads the daemon through the resolved binary and git through execFile, never a bare boss', async () => {
    const { deps, calls } = harness()
    await runSelfArchive(OPTS, deps)
    assert.deepEqual(
      calls.execFile.map((c) => c.join(' ')).sort(),
      [
        `${BOSS} chats sess-1 --json`,
        `${BOSS} show sess-1 --json`,
        `git -C ${WORKTREE} status --porcelain`,
      ].sort(),
    )
  })

  it('a relative BOSS_BIN is anchored to the caller cwd before running from the temp dir', async () => {
    for (const relative of ['bin/boss', './bin/boss']) {
      const { deps, calls } = harness({ env: baseEnv({ BOSS_BIN: relative }) })
      const result = await runSelfArchive(OPTS, deps)
      const absolute = path.resolve(WORKTREE, relative)
      assert.equal(result.verdict, 'archive', relative)
      const bossCalls = calls.execFile.filter((c) => c[0] !== 'git').map((c) => c[0])
      assert.deepEqual(bossCalls, [absolute, absolute], relative)
      assert.equal(calls.spawn.length, 1, relative)
      assert.equal(calls.spawn[0].file, absolute, `spawn must run ${absolute}`)
    }
  })

  it('a spawn that fails asynchronously is a nonfatal error skip, with the files still closed', async () => {
    const spawnError = Object.assign(new Error('spawn /bin/sh EAGAIN'), { code: 'EAGAIN' })
    const { deps, calls } = harness({ spawnError })
    const result = await runSelfArchive(OPTS, deps)
    assert.equal(`${result.verdict}:${result.reason}`, 'skip:error')
    assert.match(result.detail, /EAGAIN/)
    assert.equal(result.sessionId, 'sess-1')
    assert.equal(result.log, undefined, 'a failed launch must not report a log')
    assert.equal(calls.spawn.length, 1)
    assert.equal(calls.spawn[0].child.unrefCalled, false)
    assert.deepEqual(calls.closed, [99, 100])
  })

  it('no spawn for any skip or ask verdict', async () => {
    const cases = [
      [{ env: baseEnv({ BOSS_BIN: BOSS, BOSS_SESSION_ID: '' }) }, OPTS, 'skip:not-managed'],
      [{}, { ...OPTS, suppressed: true }, 'skip:caller-owns-session'],
      [{}, { ...OPTS, outcome: 'blocked' }, 'skip:outcome-blocked'],
      [{ scratchExists: true }, OPTS, 'skip:scratch-retained'],
      [{ showFails: true }, OPTS, 'skip:session-unreadable'],
      [{ bossExecutable: false }, OPTS, 'skip:session-unreadable'],
      [{ show: { session: { archived_at: 'x', pr_number: null } } }, OPTS, 'skip:already-archived'],
      [{ show: { session: { archived_at: '', pr_number: 3 } } }, OPTS, 'skip:session-has-pr'],
      [{ chats: { chats: [] } }, OPTS, 'skip:self-chat-unknown'],
      [
        {
          chats: {
            chats: [{ agent_session_id: SELF }, { agent_session_id: 'o', status: 'UNSPECIFIED' }],
          },
        },
        OPTS,
        'skip:other-live-chats',
      ],
      [{ porcelain: ' M file.go\n' }, OPTS, 'skip:worktree-dirty'],
      [{ gitFails: true }, OPTS, 'skip:worktree-unreadable'],
      [
        { env: baseEnv({ BOSS_BIN: BOSS, BOSS_CRON: undefined, BOSS_UNATTENDED: undefined }) },
        OPTS,
        'ask:attended-confirm',
      ],
    ]
    for (const [over, opts, want] of cases) {
      const { deps, calls } = harness(over)
      const result = await runSelfArchive(opts, deps)
      assert.equal(`${result.verdict}:${result.reason}`, want, JSON.stringify(over))
      assert.equal(calls.spawn.length, 0, `no spawn for ${want}`)
      assert.equal(calls.opened.length, 0, `no log opened for ${want}`)
    }
  })

  it('a finished cron run, worktree or zero-output, runs `boss session finish` and nothing else', async () => {
    for (const extra of [
      { BOSS_CRON_JOB_ID: 'j' },
      { BOSS_CRON_JOB_ID: 'j', BOSS_ZERO_OUTPUT: 'true' },
    ]) {
      const { deps, calls } = harness({
        env: baseEnv({ BOSS_BIN: BOSS, ...extra }),
        porcelain: ' M someone-elses-work.go\n',
      })
      const result = await runSelfArchive(OPTS, deps)
      assert.deepEqual(
        result,
        {
          verdict: 'finish',
          reason: '',
          finishOutcome: 'pending',
          blockingAgentSessionId: SELF,
          sessionId: 'sess-1',
        },
        JSON.stringify(extra),
      )
      assert.deepEqual(calls.execFile, [[BOSS, 'session', 'finish', '--json']])
      const [options] = calls.execOptions
      assert.equal(options.cwd, '/tmp/os-tmp', 'the finish runs from the temp dir')
      assert.equal(options.env.BOSS_AGENT_SESSION_ID, SELF, 'the CLI reads its ids from env')
      assert.ok(options.timeout > 0, 'the finish call is bounded')
      assert.equal(calls.spawn.length, 0, 'a finish never spawns an archive')
    }
  })

  it('a synchronous finish is reported as finished', async () => {
    const { deps } = harness({
      env: baseEnv({ BOSS_BIN: BOSS, BOSS_CRON_JOB_ID: 'j' }),
      finishReply: { outcome: 'finished', blocking_agent_session_id: '' },
    })
    const result = await runSelfArchive(OPTS, deps)
    assert.deepEqual(result, {
      verdict: 'finish',
      reason: '',
      finishOutcome: 'finished',
      sessionId: 'sess-1',
    })
  })

  it('a relative BOSS_BIN is anchored before the finish runs from the temp dir', async () => {
    const { deps, calls } = harness({
      env: baseEnv({ BOSS_BIN: './bin/boss', BOSS_CRON_JOB_ID: 'j' }),
    })
    const result = await runSelfArchive(OPTS, deps)
    assert.equal(result.verdict, 'finish')
    assert.equal(calls.execFile[0][0], path.resolve(WORKTREE, './bin/boss'))
  })

  it('a finish CLI failure is a nonfatal skip:finish-failed carrying the CLI error', async () => {
    const cases = [
      [
        { finishError: 'permission_denied: chat is not a chat of the session' },
        /permission_denied/,
      ],
      [{ finishReply: 'boss skills: held refresh\nnot json' }, /unreadable finish reply/],
      [{ finishReply: { outcome: 'archived' } }, /unexpected finish outcome/],
      [{ bossExecutable: false }, /./],
    ]
    for (const [over, detail] of cases) {
      const { deps, calls } = harness({
        env: baseEnv({ BOSS_BIN: BOSS, BOSS_CRON_JOB_ID: 'j' }),
        ...over,
      })
      const result = await runSelfArchive(OPTS, deps)
      assert.equal(`${result.verdict}:${result.reason}`, 'skip:finish-failed', JSON.stringify(over))
      assert.match(result.detail, detail, JSON.stringify(over))
      assert.equal(result.sessionId, 'sess-1')
      assert.equal(calls.spawn.length, 0)
    }
  })

  it('blocked, failed and scratch-retained finishing runs skip without reading the daemon or git', async () => {
    const env = baseEnv({ BOSS_BIN: BOSS, BOSS_CRON_JOB_ID: 'j' })
    for (const [over, opts, want] of [
      [{ env }, { ...OPTS, outcome: 'blocked' }, 'skip:outcome-blocked'],
      [{ env }, { ...OPTS, outcome: 'failed' }, 'skip:outcome-failed'],
      [{ env, scratchExists: true }, OPTS, 'skip:scratch-retained'],
    ]) {
      const { deps, calls } = harness(over)
      const result = await runSelfArchive(opts, deps)
      assert.equal(`${result.verdict}:${result.reason}`, want)
      assert.equal(calls.execFile.length, 0, `no daemon or git read for ${want}`)
      assert.equal(calls.spawn.length, 0)
    }
  })

  it('a non-JSON show reply is session-unreadable', async () => {
    const { deps, calls } = harness()
    const execFile = deps.execFile
    deps.execFile = (file, args, options, cb) =>
      args[0] === 'show'
        ? cb(null, 'boss skills: held refresh\nnot json')
        : execFile(file, args, options, cb)
    const result = await runSelfArchive(OPTS, deps)
    assert.equal(`${result.verdict}:${result.reason}`, 'skip:session-unreadable')
    assert.equal(calls.spawn.length, 0)
  })

  it('an attended ask becomes an archive spawn with --confirmed', async () => {
    const { deps, calls } = harness({
      env: baseEnv({ BOSS_BIN: BOSS, BOSS_CRON: undefined, BOSS_UNATTENDED: undefined }),
    })
    const result = await runSelfArchive({ ...OPTS, confirmed: true }, deps)
    assert.equal(result.verdict, 'archive')
    assert.equal(calls.spawn.length, 1)
  })
})

describe('CLI', () => {
  const script = path.join(path.dirname(fileURLToPath(import.meta.url)), 'session-self-archive.mjs')

  it('prints one JSON skip line and exits 0 outside a managed session', () => {
    const env = { PATH: process.env.PATH }
    const out = execFileSync(
      process.execPath,
      [script, '--outcome', 'planned', '--run-scratch', 'nope'],
      { env },
    )
    assert.deepEqual(JSON.parse(String(out)), {
      verdict: 'skip',
      reason: 'not-managed',
      sessionId: '',
    })
  })

  it('finishes the archive when its pane is killed while the call is in flight', async () => {
    const root = tempDir('self-archive-pane-')
    const boss = path.join(root, 'boss')
    writeFileSync(
      boss,
      `#!/bin/sh
case "$1" in
  show) echo '{"session":{"id":"sess-1","archived_at":"","pr_number":null}}' ;;
  chats) echo '{"chats":[{"agent_session_id":"chat-self","status":"WORKING"}]}' ;;
  archive)
    : > "${root}/started"
    while [ ! -e "${root}/release" ]; do sleep 0.05; done
    : > "${root}/finished" ;;
esac
`,
      { mode: 0o755 },
    )
    const worktree = path.join(root, 'tree')
    execFileSync('git', ['init', '--quiet', worktree])
    // detached gives the helper its own process group, which stands in for the pane.
    const helper = spawn(
      process.execPath,
      [script, '--outcome', 'planned', '--run-scratch', 'nope', '--confirmed'],
      {
        detached: true,
        stdio: 'ignore',
        cwd: root,
        env: {
          PATH: process.env.PATH,
          TMPDIR: root,
          BOSS_BIN: boss,
          BOSS_SESSION_ID: 'sess-1',
          BOSS_AGENT_SESSION_ID: SELF,
          BOSS_WORKTREE: worktree,
        },
      },
    )
    const exited = new Promise((resolve) => helper.once('exit', (_, signal) => resolve(signal)))
    const appears = async (name) => {
      const deadline = Date.now() + 60_000
      while (!existsSync(path.join(root, name))) {
        assert.ok(Date.now() < deadline, `${name} never appeared`)
        await sleep(20)
      }
    }
    await appears('started')
    process.kill(-helper.pid, 'SIGHUP')
    assert.equal(await exited, 'SIGHUP', 'the helper dies with its pane')
    writeFileSync(path.join(root, 'release'), '')
    await appears('finished')
  })

  it('exits 64 on a usage error', () => {
    try {
      execFileSync(process.execPath, [script, '--outcome', 'planned'], { stdio: 'pipe' })
      assert.fail('expected a usage exit')
    } catch (error) {
      assert.equal(error.status, EXIT_USAGE)
    }
  })
})
