import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { createLinearAdapter } from '../tracker/linear.mjs'

process.env.BOSS_GATE_OUTCOME_FILE = join(tempDir('gate-outcome-suite-'), 'outcomes.tsv')

const toolbox = resolve('skills-toolbox')
const runner = join(toolbox, 'plan/boss-plan-run.sh')
const issue = 'TCK-1'
const notes =
  'Keep reporter context and implementation details for this substantive saved description.\n'
const description = `## Summary\n\nPreserve source bytes and verify the complete drafting artifacts before publication.\n\n## Original notes\n\n${notes}`
function fixture(t, shell = 'bash') {
  const dir = tempDir('plan-reference-')
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5 }))
  mkdirSync(join(dir, 'app'))
  writeFileSync(join(dir, 'app/example.txt'), 'fixture')
  for (const args of [
    ['init', '-q'],
    ['add', 'app/example.txt'],
    [
      '-c',
      'commit.gpgsign=false',
      '-c',
      'user.name=Fixture',
      '-c',
      'user.email=fixture@example.invalid',
      'commit',
      '-qm',
      'fixture',
    ],
  ]) {
    const r = spawnSync('git', args, { cwd: dir, encoding: 'utf8' })
    assert.equal(r.status, 0, r.stderr)
  }
  const file = (suffix) => join(dir, `${issue}.${suffix}`)
  const put = (suffix, bytes) => writeFileSync(file(suffix), bytes)
  const env = { ...process.env, TMPDIR: dir, BOSS_GATE_OUTCOME_FILE: join(dir, 'outcomes.tsv') }
  if (shell === '/bin/bash') {
    const bin = join(dir, 'bin')
    mkdirSync(bin)
    symlinkSync(shell, join(bin, 'bash'))
    env.PATH = `${bin}:${process.env.PATH}`
  }
  const run = (step, ...args) =>
    spawnSync(shell, [runner, step, ...args], {
      cwd: dir,
      encoding: 'utf8',
      env,
    })
  const ctx = run('sentinel-ctx')
  assert.equal(ctx.status, 0, ctx.stderr)
  const values = Object.fromEntries(
    ctx.stdout
      .trim()
      .split('\n')
      .map((line) => {
        const i = line.indexOf('=')
        return [line.slice(0, i), line.slice(i + 1)]
      }),
  )
  const args = [
    '--run-scratch',
    dir,
    '--issue',
    issue,
    '--run-dir',
    values.RUN_DIR,
    '--run-id',
    values.RUN_ID,
  ]
  const sentinel = () =>
    spawnSync(
      'node',
      [join(toolbox, 'bs-run-sentinel.mjs'), 'read', values.RUN_DIR, values.RUN_ID, 'draft'],
      { encoding: 'utf8' },
    )
  put('image-guard-orig.md', notes)
  put('attachment-guard-orig.md', notes)
  put('description.md', description)
  put('plan.md', description)
  put('draft-tier.json', JSON.stringify({ estimate: 3, tier: 'standard', history: [] }))
  return { dir, file, put, run, args, sentinel, values }
}
test('run-tmp creates design paths and confines removal to its own temp namespace', (t) => {
  const f = fixture(t)
  const r = f.run('run-tmp', 'create', '--design', issue)
  assert.equal(r.status, 0, r.stderr)
  const rows = Object.fromEntries(
    r.stdout
      .trim()
      .split('\n')
      .map((line) => line.split('=')),
  )
  assert.ok(existsSync(rows.RUN_TMP))
  assert.equal(rows.DESIGN_DOC, join(rows.RUN_TMP, 'design', `${issue}-design.md`))
  assert.ok(existsSync(join(rows.RUN_TMP, 'design')))
  for (const target of ['/', process.env.HOME, f.dir, join(rows.RUN_TMP, '..')]) {
    const refused = f.run('run-tmp', 'remove', '--path', target)
    assert.equal(refused.status, 64, refused.stderr)
    assert.ok(existsSync(target))
  }
  assert.equal(f.run('run-tmp', 'remove', '--path', rows.RUN_TMP).status, 0)
  assert.equal(existsSync(rows.RUN_TMP), false)
})
test('append-original-notes refuses incomplete headings and preserves arbitrary snapshot bytes', (t) => {
  const f = fixture(t)
  for (const snapshot of [notes, "dollar $ and `backticks` and 'quote'"]) {
    f.put('image-guard-orig.md', snapshot)
    f.put('description.md', 'invalid')
    const args = ['--body', f.file('description.md'), '--snapshot', f.file('image-guard-orig.md')]
    assert.equal(f.run('append-original-notes', ...args).status, 1)
    assert.equal(readFileSync(f.file('description.md'), 'utf8'), 'invalid')
    f.put('description.md', '## Summary\n\nSummary.\n\n## Original notes\n\n')
    assert.equal(f.run('append-original-notes', ...args).status, 0)
    assert.ok(
      readFileSync(f.file('description.md'))
        .subarray(-Buffer.byteLength(snapshot))
        .equals(Buffer.from(snapshot)),
    )
  }
})
test('draft-verify uses system Bash to reject dropped images, then publish checked premises', (t) => {
  const f = fixture(t, '/bin/bash')
  f.put('image-guard-orig.md', notes + '![diagram](https://example.invalid/diagram.png)\n')
  const args = [...f.args, '--plan', f.file('plan.md'), '--estimate', '3']
  assert.notEqual(f.run('draft-verify', ...args).status, 0)
  assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')
  f.put('image-guard-orig.md', notes)
  f.put('premises.json', JSON.stringify([{ id: 'TCK-2', state: 'Done' }]))
  const r = f.run('draft-verify', ...args)
  assert.equal(r.status, 0, r.stderr)
  const stored = JSON.parse(f.sentinel().stdout)
  assert.equal(stored.kind, 'ok')
  assert.deepEqual(stored.payload.premises, [{ id: 'TCK-2', state: 'Done' }])
})
test('dispatch-wait forwards leg-deadline and resolved leg-timeout to the await helper', (t) => {
  const f = fixture(t)
  const fake = join(f.dir, 'toolbox')
  mkdirSync(join(fake, 'plan'), { recursive: true })
  writeFileSync(
    join(fake, 'bs-dispatch-await.mjs'),
    'process.stdout.write(JSON.stringify(process.argv.slice(2)))',
  )
  writeFileSync(join(fake, 'plan/plan-extension-leg.mjs'), 'process.stdout.write("900000\\n")')
  writeFileSync(join(f.values.RUN_DIR, 'ext-reviewer.dispatched-at'), '1234')
  const baseArgs = [
    join(toolbox, 'plan/run-steps/dispatch-wait.sh'),
    '--run-dir',
    f.values.RUN_DIR,
    '--run-id',
    f.values.RUN_ID,
    '--name',
    'ext-reviewer',
    '--heartbeat',
    f.file('heartbeat.json'),
  ]
  const env = { ...process.env, BOSS_PLAN_TOOLBOX: fake }

  const r = spawnSync(
    'bash',
    [...baseArgs, '--extension', 'boss-plan-premises', '--leg-deadline'],
    {
      encoding: 'utf8',
      env,
    },
  )
  assert.equal(r.status, 0, r.stderr)
  const forwarded = JSON.parse(r.stdout)
  assert.ok(forwarded.includes('--leg-deadline'))
  assert.equal(forwarded[forwarded.indexOf('--leg-timeout') + 1], '900000')

  const bare = spawnSync('bash', [...baseArgs, '--leg-deadline'], { encoding: 'utf8', env })
  assert.equal(bare.status, 64)

  writeFileSync(
    join(fake, 'plan/plan-extension-leg.mjs'),
    'process.stdout.write("not-a-number\\n")',
  )
  const nonNumeric = spawnSync(
    'bash',
    [...baseArgs, '--extension', 'boss-plan-premises', '--leg-deadline'],
    { encoding: 'utf8', env },
  )
  assert.equal(nonNumeric.status, 64)

  writeFileSync(join(fake, 'plan/plan-extension-leg.mjs'), 'process.exit(2)')
  const failing = spawnSync(
    'bash',
    [...baseArgs, '--extension', 'boss-plan-premises', '--leg-deadline'],
    { encoding: 'utf8', env },
  )
  assert.equal(failing.status, 64)
})

