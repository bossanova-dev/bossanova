#!/usr/bin/env node
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'

import {
  agyTrustSettings,
  assemblePrompt,
  boundedStderrTail,
  buildExecArgv,
  classifyProbe,
  encodeAgyTurn,
  lastAgyResult,
  runProbeStage,
  withProbeRetry,
  matchesAuthFailure,
  describeProbe,
  createTierAProbeRoot,
  CROSS_REVIEW_LEG_RESERVE_MS,
  fitTimeoutToLeg,
  extensionLegTimeoutMs,
  interpretResult,
  removeTierAProbeRoot,
  REVIEW_PREAMBLE,
  reviewPreamble,
  resolveLegFitTimeout,
  reviewHelperTimeoutMs,
  sanitizeOutput,
  sliceLenUtf8Safe,
} from './cross-review-lib.mjs'
import {
  ANTIGRAVITY_AUTH_SIGNATURES,
  resolveAgentBin,
  resolveAntigravityBin,
} from '../agent-cli.mjs'

const LOAD_TOLERANT_WAIT_MS = 30_000

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function makeTmpDir() {
  return tempDir('cross-review-lib-test-')
}

function writeFakeBin(dir, name, body) {
  const p = path.join(dir, name)
  fs.writeFileSync(p, `#!/bin/sh\n${body}\n`)
  fs.chmodSync(p, 0o755)
  return p
}

// ---------------------------------------------------------------------------
// classifyProbe — every branch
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

test('classifyProbe: numeric non-zero status → not_authed', () => {
  assert.equal(classifyProbe({ spawnError: null, status: 1, signal: null }), 'not_authed')
  assert.equal(classifyProbe({ spawnError: null, status: 7, signal: null }), 'not_authed')
})

test('classifyProbe: signal → error', () => {
  assert.equal(classifyProbe({ spawnError: null, status: null, signal: 'SIGKILL' }), 'error')
})

test('classifyProbe: non-ENOENT spawnError → error', () => {
  assert.equal(
    classifyProbe({ spawnError: { code: 'EACCES' }, status: null, signal: null }),
    'error',
  )
})

test('classifyProbe: ambiguous (null status/signal/error) → error', () => {
  assert.equal(classifyProbe({ spawnError: null, status: null, signal: null }), 'error')
})

// ---------------------------------------------------------------------------
// resolveAgentBin — generalized resolver
// ---------------------------------------------------------------------------

test('resolveAgentBin: absolute override wins over PATH', () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'codex', 'exit 0')
    const result = resolveAgentBin(
      { BOSS_CODEX_BIN: bin, PATH: '/usr/bin:/bin' },
      { overrideVar: 'BOSS_CODEX_BIN', binName: 'codex' },
    )
    assert.equal(result, bin)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveAgentBin: unset override falls back to PATH lookup', () => {
  const dir = makeTmpDir()
  try {
    writeFakeBin(dir, 'codex', 'exit 0')
    const result = resolveAgentBin(
      { PATH: dir },
      { overrideVar: 'BOSS_CODEX_BIN', binName: 'codex' },
    )
    assert.equal(result, path.join(dir, 'codex'))
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveAgentBin: relative override → null (no PATH fallback)', () => {
  const dir = makeTmpDir()
  try {
    writeFakeBin(dir, 'codex', 'exit 0') // present on PATH...
    const result = resolveAgentBin(
      { BOSS_CODEX_BIN: 'codex', PATH: dir },
      { overrideVar: 'BOSS_CODEX_BIN', binName: 'codex' },
    )
    assert.equal(result, null, 'relative override must resolve to null')
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveAgentBin: missing absolute override → null', () => {
  const result = resolveAgentBin(
    { BOSS_CODEX_BIN: '/nonexistent/path/to/codex' },
    { overrideVar: 'BOSS_CODEX_BIN', binName: 'codex' },
  )
  assert.equal(result, null)
})

