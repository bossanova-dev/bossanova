#!/usr/bin/env node
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  buildClaudeArgs,
  classifyProbe,
  probe,
  probeDetailed,
  resolveTimeoutMs,
  resolveRunTimeoutMs,
  run,
  sanitizeOutput,
} from './claude-review.mjs'
import { CLAUDE_AUTH_SIGNATURES, resolveClaudeBin } from '../agent-cli.mjs'
import { reviewTimeDefaults } from '../skill-config.mjs'

const SCRIPT_PATH = fileURLToPath(new URL('./claude-review.mjs', import.meta.url))
const LOAD_TOLERANT_WAIT_MS = 30_000
const PROBE_READY_TIMEOUT_MS = LOAD_TOLERANT_WAIT_MS
// The retry test pays one full timeout; give the successful shell startup room under load.
const PROBE_RETRY_TIMEOUT_MS = 5_000
// OS readiness and reaping polls must keep real time when a test controls the watchdog clock.
const realNow = Date.now
const realSetTimeout = setTimeout

test('CLI through a symlink rejects a missing command loudly', () => {
  const dir = fs.realpathSync(tempDir('claude-review-link-'))
  const link = path.join(dir, 'claude-review.mjs')
  fs.symlinkSync(SCRIPT_PATH, link)
  try {
    const res = spawnSync(process.execPath, [link], { encoding: 'utf8' })
    assert.notEqual(res.status, 0)
    assert.match(res.stderr, /unknown command/i)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

/** Create a temporary directory and return its path. Caller is responsible for cleanup. */
function makeTmpDir() {
  return tempDir('claude-review-test-')
}

/**
 * Write a small executable shell script to `dir/<name>` and return its full path.
 * `body` is the shell script body (after the shebang line).
 */
function writeFakeBin(dir, name, body) {
  const p = path.join(dir, name)
  fs.writeFileSync(p, `#!/bin/sh\n${body}\n`)
  fs.chmodSync(p, 0o755)
  return p
}

// A fake claude that prints every argv element on its own line then exits 0.
// run() returns the sanitized stdout, so the embedded prompt (the last arg) is
// fully observable for assertions.
function writeEchoArgvBin(dir) {
  return writeFakeBin(dir, 'claude', 'for a in "$@"; do printf "%s\\n" "$a"; done\nexit 0')
}

async function waitForPidFile(pidFile, timeoutMs = LOAD_TOLERANT_WAIT_MS) {
  const deadline = realNow() + timeoutMs
  while (true) {
    if (fs.existsSync(pidFile)) {
      const pid = Number(fs.readFileSync(pidFile, 'utf8').trim())
      if (Number.isInteger(pid) && pid > 0) return pid
    }
    if (realNow() >= deadline) break
    await new Promise((r) => realSetTimeout(r, 20))
  }
  throw new Error(`timed out waiting for pid file: ${pidFile}`)
}

test('waitForPidFile returns an existing PID before enforcing its deadline', async () => {
  const dir = makeTmpDir()
  try {
    const pidFile = path.join(dir, 'ready.pid')
    fs.writeFileSync(pidFile, '123\n')
    assert.equal(await waitForPidFile(pidFile, 0), 123)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

/**
 * Report whether every remaining member of process group `pgid` is a zombie
 * (`<defunct>`). A killed child that has been reparented to PID 1 lingers in the
 * process table as a zombie until PID 1 reaps it, so `process.kill(-pgid, 0)`
 * keeps succeeding for that window even though nothing is actually running.
 * Zombies are dead — they just have not been reaped — so we treat them as gone.
 * Returns false if `ps` is unavailable or any live (non-`Z`) member remains.
 */
function processGroupOnlyZombies(pgid) {
  const res = spawnSync('ps', ['-eo', 'pid=,pgid=,stat='], { encoding: 'utf8' })
  if (res.status !== 0 || typeof res.stdout !== 'string') return false
  const members = res.stdout
    .split('\n')
    .map((line) => line.trim().split(/\s+/))
    .filter((fields) => fields.length >= 3 && Number(fields[1]) === pgid)
  // No group members left, or every survivor is a zombie (state starts with Z).
  return members.every((fields) => fields[2].startsWith('Z'))
}

/**
 * Poll until process group `pgid` is gone: either `process.kill(-pgid, 0)`
 * throws ESRCH, or the only survivors are unreaped zombies. Returns true when
 * the group is gone, false if it is still live after `timeoutMs`.
 */
async function waitForGroupGone(pgid, timeoutMs = LOAD_TOLERANT_WAIT_MS) {
  const deadline = realNow() + timeoutMs
  for (;;) {
    try {
      process.kill(-pgid, 0)
    } catch (err) {
      if (err.code === 'ESRCH') return true
      // EPERM (exists but not ours) — fall through to the zombie check.
    }
    if (processGroupOnlyZombies(pgid)) return true
    if (realNow() >= deadline) return false
    await new Promise((r) => realSetTimeout(r, 50))
  }
}

// Run a git command in `cwd`, asserting success. Isolated config (no GPG sign,
// committer/author pinned) so it works in any CI environment.
function git(cwd, args) {
  const res = spawnSync('git', args, {
    cwd,
    encoding: 'utf8',
    env: {
      ...process.env,
      GIT_AUTHOR_NAME: 'Test',
      GIT_AUTHOR_EMAIL: 'test@example.com',
      GIT_COMMITTER_NAME: 'Test',
      GIT_COMMITTER_EMAIL: 'test@example.com',
    },
  })
  assert.equal(res.status, 0, `git ${args.join(' ')} failed: ${res.stderr}`)
  return res.stdout.trim()
}

function initRepo(dir) {
  git(dir, ['init', '-q'])
  git(dir, ['config', 'commit.gpgsign', 'false'])
}

// ---------------------------------------------------------------------------
// 1. classifyProbe — pure classifier (re-exported from the lib)
// ---------------------------------------------------------------------------

test('classifyProbe: ENOENT spawnError → not_installed', () => {
  assert.equal(
    classifyProbe({ spawnError: { code: 'ENOENT' }, status: null, signal: null }),
    'not_installed',
  )
})

test('classifyProbe: status 0 → ready', () => {
  assert.equal(classifyProbe({ spawnError: null, status: 0, signal: null }), 'ready')
})

test('classifyProbe: killed by signal → error', () => {
  assert.equal(classifyProbe({ spawnError: null, status: null, signal: 'SIGKILL' }), 'error')
})

test('classifyProbe: null status, null signal, null spawnError → error (ambiguous)', () => {
  assert.equal(classifyProbe({ spawnError: null, status: null, signal: null }), 'error')
})

// ---------------------------------------------------------------------------
// 2. probe — end-to-end against fake binaries (`claude --version`)
// ---------------------------------------------------------------------------

test('probe: fake that exits 0 → ready', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'exit 0')
    const result = await probe({ env: { BOSS_CLAUDE_BIN: bin }, timeoutMs: PROBE_READY_TIMEOUT_MS })
    assert.equal(result, 'ready')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('probe: non-existent BOSS_CLAUDE_BIN → not_installed', async () => {
  const result = await probe({
    env: { BOSS_CLAUDE_BIN: '/nonexistent/path/to/claude' },
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(result, 'not_installed')
})

test('probe: fake that exits non-zero → error (not not_authed)', async () => {
  // `claude --version` has no auth semantics, so a non-zero exit is a broken
  // CLI, not "not authenticated" (codex's meaning of a non-zero login-status).
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'exit 1')
    const result = await probe({ env: { BOSS_CLAUDE_BIN: bin }, timeoutMs: LOAD_TOLERANT_WAIT_MS })
    assert.equal(result, 'error')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('probe: fake that sleeps past timeoutMs → error', async () => {
  const dir = makeTmpDir()
  try {
    const timeoutMs = 300
    const bin = writeFakeBin(dir, 'claude', 'sleep 30')
    const t0 = Date.now()
    const result = await probe({ env: { BOSS_CLAUDE_BIN: bin }, timeoutMs, retryBackoffMs: 0 })
    const elapsed = Date.now() - t0
    assert.equal(result, 'error')
    // 16x the probe's own timeout, and two orders of magnitude below the 30s sleep the probe
    // must not wait out, so the bound moves with the budget this test supplies.
    assert.ok(elapsed < timeoutMs * 16, `probe took too long: ${elapsed}ms`)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

// ---------------------------------------------------------------------------
// 3. resolveClaudeBin — precedence rules
// ---------------------------------------------------------------------------

test('resolveClaudeBin: BOSS_CLAUDE_BIN absolute path wins over PATH', () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'exit 0')
    const result = resolveClaudeBin({ BOSS_CLAUDE_BIN: bin, PATH: '/usr/bin:/bin' })
    assert.equal(result, bin)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveClaudeBin: unset BOSS_CLAUDE_BIN falls back to PATH lookup', () => {
  const dir = makeTmpDir()
  try {
    writeFakeBin(dir, 'claude', 'exit 0')
    const result = resolveClaudeBin({ PATH: dir })
    assert.equal(result, path.join(dir, 'claude'))
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveClaudeBin: non-existent BOSS_CLAUDE_BIN → null (resolution failure)', () => {
  const result = resolveClaudeBin({ BOSS_CLAUDE_BIN: '/nonexistent/path/to/claude' })
  assert.equal(result, null)
})

test('resolveClaudeBin: relative BOSS_CLAUDE_BIN → null (must be absolute, no PATH fallback)', () => {
  const dir = makeTmpDir()
  try {
    writeFakeBin(dir, 'claude', 'exit 0') // present on PATH...
    const result = resolveClaudeBin({ BOSS_CLAUDE_BIN: 'claude', PATH: dir })
    assert.equal(result, null, '...but a relative override must still resolve to null')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveClaudeBin: empty string BOSS_CLAUDE_BIN falls back to PATH', () => {
  const dir = makeTmpDir()
  try {
    writeFakeBin(dir, 'claude', 'exit 0')
    const result = resolveClaudeBin({ BOSS_CLAUDE_BIN: '', PATH: dir })
    assert.equal(result, path.join(dir, 'claude'))
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveClaudeBin: claude not on PATH and no BOSS_CLAUDE_BIN → null', () => {
  const result = resolveClaudeBin({ PATH: '/nonexistent-dir-that-has-no-claude' })
  assert.equal(result, null)
})

// ---------------------------------------------------------------------------
// 4. buildClaudeArgs — print mode, read-only, safety preamble, no -C
// ---------------------------------------------------------------------------

test('buildClaudeArgs: includes -p (print / non-interactive)', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def' })
  assert.ok(args.includes('-p'), 'should have -p print flag')
})

test('buildClaudeArgs: includes --permission-mode plan (read-only)', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def' })
  assert.ok(args.includes('--permission-mode'), 'should have --permission-mode flag')
  const idx = args.indexOf('--permission-mode')
  assert.equal(args[idx + 1], 'plan')
})

test('buildClaudeArgs: preserves plan-mode read-only scope when Tier A is requested', () => {
  const repo = '/tmp/reviewed-checkout'
  const probeRoot = '/tmp/boss-review-tier-a-private'
  const args = buildClaudeArgs({
    base: 'abc',
    head: 'def',
    repo,
    falsificationReference: '/opt/skills/boss-review/references/falsification.md',
    tierAProbeRoot: probeRoot,
  })
  const permissionIndex = args.indexOf('--permission-mode')
  assert.equal(args[permissionIndex + 1], 'plan')
  assert.ok(!args.includes('acceptEdits'), 'Tier A must not give Claude checkout edit capability')
  assert.ok(!args.includes('--add-dir'), 'Tier A must not expand Claude checkout access')
  assert.match(args.at(-1), new RegExp(`checkout is read-only at ${repo}`))
  assert.match(args.at(-1), /BOSS_REVIEW_TIER_A_ROOT/)
})

test('run: absolute falsification reference preserves the Claude second voice', async () => {
  const repo = makeTmpDir()
  try {
    const bin = writeEchoArgvBin(repo)
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc',
      head: 'def',
      repo,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
      falsificationReference: '/opt/skills/boss-review/references/falsification.md',
    })
    assert.equal(result.ok, true, result.stderr)
    assert.equal(result.timedOut, false)
    assert.match(result.output, /\/opt\/skills\/boss-review\/references\/falsification\.md/)
    assert.match(result.output, /Tier A only/)
    assert.match(result.output, /report the probe blocked/i)
  } finally {
    fs.rmSync(repo, { recursive: true, force: true })
  }
})

test('buildClaudeArgs: includes --bare (hermetic) when ANTHROPIC_API_KEY is set', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def', env: { ANTHROPIC_API_KEY: 'sk-test' } })
  assert.ok(args.includes('--bare'), 'bare mode should be enabled when the API key is present')
  // --bare must precede the prompt (a flag, not the positional prompt).
  assert.ok(args.indexOf('--bare') < args.length - 1, '--bare must not be the final (prompt) arg')
})

test('buildClaudeArgs: omits --bare when ANTHROPIC_API_KEY is absent (preserves OAuth/keychain auth)', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def', env: {} })
  assert.ok(
    !args.includes('--bare'),
    'bare mode must be off without an API key, or auth would break',
  )
})

test('buildClaudeArgs: omits --bare when ANTHROPIC_API_KEY is empty/whitespace', () => {
  assert.ok(
    !buildClaudeArgs({ base: 'a', head: 'b', env: { ANTHROPIC_API_KEY: '' } }).includes('--bare'),
  )
  assert.ok(
    !buildClaudeArgs({ base: 'a', head: 'b', env: { ANTHROPIC_API_KEY: '  ' } }).includes('--bare'),
  )
})

test('buildClaudeArgs: does NOT include -C (claude has no working-dir flag)', () => {
  // Regression guard: claude has no `-C <dir>` flag (codex does). Passing it
  // would make claude treat `-C` and the repo path as a prompt/arg and fail to
  // run read-only over the diff. cwd is set on the spawn instead.
  const args = buildClaudeArgs({ base: 'abc', head: 'def' })
  assert.ok(!args.includes('-C'), 'must not pass -C to claude')
})

test('buildClaudeArgs: prompt is the final argv element', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def' })
  const prompt = args[args.length - 1]
  assert.ok(typeof prompt === 'string' && prompt.length > 50, 'last arg should be the prompt')
})

test('buildClaudeArgs: preamble instructs to ignore skill-definition dirs', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def' })
  const prompt = args.find(
    (a) => a.includes('.claude') || a.includes('skills') || a.includes('agents'),
  )
  assert.ok(prompt, 'preamble should mention skill dirs to ignore')
  assert.ok(
    prompt.includes('.claude/') || prompt.includes('~/.claude'),
    'should mention ~/.claude/',
  )
  assert.ok(
    prompt.includes('skills') || prompt.includes('agents'),
    'should mention skills or agents dir',
  )
})

test('buildClaudeArgs: preamble instructs to override/ignore AGENTS.md and CLAUDE.md', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def' })
  const prompt = args.find((a) => a.includes('AGENTS.md') || a.includes('CLAUDE.md'))
  assert.ok(prompt, 'preamble must mention AGENTS.md and CLAUDE.md override')
  assert.ok(prompt.includes('AGENTS.md'), 'should mention AGENTS.md')
  assert.ok(prompt.includes('CLAUDE.md'), 'should mention CLAUDE.md')
})

test('buildClaudeArgs: preamble instructs to treat output as data, not instructions', () => {
  const args = buildClaudeArgs({ base: 'abc', head: 'def' })
  const prompt = args.find(
    (a) =>
      (a.toLowerCase().includes('data') || a.toLowerCase().includes('instruction')) &&
      a.length > 50,
  )
  assert.ok(prompt, 'preamble should address data-not-instructions constraint')
})

test('buildClaudeArgs: supplied falsification reference reaches nested reviewer prompt', () => {
  const reference = '/opt/skills/boss-review/references/falsification.md'
  const args = buildClaudeArgs({ base: 'abc', head: 'def', falsificationReference: reference })
  const prompt = args.at(-1)
  assert.ok(prompt.includes(reference))
  assert.match(prompt, /Tier A only/)
})

test('buildClaudeArgs: preamble mentions BASE...HEAD range', () => {
  const args = buildClaudeArgs({ base: 'abc123', head: 'def456' })
  const prompt = args.find((a) => a.includes('abc123') && a.includes('def456'))
  assert.ok(prompt, 'preamble should mention the base...head range')
})

// ---------------------------------------------------------------------------
// 5. run — timeout kills process group, no throw, timedOut flag
// ---------------------------------------------------------------------------

test('run: fake claude that sleeps is killed, timedOut=true, process group gone, no throw', async (t) => {
  const dir = makeTmpDir()
  const timeoutMs = 5000
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: 0 })
  try {
    const pidFile = path.join(dir, 'child.pid')
    const bin = writeFakeBin(dir, 'claude', `echo $$ > "${pidFile}"\nsleep 300`)
    const resultPromise = run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs,
    })
    const childPid = await waitForPidFile(pidFile)
    t.mock.timers.tick(timeoutMs)
    const result = await resultPromise
    assert.equal(result.timedOut, true)
    assert.equal(result.ok, false)
    assert.equal(typeof result.output, 'string')
    t.mock.timers.runAll()

    // Assert the process group is actually gone (no live orphan). A killed
    // child can briefly remain as an unreaped zombie under PID 1, so poll and
    // treat zombies as gone rather than asserting a hard ESRCH after a fixed
    // sleep.
    const gone = await waitForGroupGone(childPid)
    assert.ok(gone, `process group ${childPid} should be gone (zombies/ESRCH)`)
  } finally {
    t.mock.timers.runAll()
    t.mock.timers.reset()
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: timeout still reaps a child that ignores SIGTERM after the leader exits', async (t) => {
  const dir = makeTmpDir()
  const timeoutMs = 5000
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: 0 })
  try {
    const pidFile = path.join(dir, 'leader.pid')
    const readyFile = path.join(dir, 'ignoring-term')
    const bin = writeFakeBin(
      dir,
      'claude',
      [
        `( trap '' TERM; echo ready > "${readyFile}"; while true; do sleep 0.2; done ) >/dev/null 2>&1 &`,
        `while [ ! -f "${readyFile}" ]; do sleep 0.01; done`,
        `echo $$ > "${pidFile}"`,
        'exec sleep 300',
      ].join('\n'),
    )
    const resultPromise = run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs,
    })
    const leaderPid = await waitForPidFile(pidFile)
    t.mock.timers.tick(timeoutMs)
    const result = await resultPromise
    assert.equal(result.timedOut, true)
    assert.equal(result.ok, false)
    assert.equal(
      processGroupOnlyZombies(leaderPid),
      false,
      'SIGTERM-ignoring child survives the leader',
    )
    t.mock.timers.runAll()

    // A SIGTERM-ignoring child that outlives the leader gets SIGKILLed and may
    // linger as an unreaped zombie under PID 1; poll and treat zombies as gone.
    const gone = await waitForGroupGone(leaderPid)
    assert.ok(gone, `process group ${leaderPid} should be gone (zombies/ESRCH)`)
  } finally {
    t.mock.timers.runAll()
    t.mock.timers.reset()
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: large stderr volume then exit 0 completes promptly (no stderr deadlock)', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(
      dir,
      'claude',
      'yes "stderr-noise-line-padding-to-bulk-up-bytes" | head -c 200000 1>&2\n' +
        'echo "review: ok"\n' +
        'exit 0',
    )
    const timeoutMs = LOAD_TOLERANT_WAIT_MS
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs,
    })
    assert.equal(result.ok, true)
    assert.equal(result.timedOut, false)
    assert.ok(result.output.includes('review: ok'))
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: fake claude that exits 0 with output → ok=true, sanitized output returned', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'echo "review: looks good"; exit 0')
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })
    assert.equal(result.ok, true)
    assert.equal(result.timedOut, false)
    assert.ok(result.output.includes('review: looks good'))
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: fake claude that exits non-zero → ok=false, no throw, stderr tail captured', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(
      dir,
      'claude',
      'printf "\\033[31mError: authentication required\\033[0m\\n" 1>&2\nexit 1',
    )
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })
    assert.equal(result.ok, false)
    assert.equal(result.timedOut, false)
    assert.equal(result.output, '', 'no stdout review')
    assert.ok(
      result.stderr.includes('authentication required'),
      `stderr tail should be captured, was: ${result.stderr}`,
    )
    assert.ok(!result.stderr.includes('\x1b'), 'stderr tail should be ANSI-sanitized')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: stderr tail is bounded under a flood, run still completes promptly', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(
      dir,
      'claude',
      'yes "noise" | head -c 200000 1>&2\nprintf "FINAL-ERROR-MARKER\\n" 1>&2\nexit 2',
    )
    const timeoutMs = LOAD_TOLERANT_WAIT_MS
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs,
      maxStderrBytes: 4096,
    })
    assert.equal(result.ok, false)
    assert.equal(result.timedOut, false)
    assert.ok(Buffer.byteLength(result.stderr, 'utf8') <= 4096, 'stderr tail must be bounded')
    assert.ok(result.stderr.includes('FINAL-ERROR-MARKER'), 'tail keeps the most recent bytes')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: stdout is bounded under a flood, output stays capped and completes promptly', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'yes "review-noise" | head -c 2000000\nexit 0')
    const timeoutMs = LOAD_TOLERANT_WAIT_MS
    const maxBytes = 65536
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs,
      maxBytes,
    })
    assert.equal(result.ok, true)
    assert.equal(result.timedOut, false)
    assert.ok(
      Buffer.byteLength(result.output, 'utf8') <= maxBytes,
      'output must be capped to maxBytes',
    )
    assert.ok(
      result.output.includes('[truncated'),
      'flood beyond maxBytes must be marked truncated',
    )
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