test('epic-verify uses system Bash to check child guards and canonical plan paths', async (t) => {
  const f = fixture(t, '/bin/bash')
  const { epicChildMarker } = await import('./plan-epic-lib.mjs')
  const children = [
    { key: 'a', title: 'First change' },
    { key: 'b', title: 'Next change' },
  ]
  f.put('epic-spec.json', JSON.stringify({ parentId: issue, children }))
  f.put(
    'epic-overview.md',
    description.replace(
      '## Original notes',
      '## Child tickets\n\n- TCK-2: First change\n- TCK-3: Next change\n\n## Original notes',
    ),
  )
  const expected = {}
  for (const [i, child] of children.entries()) {
    const id = `TCK-${i + 2}`
    expected[id] = join(f.dir, `${issue}-child-${child.key}.md`)
    writeFileSync(expected[id], description)
    for (const suffix of ['image-guard-orig.md', 'attachment-guard-orig.md', 'image-guard-new.md'])
      f.put(
        `child-${id}.${suffix}`,
        suffix === 'image-guard-new.md' ? `${description}\n${epicChildMarker(child.key)}` : notes,
      )
  }
  const missing = f.file('child-TCK-3.image-guard-new.md')
  rmSync(missing)
  const args = [...f.args, '--child', 'TCK-2=a', '--child', 'TCK-3=b']
  const bad = f.run('epic-verify', ...args)
  assert.notEqual(bad.status, 0)
  assert.match(bad.stdout + bad.stderr, /guardScratchPaths/)
  assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')
  writeFileSync(missing, `${description}\n${epicChildMarker('b')}`)
  const good = f.run('epic-verify', ...args)
  assert.equal(good.status, 0, good.stdout + good.stderr)
  const stored = JSON.parse(f.sentinel().stdout)
  assert.equal(stored.kind, 'ok')
  assert.equal(stored.payload.epic, true)
  assert.deepEqual(stored.payload.childIds, ['TCK-2', 'TCK-3'])
  assert.deepEqual(stored.payload.childPlanPaths, expected)
})

