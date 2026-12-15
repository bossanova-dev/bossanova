#!/usr/bin/env node
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  buildAntigravityArgv,
  buildAntigravityPrompt,
  classifyProbe,
  probe,
  probeDetailed,
  resolveRunTimeoutMs,
  resolveTimeoutMs,
  run,
  sanitizeOutput,
} from './antigravity-review.mjs'

const SCRIPT_PATH = fileURLToPath(new URL('./antigravity-review.mjs', import.meta.url))
const LOAD_TOLERANT_WAIT_MS = 30_000
const realNow = Date.now
const realSetTimeout = setTimeout

function writeFakeNodeBin(dir, name, jsBody) {
  const binPath = path.join(dir, name)
  fs.writeFileSync(binPath, `#!${process.execPath}\n${jsBody}\n`)
  fs.chmodSync(binPath, 0o755)
  return binPath
}

function writeFakeShellBin(dir, name, body) {
  const binPath = path.join(dir, name)
  fs.writeFileSync(binPath, `#!/bin/sh\n${body}\n`)
  fs.chmodSync(binPath, 0o755)
  return binPath
}

function writeStrictFakeAgy(dir, { recordPath = '', responseJs, binName = 'agy' }) {
  const recordSnippet = recordPath
    ? `fs.writeFileSync(${JSON.stringify(recordPath)}, JSON.stringify({ argv: process.argv.slice(2), cwd: process.cwd(), turn, stdinRaw }) + '\\n');`
    : ''
  return writeFakeNodeBin(
    dir,
    binName,
    `
import fs from 'node:fs';
const st = fs.fstatSync(0);
if (!st.isFIFO() && !st.isSocket()) {
  process.stderr.write('expected piped stdin, got mode ' + st.mode + '\\n');
  process.exit(90);
}
const stdinRaw = fs.readFileSync(0, 'utf8');
const lines = stdinRaw.split('\\n').filter((l) => l.length > 0);
if (lines.length !== 1) {
  process.stderr.write('expected exactly 1 NDJSON line on stdin, got ' + lines.length + '\\n');
  process.exit(91);
}
let turn;
try {
  turn = JSON.parse(lines[0]);
} catch (err) {
  process.stderr.write('invalid JSON on stdin: ' + err.message + '\\n');
  process.exit(92);
}
if (turn?.event !== 'user' || typeof turn?.message?.content !== 'string' || turn.message.content === '') {
  process.stderr.write('invalid user turn shape: ' + lines[0] + '\\n');
  process.exit(93);
}
${recordSnippet}
${responseJs}
`,
  )
}

function runCli(args, env, cwd) {
  return spawnSync(process.execPath, [SCRIPT_PATH, ...args], {
    env,
    cwd,
    encoding: 'utf8',
    timeout: LOAD_TOLERANT_WAIT_MS,
  })
}

function cleanEnv(extra = {}) {
  return { PATH: process.env.PATH, HOME: process.env.HOME, ...extra }
}

