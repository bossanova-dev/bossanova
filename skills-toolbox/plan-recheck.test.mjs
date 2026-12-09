import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { recheckPlan } from './plan-recheck.mjs'
import { DEFAULT_CONFIG } from './skill-config.mjs'

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'plan-recheck-'))
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 }))
  execFileSync('git', ['init', '-q', root])
  writeFileSync(
    join(root, 'old.mjs'),
    'export const currentSymbol = 1\n' + '\n'.repeat(12) + 'export const movedSymbol = 2\n',
  )
  writeFileSync(join(root, 'new.mjs'), 'export const relocatedSymbol = 3\n')
  mkdirSync(join(root, 'docs'))
  writeFileSync(join(root, 'docs', 'guide.md'), '# Guide\n')
  execFileSync('git', ['add', '.'], { cwd: root })
  return { root, check: (text) => recheckPlan(DEFAULT_CONFIG, text, { root }) }
}

test('classifies non-prerequisite paths without reporting drift', (t) => {
  const { check } = fixture(t)
  const cases = [
    ['`docs/**/*.md`', 'pattern', { matches: 1 }],
    ['`docs/g?ide.md`', 'pattern', { matches: 1 }],
    ['`docs/missing*.md`', 'pattern', { matches: 0 }],
    ['`skills-toolbox/plan-{a,b}.mjs`', 'pattern', { matches: null }],
    ['`docs/[a-z].md`', 'pattern', { matches: null }],
    ['`~/.claude/skills/boss-build/SKILL.md`', 'outside-repo', { reason: 'home-relative' }],
    ['`$HOME/notes/today.md`', 'outside-repo', { reason: 'variable' }],
    ['`${BOSS_PLAN_TOOLBOX}/plan-recheck.mjs`', 'outside-repo', { reason: 'variable' }],
    ['`/tmp/plan.md`', 'outside-repo', { reason: 'absolute' }],
    ['`https://example.com/fixture.json`', 'url', {}],
    ['New file `scripts/x/new-helper.mjs`', 'planned', {}],
    ['`lib/y/added.mjs` (new)', 'planned', {}],
    ['`scripts/x/new-helper.mjs` mentioned again', 'planned', {}],
  ]
  const result = check(cases.map(([line]) => line).join('\n'))
  assert.equal(result.verdict, 'current')
  assert.equal(result.items.length, cases.length)
  cases.forEach(([, kind, details], index) => {
    assert.equal(result.items[index].source, 'path')
    assert.equal(result.items[index].kind, kind, cases[index][0])
    for (const [key, value] of Object.entries(details))
      assert.equal(result.items[index][key], value, cases[index][0])
  })
  const missing = check(cases.map(([line]) => line).join('\n') + '\n`missing/prereq.mjs`')
  assert.equal(missing.items.at(-1).kind, 'absent')
  assert.equal(missing.verdict, 'drifted')
})

test('only adjacent explicit markers declare planned paths across mentions', (t) => {
  const { check } = fixture(t)
  for (const prefix of [
    'new',
    'a new',
    'new file',
    'new module',
    'new test',
    'create',
    'creates',
    'add',
    'adds',
  ]) {
    const result = check('`nested/added.mjs`\n' + prefix.toUpperCase() + ' `./nested/added.mjs`')
    assert.equal(result.verdict, 'current', prefix)
    assert.ok(
      result.items.every((item) => item.kind === 'planned'),
      prefix,
    )
  }
  for (const suffix of ['(new, pure)', ': new module', ': a new helper', '— new test', '- new'])
    assert.equal(check('`nested/added.mjs` ' + suffix).items[0].kind, 'planned', suffix)
  for (const text of [
    'New behavior in `nested/prereq.mjs`',
    'renew `nested/prereq.mjs`',
    '`nested/prereq.mjs`\n## Original notes\nNew file `nested/prereq.mjs`',
    '`nested/prereq.mjs`\n```\nNew file `nested/prereq.mjs`\n```',
  ]) {
    assert.equal(check(text).items[0].kind, 'absent', text)
    assert.equal(check(text).verdict, 'drifted', text)
  }
})