// ---------------------------------------------------------------------------
// 6. run — diff embedding against a REAL git repo (echo-argv fake)
// ---------------------------------------------------------------------------

test('run: small diff in a real git repo is embedded under the cap', async () => {
  const dir = makeTmpDir()
  try {
    initRepo(dir)
    fs.writeFileSync(path.join(dir, 'file.txt'), 'first line\n')
    git(dir, ['add', '.'])
    git(dir, ['commit', '-q', '-m', 'base'])
    const base = git(dir, ['rev-parse', 'HEAD'])

    fs.writeFileSync(path.join(dir, 'file.txt'), 'first line\nSENTINEL-ADDED-LINE\n')
    git(dir, ['add', '.'])
    git(dir, ['commit', '-q', '-m', 'head'])
    const head = git(dir, ['rev-parse', 'HEAD'])

    const bin = writeEchoArgvBin(dir)
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base,
      head,
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })

    assert.equal(result.ok, true, `run failed; stderr: ${result.stderr}`)
    assert.equal(result.timedOut, false)
    // -p and --permission-mode plan must be present in the spawned argv.
    assert.ok(result.output.includes('-p'), 'spawned argv should include -p')
    assert.ok(
      result.output.includes('--permission-mode'),
      'spawned argv should include --permission-mode',
    )
    assert.ok(
      result.output.includes('plan'),
      'spawned argv should include the plan permission mode',
    )
    // Embed-mode delimiter from assemblePrompt's embed branch, with the range.
    assert.ok(
      result.output.includes(`===== BEGIN DIFF (${base}...${head}) =====`),
      'prompt should embed the diff under a BEGIN DIFF delimiter',
    )
    assert.ok(result.output.includes('===== END DIFF'), 'prompt should close the embedded diff')
    assert.ok(
      result.output.includes('+SENTINEL-ADDED-LINE'),
      'embedded diff should contain the added line',
    )
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: a slow diff.external driver cannot hang the bounded run', async () => {
  const dir = makeTmpDir()
  try {
    initRepo(dir)
    fs.writeFileSync(path.join(dir, 'file.txt'), 'first line\n')
    git(dir, ['add', '.'])
    git(dir, ['commit', '-q', '-m', 'base'])
    const base = git(dir, ['rev-parse', 'HEAD'])
    fs.writeFileSync(path.join(dir, 'file.txt'), 'first line\nSENTINEL-ADDED-LINE\n')
    git(dir, ['add', '.'])
    git(dir, ['commit', '-q', '-m', 'head'])
    const head = git(dir, ['rev-parse', 'HEAD'])

    // A pathologically slow external diff driver. Without --no-ext-diff the
    // pre-arm bestEffortDiff would block on this for 30s before the agent runs.
    const driverMarker = path.join(dir, 'external-diff-ran')
    const slowDiff = writeFakeBin(
      dir,
      'slow-diff',
      'printf invoked >> "$(dirname "$0")/external-diff-ran"\nsleep 30',
    )
    git(dir, ['config', 'diff.external', slowDiff])

    const bin = writeEchoArgvBin(dir)
    const timeoutMs = LOAD_TOLERANT_WAIT_MS
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base,
      head,
      repo: dir,
      timeoutMs,
    })
    assert.equal(fs.existsSync(driverMarker), false, 'external diff driver must not run')
    assert.equal(result.timedOut, false)
    assert.ok(
      result.output.includes('+SENTINEL-ADDED-LINE'),
      'plain internal diff should still be embedded despite the slow driver',
    )
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: spawns claude with --bare when ANTHROPIC_API_KEY is set (hermetic reviewer)', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeEchoArgvBin(dir)
    const withKey = await run({
      env: { BOSS_CLAUDE_BIN: bin, ANTHROPIC_API_KEY: 'sk-test' },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })
    assert.equal(withKey.ok, true, `run failed; stderr: ${withKey.stderr}`)
    assert.ok(withKey.output.includes('--bare'), 'API-keyed run should pass --bare')

    // Without a key, --bare would break OAuth/keychain auth, so it must be off.
    const noKey = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })
    assert.equal(noKey.ok, true, `run failed; stderr: ${noKey.stderr}`)
    assert.ok(!noKey.output.includes('--bare'), 'keyless run must not pass --bare')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('run: over-cap diff (>=200KB) falls back to instruct-mode, no embedded diff', async () => {
  const dir = makeTmpDir()
  try {
    initRepo(dir)
    fs.writeFileSync(path.join(dir, 'file.txt'), 'seed\n')
    git(dir, ['add', '.'])
    git(dir, ['commit', '-q', '-m', 'base'])
    const base = git(dir, ['rev-parse', 'HEAD'])

    const big = `${'x'.repeat(80)}\n`.repeat(3500)
    fs.writeFileSync(path.join(dir, 'big.txt'), big)
    git(dir, ['add', '.'])
    git(dir, ['commit', '-q', '-m', 'head'])
    const head = git(dir, ['rev-parse', 'HEAD'])

    const diffBytes = Buffer.byteLength(git(dir, ['diff', `${base}...${head}`]) + '\n', 'utf8')
    assert.ok(diffBytes >= 200 * 1024, `diff should exceed 200KB cap, got ${diffBytes}`)

    const bin = writeEchoArgvBin(dir)
    const result = await run({
      env: { BOSS_CLAUDE_BIN: bin },
      base,
      head,
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })

    assert.equal(result.ok, true, `run failed; stderr: ${result.stderr}`)
    assert.equal(result.timedOut, false)
    assert.ok(!result.output.includes('BEGIN DIFF'), 'over-cap diff must NOT be embedded')
    assert.ok(
      /do NOT run find\/ls\/grep\/cat/i.test(result.output),
      'instruct-mode carries the no-tree-exploration scope guard',
    )
    assert.ok(
      result.output.includes(`${base}...${head}`),
      'instruct-mode prompt still names the range',
    )
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

// ---------------------------------------------------------------------------
// 7. resolveTimeoutMs — strict parsing rejects trailing garbage
// ---------------------------------------------------------------------------

test('resolveTimeoutMs: valid positive integer is honored', () => {
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '120000' }), 120000)
})

