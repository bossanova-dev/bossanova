import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { tempDir } from '../scripts/test-infra/test-tmpdir.mjs'
import {
  codexSessionEffort,
  isVendorSubagentModel,
  resolveConfiguredModel,
  resolveDispatch,
  resolveRoleModel,
  resolveSubagentPoolRoles,
  sameDispatch,
} from './skill-models.mjs'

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

function dispatchCli(cwd, env, ...args) {
  const res = spawnSync(process.execPath, [SCRIPT_PATH, 'dispatch', ...args], {
    cwd,
    encoding: 'utf8',
    env: { PATH: process.env.PATH, HOME: cwd, ...env },
  })
  return { ...res, spec: res.status === 0 ? JSON.parse(res.stdout) : null }
}

test('dispatch runs an unconfigured judgement role on the dispatcher model at the family effort', (t) => {
  const bare = tempDir('skill-models-dispatch-', t)
  for (const [self, expected] of [
    ['opus', { model: 'opus', effort: 'medium' }],
    ['claude-opus-5-5', { model: 'opus', effort: 'medium' }],
    ['sonnet', { model: 'sonnet', effort: 'high' }],
    ['fable', { model: 'fable', effort: null }],
  ]) {
    const res = dispatchCli(
      bare,
      {},
      '--role',
      'reviewCorrectness',
      '--agent',
      'claude',
      '--self',
      self,
    )
    assert.equal(res.status, 0, res.stderr)
    assert.deepEqual(res.spec, expected, self)
  }
  for (const role of ['planChild', 'reviewMember', 'verifyResolution']) {
    const res = dispatchCli(bare, {}, '--role', role, '--agent', 'claude', '--self', 'opus')
    assert.deepEqual(res.spec, { model: 'opus', effort: 'medium' }, role)
  }
  const hard = dispatchCli(
    bare,
    {},
    '--role',
    'buildImplementerHard',
    '--agent',
    'claude',
    '--self',
    'opus',
  )
  assert.deepEqual(hard.spec, { model: 'opus', effort: 'medium' })
})

test('dispatch leaves a routine role on the harness default and names the effort that model needs', (t) => {
  const bare = tempDir('skill-models-dispatch-routine-', t)
  const args = ['--role', 'buildImplementer', '--agent', 'claude', '--self', 'opus']
  const envSonnet = dispatchCli(bare, { CLAUDE_CODE_SUBAGENT_MODEL: 'sonnet' }, ...args)
  assert.equal(envSonnet.status, 0, envSonnet.stderr)
  assert.deepEqual(envSonnet.spec, { model: null, effort: 'high' })
  assert.deepEqual(dispatchCli(bare, {}, ...args).spec, { model: null, effort: 'medium' })
  assert.deepEqual(dispatchCli(bare, { CLAUDE_CODE_SUBAGENT_MODEL: '' }, ...args).spec, {
    model: null,
    effort: 'medium',
  })
})

test('dispatch keeps the verify judge at high effort on any Claude model', (t) => {
  const repo = tempDir('skill-models-dispatch-judge-', t)
  assert.deepEqual(
    dispatchCli(repo, {}, '--role', 'verifyJudge', '--agent', 'claude', '--self', 'opus').spec,
    { model: 'opus', effort: 'high' },
  )
  fs.writeFileSync(
    path.join(repo, '.boss-skills.json'),
    JSON.stringify({ models: { verifyJudge: 'sonnet', verifyResolution: 'sonnet' } }),
  )
  assert.deepEqual(
    dispatchCli(repo, {}, '--role', 'verifyJudge', '--agent', 'claude', '--self', 'opus').spec,
    { model: 'sonnet', effort: 'high' },
  )
  assert.deepEqual(
    dispatchCli(repo, {}, '--role', 'verifyResolution', '--agent', 'claude', '--self', 'opus').spec,
    { model: 'sonnet', effort: 'high' },
  )
})

test('dispatch names a configured model verbatim with its family effort', (t) => {
  const repo = tempDir('skill-models-dispatch-config-', t)
  fs.writeFileSync(
    path.join(repo, '.boss-skills.json'),
    JSON.stringify({ models: { buildImplementer: 'claude-sonnet-5-5', reviewMember: 'haiku' } }),
  )
  const routine = ['--agent', 'claude', '--self', 'opus']
  const implementer = dispatchCli(
    repo,
    { CLAUDE_CODE_SUBAGENT_MODEL: 'opus' },
    '--role',
    'buildImplementer',
    ...routine,
  )
  assert.deepEqual(implementer.spec, { model: 'claude-sonnet-5-5', effort: 'high' })
  assert.deepEqual(dispatchCli(repo, {}, '--role', 'reviewMember', ...routine).spec, {
    model: 'haiku',
    effort: null,
  })
})