test('glob counts remain unevaluated when tracked files cannot be read', (t) => {
  const { root, check } = fixture(t)
  rmSync(join(root, '.git'), { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  const result = check('`docs/**/*.md`')
  assert.equal(result.verdict, 'current')
  assert.equal(result.items[0].kind, 'pattern')
  assert.equal(result.items[0].matches, null)
})

test('resolves anchored and unanchored coordinates, relocation, missing paths and fences', (t) => {
  const { check } = fixture(t)
  const plan = [
    '`old.mjs:1` `currentSymbol`',
    '`old.mjs:1` `movedSymbol`',
    '`old.mjs:1` `relocatedSymbol`',
    '`old.mjs:1` `vanishedSymbol`',
    '`gone.mjs:2` `relocatedSymbol`',
    '`old.mjs:2`',
    '`old.mjs:99`',
    '`../outside.mjs:1`',
    '`nested/new.mjs`',
    '```',
    '`ignored.mjs:4`',
    '```',
    '## Original notes',
    '`history.mjs:1`',
  ].join('\n')
  const result = check(plan)
  assert.deepEqual(
    result.items.filter((i) => i.source === 'citation').map((i) => i.kind),
    [
      'current',
      'moved',
      'relocated',
      'anchor-missing',
      'path-missing',
      'current',
      'short-file',
      'path-missing',
    ],
  )
  assert.equal(result.items.find((i) => i.file === 'old.mjs' && i.line === 2).unanchored, true)
  assert.deepEqual(result.items.find((i) => i.kind === 'moved').locations, [
    { file: 'old.mjs', line: 14 },
  ])
  const movedOnly = check('`old.mjs:1` `movedSymbol`')
  assert.equal(movedOnly.verdict, 'current')
  assert.equal(movedOnly.items[0].kind, 'moved')
  assert.deepEqual(movedOnly.items[0].locations, [{ file: 'old.mjs', line: 14 }])
  assert.equal(result.items.find((i) => i.file === '../outside.mjs').reason, 'escapes-root')
  assert.equal(check('`nested/new.mjs`').verdict, 'drifted')
  assert.equal(check('`./old.mjs`').items[0].kind, 'present')
})

test('exact citations use only their adjacent anchors, including wrapped code spans', (t) => {
  const { root, check } = fixture(t)
  writeFileSync(join(root, 'release.sh'), 'printf "%s" "${NAME:-}"\n')
  const cases = [
    ['- `old.mjs:1` (`"ready"`), plus `new.mjs:1` (`relocatedSymbol`).', [[], ['relocatedSymbol']]],
    [
      '- `${NAME:-}` at `release.sh:1`, plus `new.mjs:1` (`relocatedSymbol`).',
      [[], ['relocatedSymbol']],
    ],
    [
      '- `old.mjs:1` (`call(\n  argument)`) and `new.mjs:1` (`relocatedSymbol`).',
      [[], ['relocatedSymbol']],
    ],
    [
      '- `old.mjs:1` `currentSymbol\n  ` and `new.mjs:1` `relocatedSymbol`.',
      [['currentSymbol'], ['relocatedSymbol']],
    ],
    ['- `old.mjs:1` (`currentSymbol`, `relocatedSymbol`).', [['currentSymbol']]],
    [
      '- `currentSymbol` at `old.mjs:1`, plus `new.mjs:1` is `relocatedSymbol()`.',
      [['currentSymbol'], ['relocatedSymbol']],
    ],
  ]
  for (const [text, anchors] of cases) {
    const items = check(text).items.filter((item) => item.source === 'citation')
    assert.deepEqual(
      items.map((item) => item.kind),
      anchors.map(() => 'current'),
      text,
    )
    assert.deepEqual(
      items.map((item) => item.anchors),
      anchors,
      text,
    )
    assert.ok(items.every((item) => item.text === text))
  }
  assert.deepEqual(check('`Manager.Start:12` beside `currentSymbol`').items, [])
})

test('rechecks searches and counts without executing shell syntax', (t) => {
  const { root, check } = fixture(t)
  const result = check(
    `## Premises\n- [ ] Exists — check: \`grep -F currentSymbol old.mjs\`\n- [ ] Missing — check: \`rg -F absent old.mjs\`\n- [ ] Negated — check: \`! git grep -F currentSymbol\`\n- [ ] Has 9 lines — check: \`wc -l old.mjs\`\n- [ ] Has 999 bytes — check: \`wc -c old.mjs\`\n- [ ] Has 5 matches — check: \`grep -c -F currentSymbol old.mjs\`\n- [ ] Unsafe — check: \`grep -F x old.mjs; touch PWNED\`\n- [ ] Regex — check: \`grep -E x old.mjs\`\n- [ ] Inverted — check: \`grep -v -F currentSymbol old.mjs\``,
  )
  assert.deepEqual(
    result.items.filter((i) => i.source === 'premise').map((i) => i.kind),
    [
      'confirmed',
      'refuted',
      'refuted',
      'count-drift',
      'count-drift',
      'count-drift',
      'not-evaluated',
      'not-evaluated',
      'not-evaluated',
    ],
  )
  assert.equal(result.verdict, 'stale')
  assert.equal(existsSync(join(root, 'PWNED')), false)
})

test('CLI JSON and exit contracts, including help and unreadable inputs', (t) => {
  const { root } = fixture(t)
  const cli = new URL('./plan-recheck.mjs', import.meta.url)
  const run = (args) => spawnSync(process.execPath, [cli.pathname, ...args], { encoding: 'utf8' })
  for (const [text, expected] of [
    ['`old.mjs:1` `currentSymbol`', 0],
    ['`old.mjs:1` `movedSymbol`', 0],
    ['`old.mjs:1` `relocatedSymbol`', 1],
  ]) {
    writeFileSync(join(root, 'plan.md'), text)
    const result = run([join(root, 'plan.md'), '--root', root])
    assert.equal(result.status, expected, result.stderr)
    assert.ok(JSON.parse(result.stdout).checked > 0)
  }
  assert.equal(run(['--help']).status, 0)
  for (const args of [[], ['missing-plan'], ['--bad']]) {
    const result = run(args)
    assert.equal(result.status, 2)
    assert.equal(JSON.parse(result.stdout).verdict, 'unknown')
  }
})

test('confirms measurements and marks unsupported or ambiguous measurements manual', (t) => {
  const { root, check } = fixture(t)
  writeFileSync(join(root, 'bytes.bin'), Buffer.from([255, 0, 10]))
  const result = check(
    '## Premises\n- [ ] Has 3 bytes — check: `wc -c bytes.bin`\n- [ ] Has 14 lines — check: `wc -l < old.mjs`\n- [ ] Has 1 match — check: `rg -c -F currentSymbol old.mjs`\n- [ ] Has between 1 and 5 matches — check: `grep -c -F currentSymbol old.mjs`\n- [ ] Host state — check: `boss cron ls`\n- [ ] Exclude — check: `grep -L -F currentSymbol old.mjs`',
  )
  assert.deepEqual(
    result.items.filter((i) => i.source === 'premise').map((i) => i.kind),
    ['confirmed', 'confirmed', 'confirmed', 'not-evaluated', 'not-evaluated', 'not-evaluated'],
  )
  assert.equal(result.verdict, 'drifted')
})

test('evaluates size and budget claims without guessing other two-number counts', (t) => {
  const { root, check } = fixture(t)
  writeFileSync(join(root, 'budget.txt'), 'one\ntwo\n')
  const cases = [
    ['Has 2 lines against a 5-line budget', '-l', 'confirmed', 5, 3],
    ['Has 2 lines with a budget of 5', '-l', 'confirmed', 5, 3],
    ['Has 1 line against a 5-line cap', '-l', 'count-drift', 5, 3],
    ['Has 2 lines with a limit of 1', '-l', 'confirmed', 1, -1],
    ['Has 8 bytes against a 10-byte limit', '-c', 'confirmed', 10, 2],
    ['Has 8 bytes with a cap of 10', '-c', 'confirmed', 10, 2],
    ['Has between 2 and 5 lines', '-l', 'not-evaluated'],
    ['Has 2 lines against 5 estimates', '-l', 'not-evaluated'],
    ['Has 2 lines against a 5-line budget and a 6-line cap', '-l', 'not-evaluated'],
  ]
  for (const [claim, mode, kind, budget, headroom] of cases) {
    const result = check(`## Premises\n- [ ] ${claim} — check: \`wc ${mode} budget.txt\``)
    const item = result.items.find((entry) => entry.source === 'premise')
    assert.equal(item.kind, kind, claim)
    assert.equal(item.budget, budget, claim)
    assert.equal(item.headroom, headroom, claim)
  }
  const plan = '## Premises\n- [ ] Has 1 line against a 5-line budget — check: `wc -l budget.txt`'
  assert.equal(check(plan).verdict, 'stale')
})

test('missing premise paths are stale and non-git relocation remains unknown', (t) => {
  const { root, check } = fixture(t)
  assert.equal(check('## Premises\n- [ ] `missing.mjs:1` `missingSymbol`').verdict, 'stale')
  rmSync(join(root, '.git'), { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  const result = check('`old.mjs:1` `missingSymbol`')
  assert.equal(result.items[0].kind, 'unknown')
  assert.equal(recheckPlan(DEFAULT_CONFIG, '', { root: join(root, 'missing') }).verdict, 'unknown')
})

test('shell expansions remain manual even inside double quotes', (t) => {
  const { check } = fixture(t)
  const result = check('## Premises\n- [ ] Expansion — check: `grep -F "$NEEDLE" old.mjs`')
  assert.equal(result.items.find((i) => i.source === 'premise').kind, 'not-evaluated')
})

test('evaluates a count premise followed by trailing prose', (t) => {
  const { check } = fixture(t)
  const result = check(
    "## Premises\n- [ ] Has 1 match — check: `grep -c -F currentSymbol old.mjs` (it's counted)",
  )
  assert.equal(result.items.find((item) => item.source === 'premise').kind, 'confirmed')
  assert.equal(result.verdict, 'current')
})

test('scopes evaluation to the declared target repository when given an issue description', (t) => {
  const { root } = fixture(t)
  const localPlan = '`old.mjs:1` `currentSymbol`\n`old.mjs:1` `movedSymbol`\n`docs/**/*.md`'
  const undeclared = recheckPlan(DEFAULT_CONFIG, localPlan, { root })
  const sameRepo = recheckPlan(DEFAULT_CONFIG, localPlan, {
    root,
    description: '## Planning\n- Target repo: acme/local\n',
    readOrigin: () => 'https://github.com/ACME/local.git',
  })
  assert.deepEqual(sameRepo, undeclared)

  const undeclaredNoOrigin = recheckPlan(DEFAULT_CONFIG, localPlan, {
    root,
    description: '## Planning\n- Contract: v1\n',
    readOrigin: () => null,
  })
  assert.deepEqual(undeclaredNoOrigin, undeclared)

  const foreignPlan =
    '## Premises\n- [ ] `foreign/missing.mjs:1` `missingSymbol`\n`foreign/absent.mjs`'
  const mismatch = recheckPlan(DEFAULT_CONFIG, foreignPlan, {
    root,
    description: '## Planning\n- Target repo: acme/foreign\n',
    readOrigin: () => 'git@github.com:ACME/local.git',
  })
  assert.deepEqual(mismatch, {
    verdict: 'unknown',
    reason: 'target-repo-mismatch',
    targetRepo: 'acme/foreign',
    rootRepo: 'acme/local',
    root,
    checked: 0,
    items: [],
  })

  const matchedForeign = recheckPlan(DEFAULT_CONFIG, foreignPlan, {
    root,
    description: '## Planning\n- Target repo: acme/foreign\n',
    readOrigin: () => 'https://github.com/ACME/foreign.git',
  })
  assert.equal(matchedForeign.verdict, 'stale')
  assert.equal(matchedForeign.items.find((item) => item.source === 'citation').kind, 'path-missing')
  assert.equal(matchedForeign.items.find((item) => item.source === 'path').kind, 'absent')
})

test('returns unknown for conflicting, invalid or unverifiable target declarations', (t) => {
  const { root } = fixture(t)
  const plan = '`old.mjs:1` `currentSymbol`'
  const conflicting = recheckPlan(DEFAULT_CONFIG, plan, {
    root,
    description: '## Planning\n- Target repo: acme/one\n- Target repo: acme/two\n',
    readOrigin: () => 'acme/one',
  })
  assert.deepEqual(conflicting, {
    verdict: 'unknown',
    reason: 'Target repo declarations name different repositories',
    root,
    checked: 0,
    items: [],
  })

  const invalid = recheckPlan(DEFAULT_CONFIG, plan, {
    root,
    description: '## Planning\n- Target repo: not-a-repo\n',
    readOrigin: () => 'acme/one',
  })
  assert.deepEqual(invalid, {
    verdict: 'unknown',
    reason: 'Target repo declaration is not a repository identity',
    root,
    checked: 0,
    items: [],
  })

  const unreadableOrigin = recheckPlan(DEFAULT_CONFIG, plan, {
    root,
    description: '## Planning\n- Target repo: acme/foreign\n',
    readOrigin: () => null,
  })
  assert.deepEqual(unreadableOrigin, {
    verdict: 'unknown',
    reason: 'origin-unreadable',
    targetRepo: 'acme/foreign',
    root,
    checked: 0,
    items: [],
  })
})

test('CLI --issue-json checks target repo identity and rejects malformed issue files', (t) => {
  const { root } = fixture(t)
  execFileSync('git', ['-C', root, 'remote', 'add', 'origin', 'https://github.com/acme/local.git'])
  const cli = new URL('./plan-recheck.mjs', import.meta.url)
  const run = (args) => spawnSync(process.execPath, [cli.pathname, ...args], { encoding: 'utf8' })

  const help = run(['--help'])
  assert.equal(help.status, 0)
  assert.match(help.stdout, /plan-recheck\.mjs <plan> \[--root <dir>\] \[--issue-json <file>\]/)

  const planPath = join(root, 'plan.md')
  writeFileSync(planPath, '`foreign/missing.mjs:1` `missingSymbol`\n')

  const foreignIssuePath = join(root, 'foreign-issue.json')
  writeFileSync(
    foreignIssuePath,
    JSON.stringify({ description: '## Planning\n- Target repo: acme/foreign\n' }),
  )
  const mismatch = run([planPath, '--root', root, '--issue-json', foreignIssuePath])
  assert.equal(mismatch.status, 2, mismatch.stderr)
  const mismatchBody = JSON.parse(mismatch.stdout)
  assert.equal(mismatchBody.verdict, 'unknown')
  assert.equal(mismatchBody.reason, 'target-repo-mismatch')
  assert.equal(mismatchBody.targetRepo, 'acme/foreign')
  assert.equal(mismatchBody.rootRepo, 'acme/local')
  assert.equal(mismatchBody.checked, 0)
  assert.deepEqual(mismatchBody.items, [])

  const localPlanPath = join(root, 'local-plan.md')
  writeFileSync(localPlanPath, '`old.mjs:1` `currentSymbol`\n')
  const localIssuePath = join(root, 'local-issue.json')
  writeFileSync(
    localIssuePath,
    JSON.stringify({ description: '## Planning\n- Target repo: acme/local\n' }),
  )
  const matched = run([localPlanPath, '--root', root, '--issue-json', localIssuePath])
  assert.equal(matched.status, 0, matched.stderr)
  assert.equal(JSON.parse(matched.stdout).verdict, 'current')

  for (const [name, content] of [
    ['broken.json', '{not valid json'],
    ['array.json', '[]'],
    ['null.json', 'null'],
    ['string.json', '"hello"'],
    ['bad-desc.json', JSON.stringify({ description: 42 })],
  ]) {
    const issuePath = join(root, name)
    writeFileSync(issuePath, content)
    const bad = run([localPlanPath, '--root', root, '--issue-json', issuePath])
    assert.equal(bad.status, 2, name)
    const body = JSON.parse(bad.stdout)
    assert.equal(body.verdict, 'unknown', name)
    assert.equal(typeof body.error, 'string', name)
    assert.ok(body.error.length > 0, name)
  }

  const missingIssue = run([
    localPlanPath,
    '--root',
    root,
    '--issue-json',
    join(root, 'no-such-issue.json'),
  ])
  assert.equal(missingIssue.status, 2)
  assert.equal(JSON.parse(missingIssue.stdout).verdict, 'unknown')
  assert.ok(JSON.parse(missingIssue.stdout).error)
})

test('normalizes leading key= and --flag= prefixes on path spans', (t) => {
  const { check } = fixture(t)
  const present = check('`target=docs/guide.md`\n`--out=docs/guide.md`')
  assert.equal(present.verdict, 'current')
  assert.deepEqual(
    present.items.map(({ source, file, kind }) => ({ source, file, kind })),
    [
      { source: 'path', file: 'docs/guide.md', kind: 'present' },
      { source: 'path', file: 'docs/guide.md', kind: 'present' },
    ],
  )

  const absent = check('`target=missing/x.mjs`')
  assert.equal(absent.verdict, 'drifted')
  assert.equal(absent.items.length, 1)
  assert.equal(absent.items[0].file, 'missing/x.mjs')
  assert.equal(absent.items[0].kind, 'absent')

  const planned = check(
    'New file `target=nested/created.mjs`\n`nested/created.mjs`\nNew file `nested/out.mjs`\n`--out=nested/out.mjs`',
  )
  assert.equal(planned.verdict, 'current')
  assert.deepEqual(
    planned.items.map(({ file, kind }) => ({ file, kind })),
    [
      { file: 'nested/created.mjs', kind: 'planned' },
      { file: 'nested/created.mjs', kind: 'planned' },
      { file: 'nested/out.mjs', kind: 'planned' },
      { file: 'nested/out.mjs', kind: 'planned' },
    ],
  )

  const classified = check(
    '`--out=docs/**/*.md`\n`url=https://example.com/fixture.json`\n`target=bare.md`',
  )
  assert.equal(classified.verdict, 'current')
  assert.deepEqual(
    classified.items.map(({ file, kind, matches }) => ({ file, kind, matches })),
    [
      { file: 'docs/**/*.md', kind: 'pattern', matches: 1 },
      { file: 'https://example.com/fixture.json', kind: 'url', matches: undefined },
    ],
  )
})

function shorthandFixture(t) {
  const { root, check } = fixture(t)
  const files = {
    'services/api/entity/claim.go':
      'func ClaimSymbol() {}\n' + '\n'.repeat(12) + 'func MovedClaimSymbol() {}\n',
    'services/api/internal/storage/outgoing_message.go': 'package storage\n',
    'services/dbt/ci/scratch_db.py': 'def scratch(): pass\n',
    'services/mcp/scripts/gen.mjs': 'export const gen = 1\n',
    'services/a/util.go': 'package a\nfunc UtilA() {}\n',
    'services/a/other.go': 'package a\nfunc OtherA() {}\n',
    'services/b/util.go': 'package b\nfunc UtilB() {}\n',
    'services/b/other.go': 'package b\nfunc OtherB() {}\n',
    'skills-toolbox/sub/helper.mjs': 'export const helper = "toolbox"\n',
    'skills-toolbox/sibling.mjs': 'export const sibling = 1\n',
    'vendor/sub/helper.mjs': 'export const helper = "vendor"\n',
    'a/copy/same.mjs': 'export const same = 1\n',
    'longer/copy/same.mjs': 'export const same = 1\n',
    'aa/tie/same.mjs': 'export const tie = 1\n',
    'bb/tie/same.mjs': 'export const tie = 1\n',
    'dir1/copy/differ.mjs': 'export const v = 1\n',
    'dir2/copy/differ.mjs': 'export const v = 2\n',
    'dir1/sub/dup.go': 'package d1\n',
    'dir2/sub/dup.go': 'package d2\n',
  }
  for (const [rel, body] of Object.entries(files)) {
    const full = join(root, rel)
    mkdirSync(join(full, '..'), { recursive: true })
    writeFileSync(full, body)
  }
  execFileSync('git', ['add', '.'], { cwd: root })
  return { root, check }
}

test('resolves shorthand repo-path spans by suffix, plan-path, plan-prefix and ambiguity', (t) => {
  const { check } = shorthandFixture(t)
  const suffixCases = [
    ['`entity/claim.go`', 'services/api/entity/claim.go'],
    ['`ci/scratch_db.py`', 'services/dbt/ci/scratch_db.py'],
    ['`scripts/gen.mjs`', 'services/mcp/scripts/gen.mjs'],
    ['`internal/storage/outgoing_message.go`', 'services/api/internal/storage/outgoing_message.go'],
  ]
  for (const [span, expected] of suffixCases) {
    const result = check(span)
    assert.equal(result.verdict, 'current', span)
    assert.equal(result.items.length, 1, span)
    assert.equal(result.items[0].kind, 'present', span)
    assert.equal(result.items[0].resolvedAs, expected, span)
    assert.equal(result.items[0].resolution, 'suffix', span)
  }

  const planPath = check(
    '`services/api/internal/storage/outgoing_message.go`\n`storage/outgoing_message.go`',
  )
  assert.equal(planPath.verdict, 'current')
  assert.equal(planPath.items[1].kind, 'present')
  assert.equal(planPath.items[1].resolvedAs, 'services/api/internal/storage/outgoing_message.go')
  assert.equal(planPath.items[1].resolution, 'plan-path')

  const oneSegmentPrefix = check('`skills-toolbox/sibling.mjs`\n`sub/helper.mjs`')
  assert.equal(oneSegmentPrefix.verdict, 'current')
  assert.equal(oneSegmentPrefix.items[1].kind, 'present')
  assert.equal(oneSegmentPrefix.items[1].resolvedAs, 'skills-toolbox/sub/helper.mjs')
  assert.equal(oneSegmentPrefix.items[1].resolution, 'plan-prefix')

  const ambiguousSpan = check('`sub/dup.go`')
  assert.equal(ambiguousSpan.verdict, 'current')
  assert.equal(ambiguousSpan.items[0].kind, 'ambiguous')
  assert.deepEqual(ambiguousSpan.items[0].candidates, ['dir1/sub/dup.go', 'dir2/sub/dup.go'])

  const absent = check('`x/nothing.go`')
  assert.equal(absent.verdict, 'drifted')
  assert.equal(absent.items[0].kind, 'absent')
  assert.equal(absent.items[0].resolvedAs, undefined)

  const traversal = check('`a/../entity/claim.go`')
  assert.equal(traversal.verdict, 'drifted')
  assert.equal(traversal.items[0].kind, 'absent')
  assert.equal(traversal.items[0].resolvedAs, undefined)
})

test('resolves shorthand citations, identical copies, prefix disambiguation and rejects ambiguity or escapes', (t) => {
  const { check } = shorthandFixture(t)

  const anchored = check('`claim.go:1` `ClaimSymbol`')
  assert.equal(anchored.verdict, 'current')
  assert.equal(anchored.items[0].kind, 'current')
  assert.equal(anchored.items[0].resolvedAs, 'services/api/entity/claim.go')
  assert.equal(anchored.items[0].resolution, 'suffix')
  assert.deepEqual(anchored.items[0].locations, [{ file: 'services/api/entity/claim.go', line: 1 }])

  const unanchored = check('`claim.go:1`')
  assert.equal(unanchored.verdict, 'current')
  assert.equal(unanchored.items[0].kind, 'current')
  assert.equal(unanchored.items[0].unanchored, true)
  assert.equal(unanchored.items[0].resolvedAs, 'services/api/entity/claim.go')
  assert.equal(unanchored.items[0].resolution, 'suffix')
  assert.deepEqual(unanchored.items[0].locations, [
    { file: 'services/api/entity/claim.go', line: 1 },
  ])

  const shortFile = check('`claim.go:99`')
  assert.equal(shortFile.verdict, 'drifted')
  assert.equal(shortFile.items[0].kind, 'short-file')
  assert.equal(shortFile.items[0].resolvedAs, 'services/api/entity/claim.go')
  assert.deepEqual(shortFile.items[0].locations, [
    { file: 'services/api/entity/claim.go', line: 99 },
  ])

  const vanished = check('`claim.go:1` `vanishedSymbol`')
  assert.equal(vanished.verdict, 'drifted')
  assert.equal(vanished.items[0].kind, 'anchor-missing')
  assert.equal(vanished.items[0].resolvedAs, 'services/api/entity/claim.go')

  const ambiguous = check('`util.go:1`')
  assert.equal(ambiguous.verdict, 'drifted')
  assert.equal(ambiguous.items[0].kind, 'path-missing')
  assert.deepEqual(ambiguous.items[0].candidates, ['services/a/util.go', 'services/b/util.go'])

  const viaPlanPath = check('`services/a/util.go`\n`util.go:1`')
  assert.equal(viaPlanPath.verdict, 'current')
  const utilPlanItem = viaPlanPath.items.find((i) => i.source === 'citation')
  assert.equal(utilPlanItem.kind, 'current')
  assert.equal(utilPlanItem.resolvedAs, 'services/a/util.go')
  assert.equal(utilPlanItem.resolution, 'plan-path')
  assert.deepEqual(utilPlanItem.locations, [{ file: 'services/a/util.go', line: 1 }])

  const viaPlanPrefix = check('`services/a/other.go`\n`util.go:1`')
  assert.equal(viaPlanPrefix.verdict, 'current')
  const utilPrefixItem = viaPlanPrefix.items.find((i) => i.source === 'citation')
  assert.equal(utilPrefixItem.kind, 'current')
  assert.equal(utilPrefixItem.resolvedAs, 'services/a/util.go')
  assert.equal(utilPrefixItem.resolution, 'plan-prefix')
  assert.deepEqual(utilPrefixItem.locations, [{ file: 'services/a/util.go', line: 1 }])

  const bothPrefixes = check('`services/a/other.go`\n`services/b/other.go`\n`util.go:1`')
  assert.equal(bothPrefixes.verdict, 'drifted')
  const bothPrefixItem = bothPrefixes.items.find((i) => i.source === 'citation')
  assert.equal(bothPrefixItem.kind, 'path-missing')
  assert.deepEqual(bothPrefixItem.candidates, ['services/a/util.go', 'services/b/util.go'])

  const identical = check('`copy/same.mjs:1`')
  assert.equal(identical.verdict, 'current')
  assert.equal(identical.items[0].kind, 'current')
  assert.equal(identical.items[0].resolvedAs, 'a/copy/same.mjs')
  assert.equal(identical.items[0].resolution, 'identical-copies')
  assert.deepEqual(identical.items[0].locations, [{ file: 'a/copy/same.mjs', line: 1 }])

  const identicalTie = check('`tie/same.mjs:1`')
  assert.equal(identicalTie.verdict, 'current')
  assert.equal(identicalTie.items[0].kind, 'current')
  assert.equal(identicalTie.items[0].resolvedAs, 'aa/tie/same.mjs')
  assert.equal(identicalTie.items[0].resolution, 'identical-copies')

  const differing = check('`copy/differ.mjs:1`')
  assert.equal(differing.verdict, 'drifted')
  assert.equal(differing.items[0].kind, 'path-missing')
  assert.deepEqual(differing.items[0].candidates, ['dir1/copy/differ.mjs', 'dir2/copy/differ.mjs'])

  const escape = check('`../outside.mjs:1`')
  assert.equal(escape.verdict, 'drifted')
  assert.equal(escape.items[0].kind, 'path-missing')
  assert.equal(escape.items[0].reason, 'escapes-root')
  assert.equal(escape.items[0].resolvedAs, undefined)

  const badLine = check('`claim.go:0`')
  assert.equal(badLine.verdict, 'drifted')
  assert.equal(badLine.items[0].kind, 'path-missing')
  assert.equal(badLine.items[0].reason, 'bad-line')
  assert.equal(badLine.items[0].resolvedAs, undefined)

  const traversalCitation = check('`a/../claim.go:1`')
  assert.equal(traversalCitation.verdict, 'drifted')
  assert.equal(traversalCitation.items[0].kind, 'path-missing')
  assert.equal(traversalCitation.items[0].resolvedAs, undefined)

  const premiseShorthand = check('## Premises\n- [ ] `claim.go:1` `ClaimSymbol`')
  assert.equal(premiseShorthand.verdict, 'drifted')
  const premiseCitation = premiseShorthand.items.find((i) => i.source === 'citation')
  assert.equal(premiseCitation.inPremise, true)
  assert.equal(premiseCitation.kind, 'current')
  assert.equal(premiseCitation.resolvedAs, 'services/api/entity/claim.go')
  assert.equal(premiseShorthand.items.find((i) => i.source === 'premise').kind, 'not-evaluated')

  const movedShorthand = check('`claim.go:1` `MovedClaimSymbol`')
  assert.equal(movedShorthand.verdict, 'current')
  assert.equal(movedShorthand.items[0].kind, 'moved')
  assert.equal(movedShorthand.items[0].resolvedAs, 'services/api/entity/claim.go')
  assert.equal(movedShorthand.items[0].resolution, 'suffix')
  assert.deepEqual(movedShorthand.items[0].locations, [
    { file: 'services/api/entity/claim.go', line: 14 },
  ])
})

test('does not collapse identical copies when a candidate is unreadable and caps candidates at 5', (t) => {
  const { root, check } = shorthandFixture(t)
  rmSync(join(root, 'longer/copy/same.mjs'))
  const unreadableCopy = check('`copy/same.mjs:1`')
  assert.equal(unreadableCopy.verdict, 'drifted')
  assert.equal(unreadableCopy.items[0].kind, 'path-missing')
  assert.equal(unreadableCopy.items[0].resolvedAs, undefined)
  assert.deepEqual(unreadableCopy.items[0].candidates, ['a/copy/same.mjs', 'longer/copy/same.mjs'])

  for (let i = 1; i <= 6; i += 1) {
    const dir = join(root, `m${i}/many`)
    mkdirSync(dir, { recursive: true })
    writeFileSync(join(dir, 'dup.go'), `package m${i}\n`)
  }
  execFileSync('git', ['add', '.'], { cwd: root })

  const manySpan = check('`many/dup.go`')
  assert.equal(manySpan.verdict, 'current')
  assert.equal(manySpan.items[0].kind, 'ambiguous')
  assert.equal(manySpan.items[0].candidates.length, 5)

  const manyCitation = check('`many/dup.go:1`')
  assert.equal(manyCitation.verdict, 'drifted')
  assert.equal(manyCitation.items[0].kind, 'path-missing')
  assert.equal(manyCitation.items[0].candidates.length, 5)
})

test('detects planned paths from colon, parenthetical and bold markers with plannedBy marker', (t) => {
  const { check } = fixture(t)
  const cases = [
    'Create: `nested/a.mjs`',
    'New: `nested/new-colon.mjs`',
    'Add: `nested/add-colon.mjs`',
    'create: `nested/lower.mjs`',
    '- **Create:** `nested/bold-create.mjs`',
    '- **New**: `nested/bold-new.mjs`',
    'Write `nested/b.mjs` (create)',
    'Write `nested/created.mjs` (created)',
    'Write `nested/new-file.mjs` (new file)',
    'Write `nested/added.mjs` (added)',
    'Write `nested/upper.mjs` (CREATED)',
    'New file `nested/existing-marker.mjs`',
  ]
  for (const line of cases) {
    const result = check(line)
    assert.equal(result.verdict, 'current', line)
    assert.equal(result.items.length, 1, line)
    assert.equal(result.items[0].kind, 'planned', line)
    assert.equal(result.items[0].plannedBy, 'marker', line)
  }

  for (const negative of [
    'Read `nested/prereq.mjs` (added in #123)',
    'renew: `nested/prereq.mjs`',
    'Create a helper in `nested/prereq.mjs`',
  ]) {
    const result = check(negative)
    assert.equal(result.verdict, 'drifted', negative)
    assert.equal(result.items[0].kind, 'absent', negative)
    assert.equal(result.items[0].plannedBy, undefined, negative)
  }
})

test('detects planned paths from plan and description Key changes while keeping existing files present', (t) => {
  const { root, check } = shorthandFixture(t)

  const planKeyChanges = check(
    [
      '## Key changes',
      '- `nested/from-plan.mjs` — helper module',
      '- `docs/guide.md` — updated existing guide',
      '```text',
      '- `nested/fenced-plan.mjs`',
      '```',
      '',
      '## Approach',
      'Import `nested/from-plan.mjs` and `entity/claim.go`.',
      '',
      '## Original notes',
      '## Key changes',
      '- `nested/original-notes.mjs`',
    ].join('\n'),
  )
  assert.equal(planKeyChanges.verdict, 'current')
  const planKeyItems = planKeyChanges.items.filter((i) => i.file === 'nested/from-plan.mjs')
  assert.equal(planKeyItems.length, 2)
  assert.ok(planKeyItems.every((i) => i.kind === 'planned' && i.plannedBy === 'key-changes'))
  const existingItem = planKeyChanges.items.find((i) => i.file === 'docs/guide.md')
  assert.equal(existingItem.kind, 'present')
  assert.equal(existingItem.plannedBy, undefined)

  const fencedExcluded = check(
    '## Key changes\n```text\n`nested/fenced-only.mjs`\n```\n## Approach\n`nested/fenced-only.mjs`',
  )
  assert.equal(fencedExcluded.verdict, 'drifted')
  assert.equal(fencedExcluded.items[0].kind, 'absent')

  const originalNotesExcluded = check(
    '`nested/in-notes.mjs`\n## Original notes\n## Key changes\n- `nested/in-notes.mjs`',
  )
  assert.equal(originalNotesExcluded.verdict, 'drifted')
  assert.equal(originalNotesExcluded.items[0].kind, 'absent')

  const fromDescription = recheckPlan(
    DEFAULT_CONFIG,
    'Use `nested/from-desc.mjs` and `docs/guide.md`.',
    {
      root,
      description: [
        '## Summary',
        'Brief summary.',
        '',
        '## Key changes',
        '- `nested/from-desc.mjs`',
        '- `docs/guide.md`',
        '```text',
        '- `nested/fenced-desc.mjs`',
        '```',
        '',
        '## Original notes',
        '## Key changes',
        '- `nested/desc-notes.mjs`',
      ].join('\n'),
    },
  )
  assert.equal(fromDescription.verdict, 'current')
  assert.equal(fromDescription.items[0].kind, 'planned')
  assert.equal(fromDescription.items[0].plannedBy, 'key-changes')
  assert.equal(fromDescription.items[1].kind, 'present')
  assert.equal(fromDescription.items[1].plannedBy, undefined)

  for (const excluded of ['nested/fenced-desc.mjs', 'nested/desc-notes.mjs']) {
    const res = recheckPlan(DEFAULT_CONFIG, `\`${excluded}\``, {
      root,
      description: [
        '## Key changes',
        '```text',
        '- `nested/fenced-desc.mjs`',
        '```',
        '## Original notes',
        '## Key changes',
        '- `nested/desc-notes.mjs`',
      ].join('\n'),
    })
    assert.equal(res.verdict, 'drifted', excluded)
    assert.equal(res.items[0].kind, 'absent', excluded)
  }

  const cli = new URL('./plan-recheck.mjs', import.meta.url)
  const planPath = join(root, 'desc-plan.md')
  const issuePath = join(root, 'desc-issue.json')
  writeFileSync(planPath, 'Implement `nested/from-cli-desc.mjs`.\n')
  writeFileSync(
    issuePath,
    JSON.stringify({ description: '## Key changes\n- `nested/from-cli-desc.mjs`\n' }),
  )
  const cliRun = spawnSync(
    process.execPath,
    [cli.pathname, planPath, '--root', root, '--issue-json', issuePath],
    { encoding: 'utf8' },
  )
  assert.equal(cliRun.status, 0, cliRun.stderr)
  const cliBody = JSON.parse(cliRun.stdout)
  assert.equal(cliBody.verdict, 'current')
  assert.equal(cliBody.items[0].kind, 'planned')
  assert.equal(cliBody.items[0].plannedBy, 'key-changes')
})

test('prefers marker over key-changes and covers shorthand spans of planned full paths', (t) => {
  const { root, check } = shorthandFixture(t)

  const both = check(
    [
      '## Key changes',
      '- `services/api/new/both.go`',
      '',
      'Create: `services/api/new/both.go`',
    ].join('\n'),
  )
  assert.equal(both.verdict, 'current')
  assert.ok(both.items.every((i) => i.kind === 'planned' && i.plannedBy === 'marker'))

  const markerShorthand = check('Create: `services/api/new/foo.go`\nWire `new/foo.go`.')
  assert.equal(markerShorthand.verdict, 'current')
  assert.deepEqual(
    markerShorthand.items.map(({ file, kind, plannedBy }) => ({ file, kind, plannedBy })),
    [
      { file: 'services/api/new/foo.go', kind: 'planned', plannedBy: 'marker' },
      { file: 'new/foo.go', kind: 'planned', plannedBy: 'marker' },
    ],
  )

  const keyChangesShorthand = check(
    '## Key changes\n- `services/api/new/bar.go`\n## Approach\nWire `new/bar.go`.',
  )
  assert.equal(keyChangesShorthand.verdict, 'current')
  assert.deepEqual(
    keyChangesShorthand.items.map(({ file, kind, plannedBy }) => ({ file, kind, plannedBy })),
    [
      { file: 'services/api/new/bar.go', kind: 'planned', plannedBy: 'key-changes' },
      { file: 'new/bar.go', kind: 'planned', plannedBy: 'key-changes' },
    ],
  )

  const descShorthand = recheckPlan(DEFAULT_CONFIG, 'Wire `new/baz.go`.', {
    root,
    description: '## Key changes\n- `services/api/new/baz.go`\n',
  })
  assert.equal(descShorthand.verdict, 'current')
  assert.equal(descShorthand.items[0].kind, 'planned')
  assert.equal(descShorthand.items[0].plannedBy, 'key-changes')

  const nonSegmentBoundary = check('Create: `services/api/new/foo.go`\nWire `w/foo.go`.')
  assert.equal(nonSegmentBoundary.verdict, 'drifted')
  assert.equal(nonSegmentBoundary.items[1].kind, 'absent')
  assert.equal(nonSegmentBoundary.items[1].plannedBy, undefined)

  const existingShorthandInKeyChanges = check(
    '## Key changes\n- `services/api/entity/claim.go`\n## Approach\nRead `entity/claim.go`.',
  )
  assert.equal(existingShorthandInKeyChanges.verdict, 'current')
  assert.equal(existingShorthandInKeyChanges.items[0].kind, 'present')
  assert.equal(existingShorthandInKeyChanges.items[1].kind, 'present')
  assert.equal(existingShorthandInKeyChanges.items[1].resolvedAs, 'services/api/entity/claim.go')
  assert.equal(existingShorthandInKeyChanges.items[1].plannedBy, undefined)
})

test('classifies block-local illustrative and absence-prose paths without reporting drift', (t) => {
  const { check } = fixture(t)
  const illustrativeCases = [
    'e.g. `docs/x.md`',
    'E.G., `docs/upper.md`',
    'For example, pass `docs/for-example.md`.',
    'For instance, `docs/for-instance.md` could be passed.',
    'Files such as `docs/such-as.md` are skipped.',
    '`scripts/foo.mjs` is a placeholder',
    'Use a hypothetical `scripts/hypothetical.mjs` path.',
    'An illustrative `scripts/illustrative.mjs` target.',
    '`config/.env.local` does not exist',
    "`config/.env.local` doesn't exist yet",
    '`legacy/old.mjs` no longer exists',
    '`legacy/never.mjs` never existed',
    '`config/optional.json` is absent',
    '`legacy/dropped.mjs` is gone',
    '`legacy/removed.mjs` was removed',
    '`legacy/deleted.mjs` was deleted',
    '- For example, pass\n  `docs/multiline.md` as input.',
    '- Input `docs/continuation-marker.md`\n  (placeholder path)',
  ]
  for (const text of illustrativeCases) {
    const result = check(text)
    assert.equal(result.verdict, 'current', text)
    assert.equal(result.items.length, 1, text)
    assert.equal(result.items[0].kind, 'illustrative', text)
    assert.equal(result.items[0].reason, 'unreadable', text)
  }

  for (const text of [
    'e.g. `docs/x.md`\n`missing/prereq.mjs`',
    '- e.g. `docs/x.md`\n- `missing/prereq.mjs`',
    '- `config/.env.local` does not exist\n- `missing/prereq.mjs`',
  ]) {
    const result = check(text)
    assert.equal(result.verdict, 'drifted', text)
    assert.equal(result.items.length, 2, text)
    assert.equal(result.items[0].kind, 'illustrative', text)
    assert.equal(result.items[1].kind, 'absent', text)
  }

  const unmarked = check('`missing/prereq.mjs`')
  assert.equal(unmarked.verdict, 'drifted')
  assert.equal(unmarked.items[0].kind, 'absent')

  const markerOnlyInFilename = check('`missing/placeholder.mjs`')
  assert.equal(markerOnlyInFilename.verdict, 'drifted')
  assert.equal(markerOnlyInFilename.items[0].kind, 'absent')

  const escapesRoot = check('e.g. `../outside.mjs`')
  assert.equal(escapesRoot.verdict, 'drifted')
  assert.equal(escapesRoot.items[0].kind, 'absent')
  assert.equal(escapesRoot.items[0].reason, 'escapes-root')
})

test('tracks nearest preceding illustrative heading and resets on non-illustrative headings', (t) => {
  const { check } = fixture(t)
  for (const heading of [
    '### Test scenarios',
    '### Examples',
    '## Fixtures',
    '### Test fixtures',
    '## Example usage',
    '## Usage examples',
    '### Examples:',
  ]) {
    const result = check(`${heading}\n- \`docs/scenario.md\``)
    assert.equal(result.verdict, 'current', heading)
    assert.equal(result.items.length, 1, heading)
    assert.equal(result.items[0].kind, 'illustrative', heading)
    assert.equal(result.items[0].reason, 'unreadable', heading)
  }

  for (const heading of [
    '## Fixture loader refactor',
    '### Update examples/ directory',
    '## Fix test fixtures',
    '### Test scenarios runner',
    '## `fixtures`',
  ]) {
    const result = check(`${heading}\n- \`missing/prereq.mjs\``)
    assert.equal(result.verdict, 'drifted', heading)
    assert.equal(result.items.length, 1, heading)
    assert.equal(result.items[0].kind, 'absent', heading)
  }

  const codeAndWordHeading = check('## `foo/bar.mjs` fixtures\n- `missing/prereq.mjs`')
  assert.equal(codeAndWordHeading.verdict, 'drifted')
  assert.deepEqual(
    codeAndWordHeading.items.map(({ file, kind }) => ({ file, kind })),
    [
      { file: 'foo/bar.mjs', kind: 'absent' },
      { file: 'missing/prereq.mjs', kind: 'absent' },
    ],
  )

  const resetSameLevel = check(
    [
      '### Test scenarios',
      '- `docs/scenario.md`',
      '',
      '### Implementation',
      '- `missing/prereq.mjs`',
    ].join('\n'),
  )
  assert.equal(resetSameLevel.verdict, 'drifted')
  assert.deepEqual(
    resetSameLevel.items.map(({ file, kind }) => ({ file, kind })),
    [
      { file: 'docs/scenario.md', kind: 'illustrative' },
      { file: 'missing/prereq.mjs', kind: 'absent' },
    ],
  )

  const resetDeeperAndHigher = check(
    [
      '## Examples',
      '- `docs/ex.md`',
      '### Real prerequisites',
      '- `missing/a.mjs`',
      '### Fixtures',
      '- `fixtures/sample.json`',
      '## Approach',
      '- `missing/b.mjs`',
    ].join('\n'),
  )
  assert.equal(resetDeeperAndHigher.verdict, 'drifted')
  assert.deepEqual(
    resetDeeperAndHigher.items.map(({ file, kind }) => ({ file, kind })),
    [
      { file: 'docs/ex.md', kind: 'illustrative' },
      { file: 'missing/a.mjs', kind: 'absent' },
      { file: 'fixtures/sample.json', kind: 'illustrative' },
      { file: 'missing/b.mjs', kind: 'absent' },
    ],
  )

  const fencedHeading = check('```markdown\n### Examples\n```\n- `missing/prereq.mjs`')
  assert.equal(fencedHeading.verdict, 'drifted')
  assert.equal(fencedHeading.items[0].kind, 'absent')

  const indentedAfterHeading = check('### Test scenarios\n  - `docs/indented.md`')
  assert.equal(indentedAfterHeading.verdict, 'current')
  assert.equal(indentedAfterHeading.items[0].kind, 'illustrative')
})

test('applies illustrative classification only after present, shorthand, ambiguous and planned checks', (t) => {
  const { check } = shorthandFixture(t)
  const result = check(
    [
      '### Examples',
      '- Existing: `docs/guide.md`',
      '- Shorthand: `entity/claim.go`',
      '- Ambiguous: `sub/dup.go`',
      '- Create: `nested/planned.mjs`',
      '- Illustrative: `docs/missing-example.md`',
    ].join('\n'),
  )
  assert.equal(result.verdict, 'current')
  assert.deepEqual(
    result.items.map(({ file, kind, resolvedAs, plannedBy }) => ({
      file,
      kind,
      resolvedAs,
      plannedBy,
    })),
    [
      { file: 'docs/guide.md', kind: 'present', resolvedAs: undefined, plannedBy: undefined },
      {
        file: 'entity/claim.go',
        kind: 'present',
        resolvedAs: 'services/api/entity/claim.go',
        plannedBy: undefined,
      },
      { file: 'sub/dup.go', kind: 'ambiguous', resolvedAs: undefined, plannedBy: undefined },
      { file: 'nested/planned.mjs', kind: 'planned', resolvedAs: undefined, plannedBy: 'marker' },
      {
        file: 'docs/missing-example.md',
        kind: 'illustrative',
        resolvedAs: undefined,
        plannedBy: undefined,
      },
    ],
  )

  const premiseCitation = check('## Premises\n- [ ] `missing.mjs:1` `missingSymbol` does not exist')
  assert.equal(premiseCitation.verdict, 'stale')
  assert.equal(premiseCitation.items[0].kind, 'path-missing')
})

function gitCommit(root, message, isoDate) {
  const env = {
    ...process.env,
    GIT_AUTHOR_NAME: 'Test',
    GIT_AUTHOR_EMAIL: 'test@example.com',
    GIT_COMMITTER_NAME: 'Test',
    GIT_COMMITTER_EMAIL: 'test@example.com',
    GIT_AUTHOR_DATE: isoDate,
    GIT_COMMITTER_DATE: isoDate,
  }
  execFileSync('git', ['add', '-A'], { cwd: root, env })
  execFileSync('git', ['-c', 'commit.gpgsign=false', 'commit', '-q', '-m', message], {
    cwd: root,
    env,
  })
}

function historyFixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'plan-recheck-history-'))
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 }))
  execFileSync('git', ['init', '-q', '-b', 'main', root])
  writeFileSync(
    join(root, 'old.mjs'),
    'export const currentSymbol = 1\nexport const movedSymbol = 2\n',
  )
  writeFileSync(join(root, 'gone.mjs'), 'export const legacySymbol = 3\n')
  mkdirSync(join(root, 'docs'))
  writeFileSync(join(root, 'docs', 'guide.md'), '# Guide\n')
  gitCommit(root, 'initial base state', '2026-04-01T09:00:00Z')

  const planDate = '2026-04-01T10:00:00Z'

  writeFileSync(join(root, 'old.mjs'), 'export const currentSymbol = 1\n')
  gitCommit(root, 'rewrite old.mjs', '2026-04-01T11:00:00Z')

  rmSync(join(root, 'gone.mjs'))
  gitCommit(root, 'delete gone.mjs', '2026-04-01T12:00:00Z')

  return { root, planDate }
}

