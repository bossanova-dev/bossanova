import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  parseSecondJudgeMarker,
  run,
  secondJudgeEnvelope,
  secondJudgeMarker,
  validateSecondJudgeOutput,
} from './verify-second-judge.mjs'

const HEAD_SHA = 'a'.repeat(40)
const BASE_SHA = '0'.repeat(40)
const SCRIPT_PATH = fileURLToPath(new URL('./verify-second-judge.mjs', import.meta.url))
const PROMPT_PATH = fileURLToPath(
  new URL(
    '../../lib/bossalib/contract/plugin/skillpayload/skills/boss-verify/references/second-judge.md',
    import.meta.url,
  ),
)

function makeTempDir(prefix = 'verify-second-judge-agy-') {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix))
}

function cleanupTempDir(dir) {
  fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
}

function writeNodeExecutable(dir, name, jsBody) {
  const scriptFile = path.join(dir, `${name}.mjs`)
  const binFile = path.join(dir, name)
  fs.writeFileSync(scriptFile, jsBody, 'utf8')
  fs.writeFileSync(
    binFile,
    `#!/bin/sh\nexec ${JSON.stringify(process.execPath)} ${JSON.stringify(scriptFile)} "$@"\n`,
    { mode: 0o755 },
  )
  return binFile
}

function makeEnvelope() {
  return secondJudgeEnvelope({
    judgeOutput: {
      headSha: HEAD_SHA,
      baseSha: BASE_SHA,
      areas: [{ area: 'agent-rules', label: 'Agent rules', paths: ['AGENTS.md'] }],
      pr: { title: 'Refine rules', body: 'Small doc update' },
    },
    asks: [{ area: 'agent-rules', label: 'Agent rules' }],
    diff: 'diff --git a/AGENTS.md b/AGENTS.md\n@@ -1 +1 @@\n-a\n+b\n',
  })
}

function makePassJson(agent) {
  return JSON.stringify({
    version: 1,
    head: HEAD_SHA,
    agent,
    asks: [
      {
        area: 'agent-rules',
        verdict: 'pass',
        confidence: 'high',
        reason: 'Verified the one-line rule change.',
      },
    ],
  })
}

function writeFakeAgy(
  dir,
  name,
  {
    probeResult = { status: 'SUCCESS', response: 'OK' },
    probeExit = 0,
    probeStderr = '',
    runResult = { status: 'SUCCESS', response: makePassJson('antigravity') },
    runExit = 0,
    runStderr = '',
    runRawStdout = null,
    logFile = null,
  } = {},
) {
  return writeNodeExecutable(
    dir,
    name,
    `import fs from 'node:fs'
const stdinText = fs.readFileSync(0, 'utf8')
const argv = process.argv.slice(2)
const cwd = process.cwd()
const realCwd = fs.realpathSync(cwd)
const logFile = ${JSON.stringify(logFile)}
const lines = stdinText.split('\\n').filter((line) => line.trim() !== '')
let parsedTurn = null
if (lines.length === 1) {
  try { parsedTurn = JSON.parse(lines[0]) } catch {}
}
const isProbe = parsedTurn?.event === 'user' && parsedTurn?.message?.content === 'Reply with exactly: OK'
if (logFile) {
  const entry = { isProbe, argv, cwd, realCwd, stdinLineCount: lines.length, parsedTurn }
  fs.appendFileSync(logFile, JSON.stringify(entry) + '\\n', 'utf8')
}
if (isProbe) {
  const stderr = ${JSON.stringify(probeStderr)}
  if (stderr) process.stderr.write(stderr)
  const res = ${JSON.stringify(probeResult)}
  if (res !== null) process.stdout.write(JSON.stringify({ event: 'result', result: res }) + '\\n')
  process.exit(${Number(probeExit)})
}
const stderr = ${JSON.stringify(runStderr)}
if (stderr) process.stderr.write(stderr)
const rawStdout = ${JSON.stringify(runRawStdout)}
if (rawStdout !== null) {
  process.stdout.end(rawStdout, () => process.exit(${Number(runExit)}))
} else {
  const res = ${JSON.stringify(runResult)}
  if (res !== null) {
    process.stdout.write(JSON.stringify({ event: 'progress', message: 'thinking' }) + '\\n')
    process.stdout.write(JSON.stringify({ event: 'result', result: res }) + '\\n')
  }
  process.stdout.end(() => process.exit(${Number(runExit)}))
}
`,
  )
}

