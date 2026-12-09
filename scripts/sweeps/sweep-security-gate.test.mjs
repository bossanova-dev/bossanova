// scripts/sweeps/sweep-security-gate.test.mjs
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { scoreAlert, isMajorBump, parseSemverMajor } from './sweep-security-gate.mjs'

test('scoreAlert ranks by severity then runtime scope', () => {
  const crit = { security_advisory: { severity: 'critical' }, dependency: { scope: 'runtime' } }
  const lowDev = { security_advisory: { severity: 'low' }, dependency: { scope: 'development' } }
  const medRun = { security_advisory: { severity: 'medium' }, dependency: { scope: 'runtime' } }
  assert.ok(scoreAlert(crit) > scoreAlert(medRun))
  assert.ok(scoreAlert(medRun) > scoreAlert(lowDev))
})

test('parseSemverMajor reads the leading integer', () => {
  assert.equal(parseSemverMajor('2.0.10'), 2)
  assert.equal(parseSemverMajor('v3.1.0'), 3)
  assert.equal(parseSemverMajor('0.16.0'), 0)
})

test('isMajorBump flags a fix that crosses a major boundary', () => {
  // vulnerable_version_range "< 2.0.10", fix "2.0.10" → same major (2) → not major
  assert.equal(isMajorBump('>= 0.16.0, < 2.0.10', '2.0.10'), false)
  // vulnerable "< 5.0.0", fix "6.0.1" → crosses to major 6 → major bump
  assert.equal(isMajorBump('< 5.0.0', '6.0.1'), true)
})

// append to scripts/sweeps/sweep-security-gate.test.mjs
import { selectBatch, dedupeAgainstPRs } from './sweep-security-gate.mjs'

const mkAlert = (over = {}) => ({
  number: over.number ?? 1,
  security_advisory: { severity: over.severity ?? 'high', ghsa_id: over.ghsa ?? 'GHSA-x' },
  dependency: {
    scope: over.scope ?? 'runtime',
    package: { ecosystem: over.eco ?? 'npm', name: over.pkg ?? 'lodash' },
    manifest_path: over.manifest ?? 'pnpm-lock.yaml',
  },
  security_vulnerability: {
    vulnerable_version_range: over.range ?? '< 4.17.21',
    first_patched_version: over.fixed === null ? null : { identifier: over.fixed ?? '4.17.21' },
  },
})

test('dedupeAgainstPRs drops alerts already covered by an open dependabot PR or sweep sentinel', () => {
  const alerts = [
    mkAlert({ number: 1, pkg: 'lodash' }),
    mkAlert({ number: 2, pkg: 'axios', ghsa: 'GHSA-y' }),
  ]
  const prs = [
    { number: 50, headRefName: 'dependabot/npm_and_yarn/lodash-4.17.21', body: '' },
    { number: 51, headRefName: 'feature/x', body: 'fixes <!-- bs-sweep-security:ghsa:GHSA-y -->' },
  ]
  assert.deepEqual(
    dedupeAgainstPRs(alerts, prs).map((a) => a.number),
    [],
  )
})

test('selectBatch picks one manifest, excludes majors and unfixable, caps size', () => {
  const alerts = [
    mkAlert({ number: 1, manifest: 'pnpm-lock.yaml', severity: 'critical' }),
    mkAlert({ number: 2, manifest: 'pnpm-lock.yaml', severity: 'high' }),
    mkAlert({ number: 3, manifest: 'services/docs/pnpm-lock.yaml', severity: 'low' }),
    mkAlert({ number: 4, manifest: 'pnpm-lock.yaml', range: '< 5.0.0', fixed: '6.0.0' }), // major
    mkAlert({ number: 5, manifest: 'pnpm-lock.yaml', fixed: null }), // unfixable
  ]
  const out = selectBatch(alerts, [], { maxBatch: 10 })
  assert.equal(out.manifest, 'pnpm-lock.yaml')
  assert.deepEqual(out.batch.map((a) => a.number).sort(), [1, 2])
  assert.ok(out.deferred.some((d) => d.number === 4))
  assert.ok(out.dropped.some((d) => d.number === 5))
})