test('unevaluated premises are drifted with a fix reason while fixed-string premises stay current', (t) => {
  const { check } = fixture(t)

  const piped = check(
    '## Premises\n- [ ] Count holds — check: `grep -c currentSymbol old.mjs | wc -l`',
  )
  assert.equal(piped.verdict, 'drifted')
  const pipedItem = piped.items.find((i) => i.source === 'premise')
  assert.equal(pipedItem.kind, 'not-evaluated')
  assert.match(pipedItem.reason, /grep -nF/)
  assert.match(pipedItem.reason, /wc/)

  const plainGrep = check(
    '## Premises\n- [ ] Export holds — check: `grep -n currentSymbol old.mjs`',
  )
  assert.equal(plainGrep.verdict, 'drifted')
  assert.equal(plainGrep.items.find((i) => i.source === 'premise').kind, 'not-evaluated')

  const fixedGrep = check(
    '## Premises\n- [ ] Export holds — check: `grep -nF currentSymbol old.mjs`',
  )
  assert.equal(fixedGrep.verdict, 'current')
  assert.equal(fixedGrep.items.find((i) => i.source === 'premise').kind, 'confirmed')
})

test('unparsed premises sections report premises-unparsed as drifted while premise-free plans stay current', (t) => {
  const { check } = fixture(t)

  const unparsed = check('## Premises\n- Export holds — check: `grep -nF currentSymbol old.mjs`\n')
  assert.equal(unparsed.verdict, 'drifted')
  const items = unparsed.items.filter((i) => i.kind === 'premises-unparsed')
  assert.equal(items.length, 1)
  assert.deepEqual(items[0], {
    source: 'premise',
    inPremise: true,
    kind: 'premises-unparsed',
    sections: 1,
  })

  const wrappedUnparsed = check(
    '## Premises\n- Export holds across lines\n  — check: `grep -nF currentSymbol old.mjs`\n',
  )
  assert.equal(wrappedUnparsed.verdict, 'drifted')
  assert.deepEqual(
    wrappedUnparsed.items.filter((i) => i.kind === 'premises-unparsed'),
    [{ source: 'premise', inPremise: true, kind: 'premises-unparsed', sections: 1 }],
  )

  const noPremiseHeading = check('## Approach\n`old.mjs:1` `currentSymbol`\n')
  assert.equal(noPremiseHeading.verdict, 'current')
  assert.equal(
    noPremiseHeading.items.some((i) => i.kind === 'premises-unparsed'),
    false,
  )
})