test('dispatch with --root reads only that tree', (t) => {
  const head = tempDir('skill-models-dispatch-root-', t)
  const trusted = path.join(head, 'trusted')
  fs.mkdirSync(trusted)
  fs.writeFileSync(
    path.join(head, '.boss-skills.json'),
    JSON.stringify({ models: { verifyJudge: 'haiku' } }),
  )
  fs.writeFileSync(path.join(trusted, '.boss-skills.json'), JSON.stringify({ models: {} }))
  const args = ['--role', 'verifyJudge', '--agent', 'claude', '--self', 'opus']
  assert.equal(dispatchCli(head, {}, ...args).spec.model, 'haiku')
  assert.deepEqual(dispatchCli(head, {}, ...args, '--root', trusted).spec, {
    model: 'opus',
    effort: 'high',
  })
})

test('dispatch starts every Codex subagent without the parent history, names no effort for Codex or Antigravity and keeps their model choice', (t) => {
  const repo = tempDir('skill-models-dispatch-agents-', t)
  fs.writeFileSync(
    path.join(repo, '.boss-skills.json'),
    JSON.stringify({ models: { buildImplementer: { codex: 'gpt-5.5-mini' } } }),
  )
  for (const [agent, self, role, expected] of [
    ['codex', 'gpt-5.5', 'verifyJudge', { model: 'gpt-5.5', effort: null, forkTurns: 'none' }],
    [
      'codex',
      'gpt-5.5',
      'buildImplementer',
      { model: 'gpt-5.5-mini', effort: null, forkTurns: 'none' },
    ],
    ['codex', 'gpt-5.5', 'reviewGuidelines', { model: null, effort: null, forkTurns: 'none' }],
    ['antigravity', 'pro', 'reviewSecurity', { model: 'pro', effort: null }],
    ['antigravity', 'pro', 'reviewGuidelines', { model: null, effort: null }],
  ]) {
    const res = dispatchCli(
      repo,
      { CLAUDE_CODE_SUBAGENT_MODEL: 'sonnet' },
      '--role',
      role,
      '--agent',
      agent,
      '--self',
      self,
    )
    assert.equal(res.status, 0, res.stderr)
    assert.deepEqual(res.spec, expected, `${agent} ${role}`)
  }
})

test('dispatch requires a well-formed --self and resolve refuses one', (t) => {
  const repo = tempDir('skill-models-dispatch-usage-', t)
  for (const args of [
    ['--role', 'verifyJudge', '--agent', 'claude'],
    ['--role', 'verifyJudge', '--agent', 'claude', '--self', '--max'],
  ]) {
    const res = dispatchCli(repo, {}, ...args)
    assert.equal(res.status, 2, args.join(' '))
    assert.equal(res.stdout, '')
  }
  const resolve = resolveCli(repo, '--role', 'verifyJudge', '--agent', 'claude', '--self', 'opus')
  assert.equal(resolve.status, 2)
})

test('a dispatch naming no model runs the dispatcher model on codex and antigravity', () => {
  const inherited = { model: null, effort: null }
  for (const [agent, self] of [
    ['codex', 'gpt-5.5'],
    ['antigravity', 'pro'],
  ]) {
    const context = { agent, self, env: {} }
    assert.equal(sameDispatch(inherited, { model: self, effort: null }, context), true, agent)
    assert.equal(sameDispatch(inherited, { model: 'flash', effort: null }, context), false, agent)
    assert.equal(sameDispatch(inherited, { model: self, effort: 'high' }, context), false, agent)
  }
})

test('on codex a dispatch naming no effort runs the session effort, when it is known', () => {
  const inherited = { model: null, effort: null }
  const high = { model: 'gpt-5.5', effort: 'high' }
  const context = { agent: 'codex', self: 'gpt-5.5', env: {} }
  assert.equal(sameDispatch(inherited, high, { ...context, selfEffort: 'high' }), true)
  assert.equal(sameDispatch(inherited, high, { ...context, selfEffort: 'medium' }), false)
  assert.equal(sameDispatch(inherited, high, { ...context, selfEffort: null }), false)
  assert.equal(sameDispatch(inherited, high, context), false)
  for (const agent of ['claude', 'antigravity']) {
    const other = { agent, self: 'gpt-5.5', env: {}, selfEffort: 'high' }
    assert.equal(sameDispatch(inherited, high, other), false, agent)
  }
})

