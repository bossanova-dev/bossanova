#!/usr/bin/env node

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'

const SCRIPT_PATH = fileURLToPath(new URL('./second-model.mjs', import.meta.url))
const LOAD_TOLERANT_WAIT_MS = 30_000

function writeFakeBin(dir, name, body) {
  const binPath = path.join(dir, name)
  fs.writeFileSync(binPath, `#!/bin/sh\n${body}\n`)
  fs.chmodSync(binPath, 0o755)
  return binPath
}

function writeReadyCodex(dir, sentinelPath) {
  return writeFakeBin(
    dir,
    'fake-codex',
    `printf '%s\\n' "$*" >> ${JSON.stringify(sentinelPath)}\nexit 0`,
  )
}

function writeReadyClaude(dir, sentinelPath) {
  return writeFakeBin(
    dir,
    'fake-claude',
    `printf '%s\\n' "$*" >> ${JSON.stringify(sentinelPath)}\nexit 0`,
  )
}

function writeNotAuthedClaude(dir, sentinelPath) {
  return writeFakeBin(
    dir,
    'fake-claude-unauthed',
    `printf '%s\\n' "$*" >> ${JSON.stringify(sentinelPath)}
if [ "$1" = "auth" ]; then
  printf '{"loggedIn":false,"authMethod":"none"}\\n'
  exit 0
fi
printf 'Please run /login\\n' >&2
exit 1`,
  )
}

function writeReadyAntigravity(dir, sentinelPath) {
  return writeFakeBin(
    dir,
    'fake-agy',
    `printf '%s\\n' "$*" >> ${JSON.stringify(sentinelPath)}
cat >/dev/null
printf '{"event":"result","result":{"status":"SUCCESS","response":"OK"}}\\n'
exit 0`,
  )
}

function writeNotAuthedAntigravity(dir, sentinelPath) {
  return writeFakeBin(
    dir,
    'fake-agy-unauthed',
    `printf '%s\\n' "$*" >> ${JSON.stringify(sentinelPath)}
cat >/dev/null
printf 'authentication required\\n' >&2
exit 1`,
  )
}

function writeSkillConfig(repoDir, config) {
  fs.writeFileSync(path.join(repoDir, '.boss-skills.json'), `${JSON.stringify(config, null, 2)}\n`)
}

function cleanEnv(extra = {}) {
  return {
    PATH: process.env.PATH,
    HOME: process.env.HOME,
    ...extra,
  }
}

function runPicker(args, { env, cwd }) {
  return spawnSync(process.execPath, [SCRIPT_PATH, ...args], {
    env,
    cwd,
    encoding: 'utf8',
    timeout: LOAD_TOLERANT_WAIT_MS,
  })
}

function parseSingleJsonLine(stdout) {
  const lines = stdout.split('\n').filter((line) => line.length > 0)
  assert.equal(
    lines.length,
    1,
    `expected exactly 1 JSON line on stdout, got: ${JSON.stringify(stdout)}`,
  )
  assert.ok(stdout.endsWith('\n'), 'stdout should end with a newline')
  return JSON.parse(lines[0])
}

test('default order with --self claude falls back from missing codex to ready antigravity', (t) => {
  const root = tempDir('second-model-default-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)

  const claudeSentinel = path.join(root, 'claude.called')
  const agySentinel = path.join(root, 'agy.called')

  const env = cleanEnv({
    BOSS_CLAUDE_BIN: writeReadyClaude(root, claudeSentinel),
    BOSS_CODEX_BIN: path.join(root, 'missing-codex'),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinel),
  })

  const res = runPicker(['pick', '--self', 'claude', '--repo', repoDir], { env, cwd: root })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)

  const out = parseSingleJsonLine(res.stdout)
  assert.equal(out.agent, 'antigravity')
  assert.equal(out.skipped.length, 1)
  assert.equal(out.skipped[0].agent, 'codex')
  assert.match(out.skipped[0].reason, /^codex-review: not_installed:/)
  assert.equal(out.reason, `skipped codex (${out.skipped[0].reason})`)
  assert.equal(fs.existsSync(claudeSentinel), false, 'self agent (claude) must never be probed')
  assert.equal(fs.existsSync(agySentinel), true, 'antigravity should have been probed')
})

