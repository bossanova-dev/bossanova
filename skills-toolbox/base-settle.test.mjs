import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { tempDir } from '../scripts/test-infra/test-tmpdir.mjs'
import {
  MERGE_TREE_CLEAN,
  MERGE_TREE_CONFLICTS,
  UNEVALUATED,
  runGit as realGit,
} from './base-drift.mjs'
import { SETTLE_USAGE, formatSettleNote, runSettleCli, settle } from './base-settle.mjs'

const POST_REBASE_AUDIT = fileURLToPath(new URL('./post-rebase-audit.mjs', import.meta.url))
const BASE_REF = 'refs/remotes/origin/main'

const GIT_ENV = {
  ...process.env,
  GIT_AUTHOR_NAME: 'Settle Test',
  GIT_AUTHOR_EMAIL: 'settle@example.invalid',
  GIT_COMMITTER_NAME: 'Settle Test',
  GIT_COMMITTER_EMAIL: 'settle@example.invalid',
  GIT_CONFIG_GLOBAL: '/dev/null',
  GIT_CONFIG_SYSTEM: '/dev/null',
}

const CLEAN_BASE_BODY = 'line 1\nline 2\nline 3\nline 4\nline 5\n'
const CLEAN_BRANCH_EDIT = 'branch header\nline 1\nline 2\nline 3\nline 4\nline 5\n'
const CLEAN_BASE_EDIT = 'line 1\nline 2\nline 3\nline 4\nline 5\nbase footer\n'

function git(cwd, args) {
  const res = spawnSync('git', args, { cwd, encoding: 'utf8', env: GIT_ENV })
  assert.equal(res.status, 0, `git ${args.join(' ')} failed: ${res.stderr}`)
  return res.stdout
}

function writeFiles(dir, files) {
  for (const [file, body] of Object.entries(files)) {
    const full = path.join(dir, file)
    fs.mkdirSync(path.dirname(full), { recursive: true })
    fs.writeFileSync(full, body)
  }
}

function commit(dir, message) {
  git(dir, ['add', '-A'])
  git(dir, ['commit', '-q', '-m', message])
}

function makeRepo(t, { initial = {}, branchFiles = {}, baseCommits = [] } = {}) {
  const dir = tempDir('base-settle-', t)
  git(dir, ['init', '-q', '-b', 'main'])
  git(dir, ['config', 'commit.gpgsign', 'false'])
  writeFiles(dir, {
    'shared.txt': CLEAN_BASE_BODY,
    'branch-only.txt': 'original\n',
    'base-only.txt': 'original\n',
    ...initial,
  })
  commit(dir, 'fork point')

  git(dir, ['checkout', '-q', '-b', 'work'])
  if (Object.keys(branchFiles).length > 0) {
    writeFiles(dir, branchFiles)
    commit(dir, 'branch work')
  }

  git(dir, ['checkout', '-q', 'main'])
  for (const { files, message } of baseCommits) {
    writeFiles(dir, files)
    commit(dir, message)
  }
  const baseTip = git(dir, ['rev-parse', 'HEAD']).trim()
  git(dir, ['update-ref', BASE_REF, baseTip])
  git(dir, ['checkout', '-q', 'work'])
  git(dir, ['branch', '-q', '-D', 'main'])
  return { dir, baseTip }
}

function runCli(args) {
  return spawnSync(process.execPath, [POST_REBASE_AUDIT, ...args], {
    encoding: 'utf8',
    env: GIT_ENV,
  })
}

test('1. base unchanged: proceed / base-unchanged and CLI exits 0', (t) => {
  const { dir } = makeRepo(t, {
    branchFiles: { 'branch-only.txt': 'branch edit\n' },
  })
  const report = settle({ repo: dir, base: BASE_REF })
  assert.equal(report.nextAction, 'proceed')
  assert.equal(report.reason, 'base-unchanged')
  assert.equal(report.behind, 0)
  assert.deepEqual(report.generatedOverlap, [])
  assert.match(formatSettleNote(report), /Next: proceed \(base-unchanged\)\.$/)

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF])
  assert.equal(res.status, 0, res.stderr)
  assert.equal(res.stdout.trimEnd().split('\n').length, 1)
  const parsed = JSON.parse(res.stdout)
  assert.equal(parsed.nextAction, 'proceed')
  assert.equal(parsed.reason, 'base-unchanged')
  assert.equal(parsed.behind, 0)
  assert.deepEqual(parsed.generatedOverlap, [])
  assert.match(res.stderr.trim(), /Next: proceed \(base-unchanged\)\.$/)
})

