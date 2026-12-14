import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { sections } from './epic/merge-eligibility.mjs'
import { renderFollowUpSections, routeFollowUps } from './build/followup-route.mjs'
import { describeClaudeFailure, describeProbe } from './review/cross-review-lib.mjs'
import { SECOND_MODEL_AGENTS } from './second-model-order.mjs'
import * as reviewVerdict from './review-verdict.mjs'
import { REPORT_MARKER, main, verdictStatus } from './review-verdict.mjs'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const BASE = 'a'.repeat(40)
const HEAD = 'b'.repeat(40)

const finding = (over = {}) => ({
  id: 'f1',
  severity: 'P1',
  introduced: true,
  file: 'src/a.go',
  line: 12,
  title: 'nil map write',
  evidence: 'm is never initialised before m[k] = v on line 12',
  source: 'correctness',
  verified: true,
  fixed: false,
  ...over,
})

const verdict = (findings = [], over = {}) => ({
  version: 1,
  status: 'pass',
  base: BASE,
  head: HEAD,
  findings,
  fixPass: { ran: false },
  secondModel: { ran: false, reason: 'codex not installed' },
  ...over,
})

function run(argv, files = {}, overrides = {}) {
  const out = []
  const err = []
  const memFs = {
    writeFileSync: (p, data) => {
      files[p] = String(data)
    },
    readFileSync: (p) => {
      if (!(p in files)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' })
      return files[p]
    },
  }
  const code = main(argv, {
    fs: { ...memFs, ...overrides },
    stdout: (s) => out.push(s),
    stderr: (s) => err.push(s),
  })
  return { code, out: out.join(''), err: err.join('') }
}

const withVerdict = (v) => ({ '/v.json': JSON.stringify(v) })

test('only a verified, introduced, unfixed P0–P2 finding blocks', () => {
  const cases = [
    [finding(), 'blocked'],
    [finding({ severity: 'P0' }), 'blocked'],
    [finding({ severity: 'P2' }), 'blocked'],
    [finding({ severity: 'P3' }), 'pass'],
    [finding({ verified: false }), 'pass'],
    [finding({ introduced: false }), 'pass'],
    [finding({ fixed: true, fixCommit: 'c'.repeat(40) }), 'pass'],
  ]
  for (const [f, want] of cases)
    assert.equal(verdictStatus(verdict([f], { status: want })).status, want, JSON.stringify(f))
})

test('a stated status that contradicts the findings is corrected and warned, never trusted', () => {
  const lying = verdictStatus(verdict([finding()], { status: 'pass' }))
  assert.equal(lying.status, 'blocked')
  assert.ok(lying.warnings.some((w) => w.includes('contradicts')))
  const pessimist = verdictStatus(verdict([finding({ severity: 'P3' })], { status: 'blocked' }))
  assert.equal(pessimist.status, 'pass')
})

test('an error verdict stays an error whatever its findings say', () => {
  const r = verdictStatus({ version: 1, status: 'error', error: 'finder dispatch failed' })
  assert.equal(r.status, 'error')
  assert.deepEqual(r.errors, [])
})

test('cosmetic slips are normalised toward blocking; unsafe gaps are errors', () => {
  const sloppy = verdictStatus(
    verdict([
      {
        ...finding({ severity: 'p1', line: '12' }),
        introduced: undefined,
        fixed: undefined,
        source: undefined,
      },
    ]),
  )
  assert.equal(sloppy.status, 'blocked')
  assert.ok(sloppy.warnings.length >= 4)
  assert.equal(sloppy.verdict.findings[0].source, 'unknown')

  const noVerified = finding()
  delete noVerified.verified
  assert.equal(verdictStatus(verdict([noVerified])).status, 'error')
  assert.equal(verdictStatus(verdict([], { head: 'not-a-sha' })).status, 'error')
  assert.equal(verdictStatus(verdict([finding(), finding()])).status, 'error') // duplicate id
  assert.equal(verdictStatus(verdict([], { version: 2 })).status, 'error')
})

test('status CLI prints the recomputed word; an unreadable file is error with exit 2', () => {
  assert.deepEqual(run(['status', '/v.json'], withVerdict(verdict([finding()]))).out, 'blocked\n')
  const missing = run(['status', '/missing.json'])
  assert.equal(missing.out, 'error\n')
  assert.equal(missing.code, 2)
  const garbled = run(['status', '/v.json'], { '/v.json': '{not json' })
  assert.equal(garbled.out, 'error\n')
  assert.equal(garbled.code, 2)
})

test('validate exits 0 for a valid verdict and 2 for an invalid one', () => {
  assert.equal(run(['validate', '/v.json'], withVerdict(verdict())).code, 0)
  assert.equal(run(['validate', '/v.json'], withVerdict({ status: 'pass' })).code, 2)
})

test('usage errors exit 2', () => {
  assert.equal(run(['status']).code, 2)
  assert.equal(run(['bogus', '/v.json']).code, 2)
  assert.equal(run(['status', '/v.json', '--report']).code, 2)
  assert.equal(run(['render', '/v.json', '--pr-section', '--report']).code, 2)
  assert.equal(run(['render', '/v.json', '--unknown']).code, 2)
})

test('a passing PR section carries no Review findings heading; a blocked one names file:line', () => {
  const pass = run(
    ['render', '/v.json', '--pr-section'],
    withVerdict(verdict([finding({ severity: 'P2', introduced: false })])),
  )
  const passSections = sections(pass.out)
  assert.equal(passSections.has('review findings'), false)
  assert.ok(passSections.get('review notes').some((l) => l.includes('src/a.go:12')))

  const blocked = run(['render', '/v.json', '--pr-section'], withVerdict(verdict([finding()])))
  assert.ok(
    sections(blocked.out)
      .get('review findings')
      .some((l) => l.includes('src/a.go:12')),
  )

  const error = run(['render', '/v.json', '--pr-section'], { '/v.json': '[]' })
  assert.equal(error.code, 2)
  assert.ok(sections(error.out).has('review findings'))
})

test('PR sections always carry the coverage and cross-model tokens the review earned', () => {
  const ran = verdict([], { secondModel: { ran: true, agent: 'codex' } })
  const ok = sections(run(['render', '/v.json', '--pr-section'], withVerdict(ran)).out)
  assert.deepEqual(ok.get('review coverage').filter(Boolean), ['full'])
  assert.deepEqual(ok.get('cross-model review').filter(Boolean), ['ran (codex)'])
  const agy = reviewVerdict.validateVerdict(
    verdict([], { secondModel: { ran: true, agent: 'antigravity' } }),
  )
  assert.equal(agy.ok, true)
  assert.deepEqual(agy.warnings, [])
  const skipped = sections(run(['render', '/v.json', '--pr-section'], withVerdict(verdict())).out)
  assert.match(skipped.get('cross-model review').find(Boolean), /^skipped: codex not installed/)
  const broken = sections(run(['render', '/v.json', '--pr-section'], {}).out)
  assert.match(broken.get('review coverage').find(Boolean), /^none: /)
  assert.match(broken.get('cross-model review').find(Boolean), /^error: /)
})

test('merge pools a chain into one verdict; any unusable member makes it an error', () => {
  const files = {
    '/a.json': JSON.stringify(verdict([finding({ severity: 'P3' })])),
    '/b.json': JSON.stringify(verdict([finding()], { base: 'c'.repeat(40), head: 'd'.repeat(40) })),
  }
  const merged = run(['merge', '--out', '/m.json', '/a.json', '/b.json'], files)
  assert.equal(merged.out, 'blocked\n')
  const pooled = JSON.parse(files['/m.json'])
  assert.equal(pooled.findings.length, 2) // same id in both members stays distinct
  assert.equal(pooled.base, BASE)
  assert.equal(pooled.head, 'd'.repeat(40))
  assert.equal(run(['status', '/m.json'], files).out, 'blocked\n')

  const withMissing = run(['merge', '--out', '/m.json', '/a.json', '/gone.json'], files)
  assert.equal(withMissing.code, 2)
  assert.equal(run(['status', '/m.json'], files).out, 'error\n')
  assert.equal(run(['merge', '/a.json'], files).code, 2) // --out is required
})

test('the report leads with the comment marker so PR upserts find it, in every status', () => {
  for (const files of [withVerdict(verdict([finding()])), withVerdict(verdict()), {}]) {
    const { out } = run(['render', '/v.json', '--report'], files)
    assert.equal(out.split('\n')[0], REPORT_MARKER)
  }
})

test('followups emit only serious pre-existing findings, routed to ## Review follow-ups', () => {
  const v = verdict([
    finding({ id: 'blocker' }),
    finding({ id: 'old-p1', introduced: false, file: 'old.go', line: 4 }),
    finding({ id: 'old-p3', introduced: false, severity: 'P3' }),
    finding({ id: 'unverified', introduced: false, verified: false }),
    finding({ id: 'fixed', introduced: false, fixed: true }),
  ])
  const { out, code } = run(['followups', '/v.json'], withVerdict(v))
  assert.equal(code, 0)
  const candidates = JSON.parse(out)
  assert.equal(candidates.length, 1)
  assert.ok(candidates[0].text.includes('old.go:4'))

  const routed = routeFollowUps(candidates)
  assert.deepEqual(routed.warnings, [])
  const body = renderFollowUpSections(routed)
  assert.deepEqual(routed.humanFollowUp, [])
  assert.ok(sections(body).has('review follow-ups'))
})

for (const agent of ['claude', 'codex', 'antigravity']) {
  for (const condition of ['not_authed', 'not_installed']) {
    test(`followups route ${agent} ${condition} as one canonical host note`, () => {
      const reason = `${agent}-review: ${describeProbe(agent, condition)}`
      const v = verdict([finding({ introduced: false })], { secondModel: { ran: false, reason } })
      const { out, code } = run(['followups', '/v.json'], withVerdict(v))
      assert.equal(code, 0)
      const candidates = JSON.parse(out)
      assert.equal(candidates.filter((c) => c.source === 'review-finding').length, 1)
      const hosts = candidates.filter((c) => c.source === 'host')
      assert.deepEqual(hosts, [
        { source: 'host', where: `cross-model review: ${agent} ${condition}`, text: reason },
      ])
      assert.equal(routeFollowUps(hosts).hostNotes[0].where, hosts[0].where)
    })
  }
}
test('followups route every diagnosed Claude not_authed reason as one host note', () => {
  const loggedOut = { loggedIn: false, authMethod: 'none', defaultConfigDir: true }
  const unknown = { loggedIn: 'unknown', authMethod: 'unknown', defaultConfigDir: 'unknown' }
  for (const [env, status] of [
    [{}, loggedOut],
    [{ ANTHROPIC_API_KEY: 'k', ANTHROPIC_BASE_URL: 'u' }, unknown],
    [{ CLAUDE_CODE_OAUTH_TOKEN: 't' }, unknown],
    [{}, unknown],
  ]) {
    const reason = `claude-review: ${describeClaudeFailure('not_authed', { env, status, bare: false })}`
    const v = verdict([], { secondModel: { ran: false, reason } })
    const { out, code } = run(['followups', '/v.json'], withVerdict(v))
    assert.equal(code, 0)
    assert.deepEqual(JSON.parse(out), [
      { source: 'host', where: 'cross-model review: claude not_authed', text: reason },
    ])
  }
})
test('host candidates fall back to the verdict agent or second-model', () => {
  for (const agent of ['codex', undefined]) {
    const v = verdict([], {
      secondModel: { ran: false, agent, reason: 'probe returned not_authed: login needed' },
    })
    const candidates = JSON.parse(run(['followups', '/v.json'], withVerdict(v)).out)
    assert.equal(candidates[0].where, `cross-model review: ${agent ?? 'second-model'} not_authed`)
  }
})
test('successful or transient second-model results do not produce host notes', () => {
  for (const secondModel of [
    { ran: true, agent: 'claude', reason: 'not_authed' },
    { ran: false, reason: 'error: readiness check failed' },
    { ran: false, reason: 'timed out' },
  ]) {
    assert.deepEqual(
      JSON.parse(run(['followups', '/v.json'], withVerdict(verdict([], { secondModel }))).out),
      [],
    )
  }
  assert.deepEqual(reviewVerdict.followUpCandidates({ status: 'error' }), [])
})

test('followups on an unusable verdict exit 2 rather than print an empty list', () => {
  const r = run(['followups', '/missing.json'])
  assert.equal(r.code, 2)
  assert.equal(r.out, '')
})

test('the CLI runs as an entry point', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'review-verdict-'))
  const file = path.join(dir, 'review-verdict.json')
  fs.writeFileSync(file, JSON.stringify(verdict([finding()])))
  const r = spawnSync(process.execPath, [path.join(HERE, 'review-verdict.mjs'), 'status', file], {
    encoding: 'utf8',
  })
  fs.rmSync(dir, { recursive: true, force: true })
  assert.equal(r.status, 0)
  assert.equal(r.stdout, 'blocked\n')
})

