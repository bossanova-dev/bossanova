import test from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { DECISIONS, UsageError, carryReport, exitCodeFor, parseCli } from './receipt-carry.mjs'

test('parseCli requires both SHAs', () => {
  assert.throws(() => parseCli(['--head', 'a'.repeat(40)]), UsageError)
  assert.throws(() => parseCli(['--start-sha', 'abc', '--head', 'a'.repeat(40)]), UsageError)
  assert.throws(() => parseCli(['--start-sha', 'a'.repeat(40), '--bogus', 'x']), UsageError)
  const parsed = parseCli([
    '--start-sha',
    'a'.repeat(40),
    '--head',
    'b'.repeat(40),
    '--target-url',
    '',
  ])
  assert.equal(parsed.targetUrl, undefined)
})

// ---------------------------------------------------------------------------
// carryReport against a real repository and a fake gh

const LINES = Array.from({ length: 12 }, (_, i) => `l${i + 1}`).join('\n') + '\n'

const IDENT = [
  '-c',
  'user.name=T',
  '-c',
  'user.email=t@example.invalid',
  '-c',
  'commit.gpgsign=false',
]

function gitIn(dir) {
  const git = (...args) => {
    const result = spawnSync('git', [...IDENT, ...args], { cwd: dir, encoding: 'utf8' })
    assert.equal(result.status, 0, result.stderr)
    return result.stdout.trim()
  }
  const commit = (file, content, message) => {
    writeFileSync(join(dir, file), content)
    git('add', file)
    git('commit', '-m', message)
    return git('rev-parse', 'HEAD')
  }
  return { git, commit }
}

// git runs for real; gh answers `boss/build` reads from `receipts` and `descriptions`, and records
// each post.
function fakeSpawn(receipts, posts, descriptions = new Map()) {
  const gh = (args) => {
    if (args[0] === 'repo') return { status: 0, stdout: '' }
    const shaArg = args[args.includes('POST') ? 3 : 1].match(/([0-9a-f]{40})/)?.[1]
    if (args.includes('POST')) {
      posts.push(args)
      receipts.add(shaArg)
      const sent = args.find((a) => a.startsWith('description='))
      descriptions.set(shaArg, sent?.slice('description='.length) ?? '')
      return { status: 0, stdout: '{}' }
    }
    const statuses = receipts.has(shaArg)
      ? [
          {
            context: 'boss/build',
            state: 'success',
            updated_at: '2026-10-15T00:00:00Z',
            description: descriptions.get(shaArg) ?? '',
          },
        ]
      : []
    return { status: 0, stdout: JSON.stringify([statuses]) }
  }
  return (command, args, options) =>
    command === 'gh' ? gh(args) : spawnSync(command, args, options)
}

function fixture(t) {
  const dir = mkdtempSync(join(tmpdir(), 'receipt-carry-'))
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  const { git, commit } = gitIn(dir)
  git('init', '--initial-branch=main')
  git('config', 'gc.auto', '0')
  commit('a.txt', LINES, 'base')
  git('update-ref', 'refs/remotes/origin/main', 'HEAD')
  git('checkout', '-b', 'feature')
  const start = commit('a.txt', LINES.replace('l5', 'feature five'), 'feature')
  const onMain = (file, content, message) => {
    git('checkout', 'main')
    commit(file, content, message)
    git('update-ref', 'refs/remotes/origin/main', 'HEAD')
    git('checkout', 'feature')
  }

  const receipts = new Set([start])
  const descriptions = new Map()
  const posts = []
  const spawn = fakeSpawn(receipts, posts, descriptions)
  // A push from this repository moves the remote-tracking ref and logs it.
  const pushed = (sha) =>
    git('update-ref', '--create-reflog', 'refs/remotes/origin/feature', sha, '-m', 'update by push')
  pushed(start)
  const run = (head, startSha = start) => {
    pushed(head)
    return carryReport({ startSha, head }, { spawn, cwd: dir })
  }
  return { dir, git, commit, onMain, start, receipts, descriptions, posts, pushed, run }
}

test('receipt carry reports alternate receipt reads and double refusal stays start-receipt-unknown', (t) => {
  const f = fixture(t)
  for (const both of [false, true]) {
    const posts = []
    const native = fakeSpawn(new Set(), posts)
    const spawn = (command, args, opts) => {
      if (command === 'gh' && args[0] === 'api' && args[1]?.includes('/statuses'))
        return { status: 1, stderr: 'API rate limit exceeded' }
      if (command === 'gh' && args[1] === 'graphql')
        return both
          ? { status: 1, stderr: 'API rate limit exceeded' }
          : {
              status: 0,
              stdout: JSON.stringify({
                data: {
                  repository: {
                    object: { status: { contexts: [{ context: 'boss/build', state: 'SUCCESS' }] } },
                  },
                },
              }),
            }
      return native(command, args, opts)
    }
    const result = carryReport({ startSha: f.start, head: f.start }, { spawn, cwd: f.dir })
    assert.equal(result.decision, both ? 'refused' : 'carry')
    if (both) assert.ok(result.reasons.includes('start-receipt-unknown'))
    else assert.equal(result.degraded[0].transport, 'graphql')
  }
})