test('history check reports touched and deleted paths since plan date and respects --base', (t) => {
  const { root, planDate } = historyFixture(t)

  const touched = recheckPlan(DEFAULT_CONFIG, '## Approach\nEdit `./old.mjs`.\n', {
    root,
    since: planDate,
  })
  assert.equal(touched.verdict, 'drifted')
  const touchedHistory = touched.items.find((i) => i.source === 'history')
  assert.equal(touchedHistory.kind, 'touched-since-plan')
  assert.equal(touchedHistory.file, 'old.mjs')
  assert.equal(touchedHistory.inPremise, false)
  assert.equal(touchedHistory.commits.length, 1)
  assert.equal(touchedHistory.commits[0].subject, 'rewrite old.mjs')
  assert.equal(touchedHistory.more, undefined)

  const deletedOutside = recheckPlan(DEFAULT_CONFIG, '## Approach\nUpdate `./gone.mjs`.\n', {
    root,
    since: planDate,
  })
  assert.equal(deletedOutside.verdict, 'drifted')
  const deletedOutsideItem = deletedOutside.items.find((i) => i.source === 'history')
  assert.equal(deletedOutsideItem.kind, 'deleted-since-plan')
  assert.equal(deletedOutsideItem.file, 'gone.mjs')
  assert.equal(deletedOutsideItem.inPremise, false)
  assert.equal(deletedOutsideItem.commits[0].subject, 'delete gone.mjs')

  const deletedInPremise = recheckPlan(
    DEFAULT_CONFIG,
    '## Premises\n- [ ] `./gone.mjs` still exists — check: `grep -nF legacySymbol gone.mjs`\n',
    { root, since: planDate },
  )
  assert.equal(deletedInPremise.verdict, 'stale')
  const deletedPremiseItem = deletedInPremise.items.find((i) => i.source === 'history')
  assert.equal(deletedPremiseItem.kind, 'deleted-since-plan')
  assert.equal(deletedPremiseItem.inPremise, true)

  const withoutSince = recheckPlan(DEFAULT_CONFIG, '## Approach\nEdit `./old.mjs`.\n', { root })
  assert.equal(withoutSince.verdict, 'current')
  assert.deepEqual(
    withoutSince.items.filter((i) => i.source === 'history'),
    [],
  )

  for (const badSince of ['not-a-date', '', '2026-02-31']) {
    const invalid = recheckPlan(DEFAULT_CONFIG, '## Approach\nEdit `./old.mjs`.\n', {
      root,
      since: badSince,
    })
    assert.equal(invalid.verdict, 'unknown', badSince)
    assert.equal(typeof invalid.error, 'string', badSince)
    assert.ok(invalid.error.length > 0, badSince)
  }

  const badBase = recheckPlan(DEFAULT_CONFIG, '## Approach\nEdit `./old.mjs`.\n', {
    root,
    base: 'refs/heads/no-such-branch',
    since: planDate,
  })
  assert.equal(badBase.verdict, 'drifted')
  const unknownHistory = badBase.items.filter((i) => i.source === 'history')
  assert.equal(unknownHistory.length, 1)
  assert.equal(unknownHistory[0].kind, 'history-unknown')

  execFileSync('git', ['checkout', '-q', '-b', 'feature'], { cwd: root })
  writeFileSync(join(root, 'docs', 'guide.md'), '# Guide updated on feature\n')
  gitCommit(root, 'feature branch edit', '2026-04-01T13:00:00Z')

  const onBase = recheckPlan(DEFAULT_CONFIG, '## Approach\nRead `docs/guide.md`.\n', {
    root,
    base: 'main',
    since: planDate,
  })
  assert.equal(onBase.verdict, 'current')
  assert.deepEqual(
    onBase.items.filter((i) => i.source === 'history'),
    [],
  )

  for (let i = 1; i <= 6; i += 1) {
    writeFileSync(join(root, 'docs', 'guide.md'), `# Guide v${i}\n`)
    gitCommit(root, `guide edit ${i}`, `2026-04-02T1${i}:00:00Z`)
  }
  const capped = recheckPlan(DEFAULT_CONFIG, '## Approach\nRead `docs/guide.md`.\n', {
    root,
    since: planDate,
  })
  const cappedItem = capped.items.find((i) => i.source === 'history')
  assert.equal(cappedItem.kind, 'touched-since-plan')
  assert.equal(cappedItem.commits.length, 5)
  assert.equal(cappedItem.more, 2)
})