function writeFakeCodex(
  dir,
  name,
  {
    loginExit = 0,
    probeExit = 0,
    runExit = 0,
    runStdout = makePassJson('codex'),
    runStderr = '',
    logFile = null,
  } = {},
) {
  return writeNodeExecutable(
    dir,
    name,
    `import fs from 'node:fs'
const argv = process.argv.slice(2)
const logFile = ${JSON.stringify(logFile)}
if (argv[0] === 'login' && argv[1] === 'status') {
  if (logFile) fs.appendFileSync(logFile, JSON.stringify({ phase: 'login', argv }) + '\\n')
  process.stdout.write(${loginExit === 0 ? "'Logged in\\n'" : "'Not logged in\\n'"})
  process.exit(${Number(loginExit)})
}
if (argv.includes('Reply with exactly: OK')) {
  if (logFile) fs.appendFileSync(logFile, JSON.stringify({ phase: 'probe', argv }) + '\\n')
  process.stdout.write('OK\\n')
  process.exit(${Number(probeExit)})
}
const stdinText = fs.readFileSync(0, 'utf8')
if (logFile) fs.appendFileSync(logFile, JSON.stringify({ phase: 'run', argv, stdinLen: stdinText.length }) + '\\n')
const stderr = ${JSON.stringify(runStderr)}
if (stderr) process.stderr.write(stderr)
process.stdout.write(${JSON.stringify(runStdout)} + '\\n')
process.exit(${Number(runExit)})
`,
  )
}

test('secondJudgeMarker, parseSecondJudgeMarker and validateSecondJudgeOutput support antigravity alongside codex', () => {
  const agyMarker = secondJudgeMarker(HEAD_SHA, 'antigravity', ['agent-rules'])
  assert.equal(
    agyMarker,
    `<!-- boss-second-judge head=${HEAD_SHA} agent=antigravity asks=agent-rules -->`,
  )
  assert.deepEqual(parseSecondJudgeMarker(`Cleared asks.\n\n${agyMarker}\n`, HEAD_SHA), {
    head: HEAD_SHA,
    agent: 'antigravity',
    asks: ['agent-rules'],
  })

  const codexMarker = `<!-- boss-second-judge head=${HEAD_SHA} agent=codex asks=agent-rules -->`
  assert.deepEqual(parseSecondJudgeMarker(`Cleared asks.\n\n${codexMarker}\n`, HEAD_SHA), {
    head: HEAD_SHA,
    agent: 'codex',
    asks: ['agent-rules'],
  })

  const validated = validateSecondJudgeOutput(JSON.parse(makePassJson('antigravity')), {
    headSha: HEAD_SHA,
    asks: [{ area: 'agent-rules' }],
    agent: 'antigravity',
  })
  assert.equal(validated.ok, true)
  if (validated.ok) assert.equal(validated.agent, 'antigravity')
})

