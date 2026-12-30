import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'

import { VERDICTS, reconcileHead } from './head-reconcile.mjs'

const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'head-reconcile-test-'))
const gitConfig = path.join(scratch, 'gitconfig')
fs.writeFileSync(
  gitConfig,
  '[user]\n\tname = t\n\temail = t@example.com\n[commit]\n\tgpgsign = false\n[init]\n\tdefaultBranch = main\n',
)
process.env.GIT_CONFIG_GLOBAL = gitConfig
process.env.GIT_CONFIG_NOSYSTEM = '1'
test.after(() => fs.rmSync(scratch, { recursive: true, force: true, maxRetries: 5 }))

function git(cwd, ...args) {
  const r = spawnSync('git', ['-c', 'commit.gpgsign=false', '-C', cwd, ...args], {
    encoding: 'utf8',
  })
  assert.equal(r.status, 0, `git ${args.join(' ')}: ${r.stderr}`)
  return r.stdout.trim()
}

function gitEnv(cwd, env, ...args) {
  const r = spawnSync('git', ['-c', 'commit.gpgsign=false', '-C', cwd, ...args], {
    encoding: 'utf8',
    env: { ...process.env, ...env },
  })
  assert.equal(r.status, 0, `git ${args.join(' ')}: ${r.stderr}`)
  return r.stdout.trim()
}

function write(dir, file, body) {
  fs.mkdirSync(path.dirname(path.join(dir, file)), { recursive: true })
  fs.writeFileSync(path.join(dir, file), body)
}

function commit(dir, file, body, msg, env = {}) {
  write(dir, file, body)
  git(dir, 'add', file)
  gitEnv(dir, env, 'commit', '-q', '-m', msg)
  return git(dir, 'rev-parse', 'HEAD')
}

function backupRefs(dir) {
  const out = git(dir, 'for-each-ref', '--format=%(refname) %(objectname)', 'refs/boss-repair')
  return out ? out.split('\n') : []
}

function world() {
  const root = fs.mkdtempSync(path.join(scratch, 'w-'))
  const remote = path.join(root, 'remote.git')
  const session = path.join(root, 'session')
  const other = path.join(root, 'other')
  git(root, 'init', '-q', '--bare', remote)
  git(root, 'clone', '--no-local', '-q', remote, session)
  commit(session, 'go.work.sum', 'h1\n', 'base')
  commit(session, 'shared.txt', 'one\n', 'shared')
  git(session, 'push', '-q', 'origin', 'main')
  git(session, 'checkout', '-q', '-b', 'feat')
  const oldHead = commit(session, 'feat.txt', 'feat-1\n', 'feat work')
  git(session, 'push', '-q', '-u', 'origin', 'feat')
  git(root, 'clone', '--no-local', '-q', '-b', 'feat', remote, other)
  return { root, remote, session, other, oldHead }
}

test('additive human push replays local repair commit with its original author', () => {
  const w = world()
  const humanHead = commit(w.other, 'human.txt', 'from human\n', 'human follow-up', {
    GIT_AUTHOR_NAME: 'Human Dev',
    GIT_AUTHOR_EMAIL: 'human@example.com',
  })
  git(w.other, 'push', '-q', 'origin', 'feat')

  const repairSha = commit(w.session, 'repair.txt', 'fixed\n', 'repair: fix check', {
    GIT_AUTHOR_NAME: 'Repair Bot',
    GIT_AUTHOR_EMAIL: 'bot@example.com',
  })

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 42,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.equal(r.previousHead, repairSha)
  assert.deepEqual(r.kept, [repairSha])
  assert.deepEqual(r.dropped, [])
  assert.equal(r.backupRef, `refs/boss-repair/pr-42/pre-reconcile-${repairSha.slice(0, 12)}`)
  assert.equal(git(w.session, 'rev-parse', r.backupRef), repairSha)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), r.localHead)
  assert.equal(git(w.session, 'rev-parse', 'HEAD^'), humanHead)
  assert.equal(
    git(w.session, 'log', '-1', '--format=%an|%ae|%s', 'HEAD'),
    'Repair Bot|bot@example.com|repair: fix check',
  )
  assert.equal(fs.readFileSync(path.join(w.session, 'human.txt'), 'utf8'), 'from human\n')
  assert.equal(fs.readFileSync(path.join(w.session, 'repair.txt'), 'utf8'), 'fixed\n')
})

