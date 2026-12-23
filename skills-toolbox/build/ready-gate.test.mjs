import test from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

import {
  READY_GATE_REASONS,
  READY_GATE_WAIVERS,
  commandReader,
  UsageError,
  main,
  readyGate,
  readyGateReport,
  reviewReasons,
} from './ready-gate.mjs'

const HEAD = 'a'.repeat(40)
const GATE_SCRIPT = fileURLToPath(new URL('./ready-gate.mjs', import.meta.url))

// ---------------------------------------------------------------------------
// The shared vocabulary

test('READY_GATE_REASONS is the frozen closed set', () => {
  assert.equal(Object.isFrozen(READY_GATE_REASONS), true)
  assert.deepEqual([...READY_GATE_REASONS].sort(), [
    'later-push-not-proven',
    'review-not-clean',
    'review-verdict-unknown',
    'reviewed-head-unknown',
    'reviewed-head-unrelated',
  ])
})
for (const [verdict, reasons] of [
  ['clean', []],
  [' clean\n', []],
  ['capped', ['review-not-clean']],
  ['disabled', ['review-not-clean']],
  ['none', ['review-verdict-unknown']],
  ['', ['review-verdict-unknown']],
  [undefined, ['review-verdict-unknown']],
  [{}, ['review-verdict-unknown']],
  ['CLEAN-ish', ['review-verdict-unknown']],
])
  test(`reviewReasons(${JSON.stringify(verdict)})`, () =>
    assert.deepEqual(reviewReasons(verdict), reasons))

// ---------------------------------------------------------------------------
// readyGate

const cleanGate = { reviewVerdict: 'clean', reviewedHead: HEAD }
for (const [label, changes, expected] of [
  ['clean', {}, { ready: true, reasons: [] }],
  ['capped review', { reviewVerdict: 'capped' }, { ready: false, reasons: ['review-not-clean'] }],
  [
    'verdict unrecognised',
    { reviewVerdict: 'CLEAN-ish' },
    { ready: false, reasons: ['review-verdict-unknown'] },
  ],
  [
    'reviewed head malformed',
    { reviewedHead: 'abc' },
    { ready: false, reasons: ['reviewed-head-unknown'] },
  ],
  [
    'nothing known',
    { reviewVerdict: undefined, reviewedHead: undefined },
    { ready: false, reasons: ['review-verdict-unknown', 'reviewed-head-unknown'] },
  ],
  // --partial admits a capped review and nothing else.
  [
    'partial admits a capped review',
    { reviewVerdict: 'capped', partial: true },
    { ready: true, reasons: [], admittedFor: 'partial' },
  ],
  [
    'partial still refuses an unknown verdict',
    { reviewVerdict: 'none', partial: true },
    { ready: false, reasons: ['review-verdict-unknown'] },
  ],
  [
    'partial still refuses an unknown reviewed head',
    { reviewVerdict: 'capped', reviewedHead: '', partial: true },
    { ready: false, reasons: ['reviewed-head-unknown'], admittedFor: 'partial' },
  ],
  ['partial on a clean review admits nothing', { partial: true }, { ready: true, reasons: [] }],
  [
    'partial must be exactly true',
    { reviewVerdict: 'capped', partial: 'yes' },
    { ready: false, reasons: ['review-not-clean'] },
  ],
])
  test(`readyGate: ${label}`, () => {
    const verdict = readyGate({ ...cleanGate, ...changes })
    assert.deepEqual(verdict, expected)
    for (const reason of verdict.reasons) assert.ok(READY_GATE_REASONS.includes(reason), reason)
  })

test('waivers are frozen and admit review quality only', () => {
  assert.ok(Object.isFrozen(READY_GATE_WAIVERS))
  for (const [waiver, reasons] of Object.entries(READY_GATE_WAIVERS)) {
    assert.ok(Object.isFrozen(reasons))
    assert.deepEqual(reasons, ['review-not-clean'])
    for (const [changes, expected] of [
      [{}, []],
      [{ reviewedHead: '' }, ['reviewed-head-unknown']],
    ]) {
      const actual = readyGate({
        ...cleanGate,
        reviewVerdict: waiver === 'disabled' ? 'disabled' : 'capped',
        partial: waiver === 'partial',
        ...changes,
      })
      assert.deepEqual(actual.reasons, expected)
      assert.equal(actual.admittedFor, waiver)
    }
  }
})

// ---------------------------------------------------------------------------
// readyGateReport over a real repository

