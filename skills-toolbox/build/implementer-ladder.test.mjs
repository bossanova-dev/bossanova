import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'

const SCRIPT_PATH = fileURLToPath(new URL('./implementer-ladder.mjs', import.meta.url))

const VERIFY_DEFAULTS = {
  humanReview: {
    security: [{ glob: 'api/auth/**', label: 'authentication' }],
    ui: ['web/**'],
  },
  alwaysReview: { Database: ['db/migrations/**'], Docs: ['docs/**'] },
}

function repo(t, config = { verifyDefaults: VERIFY_DEFAULTS }) {
  const dir = tempDir('implementer-ladder-', t)
  fs.writeFileSync(path.join(dir, '.boss-skills.json'), JSON.stringify(config))
  return { dir, ledger: path.join(dir, 'state', 'routing.jsonl') }
}

function ladder({ dir, ledger, env = { CLAUDE_CODE_SUBAGENT_MODEL: 'sonnet' } }, verb, ...args) {
  const res = spawnSync(process.execPath, [SCRIPT_PATH, verb, '--ledger', ledger, ...args], {
    cwd: dir,
    encoding: 'utf8',
    env: { PATH: process.env.PATH, HOME: dir, ...env },
  })
  const json = res.status === 0 && verb !== 'section' ? JSON.parse(res.stdout) : null
  return { ...res, json }
}

const claude = ['--agent', 'claude', '--self', 'opus']

test('a routine task starts on the subagent default model at high effort', (t) => {
  const r = repo(t)
  const res = ladder(r, 'pick', '--task', 'task-1', ...claude, '--file', 'web/app.tsx')
  assert.equal(res.status, 0, res.stderr)
  assert.deepEqual(
    {
      step: res.json.step,
      model: res.json.model,
      effort: res.json.effort,
      reasons: res.json.reasons,
    },
    { step: 0, model: null, effort: 'high', reasons: [] },
  )
})

test('a security or database path starts the task on the hard step', (t) => {
  const r = repo(t)
  for (const [task, file, area] of [
    ['task-sec', 'api/auth/token.go', 'authentication'],
    ['task-db', 'db/migrations/0042_add.sql', 'Database'],
  ]) {
    const res = ladder(r, 'pick', '--task', task, ...claude, '--file', 'docs/x.md', '--file', file)
    assert.equal(res.status, 0, res.stderr)
    assert.equal(res.json.step, 1, task)
    assert.equal(res.json.model, 'opus')
    assert.equal(res.json.effort, 'medium')
    assert.deepEqual(res.json.reasons, [`review area ${area}: ${file}`])
  }
})

test('a listed raise reason starts on the hard step and an unlisted one is refused', (t) => {
  const r = repo(t)
  const raised = ladder(r, 'pick', '--task', 'task-1', ...claude, '--raise', 'concurrency')
  assert.equal(raised.json.step, 1)
  assert.deepEqual(raised.json.reasons, ['raised: concurrency'])

  const refused = ladder(r, 'pick', '--task', 'task-2', ...claude, '--raise', 'feels-hard')
  assert.equal(refused.status, 2)
  assert.match(refused.stderr, /feels-hard is not a raise reason/)
  assert.equal(ladder(r, 'section').stdout.includes('task-2'), false)
})

test('next escalates through opus at medium then high, then reports the ladder exhausted', (t) => {
  const r = repo(t)
  ladder(r, 'pick', '--task', 'task-1', ...claude)

  const early = ladder(r, 'next', '--task', 'task-1', ...claude)
  assert.equal(early.status, 2)
  assert.match(early.stderr, /record a failed outcome before escalating/)

  const seen = []
  for (const outcome of ['escalate', 'failed', 'empty']) {
    assert.equal(ladder(r, 'record', '--task', 'task-1', '--outcome', outcome).status, 0)
    const step = ladder(r, 'next', '--task', 'task-1', ...claude)
    assert.equal(step.status, 0, step.stderr)
    seen.push(step.json.exhausted ? 'exhausted' : `${step.json.model}@${step.json.effort}`)
  }
  assert.deepEqual(seen, ['opus@medium', 'opus@high', 'exhausted'])
})

/** @param {ReturnType<typeof repo>} r @param {string[]} agent */
function escalations(r, agent) {
  const seen = []
  let res = ladder(r, 'pick', '--task', 'task-1', ...agent)
  for (;;) {
    assert.equal(res.status, 0, res.stderr)
    if (res.json.exhausted) return [...seen, 'exhausted']
    seen.push(`${res.json.step}:${res.json.model}@${res.json.effort}`)
    ladder(r, 'record', '--task', 'task-1', '--outcome', 'failed')
    res = ladder(r, 'next', '--task', 'task-1', ...agent)
  }
}