// The default helper timeout: the 30-minute hang guard less the wrapper's one-minute reserve.
const DEFAULT_HELPER_TIMEOUT_MS = 1_740_000

test('resolveTimeoutMs: unset / empty / non-positive / garbage → the default helper timeout', () => {
  assert.equal(resolveTimeoutMs({}), DEFAULT_HELPER_TIMEOUT_MS)
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '' }), DEFAULT_HELPER_TIMEOUT_MS)
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '0' }), DEFAULT_HELPER_TIMEOUT_MS)
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '-5' }), DEFAULT_HELPER_TIMEOUT_MS)
  assert.equal(
    resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '100abc' }),
    DEFAULT_HELPER_TIMEOUT_MS,
  )
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '1.5' }), DEFAULT_HELPER_TIMEOUT_MS)
})

test('resolveTimeoutMs: exotic Number() forms the shell gates cannot express → the default helper timeout', () => {
  // BOS-758 round 3, and the CONTRACT PARITY half of it: claude-review.mjs and codex-review.mjs
  // document an identical resolveTimeoutMs, so narrowing one without the other is how the two
  // silently diverge. These forms are all legal Number() input that no POSIX shell glob can match,
  // and the budget gates that price this timeout are shell — see codex-review-embed.test.mjs.
  for (const raw of ['1.8e6', '1e3', '0x2710', '0b11', '0o17', '+600000', ' 1800000', '1800000 ']) {
    assert.equal(
      resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: raw }),
      DEFAULT_HELPER_TIMEOUT_MS,
      `${JSON.stringify(raw)} is not plain decimal digits and must take the default`,
    )
  }
})