test('2. base moved on other paths: proceed / base-moved-disjoint with behind count', (t) => {
  const { dir } = makeRepo(t, {
    branchFiles: { 'branch-only.txt': 'branch edit\n' },
    baseCommits: [
      { files: { 'base-only.txt': 'base step 1\n' }, message: 'base commit 1 (#101)' },
      { files: { 'base-extra.txt': 'base step 2\n' }, message: 'base commit 2 (#102)' },
    ],
  })
  const report = settle({ repo: dir, base: BASE_REF })
  assert.equal(report.nextAction, 'proceed')
  assert.equal(report.reason, 'base-moved-disjoint')
  assert.equal(report.behind, 2)
  assert.deepEqual(report.intersection, [])
  assert.deepEqual(report.generatedOverlap, [])

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF])
  assert.equal(res.status, 0, res.stderr)
  const parsed = JSON.parse(res.stdout)
  assert.equal(parsed.nextAction, 'proceed')
  assert.equal(parsed.reason, 'base-moved-disjoint')
  assert.equal(parsed.behind, 2)
})

test('3. base moved with a textual conflict: rebase / conflicts and CLI exits 3', (t) => {
  const { dir } = makeRepo(t, {
    branchFiles: { 'shared.txt': 'branch rewrote everything\n' },
    baseCommits: [
      {
        files: { 'shared.txt': 'base rewrote everything\n' },
        message: 'base conflicting change (#201)',
      },
    ],
  })
  const report = settle({ repo: dir, base: BASE_REF })
  assert.equal(report.nextAction, 'rebase')
  assert.equal(report.reason, 'conflicts')
  assert.equal(report.mergeTree, MERGE_TREE_CONFLICTS)
  assert.deepEqual(report.conflictPaths, ['shared.txt'])
  assert.deepEqual(report.generatedOverlap, [])

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF])
  assert.equal(res.status, 3, res.stderr)
  const parsed = JSON.parse(res.stdout)
  assert.equal(parsed.nextAction, 'rebase')
  assert.equal(parsed.reason, 'conflicts')
  assert.deepEqual(parsed.conflictPaths, ['shared.txt'])
  assert.match(res.stderr.trim(), /Next: rebase \(conflicts\)\.$/)
})

test('4. generated overlap declared by base config with generatedChecks: rebase / generated-overlap', (t) => {
  const baseConfig = JSON.stringify({
    verifyDefaults: {
      generatedPaths: ['gen/**'],
      generatedChecks: ['verify-generated'],
    },
  })
  const { dir } = makeRepo(t, {
    initial: {
      '.boss-skills.json': baseConfig,
      'gen/x': CLEAN_BASE_BODY,
    },
    branchFiles: {
      'gen/x': CLEAN_BRANCH_EDIT,
    },
    baseCommits: [
      {
        files: { 'gen/x': CLEAN_BASE_EDIT },
        message: 'chore: regenerate output (#301)',
      },
    ],
  })
  const report = settle({ repo: dir, base: BASE_REF })
  assert.equal(report.mergeTree, MERGE_TREE_CLEAN)
  assert.equal(report.nextAction, 'rebase')
  assert.equal(report.reason, 'generated-overlap')
  assert.deepEqual(report.intersection, ['gen/x'])
  assert.deepEqual(report.generatedOverlap, ['gen/x'])

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF])
  assert.equal(res.status, 3, res.stderr)
  const parsed = JSON.parse(res.stdout)
  assert.equal(parsed.nextAction, 'rebase')
  assert.equal(parsed.reason, 'generated-overlap')
  assert.deepEqual(parsed.generatedOverlap, ['gen/x'])
  assert.match(res.stderr.trim(), /Next: rebase \(generated-overlap\)\.$/)
})

test('5. generatedPaths without generatedChecks matches nothing: proceed / base-moved-clean-overlap', (t) => {
  const unprovedConfig = JSON.stringify({
    verifyDefaults: {
      generatedPaths: ['gen/**'],
    },
  })
  const { dir } = makeRepo(t, {
    initial: {
      '.boss-skills.json': unprovedConfig,
      'gen/x': CLEAN_BASE_BODY,
    },
    branchFiles: {
      'gen/x': CLEAN_BRANCH_EDIT,
    },
    baseCommits: [
      {
        files: { 'gen/x': CLEAN_BASE_EDIT },
        message: 'chore: update gen/x (#302)',
      },
    ],
  })
  const report = settle({ repo: dir, base: BASE_REF })
  assert.equal(report.mergeTree, MERGE_TREE_CLEAN)
  assert.equal(report.nextAction, 'proceed')
  assert.equal(report.reason, 'base-moved-clean-overlap')
  assert.deepEqual(report.intersection, ['gen/x'])
  assert.deepEqual(report.generatedOverlap, [])

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF])
  assert.equal(res.status, 0, res.stderr)
})

