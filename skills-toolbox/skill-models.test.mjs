import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { tempDir } from '../scripts/test-infra/test-tmpdir.mjs'
import { resolveConfiguredModel, resolveRoleModel } from './skill-models.mjs'

const SCRIPT_PATH = fileURLToPath(new URL('./skill-models.mjs', import.meta.url))

test('resolveRoleModel reads a string for every agent and an object per agent', () => {
  const models = { verifyJudge: 'opus', reviewSecondModel: { codex: 'gpt-5.5' } }
  for (const agent of ['claude', 'codex', 'antigravity']) {
    assert.deepEqual(resolveRoleModel(models, 'verifyJudge', agent), {
      model: 'opus',
      warning: null,
    })
  }
  assert.deepEqual(resolveRoleModel(models, 'reviewSecondModel', 'codex'), {
    model: 'gpt-5.5',
    warning: null,
  })
  assert.deepEqual(resolveRoleModel(models, 'reviewSecondModel', 'antigravity'), {
    model: null,
    warning: null,
  })
  assert.deepEqual(resolveRoleModel(models, 'reviewVerifier', 'claude'), {
    model: null,
    warning: null,
  })
  assert.deepEqual(resolveRoleModel(undefined, 'verifyJudge', 'claude'), {
    model: null,
    warning: null,
  })
})

test('resolveRoleModel warns and resolves nothing for a malformed value', () => {
  const cases = [
    ['sonnet', /^models must be an object/],
    [{ verifyJudge: 7 }, /^models\.verifyJudge must be a model name/],
    [{ verifyJudge: '--dangerously-skip-permissions' }, /^models\.verifyJudge must be/],
    [{ verifyJudge: 'two words' }, /^models\.verifyJudge must be/],
    [{ verifyJudge: '' }, /^models\.verifyJudge must be/],
    [{ verifyJudge: { claude: ['opus'] } }, /^models\.verifyJudge\.claude must be/],
    [{ verifyJudge: { gemini: 'pro', claude: 'opus' } }, /names unknown agent gemini/],
  ]
  for (const [models, warning] of cases) {
    const resolved = resolveRoleModel(models, 'verifyJudge', 'claude')
    assert.equal(resolved.model, null, JSON.stringify(models))
    assert.match(resolved.warning ?? '', warning)
  }
})

function resolveCli(cwd, ...args) {
  return spawnSync(process.execPath, [SCRIPT_PATH, 'resolve', ...args], {
    cwd,
    encoding: 'utf8',
    env: { PATH: process.env.PATH, HOME: cwd },
  })
}

test('CLI prints the configured model, nothing when unset, and warns on an unknown role key', (t) => {
  const repo = tempDir('skill-models-', t)
  const models = { verifyJudge: 'opus', reviewSecondModel: { antigravity: 'gemini-3-pro' }, x: 'y' }
  fs.writeFileSync(path.join(repo, '.boss-skills.json'), JSON.stringify({ models }))

  const judge = resolveCli(repo, '--role', 'verifyJudge', '--agent', 'codex')
  assert.equal(judge.status, 0, judge.stderr)
  assert.equal(judge.stdout, 'opus\n')
  assert.match(judge.stderr, /models\.x is not a known key; ignored/)

  const second = resolveCli(repo, '--role', 'reviewSecondModel', '--agent', 'antigravity')
  assert.equal(second.stdout, 'gemini-3-pro\n')

  const unset = resolveCli(repo, '--role', 'reviewSecondModel', '--agent', 'claude')
  assert.equal(unset.status, 0, unset.stderr)
  assert.equal(unset.stdout, '')
})