test('--agent antigravity runs via stream-json in an isolated trusted sandbox and forwards --model', async () => {
  const dir = makeTempDir()
  try {
    const repo = path.join(dir, 'pr-repo')
    fs.mkdirSync(repo, { recursive: true })
    const logFile = path.join(dir, 'agy.jsonl')
    const fakeAgy = writeFakeAgy(dir, 'fake-agy', { logFile })
    const envelope = makeEnvelope()

    const withModel = await run({
      envelope,
      agent: 'antigravity',
      model: 'gemini-3-pro',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_ANTIGRAVITY_BIN: fakeAgy },
      retryBackoffMs: 0,
    })
    assert.equal(withModel.ran, true)
    if (!withModel.ran) return
    assert.equal(withModel.agent, 'antigravity')
    assert.equal(withModel.head, HEAD_SHA)
    assert.equal(withModel.asks[0]?.verdict, 'pass')

    const entries = fs
      .readFileSync(logFile, 'utf8')
      .trim()
      .split('\n')
      .map((line) => JSON.parse(line))
    assert.equal(entries.length, 2)
    assert.equal(entries[0].isProbe, true)
    assert.equal(entries[1].isProbe, false)

    const runEntry = entries[1]
    assert.equal(runEntry.stdinLineCount, 1)
    assert.equal(runEntry.parsedTurn?.event, 'user')
    assert.match(runEntry.parsedTurn?.message?.content ?? '', new RegExp(HEAD_SHA))

    const argv = runEntry.argv
    assert.equal(argv[argv.indexOf('--input-format') + 1], 'stream-json')
    assert.equal(argv[argv.indexOf('--output-format') + 1], 'stream-json')
    assert.equal(argv[argv.indexOf('--mode') + 1], 'plan')
    assert.ok(argv.includes('--disable-slash-commands'))
    assert.equal(argv[argv.indexOf('--model') + 1], 'gemini-3-pro')

    const settingsRaw = argv[argv.indexOf('--settings') + 1]
    assert.equal(typeof settingsRaw, 'string')
    const settings = JSON.parse(settingsRaw)
    assert.ok(Array.isArray(settings.trustedWorkspaces))
    assert.ok(settings.trustedWorkspaces.includes(runEntry.realCwd))
    assert.equal(settings.trustedWorkspaces.includes(repo), false)
    assert.equal(settings.trustedWorkspaces.includes(fs.realpathSync(repo)), false)
    assert.equal(fs.existsSync(runEntry.realCwd), false)

    fs.writeFileSync(logFile, '', 'utf8')
    const noModel = await run({
      envelope,
      agent: 'antigravity',
      model: '',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_ANTIGRAVITY_BIN: fakeAgy },
      retryBackoffMs: 0,
    })
    assert.equal(noModel.ran, true)
    const noModelEntries = fs
      .readFileSync(logFile, 'utf8')
      .trim()
      .split('\n')
      .map((line) => JSON.parse(line))
    assert.equal(noModelEntries[1].argv.includes('--model'), false)
  } finally {
    cleanupTempDir(dir)
  }
})

test('antigravity auth, non-SUCCESS, and missing-result failures produce ran:false with redacted reasons', async () => {
  const dir = makeTempDir()
  try {
    const repo = path.join(dir, 'repo')
    fs.mkdirSync(repo, { recursive: true })
    const envelope = makeEnvelope()
    const secret = 'sk-ant-secret-token-987654321'

    const probeAuthFail = writeFakeAgy(dir, 'agy-probe-auth', {
      probeExit: 1,
      probeResult: null,
      probeStderr: `authentication required (${secret})\n`,
    })
    const probeAuthRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_ANTIGRAVITY_BIN: probeAuthFail, ANTHROPIC_API_KEY: secret },
      retryBackoffMs: 0,
    })
    assert.equal(probeAuthRes.ran, false)
    if (!probeAuthRes.ran) {
      assert.match(probeAuthRes.reason, /not_authed/)
      assert.equal(probeAuthRes.reason.includes(secret), false)
    }

    const runAuthNonZero = writeFakeAgy(dir, 'agy-run-auth-nonzero', {
      runExit: 1,
      runResult: null,
      runStderr: `authentication required (${secret})\n`,
    })
    const runAuthNonZeroRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_ANTIGRAVITY_BIN: runAuthNonZero, ANTHROPIC_API_KEY: secret },
      retryBackoffMs: 0,
    })
    assert.equal(runAuthNonZeroRes.ran, false)
    if (!runAuthNonZeroRes.ran) {
      assert.match(runAuthNonZeroRes.reason, /not_authed/)
      assert.equal(runAuthNonZeroRes.reason.includes(secret), false)
    }

    const runAuthExitZero = writeFakeAgy(dir, 'agy-run-auth-zero', {
      runExit: 0,
      runResult: { status: 'ERROR', error: `authentication required for ${secret}` },
    })
    const runAuthRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_ANTIGRAVITY_BIN: runAuthExitZero, ANTHROPIC_API_KEY: secret },
      retryBackoffMs: 0,
    })
    assert.equal(runAuthRes.ran, false)
    if (!runAuthRes.ran) {
      assert.match(runAuthRes.reason, /not_authed/)
      assert.equal(runAuthRes.reason.includes(secret), false)
    }

    const runErrorRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-run-error', {
          runExit: 0,
          runResult: { status: 'ERROR', error: `quota exceeded for ${secret}` },
        }),
        ANTHROPIC_API_KEY: secret,
      },
      retryBackoffMs: 0,
    })
    assert.equal(runErrorRes.ran, false)
    if (!runErrorRes.ran) {
      assert.match(runErrorRes.reason, /quota exceeded/)
      assert.equal(runErrorRes.reason.includes(secret), false)
    }

    const noResultRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-no-result', {
          runExit: 0,
          runRawStdout: '{"event":"progress","message":"working"}\n',
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(noResultRes.ran, false)
    if (!noResultRes.ran) {
      assert.match(noResultRes.reason, /no successful result/i)
    }
  } finally {
    cleanupTempDir(dir)
  }
})