test('redundant human push drops patch-equivalent local commit and lands on fresh head', () => {
  const w = world()
  const humanHead = commit(w.other, 'fix.txt', 'same fix\n', 'human fix', {
    GIT_AUTHOR_NAME: 'Human Dev',
    GIT_AUTHOR_EMAIL: 'human@example.com',
    GIT_COMMITTER_DATE: '2026-01-01T00:00:01Z',
  })
  git(w.other, 'push', '-q', 'origin', 'feat')

  const repairSha = commit(w.session, 'fix.txt', 'same fix\n', 'repair fix', {
    GIT_COMMITTER_DATE: '2026-01-01T00:00:02Z',
  })

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 77,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.equal(r.previousHead, repairSha)
  assert.equal(r.localHead, humanHead)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), humanHead)
  assert.deepEqual(r.kept, [])
  assert.deepEqual(r.dropped, [{ sha: repairSha, why: 'patch-equivalent' }])
  assert.equal(r.backupRef, `refs/boss-repair/pr-77/pre-reconcile-${repairSha.slice(0, 12)}`)
  assert.equal(git(w.session, 'rev-parse', r.backupRef), repairSha)
})

test('same content in a different patch drops local commit as empty', () => {
  const w = world()
  write(w.other, 'fix.txt', 'same content\n')
  write(w.other, 'notes.txt', 'extra human change\n')
  git(w.other, 'add', 'fix.txt', 'notes.txt')
  git(w.other, 'commit', '-q', '-m', 'human bundled fix')
  const humanHead = git(w.other, 'rev-parse', 'HEAD')
  git(w.other, 'push', '-q', 'origin', 'feat')

  const repairSha = commit(w.session, 'fix.txt', 'same content\n', 'repair only fix.txt')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 88,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.equal(r.localHead, humanHead)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), humanHead)
  assert.deepEqual(r.kept, [])
  assert.deepEqual(r.dropped, [{ sha: repairSha, why: 'empty' }])
  assert.equal(git(w.session, 'rev-parse', r.backupRef), repairSha)
})

test('dependabot force push rebases PR onto advanced main and replays only the repair commit', () => {
  const w = world()
  git(w.other, 'checkout', '-q', 'main')
  commit(w.other, 'main-only.txt', 'advanced main\n', 'main advances')
  git(w.other, 'push', '-q', 'origin', 'main')
  git(w.other, 'checkout', '-q', 'feat')
  git(w.other, 'rebase', '-q', 'main')
  const depHead = git(w.other, 'rev-parse', 'HEAD')
  git(w.other, 'push', '-q', '--force', 'origin', 'feat')

  const repairSha = commit(w.session, 'repair.txt', 'repair work\n', 'repair: lint fix')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: depHead,
    leaseHead: w.oldHead,
    pr: 91,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.deepEqual(r.kept, [repairSha])
  assert.deepEqual(r.dropped, [])
  assert.equal(git(w.session, 'rev-parse', 'HEAD^'), depHead)
  assert.equal(fs.readFileSync(path.join(w.session, 'main-only.txt'), 'utf8'), 'advanced main\n')
  assert.equal(fs.readFileSync(path.join(w.session, 'repair.txt'), 'utf8'), 'repair work\n')
})