const postedOn = (posts, sha) =>
  posts.filter((args) => args.some((a) => a.endsWith(`/statuses/${sha}`)))

const laterChanges = (reviewed) =>
  `reviewed at ${reviewed.slice(0, 12)}; later commits checked by CI, not review`

test('a pure rebase keeps the reviewed tree and carries the receipt', (t) => {
  const f = fixture(t)
  f.git('commit', '--amend', '-m', 'retagged feature')
  const head = f.git('rev-parse', 'HEAD')
  const report = f.run(head)
  assert.equal(report.decision, DECISIONS.CARRY)
  assert.equal(exitCodeFor(report), 0)
  assert.equal(postedOn(f.posts, head).length, 1)
  assert.equal(f.descriptions.get(head), `Automatic repair pushed ${head.slice(0, 12)}`)
})

test('repair commits carry the receipt, which keeps naming the reviewed commit', (t) => {
  const f = fixture(t)
  const first = f.commit('c.txt', 'fix\n', 'repair fix')
  assert.equal(f.run(first).posted.verdict, 'posted')
  const second = f.commit('d.txt', 'fix\n', 'second repair')
  assert.equal(f.run(second, first).posted.verdict, 'posted')
  for (const head of [first, second])
    assert.ok(f.descriptions.get(head).endsWith(laterChanges(f.start)), f.descriptions.get(head))
})

test('a receipt carried by bossd resolves to the commit it was carried from', (t) => {
  const f = fixture(t)
  f.git('commit', '--amend', '-m', 'retagged feature')
  const carried = f.git('rev-parse', 'HEAD')
  f.pushed(carried)
  f.receipts.add(carried)
  f.descriptions.set(carried, `carried by bossd from ${f.start.slice(0, 12)}`)
  const head = f.commit('c.txt', 'fix\n', 'repair fix')
  f.run(head, carried)
  assert.ok(f.descriptions.get(head).endsWith(laterChanges(f.start)), f.descriptions.get(head))
})

// ---------------------------------------------------------------------------
// Real pushes: a bare remote, the session's clone, and the other writers a branch has (a peer
// worktree of that clone, another clone).

function remoteFixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'receipt-carry-remote-'))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  const remote = join(root, 'remote.git')
  const session = join(root, 'session')
  gitIn(root).git('init', '--bare', '--initial-branch=main', remote)
  gitIn(root).git('init', '--initial-branch=main', session)
  const { git, commit } = gitIn(session)
  git('config', 'gc.auto', '0')
  git('remote', 'add', 'origin', remote)
  commit('a.txt', LINES, 'base')
  git('push', '-q', 'origin', 'main')
  git('checkout', '-q', '-b', 'feature')
  const receipted = commit('a.txt', LINES.replace('l5', 'feature five'), 'feature')
  git('push', '-q', '-u', 'origin', 'feature')
  const receipts = new Set([receipted])
  const posts = []
  const spawn = fakeSpawn(receipts, posts)
  const clone = (name) => {
    const dir = join(root, name)
    gitIn(root).git('clone', '-q', '--branch', 'feature', remote, dir)
    return { dir, ...gitIn(dir) }
  }
  const worktree = (name) => {
    const dir = join(root, name)
    git('worktree', 'add', '-q', '-b', name, dir, 'origin/feature')
    return { dir, ...gitIn(dir) }
  }
  const run = (head, startSha = receipted) =>
    carryReport({ startSha, head }, { spawn, cwd: session })
  const push = (...flags) => {
    git('push', '-q', ...flags, 'origin', 'feature')
    return git('rev-parse', 'HEAD')
  }
  return { remote, session, git, commit, push, receipted, receipts, posts, clone, worktree, run }
}