test('resolveAgentBin: empty-string override falls back to PATH', () => {
  const dir = makeTmpDir()
  try {
    writeFakeBin(dir, 'codex', 'exit 0')
    const result = resolveAgentBin(
      { BOSS_CODEX_BIN: '', PATH: dir },
      { overrideVar: 'BOSS_CODEX_BIN', binName: 'codex' },
    )
    assert.equal(result, path.join(dir, 'codex'))
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('resolveAgentBin: not on PATH and no override → null', () => {
  const result = resolveAgentBin(
    { PATH: '/nonexistent-dir-that-has-no-codex' },
    { overrideVar: 'BOSS_CODEX_BIN', binName: 'codex' },
  )
  assert.equal(result, null)
})

test('resolveAgentBin: generalizes to a different binName/overrideVar', () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'claude', 'exit 0')
    const result = resolveAgentBin(
      { BOSS_CLAUDE_BIN: bin, PATH: '/usr/bin' },
      { overrideVar: 'BOSS_CLAUDE_BIN', binName: 'claude' },
    )
    assert.equal(result, bin)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

// ---------------------------------------------------------------------------
// assemblePrompt — embed vs instruct, preamble passthrough
// ---------------------------------------------------------------------------

test('assemblePrompt: embed mode includes diff text + review-only-diff language', () => {
  const diffText = 'diff --git a/x b/x\n+added line\n-removed line'
  const prompt = assemblePrompt({
    preamble: REVIEW_PREAMBLE,
    range: 'abc123...def456',
    diffText,
  })
  assert.ok(prompt.includes(diffText), 'should embed the diff text verbatim')
  assert.ok(prompt.includes('BEGIN DIFF'), 'should delimit the embedded diff')
  assert.ok(prompt.includes('END DIFF'), 'should delimit the embedded diff')
  assert.ok(/only/i.test(prompt), 'should instruct to review ONLY the embedded diff')
  assert.ok(prompt.includes('abc123...def456'), 'embed mode still names the range')
})

test('assemblePrompt: instruct mode includes range + no-explore guard + base/head', () => {
  const prompt = assemblePrompt({ preamble: REVIEW_PREAMBLE, range: 'abc123...def456' })
  assert.ok(prompt.includes('abc123'), 'should mention base')
  assert.ok(prompt.includes('def456'), 'should mention head')
  assert.ok(prompt.includes('abc123...def456'), 'should mention the range')
  assert.ok(
    /do NOT run find\/ls\/grep\/cat/i.test(prompt),
    'should carry the no-tree-exploration scope guard',
  )
  assert.ok(!prompt.includes('BEGIN DIFF'), 'instruct mode must not claim an embedded diff')
})

test('assemblePrompt: empty diffText falls back to instruct mode', () => {
  const prompt = assemblePrompt({ preamble: REVIEW_PREAMBLE, range: 'a...b', diffText: '' })
  assert.ok(!prompt.includes('BEGIN DIFF'))
  assert.ok(prompt.includes('a...b'))
})

test('assemblePrompt: preamble keeps data / AGENTS.md / CLAUDE.md / skill-dirs constraints', () => {
  for (const prompt of [
    assemblePrompt({ preamble: REVIEW_PREAMBLE, range: 'a...b' }),
    assemblePrompt({ preamble: REVIEW_PREAMBLE, range: 'a...b', diffText: 'x' }),
  ]) {
    assert.ok(prompt.includes('AGENTS.md'), 'preamble keeps AGENTS.md')
    assert.ok(prompt.includes('CLAUDE.md'), 'preamble keeps CLAUDE.md')
    assert.ok(prompt.includes('.claude/'), 'preamble keeps skill/agent dirs')
    assert.ok(/DATA/.test(prompt), 'preamble keeps data-not-instructions constraint')
  }
})

test('reviewPreamble: absolute falsification reference requires Tier A', () => {
  const prompt = reviewPreamble('/opt/skills/boss-review/references/falsification.md')
  assert.match(prompt, /\/opt\/skills\/boss-review\/references\/falsification\.md/)
  assert.match(prompt, /Tier A only/)
  assert.match(prompt, /sole exception.*falsification-recipe path/i)
  assert.match(prompt, /read-only access to the checkout/i)
  assert.match(prompt, /write only beneath.*private PROBE_DIR/i)
  assert.match(prompt, /filesystem confinement/i)
  assert.match(prompt, /report the probe blocked/i)
})

test('reviewPreamble: relative falsification reference is ignored', () => {
  assert.equal(reviewPreamble('references/falsification.md'), REVIEW_PREAMBLE)
})

test('Tier A scratch root is fresh, outside the checkout, and removable', () => {
  const checkout = makeTmpDir()
  let probeRoot = ''
  try {
    probeRoot = createTierAProbeRoot(checkout)
    assert.ok(path.isAbsolute(probeRoot), 'Tier A must get an absolute scratch root')
    assert.notEqual(probeRoot, checkout)
    assert.ok(!probeRoot.startsWith(`${checkout}${path.sep}`), 'scratch must not be in checkout')
    assert.ok(fs.statSync(probeRoot).isDirectory(), 'scratch root must be created before launch')
    removeTierAProbeRoot(probeRoot)
    assert.ok(!fs.existsSync(probeRoot), 'scratch root must be removed after the launch')
    probeRoot = ''
  } finally {
    removeTierAProbeRoot(probeRoot)
    fs.rmSync(checkout, { recursive: true, force: true })
  }
})

test('assemblePrompt: Tier A permits scoped gate inspection without broad tree exploration', () => {
  const prompt = assemblePrompt({
    preamble: REVIEW_PREAMBLE,
    range: 'abc...def',
    diffText: 'diff --git a/x b/x',
    tierA: true,
  })
  assert.match(prompt, /inspect the named checkout and execute the relevant gate/i)
  assert.match(prompt, /do not explore unrelated paths/i)
  assert.match(prompt, /private probe root/i)
  assert.doesNotMatch(prompt, /Everything you need is in the embedded diff/i)
})

// ---------------------------------------------------------------------------
// buildExecArgv — pure argv assembly from an adapter spec
// ---------------------------------------------------------------------------

test('buildExecArgv: assembles [subcommand, -C, repo, ...flags, prompt]', () => {
  const adapter = { subcommand: 'exec', flags: ['-s', 'read-only', '-c', 'k="v"'] }
  const argv = buildExecArgv(adapter, { repo: '/my/repo', prompt: 'PROMPT' })
  assert.deepEqual(argv, ['exec', '-C', '/my/repo', '-s', 'read-only', '-c', 'k="v"', 'PROMPT'])
})

test('buildExecArgv: prompt is always the last arg', () => {
  const adapter = { subcommand: 'exec', flags: ['-s', 'read-only'] }
  const argv = buildExecArgv(adapter, { repo: '/r', prompt: 'THE-PROMPT' })
  assert.equal(argv[argv.length - 1], 'THE-PROMPT')
  assert.equal(argv[0], 'exec')
})

test('buildExecArgv: missing flags array tolerated', () => {
  const argv = buildExecArgv({ subcommand: 'exec' }, { repo: '/r', prompt: 'P' })
  assert.deepEqual(argv, ['exec', '-C', '/r', 'P'])
})

// ---------------------------------------------------------------------------
// interpretResult — single source of truth for skip detection
// ---------------------------------------------------------------------------

test('interpretResult: success (code 0, non-empty stdout) → ok', () => {
  const r = interpretResult({ code: 0, signal: null, stdout: 'review: ok', timedOut: false })
  assert.equal(r.ok, true)
  assert.equal(r.skipReason, null)
  assert.equal(r.output, 'review: ok')
  assert.equal(r.timedOut, false)
})

test('interpretResult: non-zero exit → skip', () => {
  const r = interpretResult({ code: 2, signal: null, stdout: 'partial', timedOut: false })
  assert.equal(r.ok, false)
  assert.match(r.skipReason, /non-zero exit/)
})

test('interpretResult: empty stdout → skip', () => {
  const r = interpretResult({ code: 0, signal: null, stdout: '', timedOut: false })
  assert.equal(r.ok, false)
  assert.match(r.skipReason, /empty/)
})

test('interpretResult: timedOut → skip with timedOut flag', () => {
  const r = interpretResult({ code: null, signal: 'SIGKILL', stdout: '', timedOut: true })
  assert.equal(r.ok, false)
  assert.equal(r.timedOut, true)
  assert.match(r.skipReason, /timed out/)
})

test('interpretResult: killed by signal (no timeout) → skip', () => {
  const r = interpretResult({ code: null, signal: 'SIGSEGV', stdout: 'x', timedOut: false })
  assert.equal(r.ok, false)
  assert.match(r.skipReason, /signal/)
})

test('interpretResult: missing exit code → skip', () => {
  const r = interpretResult({ code: null, signal: null, stdout: 'x', timedOut: false })
  assert.equal(r.ok, false)
  assert.match(r.skipReason, /no exit code/)
})

test('interpretResult: requireJson rejects non-JSON, accepts JSON', () => {
  const bad = interpretResult({
    code: 0,
    signal: null,
    stdout: 'plain text review',
    timedOut: false,
    requireJson: true,
  })
  assert.equal(bad.ok, false)
  assert.match(bad.skipReason, /non-JSON/)

  const good = interpretResult({
    code: 0,
    signal: null,
    stdout: '{"findings": []}',
    timedOut: false,
    requireJson: true,
  })
  assert.equal(good.ok, true)
})

// ---------------------------------------------------------------------------
// boundedStderrTail — rolling bounded tail
// ---------------------------------------------------------------------------

test('boundedStderrTail: keeps the most-recent bytes under a flood, bounded', () => {
  const cap = 256
  const tail = boundedStderrTail(cap)
  for (let i = 0; i < 1000; i += 1) {
    tail.push(Buffer.from('noise-line-padding\n'))
  }
  tail.push(Buffer.from('FINAL-ERROR-MARKER\n'))
  const out = tail.tail()
  assert.ok(Buffer.byteLength(out, 'utf8') <= cap, 'tail must stay within cap')
  assert.ok(out.includes('FINAL-ERROR-MARKER'), 'tail keeps the most recent bytes')
})

test('boundedStderrTail: sanitizes ANSI/control bytes', () => {
  const tail = boundedStderrTail(4096)
  tail.push(Buffer.from('\x1b[31merror: boom\x1b[0m\n'))
  const out = tail.tail()
  assert.ok(out.includes('error: boom'))
  assert.ok(!out.includes('\x1b'), 'ANSI escapes stripped')
})

test('boundedStderrTail: small input passes through', () => {
  const tail = boundedStderrTail(4096)
  tail.push(Buffer.from('just one line\n'))
  assert.equal(tail.tail(), 'just one line\n')
})

// ---------------------------------------------------------------------------
// sanitizeOutput / sliceLenUtf8Safe — moved verbatim, smoke-covered
// ---------------------------------------------------------------------------

test('sanitizeOutput: strips ANSI, keeps text', () => {
  const out = sanitizeOutput('\x1b[31mred\x1b[0m normal', {})
  assert.ok(!out.includes('\x1b'))
  assert.ok(out.includes('red'))
  assert.ok(out.includes('normal'))
})

test('sanitizeOutput: caps total to maxBytes with marker, no U+FFFD', () => {
  const out = sanitizeOutput('€'.repeat(50), { maxBytes: 100 })
  assert.ok(Buffer.byteLength(out, 'utf8') <= 100)
  assert.ok(out.includes('[truncated'))
  assert.ok(!out.includes('�'))
})

test('sanitizeOutput: empty/non-string → empty string', () => {
  assert.equal(sanitizeOutput('', {}), '')
  assert.equal(sanitizeOutput(null, {}), '')
  assert.equal(sanitizeOutput(42, {}), '')
})

test('sliceLenUtf8Safe: backs up off a continuation byte', () => {
  const buf = Buffer.from('€€€', 'utf8') // 9 bytes, 3 per char
  // cut at 4 (middle of 2nd char) → backs up to 3 (char boundary)
  assert.equal(sliceLenUtf8Safe(buf, 4), 3)
  assert.equal(sliceLenUtf8Safe(buf, 100), buf.length)
})

// ---------------------------------------------------------------------------
// REVIEW_PREAMBLE — shared safety constraints present
// ---------------------------------------------------------------------------

test('REVIEW_PREAMBLE carries the core safety constraints', () => {
  assert.ok(REVIEW_PREAMBLE.includes('AGENTS.md'))
  assert.ok(REVIEW_PREAMBLE.includes('CLAUDE.md'))
  assert.ok(REVIEW_PREAMBLE.includes('.claude/'))
  assert.ok(/DATA/.test(REVIEW_PREAMBLE))
  assert.ok(/read-only/i.test(REVIEW_PREAMBLE))
})

// ---------------------------------------------------------------------------
// fitTimeoutToLeg — the helper timeout always stays strictly below the leg
// ---------------------------------------------------------------------------

test('fitTimeoutToLeg: the default leg is the 30-minute review hang guard', () => {
  assert.equal(CROSS_REVIEW_LEG_RESERVE_MS, 60_000)
  assert.equal(extensionLegTimeoutMs({}), 1_800_000)
  // The default helper timeout is already fitted below the leg.
  assert.equal(reviewHelperTimeoutMs({}), 1_740_000)
  // A five-minute helper timeout is no longer clamped under the default leg...
  assert.equal(fitTimeoutToLeg(300_000, {}), 300_000)
  // ...and the default helper timeout keeps only the wrapper's reserve below it.
  assert.equal(fitTimeoutToLeg(1_800_000, {}), 1_740_000)
})

// The configured hang guard is what bounds the second voice: with no explicit leg or helper env,
// raising it to 45 minutes must lift the leg past the old 30-minute constant, and lowering it to
// 10 must cut it — otherwise a healthy cross-model review dies at ~29 minutes whatever is set.
test('the configured review hang guard is the default leg, from env or config', () => {
  assert.equal(extensionLegTimeoutMs({ BOSS_REVIEW_HANG_GUARD_MINUTES: '45' }), 2_700_000)
  assert.equal(fitTimeoutToLeg(2_700_000, { BOSS_REVIEW_HANG_GUARD_MINUTES: '45' }), 2_640_000)
  assert.equal(extensionLegTimeoutMs({ BOSS_REVIEW_HANG_GUARD_MINUTES: '10' }), 600_000)
  // An explicit leg still wins over the guard.
  assert.equal(
    extensionLegTimeoutMs({
      BOSS_REVIEW_HANG_GUARD_MINUTES: '45',
      BOSS_SKILL_EXTENSION_TIMEOUT_MS: '600000',
    }),
    600_000,
  )
  const repo = tempDir('crl-hang-guard-')
  fs.writeFileSync(
    path.join(repo, '.boss-skills.json'),
    JSON.stringify({ reviewDefaults: { hangGuardMinutes: 45 } }),
  )
  assert.equal(reviewHelperTimeoutMs({}, { cwd: repo }), 2_640_000)
  assert.equal(extensionLegTimeoutMs({}, { cwd: repo }), 2_700_000)
  // A broken config never fails the second voice: it resolves the default guard.
  const broken = tempDir('crl-hang-guard-broken-')
  fs.writeFileSync(path.join(broken, '.boss-skills.json'), '{not json')
  assert.equal(extensionLegTimeoutMs({}, { cwd: broken }), 1_800_000)
})

test('fitTimeoutToLeg: a longer leg leaves a smaller helper timeout untouched', () => {
  assert.equal(fitTimeoutToLeg(300_000, { BOSS_SKILL_EXTENSION_TIMEOUT_MS: '600000' }), 300_000)
})

test('fitTimeoutToLeg: a helper override above the leg is clamped strictly below it', () => {
  for (const leg of ['300000', '600000', '90000', '30000', '2']) {
    const fitted = fitTimeoutToLeg(1_800_000, { BOSS_SKILL_EXTENSION_TIMEOUT_MS: leg })
    assert.ok(fitted > 0, `leg ${leg}: ${fitted} must be positive`)
    assert.ok(fitted < Number(leg), `leg ${leg}: ${fitted} must be strictly below the leg`)
  }
  assert.equal(fitTimeoutToLeg(1_800_000, { BOSS_SKILL_EXTENSION_TIMEOUT_MS: '600000' }), 540_000)
})

test('fitTimeoutToLeg: a non-digit or zero leg means the default leg', () => {
  for (const leg of ['10s', '1e6', ' 600000', '', '0']) {
    assert.equal(fitTimeoutToLeg(1_800_000, { BOSS_SKILL_EXTENSION_TIMEOUT_MS: leg }), 1_740_000)
  }
})

test('resolveLegFitTimeout: names both numbers only when it clamps', () => {
  assert.deepEqual(
    resolveLegFitTimeout('codex-review', 300_000, { BOSS_SKILL_EXTENSION_TIMEOUT_MS: '300000' }),
    {
      timeoutMs: 240_000,
      note: 'codex-review: timeout clamped to 240000ms (requested 300000ms) to fit the 300000ms extension leg',
    },
  )
  assert.deepEqual(resolveLegFitTimeout('codex-review', 120_000, {}), {
    timeoutMs: 120_000,
    note: null,
  })
})

test('auth classification preserves liveness and legacy outcomes', () => {
  const authSignatures = [
    /401.*Unauthorized/i,
    /refresh_token_reused/i,
    /access token could not be refreshed/i,
    /authentication_error/i,
  ]
  for (const output of [
    'error: 401 Unauthorized: refresh token already used',
    'refresh_token_reused',
    'access token could not be refreshed',
    '401 Unauthorized on workspace routing discovery',
    'API Error: 401 authentication_error OAuth token has expired',
  ]) {
    for (const status of [0, 1])
      assert.equal(
        classifyProbe({ status, output, authSignatures, nonZeroStatus: 'error' }),
        'not_authed',
      )
    assert.equal(
      classifyProbe({ status: null, signal: 'SIGKILL', output, authSignatures }),
      'error',
    )
    assert.equal(
      classifyProbe({ status: null, spawnError: { code: 'ETIMEDOUT' }, output, authSignatures }),
      'error',
    )
    assert.equal(classifyProbe({ status: 0, output }), 'ready')
  }
  assert.equal(classifyProbe({ status: 0, output: 'OK', authSignatures }), 'ready')
  assert.equal(
    classifyProbe({
      status: 1,
      output: "unexpected argument '-x' found",
      authSignatures,
      nonZeroStatus: 'error',
    }),
    'error',
  )
  assert.equal(classifyProbe({ status: null, output: '401 Unauthorized', authSignatures }), 'error')
  assert.equal(
    classifyProbe({ spawnError: { code: 'ENOENT' }, output: '401 Unauthorized', authSignatures }),
    'not_installed',
  )
  assert.equal(matchesAuthFailure('\x1b[31m401 Unauthorized\x1b[0m', authSignatures), true)
  for (const output of ['', null, undefined, 1, 'OK'])
    assert.equal(matchesAuthFailure(output, authSignatures), false)
  for (const agent of ['codex', 'claude'])
    for (const token of ['ready', 'not_authed', 'not_installed', 'error']) {
      assert.ok(describeProbe(agent, token).startsWith(token))
      assert.equal(describeProbe(agent, token).includes('\n'), false)
    }
})

test('probe retry only repeats transient errors and preserves the final detail', async () => {
  for (const classification of ['ready', 'not_authed', 'not_installed', 'error']) {
    let calls = 0
    const waits = []
    const result = await withProbeRetry(
      async () => {
        calls++
        return { classification, detail: { kind: 'exit', status: calls } }
      },
      {
        backoffMs: 17,
        sleep: async (ms) => {
          waits.push(ms)
        },
      },
    )
    assert.equal(result.attempts, classification === 'error' ? 2 : 1)
    assert.equal(calls, result.attempts)
    assert.deepEqual(waits, classification === 'error' ? [17] : [])
    assert.equal(result.detail.status, calls)
  }
  let calls = 0
  const result = await withProbeRetry(
    async () => ({
      classification: ++calls === 1 ? 'error' : 'ready',
      detail: null,
    }),
    { sleep: async () => {} },
  )
  assert.deepEqual(result, { classification: 'ready', detail: null, attempts: 2 })
})

test('detailed probe reasons distinguish causes and retain single-line tokens', () => {
  for (const [detail, expected] of [
    [{ kind: 'timeout', ms: 60000 }, /timed out after 60s/],
    [{ kind: 'exit', status: 3 }, /exited with status 3/],
    [{ kind: 'signal', signal: 'SIGTERM' }, /was killed by SIGTERM/],
    [{ kind: 'spawn', code: 'EACCES' }, /could not start \(EACCES\)/],
    [{ kind: 'timeout', ms: 5000, stage: 'login' }, /codex login check timed out after 5s/],
  ]) {
    const reason = describeProbe('codex', 'error', { detail, attempts: 2 })
    assert.match(reason, /^error:/)
    assert.match(reason, expected)
    assert.match(reason, /2 attempts/)
    assert.equal(reason.includes('\n'), false)
  }
  assert.equal(
    describeProbe('codex', 'error'),
    'error: the readiness check failed or timed out; check the CLI on this host, then re-run the review',
  )
})

test('probe stage reports timeout and numeric exit details', async () => {
  const dir = makeTmpDir()
  try {
    const bin = writeFakeBin(dir, 'stage', 'exit 3')
    assert.deepEqual(
      await runProbeStage(bin, [], {
        env: process.env,
        repo: dir,
        timeoutMs: LOAD_TOLERANT_WAIT_MS,
        nonZeroStatus: 'error',
      }),
      {
        classification: 'error',
        detail: { kind: 'exit', status: 3 },
      },
    )
    writeFakeBin(dir, 'stage', '/bin/sleep 10')
    const result = await runProbeStage(bin, [], {
      env: process.env,
      repo: dir,
      timeoutMs: 100,
      nonZeroStatus: 'error',
    })
    assert.deepEqual(result, { classification: 'error', detail: { kind: 'timeout', ms: 100 } })
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('resolveAntigravityBin: uses BOSS_ANTIGRAVITY_BIN override or agy on PATH', (t) => {
  const dir = tempDir('agy-bin-test-', t)
  const overrideBin = writeFakeBin(dir, 'custom-agy', 'exit 0')
  const pathBin = writeFakeBin(dir, 'agy', 'exit 0')

  assert.equal(resolveAntigravityBin({ BOSS_ANTIGRAVITY_BIN: overrideBin, PATH: dir }), overrideBin)
  assert.equal(resolveAntigravityBin({ PATH: dir }), pathBin)
  assert.equal(resolveAntigravityBin({ BOSS_ANTIGRAVITY_BIN: 'agy', PATH: dir }), null)
  assert.equal(resolveAntigravityBin({ BOSS_ANTIGRAVITY_BIN: '/nonexistent/agy', PATH: dir }), null)
  assert.equal(resolveAntigravityBin({ PATH: '/nonexistent-dir-without-agy' }), null)
})

test('ANTIGRAVITY_AUTH_SIGNATURES: matches auth failure markers case-insensitively', () => {
  for (const output of [
    'Error: Authentication required to run this command',
    'authentication failed or timed out while refreshing credentials',
    'AUTHENTICATION REQUIRED',
  ]) {
    assert.equal(matchesAuthFailure(output, ANTIGRAVITY_AUTH_SIGNATURES), true)
  }
  for (const output of ['network timeout', 'model_capacity_exhausted', 'OK', '']) {
    assert.equal(matchesAuthFailure(output, ANTIGRAVITY_AUTH_SIGNATURES), false)
  }
})

test('agyTrustSettings: returns trustedWorkspaces JSON with realpath for symlinks', (t) => {
  assert.equal(agyTrustSettings(''), '')
  assert.equal(agyTrustSettings(null), '')
  assert.equal(agyTrustSettings(undefined), '')
  assert.equal(agyTrustSettings(123), '')

  const base = tempDir('agy-trust-test-', t)
  const realBase = fs.realpathSync(base)
  const target = path.join(realBase, 'real-dir')
  const link = path.join(realBase, 'link-dir')
  fs.mkdirSync(target)
  fs.symlinkSync(target, link)

  assert.deepEqual(JSON.parse(agyTrustSettings(target)), { trustedWorkspaces: [target] })
  assert.deepEqual(JSON.parse(agyTrustSettings(link)), { trustedWorkspaces: [link, target] })

  const missing = path.join(realBase, 'does-not-exist')
  assert.deepEqual(JSON.parse(agyTrustSettings(missing)), { trustedWorkspaces: [missing] })
})

test('encodeAgyTurn: encodes non-empty prompts as NDJSON user turn and rejects empty input', () => {
  assert.equal(encodeAgyTurn(''), '')
  assert.equal(encodeAgyTurn(null), '')
  assert.equal(encodeAgyTurn(undefined), '')

  const encoded = encodeAgyTurn('Reply with exactly: OK\nSecond line')
  assert.ok(encoded.endsWith('\n'))
  assert.equal(encoded.split('\n').length, 2)
  assert.deepEqual(JSON.parse(encoded.trim()), {
    event: 'user',
    message: { content: 'Reply with exactly: OK\nSecond line' },
  })
})

test('lastAgyResult: extracts the last valid result event object and ignores noise', () => {
  assert.equal(lastAgyResult(''), null)
  assert.equal(lastAgyResult(null), null)
  assert.equal(lastAgyResult(undefined), null)
  assert.equal(lastAgyResult('not json\n{"event":"init","conversation_id":"c1"}\n'), null)
  assert.equal(lastAgyResult('{"event":"result","result":null}\n'), null)
  assert.equal(lastAgyResult('{"event":"result","result":["bad"]}\n'), null)
  assert.equal(lastAgyResult('{"event":"result","result":"bad"}\n'), null)

  const stream = [
    'some startup log line',
    '  {"event":"init","conversation_id":"c1"}  ',
    '{broken json',
    '{"event":"result","result":{"status":"ERROR","error":"first"}}',
    '{"event":"assistant","message":{"content":"working"}}',
    '{"event":"result","result":{"status":"SUCCESS","response":"OK"}}',
    'trailing log line',
  ].join('\n')
  assert.deepEqual(lastAgyResult(stream), { status: 'SUCCESS', response: 'OK' })
})

test('runProbeStage: stdinText pipes input instead of /dev/null and handles early child exit', async (t) => {
  const dir = tempDir('probe-stdin-test-', t)
  const expectedTurn = encodeAgyTurn('Reply with exactly: OK')

  const echoScript = [
    'const fs = require("node:fs");',
    'const st = fs.fstatSync(0);',
    'if (!(st.isFIFO() || st.isSocket())) { process.stderr.write("not a pipe\\n"); process.exit(2); }',
    'const data = fs.readFileSync(0, "utf8");',
    'if (data !== process.env.EXPECTED_TURN) { process.stderr.write("wrong stdin\\n"); process.exit(3); }',
    'process.stdout.write(JSON.stringify({ event: "result", result: { status: "SUCCESS", response: "OK" } }) + "\\n");',
  ].join(' ')

  const ok = await runProbeStage(process.execPath, ['-e', echoScript], {
    env: { ...process.env, EXPECTED_TURN: expectedTurn },
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
    nonZeroStatus: 'error',
    authSignatures: ANTIGRAVITY_AUTH_SIGNATURES,
    stdinText: expectedTurn,
    validateOutput: (out) => lastAgyResult(out)?.status === 'SUCCESS',
  })
  assert.deepEqual(ok, { classification: 'ready', detail: null })

  const noPipe = await runProbeStage(process.execPath, ['-e', echoScript], {
    env: { ...process.env, EXPECTED_TURN: expectedTurn },
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
    nonZeroStatus: 'error',
  })
  assert.deepEqual(noPipe, { classification: 'error', detail: { kind: 'exit', status: 2 } })

  const largeStdin = encodeAgyTurn('x'.repeat(256 * 1024))
  const earlyExit = await runProbeStage(process.execPath, ['-e', 'process.exit(1)'], {
    env: process.env,
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
    nonZeroStatus: 'error',
    stdinText: largeStdin,
  })
  assert.deepEqual(earlyExit, { classification: 'error', detail: { kind: 'exit', status: 1 } })
})

test('runProbeStage: validateOutput downgrades exit-0 without valid result and retains large stdout tails', async (t) => {
  const dir = tempDir('probe-validate-test-', t)

  const missingResult = await runProbeStage(
    process.execPath,
    ['-e', 'process.stdout.write("{\\"event\\":\\"init\\"}\\n")'],
    {
      env: process.env,
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
      nonZeroStatus: 'error',
      authSignatures: ANTIGRAVITY_AUTH_SIGNATURES,
      stdinText: encodeAgyTurn('OK'),
      validateOutput: (out) => lastAgyResult(out)?.status === 'SUCCESS',
    },
  )
  assert.deepEqual(missingResult, {
    classification: 'error',
    detail: { kind: 'invalid_output' },
  })

  const largeScript = [
    'process.stdout.write(JSON.stringify({ event: "init", pad: "a".repeat(8000) }) + "\\n");',
    'process.stdout.write(JSON.stringify({ event: "result", result: { status: "SUCCESS", response: "OK" } }) + "\\n");',
  ].join(' ')
  const largeOk = await runProbeStage(process.execPath, ['-e', largeScript], {
    env: process.env,
    repo: dir,
    timeoutMs: LOAD_TOLERANT_WAIT_MS,
    nonZeroStatus: 'error',
    authSignatures: ANTIGRAVITY_AUTH_SIGNATURES,
    stdinText: encodeAgyTurn('OK'),
    validateOutput: (out) => lastAgyResult(out)?.status === 'SUCCESS',
  })
  assert.deepEqual(largeOk, { classification: 'ready', detail: null })

  const authFail = await runProbeStage(
    process.execPath,
    ['-e', 'process.stderr.write("Authentication required\\n")'],
    {
      env: process.env,
      repo: dir,
      timeoutMs: LOAD_TOLERANT_WAIT_MS,
      nonZeroStatus: 'error',
      authSignatures: ANTIGRAVITY_AUTH_SIGNATURES,
      stdinText: encodeAgyTurn('OK'),
      validateOutput: (out) => lastAgyResult(out)?.status === 'SUCCESS',
    },
  )
  assert.deepEqual(authFail, {
    classification: 'not_authed',
    detail: { kind: 'exit', status: 0 },
  })
})

test('describeProbe: formats antigravity not_authed, not_installed, and invalid_output', () => {
  const notAuthed = describeProbe('antigravity', 'not_authed')
  assert.match(notAuthed, /^not_authed:/)
  assert.match(notAuthed, /agy/)
  assert.match(notAuthed, /sign in/i)
  assert.equal(notAuthed.includes('\n'), false)

  const notInstalled = describeProbe('antigravity', 'not_installed')
  assert.match(notInstalled, /^not_installed:/)
  assert.match(notInstalled, /BOSS_ANTIGRAVITY_BIN/)
  assert.equal(notInstalled.includes('\n'), false)

  const invalidOut = describeProbe('antigravity', 'error', {
    detail: { kind: 'invalid_output' },
    attempts: 2,
  })
  assert.match(invalidOut, /^error:/)
  assert.doesNotMatch(invalidOut, /undefined/)
  assert.match(invalidOut, /2 attempts/)
  assert.equal(invalidOut.includes('\n'), false)
})