test('both sides rebased matches PR commits by patch-id and keeps only the repair commit', () => {
  const w = world()
  const prCommit2 = commit(w.session, 'feat2.txt', 'feat-2\n', 'feat work 2')
  git(w.session, 'push', '-q', 'origin', 'feat')
  git(w.other, 'pull', '-q', '--ff-only', 'origin', 'feat')

  git(w.other, 'checkout', '-q', 'main')
  commit(w.other, 'main-only.txt', 'main moved\n', 'main moves')
  git(w.other, 'push', '-q', 'origin', 'main')

  git(w.other, 'checkout', '-q', 'feat')
  gitEnv(w.other, { GIT_COMMITTER_DATE: '2026-02-01T00:00:01Z' }, 'rebase', '-q', 'main')
  const remoteRebased = git(w.other, 'rev-parse', 'HEAD')
  git(w.other, 'push', '-q', '--force', 'origin', 'feat')

  git(w.session, 'fetch', '-q', 'origin', 'main')
  gitEnv(w.session, { GIT_COMMITTER_DATE: '2026-02-01T00:00:05Z' }, 'rebase', '-q', 'origin/main')
  const localPr2 = git(w.session, 'rev-parse', 'HEAD')
  const localPr1 = git(w.session, 'rev-parse', 'HEAD^')
  const repairSha = commit(w.session, 'repair.txt', 'repair after rebase\n', 'repair: tests')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: remoteRebased,
    leaseHead: prCommit2,
    pr: 92,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.deepEqual(r.kept, [repairSha])
  assert.deepEqual(r.dropped, [
    { sha: localPr1, why: 'patch-equivalent' },
    { sha: localPr2, why: 'patch-equivalent' },
  ])
  assert.equal(git(w.session, 'rev-parse', 'HEAD^'), remoteRebased)
  assert.equal(fs.readFileSync(path.join(w.session, 'repair.txt'), 'utf8'), 'repair after rebase\n')
})

test('local rebase onto advanced base with concurrent human push on old head replays only repair commits', () => {
  const w = world()
  const humanHead = commit(w.other, 'human.txt', 'from human\n', 'human follow-up on old base')
  git(w.other, 'push', '-q', 'origin', 'feat')

  git(w.other, 'checkout', '-q', 'main')
  commit(w.other, 'base-a.txt', 'main commit 1\n', 'base advance 1')
  commit(w.other, 'base-b.txt', 'main commit 2\n', 'base advance 2')
  git(w.other, 'push', '-q', 'origin', 'main')

  git(w.session, 'fetch', '-q', 'origin', 'main')
  gitEnv(w.session, { GIT_COMMITTER_DATE: '2026-02-01T00:00:05Z' }, 'rebase', '-q', 'origin/main')
  const localPr1 = git(w.session, 'rev-parse', 'HEAD')
  const repairSha = commit(w.session, 'repair.txt', 'repair only\n', 'repair: local fix')
  // Also prove it holds when the remote-tracking ref for main is absent (e.g. single-branch clone).
  git(w.session, 'update-ref', '-d', 'refs/remotes/origin/main')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    base: 'main',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 103,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.deepEqual(r.kept, [repairSha])
  assert.deepEqual(r.dropped, [{ sha: localPr1, why: 'patch-equivalent' }])
  assert.equal(git(w.session, 'rev-parse', 'HEAD^'), humanHead)
  assert.equal(fs.existsSync(path.join(w.session, 'base-a.txt')), false)
  assert.equal(fs.existsSync(path.join(w.session, 'base-b.txt')), false)
  assert.equal(fs.readFileSync(path.join(w.session, 'human.txt'), 'utf8'), 'from human\n')
  assert.equal(fs.readFileSync(path.join(w.session, 'repair.txt'), 'utf8'), 'repair only\n')
})