test("the codex session effort is its rollout's latest turn effort, read past long trailing events", (t) => {
  const home = tempDir('skill-models-codex-home-', t)
  const thread = '01a27da9-4a87-7ad0-bbec-96a7164196ed'
  const day = path.join(home, 'sessions', '2026', '12', '16')
  fs.mkdirSync(day, { recursive: true })
  const rollout = path.join(day, `rollout-2026-12-16T16-02-56-${thread}.jsonl`)
  const turn = (effort) => JSON.stringify({ type: 'turn_context', payload: { effort } })
  const output = JSON.stringify({ type: 'event_msg', payload: { text: 'é'.repeat(1_700_000) } })
  fs.writeFileSync(rollout, [turn('low'), turn('high'), output, output, ''].join('\n'))
  const env = { CODEX_HOME: home, CODEX_THREAD_ID: thread }
  assert.equal(codexSessionEffort(env), 'high')

  fs.appendFileSync(rollout, `${turn('medium')}\n`)
  assert.equal(codexSessionEffort(env), 'medium')

  fs.appendFileSync(rollout, `${turn(null)}\n`)
  assert.equal(codexSessionEffort(env), null)

  assert.equal(codexSessionEffort({ CODEX_HOME: home }), null)
  assert.equal(codexSessionEffort({ CODEX_HOME: home, CODEX_THREAD_ID: 'other' }), null)

  fs.appendFileSync(rollout, `${turn('xhigh')}\n`)
  const user = tempDir('skill-models-home-', t)
  fs.mkdirSync(path.join(user, '.codex'))
  fs.renameSync(path.join(home, 'sessions'), path.join(user, '.codex', 'sessions'))
  assert.equal(codexSessionEffort({ HOME: user, CODEX_THREAD_ID: thread }), 'xhigh')
})

test('a vendor subagent model is any CLAUDE_CODE_SUBAGENT_MODEL that is not an Anthropic alias or claude- id', () => {
  for (const vendor of ['glm-5.4', 'kimi-k2', 'anthropic/claude-sonnet-4', 'gpt-5.5']) {
    assert.equal(isVendorSubagentModel(vendor), true, vendor)
  }
  for (const anthropic of [
    'opus',
    'sonnet',
    'haiku',
    'fable',
    'opus[1m]',
    'sonnet[1m]',
    'claude-opus-5-5',
    'claude-sonnet-5-5[1m]',
  ]) {
    assert.equal(isVendorSubagentModel(anthropic), false, anthropic)
  }
  for (const none of [undefined, null, '', '  ']) {
    assert.equal(isVendorSubagentModel(none), false, String(none))
  }
})

test('resolveSubagentPoolRoles defaults to the build implementer and warns on a malformed value', () => {
  assert.deepEqual(resolveSubagentPoolRoles(undefined), {
    roles: ['buildImplementer'],
    warning: null,
  })
  assert.deepEqual(resolveSubagentPoolRoles([]), { roles: [], warning: null })
  assert.deepEqual(resolveSubagentPoolRoles(['buildImplementer', 'epicChild']), {
    roles: ['buildImplementer', 'epicChild'],
    warning: null,
  })
  for (const bad of ['buildImplementer', {}, 7, ['nope'], ['buildImplementer', 3]]) {
    const resolved = resolveSubagentPoolRoles(bad)
    assert.deepEqual(resolved.roles, ['buildImplementer'], JSON.stringify(bad))
    assert.match(resolved.warning ?? '', /subagentPoolRoles/)
  }
})

/**
 * The Claude dispatch for `role` in a checkout whose `.boss-skills.json` is `config`.
 * @param {import('node:test').TestContext} t
 */
function poolDispatch(t, config, role, subagentModel, agent = 'claude') {
  const cwd = tempDir('skill-models-pool-', t)
  if (config) fs.writeFileSync(path.join(cwd, '.boss-skills.json'), JSON.stringify(config))
  const warnings = []
  const env = subagentModel === undefined ? {} : { CLAUDE_CODE_SUBAGENT_MODEL: subagentModel }
  const spec = resolveDispatch({
    role,
    agent,
    self: 'opus',
    cwd,
    env,
    stderr: (chunk) => warnings.push(chunk),
  })
  return { spec, warnings: warnings.join('') }
}