test('antigravity auth detection ignores stream-json event payloads and inspects only stderr, result.error, and non-event stdout', async () => {
  const dir = makeTempDir()
  try {
    const repo = path.join(dir, 'repo')
    fs.mkdirSync(repo, { recursive: true })
    const envelope = makeEnvelope()

    const errorWithQuotedAuthEvent = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-quoted-auth-error', {
          runExit: 0,
          runRawStdout:
            `${JSON.stringify({ event: 'progress', message: 'diff quotes: authentication required' })}\n` +
            `${JSON.stringify({ event: 'result', result: { status: 'ERROR', error: 'quota exceeded' } })}\n`,
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(errorWithQuotedAuthEvent.ran, false)
    if (!errorWithQuotedAuthEvent.ran) {
      assert.match(errorWithQuotedAuthEvent.reason, /quota exceeded/)
      assert.doesNotMatch(errorWithQuotedAuthEvent.reason, /not_authed/)
    }

    const missingResultWithQuotedAuthEvent = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-quoted-auth-no-result', {
          runExit: 0,
          runRawStdout: `${JSON.stringify({ event: 'assistant', delta: 'authentication failed or timed out' })}\n`,
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(missingResultWithQuotedAuthEvent.ran, false)
    if (!missingResultWithQuotedAuthEvent.ran) {
      assert.match(missingResultWithQuotedAuthEvent.reason, /no successful result/i)
      assert.doesNotMatch(missingResultWithQuotedAuthEvent.reason, /not_authed/)
    }

    const nonZeroWithQuotedAuthEvent = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-quoted-auth-nonzero', {
          runExit: 2,
          runStderr: 'internal runner crash\n',
          runRawStdout: `${JSON.stringify({ event: 'progress', message: 'authentication required' })}\n`,
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(nonZeroWithQuotedAuthEvent.ran, false)
    if (!nonZeroWithQuotedAuthEvent.ran) {
      assert.match(nonZeroWithQuotedAuthEvent.reason, /non-zero exit \(2\)/)
      assert.doesNotMatch(nonZeroWithQuotedAuthEvent.reason, /not_authed/)
    }

    const nonEventStdoutAuth = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-plain-stdout-auth', {
          runExit: 1,
          runRawStdout: 'authentication required\n',
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(nonEventStdoutAuth.ran, false)
    if (!nonEventStdoutAuth.ran) {
      assert.match(nonEventStdoutAuth.reason, /not_authed/)
    }
  } finally {
    cleanupTempDir(dir)
  }
})

test('antigravity parses large stream-json output line-by-line and bounds only result.response to maxBytes', async () => {
  const dir = makeTempDir()
  try {
    const repo = path.join(dir, 'repo')
    fs.mkdirSync(repo, { recursive: true })
    const envelope = makeEnvelope()

    const padding = 'x'.repeat(4096)
    const manyEvents = Array.from({ length: 160 }, (_, index) =>
      JSON.stringify({ event: 'step_update', step: index, text: padding }),
    ).join('\n')
    const validTrailingResult = JSON.stringify({
      event: 'result',
      result: { status: 'SUCCESS', response: makePassJson('antigravity') },
    })

    const largeStreamRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-large-stream', {
          runExit: 0,
          runRawStdout: `${manyEvents}\n${validTrailingResult}`,
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(largeStreamRes.ran, true)
    if (largeStreamRes.ran) {
      assert.equal(largeStreamRes.agent, 'antigravity')
      assert.equal(largeStreamRes.head, HEAD_SHA)
      assert.equal(largeStreamRes.asks[0]?.verdict, 'pass')
    }

    const oversizedResponseRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      maxBytes: 128,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-oversized-response', {
          runExit: 0,
          runResult: { status: 'SUCCESS', response: makePassJson('antigravity') },
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(oversizedResponseRes.ran, false)
    if (!oversizedResponseRes.ran) {
      assert.match(oversizedResponseRes.reason, /output truncated \(exceeded 128 bytes\)/)
    }

    const largeErrorStreamRes = await run({
      envelope,
      agent: 'antigravity',
      repo,
      promptPath: PROMPT_PATH,
      env: {
        PATH: '',
        BOSS_ANTIGRAVITY_BIN: writeFakeAgy(dir, 'agy-large-error-stream', {
          runExit: 0,
          runRawStdout:
            `${manyEvents}\n` +
            `${JSON.stringify({ event: 'assistant', delta: 'authentication required' })}\n` +
            `${JSON.stringify({ event: 'result', result: { status: 'ERROR', error: 'quota exceeded' } })}\n`,
        }),
      },
      retryBackoffMs: 0,
    })
    assert.equal(largeErrorStreamRes.ran, false)
    if (!largeErrorStreamRes.ran) {
      assert.match(largeErrorStreamRes.reason, /quota exceeded/)
      assert.doesNotMatch(largeErrorStreamRes.reason, /not_authed|truncated/)
    }
  } finally {
    cleanupTempDir(dir)
  }
})