test('6. branch widens generatedPaths while base config does not: read from base, not branch', (t) => {
  const baseConfig = JSON.stringify({
    verifyDefaults: {
      generatedPaths: ['other/**'],
      generatedChecks: ['verify-generated'],
    },
  })
  const branchConfig = JSON.stringify({
    verifyDefaults: {
      generatedPaths: ['gen/**', 'other/**'],
      generatedChecks: ['verify-generated'],
    },
  })
  const { dir } = makeRepo(t, {
    initial: {
      '.boss-skills.json': baseConfig,
      'gen/x': CLEAN_BASE_BODY,
    },
    branchFiles: {
      '.boss-skills.json': branchConfig,
      'gen/x': CLEAN_BRANCH_EDIT,
    },
    baseCommits: [
      {
        files: { 'gen/x': CLEAN_BASE_EDIT },
        message: 'chore: update gen/x on base (#303)',
      },
    ],
  })
  const report = settle({ repo: dir, base: BASE_REF })
  assert.equal(report.mergeTree, MERGE_TREE_CLEAN)
  assert.equal(report.nextAction, 'proceed')
  assert.equal(report.reason, 'base-moved-clean-overlap')
  assert.deepEqual(report.intersection, ['gen/x'])
  assert.deepEqual(report.generatedOverlap, [])
})

test('7. clean non-generated overlap: proceed / base-moved-clean-overlap with intersection', (t) => {
  const { dir } = makeRepo(t, {
    branchFiles: { 'shared.txt': CLEAN_BRANCH_EDIT },
    baseCommits: [
      {
        files: { 'shared.txt': CLEAN_BASE_EDIT },
        message: 'feat: append to shared (#401)',
      },
    ],
  })
  const report = settle({ repo: dir, base: BASE_REF })
  assert.equal(report.mergeTree, MERGE_TREE_CLEAN)
  assert.equal(report.nextAction, 'proceed')
  assert.equal(report.reason, 'base-moved-clean-overlap')
  assert.deepEqual(report.intersection, ['shared.txt'])
  assert.deepEqual(report.generatedOverlap, [])

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF])
  assert.equal(res.status, 0, res.stderr)
  const parsed = JSON.parse(res.stdout)
  assert.equal(parsed.nextAction, 'proceed')
  assert.equal(parsed.reason, 'base-moved-clean-overlap')
  assert.deepEqual(parsed.intersection, ['shared.txt'])
})

test('8. fetchFailed: unevaluated / fetch-failed, CLI exits 1, never proceed', (t) => {
  const { dir } = makeRepo(t, {
    branchFiles: { 'branch-only.txt': 'branch edit\n' },
  })
  assert.equal(settle({ repo: dir, base: BASE_REF }).nextAction, 'proceed')

  const report = settle({ repo: dir, base: BASE_REF, fetchFailed: true })
  assert.equal(report.nextAction, 'unevaluated')
  assert.notEqual(report.nextAction, 'proceed')
  assert.equal(report.reason, 'fetch-failed')
  assert.equal(report.fetchFailed, true)
  assert.deepEqual(report.generatedOverlap, [])

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF, '--fetch-failed'])
  assert.equal(res.status, 1, res.stderr)
  const parsed = JSON.parse(res.stdout)
  assert.equal(parsed.nextAction, 'unevaluated')
  assert.equal(parsed.reason, 'fetch-failed')
  assert.match(res.stderr.trim(), /Next: unevaluated \(fetch-failed\)\.$/)
})

test('9. unresolvable --base: unevaluated / behind-unreadable and CLI exits 1', (t) => {
  const { dir } = makeRepo(t, {
    branchFiles: { 'branch-only.txt': 'branch edit\n' },
  })
  const missing = 'refs/remotes/origin/absent'
  const report = settle({ repo: dir, base: missing })
  assert.equal(report.nextAction, 'unevaluated')
  assert.equal(report.reason, 'behind-unreadable')
  assert.equal(report.behind, UNEVALUATED)
  assert.deepEqual(report.generatedOverlap, [])

  const res = runCli(['settle', '--repo', dir, '--base', missing])
  assert.equal(res.status, 1, res.stderr)
  const parsed = JSON.parse(res.stdout)
  assert.equal(parsed.nextAction, 'unevaluated')
  assert.equal(parsed.reason, 'behind-unreadable')
})