const ROUTINE_REVIEW_ROLES = [
  'reviewGuidelines',
  'reviewVerifier',
  'verifyIntent',
  'verifyProofAuthor',
  'verifyExtension',
  'verifySecondJudge',
]

test('with a vendor pool active only the allowlisted roles stay on it; the rest name sonnet', (t) => {
  for (const role of ROUTINE_REVIEW_ROLES) {
    const { spec, warnings } = poolDispatch(t, null, role, 'glm-5.4')
    assert.deepEqual(spec, { model: 'sonnet', effort: 'high' }, role)
    assert.equal(warnings, '')
  }
  assert.deepEqual(poolDispatch(t, null, 'buildImplementer', 'glm-5.4').spec, {
    model: null,
    effort: null,
  })
  assert.deepEqual(poolDispatch(t, null, 'reviewVerifier', 'anthropic/claude-sonnet-4').spec, {
    model: 'sonnet',
    effort: 'high',
  })
})

test('a configured model beats the pool fallback, and judgement roles keep naming the dispatcher', (t) => {
  const config = { models: { reviewGuidelines: 'haiku' } }
  assert.deepEqual(poolDispatch(t, config, 'reviewGuidelines', 'glm-5.4').spec, {
    model: 'haiku',
    effort: null,
  })
  assert.deepEqual(poolDispatch(t, null, 'reviewCorrectness', 'glm-5.4').spec, {
    model: 'opus',
    effort: 'medium',
  })
  assert.deepEqual(poolDispatch(t, null, 'epicChild', 'glm-5.4').spec, {
    model: 'opus[1m]',
    effort: 'medium',
  })
})

test('without a vendor pool a routine role keeps naming no model', (t) => {
  for (const subagentModel of [undefined, '', 'sonnet', 'opus[1m]', 'claude-sonnet-5-5']) {
    const { spec } = poolDispatch(t, null, 'reviewVerifier', subagentModel)
    assert.equal(spec.model, null, String(subagentModel))
  }
})

test('subagentPoolRoles replaces the default allowlist', (t) => {
  const config = { subagentPoolRoles: ['reviewGuidelines'] }
  assert.deepEqual(poolDispatch(t, config, 'reviewGuidelines', 'glm-5.4').spec, {
    model: null,
    effort: null,
  })
  assert.deepEqual(poolDispatch(t, config, 'buildImplementer', 'glm-5.4').spec, {
    model: 'sonnet',
    effort: 'high',
  })
  assert.deepEqual(poolDispatch(t, { subagentPoolRoles: [] }, 'buildImplementer', 'glm-5.4').spec, {
    model: 'sonnet',
    effort: 'high',
  })
})

test('a malformed subagentPoolRoles warns and uses the default allowlist', (t) => {
  for (const bad of ['buildImplementer', ['nope']]) {
    const config = { subagentPoolRoles: bad }
    const builder = poolDispatch(t, config, 'buildImplementer', 'glm-5.4')
    assert.equal(builder.spec.model, null, JSON.stringify(bad))
    assert.match(builder.warnings, /subagentPoolRoles/)
    assert.equal(poolDispatch(t, config, 'reviewVerifier', 'glm-5.4').spec.model, 'sonnet')
  }
})

test('the vendor pool fallback applies to claude only', (t) => {
  assert.deepEqual(poolDispatch(t, null, 'reviewVerifier', 'glm-5.4', 'codex').spec, {
    model: null,
    effort: null,
    forkTurns: 'none',
  })
  assert.deepEqual(poolDispatch(t, null, 'reviewVerifier', 'glm-5.4', 'antigravity').spec, {
    model: null,
    effort: null,
  })
})

test('a dispatch that names sonnet under a vendor pool runs on sonnet, not the pool', () => {
  const env = { CLAUDE_CODE_SUBAGENT_MODEL: 'glm-5.4' }
  const named = { model: 'sonnet', effort: 'high' }
  const pooled = { model: null, effort: null }
  const context = { agent: 'claude', self: 'opus', env }
  assert.equal(sameDispatch(named, pooled, context), false)
  assert.equal(sameDispatch(named, { model: 'sonnet', effort: 'high' }, context), true)
  assert.equal(
    sameDispatch(named, { model: 'sonnet', effort: 'high' }, { ...context, self: 'sonnet' }),
    true,
  )
})