test('history check covers Key changes targets deleted on base or deleted on a resumed feature branch', (t) => {
  const { root, planDate } = historyFixture(t)

  const deletedKeyChange = recheckPlan(DEFAULT_CONFIG, '## Approach\nUpdate `./gone.mjs`.\n', {
    root,
    description: '## Key changes\n- `./gone.mjs`\n- `nested/brand-new.mjs`\n',
    base: 'main',
    since: planDate,
  })
  assert.equal(deletedKeyChange.verdict, 'drifted')
  assert.equal(
    deletedKeyChange.items.find((i) => i.source === 'path' && i.file === './gone.mjs')?.kind,
    'planned',
  )
  const deletedHist = deletedKeyChange.items.find((i) => i.source === 'history')
  assert.equal(deletedHist?.kind, 'deleted-since-plan')
  assert.equal(deletedHist?.file, 'gone.mjs')
  assert.equal(deletedHist?.inPremise, false)
  assert.equal(deletedHist?.commits[0].subject, 'delete gone.mjs')

  const deletedKeyChangeInPremise = recheckPlan(
    DEFAULT_CONFIG,
    '## Premises\n- [ ] `./gone.mjs` still exports symbol — check: `grep -nF currentSymbol old.mjs`\n',
    {
      root,
      description: '## Key changes\n- `./gone.mjs`\n',
      base: 'main',
      since: planDate,
    },
  )
  assert.equal(deletedKeyChangeInPremise.verdict, 'stale')
  const deletedPremiseHist = deletedKeyChangeInPremise.items.find(
    (i) => i.source === 'history' && i.file === 'gone.mjs',
  )
  assert.equal(deletedPremiseHist?.kind, 'deleted-since-plan')
  assert.equal(deletedPremiseHist?.inPremise, true)

  const brandNewKeyChange = recheckPlan(
    DEFAULT_CONFIG,
    '## Key changes\n- `nested/brand-new.mjs`\n',
    { root, base: 'main', since: planDate },
  )
  assert.equal(brandNewKeyChange.verdict, 'current')
  assert.deepEqual(
    brandNewKeyChange.items.filter((i) => i.source === 'history'),
    [],
  )

  execFileSync('git', ['checkout', '-q', '-b', 'feature'], { cwd: root })
  rmSync(join(root, 'old.mjs'))
  gitCommit(root, 'remove old.mjs on feature branch', '2026-04-01T13:00:00Z')

  const resumedDeletedOnFeature = recheckPlan(
    DEFAULT_CONFIG,
    '## Approach\nRemove `./old.mjs`.\n',
    {
      root,
      description: '## Key changes\n- `./old.mjs`\n',
      base: 'main',
      since: planDate,
    },
  )
  assert.equal(resumedDeletedOnFeature.verdict, 'drifted')
  assert.equal(
    resumedDeletedOnFeature.items.find((i) => i.source === 'path' && i.file === './old.mjs')?.kind,
    'planned',
  )
  const resumedHist = resumedDeletedOnFeature.items.find((i) => i.source === 'history')
  assert.equal(resumedHist?.kind, 'touched-since-plan')
  assert.equal(resumedHist?.file, 'old.mjs')
  assert.equal(resumedHist?.commits[0].subject, 'rewrite old.mjs')
})