test('explicit ["codex", "antigravity"] falls back to antigravity when codex is not installed', (t) => {
  const root = tempDir('second-model-explicit-fallback-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)
  writeSkillConfig(repoDir, { review: { secondModel: ['codex', 'antigravity'] } })

  const claudeSentinel = path.join(root, 'claude.called')
  const agySentinel = path.join(root, 'agy.called')

  const env = cleanEnv({
    BOSS_CLAUDE_BIN: writeReadyClaude(root, claudeSentinel),
    BOSS_CODEX_BIN: path.join(root, 'missing-codex'),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinel),
  })

  const res = runPicker(['pick', '--self', 'claude', '--repo', repoDir], { env, cwd: root })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)

  const out = parseSingleJsonLine(res.stdout)
  assert.equal(out.agent, 'antigravity')
  assert.equal(out.skipped.length, 1)
  assert.equal(out.skipped[0].agent, 'codex')
  assert.match(out.skipped[0].reason, /^codex-review: not_installed:/)
  assert.equal(out.reason, `skipped codex (${out.skipped[0].reason})`)
  assert.equal(fs.existsSync(claudeSentinel), false)
})

test('configured order is probed in exact order and stops at the first ready candidate', (t) => {
  const root = tempDir('second-model-order-', t)

  const repoA = path.join(root, 'repo-a')
  fs.mkdirSync(repoA)
  writeSkillConfig(repoA, { review: { secondModel: ['antigravity', 'codex'] } })

  const codexSentinelA = path.join(root, 'codex-a.called')
  const agySentinelA = path.join(root, 'agy-a.called')
  const claudeSentinelA = path.join(root, 'claude-a.called')

  const envA = cleanEnv({
    BOSS_CLAUDE_BIN: writeReadyClaude(root, claudeSentinelA),
    BOSS_CODEX_BIN: writeReadyCodex(root, codexSentinelA),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinelA),
  })

  const resA = runPicker(['pick', '--self', 'claude', '--repo', repoA], { env: envA, cwd: root })
  assert.equal(resA.status, 0, `expected exit 0, stderr: ${resA.stderr}`)
  const outA = parseSingleJsonLine(resA.stdout)
  assert.deepEqual(outA, { agent: 'antigravity', skipped: [], reason: '' })
  assert.equal(fs.existsSync(agySentinelA), true, 'first candidate (antigravity) must be probed')
  assert.equal(
    fs.existsSync(codexSentinelA),
    false,
    'later candidate (codex) must never be spawned',
  )
  assert.equal(fs.existsSync(claudeSentinelA), false, 'self (claude) must never be spawned')

  const repoB = path.join(root, 'repo-b')
  fs.mkdirSync(repoB)
  writeSkillConfig(repoB, { review: { secondModel: ['codex', 'antigravity'] } })

  const codexSentinelB = path.join(root, 'codex-b.called')
  const agySentinelB = path.join(root, 'agy-b.called')
  const claudeSentinelB = path.join(root, 'claude-b.called')

  const envB = cleanEnv({
    BOSS_CLAUDE_BIN: writeReadyClaude(root, claudeSentinelB),
    BOSS_CODEX_BIN: writeReadyCodex(root, codexSentinelB),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinelB),
  })

  const resB = runPicker(['pick', '--self', 'claude', '--repo', repoB], { env: envB, cwd: root })
  assert.equal(resB.status, 0, `expected exit 0, stderr: ${resB.stderr}`)
  const outB = parseSingleJsonLine(resB.stdout)
  assert.deepEqual(outB, { agent: 'codex', skipped: [], reason: '' })
  assert.equal(fs.existsSync(codexSentinelB), true, 'first candidate (codex) must be probed')
  assert.equal(
    fs.existsSync(agySentinelB),
    false,
    'later candidate (antigravity) must never be spawned',
  )
  assert.equal(fs.existsSync(claudeSentinelB), false, 'self (claude) must never be spawned')
})