test('ext-paths resolves declared artifacts', (t) => {
  const f = fixture(t)
  const ext = f.run(
    'ext-paths',
    '--run-scratch-id',
    'test-run',
    '--issue',
    issue,
    '--name',
    'feature-map',
  )
  assert.equal(ext.status, 0, ext.stderr)
  const values = Object.fromEntries(
    ext.stdout
      .trim()
      .split(' ')
      .map((part) => part.split('=')),
  )
  assert.ok(existsSync(join(f.dir, values.runTmp)))
  assert.equal(
    values.outPath,
    '.linear-plans/run-test-run/TCK-1.ext-plan-reviewer-feature-map.json',
  )
  assert.equal(
    values.heartbeat,
    '.linear-plans/run-test-run/TCK-1.ext-plan-reviewer-feature-map.heartbeat.json',
  )
})

/**
 * A toolbox whose tracker, lease and session calls are stubs and whose guards are the real ones.
 * @param {ReturnType<typeof fixture>} f
 * @param {Record<string, string>} stubs
 */
function epicToolbox(f, stubs) {
  const fake = join(f.dir, 'epic-toolbox')
  for (const dir of ['plan', 'tracker', 'session']) mkdirSync(join(fake, dir), { recursive: true })
  for (const path of [
    'bs-run-sentinel.mjs',
    'plan/run-steps',
    'plan/plan-child-fanout.mjs',
    'plan/plan-draft-manifest.mjs',
    'plan/plan-draft-tier.mjs',
    'plan/plan-original-notes.mjs',
    'plan/plan-run-guards.mjs',
  ])
    if (!stubs[path]) symlinkSync(join(toolbox, path), join(fake, path))
  for (const [path, source] of Object.entries(stubs)) writeFileSync(join(fake, path), source)
  return (step, ...args) =>
    spawnSync('/bin/bash', [join(fake, 'plan/run-steps', `${step}.sh`), ...args], {
      cwd: f.dir,
      encoding: 'utf8',
      env: { ...process.env, TMPDIR: f.dir, BOSS_PLAN_TOOLBOX: fake },
    })
}