test('--self claude falls back to antigravity when codex is not installed, and does not fall back after a ready probe fails at run time', async () => {
  const dir = makeTempDir()
  try {
    const repo = path.join(dir, 'repo')
    fs.mkdirSync(repo, { recursive: true })
    const envelope = makeEnvelope()
    const agyLog = path.join(dir, 'agy-fallback.jsonl')
    const fakeAgy = writeFakeAgy(dir, 'agy-ready', { logFile: agyLog })

    const fallback = await run({
      envelope,
      self: 'claude',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_ANTIGRAVITY_BIN: fakeAgy },
      retryBackoffMs: 0,
    })
    assert.equal(fallback.ran, true)
    if (fallback.ran) assert.equal(fallback.agent, 'antigravity')

    const agyNotCalledLog = path.join(dir, 'agy-never.jsonl')
    const agyNever = writeFakeAgy(dir, 'agy-never', { logFile: agyNotCalledLog })
    const failingCodex = writeFakeCodex(dir, 'codex-fail-run', {
      loginExit: 0,
      probeExit: 0,
      runExit: 2,
      runStdout: '',
      runStderr: 'codex crashed\n',
    })
    const stopped = await run({
      envelope,
      self: 'claude',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_CODEX_BIN: failingCodex, BOSS_ANTIGRAVITY_BIN: agyNever },
      retryBackoffMs: 0,
    })
    assert.equal(stopped.ran, false)
    if (!stopped.ran) assert.match(stopped.reason, /non-zero exit/)
    assert.equal(fs.existsSync(agyNotCalledLog), false)
  } finally {
    cleanupTempDir(dir)
  }
})

test('--self claude writes one single-line ran:false reason naming every skipped candidate when none is ready', async () => {
  const dir = makeTempDir()
  try {
    const repo = path.join(dir, 'repo')
    fs.mkdirSync(repo, { recursive: true })
    const envelope = makeEnvelope()
    const secret = 'sk-ant-skip-secret-123456'
    const unauthedAgy = writeFakeAgy(dir, 'agy-unauthed', {
      probeExit: 1,
      probeResult: null,
      probeStderr: `authentication required (${secret})\n`,
    })

    const res = await run({
      envelope,
      self: 'claude',
      repo,
      promptPath: PROMPT_PATH,
      env: { PATH: '', BOSS_ANTIGRAVITY_BIN: unauthedAgy, ANTHROPIC_API_KEY: secret },
      retryBackoffMs: 0,
    })
    assert.equal(res.ran, false)
    if (!res.ran) {
      assert.equal(res.reason.includes('\n'), false)
      assert.match(res.reason, /skipped codex \([^)]*not_installed/)
      assert.match(res.reason, /skipped antigravity \([^)]*not_authed/)
      assert.equal(res.reason.includes(secret), false)
    }
  } finally {
    cleanupTempDir(dir)
  }
})