test('claude skip reason uses diagnoseClaudeFailure format matching claude-review probe stderr', (t) => {
  const root = tempDir('second-model-claude-skip-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)

  const claudeSentinel = path.join(root, 'claude.called')
  const agySentinel = path.join(root, 'agy.called')
  const codexSentinel = path.join(root, 'codex.called')

  const env = cleanEnv({
    BOSS_CLAUDE_BIN: writeNotAuthedClaude(root, claudeSentinel),
    BOSS_CODEX_BIN: writeReadyCodex(root, codexSentinel),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinel),
  })

  const res = runPicker(['pick', '--self', 'codex', '--repo', repoDir], { env, cwd: root })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)

  const out = parseSingleJsonLine(res.stdout)
  assert.equal(out.agent, 'antigravity')
  assert.equal(out.skipped.length, 1)
  assert.equal(out.skipped[0].agent, 'claude')
  assert.match(out.skipped[0].reason, /^claude-review: not_authed:/)
  assert.match(out.skipped[0].reason, /credentials: present=none loggedIn=false authMethod=none/)
  assert.equal(out.reason, `skipped claude (${out.skipped[0].reason})`)
  assert.equal(fs.existsSync(codexSentinel), false, 'self (codex) must never be probed')
})

test('review.secondModel: false returns agent null without probing any candidate', (t) => {
  const root = tempDir('second-model-false-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)
  writeSkillConfig(repoDir, { review: { secondModel: false } })

  const claudeSentinel = path.join(root, 'claude.called')
  const codexSentinel = path.join(root, 'codex.called')
  const agySentinel = path.join(root, 'agy.called')

  const env = cleanEnv({
    BOSS_CLAUDE_BIN: writeReadyClaude(root, claudeSentinel),
    BOSS_CODEX_BIN: writeReadyCodex(root, codexSentinel),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinel),
  })

  const res = runPicker(['pick', '--self', 'claude', '--repo', repoDir], { env, cwd: root })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)

  const out = parseSingleJsonLine(res.stdout)
  assert.deepEqual(out, {
    agent: null,
    skipped: [],
    reason: 'review.secondModel is false',
  })
  assert.equal(fs.existsSync(claudeSentinel), false)
  assert.equal(fs.existsSync(codexSentinel), false)
  assert.equal(fs.existsSync(agySentinel), false)
})

test('only self configured returns agent null with explanatory reason and spawns no fakes', (t) => {
  const root = tempDir('second-model-only-self-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)
  writeSkillConfig(repoDir, { review: { secondModel: ['claude'] } })

  const claudeSentinel = path.join(root, 'claude.called')
  const codexSentinel = path.join(root, 'codex.called')
  const agySentinel = path.join(root, 'agy.called')

  const env = cleanEnv({
    BOSS_CLAUDE_BIN: writeReadyClaude(root, claudeSentinel),
    BOSS_CODEX_BIN: writeReadyCodex(root, codexSentinel),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinel),
  })

  const res = runPicker(['pick', '--self', 'claude', '--repo', repoDir], { env, cwd: root })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)

  const out = parseSingleJsonLine(res.stdout)
  assert.deepEqual(out, {
    agent: null,
    skipped: [],
    reason: 'no second-model candidate other than claude',
  })
  assert.equal(fs.existsSync(claudeSentinel), false)
  assert.equal(fs.existsSync(codexSentinel), false)
  assert.equal(fs.existsSync(agySentinel), false)
})