test('selectBatch returns empty batch when nothing qualifies', () => {
  const out = selectBatch([mkAlert({ fixed: null })], [], {})
  assert.deepEqual(out.batch, [])
})

// append to scripts/sweeps/sweep-security-gate.test.mjs
import { classifyOutcome, parseState, renderState } from './sweep-security-gate.mjs'

test('classifyOutcome only greenlights a settled mergeable non-rejected PR', () => {
  assert.equal(classifyOutcome('green', 'MERGEABLE', 'APPROVED'), 'green')
  assert.equal(classifyOutcome('green', 'MERGEABLE', 'CHANGES_REQUESTED'), 'retry')
  assert.equal(classifyOutcome('green', 'UNKNOWN', null), 'retry')
  assert.equal(classifyOutcome('no-progress', 'CONFLICTING', null), 'retry')
  assert.equal(classifyOutcome('max-attempts', 'MERGEABLE', null), 'escalate')
  assert.equal(classifyOutcome('blocked', 'MERGEABLE', null), 'escalate')
})

test('renderState/parseState round-trips and embeds ghsa dedupe sentinels', () => {
  const body = renderState({
    attempts: 1,
    lastSha: 'abc1234',
    lastOutcome: 'retry',
    batchGhsas: ['GHSA-a', 'GHSA-b'],
    updatedAt: '2026-06-25T00:00:00Z',
  })
  assert.match(body, /<!-- bs-sweep-security:state -->/)
  assert.match(body, /bs-sweep-security:ghsa:GHSA-a/)
  const st = parseState(body)
  assert.equal(st.attempts, 1)
  assert.equal(st.lastSha, 'abc1234')
  assert.equal(st.lastOutcome, 'retry')
})

test('parseState defaults cleanly on an empty body', () => {
  assert.deepEqual(parseState(''), { attempts: 0, lastSha: '', lastOutcome: '' })
})

// append to scripts/sweeps/sweep-security-gate.test.mjs
import { runCli } from './sweep-security-gate.mjs'

test('runCli select-batch reads files via injected reader and prints JSON', () => {
  const files = {
    'a.json': JSON.stringify([
      {
        number: 1,
        security_advisory: { severity: 'high', ghsa_id: 'GHSA-x' },
        dependency: {
          scope: 'runtime',
          package: { ecosystem: 'npm', name: 'lodash' },
          manifest_path: 'pnpm-lock.yaml',
        },
        security_vulnerability: {
          vulnerable_version_range: '< 4.17.21',
          first_patched_version: { identifier: '4.17.21' },
        },
      },
    ]),
    'p.json': '[]',
  }
  const out = runCli(['select-batch', 'a.json', 'p.json'], { readFile: (f) => files[f] })
  const parsed = JSON.parse(out)
  assert.equal(parsed.manifest, 'pnpm-lock.yaml')
  assert.deepEqual(
    parsed.batch.map((a) => a.number),
    [1],
  )
})

test('runCli classify maps args to an outcome', () => {
  assert.equal(JSON.parse(runCli(['classify', 'green', 'MERGEABLE', 'APPROVED'], {})), 'green')
})

test('runCli throws on unknown subcommand', () => {
  assert.throws(() => runCli(['bogus'], {}))
})

// append to scripts/sweeps/sweep-security-gate.test.mjs
import { decideAction } from './sweep-security-gate.mjs'

test('decideAction watches a fresh head and resets the counter', () => {
  const d = decideAction({
    state: { attempts: 2, lastSha: 'old', lastOutcome: 'retry' },
    currentSha: 'new',
    maxAttempts: 3,
  })
  assert.equal(d.action, 'watch')
  assert.equal(d.reset, true)
  assert.equal(d.priorAttempts, 0)
})