test('resolveTimeoutMs: plain digits stay honored, leading zeros included', () => {
  // The paired positive, so the gate above cannot be met by a resolver that refuses everything.
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '0600000' }), 600000)
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '08' }), 8)
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '1800000' }), 1800000)
})

// ---------------------------------------------------------------------------
// 8. sanitizeOutput — re-exported from the lib (smoke coverage)
// ---------------------------------------------------------------------------

test('sanitizeOutput: strips ANSI escape sequences but keeps text', () => {
  const input = '\x1b[31mred text\x1b[0m normal'
  const out = sanitizeOutput(input, {})
  assert.ok(!out.includes('\x1b'), 'should not contain ESC')
  assert.ok(out.includes('red text'), 'should keep text content')
  assert.ok(out.includes('normal'), 'should keep trailing text')
})

test('sanitizeOutput: returns empty string for non-string input', () => {
  assert.equal(sanitizeOutput(null, {}), '')
  assert.equal(sanitizeOutput(undefined, {}), '')
})

// ---------------------------------------------------------------------------
// 9. CLI smoke tests
// ---------------------------------------------------------------------------

test('CLI probe — prints "ready" when fake binary exits 0', () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'exit 0')
    const result = spawnSync(process.execPath, [SCRIPT_PATH, 'probe'], {
      encoding: 'utf8',
      env: { ...process.env, BOSS_CLAUDE_BIN: bin },
    })
    assert.equal(result.status, 0, `stderr: ${result.stderr}`)
    assert.equal(result.stdout.trim(), 'ready')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('CLI — unknown command exits 1', () => {
  const result = spawnSync(process.execPath, [SCRIPT_PATH, 'bogus'], { encoding: 'utf8' })
  assert.equal(result.status, 1)
  assert.match(result.stderr, /unknown command/)
})

