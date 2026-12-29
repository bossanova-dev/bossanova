import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { mergeRules, policyCodes } from './verify-merge-policy.mjs'
import { levelConfidence, levelFacts } from './verify-level.mjs'
import { readReverts } from './verify-merge-scope.mjs'
import { editConfig, ruleReport, suggest } from './verify-merge-rules.mjs'

const DOCS = { name: 'Docs changes', level: 'high', paths: ['docs/**'], since: '2026-12-02' }

function repository(t) {
  const dir = mkdtempSync(join(tmpdir(), 'merge-rules-'))
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 }))
  const git = (...args) =>
    execFileSync('git', ['-c', 'user.name=T', '-c', 'user.email=t@acme.dev', ...args], {
      cwd: dir,
      encoding: 'utf8',
    }).trim()
  git('init', '-q', '-b', 'main')
  git('config', 'commit.gpgsign', 'false')
  const commit = (message, ...paths) => {
    for (const path of paths) {
      mkdirSync(dirname(join(dir, path)), { recursive: true })
      writeFileSync(join(dir, path), message)
    }
    git('add', '.')
    git('commit', '-qm', message)
    return git('rev-parse', 'HEAD')
  }
  return { dir, git, commit }
}

test('a rule with paths merges only a head that stays under them, until one is reverted @sessions.AC562405', (t) => {
  const { dir, git, commit } = repository(t)
  commit('Start (#1)', 'src/a.go', 'docs/a.md')
  commit('Revert "Faster search (#2)" (#3)', 'src/a.go')
  const codes = (paths, reverts, range = { kind: 'full' }) => {
    const gate = { changedPaths: paths, areas: [], judgeAreas: [], range, reverts }
    return policyCodes(levelConfidence(gate), levelFacts(gate), {}, { auto: [DOCS] })
  }
  const read = () => readReverts({ sha: git('rev-parse', 'HEAD'), since: '2020-01-01', cwd: dir })
  assert.deepEqual(codes(['docs/a.md'], read()), [])
  assert.deepEqual(codes(['docs/a.md', 'src/a.go'], read()), ['human-merge'])
  assert.deepEqual(codes(['docs/a.md'], read(), { kind: 'delta' }), ['human-merge'])
  assert.deepEqual(codes(['docs/a.md'], null), ['human-merge'], 'a history it cannot read')

  commit('Revert "New guide (#1251)" (#1252)', 'docs/a.md')
  assert.equal(read()[0].reverted, 1251)
  assert.deepEqual(codes(['docs/a.md'], read()), ['human-merge'])
  const { paused } = ruleReport(DOCS, [], read())
  assert.equal(paused.reverted, 1251)
  assert.equal(ruleReport({ ...DOCS, since: '2999-01-01' }, [], read()).paused, null)
})

test('a name or a day alone is no rule', () => {
  assert.deepEqual(mergeRules({ auto: [{ name: 'All' }, { paths: ['docs/**'] }, DOCS] }), [DOCS])
})

const pull = (number, change = {}) => ({
  number,
  title: `Guide ${number}`,
  url: `https://github.com/acme/storefront/pull/${number}`,
  head: 'a'.repeat(40),
  isMerged: true,
  at: new Date(Date.UTC(2026, 11, 1) + number * 3_600_000).toISOString(),
  files: [`docs/guides/${number}.md`],
  status: 'needs human: human-merge',
  committedAt: '2026-12-01T00:00:00Z',
  changesRequested: 0,
  ...change,
})
const newest = (...changes) => [
  ...changes.map((change, i) => pull(100 - i, change)),
  ...Array.from({ length: 24 }, (_, i) => pull(50 - i)),
]
const facts = {
  rules: [],
  reverts: [],
  alwaysReview: [],
  dismissed: [],
  replies: new Map([[49, '2026-12-01T01:00:00Z']]),
  readHigh: (pulls) => new Set(pulls.map(({ number }) => number)),
}

test('twenty merges in a row suggest a rule for their folder @sessions.AC562401', () => {
  const found = suggest(newest({ status: 'verified (approved)' }), facts)
  assert.deepEqual(found.rule, {
    name: 'Changes in docs/guides',
    level: 'high',
    paths: ['docs/guides/**'],
  })
  assert.equal(found.pulls.length, 20)
  const wide = newest().map((one, i) => ({ ...one, files: [`docs/${i % 5}/a.md`] }))
  assert.equal(suggest(wide, facts).name, 'Docs changes')
})

test('anything but a merge as it was breaks the row, and some folders are never suggested @sessions.AC562402', () => {
  for (const change of [
    { isMerged: false },
    { changesRequested: 1 },
    { status: 'needs human: human-merge,always-human-path' },
    { status: '' },
  ])
    assert.equal(suggest(newest(change), facts), null, JSON.stringify(change))
  assert.equal(
    suggest(newest(), { ...facts, replies: new Map([[48, '2026-11-30T23:00:00Z']]) }),
    null,
  )
  assert.equal(suggest(newest(), { ...facts, reverts: [{ reverted: 48 }] }), null)
  assert.equal(suggest(newest(), { ...facts, alwaysReview: ['docs/**'] }), null)
  assert.equal(suggest(newest(), { ...facts, rules: [{ level: 'high' }] }), null)
  assert.equal(suggest(newest(), { ...facts, rules: [DOCS] }), null)
  assert.equal(
    suggest(newest({ status: 'verified (approved)' }), { ...facts, readHigh: () => new Set() }),
    null,
  )
  const dismissed = ['docs/guides/**', 'docs/**']
  assert.equal(suggest(newest(), { ...facts, dismissed }), null)
  // Verify's own merges are no evidence, and break nothing.
  assert.equal(suggest(newest({ status: 'verified', isMerged: true }), facts).pulls[0].number, 50)
})

test('a rule counts what verify merged under it since its day', () => {
  const pulls = [
    pull(60, { status: 'verified' }),
    pull(59, { status: 'verified', files: ['src/a.go'] }),
    pull(58),
  ]
  assert.equal(ruleReport(DOCS, pulls, []).merged, 1)
})

test('an edit changes one thing and keeps the rest of the file @sessions.AC562404', () => {
  const file = '{\n    "tracker": "linear"\n}\n'
  const added = editConfig(file, { add: DOCS })
  assert.match(added, /^\{\n {4}"tracker": "linear",\n {4}"verifyDefaults"/)
  const auto = (text) => JSON.parse(text).verifyDefaults.merge.auto
  assert.deepEqual(auto(added), [DOCS])
  assert.deepEqual(auto(editConfig(added, { resume: DOCS, since: '2026-12-29' })), [
    { ...DOCS, since: '2026-12-29' },
  ])
  assert.deepEqual(auto(editConfig(added, { remove: DOCS })), [])
  assert.throws(() => editConfig(file, { remove: DOCS }), /no such rule/)
  assert.throws(() => editConfig(file, { add: { name: 'x' } }), /must name a level or an area/)

  const review = (text) => JSON.parse(text).verifyDefaults.alwaysReview
  const asked = editConfig(added, { alwaysReview: ['billing/**', 'migrations/**'] })
  assert.deepEqual(review(asked), { 'Always ask': ['billing/**', 'migrations/**'] })
  assert.deepEqual(review(editConfig(asked, { alwaysReview: ['billing/**'] })), {
    'Always ask': ['billing/**'],
  })
  assert.equal(review(editConfig(asked, { alwaysReview: [] })), undefined)
})