function gitRepo(t, { verdict = 'clean', route = null } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'ready-gate-test-'))
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  const git = (...args) => {
    const r = spawnSync(
      'git',
      [
        '-c',
        'user.name=T',
        '-c',
        'user.email=t@example.invalid',
        '-c',
        'commit.gpgsign=false',
        ...args,
      ],
      { cwd: dir, encoding: 'utf8' },
    )
    assert.equal(r.status, 0, r.stderr)
    return r.stdout.trim()
  }
  const commit = (content, message) => {
    writeFileSync(join(dir, 'a.txt'), content)
    git('add', 'a.txt')
    git('commit', '-qm', message)
    return git('rev-parse', 'HEAD')
  }
  git('init', '-q', '--initial-branch=main')
  commit('base\n', 'base')
  const reviewed = commit('feature\n', 'feature')
  // A push from this repository moves the remote-tracking ref and logs it.
  const pushed = (sha) =>
    git('update-ref', '--create-reflog', 'refs/remotes/origin/main', sha, '-m', 'update by push')
  pushed(reviewed)
  const gitDir = join(dir, '.git')
  if (verdict !== null)
    writeFileSync(join(gitDir, 'boss-build-review-verdict'), `REVIEW_VERDICT=${verdict}\n`)
  writeFileSync(join(gitDir, 'boss-build-reviewed-head'), `${reviewed}\n`)
  if (route !== null) writeFileSync(join(gitDir, 'boss-build-ready-route'), route)
  return { dir, gitDir, git, commit, pushed, reviewed, deps: { cwd: dir } }
}

test('readyGateReport: later commits stay ready and are flagged only when content changed', (t) => {
  const r = gitRepo(t)
  r.git('commit', '-q', '--amend', '-m', 'tagged feature')
  const tagged = readyGateReport({ head: r.git('rev-parse', 'HEAD') }, r.deps)
  assert.deepEqual(tagged, {
    ready: true,
    reasons: [],
    reviewVerdict: 'clean',
    reviewedHead: r.reviewed,
  })
  const head = r.commit('fixed\n', 'repair')
  r.pushed(head)
  const later = readyGateReport({ head }, r.deps)
  assert.deepEqual([later.ready, later.laterChanges], [true, true])
  assert.equal(readyGateReport({ head: 'f'.repeat(40) }, r.deps).laterChanges, true)
})

test('readyGateReport: later content is ready only if this worktree made and pushed it', (t) => {
  const r = gitRepo(t)
  const remote = mkdtempSync(join(tmpdir(), 'ready-gate-remote-'))
  const other = mkdtempSync(join(tmpdir(), 'ready-gate-other-'))
  for (const dir of [remote, other])
    t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  r.git('init', '-q', '--bare', '--initial-branch=main', remote)
  r.git('remote', 'add', 'origin', remote)
  r.git('push', '-q', '-u', 'origin', 'main')
  r.commit('own fix\n', 'repair')
  r.git('push', '-q')
  const gate = () => readyGateReport({ head: r.git('rev-parse', 'HEAD') }, r.deps)
  assert.deepEqual([gate().ready, gate().laterChanges], [true, true])

  r.git('clone', '-q', remote, other)
  writeFileSync(join(other, 'b.txt'), 'by hand\n')
  r.git('-C', other, 'add', 'b.txt')
  r.git('-C', other, 'commit', '-qm', 'person')
  r.git('-C', other, 'push', '-q')
  r.git('fetch', '-q', 'origin', 'main')
  r.git('rebase', '-q', 'origin/main')
  r.commit('another fix\n', 'repair on top of the person')
  r.git('push', '-q')
  assert.deepEqual(gate().reasons, ['later-push-not-proven'])

  r.git('checkout', '-q', '--orphan', 'unrelated')
  r.commit('elsewhere\n', 'unrelated')
  assert.deepEqual(gate().reasons, ['reviewed-head-unrelated'])
})

test('readyGateReport: missing files are unknown verdict and unknown reviewed head', (t) => {
  const r = gitRepo(t, { verdict: null })
  rmSync(join(r.gitDir, 'boss-build-reviewed-head'))
  assert.deepEqual(readyGateReport({}, r.deps).reasons, [
    'review-verdict-unknown',
    'reviewed-head-unknown',
  ])
})

test('readyGateReport: capped, partial and disabled verdicts; override files win', (t) => {
  const r = gitRepo(t)
  const verdictFile = join(r.dir, 'other-verdict')
  writeFileSync(verdictFile, 'REVIEW_VERDICT=capped\n')
  assert.deepEqual(readyGateReport({ reviewVerdictFile: verdictFile }, r.deps).reasons, [
    'review-not-clean',
  ])
  const partial = readyGateReport({ reviewVerdictFile: verdictFile, partial: true }, r.deps)
  assert.deepEqual([partial.ready, partial.admittedFor], [true, 'partial'])
  writeFileSync(verdictFile, 'REVIEW_VERDICT=disabled\n')
  const disabled = readyGateReport(
    { reviewVerdictFile: verdictFile, reviewedHeadFile: join(r.dir, 'absent') },
    r.deps,
  )
  assert.deepEqual(
    [disabled.ready, disabled.reasons, disabled.reviewVerdict],
    [false, ['reviewed-head-unknown'], 'disabled'],
  )
})