const directory = (name, isDirectory = true) => ({ name, isDirectory: () => isDirectory })
const poolArgs = ['pool', '--root', '/reviews', '--out', '/pooled.json', '--note', '/note']
function poolRun(entries, files = {}, overrides = {}) {
  return run(poolArgs, files, {
    readdirSync: (dir, options) => {
      assert.deepEqual(options, { withFileTypes: true })
      if (!(dir in entries)) throw new Error(`unreadable directory ${dir}`)
      return entries[dir]
    },
    ...overrides,
  })
}

test('pool orders passes and members numerically and ignores other entries', () => {
  const entries = [
    { pass: '10', member: '1' },
    { pass: '2', member: '10' },
    { pass: '1', member: '1' },
    { pass: '2', member: '2' },
    { pass: 'notes', member: '1' },
    { pass: '2', member: 'notes' },
  ]
  assert.deepEqual(reviewVerdict.poolVerdictFiles(entries), [
    '1/1/review-verdict.json',
    '2/2/review-verdict.json',
    '2/10/review-verdict.json',
    '10/1/review-verdict.json',
  ])
  const files = {}
  for (const [pass, head] of [
    ['1', BASE],
    ['2', 'c'.repeat(40)],
    ['10', HEAD],
  ])
    files[`/reviews/${pass}/1/review-verdict.json`] = JSON.stringify(
      verdict([], { base: pass === '1' ? BASE : 'd'.repeat(40), head }),
    )
  const result = poolRun(
    {
      '/reviews': [
        directory('10'),
        directory('skills.txt', false),
        directory('notes'),
        directory('2'),
        directory('1'),
      ],
      '/reviews/1': [directory('1'), directory('notes'), directory('2', false)],
      '/reviews/2': [directory('1')],
      '/reviews/10': [directory('1')],
    },
    files,
  )
  assert.equal(result.code, 0)
  assert.equal(result.out, 'clean\n')
  assert.equal(files['/note'], 'REVIEW_VERDICT=clean\n')
  const pooled = JSON.parse(files['/pooled.json'])
  assert.equal(pooled.base, BASE)
  assert.equal(pooled.head, HEAD)
})