test('10. injected run where merge-tree exits 129 on overlap: unevaluated / merge-tree-unevaluated', (t) => {
  const { dir } = makeRepo(t, {
    branchFiles: { 'shared.txt': CLEAN_BRANCH_EDIT },
    baseCommits: [
      {
        files: { 'shared.txt': CLEAN_BASE_EDIT },
        message: 'feat: overlap (#501)',
      },
    ],
  })
  const run = (repo, args) => {
    if (args[0] === 'merge-tree') {
      return { status: 129, stdout: '', stderr: "error: unknown option `write-tree'" }
    }
    return realGit(repo, args)
  }
  const report = settle({ repo: dir, base: BASE_REF, run })
  assert.equal(report.mergeTree, UNEVALUATED)
  assert.equal(report.nextAction, 'unevaluated')
  assert.equal(report.reason, 'merge-tree-unevaluated')
  assert.deepEqual(report.generatedOverlap, [])
})

test('11. CLI usage errors exit 2 and --help lists settle', (t) => {
  const { dir } = makeRepo(t)
  assert.match(SETTLE_USAGE, /settle --base <ref>/)

  const badFlag = runCli(['settle', '--repo', dir, '--base', BASE_REF, '--unknown-flag'])
  assert.equal(badFlag.status, 2)
  assert.equal(badFlag.stdout, '')
  assert.match(badFlag.stderr, /settle --base <ref>/)

  const checkOnlyFlag = runCli([
    'settle',
    '--repo',
    dir,
    '--base',
    BASE_REF,
    '--pre-rebase-head',
    'HEAD',
  ])
  assert.equal(checkOnlyFlag.status, 2)
  assert.equal(checkOnlyFlag.stdout, '')
  assert.match(checkOnlyFlag.stderr, /settle --base <ref>/)

  const missingBase = runCli(['settle', '--repo', dir])
  assert.equal(missingBase.status, 2)
  assert.equal(missingBase.stdout, '')
  assert.match(missingBase.stderr, /--base/)

  let out = ''
  let err = ''
  const code = runSettleCli(['--pre-rebase-head', 'HEAD', '--base', BASE_REF], {
    stdout: { write: (s) => (out += s) },
    stderr: { write: (s) => (err += s) },
  })
  assert.equal(code, 2)
  assert.equal(out, '')
  assert.match(err, /settle --base <ref>/)

  const help = runCli(['--help'])
  assert.equal(help.status, 0, help.stderr)
  assert.equal(help.stderr, '')
  assert.match(help.stdout, /settle --base <ref>/)
  assert.match(help.stdout, /check --pre-rebase-head <sha> --base <ref>/)
})

test('12. large settle report flushes completely over piped stdout without truncation', (t) => {
  const { dir, baseTip } = makeRepo(t, {
    branchFiles: { 'shared.txt': 'branch rewrote everything\n' },
    baseCommits: [
      {
        files: { 'shared.txt': 'base rewrote everything\n' },
        message: 'base conflicting change (#601)',
      },
    ],
  })
  const existingTree = git(dir, ['ls-tree', baseTip])
  const blobOid = existingTree.trim().split('\n')[0].split(/\s+/)[2]
  const extraEntries = Array.from(
    { length: 4000 },
    (_, i) =>
      `100644 blob ${blobOid}\tbase-change-long-filename-to-exceed-pipe-buffer-${String(i).padStart(4, '0')}.txt`,
  )
  const mktree = spawnSync('git', ['mktree'], {
    cwd: dir,
    encoding: 'utf8',
    env: GIT_ENV,
    input: `${existingTree.trimEnd()}\n${extraEntries.join('\n')}\n`,
  })
  assert.equal(mktree.status, 0, mktree.stderr)
  const newBase = git(dir, [
    'commit-tree',
    mktree.stdout.trim(),
    '-p',
    baseTip,
    '-m',
    'base bulk change (#602)',
  ]).trim()
  git(dir, ['update-ref', BASE_REF, newBase])

  const res = runCli(['settle', '--repo', dir, '--base', BASE_REF])
  assert.equal(res.status, 3, res.stderr)
  const parsed = JSON.parse(res.stdout)
  assert.ok(Buffer.byteLength(res.stdout, 'utf8') > 128 * 1024)
  assert.equal(parsed.nextAction, 'rebase')
  assert.equal(parsed.reason, 'conflicts')
  assert.equal(parsed.behind, 2)
  assert.equal(parsed.basePaths.length, 4001)
  assert.deepEqual(parsed.conflictPaths, ['shared.txt'])
  assert.deepEqual(parsed.generatedOverlap, [])
})