test('decideAction escalates when the budget is spent at an unchanged head', () => {
  const d = decideAction({
    state: { attempts: 3, lastSha: 'same', lastOutcome: 'retry' },
    currentSha: 'same',
    maxAttempts: 3,
  })
  assert.equal(d.action, 'escalate')
  assert.equal(d.priorAttempts, 3)
})

test('decideAction keeps watching below the cap at the same head', () => {
  const d = decideAction({
    state: { attempts: 1, lastSha: 'same', lastOutcome: 'retry' },
    currentSha: 'same',
    maxAttempts: 3,
  })
  assert.equal(d.action, 'watch')
  assert.equal(d.priorAttempts, 1)
})

test('decideAction watches a first-ever run (no prior state)', () => {
  const d = decideAction({ state: null, currentSha: 'first', maxAttempts: 3 })
  assert.equal(d.action, 'watch')
  assert.equal(d.priorAttempts, 0)
  assert.equal(d.reset, false)
})

test('runCli decide-action reads the state file and prints the decision JSON', () => {
  const body = renderState({
    attempts: 3,
    lastSha: 'deadbee',
    lastOutcome: 'retry',
    batchGhsas: [],
    updatedAt: '2026-06-25T00:00:00Z',
  })
  const out = runCli(['decide-action', 's.md', 'deadbee', '3'], { readFile: () => body })
  const parsed = JSON.parse(out)
  assert.equal(parsed.action, 'escalate')
  assert.equal(parsed.priorAttempts, 3)
})

import { spawnSync } from 'node:child_process'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import YAML from 'yaml'
import {
  decideBumpAction,
  isDirectDependency,
  isLockfilePatched,
  listWorkspacePackageJsons,
  setWorkspaceOverride,
} from './sweep-security-gate.mjs'

const repoRoot = fileURLToPath(new URL('../..', import.meta.url))
const cliPath = fileURLToPath(new URL('./sweep-security-gate.mjs', import.meta.url))