test('a configured hard implementer model is honoured, and a step that would repeat it is skipped', (t) => {
  const r = repo(t, { models: { buildImplementer: 'haiku', buildImplementerHard: 'sonnet' } })
  assert.deepEqual(escalations(r, claude), ['0:haiku@null', '1:sonnet@high', 'exhausted'])
})

test('with no subagent model set, the routine step already runs the session model, so next skips to high effort', (t) => {
  const r = { ...repo(t), env: {} }
  assert.deepEqual(escalations(r, ['--agent', 'claude', '--self', 'claude-opus-5-5']), [
    '0:null@medium',
    '2:opus@high',
    'exhausted',
  ])
})

test('a sonnet session, whose every step repeats the same dispatch, still retries a failed task once', (t) => {
  const sonnet = ['--agent', 'claude', '--self', 'claude-sonnet-5-5']
  assert.deepEqual(escalations(repo(t), sonnet), ['0:null@high', '1:sonnet@high', 'exhausted'])
  assert.deepEqual(escalations({ ...repo(t), env: {} }, sonnet), [
    '0:null@high',
    '1:sonnet@high',
    'exhausted',
  ])
})

test('codex skips the hard step its inherited routine step already ran and escalates to high effort; antigravity, which takes no effort, retries once', (t) => {
  assert.deepEqual(escalations(repo(t), ['--agent', 'codex', '--self', 'gpt-5.5']), [
    '0:null@null',
    '2:gpt-5.5@high',
    'exhausted',
  ])
  assert.deepEqual(escalations(repo(t), ['--agent', 'antigravity', '--self', 'pro']), [
    '0:null@null',
    '1:pro@null',
    'exhausted',
  ])
})

const THREAD = '01a27da9-4a87-7ad0-bbec-96a7164196ed'

/** A Codex session's env whose rollout records each of `efforts` as a turn's effort, in order. */
function codexSession(t, ...efforts) {
  const home = tempDir('implementer-ladder-codex-home-', t)
  const day = path.join(home, 'sessions', '2026', '12', '16')
  fs.mkdirSync(day, { recursive: true })
  const lines = efforts.map((effort) =>
    JSON.stringify({ type: 'turn_context', payload: { model: 'gpt-5.5', effort } }),
  )
  fs.writeFileSync(
    path.join(day, `rollout-2026-12-16T16-02-56-${THREAD}.jsonl`),
    `${lines.join('\n')}\n${JSON.stringify({ type: 'event_msg', payload: {} })}\n`,
  )
  return { CODEX_HOME: home, CODEX_THREAD_ID: THREAD }
}

const codex = ['--agent', 'codex', '--self', 'gpt-5.5']

test('a codex session already at high never re-runs its routine step as the high step, and still retries once', (t) => {
  assert.deepEqual(escalations({ ...repo(t), env: codexSession(t, 'medium', 'high') }, codex), [
    '0:null@null',
    '1:gpt-5.5@null',
    'exhausted',
  ])
})

test('a codex session below high, or whose effort is unknown, escalates to high effort', (t) => {
  const unknown = [
    codexSession(t, 'high', 'medium'),
    codexSession(t, 'low'),
    codexSession(t, null),
    { CODEX_THREAD_ID: THREAD, CODEX_HOME: tempDir('implementer-ladder-empty-home-', t) },
    {},
  ]
  for (const env of unknown) {
    assert.deepEqual(
      escalations({ ...repo(t), env }, codex),
      ['0:null@null', '2:gpt-5.5@high', 'exhausted'],
      JSON.stringify(env),
    )
  }
})

test('a codex subagent default in the user or project config stops the ladder assuming inheritance', (t) => {
  const session = codexSession(t, 'high')
  const userConfig = (text) => fs.writeFileSync(path.join(session.CODEX_HOME, 'config.toml'), text)

  userConfig('# default_subagent_reasoning_effort = "low"\n[agents]\nmax_depth = 1\n')
  assert.deepEqual(escalations({ ...repo(t), env: session }, codex), [
    '0:null@null',
    '1:gpt-5.5@null',
    'exhausted',
  ])

  userConfig('[agents]\ndefault_subagent_reasoning_effort = "low"\n')
  assert.deepEqual(escalations({ ...repo(t), env: session }, codex), [
    '0:null@null',
    '2:gpt-5.5@high',
    'exhausted',
  ])

  userConfig('')
  const project = repo(t)
  fs.mkdirSync(path.join(project.dir, '.codex'))
  fs.writeFileSync(
    path.join(project.dir, '.codex', 'config.toml'),
    'agents.default_subagent_model = "gpt-5.5-mini"\n',
  )
  assert.deepEqual(
    escalations({ ...project, env: { ...session, CODEX_THREAD_ID: 'other' } }, codex),
    ['0:null@null', '1:gpt-5.5@null', '2:gpt-5.5@high', 'exhausted'],
  )
})