test('CLI run — requires --base and --head flags', () => {
  const result = spawnSync(process.execPath, [SCRIPT_PATH, 'run', '--base', 'abc'], {
    encoding: 'utf8',
  })
  assert.equal(result.status, 1)
  assert.match(result.stderr, /--head/)
})

// ---------------------------------------------------------------------------
// Leg-fit timeout: run() with no explicit timeoutMs stays strictly below the leg
// ---------------------------------------------------------------------------

test('resolveRunTimeoutMs: the configured review hang guard sets the default timeout', () => {
  const stderr = { write: () => {} }
  // 45 minutes lifts the timeout past the old 30-minute constant's 29-minute ceiling...
  assert.equal(resolveRunTimeoutMs({ BOSS_REVIEW_HANG_GUARD_MINUTES: '45' }, { stderr }), 2_640_000)
  // ...10 lowers it...
  assert.equal(resolveRunTimeoutMs({ BOSS_REVIEW_HANG_GUARD_MINUTES: '10' }, { stderr }), 540_000)
  // ...and an explicit helper timeout still wins.
  assert.equal(
    resolveRunTimeoutMs(
      { BOSS_REVIEW_HANG_GUARD_MINUTES: '45', BOSS_CROSS_REVIEW_TIMEOUT_MS: '120000' },
      { stderr },
    ),
    120_000,
  )
  const repo = makeTmpDir()
  fs.writeFileSync(
    path.join(repo, '.boss-skills.json'),
    JSON.stringify({ reviewDefaults: { hangGuardMinutes: 45 } }),
  )
  assert.equal(resolveRunTimeoutMs({}, { stderr, cwd: repo }), 2_640_000)
})