test('a repair pass carries the receipt over its own commits, base merge and rebase', (t) => {
  const f = remoteFixture(t)
  const mistake = f.commit('c.txt', 'mistake\n', 'add c')
  f.git('revert', '--no-edit', mistake)
  const fixed = f.push()
  assert.equal(f.run(fixed).posted?.verdict, 'posted')
  const advanceMain = (file) => {
    f.git('checkout', '-q', 'main')
    f.commit(file, 'main\n', `main ${file}`)
    f.git('push', '-q', 'origin', 'main')
    f.git('checkout', '-q', 'feature')
  }
  advanceMain('m1.txt')
  f.git('merge', '-q', '--no-edit', 'origin/main')
  const merged = f.push()
  assert.equal(f.run(merged, fixed).posted?.verdict, 'posted')
  advanceMain('m2.txt')
  f.git('rebase', '-q', 'origin/main')
  const rebased = f.push('--force-with-lease')
  const report = f.run(rebased, merged)
  assert.equal(report.posted?.verdict, 'posted', JSON.stringify(report))
})

test('a start head with no receipt is refused, even after a receipted push', (t) => {
  const f = remoteFixture(t)
  f.commit('c.txt', 'second build\n', 'its review ended blocked')
  const blocked = f.push()
  f.commit('d.txt', 'fix\n', 'repair fix')
  const report = f.run(f.push(), blocked)
  assert.equal(report.decision, DECISIONS.REFUSED, JSON.stringify(report))
  assert.deepEqual(report.reasons, ['start-head-not-receipted'])
  assert.equal(f.posts.length, 0)
})

// Each way someone else's commit can end up under a repair push that started on a receipted head.
for (const [label, bringIn] of [
  [
    'pushed from another clone during the pass',
    (f) => {
      const other = f.clone('other-machine')
      other.commit('p.txt', 'by hand\n', 'person')
      other.git('push', '-q')
      f.commit('c.txt', 'fix\n', 'repair fix')
      f.git('fetch', '-q', 'origin', 'feature')
      f.git('rebase', '-q', 'origin/feature')
    },
  ],
  [
    'pushed from a peer worktree of the same clone',
    (f) => {
      const peer = f.worktree('peer')
      peer.commit('p.txt', 'by hand\n', 'person')
      peer.git('push', '-q', 'origin', 'HEAD:feature')
      f.git('merge', '-q', '--ff-only', 'origin/feature')
    },
  ],
  [
    'pushed from a peer worktree, then rewritten by a rebase onto a moved main',
    (f) => {
      const peer = f.worktree('peer')
      peer.commit('p.txt', 'by hand\n', 'person')
      peer.git('push', '-q', 'origin', 'HEAD:feature')
      f.git('merge', '-q', '--ff-only', 'origin/feature')
      f.git('checkout', '-q', 'main')
      f.commit('m.txt', 'main\n', 'main moves')
      f.git('push', '-q', 'origin', 'main')
      f.git('checkout', '-q', 'feature')
      f.git('rebase', '-q', 'origin/main')
    },
  ],
  [
    'merged in from FETCH_HEAD, which leaves no fetch in the tracking reflog',
    (f) => {
      const other = f.clone('other-machine')
      other.commit('p.txt', 'by hand\n', 'person')
      other.git('push', '-q')
      f.git('fetch', '-q', f.remote, 'feature')
      f.git('merge', '-q', '--ff-only', 'FETCH_HEAD')
    },
  ],
  [
    'cherry-pick fast-forwarded from a peer push',
    (f) => {
      const peer = f.worktree('peer')
      const theirs = peer.commit('p.txt', 'by hand\n', 'person')
      peer.git('push', '-q', 'origin', 'HEAD:feature')
      f.git('cherry-pick', '--ff', theirs)
    },
  ],
])
  test(`a commit ${label} is not carried`, (t) => {
    const f = remoteFixture(t)
    bringIn(f)
    f.commit('d.txt', 'fix\n', 'second fix')
    const report = f.run(f.push('--force'))
    assert.equal(report.decision, DECISIONS.REFUSED, JSON.stringify(report))
    assert.deepEqual(report.reasons, ['later-push-not-proven'])
    assert.equal(exitCodeFor(report), 3)
    assert.equal(f.posts.length, 0)
  })

test('a disabled review is named on the receipt, and every carry repeats it', (t) => {
  const f = fixture(t)
  const note = 'review disabled (BOSS_BS_REVIEW=0); checked by CI only'
  f.descriptions.set(f.start, `boss-build REVIEW_READY run 0123456789ab; ${note}`)
  const first = f.commit('c.txt', 'fix\n', 'repair fix')
  assert.equal(f.run(first).posted.verdict, 'posted')
  const second = f.commit('d.txt', 'fix\n', 'second repair')
  assert.equal(f.run(second, first).posted.verdict, 'posted')
  for (const head of [first, second])
    assert.equal(f.descriptions.get(head), `Automatic repair pushed ${head.slice(0, 12)}; ${note}`)
})