test('readyGateReport: the route file grants partial only to a caller that honours it', (t) => {
  for (const route of ['partial\n', 'PARTIAL', ' partial ']) {
    const r = gitRepo(t, { verdict: 'capped', route })
    const unasked = readyGateReport({}, r.deps)
    assert.deepEqual([unasked.ready, unasked.reasons], [false, ['review-not-clean']], route)
    assert.equal('admittedFor' in unasked, false)
    assert.equal(main([], r.deps).admittedFor, 'partial', route)
  }
  for (const route of [null, '', 'full\n', 'partial-ish']) {
    const r = gitRepo(t, { verdict: 'capped', route })
    assert.deepEqual(main([], r.deps).reasons, ['review-not-clean'], String(route))
  }
  const other = gitRepo(t, { verdict: 'capped' })
  const routeFile = join(other.dir, 'elsewhere')
  writeFileSync(routeFile, 'partial\n')
  assert.equal(main(['--route-file', routeFile], other.deps).ready, true)
})

// ---------------------------------------------------------------------------
// CLI

test('main: strict flags, else UsageError', (t) => {
  const r = gitRepo(t)
  assert.equal(main([], r.deps).ready, true)
  for (const argv of [['--nope', 'x'], ['--head', HEAD], ['positional'], ['--partial=yes']])
    assert.throws(() => main(argv, r.deps), UsageError, argv.join(' '))
})
test('CLI: exit 0 ready, 3 not ready, 2 usage error; --partial admits a capped review', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'ready-gate-cli-'))
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  const verdictFile = join(dir, 'verdict'),
    reviewedFile = join(dir, 'reviewed')
  writeFileSync(reviewedFile, `${HEAD}\n`)
  const run = (...args) =>
    spawnSync(
      process.execPath,
      [
        GATE_SCRIPT,
        '--review-verdict-file',
        verdictFile,
        '--reviewed-head-file',
        reviewedFile,
        ...args,
      ],
      { cwd: dir, encoding: 'utf8' },
    )
  writeFileSync(verdictFile, 'REVIEW_VERDICT=clean\n')
  const ready = run()
  assert.equal(ready.status, 0, ready.stderr)
  assert.deepEqual(JSON.parse(ready.stdout), {
    ready: true,
    reasons: [],
    reviewVerdict: 'clean',
    reviewedHead: HEAD,
  })
  writeFileSync(verdictFile, 'REVIEW_VERDICT=capped\n')
  const capped = run()
  assert.equal(capped.status, 3)
  assert.deepEqual(JSON.parse(capped.stdout).reasons, ['review-not-clean'])
  const partial = run('--partial')
  assert.equal(partial.status, 0, partial.stderr)
  assert.equal(JSON.parse(partial.stdout).admittedFor, 'partial')
  const routeFile = join(dir, 'route')
  writeFileSync(routeFile, 'partial\n')
  const routed = run('--route-file', routeFile)
  assert.equal(routed.status, 0, routed.stderr)
  assert.equal(JSON.parse(routed.stdout).admittedFor, 'partial')
  const usage = run('--bogus', 'x')
  assert.equal(usage.status, 2)
  assert.equal(usage.stdout, '')
  assert.match(usage.stderr, /ready-gate/)
})

test('commandReader maps boss and preserves failed JSON payload error precedence', () => {
  const payload = { error: { code: 'api-error' }, code: 'other' }
  const calls = []
  const read = commandReader({
    bossBin: '/custom/boss',
    spawn: (...args) => {
      calls.push(args)
      return { status: 1, stdout: JSON.stringify(payload), error: { code: 'spawn-error' } }
    },
  })
  assert.deepEqual(read('boss', [], { json: true }), {
    ok: false,
    status: 1,
    error: 'api-error',
    payload,
    output: JSON.stringify(payload),
  })
  assert.equal(calls[0][0], '/custom/boss')
  assert.equal(calls[0][2].maxBuffer, 64 * 1024 * 1024)
  const plain = commandReader({ spawn: () => ({ status: 1, stdout: '{"code":"plain-error"}' }) })
  assert.equal(plain('git', [], { json: true }).error, 'plain-error')
})
test('commandReader refuses unreadable JSON and thrown spawns', () => {
  assert.deepEqual(
    commandReader({ spawn: () => ({ status: 0, stdout: 'oops' }) })('gh', [], { json: true }),
    { ok: false, status: 0, error: 'unreadable-json' },
  )
  assert.deepEqual(
    commandReader({
      spawn: () => {
        throw new Error('failed')
      },
    })('git', []),
    { ok: false, status: null, error: 'spawn-error' },
  )
})