const child = (id, extra = {}) => ({
  id,
  uuid: `uuid-${id}`,
  title: `Title ${id}`,
  status: 'Backlog',
  statusType: 'unstarted',
  labels: [{ name: 'agent-plan' }],
  priority: { value: 3 },
  createdAt: '2026-01-01T00:00:00Z',
  description: notes,
  attachments: [],
  relations: { blockedBy: [] },
  ...extra,
})

const epicLedger = (f, ids) =>
  JSON.stringify({
    version: 2,
    parentId: issue,
    parentUuid: `uuid-${issue}`,
    parentTitle: 'Epic',
    order: ids,
    siblingIds: ids,
    children: Object.fromEntries(
      ids.map((id) => [
        id,
        {
          title: `Title ${id}`,
          uuid: `uuid-${id}`,
          planPath: join(f.dir, `${id}.md`),
          status: 'queued',
          reason: null,
        },
      ]),
    ),
    skipped: [],
    warnings: [],
  })
const METADATA = {
  planPath: 'plan.md',
  descriptionSummary: description,
  estimate: 3,
  priority: 3,
  labels: ['chore'],
}
const childStatus = (f, id) =>
  JSON.parse(readFileSync(f.file('fanout-ledger.json'), 'utf8')).children[id]

test('fanout-init snapshots every queued child and fails only the one it cannot read', (t) => {
  const f = fixture(t)
  const real = join(toolbox, 'plan/plan-child-fanout.mjs')
  const run = epicToolbox(f, {
    'plan/plan-child-fanout.mjs': `
      import { spawnSync } from 'node:child_process'
      import { writeFileSync } from 'node:fs'
      const args = process.argv.slice(2)
      if (args[0] === 'init') writeFileSync(args[2], ${JSON.stringify(epicLedger(f, ['TCK-2', 'TCK-3']))})
      else process.exit(spawnSync(process.execPath, [${JSON.stringify(real)}, ...args]).status)`,
    'tracker/cli.mjs': `
      import { writeFileSync } from 'node:fs'
      const [verb, , id, , out] = process.argv.slice(2)
      if (verb !== 'read-issue' || id === 'TCK-3') process.exit(2)
      writeFileSync(out, ${JSON.stringify(JSON.stringify({ description: notes }))})
      console.log(JSON.stringify({ id }))`,
  })
  const r = run('fanout-init', '--run-scratch', f.dir, '--issue', issue)
  assert.equal(r.status, 0, r.stderr)
  assert.match(r.stdout, /^RUN_SENTINEL=\S+\nRUN_ID=\S+\nRUN_DIR=\S+\n$/)
  assert.equal(childStatus(f, 'TCK-2').status, 'queued')
  assert.equal(readFileSync(join(f.dir, 'TCK-2.image-guard-orig.md'), 'utf8'), notes)
  assert.deepEqual(
    [childStatus(f, 'TCK-3').status, childStatus(f, 'TCK-3').reason],
    ['failed', 'snapshot'],
  )
})