test('codex dispatches name the model and no effort, and start without the parent history', (t) => {
  const r = repo(t)
  const res = ladder(
    r,
    'pick',
    '--task',
    'task-1',
    '--agent',
    'codex',
    '--self',
    'gpt-5.5',
    '--raise',
    'underspecified',
  )
  assert.deepEqual([res.json.model, res.json.effort, res.json.forkTurns], ['gpt-5.5', null, 'none'])
  ladder(r, 'record', '--task', 'task-1', '--outcome', 'failed')
  const escalated = ladder(r, 'next', '--task', 'task-1', '--agent', 'codex', '--self', 'gpt-5.5')
  assert.deepEqual([escalated.json.effort, escalated.json.forkTurns], ['high', 'none'])
  const onClaude = ladder(r, 'pick', '--task', 'task-2', ...claude)
  assert.equal('forkTurns' in onClaude.json, false)
})

test('pick on a resumed task never lowers it and never re-runs a landed one', (t) => {
  const r = repo(t)
  ladder(r, 'pick', '--task', 'task-1', ...claude, '--raise', 'novel-algorithm')
  const resumed = ladder(r, 'pick', '--task', 'task-1', ...claude)
  assert.equal(resumed.json.step, 1)
  assert.equal(resumed.json.outcome, 'dispatched')

  ladder(r, 'record', '--task', 'task-1', '--outcome', 'failed')
  assert.equal(ladder(r, 'pick', '--task', 'task-1', ...claude).json.step, 2)

  ladder(r, 'record', '--task', 'task-1', '--outcome', 'landed')
  const landed = ladder(r, 'pick', '--task', 'task-1', ...claude)
  assert.deepEqual([landed.json.step, landed.json.outcome], [2, 'landed'])
})

test('pick on a resumed task whose last step failed reports the ladder exhausted', (t) => {
  const r = repo(t)
  ladder(r, 'pick', '--task', 'task-1', ...claude, '--raise', 'concurrency')
  ladder(r, 'record', '--task', 'task-1', '--outcome', 'failed')
  ladder(r, 'next', '--task', 'task-1', ...claude)
  ladder(r, 'record', '--task', 'task-1', '--outcome', 'failed')
  const resumed = ladder(r, 'pick', '--task', 'task-1', ...claude)
  assert.equal(resumed.status, 0, resumed.stderr)
  assert.deepEqual(resumed.json, { task: 'task-1', exhausted: true, step: 2 })
})

test('section renders one routing line per task for the PR body', (t) => {
  const r = repo(t)
  assert.equal(ladder(r, 'section').stdout, '')
  ladder(r, 'pick', '--task', 'task-1', ...claude)
  ladder(r, 'record', '--task', 'task-1', '--outcome', 'escalate', '--note', 'needs a lock order')
  ladder(r, 'next', '--task', 'task-1', ...claude)
  ladder(r, 'record', '--task', 'task-1', '--outcome', 'landed')
  ladder(r, 'pick', '--task', 'task-2', ...claude, '--file', 'api/auth/x.go')
  ladder(r, 'record', '--task', 'task-2', '--outcome', 'landed')

  const res = ladder(r, 'section')
  assert.equal(res.status, 0, res.stderr)
  assert.equal(
    res.stdout,
    [
      '## Implementer routing',
      '',
      '- task-1: step 0 default model@high escalate (needs a lock order) → step 1 opus@medium landed',
      '- task-2: step 1 opus@medium landed; started: review area authentication: api/auth/x.go',
      '',
    ].join('\n'),
  )
})

test('record refuses an unknown outcome and a task that was never picked', (t) => {
  const r = repo(t)
  assert.equal(ladder(r, 'record', '--task', 'task-9', '--outcome', 'landed').status, 2)
  ladder(r, 'pick', '--task', 'task-1', ...claude)
  assert.equal(ladder(r, 'record', '--task', 'task-1', '--outcome', 'great').status, 2)
})

test('an unreadable config starts the task on the hard step', (t) => {
  const r = repo(t)
  fs.writeFileSync(path.join(r.dir, '.boss-skills.json'), '{ not json')
  const res = ladder(r, 'pick', '--task', 'task-1', ...claude)
  assert.equal(res.status, 0, res.stderr)
  assert.equal(res.json.step, 1)
  assert.match(res.stderr, /starting on the hard step/)
})