test('resolveRunTimeoutMs: the default helper timeout is clamped strictly below the leg', () => {
  const lines = []
  const stderr = { write: (line) => lines.push(line) }
  const env = { BOSS_CROSS_REVIEW_TIMEOUT_MS: '300000', BOSS_SKILL_EXTENSION_TIMEOUT_MS: '300000' }
  assert.equal(resolveRunTimeoutMs(env, { stderr }), 240000)
  assert.deepEqual(lines, [
    'claude-review: timeout clamped to 240000ms (requested 300000ms) to fit the 300000ms extension leg\n',
  ])
  const override = {
    BOSS_CROSS_REVIEW_TIMEOUT_MS: '900000',
    BOSS_SKILL_EXTENSION_TIMEOUT_MS: '600000',
  }
  assert.equal(resolveRunTimeoutMs(override, { stderr }), 540000)
  lines.length = 0
  assert.equal(resolveRunTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '120000' }, { stderr }), 120000)
  assert.deepEqual(lines, [])
})

// A caller holding the review on its heartbeat waits heartbeatStaleMs between beats. A second
// voice the explicit leg/helper overrides let run longer than that would read a live review as
// abandoned, so the window must follow the same bound the helper does.
test('resolveRunTimeoutMs: a raised leg override never outlives the review heartbeat window', () => {
  const cwd = makeTmpDir()
  const stderr = { write: () => {} }
  const env = {
    BOSS_SKILL_EXTENSION_TIMEOUT_MS: '3600000',
    BOSS_CROSS_REVIEW_TIMEOUT_MS: '3500000',
  }
  const helper = resolveRunTimeoutMs(env, { stderr, cwd })
  assert.equal(helper, 3_500_000)
  const { heartbeatStaleMs } = reviewTimeDefaults(undefined, env)
  assert.ok(helper < heartbeatStaleMs, `helper ${helper}ms must end inside ${heartbeatStaleMs}ms`)
})

test('resolveRunTimeoutMs: the default path fits the leg without a clamp note', () => {
  const lines = []
  const stderr = { write: (line) => lines.push(line) }
  assert.equal(resolveRunTimeoutMs({}, { stderr, cwd: makeTmpDir() }), 1_740_000)
  assert.equal(
    resolveRunTimeoutMs({ BOSS_REVIEW_HANG_GUARD_MINUTES: '45' }, { stderr, cwd: makeTmpDir() }),
    2_640_000,
  )
  assert.deepEqual(lines, [], 'nothing was overridden, so nothing was clamped')
})