test('a drafter that dies after one child keeps that draft and fails the rest', (t) => {
  const f = fixture(t)
  const run = epicToolbox(f, {})
  f.put('fanout-ledger.json', epicLedger(f, [issue, 'TCK-2']))
  const plan = join(f.dir, `${issue}.md`)
  writeFileSync(plan, description)
  f.put('premises.json', '[]')
  const drafted = f.run(
    'draft-verify',
    ...f.args,
    '--plan',
    plan,
    '--estimate',
    '3',
    '--name',
    `draft-${issue}`,
  )
  assert.equal(drafted.status, 0, drafted.stderr)
  assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')
  f.put('draft-returned.json', JSON.stringify(METADATA))
  const r = run('fanout-drafts', ...f.args)
  assert.equal(r.status, 0, r.stderr)
  assert.equal(childStatus(f, issue).status, 'queued', r.stderr)
  assert.equal(childStatus(f, 'TCK-2').reason, 'no-draft')
  assert.equal(existsSync(f.values.RUN_DIR), false)
  assert.equal(run('fanout-drafts', ...f.args).status, 64)
  assert.equal(childStatus(f, issue).status, 'queued')
})

test('epic-child-gate proceeds on a held claim, stops on a lost one and skips a moved child', (t) => {
  const f = fixture(t)
  const scratch = '.linear-plans/run-test'
  mkdirSync(join(f.dir, scratch), { recursive: true })
  const token = 'a'.repeat(32)
  const claim = (value) => ({
    body: createLinearAdapter({}).formatClaimComment(value, null, { scope: 'plan' }),
    createdAt: new Date().toISOString(),
  })
  const run = epicToolbox(f, {
    'plan/plan-claim.mjs': `
      import { existsSync } from 'node:fs'
      if (existsSync('renewal-due')) console.log('claim comment')
      process.exit(existsSync('renewal-due') ? 5 : existsSync('lease-held') ? 3 : 0)`,
    'tracker/cli.mjs': `
      import { copyFileSync } from 'node:fs'
      const [verb, , , , out] = process.argv.slice(2)
      copyFileSync(verb === 'read-issue' ? 'fresh.json' : 'comments.json', out)`,
    'session/claim-owner-status.mjs': `
      import { writeFileSync } from 'node:fs'
      writeFileSync(process.argv.at(-1), '{"sessions":{}}')`,
  })
  const put = (name, value) => writeFileSync(join(f.dir, name), JSON.stringify(value))
  const ledger = `${scratch}/${issue}.fanout-ledger.json`
  writeFileSync(join(f.dir, ledger), epicLedger(f, ['TCK-2']))
  const outcome = () => JSON.parse(readFileSync(join(f.dir, ledger), 'utf8')).children['TCK-2']
  put(`${scratch}/${issue}.claim-receipt.json`, {
    version: 1,
    scope: 'plan',
    issueId: issue,
    token,
    released: false,
    commentIds: [],
  })
  put(`${scratch}/TCK-2.precheck.json`, child('TCK-2'))
  put('fresh.json', child('TCK-2'))
  put('comments.json', [claim(token)])
  const gate = () =>
    run('epic-child-gate', '--run-scratch', scratch, '--issue', issue, '--child', 'TCK-2')
  const held = gate()
  assert.equal(held.status, 0, held.stdout + held.stderr)

  put('comments.json', [claim('b'.repeat(32))])
  assert.equal(gate().status, 3)
  put('comments.json', [claim(token)])
  writeFileSync(join(f.dir, 'lease-held'), '')
  assert.equal(gate().status, 3)
  assert.equal(outcome().status, 'queued')
  rmSync(join(f.dir, 'lease-held'))

  writeFileSync(join(f.dir, 'renewal-due'), '')
  const runDir = ['--run-dir', f.values.RUN_DIR]
  assert.equal(run('dispatch-mark', ...runDir).status, 0)
  const wait = run(
    ...['dispatch-wait', ...runDir, '--run-id', f.values.RUN_ID, '--heartbeat', 'beat.json'],
    ...['--claim-receipt', `${scratch}/${issue}.claim-receipt.json`],
  )
  for (const due of [gate(), wait])
    assert.deepEqual([due.status, due.stdout], [5, 'claim comment\n'], due.stderr)
  rmSync(join(f.dir, 'renewal-due'))

  for (const [reason, change] of [
    ['state-moved', { status: 'In Progress' }],
    ['needs-human', { labels: ['agent-plan', 'needs-human'] }],
  ]) {
    writeFileSync(join(f.dir, ledger), epicLedger(f, ['TCK-2']))
    put('fresh.json', child('TCK-2', change))
    const moved = gate()
    assert.equal(moved.status, 4, moved.stdout + moved.stderr)
    assert.deepEqual([outcome().status, outcome().reason], ['failed', reason])
  }
})