test('step 1 stale worktree does not replay reflog-known superseded remote commits', () => {
  const w = world()
  git(w.other, 'checkout', '-q', 'main')
  commit(w.other, 'feat.txt', 'main-version\n', 'main edits feat.txt')
  git(w.other, 'push', '-q', 'origin', 'main')
  git(w.other, 'checkout', '-q', 'feat')
  git(w.other, 'reset', '-q', '--hard', 'main')
  const resolvedHead = commit(w.other, 'feat.txt', 'main-version\nfeat-1\n', 'feat work (rebased)')
  git(w.other, 'push', '-q', '--force', 'origin', 'feat')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: resolvedHead,
    leaseHead: resolvedHead,
    pr: 93,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.equal(r.localHead, resolvedHead)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), resolvedHead)
  assert.deepEqual(r.kept, [])
  assert.deepEqual(r.dropped, [])
  assert.equal(fs.readFileSync(path.join(w.session, 'feat.txt'), 'utf8'), 'main-version\nfeat-1\n')
})

test('conflict restores HEAD byte-equal to pre-call HEAD with clean status and no in-progress op', () => {
  const w = world()
  const humanHead = commit(w.other, 'shared.txt', 'human line\n', 'human edits shared')
  git(w.other, 'push', '-q', 'origin', 'feat')

  commit(w.session, 'clean-before.txt', 'ok\n', 'clean commit before conflict')
  write(w.session, 'shared.txt', 'repair line\n')
  write(w.session, 'added-in-conflict.txt', 'temp\n')
  git(w.session, 'add', 'shared.txt', 'added-in-conflict.txt')
  git(w.session, 'commit', '-q', '-m', 'conflicting repair commit')
  const preCallHead = git(w.session, 'rev-parse', 'HEAD')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 94,
  })

  assert.equal(r.verdict, VERDICTS.CONFLICT)
  assert.equal(r.previousHead, preCallHead)
  assert.equal(r.localHead, preCallHead)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), preCallHead)
  assert.equal(git(w.session, 'ls-files', '-u'), '')
  assert.equal(git(w.session, 'status', '--porcelain'), '')
  assert.equal(fs.existsSync(path.join(w.session, '.git', 'CHERRY_PICK_HEAD')), false)
  assert.equal(fs.existsSync(path.join(w.session, '.git', 'MERGE_HEAD')), false)
  assert.equal(git(w.session, 'rev-parse', r.backupRef), preCallHead)
})

test('a rebase that was never pushed gives way to the pushed commits, unless it changed them', () => {
  const run = (resolved) => {
    const w = world()
    const lines = ['a', 'b', 'c', 'd', 'e']
    commit(w.session, 'list.txt', `${lines.join('\n')}\n`, 'list')
    git(w.session, 'push', '-q', 'origin', 'feat:main', 'feat')
    const pushed = commit(w.session, 'list.txt', 'a\nb\nc-mine\nd\ne\n', 'mine')
    git(w.session, 'push', '-q', 'origin', 'feat')
    git(w.other, 'fetch', '-q', 'origin')
    git(w.other, 'checkout', '-q', '-B', 'main', 'origin/main')
    commit(w.other, 'list.txt', 'a\nb-main\nc\nd\ne\n', 'main moves the line beside it')
    git(w.other, 'push', '-q', 'origin', 'main')
    git(w.session, 'fetch', '-q', 'origin')
    const date = git(w.session, 'log', '-1', '--format=%aI', pushed)
    git(w.session, 'reset', '-q', '--hard', 'origin/main')
    const rebased = commit(w.session, 'list.txt', resolved, 'mine', { GIT_AUTHOR_DATE: date })
    const opts = { repo: w.session, branch: 'feat', base: 'main', freshHead: pushed, pr: 42 }
    return { r: reconcileHead({ ...opts, leaseHead: pushed }), pushed, rebased, w }
  }
  const same = run('a\nb-main\nc-mine\nd\ne\n')
  assert.equal(same.r.verdict, VERDICTS.RECONCILED, same.r.reason)
  assert.equal(same.r.localHead, same.pushed)
  assert.deepEqual(same.r.dropped, [{ sha: same.rebased, why: 'patch-equivalent' }])
  assert.equal(git(same.w.session, 'rev-parse', same.r.backupRef), same.rebased)

  const more = run('a\nb-main\nc-more\nd\ne\n')
  assert.equal(more.r.verdict, VERDICTS.CONFLICT)
  assert.equal(more.r.localHead, more.rebased)
})