test('setWorkspaceOverride inserts into existing overrides block while preserving comments and sibling keys', () => {
  const rootYaml = [
    'packages:',
    '  - "."',
    'overrides:',
    '  # keep existing pin comment',
    '  js-yaml: 4.3.1',
    '  # NOTE: preserve trailing override comment',
    '',
    'onlyBuiltDependencies:',
    '  - "browser-tabs-lock"',
    '',
  ].join('\n')
  const updated = setWorkspaceOverride(rootYaml, 'seroval', '1.5.5')
  const parsed = YAML.parse(updated)
  assert.equal(parsed.overrides['seroval@^1'], '1.5.5')
  assert.equal(parsed.overrides.seroval, undefined)
  assert.equal(String(parsed.overrides['js-yaml']), '4.3.1')
  assert.deepEqual(parsed.onlyBuiltDependencies, ['browser-tabs-lock'])
  assert.match(updated, /# NOTE: preserve trailing override comment/)
})

test('setWorkspaceOverride updates exact key in place without disturbing selector overrides', () => {
  const docsYaml = [
    'packages:',
    '  - "."',
    'minimumReleaseAge: 0',
    'allowBuilds:',
    '  core-js: false',
    '  protobufjs: false',
    'overrides:',
    "  '@docusaurus/theme-common': '3.10.1'",
    "  'gray-matter>js-yaml': '3.15.2'",
    "  'js-yaml': '4.3.2'",
    '',
  ].join('\n')
  const updated = setWorkspaceOverride(docsYaml, 'js-yaml', '4.3.3')
  const parsed = YAML.parse(updated)
  assert.equal(parsed.overrides['js-yaml'], '4.3.3')
  assert.equal(parsed.overrides['gray-matter>js-yaml'], '3.15.2')
  assert.equal(parsed.minimumReleaseAge, 0)
  assert.deepEqual(parsed.allowBuilds, { 'core-js': false, protobufjs: false })

  const scopedUpdated = setWorkspaceOverride(updated, '@docusaurus/theme-common', '3.10.2')
  const scopedParsed = YAML.parse(scopedUpdated)
  assert.equal(scopedParsed.overrides['@docusaurus/theme-common'], '3.10.2')
  assert.equal(scopedParsed.overrides['js-yaml'], '4.3.3')
})

test('setWorkspaceOverride appends overrides block when absent and expands empty flow mapping', () => {
  const wranglerYaml = [
    'packages:',
    '  - "."',
    'minimumReleaseAge: 4320',
    'allowBuilds:',
    '  esbuild: true',
    '  workerd: true',
    '',
  ].join('\n')
  const appended = setWorkspaceOverride(wranglerYaml, '@scope/pkg', '2.1.0')
  const parsed = YAML.parse(appended)
  assert.equal(parsed.overrides['@scope/pkg@^2'], '2.1.0')
  assert.equal(parsed.minimumReleaseAge, 4320)
  assert.deepEqual(parsed.allowBuilds, { esbuild: true, workerd: true })

  const expanded = setWorkspaceOverride('packages:\n  - "."\noverrides: {}\n', 'seroval', '1.5.5')
  assert.deepEqual(YAML.parse(expanded).overrides, { 'seroval@^1': '1.5.5' })
})

test('setWorkspaceOverride rejects control characters and non-empty inline flow overrides', () => {
  assert.throws(() => setWorkspaceOverride('packages:\n  - "."\n', 'bad\nkey', '1.0.0'))
  assert.throws(() => setWorkspaceOverride('packages:\n  - "."\n', 'pkg', '1.0.0\nevil: true'))
  assert.throws(() => setWorkspaceOverride('overrides: { a: 1.0.0 }\n', 'b', '2.0.0'))
})

test('setWorkspaceOverride preserves higher or equal existing overrides and never downgrades', () => {
  const multiAlert = setWorkspaceOverride(
    setWorkspaceOverride(
      'packages:\n  - "."\noverrides:\n  js-yaml: 4.3.1 # keep pin\n',
      'seroval',
      '1.5.5',
    ),
    'seroval',
    '1.5.3',
  )
  assert.equal(YAML.parse(multiAlert).overrides['seroval@^1'], '1.5.5')
  const upgradedScoped = setWorkspaceOverride(multiAlert, 'seroval', '1.5.6')
  assert.equal(YAML.parse(upgradedScoped).overrides['seroval@^1'], '1.5.6')

  const keepUnquoted = setWorkspaceOverride(multiAlert, 'js-yaml', '4.3.0')
  assert.equal(keepUnquoted, multiAlert)
  assert.match(keepUnquoted, /js-yaml: 4\.3\.1 # keep pin/)

  const keepEqual = setWorkspaceOverride(multiAlert, 'js-yaml', '4.3.1')
  assert.equal(keepEqual, multiAlert)

  const docsYaml = [
    'packages:',
    '  - "."',
    'overrides:',
    "  'gray-matter>js-yaml': '3.15.2'",
    "  'js-yaml': '4.3.2'",
    '',
  ].join('\n')
  const keepCrossMajor = setWorkspaceOverride(docsYaml, 'js-yaml', '3.15.2')
  assert.equal(keepCrossMajor, docsYaml)
  assert.equal(YAML.parse(keepCrossMajor).overrides['js-yaml'], '4.3.2')

  const rangeYaml = 'packages:\n  - "."\noverrides:\n  "mermaid": "^11.16.1"\n  seroval: 1.5.5\n'
  assert.equal(setWorkspaceOverride(rangeYaml, 'mermaid', '11.16.0'), rangeYaml)
  assert.equal(setWorkspaceOverride(rangeYaml, 'seroval', '1.5.5-rc.1'), rangeYaml)

  const upgradedFromRange = setWorkspaceOverride(rangeYaml, 'mermaid', '11.16.2')
  assert.equal(YAML.parse(upgradedFromRange).overrides.mermaid, '11.16.2')

  const preYaml = 'packages:\n  - "."\noverrides:\n  seroval: 1.5.5-rc.1\n'
  const upgradedFromPre = setWorkspaceOverride(preYaml, 'seroval', '1.5.5')
  assert.equal(YAML.parse(upgradedFromPre).overrides.seroval, '1.5.5')

  assert.throws(() =>
    setWorkspaceOverride('overrides:\n  pkg: "npm:other@1.0.0"\n', 'pkg', '1.5.5'),
  )
  assert.throws(() => setWorkspaceOverride('overrides:\n  pkg: ">=1.5.5 <2.0.0"\n', 'pkg', '1.5.5'))
})

test('setWorkspaceOverride scopes new overrides per major so coexisting majors stay isolated', () => {
  const base = 'packages:\n  - "."\noverrides:\n  undici@^7: 7.29.0\n'
  const withDebug4 = setWorkspaceOverride(base, 'debug', '4.3.4')
  const withBothDebug = setWorkspaceOverride(withDebug4, 'debug', '2.6.9')
  const withZeroMajor = setWorkspaceOverride(withBothDebug, 'esbuild', '0.25.0')
  const parsed = YAML.parse(withZeroMajor)
  assert.equal(parsed.overrides['debug@^4'], '4.3.4')
  assert.equal(parsed.overrides['debug@^2'], '2.6.9')
  assert.equal(parsed.overrides['esbuild@^0'], '0.25.0')
  assert.equal(parsed.overrides.debug, undefined)

  // Explicit selector keys are preserved verbatim without double-scoping.
  const explicit = setWorkspaceOverride(withBothDebug, 'gray-matter>js-yaml', '3.15.2')
  assert.equal(YAML.parse(explicit).overrides['gray-matter>js-yaml'], '3.15.2')

  // Upgrading a higher major when a lower-major unscoped pin exists inserts scoped key ahead of it.
  const lowerUnscoped = 'packages:\n  - "."\noverrides:\n  js-yaml: 3.15.1\n'
  const withMajor4 = setWorkspaceOverride(lowerUnscoped, 'js-yaml', '4.3.2')
  const keys = Object.keys(YAML.parse(withMajor4).overrides)
  assert.deepEqual(keys, ['js-yaml@^4', 'js-yaml'])
  assert.equal(YAML.parse(withMajor4).overrides['js-yaml@^4'], '4.3.2')
  assert.equal(String(YAML.parse(withMajor4).overrides['js-yaml']), '3.15.1')
})

test('isLockfilePatched verifies exact package resolution in lockfile packages section', () => {
  const unpatched = [
    "lockfileVersion: '9.0'",
    'overrides:',
    '  seroval: 1.5.5',
    'packages:',
    '  my-seroval@1.5.5:',
    '    resolution: {}',
    '  seroval@1.5.4:',
    '    resolution: {}',
    'snapshots:',
    '  seroval@1.5.4: {}',
  ].join('\n')
  assert.equal(isLockfilePatched(unpatched, 'seroval', '1.5.5'), false)

  const patched = unpatched.replace('  seroval@1.5.4:', '  seroval@1.5.5:')
  assert.equal(isLockfilePatched(patched, 'seroval', '1.5.5'), true)

  const newerPatch = unpatched.replace('  seroval@1.5.4:', '  seroval@1.5.6:')
  assert.equal(isLockfilePatched(newerPatch, 'seroval', '1.5.5'), true)

  const prerelease = unpatched.replace('  seroval@1.5.4:', '  seroval@1.5.5-rc.1:')
  assert.equal(isLockfilePatched(prerelease, 'seroval', '1.5.5'), false)

  const partialPatch = [
    'packages:',
    '  seroval@1.5.4:',
    '    resolution: {}',
    '  seroval@1.5.5:',
    '    resolution: {}',
  ].join('\n')
  assert.equal(isLockfilePatched(partialPatch, 'seroval', '1.5.5'), false)

  const multiMajor = [
    'packages:',
    '  js-yaml@3.15.2:',
    '    resolution: {}',
    '  js-yaml@4.3.2:',
    '    resolution: {}',
    "  '@scope/pkg@2.0.1':",
    '    resolution: {}',
  ].join('\n')
  assert.equal(isLockfilePatched(multiMajor, 'js-yaml', '4.3.2'), true)
  assert.equal(isLockfilePatched(multiMajor, 'js-yaml', '4.3.3'), false)
  assert.equal(isLockfilePatched(multiMajor, '@scope/pkg', '2.0.1'), true)
  assert.equal(isLockfilePatched(multiMajor, 'missing', '1.0.0'), false)
})

test('isLockfilePatched treats higher-major-only resolutions as patched and rejects lower-major leftovers', () => {
  const onlyHigherMajor = [
    'packages:',
    '  js-yaml@4.3.2:',
    '    resolution: {}',
    '  js-yaml@5.0.0:',
    '    resolution: {}',
  ].join('\n')
  assert.equal(isLockfilePatched(onlyHigherMajor, 'js-yaml', '3.15.2'), true)

  const onlyLowerMajor = ['packages:', '  js-yaml@2.1.0:', '    resolution: {}'].join('\n')
  assert.equal(isLockfilePatched(onlyLowerMajor, 'js-yaml', '3.15.2'), false)

  const mixedLowerAndHigher = [
    'packages:',
    '  js-yaml@2.1.0:',
    '    resolution: {}',
    '  js-yaml@4.3.2:',
    '    resolution: {}',
  ].join('\n')
  assert.equal(isLockfilePatched(mixedLowerAndHigher, 'js-yaml', '3.15.2'), false)

  const unpatchedSameAndHigher = [
    'packages:',
    '  js-yaml@3.15.1:',
    '    resolution: {}',
    '  js-yaml@4.3.2:',
    '    resolution: {}',
  ].join('\n')
  assert.equal(isLockfilePatched(unpatchedSameAndHigher, 'js-yaml', '3.15.2'), false)
})

test('runCli set-override and lockfile-patched dispatch cleanly', () => {
  const files = {
    'pnpm-workspace.yaml': 'packages:\n  - "."\noverrides:\n  js-yaml: 4.3.1\n',
    'pnpm-lock.yaml': 'packages:\n  seroval@1.5.5:\n    resolution: {}\n',
  }
  const out = runCli(['set-override', 'pnpm-workspace.yaml', 'seroval', '1.5.5'], {
    readFile: (f) => files[f],
    writeFile: (f, content) => {
      files[f] = content
    },
  })
  assert.equal(out, 'ok')
  assert.equal(YAML.parse(files['pnpm-workspace.yaml']).overrides['seroval@^1'], '1.5.5')

  assert.equal(
    runCli(['lockfile-patched', 'pnpm-lock.yaml', 'seroval', '1.5.5'], {
      readFile: (f) => files[f],
    }),
    'true',
  )
  assert.equal(
    runCli(['lockfile-patched', 'pnpm-lock.yaml', 'seroval', '1.5.6'], {
      readFile: (f) => files[f],
    }),
    'false',
  )
})

test('listWorkspacePackageJsons resolves standalone services/docs and root workspace members', () => {
  const prevCwd = process.cwd()
  process.chdir(repoRoot)
  try {
    assert.deepEqual(listWorkspacePackageJsons('services/docs'), ['services/docs/package.json'])
    const rootPkgs = listWorkspacePackageJsons('.')
    assert.ok(rootPkgs.includes('package.json'))
    assert.ok(rootPkgs.includes('services/web/package.json'))
    assert.ok(!rootPkgs.includes('services/docs/package.json'))
  } finally {
    process.chdir(prevCwd)
  }
})

test('isDirectDependency handles relative subdir paths, workspace members, and ignores peerDependencies', () => {
  const prevCwd = process.cwd()
  process.chdir(repoRoot)
  try {
    // Relative path without leading ./ used to fail CommonJS require() with MODULE_NOT_FOUND.
    assert.equal(isDirectDependency('services/docs', '@docusaurus/core'), true)
    assert.equal(isDirectDependency('services/docs', 'vitest'), true)
    assert.equal(isDirectDependency('services/docs', 'js-yaml'), false)

    // Root workspace covers both root and member package.json files.
    assert.equal(isDirectDependency('.', 'prettier'), true)
    assert.equal(isDirectDependency('.', 'react'), true)
    assert.equal(isDirectDependency('.', 'seroval'), false)
  } finally {
    process.chdir(prevCwd)
  }

  // Synthetic check for dependencies/devDependencies/optionalDependencies vs peerDependencies.
  const rootAbs = path.resolve('virtual-ws')
  const files = {
    [path.join(rootAbs, 'package.json')]: JSON.stringify({
      dependencies: { a: '^1.0.0' },
      devDependencies: { b: '^1.0.0' },
      optionalDependencies: { c: '^1.0.0' },
      peerDependencies: { d: '^1.0.0' },
    }),
  }
  const deps = {
    readFile: (f) => {
      if (!(f in files)) throw new Error(`ENOENT: ${f}`)
      return files[f]
    },
    exists: (f) => f in files,
  }
  assert.equal(isDirectDependency('virtual-ws', 'a', deps), true)
  assert.equal(isDirectDependency('virtual-ws', 'b', deps), true)
  assert.equal(isDirectDependency('virtual-ws', 'c', deps), true)
  assert.equal(isDirectDependency('virtual-ws', 'd', deps), false)
  assert.throws(() => isDirectDependency('missing-dir', 'a', deps))
})

test('isDirectDependency rejects cross-major or downward targets so transitive alerts cannot downgrade direct deps', () => {
  const rootAbs = path.resolve('virtual-major-ws')
  const files = {
    [path.join(rootAbs, 'pnpm-workspace.yaml')]: 'packages:\n  - "."\n  - "apps/web"\n',
    [path.join(rootAbs, 'package.json')]: JSON.stringify({
      dependencies: { clsx: '^2.1.0', mixed: '^1.2.0', proto: 'workspace:*' },
      devDependencies: { typescript: '~6.0.3', '@types/node': '^26.6.11', vite: '8.4.1' },
    }),
    [path.join(rootAbs, 'apps/web/package.json')]: JSON.stringify({
      dependencies: { mixed: '^2.0.0' },
      devDependencies: { typescript: '~6.0.3' },
    }),
  }
  const deps = {
    readFile: (f) => {
      if (!(f in files)) throw new Error(`ENOENT: ${f}`)
      return files[f]
    },
    exists: (f) => f in files,
  }

  // Older-major transitive alerts do not match newer direct majors.
  assert.equal(
    isDirectDependency('virtual-major-ws', 'clsx', { ...deps, fixedVersion: '1.2.2' }),
    false,
  )
  assert.equal(
    isDirectDependency('virtual-major-ws', 'typescript', { ...deps, fixedVersion: '5.4.6' }),
    false,
  )
  assert.equal(
    isDirectDependency('virtual-major-ws', '@types/node', { ...deps, fixedVersion: '24.13.4' }),
    false,
  )

  // Same-major upward (or equal) targets match.
  assert.equal(
    isDirectDependency('virtual-major-ws', 'clsx', { ...deps, fixedVersion: '2.1.1' }),
    true,
  )
  assert.equal(
    isDirectDependency('virtual-major-ws', 'typescript', { ...deps, fixedVersion: '6.0.4' }),
    true,
  )
  assert.equal(
    isDirectDependency('virtual-major-ws', 'vite', { ...deps, fixedVersion: '8.4.2' }),
    true,
  )

  // Same-major downward targets are rejected to avoid downgrading package.json.
  assert.equal(
    isDirectDependency('virtual-major-ws', 'vite', { ...deps, fixedVersion: '8.4.0' }),
    false,
  )

  // Mixed majors across workspace members or non-semver specs fall back to overrides.
  assert.equal(
    isDirectDependency('virtual-major-ws', 'mixed', { ...deps, fixedVersion: '1.2.5' }),
    false,
  )
  assert.equal(
    isDirectDependency('virtual-major-ws', 'proto', { ...deps, fixedVersion: '1.0.1' }),
    false,
  )

  // CLI is-direct forwards the optional fixedVersion argument.
  assert.equal(runCli(['is-direct', 'virtual-major-ws', 'clsx', '1.2.2'], deps), '0')
  assert.equal(runCli(['is-direct', 'virtual-major-ws', 'clsx', '2.1.1'], deps), '1')
})

test('decideBumpAction skips already-patched direct deps before attempting a direct update', () => {
  const rootAbs = path.resolve('virtual-bump-ws')
  const files = {
    [path.join(rootAbs, 'package.json')]: JSON.stringify({
      dependencies: { clsx: '^2.1.0', vite: '^8.4.0' },
    }),
    'pnpm-lock.yaml': [
      'packages:',
      '  clsx@1.2.1:',
      '    resolution: {}',
      '  clsx@2.1.1:',
      '    resolution: {}',
      '  js-yaml@4.3.2:',
      '    resolution: {}',
      '  vite@8.4.1:',
      '    resolution: {}',
    ].join('\n'),
  }
  const deps = {
    readFile: (f) => {
      if (!(f in files)) throw new Error(`ENOENT: ${f}`)
      return files[f]
    },
    exists: (f) => f in files,
  }

  // First alert for direct dep vite@8.4.3 updates directly.
  assert.equal(
    decideBumpAction(files['pnpm-lock.yaml'], 'virtual-bump-ws', 'vite', '8.4.3', deps),
    'direct',
  )
  // After iteration 1 updates the lockfile to 8.4.3, a second alert for vite@8.4.2 skips
  // even though package.json still has ^8.4.0 (preventing a downgrade via pnpm update -r).
  files['pnpm-lock.yaml'] = files['pnpm-lock.yaml'].replace('  vite@8.4.1:', '  vite@8.4.3:')
  assert.equal(
    decideBumpAction(files['pnpm-lock.yaml'], 'virtual-bump-ws', 'vite', '8.4.2', deps),
    'skip',
  )
  assert.equal(
    runCli(['bump-action', 'pnpm-lock.yaml', 'virtual-bump-ws', 'vite', '8.4.2'], deps),
    'skip',
  )

  // Transitive older-major alert alongside a newer direct major falls back to override.
  assert.equal(
    runCli(['bump-action', 'pnpm-lock.yaml', 'virtual-bump-ws', 'clsx', '1.2.2'], deps),
    'override',
  )

  // Higher-major-only lockfile skips instead of downgrading.
  assert.equal(
    runCli(['bump-action', 'pnpm-lock.yaml', 'virtual-bump-ws', 'js-yaml', '3.15.2'], deps),
    'skip',
  )
})

test('CLI is-direct and workspace-package-jsons work from repo root with relative services/docs path', () => {
  const directRes = spawnSync(
    process.execPath,
    [cliPath, 'is-direct', 'services/docs', '@docusaurus/core'],
    { cwd: repoRoot, encoding: 'utf8' },
  )
  assert.equal(directRes.status, 0, directRes.stderr)
  assert.equal(directRes.stdout.trim(), '1')

  const transRes = spawnSync(process.execPath, [cliPath, 'is-direct', 'services/docs', 'js-yaml'], {
    cwd: repoRoot,
    encoding: 'utf8',
  })
  assert.equal(transRes.status, 0, transRes.stderr)
  assert.equal(transRes.stdout.trim(), '0')

  const listRes = spawnSync(
    process.execPath,
    [cliPath, 'workspace-package-jsons', 'services/docs'],
    { cwd: repoRoot, encoding: 'utf8' },
  )
  assert.equal(listRes.status, 0, listRes.stderr)
  assert.equal(listRes.stdout.trim(), 'services/docs/package.json')

  const missingRes = spawnSync(
    process.execPath,
    [cliPath, 'is-direct', 'services/does-not-exist', 'react'],
    { cwd: repoRoot, encoding: 'utf8' },
  )
  assert.notEqual(missingRes.status, 0)
})