test('pool writes error/none for a missing member verdict, an empty root or an unreadable directory', () => {
  for (const entries of [
    { '/reviews': [directory('1')], '/reviews/1': [directory('1')] },
    { '/reviews': [] },
    {},
  ]) {
    const files = {}
    const result = poolRun(entries, files)
    assert.equal(result.code, 0)
    assert.equal(result.out, 'none\n')
    assert.equal(files['/note'], 'REVIEW_VERDICT=none\n')
    assert.equal(JSON.parse(files['/pooled.json']).status, 'error')
  }
})

test('pool rejects bad arguments and failed writes with exit 2 and stderr only', () => {
  for (const args of [
    ['pool'],
    [...poolArgs, 'extra'],
    poolArgs.slice(0, -2),
    [...poolArgs, '--report'],
    ['status', '/v.json', '--root', '/reviews'],
    ['merge', '--out', '/m.json', '/v.json', '--note', '/note'],
  ]) {
    const result = run(args)
    assert.equal(result.code, 2)
    assert.equal(result.out, '')
    assert.ok(result.err)
  }
  for (const failingPath of ['/pooled.json', '/note']) {
    const result = poolRun(
      { '/reviews': [] },
      {},
      {
        writeFileSync: (file) => {
          if (file === failingPath) throw new Error('write denied')
        },
      },
    )
    assert.equal(result.code, 2)
    assert.equal(result.out, '')
    assert.match(result.err, /write denied/)
  }
})

test('appending a passing review never improves the pooled note for sequences up to three passes', () => {
  const ranks = { clean: 0, capped: 1, none: 2 }
  const outcomes = {
    pass: verdictStatus(verdict()),
    blocked: verdictStatus(verdict([finding()])),
    error: verdictStatus({ version: 1, status: 'error', error: 'dispatch failed' }),
  }
  let sequences = [[]]
  for (let length = 1; length <= 3; length++) {
    sequences = sequences.flatMap((sequence) =>
      Object.values(outcomes).map((result) => [...sequence, result]),
    )
    for (const sequence of sequences) {
      const before = reviewVerdict.noteVerdict(reviewVerdict.mergeVerdicts(sequence).status)
      const after = reviewVerdict.noteVerdict(
        reviewVerdict.mergeVerdicts([...sequence, outcomes.pass]).status,
      )
      assert.ok(ranks[after] >= ranks[before])
    }
  }
  assert.equal(reviewVerdict.noteVerdict('unexpected'), 'none')
})