test('already current returns current and writes no backup ref', () => {
  const w = world()
  const localAhead = commit(w.session, 'local.txt', 'ahead\n', 'local commit ahead of fresh')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: w.oldHead,
    leaseHead: w.oldHead,
    pr: 95,
  })

  assert.equal(r.verdict, VERDICTS.CURRENT, r.reason)
  assert.equal(r.previousHead, localAhead)
  assert.equal(r.localHead, localAhead)
  assert.equal(r.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])
})

test('rewound remote head reconciles instead of returning current and drops removed commits', () => {
  const w = world()
  const removedSha = commit(w.session, 'removed.txt', 'will be rewound\n', 'commit to rewind')
  git(w.session, 'push', '-q', 'origin', 'feat')
  git(w.other, 'pull', '-q', '--ff-only', 'origin', 'feat')

  // Human rewinds remote feat back to w.oldHead.
  git(w.other, 'reset', '-q', '--hard', w.oldHead)
  git(w.other, 'push', '-q', '--force', 'origin', 'feat')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    base: 'main',
    freshHead: w.oldHead,
    leaseHead: removedSha,
    pr: 105,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.equal(r.localHead, w.oldHead)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), w.oldHead)
  assert.deepEqual(r.kept, [])
  assert.equal(fs.existsSync(path.join(w.session, 'removed.txt')), false)
  assert.equal(git(w.session, 'rev-parse', r.backupRef), removedSha)
})

test('rewound remote head with unpushed local work drops removed commits and replays local work', () => {
  const w = world()
  const removedSha = commit(w.session, 'removed.txt', 'will be rewound\n', 'commit to rewind')
  git(w.session, 'push', '-q', 'origin', 'feat')
  git(w.other, 'pull', '-q', '--ff-only', 'origin', 'feat')

  // Human rewinds remote feat back to w.oldHead while session adds a local repair commit.
  git(w.other, 'reset', '-q', '--hard', w.oldHead)
  git(w.other, 'push', '-q', '--force', 'origin', 'feat')
  const repairSha = commit(w.session, 'repair.txt', 'local fix\n', 'repair: keep me')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    base: 'main',
    freshHead: w.oldHead,
    leaseHead: removedSha,
    pr: 106,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.deepEqual(r.kept, [repairSha])
  assert.equal(git(w.session, 'rev-parse', 'HEAD^'), w.oldHead)
  assert.equal(fs.existsSync(path.join(w.session, 'removed.txt')), false)
  assert.equal(fs.readFileSync(path.join(w.session, 'repair.txt'), 'utf8'), 'local fix\n')
  assert.equal(git(w.session, 'rev-parse', r.backupRef), repairSha)
})

test('stale freshHead behind live remote tip returns unreadable instead of rewinding', () => {
  const w = world()
  const pushedSha = commit(w.session, 'pushed.txt', 'already on remote\n', 'pushed commit')
  git(w.session, 'push', '-q', 'origin', 'feat')

  // GitHub PR API lags and reports older ancestor w.oldHead while remote feat is still pushedSha.
  const staleExact = reconcileHead({
    repo: w.session,
    branch: 'feat',
    base: 'main',
    freshHead: w.oldHead,
    leaseHead: pushedSha,
    pr: 109,
  })
  assert.equal(staleExact.verdict, VERDICTS.UNREADABLE)
  assert.match(staleExact.reason, new RegExp(pushedSha))
  assert.match(staleExact.reason, new RegExp(w.oldHead))
  assert.equal(staleExact.localHead, pushedSha)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), pushedSha)
  assert.equal(fs.readFileSync(path.join(w.session, 'pushed.txt'), 'utf8'), 'already on remote\n')
  assert.equal(staleExact.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])

  // Same API lag when the worktree also has an unpushed local commit on top of pushedSha.
  const localSha = commit(w.session, 'local.txt', 'local repair\n', 'local fix')
  const staleAhead = reconcileHead({
    repo: w.session,
    branch: 'feat',
    base: 'main',
    freshHead: w.oldHead,
    leaseHead: w.oldHead,
    pr: 109,
  })
  assert.equal(staleAhead.verdict, VERDICTS.UNREADABLE)
  assert.equal(staleAhead.localHead, localSha)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), localSha)
  assert.equal(fs.readFileSync(path.join(w.session, 'pushed.txt'), 'utf8'), 'already on remote\n')
  assert.equal(staleAhead.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])
})