test('symbol presence checks premise identifiers, skips negated/absence claims and non-identifiers, and checks post-plan removals outside premises', (t) => {
  const { root, check } = fixture(t)

  const missingInPremise = check(
    '## Premises\n- [ ] `goneSymbol` is exported from `old.mjs` — check: `grep -nF currentSymbol old.mjs`',
  )
  assert.equal(missingInPremise.verdict, 'stale')
  const missingItem = missingInPremise.items.find((i) => i.source === 'symbol')
  assert.equal(missingItem.kind, 'symbol-missing')
  assert.equal(missingItem.symbol, 'goneSymbol')
  assert.equal(missingItem.inPremise, true)

  const presentInPremise = check(
    '## Premises\n- [ ] `currentSymbol` exists — check: `grep -nF currentSymbol old.mjs`',
  )
  assert.equal(presentInPremise.verdict, 'current')
  assert.deepEqual(
    presentInPremise.items.filter((i) => i.source === 'symbol'),
    [],
  )

  const negatedAbsence = check(
    '## Premises\n- [ ] `newHelper` does not exist yet — check: `! grep -rn newHelper .`',
  )
  assert.deepEqual(
    negatedAbsence.items.filter((i) => i.source === 'symbol'),
    [],
  )

  const absenceOnly = check(
    '## Premises\n- [ ] `newHelper` is absent — check: `grep -nF currentSymbol old.mjs`',
  )
  assert.equal(absenceOnly.verdict, 'current')
  assert.deepEqual(
    absenceOnly.items.filter((i) => i.source === 'symbol'),
    [],
  )

  const nonIdentifiers = check(
    '## Premises\n- [ ] `SKILL.md` and `--flag` and `kebab-kind` stay valid — check: `grep -nF currentSymbol old.mjs`',
  )
  assert.equal(nonIdentifiers.verdict, 'current')
  assert.deepEqual(
    nonIdentifiers.items.filter((i) => i.source === 'symbol'),
    [],
  )

  const hist = historyFixture(t)
  const removedOutside = recheckPlan(
    DEFAULT_CONFIG,
    '## Approach\n- `old.mjs`: update `movedSymbol`\n',
    { root: hist.root, since: hist.planDate },
  )
  assert.equal(removedOutside.verdict, 'drifted')
  const removedSymbol = removedOutside.items.find((i) => i.source === 'symbol')
  assert.equal(removedSymbol.kind, 'symbol-missing')
  assert.equal(removedSymbol.file, 'old.mjs')
  assert.equal(removedSymbol.symbol, 'movedSymbol')
  assert.equal(removedSymbol.inPremise, false)

  const brandNewOutside = recheckPlan(
    DEFAULT_CONFIG,
    '## Approach\n- `old.mjs`: add `brandNewFn`\n',
    { root: hist.root, since: hist.planDate },
  )
  assert.deepEqual(
    brandNewOutside.items.filter((i) => i.source === 'symbol'),
    [],
  )

  const withoutSince = recheckPlan(
    DEFAULT_CONFIG,
    '## Approach\n- `old.mjs`: update `movedSymbol`\n- `old.mjs`: add `brandNewFn`\n',
    { root: hist.root },
  )
  assert.deepEqual(
    withoutSince.items.filter((i) => i.source === 'symbol'),
    [],
  )

  execFileSync('git', ['checkout', '-q', '-b', 'feature'], { cwd: hist.root })
  writeFileSync(join(hist.root, 'old.mjs'), 'export const renamedOnBranch = 1\n')
  gitCommit(hist.root, 'rename currentSymbol on feature', '2026-04-01T13:00:00Z')
  const onBase = recheckPlan(
    DEFAULT_CONFIG,
    '## Premises\n- [ ] `currentSymbol` exists — check: `grep -nF renamedOnBranch old.mjs`\n',
    { root: hist.root, base: 'main' },
  )
  assert.deepEqual(
    onBase.items.filter((i) => i.source === 'symbol'),
    [],
  )
  assert.equal(onBase.verdict, 'current')

  assert.ok(root)
})