test('--self honours configured review.secondModel order and ignores review.secondModel: false', async () => {
  const dir = makeTempDir()
  try {
    const envelope = makeEnvelope()
    const codexLog = path.join(dir, 'codex-order.jsonl')
    const agyLog = path.join(dir, 'agy-order.jsonl')
    const fakeCodex = writeFakeCodex(dir, 'codex-order', { logFile: codexLog })
    const fakeAgy = writeFakeAgy(dir, 'agy-order', { logFile: agyLog })
    const env = { PATH: '', BOSS_CODEX_BIN: fakeCodex, BOSS_ANTIGRAVITY_BIN: fakeAgy }

    const repoCustom = path.join(dir, 'repo-custom')
    fs.mkdirSync(repoCustom, { recursive: true })
    fs.writeFileSync(
      path.join(repoCustom, '.boss-skills.json'),
      JSON.stringify({ review: { secondModel: ['antigravity', 'codex'] } }),
    )
    const customRes = await run({
      envelope,
      self: 'claude',
      repo: repoCustom,
      promptPath: PROMPT_PATH,
      env,
      retryBackoffMs: 0,
    })
    assert.equal(customRes.ran, true)
    if (customRes.ran) assert.equal(customRes.agent, 'antigravity')
    assert.equal(fs.existsSync(codexLog), false)

    const repoDisabled = path.join(dir, 'repo-false')
    fs.mkdirSync(repoDisabled, { recursive: true })
    fs.writeFileSync(
      path.join(repoDisabled, '.boss-skills.json'),
      JSON.stringify({ review: { secondModel: false } }),
    )
    const falseRes = await run({
      envelope,
      self: 'claude',
      repo: repoDisabled,
      promptPath: PROMPT_PATH,
      env,
      retryBackoffMs: 0,
    })
    assert.equal(falseRes.ran, true)
    if (falseRes.ran) assert.equal(falseRes.agent, 'codex')
  } finally {
    cleanupTempDir(dir)
  }
})

test('--self with --models-root resolves models.verifySecondJudge from the trusted root only', () => {
  const dir = makeTempDir()
  try {
    const repo = path.join(dir, 'untrusted-repo')
    const trusted = path.join(dir, 'trusted-root')
    fs.mkdirSync(repo, { recursive: true })
    fs.mkdirSync(trusted, { recursive: true })
    fs.writeFileSync(
      path.join(repo, '.boss-skills.json'),
      JSON.stringify({ models: { verifySecondJudge: { antigravity: 'untrusted-weak-model' } } }),
    )
    fs.writeFileSync(
      path.join(trusted, '.boss-skills.json'),
      JSON.stringify({ models: { verifySecondJudge: { antigravity: 'gemini-3-pro' } } }),
    )

    const envelopeFile = path.join(dir, 'envelope.json')
    fs.writeFileSync(envelopeFile, JSON.stringify(makeEnvelope()))
    const logFile = path.join(dir, 'agy-models.jsonl')
    const fakeAgy = writeFakeAgy(dir, 'agy-models', { logFile })

    const trustedCli = spawnSync(
      process.execPath,
      [
        SCRIPT_PATH,
        'run',
        '--envelope',
        envelopeFile,
        '--self',
        'claude',
        '--models-root',
        trusted,
        '--repo',
        repo,
        '--prompt',
        PROMPT_PATH,
      ],
      { encoding: 'utf8', env: { PATH: '', BOSS_ANTIGRAVITY_BIN: fakeAgy } },
    )
    assert.equal(trustedCli.status, 0, trustedCli.stderr)
    const trustedResult = JSON.parse(trustedCli.stdout)
    assert.equal(trustedResult.ran, true)
    assert.equal(trustedResult.agent, 'antigravity')
    const trustedEntries = fs
      .readFileSync(logFile, 'utf8')
      .trim()
      .split('\n')
      .map((line) => JSON.parse(line))
    assert.equal(
      trustedEntries[1].argv[trustedEntries[1].argv.indexOf('--model') + 1],
      'gemini-3-pro',
    )

    fs.writeFileSync(logFile, '', 'utf8')
    const emptyRootCli = spawnSync(
      process.execPath,
      [
        SCRIPT_PATH,
        'run',
        '--envelope',
        envelopeFile,
        '--self',
        'claude',
        '--models-root',
        '',
        '--repo',
        repo,
        '--prompt',
        PROMPT_PATH,
      ],
      { encoding: 'utf8', env: { PATH: '', BOSS_ANTIGRAVITY_BIN: fakeAgy } },
    )
    assert.equal(emptyRootCli.status, 0, emptyRootCli.stderr)
    assert.equal(JSON.parse(emptyRootCli.stdout).ran, true)
    const emptyRootEntries = fs
      .readFileSync(logFile, 'utf8')
      .trim()
      .split('\n')
      .map((line) => JSON.parse(line))
    assert.equal(emptyRootEntries[1].argv.includes('--model'), false)
  } finally {
    cleanupTempDir(dir)
  }
})