test('stale freshHead after force-push returns unreadable instead of resetting to old tip', () => {
  const w = world()
  git(w.session, 'commit', '-q', '--amend', '-m', 'amended feat work')
  const amendedSha = git(w.session, 'rev-parse', 'HEAD')
  git(w.session, 'push', '-q', '--force', 'origin', 'feat')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    base: 'main',
    freshHead: w.oldHead,
    leaseHead: amendedSha,
    pr: 110,
  })
  assert.equal(r.verdict, VERDICTS.UNREADABLE)
  assert.equal(r.localHead, amendedSha)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), amendedSha)
  assert.equal(r.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])
})

test('current despite foreign dirt returns current and leaves the edit in place', () => {
  const w = world()
  write(w.session, 'shared.txt', 'foreign uncommitted edit\n')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: w.oldHead,
    leaseHead: w.oldHead,
    pr: 96,
  })

  assert.equal(r.verdict, VERDICTS.CURRENT, r.reason)
  assert.equal(r.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])
  assert.equal(
    fs.readFileSync(path.join(w.session, 'shared.txt'), 'utf8'),
    'foreign uncommitted edit\n',
  )
})

test('refusals: tracked dirt outside go.work.sum names the path; go.work.sum dirt is carried across', () => {
  const w = world()
  const humanHead = commit(w.other, 'human.txt', 'moved\n', 'human push')
  git(w.other, 'push', '-q', 'origin', 'feat')
  const repairSha = commit(w.session, 'repair.txt', 'fix\n', 'repair fix')

  write(w.session, 'shared.txt', 'dirty tracked file\n')
  const refused = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 97,
  })
  assert.equal(refused.verdict, VERDICTS.REFUSED)
  assert.match(refused.reason, /shared\.txt/)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), repairSha)
  assert.equal(refused.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])

  git(w.session, 'checkout', '--', 'shared.txt')
  write(w.session, 'go.work.sum', 'h1\nlocal churn\n')
  const carried = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 97,
  })
  assert.equal(carried.verdict, VERDICTS.RECONCILED, carried.reason)
  assert.deepEqual(carried.kept, [repairSha])
  assert.deepEqual(carried.superseded, [])
  assert.equal(fs.readFileSync(path.join(w.session, 'go.work.sum'), 'utf8'), 'h1\nlocal churn\n')
})

test('incidental go.work.sum changed by fresh head takes remote version and reports superseded backup', () => {
  const w = world()
  const humanHead = commit(w.other, 'go.work.sum', 'h1\nh2-remote\n', 'human updates go.work.sum')
  git(w.other, 'push', '-q', 'origin', 'feat')
  write(w.session, 'go.work.sum', 'h1\nlocal churn\n')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 98,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.equal(fs.readFileSync(path.join(w.session, 'go.work.sum'), 'utf8'), 'h1\nh2-remote\n')
  const expectedBackup = path.join(
    fs.realpathSync(w.session),
    '.git',
    'boss-repair',
    'pr-98',
    'reconcile-backup',
    'go.work.sum',
  )
  assert.deepEqual(r.superseded, [{ path: 'go.work.sum', backup: expectedBackup }])
  assert.equal(fs.readFileSync(expectedBackup, 'utf8'), 'h1\nlocal churn\n')
})