test('planned-path conflicts flag explicit-new existing files and numbered collisions while honoring --base', (t) => {
  const { root, check } = fixture(t)
  mkdirSync(join(root, 'migrations'))
  writeFileSync(join(root, 'migrations', '0009_other.sql'), '-- existing migration\n')
  writeFileSync(join(root, 'migrations', '00090_wider.sql'), '-- different number\n')
  execFileSync('git', ['add', '.'], { cwd: root })

  const collision = check('## Key changes\n- `migrations/0009_add_x.sql` (new)\n')
  assert.equal(collision.verdict, 'drifted')
  const collisionItem = collision.items.find((i) => i.kind === 'planned-collision')
  assert.ok(collisionItem)
  assert.equal(collisionItem.file, 'migrations/0009_add_x.sql')
  assert.deepEqual(collisionItem.collisions, ['migrations/0009_other.sql'])

  const noCollision = check('## Key changes\n- `migrations/0010_add_y.sql` (new)\n')
  assert.equal(noCollision.verdict, 'current')
  assert.equal(
    noCollision.items.some((i) => i.kind === 'planned-collision'),
    false,
  )

  for (const text of ['`old.mjs` (new)', '`old.mjs` (new file)', 'a new `./old.mjs`']) {
    const existsResult = check(text)
    assert.equal(existsResult.verdict, 'drifted', text)
    const existsItem = existsResult.items.find((i) => i.kind === 'planned-exists')
    assert.ok(existsItem, text)
  }

  for (const verbText of [
    'Add `old.mjs` cases',
    'create `old.mjs`',
    'Add `./old.mjs` cases',
    'create `./old.mjs`',
    '- `./old.mjs`: new fixture-repo cases (below).',
    '- `docs/guide.md`:\n  new kinds (D10).',
    '- `./old.mjs` — new helper',
    '- `./old.mjs` - new helper',
  ]) {
    const verbResult = check(verbText)
    assert.equal(verbResult.verdict, 'current', verbText)
    assert.equal(
      verbResult.items.some((i) => i.kind === 'planned-exists'),
      false,
      verbText,
    )
    if (verbText.includes('/')) {
      assert.equal(
        verbResult.items.some((i) => i.kind === 'present'),
        true,
        verbText,
      )
    }
  }

  const hist = historyFixture(t)
  const colonNewHistory = recheckPlan(
    DEFAULT_CONFIG,
    '## Changes\n- `./old.mjs`: new fixture-repo cases (below).\n',
    { root: hist.root, base: 'main', since: hist.planDate },
  )
  assert.equal(colonNewHistory.verdict, 'drifted')
  assert.equal(
    colonNewHistory.items.some((i) => i.kind === 'planned-exists'),
    false,
  )
  assert.equal(
    colonNewHistory.items.some((i) => i.source === 'path' && i.kind === 'present'),
    true,
  )
  const colonNewHistItem = colonNewHistory.items.find((i) => i.source === 'history')
  assert.equal(colonNewHistItem?.kind, 'touched-since-plan')
  assert.equal(colonNewHistItem?.file, 'old.mjs')
  execFileSync('git', ['checkout', '-q', '-b', 'feature'], { cwd: hist.root })
  mkdirSync(join(hist.root, 'nested'))
  writeFileSync(join(hist.root, 'nested', 'feature-only.mjs'), 'export const x = 1\n')
  gitCommit(hist.root, 'add feature-only planned file', '2026-04-01T13:00:00Z')

  const featurePlanned = recheckPlan(
    DEFAULT_CONFIG,
    '## Key changes\n- `nested/feature-only.mjs` (new)\n',
    { root: hist.root, base: 'main' },
  )
  assert.equal(featurePlanned.verdict, 'current')
  assert.equal(featurePlanned.items.length, 1)
  assert.equal(featurePlanned.items[0].kind, 'planned')
})

