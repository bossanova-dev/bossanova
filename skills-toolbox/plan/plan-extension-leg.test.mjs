import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { DEFAULT_DISPATCH_LEG_TIMEOUT_MS } from '../bs-dispatch-await.mjs'

const scriptPath = fileURLToPath(new URL('./plan-extension-leg.mjs', import.meta.url))

function writeExtension(root, name, extraLines = []) {
  const dir = path.join(root, '.claude', 'skills', name)
  fs.mkdirSync(dir, { recursive: true })
  fs.writeFileSync(
    path.join(dir, 'SKILL.md'),
    [
      '---',
      `name: ${name}`,
      'x-boss-extension:',
      '  extends: boss-plan',
      '  role: plan-reviewer',
      ...extraLines,
      '---',
      '',
      `# ${name}`,
      '',
    ].join('\n'),
  )
}

function runCli(args, { cwd = process.cwd(), env = process.env } = {}) {
  return spawnSync(process.execPath, [scriptPath, ...args], {
    cwd,
    env,
    encoding: 'utf8',
  })
}

test('deadline prints declared leg, env/default for undeclared, and exits 2 for unknown extension', () => {
  const root = tempDir('plan-ext-leg-')
  writeExtension(root, 'boss-plan-slow', ['  legTimeoutMs: 900000'])
  writeExtension(root, 'boss-plan-fast')

  const baseEnv = { PATH: process.env.PATH }
  const declared = runCli(
    ['deadline', '--core', 'boss-plan', '--role', 'plan-reviewer', '--name', 'boss-plan-slow', '--root', root],
    { env: baseEnv },
  )
  assert.equal(declared.status, 0, declared.stderr)
  assert.equal(declared.stdout.trim(), '900000')

  const undeclared = runCli(
    ['deadline', '--core', 'boss-plan', '--role', 'plan-reviewer', '--name', 'boss-plan-fast', '--root', root],
    { env: baseEnv },
  )
  assert.equal(undeclared.status, 0, undeclared.stderr)
  assert.equal(undeclared.stdout.trim(), String(DEFAULT_DISPATCH_LEG_TIMEOUT_MS))

  const raisedByEnv = runCli(
    ['deadline', '--core', 'boss-plan', '--role', 'plan-reviewer', '--name', 'boss-plan-slow', '--root', root],
    { env: { ...baseEnv, BOSS_SKILL_EXTENSION_TIMEOUT_MS: '1200000' } },
  )
  assert.equal(raisedByEnv.status, 0, raisedByEnv.stderr)
  assert.equal(raisedByEnv.stdout.trim(), '1200000')

  const unknown = runCli(
    ['deadline', '--core', 'boss-plan', '--role', 'plan-reviewer', '--name', 'boss-plan-typo', '--root', root],
    { env: baseEnv },
  )
  assert.equal(unknown.status, 2)
  assert.equal(unknown.stdout, '')
})

test('deadline with no --root resolves a repo-local extension from cwd', () => {
  const root = tempDir('plan-ext-cwd-')
  writeExtension(root, 'boss-plan-feature-map', ['  legTimeoutMs: 420000'])

  const res = runCli(
    ['deadline', '--core', 'boss-plan', '--role', 'plan-reviewer', '--name', 'boss-plan-feature-map'],
    { cwd: root, env: { PATH: process.env.PATH } },
  )
  assert.equal(res.status, 0, res.stderr)
  assert.equal(res.stdout.trim(), '420000')
})

test('settle skips on exit 96 timeout, buffers extension-failed, then folds and retracts on late valid envelope', () => {
  const root = tempDir('plan-ext-settle-')
  writeExtension(root, 'boss-plan-premises', ['  legTimeoutMs: 900000'])
  const buffer = path.join(root, 'notes-buffer.jsonl')
  const outPath = path.join(root, 'out.json')
  const env = { PATH: process.env.PATH, BOSS_AGENT_SESSION_ID: 'run-settle-1' }

  const skipped = runCli(
    [
      'settle',
      '--core',
      'boss-plan',
      '--role',
      'plan-reviewer',
      '--name',
      'boss-plan-premises',
      '--out',
      outPath,
      '--wait-exit',
      '96',
      '--root',
      root,
      '--buffer',
      buffer,
    ],
    { env },
  )
  assert.equal(skipped.status, 0, skipped.stderr)
  assert.deepEqual(JSON.parse(skipped.stdout), {
    action: 'skip',
    reason: 'timed out after 900000ms',
    recorded: true,
  })
  const lines = fs
    .readFileSync(buffer, 'utf8')
    .split('\n')
    .filter(Boolean)
    .map((line) => JSON.parse(line))
  assert.equal(lines.length, 1)
  assert.equal(lines[0].trigger, 'extension-failed')
  assert.equal(lines[0].where, 'boss-plan-premises')

  fs.writeFileSync(
    outPath,
    JSON.stringify({
      ok: true,
      extension: 'boss-plan-premises',
      role: 'plan-reviewer',
      items: [],
    }),
  )
  const folded = runCli(
    [
      'settle',
      '--core',
      'boss-plan',
      '--role',
      'plan-reviewer',
      '--name',
      'boss-plan-premises',
      '--out',
      outPath,
      '--wait-exit',
      '96',
      '--root',
      root,
      '--buffer',
      buffer,
    ],
    { env },
  )
  assert.equal(folded.status, 0, folded.stderr)
  assert.deepEqual(JSON.parse(folded.stdout), { action: 'fold', retracted: 1 })
  assert.equal(fs.readFileSync(buffer, 'utf8'), '')
})

test('settle skips with validation error on an invalid envelope and abandoned on exit 97', () => {
  const root = tempDir('plan-ext-invalid-')
  writeExtension(root, 'boss-plan-premises', ['  legTimeoutMs: 900000'])
  const buffer = path.join(root, 'notes-buffer.jsonl')
  const outPath = path.join(root, 'out.json')
  const env = { PATH: process.env.PATH, BOSS_AGENT_SESSION_ID: 'run-settle-2' }

  const abandoned = runCli(
    [
      'settle',
      '--core',
      'boss-plan',
      '--role',
      'plan-reviewer',
      '--name',
      'boss-plan-premises',
      '--out',
      outPath,
      '--wait-exit',
      '97',
      '--root',
      root,
      '--buffer',
      buffer,
    ],
    { env },
  )
  assert.equal(abandoned.status, 0, abandoned.stderr)
  assert.deepEqual(JSON.parse(abandoned.stdout), {
    action: 'skip',
    reason: 'abandoned',
    recorded: true,
  })

  fs.writeFileSync(
    outPath,
    JSON.stringify({
      ok: false,
      extension: 'boss-plan-premises',
      role: 'plan-reviewer',
      items: [],
      error: 'lens crashed',
    }),
  )
  const invalid = runCli(
    [
      'settle',
      '--core',
      'boss-plan',
      '--role',
      'plan-reviewer',
      '--name',
      'boss-plan-premises',
      '--out',
      outPath,
      '--root',
      root,
      '--buffer',
      buffer,
    ],
    { env },
  )
  assert.equal(invalid.status, 0, invalid.stderr)
  const parsed = JSON.parse(invalid.stdout)
  assert.equal(parsed.action, 'skip')
  assert.equal(parsed.recorded, true)
  assert.match(parsed.reason, /lens crashed/)
})