test('refusals: detached HEAD is refused on head move but current when already up to date', () => {
  const w = world()
  git(w.session, 'checkout', '-q', '--detach', 'HEAD')

  const ok = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: w.oldHead,
    leaseHead: w.oldHead,
    pr: 99,
  })
  assert.equal(ok.verdict, VERDICTS.CURRENT, ok.reason)
  assert.equal(ok.backupRef, '')

  const humanHead = commit(w.other, 'human.txt', 'moved\n', 'human push')
  git(w.other, 'push', '-q', 'origin', 'feat')
  const refused = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 99,
  })
  assert.equal(refused.verdict, VERDICTS.REFUSED)
  assert.match(refused.reason, /detach/i)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), w.oldHead)
  assert.deepEqual(backupRefs(w.session), [])
})

test('refusals: merge commit to replay is refused', () => {
  const w = world()
  const humanHead = commit(w.other, 'human.txt', 'moved\n', 'human push')
  git(w.other, 'push', '-q', 'origin', 'feat')

  git(w.session, 'checkout', '-q', '-b', 'side')
  commit(w.session, 'side.txt', 'side\n', 'side work')
  git(w.session, 'checkout', '-q', 'feat')
  git(w.session, 'merge', '-q', '--no-ff', 'side', '-m', 'merge side into feat')
  const mergeHead = git(w.session, 'rev-parse', 'HEAD')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 100,
  })

  assert.equal(r.verdict, VERDICTS.REFUSED)
  assert.match(r.reason, /merge/i)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), mergeHead)
  assert.deepEqual(backupRefs(w.session), [])
})

test('superseded pushed merge commit is reconciled when remote linearizes via rebase', () => {
  const w = world()
  git(w.other, 'checkout', '-q', 'main')
  commit(w.other, 'main-update.txt', 'from main\n', 'main advances')
  git(w.other, 'push', '-q', 'origin', 'main')

  // Simulate GitHub "Update branch" creating a pushed merge commit on feat.
  git(w.other, 'checkout', '-q', 'feat')
  git(w.other, 'merge', '-q', '--no-ff', 'main', '-m', 'Merge branch main into feat')
  const pushedMerge = git(w.other, 'rev-parse', 'HEAD')
  git(w.other, 'push', '-q', 'origin', 'feat')

  git(w.session, 'pull', '-q', '--ff-only', 'origin', 'feat')
  const repairSha = commit(w.session, 'repair.txt', 'after merge\n', 'repair: fix lint')

  // Someone linearizes feat by rebasing onto main and force-pushing.
  git(w.other, 'reset', '-q', '--hard', w.oldHead)
  git(w.other, 'rebase', '-q', 'main')
  const linearHead = git(w.other, 'rev-parse', 'HEAD')
  git(w.other, 'push', '-q', '--force', 'origin', 'feat')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    base: 'main',
    freshHead: linearHead,
    leaseHead: pushedMerge,
    pr: 104,
  })

  assert.equal(r.verdict, VERDICTS.RECONCILED, r.reason)
  assert.deepEqual(r.kept, [repairSha])
  assert.equal(git(w.session, 'rev-parse', 'HEAD^'), linearHead)
  assert.equal(git(w.session, 'rev-list', '--merges', 'origin/main..HEAD'), '')
  assert.equal(fs.readFileSync(path.join(w.session, 'repair.txt'), 'utf8'), 'after merge\n')
})

test('refusals: branch other than headRefName is refused', () => {
  const w = world()
  const humanHead = commit(w.other, 'human.txt', 'moved\n', 'human push')
  git(w.other, 'push', '-q', 'origin', 'feat')
  git(w.session, 'checkout', '-q', '-b', 'not-the-pr-branch')

  const r = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 101,
  })

  assert.equal(r.verdict, VERDICTS.REFUSED)
  assert.match(r.reason, /not-the-pr-branch/)
  assert.equal(git(w.session, 'rev-parse', 'HEAD'), w.oldHead)
  assert.deepEqual(backupRefs(w.session), [])
})