test('all candidates failing probe returns agent null with every skipped candidate named and exits 0', (t) => {
  const root = tempDir('second-model-all-fail-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)

  const agySentinel = path.join(root, 'agy.called')
  const env = cleanEnv({
    BOSS_CLAUDE_BIN: path.join(root, 'missing-claude'),
    BOSS_CODEX_BIN: path.join(root, 'missing-codex'),
    BOSS_ANTIGRAVITY_BIN: writeNotAuthedAntigravity(root, agySentinel),
  })

  const res = runPicker(['pick', '--self', 'claude', '--repo', repoDir], { env, cwd: root })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)

  const out = parseSingleJsonLine(res.stdout)
  assert.equal(out.agent, null)
  assert.equal(out.skipped.length, 2)
  assert.equal(out.skipped[0].agent, 'codex')
  assert.match(out.skipped[0].reason, /^codex-review: not_installed:/)
  assert.equal(out.skipped[1].agent, 'antigravity')
  assert.match(out.skipped[1].reason, /^antigravity-review: not_authed:/)
  assert.equal(
    out.reason,
    `no second-model candidate ready: skipped codex (${out.skipped[0].reason}); skipped antigravity (${out.skipped[1].reason})`,
  )
})

test('default order with --self antigravity picks ready codex and never probes claude or self', (t) => {
  const root = tempDir('second-model-self-agy-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)

  const codexSentinel = path.join(root, 'codex.called')
  const claudeSentinel = path.join(root, 'claude.called')
  const agySentinel = path.join(root, 'agy.called')

  const env = cleanEnv({
    BOSS_CODEX_BIN: writeReadyCodex(root, codexSentinel),
    BOSS_CLAUDE_BIN: writeReadyClaude(root, claudeSentinel),
    BOSS_ANTIGRAVITY_BIN: writeReadyAntigravity(root, agySentinel),
  })

  const res = runPicker(['pick', '--self', 'antigravity', '--repo', repoDir], { env, cwd: root })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)

  const out = parseSingleJsonLine(res.stdout)
  assert.deepEqual(out, { agent: 'codex', skipped: [], reason: '' })
  assert.equal(fs.existsSync(codexSentinel), true, 'codex should be probed first')
  assert.equal(fs.existsSync(claudeSentinel), false, 'later candidate (claude) must not be spawned')
  assert.equal(fs.existsSync(agySentinel), false, 'self (antigravity) must never be probed')
})

test('omitting --repo defaults to process.cwd()', (t) => {
  const root = tempDir('second-model-cwd-', t)
  const repoDir = path.join(root, 'repo')
  fs.mkdirSync(repoDir)
  writeSkillConfig(repoDir, { review: { secondModel: false } })

  const env = cleanEnv({
    BOSS_CLAUDE_BIN: path.join(root, 'missing-claude'),
    BOSS_CODEX_BIN: path.join(root, 'missing-codex'),
    BOSS_ANTIGRAVITY_BIN: path.join(root, 'missing-agy'),
  })

  const res = runPicker(['pick', '--self', 'antigravity'], { env, cwd: repoDir })
  assert.equal(res.status, 0, `expected exit 0, stderr: ${res.stderr}`)
  const out = parseSingleJsonLine(res.stdout)
  assert.deepEqual(out, {
    agent: null,
    skipped: [],
    reason: 'review.secondModel is false',
  })
})

test('usage errors write error and usage to stderr and exit 2', (t) => {
  const root = tempDir('second-model-usage-', t)
  const env = cleanEnv()

  const cases = [
    { name: 'no arguments', args: [] },
    { name: 'bad subcommand', args: ['probe', '--self', 'claude'] },
    { name: 'missing --self', args: ['pick'] },
    { name: 'invalid --self', args: ['pick', '--self', 'foo'] },
    { name: 'unknown flag', args: ['pick', '--self', 'claude', '--unknown'] },
    { name: 'extra positional', args: ['pick', 'extra', '--self', 'claude'] },
    { name: 'empty --repo', args: ['pick', '--self', 'claude', '--repo', ''] },
  ]

  for (const { name, args } of cases) {
    const res = runPicker(args, { env, cwd: root })
    assert.equal(
      res.status,
      2,
      `${name}: expected exit 2, got ${res.status} (stderr: ${res.stderr})`,
    )
    assert.equal(res.stdout, '', `${name}: expected empty stdout`)
    assert.match(res.stderr, /usage:/i, `${name}: expected usage on stderr`)
  }
})