test('draft-verify requires an estimate before writing a sentinel', (t) => {
  const f = fixture(t)
  assert.equal(f.run('draft-verify', ...f.args, '--plan', f.file('plan.md')).status, 64)
  assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')
})

for (const failure of ['missing', 'stale', 'over-budget']) {
  test(`draft-verify refuses ${failure} tier`, (t) => {
    const f = fixture(t)
    if (failure === 'missing') rmSync(f.file('draft-tier.json'))
    if (failure === 'stale')
      f.put('draft-tier.json', JSON.stringify({ estimate: 5, tier: 'full', history: [] }))
    if (failure === 'over-budget') f.put('plan.md', 'x'.repeat(24577))
    const result = f.run('draft-verify', ...f.args, '--plan', f.file('plan.md'), '--estimate', '3')
    assert.notEqual(result.status, 0)
    assert.match(
      result.stderr,
      failure === 'over-budget' ? /plan-over-tier-budget/ : new RegExp(`draft-tier-${failure}`),
    )
    assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')
  })
}

test('child dispatch names preserve uppercase tracker identifiers across mark and wait', (t) => {
  const f = fixture(t)
  const name = 'child-TCK-2'
  const marked = f.run('dispatch-mark', '--run-dir', f.values.RUN_DIR, '--name', name)
  assert.equal(marked.status, 0, marked.stderr)
  assert.match(readFileSync(join(f.values.RUN_DIR, `${name}.dispatched-at`), 'utf8'), /^\d+\n$/)
  const fake = join(f.dir, 'child-toolbox')
  mkdirSync(fake)
  writeFileSync(
    join(fake, 'bs-dispatch-await.mjs'),
    'process.stdout.write(JSON.stringify(process.argv.slice(2)))',
  )
  const waited = spawnSync(
    'bash',
    [
      join(toolbox, 'plan/run-steps/dispatch-wait.sh'),
      '--run-dir',
      f.values.RUN_DIR,
      '--run-id',
      f.values.RUN_ID,
      '--name',
      name,
      '--heartbeat',
      f.file('heartbeat.json'),
      '--budget',
      '25000',
    ],
    { encoding: 'utf8', env: { ...process.env, BOSS_PLAN_TOOLBOX: fake } },
  )
  assert.equal(waited.status, 0, waited.stderr)
  assert.ok(JSON.parse(waited.stdout).includes(name))
})