test('CLI passes --base and --since to recheckPlan and exits 1 for drifted', (t) => {
  const { root, planDate } = historyFixture(t)
  const cli = new URL('./plan-recheck.mjs', import.meta.url)
  const run = (args) => spawnSync(process.execPath, [cli.pathname, ...args], { encoding: 'utf8' })

  const help = run(['--help'])
  assert.equal(help.status, 0)
  assert.match(
    help.stdout,
    /plan-recheck\.mjs <plan> \[--root <dir>\] \[--issue-json <file>\] \[--base <ref>\] \[--since <iso>\]/,
  )

  const planPath = join(root, 'plan.md')
  writeFileSync(planPath, '## Approach\nEdit `./old.mjs`.\n')
  const drifted = run([planPath, '--root', root, '--base', 'main', '--since', planDate])
  assert.equal(drifted.status, 1, drifted.stderr)
  const body = JSON.parse(drifted.stdout)
  assert.equal(body.verdict, 'drifted')
  assert.equal(body.items.find((i) => i.source === 'history').kind, 'touched-since-plan')

  const badDate = run([planPath, '--root', root, '--since', 'not-a-date'])
  assert.equal(badDate.status, 2)
  assert.equal(JSON.parse(badDate.stdout).verdict, 'unknown')
  assert.ok(JSON.parse(badDate.stdout).error)
})