test('--self with --models-root reads candidate order only from trusted root, never repo or ancestors', async () => {
  const dir = makeTempDir()
  try {
    const envelope = makeEnvelope()
    const codexLog = path.join(dir, 'codex-trusted-order.jsonl')
    const agyLog = path.join(dir, 'agy-trusted-order.jsonl')
    const fakeCodex = writeFakeCodex(dir, 'codex-trusted-order', { logFile: codexLog })
    const fakeAgy = writeFakeAgy(dir, 'agy-trusted-order', { logFile: agyLog })
    const env = { PATH: '', BOSS_CODEX_BIN: fakeCodex, BOSS_ANTIGRAVITY_BIN: fakeAgy }

    const repo = path.join(dir, 'untrusted-repo')
    const trusted = path.join(dir, 'trusted-root')
    fs.mkdirSync(repo, { recursive: true })
    fs.mkdirSync(trusted, { recursive: true })
    fs.writeFileSync(
      path.join(repo, '.boss-skills.json'),
      JSON.stringify({ review: { secondModel: ['codex', 'antigravity'] } }),
    )
    fs.writeFileSync(
      path.join(trusted, '.boss-skills.json'),
      JSON.stringify({ review: { secondModel: ['antigravity', 'codex'] } }),
    )

    const trustedRes = await run({
      envelope,
      self: 'claude',
      modelsRoot: trusted,
      repo,
      promptPath: PROMPT_PATH,
      env,
      retryBackoffMs: 0,
    })
    assert.equal(trustedRes.ran, true)
    if (trustedRes.ran) assert.equal(trustedRes.agent, 'antigravity')
    assert.equal(fs.existsSync(codexLog), false)

    fs.rmSync(agyLog, { force: true })
    fs.writeFileSync(
      path.join(repo, '.boss-skills.json'),
      JSON.stringify({ review: { secondModel: ['antigravity', 'codex'] } }),
    )
    const ancestor = path.join(dir, 'ancestor')
    const trustedWithoutConfig = path.join(ancestor, 'nested-trusted')
    fs.mkdirSync(trustedWithoutConfig, { recursive: true })
    fs.writeFileSync(
      path.join(ancestor, '.boss-skills.json'),
      JSON.stringify({ review: { secondModel: ['antigravity', 'codex'] } }),
    )

    const noConfigRes = await run({
      envelope,
      self: 'claude',
      modelsRoot: trustedWithoutConfig,
      repo,
      promptPath: PROMPT_PATH,
      env,
      retryBackoffMs: 0,
    })
    assert.equal(noConfigRes.ran, true)
    if (noConfigRes.ran) assert.equal(noConfigRes.agent, 'codex')
    assert.equal(fs.existsSync(agyLog), false)

    fs.rmSync(codexLog, { force: true })
    const emptyRootRes = await run({
      envelope,
      self: 'claude',
      modelsRoot: '',
      repo,
      promptPath: PROMPT_PATH,
      env,
      retryBackoffMs: 0,
    })
    assert.equal(emptyRootRes.ran, true)
    if (emptyRootRes.ran) assert.equal(emptyRootRes.agent, 'codex')
    assert.equal(fs.existsSync(agyLog), false)
  } finally {
    cleanupTempDir(dir)
  }
})

test('CLI rejects --agent and --self together, or neither, as a usage error', () => {
  const dir = makeTempDir()
  try {
    const envelopeFile = path.join(dir, 'envelope.json')
    fs.writeFileSync(envelopeFile, JSON.stringify(makeEnvelope()))

    const both = spawnSync(
      process.execPath,
      [SCRIPT_PATH, 'run', '--envelope', envelopeFile, '--agent', 'codex', '--self', 'claude'],
      { encoding: 'utf8', env: { PATH: '' } },
    )
    assert.notEqual(both.status, 0)
    assert.match(both.stderr, /--agent/)
    assert.match(both.stderr, /--self/)

    const neither = spawnSync(process.execPath, [SCRIPT_PATH, 'run', '--envelope', envelopeFile], {
      encoding: 'utf8',
      env: { PATH: '' },
    })
    assert.notEqual(neither.status, 0)
    assert.match(neither.stderr, /--agent/)
    assert.match(neither.stderr, /--self/)
  } finally {
    cleanupTempDir(dir)
  }
})