test('children-input preserves hydrated payloads for routes, epic bundles and sibling creates', (t) => {
  const f = fixture(t)
  const fake = join(f.dir, 'input-toolbox')
  mkdirSync(join(fake, 'tracker'), { recursive: true })
  mkdirSync(join(fake, 'plan'))
  const parent = { id: 'TCK-9', title: 'Parent', description: 'complete parent' }
  const children = [{ id: issue, description: 'complete child' }]
  writeFileSync(
    join(fake, 'tracker/cli.mjs'),
    'if(process.env.FAIL_LIST)process.exit(23);console.log(process.env.CHILDREN_JSON)',
  )
  writeFileSync(
    join(fake, 'plan/plan-child-fanout.mjs'),
    'import fs from "node:fs"; console.log(fs.readFileSync(process.argv.at(-1),"utf8"))',
  )
  const run = (mode, fail = false) =>
    spawnSync(
      '/bin/bash',
      [
        join(toolbox, 'plan/run-steps/children-input.sh'),
        '--mode',
        mode,
        '--run-scratch',
        f.dir,
        '--issue',
        issue,
        '--parent',
        parent.id,
        '--source-title',
        'Literal $value `title`',
      ],
      {
        encoding: 'utf8',
        env: {
          ...process.env,
          BOSS_PLAN_TOOLBOX: fake,
          CHILDREN_JSON: JSON.stringify({ parent, children, relationWarnings: ['warning'] }),
          FAIL_LIST: fail ? '1' : '',
        },
      },
    )
  f.put('draft-metadata.json', JSON.stringify({ siblings: [{ key: 'b', title: 'Next' }] }))
  for (const mode of ['fanout', 'epic', 'siblings']) {
    const r = run(mode)
    assert.equal(r.status, 0, r.stderr)
  }
  assert.deepEqual(JSON.parse(readFileSync(f.file('fanout-route.json'))), {
    parent,
    children,
    relationWarnings: ['warning'],
  })
  assert.deepEqual(JSON.parse(readFileSync(f.file('epic-reverify-payload-parent.json'))), parent)
  assert.deepEqual(JSON.parse(readFileSync(f.file('siblings-in.json'))), {
    sourceId: issue,
    sourceTitle: 'Literal $value `title`',
    parentId: parent.id,
    siblings: [{ key: 'b', title: 'Next' }],
    existingChildren: children,
  })
  f.put('siblings-in.json', 'preserve prior artifact')
  assert.equal(run('siblings', true).status, 23)
  assert.equal(readFileSync(f.file('siblings-in.json'), 'utf8'), 'preserve prior artifact')
  assert.equal(run('unknown').status, 64)
})

test('epic-reverify-bundle reads the saved draft payload before building its bundle', (t) => {
  const f = fixture(t)
  const fake = join(f.dir, 'bundle-toolbox')
  mkdirSync(join(fake, 'plan'), { recursive: true })
  writeFileSync(
    join(fake, 'bs-run-sentinel.mjs'),
    'if(process.env.FAIL_READ)process.exit(21);console.log(JSON.stringify({payload:{epic:true,childIds:["TCK-2"]}}))',
  )
  writeFileSync(
    join(fake, 'plan/plan-run-guards.mjs'),
    'console.log(JSON.stringify(JSON.parse(process.argv.at(-1))));process.exit(Number(process.env.GUARD_STATUS || 0))',
  )
  const run = (extra = {}) =>
    spawnSync(
      '/bin/bash',
      [
        join(toolbox, 'plan/run-steps/epic-reverify-bundle.sh'),
        '--run-scratch',
        f.dir,
        '--run-dir',
        f.values.RUN_DIR,
        '--run-id',
        f.values.RUN_ID,
      ],
      { encoding: 'utf8', env: { ...process.env, BOSS_PLAN_TOOLBOX: fake, ...extra } },
    )
  const result = run()
  assert.equal(result.status, 0, result.stderr)
  assert.deepEqual(JSON.parse(result.stdout), { epic: true, childIds: ['TCK-2'] })
  assert.equal(run({ GUARD_STATUS: '3' }).status, 3)
  const failed = run({ FAIL_READ: '1' })
  assert.equal(failed.status, 21)
  assert.equal(failed.stdout, '')
})

function addOrigin(dir, repo) {
  const r = spawnSync('git', ['remote', 'add', 'origin', `https://github.com/acme/${repo}.git`], {
    cwd: dir,
    encoding: 'utf8',
  })
  assert.equal(r.status, 0, r.stderr)
}

function targetRepoFixture(t, repo) {
  const dir = tempDir('plan-target-root-')
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5 }))
  const init = spawnSync('git', ['init', '-q'], { cwd: dir, encoding: 'utf8' })
  assert.equal(init.status, 0, init.stderr)
  addOrigin(dir, repo)
  return dir
}

const foreignDescription = description.replace(
  '## Original notes',
  '## Planning\n\n- Target repo: acme/target\n\n## Original notes',
)