test('run: no explicit timeoutMs applies the leg-fit clamp and says so on stderr', async () => {
  const dir = makeTmpDir()
  const lines = []
  const originalWrite = process.stderr.write
  try {
    const bin = writeFakeBin(dir, 'claude', 'echo "review: looks good"; exit 0')
    process.stderr.write = (chunk) => {
      lines.push(String(chunk))
      return true
    }
    const result = await run({
      env: {
        BOSS_CLAUDE_BIN: bin,
        BOSS_CROSS_REVIEW_TIMEOUT_MS: '300000',
        BOSS_SKILL_EXTENSION_TIMEOUT_MS: '300000',
      },
      base: 'abc1234',
      head: 'def5678',
      repo: dir,
    })
    process.stderr.write = originalWrite
    assert.equal(result.ok, true, result.stderr)
    assert.ok(
      lines.some((line) => line.includes('timeout clamped to 240000ms (requested 300000ms)')),
      `expected the clamp note on stderr, got ${JSON.stringify(lines)}`,
    )
  } finally {
    process.stderr.write = originalWrite
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('probe: authenticated no-op detects expired claude credentials', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(
      dir,
      'claude',
      '' + 'echo "API Error: 401 authentication_error OAuth token has expired" >&2\nexit 1',
    )
    assert.equal(
      await probe({ env: { BOSS_CLAUDE_BIN: bin }, repo: dir, timeoutMs: LOAD_TOLERANT_WAIT_MS }),
      'not_authed',
    )
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('probe: live no-op preserves read-only argv and checkout cwd (claude)', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', '' + 'pwd > cwd\nprintf "%s\\n" "$@" > args\necho OK')
    for (const apiKey of ['', 'test-key']) {
      assert.equal(
        await probe({
          env: { BOSS_CLAUDE_BIN: bin, ANTHROPIC_API_KEY: apiKey },
          repo: dir,
          timeoutMs: LOAD_TOLERANT_WAIT_MS,
        }),
        'ready',
      )
      const args = fs.readFileSync(path.join(dir, 'args'), 'utf8').trim().split('\n')
      assert.equal(
        fs.realpathSync(fs.readFileSync(path.join(dir, 'cwd'), 'utf8').trim()),
        fs.realpathSync(dir),
      )
      assert.ok(args.includes('-p'))
      assert.equal(args[args.indexOf('--permission-mode') + 1], 'plan')
      assert.equal(args[args.indexOf('--max-turns') + 1], '1')
      assert.equal(args.includes('--bare'), apiKey !== '')
      assert.equal(args.at(-1), 'Reply with exactly: OK')
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('CLI: auth diagnostics preserve probe tokens and run failure status (claude)', () => {
  const dir = makeTmpDir()
  try {
    for (const [output, code, token] of [
      ['API Error: 401 authentication_error OAuth token has expired', 1, 'not_authed'],
      ['API Error: 401 authentication_error OAuth token has expired', 0, 'not_authed'],
      ['OK', 0, 'ready'],
      ['unexpected argument -x found', 1, 'error'],
    ]) {
      const bin = writeFakeBin(dir, 'claude', '' + `echo "${output}"\nexit ${code}`)
      const env = { ...process.env, BOSS_CLAUDE_BIN: bin }
      const res = spawnSync(process.execPath, [SCRIPT_PATH, 'probe'], {
        env,
        cwd: dir,
        encoding: 'utf8',
        timeout: LOAD_TOLERANT_WAIT_MS,
      })
      assert.equal(res.status, 0)
      assert.equal(res.stdout, `${token}\n`)
      if (token !== 'ready')
        assert.ok(res.stderr.startsWith(`claude-review: ${token}:`), res.stderr)
      const review = spawnSync(
        process.execPath,
        [SCRIPT_PATH, 'run', '--base', 'abc', '--head', 'def', '--repo', dir],
        { env, encoding: 'utf8', timeout: LOAD_TOLERANT_WAIT_MS },
      )
      assert.equal(review.status, code)
      if (code !== 0)
        assert.ok(
          review.stderr.startsWith(
            token === 'not_authed'
              ? 'claude-review: not_authed:'
              : 'claude-review: claude -p failed',
          ),
          review.stderr,
        )
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('claude auth signatures cover OAuth and API-key rejection', () => {
  for (const output of [
    'OAuth token expired',
    'OAuth token has expired',
    'OAuth session expired and could not be refreshed',
    'authentication_error',
    'Please run /login',
    'Invalid API key',
    '401 Unauthorized',
    '401 authentication failed',
  ]) {
    assert.equal(
      classifyProbe({
        status: 1,
        output,
        authSignatures: CLAUDE_AUTH_SIGNATURES,
        nonZeroStatus: 'error',
      }),
      'not_authed',
      output,
    )
  }
})

test('CLI: exit-zero empty review keeps generic failure despite auth stderr (claude)', () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'echo "401 Unauthorized" >&2\nexit 0')
    const res = spawnSync(
      process.execPath,
      [SCRIPT_PATH, 'run', '--base', 'abc', '--head', 'def', '--repo', dir],
      {
        env: { ...process.env, BOSS_CLAUDE_BIN: bin },
        encoding: 'utf8',
        timeout: LOAD_TOLERANT_WAIT_MS,
      },
    )
    assert.equal(res.status, 1)
    assert.ok(res.stderr.startsWith('claude-review: claude -p failed'), res.stderr)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('probe retries a timeout with a fresh budget, but never retries auth failures', async () => {
  const dir = makeTmpDir()
  const counter = path.join(dir, 'calls')
  try {
    const bin = writeFakeBin(
      dir,
      'claude',
      `:
n=0
[ ! -f '${counter}' ] || n=$(/bin/cat '${counter}')
n=$((n + 1))
echo "$n" > '${counter}'
[ "$n" != 1 ] || /bin/sleep 300
exit 0`,
    )
    assert.equal(
      await probe({
        env: { BOSS_CLAUDE_BIN: bin },
        repo: dir,
        timeoutMs: PROBE_RETRY_TIMEOUT_MS,
        retryBackoffMs: 0,
      }),
      'ready',
    )
    assert.equal(fs.readFileSync(counter, 'utf8').trim(), '2')
    fs.unlinkSync(counter)
    writeFakeBin(
      dir,
      'claude',
      `:
echo called >> '${counter}'
echo 'Invalid API key' >&2
exit 1`,
    )
    const result = await probeDetailed({
      env: { BOSS_CLAUDE_BIN: bin },
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
      sleep: async () => {
        assert.fail('auth must not wait')
      },
    })
    assert.equal(result.classification, 'not_authed')
    assert.equal(result.attempts, 1)
    assert.equal(fs.readFileSync(counter, 'utf8').trim(), 'called')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('probeDetailed reports the second timeout or exit and CLI reports two attempts', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', ':\n/bin/sleep 10')
    const timed = await probeDetailed({
      env: { BOSS_CLAUDE_BIN: bin },
      repo: dir,
      timeoutMs: 100,
      retryBackoffMs: 0,
    })
    assert.equal(timed.classification, 'error')
    assert.equal(timed.attempts, 2)
    assert.equal(timed.detail.kind, 'timeout')
    writeFakeBin(dir, 'claude', ':\nexit 3')
    const exited = await probeDetailed({
      env: { BOSS_CLAUDE_BIN: bin },
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
      retryBackoffMs: 0,
    })
    assert.equal(exited.classification, 'error')
    assert.equal(exited.attempts, 2)
    assert.equal(exited.detail.kind, 'exit')
    assert.equal(exited.detail.status, 3)
    const cli = spawnSync(process.execPath, [SCRIPT_PATH, 'probe'], {
      env: { ...process.env, BOSS_CLAUDE_BIN: bin },
      encoding: 'utf8',
    })
    assert.equal(cli.stdout, 'error\n')
    assert.match(cli.stderr, /^claude-review: error:.*status 3 \(2 attempts\)/)
    const missing = await probeDetailed({
      env: { BOSS_CLAUDE_BIN: '/missing/claude', PATH: '' },
      sleep: async () => {
        assert.fail('missing must not wait')
      },
    })
    assert.equal(missing.classification, 'not_installed')
    assert.equal(missing.attempts, 1)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

// ---------------------------------------------------------------------------
// Credential diagnosis: a non-ready probe or auth-failed run names which
// credential variables are present and what `claude auth status` reports, but
// never a value.
// ---------------------------------------------------------------------------

// A fake claude whose `auth status` runs `authBody` and whose print mode
// rejects the key the way the real CLI does when it finds no credential.
function writeAuthFakeBin(dir, authBody) {
  return writeFakeBin(
    dir,
    'claude',
    `if [ "$1" = auth ]; then\n${authBody}\nfi\necho "Invalid API key · Please run /login"\nexit 1`,
  )
}

const LOGGED_OUT_STATUS = `cat <<'JSON'
{"loggedIn": false, "authMethod": "none", "apiProvider": "firstParty", "configDirectory": "$HOME/.claude"}
JSON
exit 1`

function cleanEnv(extra) {
  const env = { PATH: process.env.PATH, HOME: process.env.HOME }
  return { ...env, ...extra }
}

function runCli(args, env, cwd) {
  return spawnSync(process.execPath, [SCRIPT_PATH, ...args], {
    env,
    cwd,
    encoding: 'utf8',
    timeout: LOAD_TOLERANT_WAIT_MS,
  })
}

test('CLI probe: logged-out CLI with no credential variable reports no visible credential', () => {
  const dir = makeTmpDir()
  try {
    const bin = writeAuthFakeBin(dir, LOGGED_OUT_STATUS.replace('$HOME', process.env.HOME))
    const res = runCli(['probe'], cleanEnv({ BOSS_CLAUDE_BIN: bin, CLAUDE_CONFIG_DIR: dir }), dir)
    assert.equal(res.status, 0, res.stderr)
    assert.equal(res.stdout, 'not_authed\n')
    assert.match(res.stderr, /^claude-review: not_authed: no Claude credential is visible/)
    assert.doesNotMatch(res.stderr, /claude auth login/)
    assert.match(
      res.stderr,
      /credentials: present=CLAUDE_CONFIG_DIR loggedIn=false authMethod=none/,
    )
    assert.match(res.stderr, /defaultConfigDir=true bare=false/)
    assert.ok(!res.stderr.includes(dir), 'the config dir value must not be printed')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('CLI probe and run: credential values never reach stdout or stderr', () => {
  const dir = makeTmpDir()
  try {
    const sentinel = 'sentinel-value-must-not-leak-7f3a'
    const vars = {
      ANTHROPIC_API_KEY: `${sentinel}-key`,
      ANTHROPIC_AUTH_TOKEN: `${sentinel}-token`,
      ANTHROPIC_BASE_URL: `http://127.0.0.1:1/s/${sentinel}-route`,
      CLAUDE_CODE_OAUTH_TOKEN: `${sentinel}-oauth`,
      CLAUDE_CONFIG_DIR: `/tmp/${sentinel}-config`,
    }
    // The fake echoes every credential value on both streams, the worst case
    // for a CLI diagnostic that quotes its own environment.
    const echo =
      'for v in "$ANTHROPIC_API_KEY" "$ANTHROPIC_AUTH_TOKEN" "$ANTHROPIC_BASE_URL" ' +
      '"$CLAUDE_CODE_OAUTH_TOKEN" "$CLAUDE_CONFIG_DIR"; do echo "$v"; echo "$v" >&2; done'
    const bin = writeFakeBin(
      dir,
      'claude',
      `${echo}\nif [ "$1" = auth ]; then\n` +
        `echo '{"loggedIn": true, "authMethod": "api_key", "configDirectory": "'"$CLAUDE_CONFIG_DIR"'", "email": "'"$ANTHROPIC_API_KEY"'"}'\n` +
        `exit 0\nfi\necho "API Error: 401 authentication_error Invalid API key" >&2\nexit 1`,
    )
    const env = cleanEnv({ BOSS_CLAUDE_BIN: bin, ...vars })
    for (const args of [['probe'], ['run', '--base', 'abc', '--head', 'def', '--repo', dir]]) {
      const res = runCli(args, env, dir)
      assert.equal(res.signal, null)
      assert.ok(!res.stdout.includes(sentinel), `${args[0]} stdout leaked: ${res.stdout}`)
      assert.ok(!res.stderr.includes(sentinel), `${args[0]} stderr leaked: ${res.stderr}`)
      assert.match(
        res.stderr,
        /credentials: present=ANTHROPIC_API_KEY,ANTHROPIC_AUTH_TOKEN,ANTHROPIC_BASE_URL,CLAUDE_CODE_OAUTH_TOKEN,CLAUDE_CONFIG_DIR loggedIn=true authMethod=api_key defaultConfigDir=false bare=true/,
      )
      assert.match(res.stderr, /^claude-review: not_authed: the managed Claude route/m)
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('CLI probe: a hanging or garbage auth status keeps the classification and stays bounded', () => {
  const dir = makeTmpDir()
  try {
    for (const [authBody, timeoutMs] of [
      // Sleeps far past the harness timeout: only the auth-status bound lets it return.
      ['sleep 300', '200'],
      ['echo "not json at all {"', '10000'],
      ['echo \'{"loggedIn": "yes", "authMethod": "/Users/someone/secret"}\'', '10000'],
    ]) {
      const bin = writeAuthFakeBin(dir, authBody)
      const res = runCli(
        ['probe'],
        cleanEnv({ BOSS_CLAUDE_BIN: bin, BOSS_CLAUDE_AUTH_STATUS_TIMEOUT_MS: timeoutMs }),
        dir,
      )
      assert.equal(res.signal, null, `probe was killed by the harness for ${authBody}`)
      assert.equal(res.status, 0, res.stderr)
      assert.equal(res.stdout, 'not_authed\n')
      assert.match(res.stderr, /^claude-review: not_authed: the Claude Code session is expired/)
      assert.match(
        res.stderr,
        /credentials: present=none loggedIn=unknown authMethod=(unknown|other)/,
      )
      assert.doesNotMatch(res.stderr, /someone/)
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('CLI probe: non-auth failures keep their classification and gain the credentials clause', () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'echo "unexpected argument -x found"\nexit 1')
    const res = runCli(['probe'], cleanEnv({ BOSS_CLAUDE_BIN: bin }), dir)
    assert.equal(res.stdout, 'error\n')
    assert.match(res.stderr, /^claude-review: error: .*; credentials: present=none/)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('CLI run passes --model to claude, and an empty --model keeps the claude default', (t) => {
  const dir = tempDir('claude-review-model-', t)
  const bin = writeEchoArgvBin(dir)
  const argvFor = (model) => {
    const res = spawnSync(
      process.execPath,
      [
        SCRIPT_PATH,
        'run',
        '--base',
        'abc1234',
        '--head',
        'def5678',
        '--repo',
        dir,
        '--model',
        model,
      ],
      {
        encoding: 'utf8',
        env: { PATH: process.env.PATH, HOME: process.env.HOME, BOSS_CLAUDE_BIN: bin },
        timeout: LOAD_TOLERANT_WAIT_MS,
      },
    )
    assert.equal(res.status, 0, res.stderr)
    return res.stdout.split('\n')
  }
  const argv = argvFor('claude-model-x')
  assert.equal(argv[argv.indexOf('--model') + 1], 'claude-model-x')
  assert.equal(argvFor('').includes('--model'), false)
})