function resolutionPool(verdicts) {
  const files = {}
  const entries = { '/reviews': [] }
  for (const { pass, member = '1', value } of verdicts) {
    if (!entries[`/reviews/${pass}`]) {
      entries['/reviews'].push(directory(pass))
      entries[`/reviews/${pass}`] = []
    }
    entries[`/reviews/${pass}`].push(directory(member))
    files[`/reviews/${pass}/${member}/review-verdict.json`] = JSON.stringify(value)
  }
  const result = poolRun(entries, files)
  return { ...result, pooled: JSON.parse(files['/pooled.json']) }
}

test('later explicit resolutions retire notes and pre-existing P2 findings', () => {
  for (const extra of [{ severity: 'P2', introduced: false }, { severity: 'P3' }]) {
    const { pooled, err } = resolutionPool([
      { pass: '1', value: verdict([finding(extra)]) },
      { pass: '2', value: verdict([], { resolves: ['1.1:f1'], head: 'c'.repeat(40) }) },
    ])
    const f = pooled.findings[0]
    assert.equal(f.fixed, true)
    assert.equal(f.ref, '1.1:f1')
    assert.equal(f.fixCommit, 'c'.repeat(40))
    assert.equal(f.resolvedBy, '2.1')
    assert.equal(pooled.resolves, undefined)
    const result = verdictStatus(pooled)
    assert.doesNotMatch(reviewVerdict.renderPrSection(result), /## Unapplied review findings/)
    assert.match(reviewVerdict.renderReport(result), /### Fixed in review/)
    assert.deepEqual(
      reviewVerdict.parseReportFindings(reviewVerdict.renderReport(result)).findings,
      [],
    )
    assert.equal(err, '')
  }
})

test('resolved pre-existing P0/P1 findings leave followups', () => {
  for (const severity of ['P0', 'P1']) {
    const { pooled } = resolutionPool([
      { pass: '1', value: verdict([finding({ severity, introduced: false })]) },
      { pass: '2', value: verdict([], { resolves: ['1.1:f1'] }) },
    ])
    assert.equal(run(['followups', '/v.json'], withVerdict(pooled)).out, '[]\n')
  }
})

for (const severity of ['P0', 'P1', 'P2'])
  test(`pool cannot clear a blocking ${severity} finding and keeps the capped note`, () => {
    const result = resolutionPool([
      { pass: '1', value: verdict([finding({ severity })]) },
      { pass: '2', value: verdict([], { resolves: ['1.1:f1'] }) },
    ])
    assert.equal(result.pooled.findings[0].fixed, false)
    assert.equal(result.pooled.status, 'blocked')
    assert.equal(result.out, 'capped\n')
    assert.match(result.err, /1\.1:f1.*blocking/)
  })

test('pool warns for unknown, same-pass and later-pass resolution refs', () => {
  const result = resolutionPool([
    {
      pass: '1',
      value: verdict([finding({ severity: 'P3' })], {
        resolves: ['1.1:f1', '2.1:f1', '9.1:missing'],
      }),
    },
    { pass: '2', value: verdict([finding({ severity: 'P3' })]) },
  ])
  assert.ok(result.pooled.findings.every((f) => !f.fixed))
  for (const ref of ['1.1:f1', '2.1:f1', '9.1:missing']) assert.ok(result.err.includes(ref))
  assert.equal(result.err.trim().split('\n').length, 3)
})

test('resolves validation drops malformed values and deduplicates without invalidating', () => {
  for (const resolves of ['1.1:f1', ['f1', 1]]) {
    const result = run(['validate', '/v.json'], withVerdict(verdict([], { resolves })))
    assert.equal(result.code, 0)
    assert.match(result.err, /resolves/)
    assert.deepEqual(reviewVerdict.validateVerdict(verdict([], { resolves })).verdict.resolves, [])
  }
  assert.deepEqual(reviewVerdict.validateVerdict(verdict()).verdict.resolves, [])
  assert.deepEqual(
    reviewVerdict.validateVerdict(verdict([], { resolves: ['1.1:f1', '1.1:f1'] })).verdict.resolves,
    ['1.1:f1'],
  )
  const result = resolutionPool([{ pass: '1', value: verdict([], { resolves: ['bad'] }) }])
  assert.match(result.err, /resolves/)
  assert.equal(result.out, 'clean\n')
})

test('pool stamps stable refs without changing merge ids and disambiguates chain members', () => {
  const first = verdict([finding({ severity: 'P3' })])
  const single = resolutionPool([{ pass: '1', value: first }]).pooled
  assert.equal(single.findings[0].ref, '1.1:f1')
  assert.equal(
    single.findings[0].id,
    reviewVerdict.mergeVerdicts([verdictStatus(first)]).findings[0].id,
  )
  const values = [first, first, verdict([], { resolves: ['1.2:f1'] })]
  const { pooled } = resolutionPool([
    { pass: '1', member: '1', value: values[0] },
    { pass: '1', member: '2', value: values[1] },
    { pass: '2', value: values[2] },
  ])
  assert.deepEqual(
    pooled.findings.map((f) => f.id),
    reviewVerdict.mergeVerdicts(values.map(verdictStatus)).findings.map((f) => f.id),
  )
  assert.deepEqual(
    pooled.findings.map((f) => f.fixed),
    [false, true],
  )
})

test('appending a passing review resolving every earlier ref never improves the pooled note', () => {
  const ranks = { clean: 0, capped: 1, none: 2 }
  const outcomes = [
    verdict([finding({ severity: 'P3' })]),
    verdict([finding()]),
    { version: 1, status: 'error', error: 'dispatch failed' },
  ]
  let sequences = [[]]
  for (let length = 1; length <= 3; length++) {
    sequences = sequences.flatMap((sequence) => outcomes.map((value) => [...sequence, value]))
    for (const sequence of sequences) {
      const entries = sequence.map((value, i) => ({ pass: String(i + 1), value }))
      const before = resolutionPool(entries).out.trim()
      const after = resolutionPool([
        ...entries,
        {
          pass: String(length + 1),
          value: verdict([], { resolves: sequence.map((_, i) => `${i + 1}.1:f1`) }),
        },
      ]).out.trim()
      assert.ok(ranks[after] >= ranks[before])
    }
  }
})

test('resolvable lists only verified unfixed nonblocking ref-bearing findings', () => {
  const findings = [
    finding({ id: 'p2', severity: 'P2', introduced: false, ref: '1.1:p2' }),
    finding({ id: 'p3', severity: 'P3', ref: '1.1:p3' }),
    finding({ id: 'old', introduced: false, ref: '1.1:old' }),
    finding({ id: 'block', ref: '1.1:block' }),
    finding({ id: 'unverified', severity: 'P3', verified: false, ref: '1.1:unverified' }),
    finding({ id: 'fixed', severity: 'P3', fixed: true, fixCommit: HEAD, ref: '1.1:fixed' }),
    finding({ id: 'no-ref', severity: 'P3' }),
  ]
  const result = run(['resolvable', '/v.json'], withVerdict(verdict(findings)))
  assert.equal(result.code, 0)
  assert.deepEqual(
    JSON.parse(result.out),
    findings.slice(0, 3).map(({ ref, severity, introduced, file, line, title }) => ({
      ref,
      severity,
      introduced,
      file,
      line,
      title,
    })),
  )
  assert.equal(run(['resolvable', '/missing']).code, 2)
  assert.equal(
    run(['resolvable', '/v.json'], withVerdict({ version: 1, status: 'error', error: 'failed' }))
      .code,
    2,
  )
})

test('pool CLI discovers real directories and writes the capped note for a blocking review', (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'review-verdict-pool-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  const root = path.join(dir, 'reviews')
  const member = path.join(root, '1', '1')
  fs.mkdirSync(member, { recursive: true })
  fs.writeFileSync(path.join(member, 'review-verdict.json'), JSON.stringify(verdict([finding()])))
  const out = path.join(dir, 'verdict.json')
  const note = path.join(dir, 'note')
  const result = spawnSync(
    process.execPath,
    [path.join(HERE, 'review-verdict.mjs'), 'pool', '--root', root, '--out', out, '--note', note],
    { encoding: 'utf8' },
  )
  assert.equal(result.status, 0)
  assert.equal(result.stdout, 'capped\n')
  assert.equal(fs.readFileSync(note, 'utf8'), 'REVIEW_VERDICT=capped\n')
  assert.equal(JSON.parse(fs.readFileSync(out, 'utf8')).status, 'blocked')
  assert.equal(reviewVerdict.noteVerdict('pass'), 'clean')
  assert.equal(reviewVerdict.noteVerdict('blocked'), 'capped')
  assert.equal(reviewVerdict.noteVerdict('error'), 'none')
})

test('standing report findings round trip and reject malformed trailers', () => {
  const open = finding({ severity: 'P2', evidence: 'details --> safe' })
  const result = verdictStatus(
    verdict([open, finding({ id: 'fixed', fixed: true }), finding({ id: 'raw', verified: false })]),
  )
  const parsed = reviewVerdict.parseReportFindings(reviewVerdict.renderReport(result))
  const fixed = finding({ id: 'fixed', fixed: true })
  assert.deepEqual(parsed, {
    version: 2,
    base: BASE,
    head: HEAD,
    findings: [
      Object.fromEntries(
        ['id', 'severity', 'file', 'line', 'title', 'evidence', 'introduced', 'assertionHead'].map(
          (k) => [k, k === 'assertionHead' ? HEAD : open[k]],
        ),
      ),
    ],
    fixed: [
      Object.fromEntries(
        ['id', 'severity', 'file', 'line', 'title', 'evidence'].map((k) => [k, fixed[k]]),
      ),
    ],
    acceptance: [],
  })
  for (const body of [
    '',
    '<!-- bs-review-findings v1 base=x head=y eA -->',
    `<!-- bs-review-findings v3 base=${BASE} head=${HEAD} ${encoded([])} -->`,
    `<!-- bs-review-findings v2 base=${BASE} head=${HEAD} ${encoded([])} -->`,
    `<!-- bs-review-findings v2 base=${BASE} head=${HEAD} ${encoded({ findings: [], fixed: [{ id: 'x' }] })} -->`,
  ])
    assert.equal(reviewVerdict.parseReportFindings(body), null)
})

const encoded = (payload) => Buffer.from(JSON.stringify(payload)).toString('base64url')

test('a v1 trailer still parses, with no fixed findings and no acceptance rows', () => {
  const open = Object.fromEntries(
    ['id', 'severity', 'file', 'line', 'title', 'evidence', 'introduced'].map((k) => [
      k,
      finding()[k],
    ]),
  )
  const body = `<!-- bs-review -->\n<!-- bs-review-findings v1 base=${BASE} head=${HEAD} ${encoded([open])} -->`
  assert.deepEqual(reviewVerdict.parseReportFindings(body), {
    version: 1,
    base: BASE,
    head: HEAD,
    findings: [open],
    fixed: [],
    acceptance: [],
  })
})

test('a v2 trailer carries fixed findings and acceptance rows with their head', () => {
  const fixCommit = 'c'.repeat(40)
  const result = verdictStatus(
    verdict([finding({ id: 'gone', fixed: true, fixCommit, line: 40 })], {
      acceptance: {
        head: HEAD,
        tree: BASE,
        criteria: [
          { id: 'AC1', text: 'Saves the draft', result: 'met', check: 'go test ./draft' },
          { id: 'AC2', text: 'Shows the | count', result: 'unchecked' },
        ],
      },
    }),
  )
  const parsed = reviewVerdict.parseReportFindings(reviewVerdict.renderReport(result))
  assert.equal(parsed.findings.length, 0)
  assert.deepEqual(parsed.fixed, [
    {
      id: 'gone',
      severity: 'P1',
      file: 'src/a.go',
      line: 40,
      title: 'nil map write',
      evidence: finding().evidence,
      fixCommit,
    },
  ])
  assert.deepEqual(parsed.acceptance, [
    { id: 'AC1', text: 'Saves the draft', result: 'met', check: 'go test ./draft', head: HEAD },
    { id: 'AC2', text: 'Shows the | count', result: 'unchecked', check: '', head: HEAD },
  ])
})
test('standing report bounds large evidence while preserving titles', () => {
  const body = reviewVerdict.renderReport(
    verdictStatus(verdict([finding({ evidence: 'x'.repeat(100000), title: 'keep title' })])),
  )
  const parsed = reviewVerdict.parseReportFindings(body)
  assert.equal(parsed.findings[0].title, 'keep title')
  assert.ok(parsed.findings[0].evidence.endsWith('…'))
  assert.ok(body.length < 65536)
})

test('report trailers preserve category-style notes for the shared note predicate', () => {
  const result = verdictStatus(verdict([finding({ severity: 'P2', category: 'style' })]))
  const parsed = reviewVerdict.parseReportFindings(reviewVerdict.renderReport(result))
  assert.equal(parsed.findings[0].severity, 'style')
})

test('review notes fold with pre-existing P2 findings without holding the review', () => {
  for (const note of [
    finding({ severity: 'P3' }),
    finding({ severity: 'style' }),
    finding({ severity: 'P2', category: 'style' }),
    finding({ severity: 'P1', category: 'style' }),
  ]) {
    assert.equal(reviewVerdict.isReviewNote(note), true)
    assert.equal(reviewVerdict.isReviewNote({ ...note, verified: false }), false)
    assert.equal(reviewVerdict.isReviewNote({ ...note, fixed: true }), false)
    const result = { status: 'pass', verdict: verdict([note]), errors: [] }
    const pr = reviewVerdict.renderPrSection(result)
    const report = reviewVerdict.renderReport(result)
    assert.doesNotMatch(pr, /## (?:Review findings|Unapplied review findings)/)
    assert.match(
      pr,
      /## Review notes\n1 note — notes never block\n\n<details><summary>Notes<\/summary>/,
    )
    assert.match(report, /0 pre-existing, 1 notes\./)
    assert.match(
      report,
      /### Notes \(never block\)\n1 note — notes never block\n\n<details><summary>Notes<\/summary>/,
    )
    for (const rendered of [pr, report]) {
      assert.doesNotMatch(rendered, /- \[ \]/)
      assert.match(
        rendered,
        /<details><summary>Notes<\/summary>[\s\S]*- \*\*.*src\/a\.go:12.*nil map write[\s\S]*<\/details>/,
      )
    }
    assert.equal(verdictStatus(verdict([note])).status, 'pass')
    assert.equal(run(['status', '/v.json'], withVerdict(verdict([note]))).out, 'pass\n')
  }
  const result = verdictStatus(
    verdict([
      finding({ id: 'note', severity: 'P3' }),
      finding({ id: 'p2', severity: 'P2', title: 'introduced P2' }),
      finding({ id: 'old-p2', severity: 'P2', introduced: false, title: 'pre-existing P2' }),
    ]),
  )
  const pr = sections(reviewVerdict.renderPrSection(result))
  assert.match(pr.get('review findings').join('\n'), /- \[ \].*introduced P2/)
  assert.match(pr.get('review notes').join('\n'), /pre-existing P2 \(pre-existing\)/)
  assert.equal(pr.has('unapplied review findings'), false)
  const report = reviewVerdict.renderReport(result)
  assert.doesNotMatch(report, /### Unapplied review findings/)
  assert.match(report, /pre-existing P2 \(pre-existing\)/)
  assert.match(report, /1 blocking, 0 fixed, 0 pre-existing, 2 notes\./)
})

test('acceptance validates independently of review status and survives latest-block pooling', () => {
  const acceptance = {
    head: HEAD,
    tree: BASE,
    criteria: [{ id: 'AC1', result: 'unmet', check: 'false' }],
  }
  const first = verdict([], { acceptance })
  assert.equal(reviewVerdict.validateVerdict(first).ok, true)
  assert.equal(verdictStatus(first).status, 'pass')
  for (const key of ['head', 'tree']) {
    const bad = structuredClone(first)
    delete bad.acceptance[key]
    assert.match(reviewVerdict.validateVerdict(bad).errors.join(' '), new RegExp(key))
  }
  const bad = structuredClone(first)
  bad.acceptance.criteria[0].result = 'pass'
  assert.match(reviewVerdict.validateVerdict(bad).errors.join(' '), /result/)
  const second = verdict([], { acceptance: { ...acceptance, tree: HEAD } })
  for (const [last, expected] of [
    [second, HEAD],
    [verdict(), BASE],
  ]) {
    const inputs = [first, last].map(verdictStatus)
    assert.equal(reviewVerdict.mergeVerdicts(inputs).acceptance.tree, expected)
    assert.equal(
      reviewVerdict.poolVerdicts(inputs.map((result, i) => ({ pass: i + 1, member: 1, result })))
        .verdict.acceptance.tree,
      expected,
    )
  }
  assert.match(reviewVerdict.renderReport(verdictStatus(first)), /### Acceptance certification/)
  assert.doesNotMatch(
    reviewVerdict.renderReport(verdictStatus(verdict())),
    /### Acceptance certification/,
  )
})

test('the certification table names a derived check instead of "no check"', () => {
  const criteria = [
    { id: 'AC1', result: 'met', check: null, derivedCheck: 'node --test a.test.mjs' },
  ]
  const report = reviewVerdict.renderReport(
    verdictStatus(verdict([], { acceptance: { head: HEAD, tree: BASE, criteria } })),
  )
  assert.match(report, /\| AC1 \| met \| node --test a\.test\.mjs \(derived\) \|/)
})

test('attach-acceptance validates before changing the verdict', () => {
  const acceptance = { head: HEAD, tree: BASE, criteria: [{ id: 'AC1', result: 'met' }] }
  const files = { ...withVerdict(verdict()), '/a.json': JSON.stringify(acceptance) }
  assert.equal(run(['attach-acceptance', '/v.json', '/a.json'], files).code, 0)
  assert.deepEqual(JSON.parse(files['/v.json']).acceptance, acceptance)
  for (const v of [verdict(), { version: 1, status: 'error', error: 'review failed' }]) {
    const untouched = withVerdict(v)
    const before = untouched['/v.json']
    assert.equal(run(['attach-acceptance', '/v.json', '/missing'], untouched).code, 2)
    assert.equal(untouched['/v.json'], before)
    untouched['/a.json'] = JSON.stringify(acceptance)
    if (v.status === 'error') {
      assert.equal(run(['attach-acceptance', '/v.json', '/a.json'], untouched).code, 2)
      assert.equal(untouched['/v.json'], before)
    }
  }
})

test('coverage gaps validate structurally without changing finding status', () => {
  for (const coverage of [
    null,
    [],
    {},
    { gaps: null },
    { gaps: [null] },
    { gaps: [{ worker: '', reason: 'capacity' }] },
    { gaps: [{ worker: 'security', reason: ' ' }] },
  ]) {
    const result = run(['validate', '/v.json'], withVerdict(verdict([], { coverage })))
    assert.equal(result.code, 2)
    assert.match(result.err, /coverage/)
  }
  const coverage = { gaps: [{ worker: 'security', reason: 'thread limit' }] }
  assert.equal(verdictStatus(verdict([], { coverage })).status, 'pass')
  assert.equal(verdictStatus(verdict([finding()], { coverage })).status, 'blocked')
})

test('coverage renders full, partial and no-reviewer tokens in PR and report', () => {
  for (const [coverage, secondModel, token] of [
    [undefined, { ran: false }, 'full'],
    [{ gaps: [] }, { ran: false }, 'full'],
    [
      { gaps: [{ worker: 'security', reason: 'thread limit' }] },
      { ran: false },
      'partial: security (thread limit)',
    ],
    [
      {
        gaps: ['correctness', 'guidelines', 'security'].map((worker) => ({
          worker,
          reason: 'thread limit',
        })),
      },
      { ran: false },
      'none: no reviewer ran (correctness (thread limit); guidelines (thread limit); security (thread limit))',
    ],
    [
      {
        gaps: ['correctness', 'guidelines', 'security'].map((worker) => ({
          worker,
          reason: 'thread limit',
        })),
      },
      { ran: true, agent: 'claude' },
      'partial: correctness (thread limit); guidelines (thread limit); security (thread limit)',
    ],
  ]) {
    const result = verdictStatus(verdict([], { coverage, secondModel }))
    assert.equal(
      sections(reviewVerdict.renderPrSection(result)).get('review coverage').join('\n').trim(),
      token,
    )
    assert.ok(reviewVerdict.renderReport(result).includes(`Coverage: ${token}`))
  }
})

test('merge unions exact gaps and pool prefixes each pass and member', () => {
  const gap = { worker: 'security', reason: 'thread limit' }
  const one = verdictStatus(verdict([], { coverage: { gaps: [gap, gap] } }))
  const two = verdictStatus(
    verdict([], { coverage: { gaps: [{ worker: 'correctness', reason: 'no slot' }] } }),
  )
  assert.deepEqual(reviewVerdict.mergeVerdicts([one, two]).coverage.gaps, [
    gap,
    two.verdict.coverage.gaps[0],
  ])
  const pooled = reviewVerdict.poolVerdicts([
    { pass: '1', member: '2', result: one },
    { pass: '2', member: '1', result: two },
  ]).verdict
  assert.deepEqual(pooled.coverage.gaps, [
    { ...gap, worker: '1.2:security' },
    { worker: '2.1:correctness', reason: 'no slot' },
  ])
  assert.equal(pooled.status, 'pass')
})

test('pooled coverage preserves successful reviewers across passes and repeated merges', () => {
  assert.equal(
    reviewVerdict.validateVerdict(
      verdict([], {
        coverage: { gaps: [], hasReviewerRun: 'yes' },
      }),
    ).ok,
    false,
  )
  const make = (missing) =>
    verdictStatus(
      verdict([], {
        coverage: { gaps: missing.map((worker) => ({ worker, reason: 'no slot' })) },
      }),
    )
  const all = ['correctness', 'guidelines', 'security']
  for (const passes of [
    [all, []],
    [['security'], ['correctness', 'guidelines']],
  ]) {
    const pooled = reviewVerdict.poolVerdicts(
      passes.map((missing, i) => ({
        pass: String(i + 1),
        member: '1',
        result: make(missing),
      })),
    )
    assert.match(reviewVerdict.renderPrSection(pooled), /\npartial: /)
    const merged = verdictStatus(reviewVerdict.mergeVerdicts([pooled, make(all)]))
    assert.match(reviewVerdict.renderPrSection(merged), /\npartial: /)
    const repooled = reviewVerdict.poolVerdicts([{ pass: '3', member: '1', result: merged }])
    assert.match(reviewVerdict.renderPrSection(repooled), /\npartial: /)
  }
  const absent = reviewVerdict.poolVerdicts(
    [all, all].map((missing, i) => ({
      pass: String(i + 1),
      member: '1',
      result: make(missing),
    })),
  )
  assert.match(reviewVerdict.renderPrSection(absent), /\nnone: no reviewer ran /)
})

test('a fixed P2 passes and is listed as fixed in review', () => {
  const result = verdictStatus(verdict([finding({ severity: 'P2', fixed: true, fixCommit: HEAD })]))
  assert.equal(result.status, 'pass')
  assert.match(reviewVerdict.renderReport(result), /### Fixed in review[\s\S]*\*\*P2\*\*/)
  const open = verdictStatus(verdict([finding({ severity: 'P2' })]))
  assert.equal(reviewVerdict.noteVerdict(open.status), 'capped')
})

test('validated findings partition cleanly across blocking, serious pre-existing and review notes', () => {
  const expectedReviewNote = {
    P0: { introduced: { normal: false, style: true }, preexisting: { normal: false, style: true } },
    P1: { introduced: { normal: false, style: true }, preexisting: { normal: false, style: true } },
    P2: { introduced: { normal: false, style: true }, preexisting: { normal: true, style: true } },
    P3: { introduced: { normal: true, style: true }, preexisting: { normal: true, style: true } },
    style: {
      introduced: { normal: true, style: true },
      preexisting: { normal: true, style: true },
    },
  }
  const severities = ['P0', 'P1', 'P2', 'P3', 'style', 'p0', 'p1', 'p2', 'p3', 'STYLE', 'Style']
  for (const severity of severities)
    for (const introduced of [true, false, undefined])
      for (const category of [undefined, 'correctness', 'style'])
        for (const verified of [true, false])
          for (const fixed of [false, true]) {
            const raw = finding({
              severity,
              introduced,
              verified,
              fixed,
              ...(category === undefined ? {} : { category }),
            })
            const result = verdictStatus(verdict([raw]))
            assert.deepEqual(result.errors, [], JSON.stringify(raw))
            const f = result.verdict.findings[0]
            const blocking = reviewVerdict.isBlocking(f)
            const serious = reviewVerdict.isSeriousPreexisting(f)
            const note = reviewVerdict.isReviewNote(f)
            const label = JSON.stringify({ severity, introduced, category, verified, fixed })
            assert.equal(result.status, blocking ? 'blocked' : 'pass', label)
            if (!verified || fixed) {
              assert.equal(blocking, false, label)
              assert.equal(serious, false, label)
              assert.equal(note, false, label)
              continue
            }
            assert.equal(blocking || serious || note, true, label)
            assert.equal(blocking && serious, false, label)
            assert.equal(blocking && note, false, label)
            const expectOverlap =
              f.introduced === false &&
              (f.severity === 'P0' || f.severity === 'P1') &&
              category === 'style'
            assert.equal(serious && note, expectOverlap, label)
            const wantNote =
              expectedReviewNote[f.severity][f.introduced ? 'introduced' : 'preexisting'][
                category === 'style' ? 'style' : 'normal'
              ]
            assert.equal(note, wantNote, label)
          }
})

test('SECOND_MODEL_AGENTS is re-exported from second-model-order', () => {
  assert.equal(reviewVerdict.SECOND_MODEL_AGENTS, SECOND_MODEL_AGENTS)
})

test('secondModel.skipped validates cleanly and renders skip reason alongside ran agent', () => {
  const skipReason = 'codex-review: not_installed: codex is not installed'
  const joined = `skipped codex (${skipReason})`
  const secondModel = {
    ran: true,
    agent: 'antigravity',
    skipped: [{ agent: 'codex', reason: skipReason }],
    reason: joined,
  }
  const checked = reviewVerdict.validateVerdict(verdict([], { secondModel }))
  assert.equal(checked.ok, true)
  assert.deepEqual(checked.warnings, [])

  const result = verdictStatus(verdict([], { secondModel }))
  const report = reviewVerdict.renderReport(result)
  assert.ok(report.includes(`Second model: ran (antigravity); ${joined}.`), report)
  const pr = sections(reviewVerdict.renderPrSection(result))
  assert.deepEqual(pr.get('cross-model review').filter(Boolean), [`ran (antigravity); ${joined}`])

  const noReason = verdictStatus(
    verdict([], { secondModel: { ran: true, agent: 'antigravity', skipped: [], reason: '' } }),
  )
  assert.ok(reviewVerdict.renderReport(noReason).includes('Second model: ran (antigravity).'))
  assert.deepEqual(
    sections(reviewVerdict.renderPrSection(noReason)).get('cross-model review').filter(Boolean),
    ['ran (antigravity)'],
  )

  const merged = reviewVerdict.mergeVerdicts([
    verdictStatus(verdict([], { secondModel: { ran: false, reason: 'codex not installed' } })),
    result,
  ])
  assert.deepEqual(merged.secondModel, secondModel)
})

test('malformed secondModel.skipped entries warn without invalidating the verdict', () => {
  const cases = [
    ['non-array string', 'codex', /secondModel\.skipped/],
    ['non-array object', { agent: 'codex', reason: 'not_installed' }, /secondModel\.skipped/],
    ['non-array null', null, /secondModel\.skipped/],
    ['non-object entry', ['codex'], /secondModel\.skipped\[0\]/],
    ['null entry', [null], /secondModel\.skipped\[0\]/],
    [
      'unknown agent',
      [{ agent: 'bogus', reason: 'not_installed' }],
      /secondModel\.skipped\[0\]\.agent/,
    ],
    ['missing agent', [{ reason: 'not_installed' }], /secondModel\.skipped\[0\]\.agent/],
    ['empty reason', [{ agent: 'codex', reason: '' }], /secondModel\.skipped\[0\]\.reason/],
    ['whitespace reason', [{ agent: 'codex', reason: '   ' }], /secondModel\.skipped\[0\]\.reason/],
    ['missing reason', [{ agent: 'codex' }], /secondModel\.skipped\[0\]\.reason/],
  ]
  for (const [label, skipped, pattern] of cases) {
    const checked = reviewVerdict.validateVerdict(
      verdict([], {
        secondModel: {
          ran: true,
          agent: 'antigravity',
          skipped,
        },
      }),
    )
    assert.equal(checked.ok, true, label)
    assert.ok(
      checked.warnings.some((w) => pattern.test(w)),
      `${label}: expected warning matching ${pattern}, got ${JSON.stringify(checked.warnings)}`,
    )
  }
})