test('draft-verify forwards --target-root, stays advisory without it, and blocks mismatch', (t) => {
  const f = fixture(t, '/bin/bash')
  addOrigin(f.dir, 'local')
  f.put('description.md', foreignDescription)
  f.put('plan.md', foreignDescription)
  const matching = targetRepoFixture(t, 'target')
  const mismatched = targetRepoFixture(t, 'other')
  const base = [...f.args, '--plan', f.file('plan.md'), '--estimate', '3']

  const bad = f.run('draft-verify', ...base, '--target-root', mismatched)
  assert.notEqual(bad.status, 0)
  assert.match(bad.stderr, /target-root-mismatch/)
  assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')

  const good = f.run('draft-verify', ...base, '--target-root', matching)
  assert.equal(good.status, 0, good.stderr)
  assert.doesNotMatch(good.stderr, /target-repo-not-resolved/)
  assert.equal(JSON.parse(f.sentinel().stdout).kind, 'ok')

  const fNoFlag = fixture(t, '/bin/bash')
  addOrigin(fNoFlag.dir, 'local')
  fNoFlag.put('description.md', foreignDescription)
  fNoFlag.put('plan.md', foreignDescription)
  const advisory = fNoFlag.run(
    'draft-verify',
    ...fNoFlag.args,
    '--plan',
    fNoFlag.file('plan.md'),
    '--estimate',
    '3',
  )
  assert.equal(advisory.status, 0, advisory.stderr)
  assert.match(advisory.stderr, /target-repo-not-resolved/)
  assert.equal(JSON.parse(fNoFlag.sentinel().stdout).kind, 'ok')
})

test('epic-verify forwards --target-root to the contract guard', async (t) => {
  const f = fixture(t, '/bin/bash')
  addOrigin(f.dir, 'local')
  const { epicChildMarker } = await import('./plan-epic-lib.mjs')
  const children = [{ key: 'a', title: 'First change' }]
  f.put('epic-spec.json', JSON.stringify({ parentId: issue, children }))
  f.put(
    'epic-overview.md',
    description.replace(
      '## Original notes',
      '## Child tickets\n\n- TCK-2: First change\n\n## Planning\n\n- Target repo: acme/target\n\n## Original notes',
    ),
  )
  writeFileSync(join(f.dir, `${issue}-child-a.md`), description)
  for (const suffix of ['image-guard-orig.md', 'attachment-guard-orig.md', 'image-guard-new.md']) {
    f.put(
      `child-TCK-2.${suffix}`,
      suffix === 'image-guard-new.md' ? `${description}\n${epicChildMarker('a')}` : notes,
    )
  }
  const matching = targetRepoFixture(t, 'target')
  const mismatched = targetRepoFixture(t, 'other')
  const base = [...f.args, '--child', 'TCK-2=a']

  const bad = f.run('epic-verify', ...base, '--target-root', mismatched)
  assert.notEqual(bad.status, 0)
  assert.match(bad.stderr, /target-root-mismatch/)
  assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')

  const good = f.run('epic-verify', ...base, '--target-root', matching)
  assert.equal(good.status, 0, good.stdout + good.stderr)
  assert.doesNotMatch(good.stderr, /target-repo-not-resolved/)
  assert.equal(JSON.parse(f.sentinel().stdout).kind, 'ok')
})

test('draft-verify and epic-verify reject dangling or empty --target-root with exit 64', (t) => {
  const f = fixture(t, '/bin/bash')
  const draftBase = [...f.args, '--plan', f.file('plan.md'), '--estimate', '3']
  assert.equal(f.run('draft-verify', ...draftBase, '--target-root').status, 64)
  assert.equal(f.run('draft-verify', ...draftBase, '--target-root', '').status, 64)
  const epicBase = [...f.args, '--child', 'TCK-2=a']
  assert.equal(f.run('epic-verify', ...epicBase, '--target-root').status, 64)
  assert.equal(f.run('epic-verify', ...epicBase, '--target-root', '').status, 64)
  assert.equal(JSON.parse(f.sentinel().stdout).status, 'missing')
})