test('unreadable: fresh sha missing after fetch and failed fetch both return unreadable', () => {
  const w = world()
  const missing = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: 'f'.repeat(40),
    leaseHead: w.oldHead,
    pr: 102,
  })
  assert.equal(missing.verdict, VERDICTS.UNREADABLE)
  assert.equal(missing.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])

  const humanHead = commit(w.other, 'human.txt', 'remote only\n', 'human push')
  git(w.other, 'push', '-q', 'origin', 'feat')
  git(w.session, 'remote', 'set-url', 'origin', path.join(w.root, 'gone.git'))
  let waits = 0
  const offline = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: humanHead,
    leaseHead: w.oldHead,
    pr: 102,
    fetchWait: () => {
      waits++
    },
  })
  assert.equal(offline.verdict, VERDICTS.UNREADABLE)
  assert.match(offline.reason, /fetch/)
  assert.equal(waits, 0)
  assert.equal(offline.backupRef, '')
  assert.deepEqual(backupRefs(w.session), [])
})

test('already current skips fetch even when remote is unreachable', () => {
  const w = world()
  git(w.session, 'remote', 'set-url', 'origin', path.join(w.root, 'gone.git'))

  const exact = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: w.oldHead,
    leaseHead: w.oldHead,
    pr: 107,
  })
  assert.equal(exact.verdict, VERDICTS.CURRENT, exact.reason)
  assert.equal(exact.backupRef, '')

  const localAhead = commit(w.session, 'local.txt', 'ahead\n', 'local commit')
  const ahead = reconcileHead({
    repo: w.session,
    branch: 'feat',
    freshHead: w.oldHead,
    leaseHead: w.oldHead,
    pr: 107,
  })
  assert.equal(ahead.verdict, VERDICTS.CURRENT, ahead.reason)
  assert.equal(ahead.localHead, localAhead)
  assert.equal(ahead.backupRef, '')
})

test('transient ref-lock contention during fetch retries until cleared or exhausted', () => {
  const w = world()
  const humanHead = commit(w.other, 'human.txt', 'moved\n', 'human push')
  git(w.other, 'push', '-q', 'origin', 'feat')

  const lockFile = path.join(w.session, '.git', 'refs', 'remotes', 'origin', 'feat.lock')
  fs.mkdirSync(path.dirname(lockFile), { recursive: true })
  fs.writeFileSync(lockFile, '')
  try {
    let waits = 0
    const recovered = reconcileHead({
      repo: w.session,
      branch: 'feat',
      freshHead: humanHead,
      leaseHead: w.oldHead,
      pr: 108,
      fetchWait: () => {
        waits++
        fs.rmSync(lockFile, { force: true })
      },
    })
    assert.equal(recovered.verdict, VERDICTS.RECONCILED, recovered.reason)
    assert.equal(waits, 1)
    assert.equal(git(w.session, 'rev-parse', 'HEAD'), humanHead)

    const nextHead = commit(w.other, 'human2.txt', 'moved again\n', 'second human push')
    git(w.other, 'push', '-q', 'origin', 'feat')
    fs.writeFileSync(lockFile, '')
    let exhaustedWaits = 0
    const exhausted = reconcileHead({
      repo: w.session,
      branch: 'feat',
      freshHead: nextHead,
      leaseHead: humanHead,
      pr: 108,
      fetchWait: () => {
        exhaustedWaits++
      },
    })
    assert.equal(exhausted.verdict, VERDICTS.UNREADABLE)
    assert.match(exhausted.reason, /cannot lock ref|reference already exists/i)
    assert.equal(exhaustedWaits, 2)
  } finally {
    fs.rmSync(lockFile, { force: true })
  }
})