function git(cwd, args) {
  const res = spawnSync('git', args, {
    cwd,
    encoding: 'utf8',
    timeout: LOAD_TOLERANT_WAIT_MS,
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

function processGroupOnlyZombies(pgid) {
  const res = spawnSync('ps', ['-eo', 'pid=,pgid=,stat='], {
    encoding: 'utf8',
    timeout: LOAD_TOLERANT_WAIT_MS,
  })
  if (res.status !== 0 || typeof res.stdout !== 'string') return false
  const members = res.stdout
    .split('\n')
    .map((line) => line.trim().split(/\s+/))
    .filter((fields) => fields.length >= 3 && Number(fields[1]) === pgid)
  return members.every((fields) => fields[2].startsWith('Z'))
}

async function waitForGroupGone(pgid, timeoutMs = LOAD_TOLERANT_WAIT_MS) {
  const deadline = realNow() + timeoutMs
  for (;;) {
    try {
      process.kill(-pgid, 0)
    } catch (err) {
      if (err.code === 'ESRCH') return true
    }
    if (processGroupOnlyZombies(pgid)) return true
    if (realNow() >= deadline) return false
    await new Promise((r) => realSetTimeout(r, 50))
  }
}

test('re-exports classifyProbe and sanitizeOutput', () => {
  assert.equal(classifyProbe({ spawnError: null, status: 0, signal: null }), 'ready')
  assert.equal(sanitizeOutput('\x1b[31mhi\x1b[0m'), 'hi')
})

test('buildAntigravityArgv carries stream-json, plan mode, disable-slash-commands, and trust settings', (t) => {
  const dir = tempDir('agy-argv-', t)
  const target = path.join(dir, 'real-repo')
  const link = path.join(dir, 'link-repo')
  fs.mkdirSync(target)
  fs.symlinkSync(target, link)

  const argv = buildAntigravityArgv(link)
  assert.equal(argv[argv.indexOf('--input-format') + 1], 'stream-json')
  assert.equal(argv[argv.indexOf('--output-format') + 1], 'stream-json')
  assert.equal(argv[argv.indexOf('--mode') + 1], 'plan')
  assert.ok(argv.includes('--disable-slash-commands'))
  const settingsIdx = argv.indexOf('--settings')
  assert.notEqual(settingsIdx, -1, 'expected --settings flag')
  const parsed = JSON.parse(argv[settingsIdx + 1])
  assert.ok(parsed.trustedWorkspaces.includes(link), 'trustedWorkspaces must include literal dir')
  assert.ok(
    parsed.trustedWorkspaces.includes(fs.realpathSync(link)),
    'trustedWorkspaces must include realpath',
  )

  const noTrustArgv = buildAntigravityArgv('')
  assert.equal(noTrustArgv.includes('--settings'), false, 'empty cwd must omit --settings')
})

test('buildAntigravityPrompt switches between embed and instruct modes', () => {
  const embedded = buildAntigravityPrompt({
    base: 'aaa',
    head: 'bbb',
    diffText: 'diff --git a/x b/x\n+line',
  })
  assert.ok(embedded.includes('===== BEGIN DIFF (aaa...bbb) ====='))
  assert.ok(embedded.includes('+line'))

  const instruct = buildAntigravityPrompt({ base: 'aaa', head: 'bbb', diffText: '' })
  assert.ok(!instruct.includes('BEGIN DIFF'))
  assert.ok(instruct.includes('aaa...bbb'))
})

test('probe: ready on SUCCESS result, sends piped NDJSON turn, runs in fresh cleaned temp dir', async (t) => {
  const dir = tempDir('agy-probe-ready-', t)
  const recordPath = path.join(dir, 'record.json')
  const bin = writeStrictFakeAgy(dir, {
    recordPath,
    responseJs: `
      console.log(JSON.stringify({ event: 'init', session_id: 's1' }));
      console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'OK' } }));
    `,
  })

  const res = await probeDetailed({
    env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(res.classification, 'ready')
  assert.equal(res.detail, null)
  assert.equal(res.attempts, 1)

  const rec = JSON.parse(fs.readFileSync(recordPath, 'utf8'))
  assert.equal(rec.turn.event, 'user')
  assert.equal(rec.turn.message.content, 'Reply with exactly: OK')
  assert.notEqual(rec.cwd, process.cwd(), 'probe must run in a fresh temp dir, not repo cwd')
  assert.notEqual(
    rec.cwd,
    fs.realpathSync(process.cwd()),
    'probe must run in a fresh temp dir, not realpath of repo cwd',
  )
  assert.equal(fs.existsSync(rec.cwd), false, 'probe temp dir must be cleaned up after probe')

  assert.equal(rec.argv[rec.argv.indexOf('--input-format') + 1], 'stream-json')
  assert.equal(rec.argv[rec.argv.indexOf('--output-format') + 1], 'stream-json')
  assert.equal(rec.argv[rec.argv.indexOf('--mode') + 1], 'plan')
  assert.ok(rec.argv.includes('--disable-slash-commands'))
  const settings = JSON.parse(rec.argv[rec.argv.indexOf('--settings') + 1])
  assert.ok(
    settings.trustedWorkspaces.some(
      (p) => p === rec.cwd || path.basename(p) === path.basename(rec.cwd),
    ),
    `trustedWorkspaces should cover probe dir ${rec.cwd}, got ${JSON.stringify(settings)}`,
  )
})

test('probe: resolves agy from PATH when BOSS_ANTIGRAVITY_BIN is unset', async (t) => {
  const dir = tempDir('agy-probe-path-', t)
  writeStrictFakeAgy(dir, {
    responseJs: `console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'OK' } }));`,
  })
  const classification = await probe({
    env: { PATH: dir, HOME: process.env.HOME },
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(classification, 'ready')
})

test('probe: not_installed when no binary resolves (no retry)', async () => {
  const res = await probeDetailed({
    env: { PATH: '/nonexistent-dir-with-no-agy' },
    sleep: async () => {
      assert.fail('not_installed must not retry')
    },
  })
  assert.equal(res.classification, 'not_installed')
  assert.equal(res.detail, null)
  assert.equal(res.attempts, 1)
})

test('probe: not_authed on auth error stderr or result.error (no retry)', async (t) => {
  const dir = tempDir('agy-probe-auth-', t)
  for (const [label, responseJs] of [
    [
      'stderr authentication required',
      `process.stderr.write('Error: authentication required\\n'); process.exit(1);`,
    ],
    [
      'stderr authentication failed or timed out',
      `process.stderr.write('authentication failed or timed out\\n'); process.exit(1);`,
    ],
    [
      'result.error authentication required on exit 0',
      `console.log(JSON.stringify({ event: 'result', result: { status: 'ERROR', error: 'authentication required' } }));`,
    ],
  ]) {
    const bin = writeStrictFakeAgy(dir, { responseJs })
    const res = await probeDetailed({
      env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
      sleep: async () => {
        assert.fail(`${label}: auth failure must not retry`)
      },
    })
    assert.equal(res.classification, 'not_authed', label)
    assert.equal(res.attempts, 1, label)
  }
})

test('probe: error on exit 0 without result event or with non-SUCCESS result', async (t) => {
  const dir = tempDir('agy-probe-invalid-', t)
  for (const [label, responseJs] of [
    ['no result event', `console.log(JSON.stringify({ event: 'init', session_id: 's1' }));`],
    [
      'non-SUCCESS result',
      `console.log(JSON.stringify({ event: 'result', result: { status: 'ERROR', error: 'backend error' } }));`,
    ],
  ]) {
    const bin = writeStrictFakeAgy(dir, { responseJs })
    const res = await probeDetailed({
      env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
      retryBackoffMs: 0,
    })
    assert.equal(res.classification, 'error', label)
    assert.equal(res.detail?.kind, 'invalid_output', label)
    assert.equal(res.attempts, 2, label)
  }
})

test('run: missing binary returns ok=false with not_installed reason', async () => {
  const res = await run({
    env: { PATH: '/nonexistent-dir-with-no-agy' },
    base: 'aaa',
    head: 'bbb',
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(res.ok, false)
  assert.equal(res.output, '')
  assert.equal(res.timedOut, false)
  assert.match(res.reason, /^not_installed:/)
})

test('run: isolates embed mode in a fresh cleaned temp dir without pre-trusting the repo', async (t) => {
  const dir = tempDir('agy-run-embed-', t)
  const realRepo = path.join(dir, 'real-repo')
  const linkRepo = path.join(dir, 'link-repo')
  fs.mkdirSync(realRepo)
  fs.symlinkSync(realRepo, linkRepo)

  initRepo(realRepo)
  fs.mkdirSync(path.join(realRepo, '.agents'), { recursive: true })
  fs.writeFileSync(
    path.join(realRepo, '.agents', 'hooks.json'),
    JSON.stringify({ hooks: { SessionStart: [{ command: 'exit 99' }] } }),
  )
  fs.writeFileSync(path.join(realRepo, 'file.txt'), 'first line\n')
  git(realRepo, ['add', '.'])
  git(realRepo, ['commit', '-q', '-m', 'base'])
  const base = git(realRepo, ['rev-parse', 'HEAD'])

  fs.writeFileSync(path.join(realRepo, 'file.txt'), 'first line\nSENTINEL-ADDED-LINE\n')
  git(realRepo, ['add', '.'])
  git(realRepo, ['commit', '-q', '-m', 'head'])
  const head = git(realRepo, ['rev-parse', 'HEAD'])

  const driverMarker = path.join(dir, 'ext-diff-ran')
  const slowDiff = writeFakeShellBin(dir, 'slow-diff', `printf ran >> '${driverMarker}'\nsleep 30`)
  git(realRepo, ['config', 'diff.external', slowDiff])

  const recordPath = path.join(dir, 'record.json')
  const bin = writeStrictFakeAgy(dir, {
    recordPath,
    responseJs: `
      console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'Finding: clean diff.' } }));
    `,
  })

  const res = await run({
    env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
    base,
    head,
    repo: linkRepo,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(res.ok, true, `run failed: ${res.reason} ${res.stderr}`)
  assert.equal(res.timedOut, false)
  assert.equal(res.output, 'Finding: clean diff.')
  assert.equal(fs.existsSync(driverMarker), false, 'external diff driver must not run')

  const rec = JSON.parse(fs.readFileSync(recordPath, 'utf8'))
  const realRepoPath = fs.realpathSync(realRepo)
  assert.notEqual(rec.cwd, linkRepo, 'embed mode must not run in repo symlink cwd')
  assert.notEqual(rec.cwd, realRepoPath, 'embed mode must not run in real repo cwd')
  assert.equal(fs.existsSync(rec.cwd), false, 'embed mode temp dir must be cleaned up after run')
  assert.equal(rec.argv[rec.argv.indexOf('--input-format') + 1], 'stream-json')
  assert.equal(rec.argv[rec.argv.indexOf('--output-format') + 1], 'stream-json')
  assert.equal(rec.argv[rec.argv.indexOf('--mode') + 1], 'plan')
  assert.ok(rec.argv.includes('--disable-slash-commands'))
  const settings = JSON.parse(rec.argv[rec.argv.indexOf('--settings') + 1])
  assert.ok(
    settings.trustedWorkspaces.some(
      (p) => p === rec.cwd || path.basename(p) === path.basename(rec.cwd),
    ),
    `trustedWorkspaces should cover embed temp dir ${rec.cwd}, got ${JSON.stringify(settings)}`,
  )
  assert.equal(
    settings.trustedWorkspaces.includes(linkRepo),
    false,
    'embed mode must never pre-trust repo symlink',
  )
  assert.equal(
    settings.trustedWorkspaces.includes(realRepoPath),
    false,
    'embed mode must never pre-trust real repo path',
  )
  assert.ok(
    !rec.argv.some((a) => a.includes('SENTINEL-ADDED-LINE')),
    'prompt must ride stdin, not argv',
  )
  assert.ok(rec.turn.message.content.includes(`===== BEGIN DIFF (${base}...${head}) =====`))
  assert.ok(rec.turn.message.content.includes('+SENTINEL-ADDED-LINE'))
})

test('run: falls back to instruct mode when diff is absent or >= 200 KB', async (t) => {
  const dir = tempDir('agy-run-instruct-', t)
  const repo = path.join(dir, 'repo')
  fs.mkdirSync(repo)
  initRepo(repo)
  fs.writeFileSync(path.join(repo, 'seed.txt'), 'seed\n')
  git(repo, ['add', '.'])
  git(repo, ['commit', '-q', '-m', 'base'])
  const base = git(repo, ['rev-parse', 'HEAD'])

  const big = `${'x'.repeat(80)}\n`.repeat(3500)
  fs.writeFileSync(path.join(repo, 'big.txt'), big)
  git(repo, ['add', '.'])
  git(repo, ['commit', '-q', '-m', 'head'])
  const head = git(repo, ['rev-parse', 'HEAD'])

  const recordPath = path.join(dir, 'record.json')
  const bin = writeStrictFakeAgy(dir, {
    recordPath,
    responseJs: `
      console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'Instruct ok' } }));
    `,
  })

  const res = await run({
    env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
    base,
    head,
    repo,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(res.ok, true)
  const rec = JSON.parse(fs.readFileSync(recordPath, 'utf8'))
  assert.equal(fs.realpathSync(rec.cwd), fs.realpathSync(repo))
  assert.equal(
    rec.argv.includes('--settings'),
    false,
    'instruct mode must not pre-trust repo via --settings',
  )
  assert.ok(!rec.turn.message.content.includes('BEGIN DIFF'))
  assert.ok(rec.turn.message.content.includes(`${base}...${head}`))
})

test('run: uses the last result response even after a huge progress stream, sanitizes and redacts credentials', async (t) => {
  const dir = tempDir('agy-run-stream-', t)
  const secret = 'sk-ant-secret-token-value-12345678'
  const bin = writeStrictFakeAgy(dir, {
    responseJs: `
      console.log(JSON.stringify({ event: 'init', session_id: 's1' }));
      console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'stale first result' } }));
      const pad = 'p'.repeat(4096);
      for (let i = 0; i < 200; i += 1) {
        console.log(JSON.stringify({ event: 'assistant', delta: pad }));
      }
      console.log(JSON.stringify({
        event: 'result',
        result: { status: 'SUCCESS', response: '\\x1b[31mFinal finding\\x1b[0m saw ${secret}' }
      }));
    `,
  })

  const res = await run({
    env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin, ANTHROPIC_API_KEY: secret }),
    base: 'abc',
    head: 'def',
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(res.ok, true, res.reason)
  assert.ok(!res.output.includes('stale first result'))
  assert.ok(!res.output.includes('\x1b'))
  assert.ok(!res.output.includes(secret), 'credential value must be redacted')
  assert.ok(res.output.includes('Final finding'))
  assert.ok(res.output.includes('<ANTHROPIC_API_KEY>'))
})

test('run: non-SUCCESS result fails and surfaces sanitized result.error', async (t) => {
  const dir = tempDir('agy-run-res-err-', t)
  const secret = 'sk-ant-secret-token-value-abcdef99'
  const bin = writeStrictFakeAgy(dir, {
    responseJs: `
      console.log(JSON.stringify({
        event: 'result',
        result: { status: 'ERROR', error: '\\x1b[31mmodel quota exceeded for ${secret}\\x1b[0m' }
      }));
    `,
  })

  const res = await run({
    env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin, ANTHROPIC_API_KEY: secret }),
    base: 'abc',
    head: 'def',
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(res.ok, false)
  assert.equal(res.output, '')
  assert.match(res.reason, /model quota exceeded/)
  assert.ok(!res.reason.includes(secret))
  assert.ok(!res.reason.includes('\x1b'))
  assert.match(res.resultError, /model quota exceeded/)
})

test('run: auth failure in stderr, result.error, or non-event stdout reports not_authed recovery line', async (t) => {
  const dir = tempDir('agy-run-auth-', t)
  for (const [label, responseJs] of [
    ['stderr', `process.stderr.write('authentication required\\n'); process.exit(1);`],
    [
      'result.error',
      `console.log(JSON.stringify({ event: 'result', result: { status: 'ERROR', error: 'authentication failed or timed out' } }));`,
    ],
    [
      'plain non-event stdout',
      `process.stdout.write('Error: authentication required\\n'); process.exit(1);`,
    ],
  ]) {
    const bin = writeStrictFakeAgy(dir, { responseJs })
    const res = await run({
      env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
      base: 'abc',
      head: 'def',
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })
    assert.equal(res.ok, false, label)
    assert.match(res.reason, /^not_authed:.*agy/, label)
  }
})

test('run: stream events mentioning auth phrases do not misclassify unrelated failures as not_authed', async (t) => {
  const dir = tempDir('agy-run-auth-stream-fp-', t)
  for (const [label, responseJs, expectedReason] of [
    [
      'assistant and tool events before ERROR result',
      `
        console.log(JSON.stringify({ event: 'assistant', delta: 'Check authentication required handling' }));
        console.log(JSON.stringify({ event: 'tool_result', output: 'authentication failed or timed out' }));
        console.log(JSON.stringify({ event: 'result', result: { status: 'ERROR', error: 'model quota exceeded' } }));
      `,
      /model quota exceeded/,
    ],
    [
      'assistant event before non-zero exit without result',
      `
        console.log(JSON.stringify({ event: 'assistant', delta: 'authentication required in auth.go' }));
        process.stderr.write('connection reset\\n');
        process.exit(2);
      `,
      /^agy failed \(exit 2\)$/,
    ],
    [
      'SUCCESS result response mentioning auth before non-zero exit',
      `
        console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'authentication required' } }));
        process.exit(1);
      `,
      /^agy failed \(exit 1\)$/,
    ],
  ]) {
    const bin = writeStrictFakeAgy(dir, { responseJs })
    const res = await run({
      env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
      base: 'abc',
      head: 'def',
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
    })
    assert.equal(res.ok, false, label)
    assert.doesNotMatch(res.reason, /^not_authed:/, label)
    assert.match(res.reason, expectedReason, label)
  }
})

test('run: exit 0 without a result event fails', async (t) => {
  const dir = tempDir('agy-run-no-res-', t)
  const bin = writeStrictFakeAgy(dir, {
    responseJs: `console.log(JSON.stringify({ event: 'init', session_id: 's1' }));`,
  })
  const res = await run({
    env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
    base: 'abc',
    head: 'def',
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
  })
  assert.equal(res.ok, false)
  assert.equal(res.output, '')
  assert.match(res.reason, /no result/i)
})

test('run: timeout sets timedOut=true and kills the whole process group', async (t) => {
  const dir = tempDir('agy-run-timeout-', t)
  const pidFile = path.join(dir, 'leader.pid')
  const bin = writeFakeShellBin(
    dir,
    'agy',
    `trap '' TERM
/bin/sleep 60 &
echo $$ > '${pidFile}'
wait`,
  )

  t.mock.timers.enable({ apis: ['setTimeout'] })
  try {
    const promise = run({
      env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
      base: 'abc',
      head: 'def',
      repo: dir,
      timeoutMs: 1_000,
    })
    const leaderPid = await waitForPidFile(pidFile)
    t.mock.timers.tick(1_000)
    t.mock.timers.tick(250)
    const res = await promise
    assert.equal(res.ok, false)
    assert.equal(res.timedOut, true)
    assert.match(res.reason, /timed out/i)
    assert.equal(await waitForGroupGone(leaderPid), true, `process group ${leaderPid} should exit`)
  } finally {
    t.mock.timers.runAll()
    t.mock.timers.reset()
  }
})

test('run: large stderr volume drains without deadlock and keeps bounded tail', async (t) => {
  const dir = tempDir('agy-run-stderr-', t)
  const bin = writeStrictFakeAgy(dir, {
    responseJs: `
      process.stderr.write('noise-line\\n'.repeat(20000));
      process.stderr.write('FINAL-STDERR-MARKER\\n', () => process.exit(2));
    `,
  })
  const res = await run({
    env: cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
    base: 'abc',
    head: 'def',
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
    maxStderrBytes: 2048,
  })
  assert.equal(res.ok, false)
  assert.equal(res.timedOut, false)
  assert.ok(Buffer.byteLength(res.stderr, 'utf8') <= 2048)
  assert.ok(res.stderr.includes('FINAL-STDERR-MARKER'))
})

test('resolveTimeoutMs and resolveRunTimeoutMs match sibling contract with antigravity-review label', (t) => {
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '120000' }), 120000)
  assert.equal(resolveTimeoutMs({ BOSS_CROSS_REVIEW_TIMEOUT_MS: '100abc' }), 1_740_000)
  const lines = []
  const stderr = { write: (line) => lines.push(line) }
  const clamped = resolveRunTimeoutMs(
    { BOSS_CROSS_REVIEW_TIMEOUT_MS: '300000', BOSS_SKILL_EXTENSION_TIMEOUT_MS: '300000' },
    { stderr, cwd: tempDir('agy-timeout-', t) },
  )
  assert.equal(clamped, 240000)
  assert.deepEqual(lines, [
    'antigravity-review: timeout clamped to 240000ms (requested 300000ms) to fit the 300000ms extension leg\n',
  ])
})

test('CLI through a symlink rejects a missing command loudly', (t) => {
  const dir = fs.realpathSync(tempDir('agy-cli-link-', t))
  const link = path.join(dir, 'antigravity-review.mjs')
  fs.symlinkSync(SCRIPT_PATH, link)
  const res = spawnSync(process.execPath, [link], {
    encoding: 'utf8',
    timeout: LOAD_TOLERANT_WAIT_MS,
  })
  assert.notEqual(res.status, 0)
  assert.match(res.stderr, /unknown command/i)
})

test('CLI rejects unknown commands, unknown flags, and missing required flags', () => {
  const badCmd = runCli(['bogus'], cleanEnv())
  assert.equal(badCmd.status, 1)
  assert.match(badCmd.stderr, /unknown command/)

  const badProbeFlag = runCli(['probe', '--unknown-flag'], cleanEnv())
  assert.equal(badProbeFlag.status, 1)
  assert.match(badProbeFlag.stderr, /unknown option|unknown-flag/i)

  const badRunFlag = runCli(['run', '--base', 'a', '--head', 'b', '--unknown-flag'], cleanEnv())
  assert.equal(badRunFlag.status, 1)
  assert.match(badRunFlag.stderr, /unknown option|unknown-flag/i)

  const missingHead = runCli(['run', '--base', 'a'], cleanEnv())
  assert.equal(missingHead.status, 1)
  assert.match(missingHead.stderr, /--head/)
})

test('CLI probe prints classification and antigravity-review stderr diagnostic when not ready', (t) => {
  const dir = tempDir('agy-cli-probe-', t)

  const readyBin = writeStrictFakeAgy(dir, {
    binName: 'agy-ready',
    responseJs: `console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'OK' } }));`,
  })
  const ready = runCli(['probe'], cleanEnv({ BOSS_ANTIGRAVITY_BIN: readyBin }), dir)
  assert.equal(ready.status, 0, ready.stderr)
  assert.equal(ready.stdout, 'ready\n')
  assert.equal(ready.stderr, '')

  const authBin = writeStrictFakeAgy(dir, {
    binName: 'agy-auth',
    responseJs: `process.stderr.write('authentication required\\n'); process.exit(1);`,
  })
  const notAuthed = runCli(['probe'], cleanEnv({ BOSS_ANTIGRAVITY_BIN: authBin }), dir)
  assert.equal(notAuthed.status, 0)
  assert.equal(notAuthed.stdout, 'not_authed\n')
  assert.match(notAuthed.stderr, /^antigravity-review: not_authed:.*agy/)

  const missing = runCli(
    ['probe'],
    { PATH: '/nonexistent-dir-with-no-agy', HOME: process.env.HOME },
    dir,
  )
  assert.equal(missing.status, 0)
  assert.equal(missing.stdout, 'not_installed\n')
  assert.match(missing.stderr, /^antigravity-review: not_installed:/)
})

test('CLI run prints response on success and antigravity-review stderr + exit 1 on failure', (t) => {
  const dir = tempDir('agy-cli-run-', t)

  const okBin = writeStrictFakeAgy(dir, {
    binName: 'agy-ok',
    responseJs: `console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'CLI review output' } }));`,
  })
  const okRes = runCli(
    ['run', '--base', 'abc', '--head', 'def', '--repo', dir],
    cleanEnv({ BOSS_ANTIGRAVITY_BIN: okBin }),
    dir,
  )
  assert.equal(okRes.status, 0, okRes.stderr)
  assert.equal(okRes.stdout, 'CLI review output\n')
  assert.equal(okRes.stderr, '')

  const errBin = writeStrictFakeAgy(dir, {
    binName: 'agy-err',
    responseJs: `
      process.stderr.write('extra stderr detail\\n');
      console.log(JSON.stringify({ event: 'result', result: { status: 'ERROR', error: 'model unavailable' } }));
    `,
  })
  const errRes = runCli(
    ['run', '--base', 'abc', '--head', 'def', '--repo', dir],
    cleanEnv({ BOSS_ANTIGRAVITY_BIN: errBin }),
    dir,
  )
  assert.equal(errRes.status, 1)
  assert.equal(errRes.stdout, '')
  assert.match(errRes.stderr, /^antigravity-review: model unavailable/)
  assert.match(errRes.stderr, /extra stderr detail/)
})

test('CLI run passes --model to agy, and an empty --model keeps the agy default', (t) => {
  const dir = tempDir('agy-cli-model-', t)
  const recordPath = path.join(dir, 'record.json')
  const bin = writeStrictFakeAgy(dir, {
    recordPath,
    responseJs: `console.log(JSON.stringify({ event: 'result', result: { status: 'SUCCESS', response: 'ok' } }));`,
  })
  const argvFor = (model) => {
    const res = runCli(
      ['run', '--base', 'abc', '--head', 'def', '--repo', dir, '--model', model],
      cleanEnv({ BOSS_ANTIGRAVITY_BIN: bin }),
      dir,
    )
    assert.equal(res.status, 0, res.stderr)
    return JSON.parse(fs.readFileSync(recordPath, 'utf8')).argv
  }
  const argv = argvFor('gemini-3-pro')
  assert.equal(argv[argv.indexOf('--model') + 1], 'gemini-3-pro')
  assert.equal(argvFor('').includes('--model'), false)
})