test('CLI with --root reads only that tree, so a head config cannot pick its own graders', (t) => {
  const head = tempDir('skill-models-head-', t)
  const trusted = path.join(head, 'trusted')
  const bare = path.join(head, 'bare')
  fs.mkdirSync(trusted)
  fs.mkdirSync(bare)
  fs.writeFileSync(
    path.join(head, '.boss-skills.json'),
    JSON.stringify({ models: { verifyJudge: 'haiku', verifySecondJudge: 'weak-model' } }),
  )
  fs.writeFileSync(
    path.join(trusted, '.boss-skills.json'),
    JSON.stringify({ models: { verifyJudge: 'opus' } }),
  )

  const judge = resolveCli(head, '--role', 'verifyJudge', '--agent', 'claude', '--root', trusted)
  assert.equal(judge.status, 0, judge.stderr)
  assert.equal(judge.stdout, 'opus\n')

  const headOnly = ['--role', 'verifySecondJudge', '--agent', 'codex']
  assert.equal(resolveCli(head, ...headOnly).stdout, 'weak-model\n')
  const second = resolveCli(head, ...headOnly, '--root', trusted)
  assert.equal(second.status, 0, second.stderr)
  assert.equal(second.stdout, '')

  const noFile = resolveCli(head, '--role', 'verifyJudge', '--agent', 'claude', '--root', bare)
  assert.equal(noFile.status, 0, noFile.stderr)
  assert.equal(noFile.stdout, '')

  for (const root of ['', '.', path.join(head, 'missing')]) {
    const res = resolveCli(head, '--role', 'verifyJudge', '--agent', 'claude', '--root', root)
    assert.equal(res.status, 0, res.stderr)
    assert.equal(res.stdout, '', JSON.stringify(root))
    assert.match(res.stderr, /is not an absolute directory; using the skill's default model/)
  }
})

test('CLI prints nothing and exits 0 when the config cannot load', (t) => {
  const repo = tempDir('skill-models-broken-', t)
  fs.writeFileSync(path.join(repo, '.boss-skills.json'), '{ not json')
  const res = resolveCli(repo, '--role', 'verifyJudge', '--agent', 'claude')
  assert.equal(res.status, 0)
  assert.equal(res.stdout, '')
  assert.match(res.stderr, /^skill-models: .*not valid JSON.*using the skill's default model/)
})

test('CLI rejects an unknown role, agent or verb with exit 2', (t) => {
  const repo = tempDir('skill-models-usage-', t)
  for (const args of [
    ['--role', 'nope', '--agent', 'claude'],
    ['--role', 'verifyJudge', '--agent', 'gemini'],
    ['--role', 'verifyJudge'],
  ]) {
    const res = resolveCli(repo, ...args)
    assert.equal(res.status, 2, args.join(' '))
    assert.equal(res.stdout, '')
  }
  const verb = spawnSync(process.execPath, [SCRIPT_PATH, 'list'], { encoding: 'utf8' })
  assert.equal(verb.status, 2)
})

test('CLI resolves the epic child model per agent without warning', (t) => {
  const repo = tempDir('skill-models-', t)
  const models = { epicChild: { claude: 'sonnet[1m]' } }
  fs.writeFileSync(path.join(repo, '.boss-skills.json'), JSON.stringify({ models }))

  const child = resolveCli(repo, '--role', 'epicChild', '--agent', 'claude')
  assert.equal(child.status, 0, child.stderr)
  assert.equal(child.stdout, 'sonnet[1m]\n')
  assert.equal(child.stderr, '')
})

test('CLI resolves an unconfigured epic child to opus[1m] on claude and to nothing elsewhere', (t) => {
  const bare = tempDir('skill-models-bare-', t)
  const claude = resolveCli(bare, '--role', 'epicChild', '--agent', 'claude')
  assert.equal(claude.status, 0, claude.stderr)
  assert.equal(claude.stdout, 'opus[1m]\n')
  for (const agent of ['codex', 'antigravity']) {
    const other = resolveCli(bare, '--role', 'epicChild', '--agent', agent)
    assert.equal(other.status, 0, other.stderr)
    assert.equal(other.stdout, '', agent)
  }

  const codexOnly = tempDir('skill-models-codex-only-', t)
  fs.writeFileSync(
    path.join(codexOnly, '.boss-skills.json'),
    JSON.stringify({ models: { epicChild: { codex: 'gpt-5.5' } } }),
  )
  assert.equal(
    resolveCli(codexOnly, '--role', 'epicChild', '--agent', 'claude').stdout,
    'opus[1m]\n',
  )

  const broken = tempDir('skill-models-broken-epic-', t)
  fs.writeFileSync(path.join(broken, '.boss-skills.json'), '{ not json')
  assert.equal(resolveCli(broken, '--role', 'epicChild', '--agent', 'claude').stdout, 'opus[1m]\n')
})

test('resolveConfiguredModel reads from root without falling back to cwd and warns on stderr', (t) => {
  const head = tempDir('skill-models-helper-', t)
  const trusted = path.join(head, 'trusted')
  fs.mkdirSync(trusted)
  fs.writeFileSync(
    path.join(head, '.boss-skills.json'),
    JSON.stringify({ models: { verifySecondJudge: { antigravity: 'untrusted-model' } } }),
  )
  fs.writeFileSync(
    path.join(trusted, '.boss-skills.json'),
    JSON.stringify({ models: { verifySecondJudge: { antigravity: 'gemini-3-pro' } } }),
  )

  const warnings = []
  const capture = (chunk) => warnings.push(chunk)

  assert.equal(
    resolveConfiguredModel({
      role: 'verifySecondJudge',
      agent: 'antigravity',
      root: trusted,
      cwd: head,
      stderr: capture,
    }),
    'gemini-3-pro',
  )
  assert.equal(warnings.length, 0)

  assert.equal(
    resolveConfiguredModel({
      role: 'verifySecondJudge',
      agent: 'antigravity',
      root: '',
      cwd: head,
      stderr: capture,
    }),
    null,
  )
  assert.match(warnings.join(''), /is not an absolute directory/)

  assert.equal(
    resolveConfiguredModel({
      role: 'epicChild',
      agent: 'claude',
      root: trusted,
      cwd: head,
      stderr: capture,
    }),
    'opus[1m]',
  )
})
