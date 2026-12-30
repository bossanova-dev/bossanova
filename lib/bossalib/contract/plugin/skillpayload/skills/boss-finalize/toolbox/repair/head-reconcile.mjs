import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'

import {
  DEFAULT_INCIDENTAL,
  dirtyEntries,
  moveTo,
  remoteReflog,
  unpushedCommits,
} from '../worktree-sync.mjs'

/**
 * @typedef {'unreadable' | 'current' | 'refused' | 'reconciled' | 'conflict'} ReconcileVerdict
 * @typedef {{ sha: string, why: 'patch-equivalent' | 'empty' }} DroppedCommit
 * @typedef {{ path: string, backup: string }} SupersededFile
 * @typedef {{
 *   verdict: ReconcileVerdict,
 *   localHead: string,
 *   previousHead: string,
 *   kept: string[],
 *   dropped: DroppedCommit[],
 *   backupRef: string,
 *   superseded: SupersededFile[],
 *   reason: string,
 * }} ReconcileResult
 * @typedef {{
 *   repo?: string,
 *   remote?: string,
 *   branch: string,
 *   base?: string,
 *   freshHead: string,
 *   leaseHead?: string,
 *   pr: number,
 *   fetchWait?: (ms: number) => void,
 * }} ReconcileOptions
 */

export const VERDICTS = Object.freeze({
  UNREADABLE: /** @type {'unreadable'} */ ('unreadable'),
  CURRENT: /** @type {'current'} */ ('current'),
  REFUSED: /** @type {'refused'} */ ('refused'),
  RECONCILED: /** @type {'reconciled'} */ ('reconciled'),
  CONFLICT: /** @type {'conflict'} */ ('conflict'),
})

const SHA = /^[0-9a-f]{40}$/
const FETCH_RETRY_BACKOFF_MS = Object.freeze([50, 150])

// How git reports a ref another process moved or holds locked. The last two are git 2.53's fetch,
// which says "fetching ref <ref> failed: ..." and no longer mentions the lock.
const REF_LOCK_REASONS = Object.freeze([
  'cannot lock ref',
  'unable to update local ref',
  'failed: incorrect old value provided',
  'failed: reference already exists',
])

const REF_LOCK_TERMINAL_REASONS = Object.freeze([
  'unable to create directory',
  'exists; cannot create',
  'there are still refs under',
  'non-empty directory',
  'at the same time',
  'permission denied',
  'unable to resolve reference',
  'reference broken',
])

const TRANSIENT_TRANSPORT_REASONS = Object.freeze([
  'could not resolve host',
  'connection reset',
  'connection refused',
  'connection timed out',
  'operation timed out',
  'timed out',
  'temporary failure',
  'remote end hung up unexpectedly',
  'early eof',
  'rpc failed',
  'recv failure',
  'failed to connect',
  'network is unreachable',
  "couldn't connect to server",
  'the requested url returned error: 5',
  'http 5',
  'ssl_error',
  'tls',
])

/** @param {string} stderr */
function isTransientFetchError(stderr) {
  const lower = stderr.toLowerCase()
  if (
    REF_LOCK_REASONS.some((reason) => lower.includes(reason)) &&
    !REF_LOCK_TERMINAL_REASONS.some((reason) => lower.includes(reason))
  ) {
    return true
  }
  return TRANSIENT_TRANSPORT_REASONS.some((reason) => lower.includes(reason))
}

/** @param {number} ms */
function defaultFetchWait(ms) {
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms)
}

/**
 * @param {string} repo
 * @param {string[]} args
 * @param {(ms: number) => void} [wait]
 */
function fetchWithRetry(repo, args, wait = defaultFetchWait) {
  let res = git(repo, args)
  for (const delay of FETCH_RETRY_BACKOFF_MS) {
    if (res.ok || !isTransientFetchError(res.stderr)) return res
    wait(delay)
    res = git(repo, args)
  }
  return res
}

/**
 * @param {string} repo
 * @param {string[]} args
 */
function git(repo, args) {
  const res = spawnSync('git', ['-C', repo, ...args], {
    encoding: 'utf8',
    env: { ...process.env, GIT_OPTIONAL_LOCKS: '0', GIT_TERMINAL_PROMPT: '0' },
    maxBuffer: 64 * 1024 * 1024,
  })
  return {
    ok: res.status === 0 && !res.error,
    status: res.status,
    stdout: res.stdout || '',
    stderr: (res.stderr || '').trim() || (res.error ? String(res.error.message) : ''),
  }
}

/** @param {string} text */
const lines = (text) => text.split('\n').filter(Boolean)

/**
 * @param {string} repo
 * @param {string} ref
 */
function revParse(repo, ref) {
  const r = git(repo, ['rev-parse', '--verify', '--quiet', `${ref}^{commit}`])
  const sha = r.stdout.trim().toLowerCase()
  return r.ok && SHA.test(sha) ? sha : ''
}

/**
 * @param {string} repo
 * @param {string} ancestor
 * @param {string} descendant
 */
function isAncestor(repo, ancestor, descendant) {
  return git(repo, ['merge-base', '--is-ancestor', ancestor, descendant]).status === 0
}

/**
 * @param {string} repo
 * @param {Array<string | undefined>} refs
 * @returns {string[]}
 */
function resolveCommits(repo, refs) {
  return [
    ...new Set(
      refs
        .filter((sha) => typeof sha === 'string' && sha.length > 0)
        .map((sha) => revParse(repo, sha))
        .filter(Boolean),
    ),
  ]
}

/**
 * Whether `target..head` contains any commit known from the PR branch's remote history,
 * meaning the remote rewound past commits still present in `head`.
 *
 * @param {string} repo
 * @param {string} head
 * @param {string} target
 * @param {string[]} pushed
 * @returns {{ ok: boolean, rewound: boolean, reason: string }}
 */
function hasRewoundCommits(repo, head, target, pushed) {
  if (head === target || pushed.length === 0) return { ok: true, rewound: false, reason: '' }
  const total = git(repo, ['rev-list', '--count', head, '--not', target])
  if (!total.ok) return { ok: false, rewound: false, reason: `rev-list --count: ${total.stderr}` }
  const localOnly = git(repo, ['rev-list', '--count', head, '--not', target, ...pushed])
  if (!localOnly.ok) {
    return { ok: false, rewound: false, reason: `rev-list --count: ${localOnly.stderr}` }
  }
  return { ok: true, rewound: total.stdout.trim() !== localOnly.stdout.trim(), reason: '' }
}

/**
 * What a commit adds and removes, without where it does so or what stands around it; '' for one that
 * can't be compared, such as a binary change.
 *
 * @param {string} repo
 * @param {string} sha
 */
function changeOf(repo, sha) {
  const diff = git(repo, ['diff-tree', '-p', '--binary', '--no-commit-id', '-U0', sha])
  if (!diff.ok || diff.stdout.includes('\nGIT binary patch\n')) return ''
  return lines(diff.stdout)
    .filter((line) => !/^(index |similarity index |@@ )/.test(line))
    .join('\n')
}

/**
 * The commits of `shas` that `target` holds already in the form they had before a rebase: the same
 * author and author date, which a rebase keeps, and the same change. `git cherry` misses one whose
 * surrounding lines moved with the base. A repair that died between its rebase and its push leaves
 * these, and replaying them onto the pushed originals only conflicts.
 *
 * @param {string} repo
 * @param {string[]} shas
 * @param {string} target
 * @returns {Set<string>}
 */
function rebasedCopies(repo, shas, target) {
  if (shas.length === 0) return new Set()
  /** @param {string[]} args */
  const authored = (args) => {
    const log = git(repo, ['log', '--no-merges', '--format=%H %at %ae', ...args])
    return (log.ok ? lines(log.stdout) : []).map((line) => ({
      sha: line.slice(0, 40),
      author: line.slice(41),
    }))
  }
  const local = authored(['--no-walk', ...shas])
  const pushed = authored([target, '--not', 'HEAD'])
  return new Set(
    local
      .filter(({ sha, author }) => {
        const originals = pushed.filter((one) => one.author === author)
        const change = originals.length > 0 ? changeOf(repo, sha) : ''
        return change !== '' && originals.some((one) => changeOf(repo, one.sha) === change)
      })
      .map(({ sha }) => sha),
  )
}

/**
 * Reconcile the worktree at `repo` onto `freshHead` for PR `pr` on `branch`.
 *
 * @param {ReconcileOptions} opts
 * @returns {ReconcileResult}
 */
export function reconcileHead(opts) {
  const { repo, remote, branch, base, freshHead, leaseHead, pr, fetchWait } = opts
  /**
   * @param {ReconcileVerdict} verdict
   * @param {Partial<ReconcileResult>} [extra]
   * @returns {ReconcileResult}
   */
  const finish = (verdict, extra = {}) => ({
    verdict,
    localHead: extra.localHead ?? previousHead,
    previousHead,
    kept: extra.kept ?? [],
    dropped: extra.dropped ?? [],
    backupRef: extra.backupRef ?? '',
    superseded: extra.superseded ?? [],
    reason: extra.reason ?? '',
  })

  let previousHead = ''
  const top = git(repo || process.cwd(), ['rev-parse', '--show-toplevel'])
  if (!top.ok) {
    return finish(VERDICTS.UNREADABLE, { reason: `not a git worktree: ${top.stderr}` })
  }
  const worktree = fs.realpathSync(top.stdout.trim())
  previousHead = revParse(worktree, 'HEAD')
  if (!previousHead) {
    return finish(VERDICTS.UNREADABLE, { reason: 'HEAD does not resolve' })
  }

  const prNumber = Number(pr)
  if (!Number.isInteger(prNumber) || prNumber < 1) {
    return finish(VERDICTS.UNREADABLE, { reason: 'pr must be a positive integer' })
  }
  const prBranch = typeof branch === 'string' ? branch.trim() : ''
  if (!prBranch) {
    return finish(VERDICTS.UNREADABLE, { reason: 'branch is required' })
  }
  const normalizedFresh = typeof freshHead === 'string' ? freshHead.trim().toLowerCase() : ''
  if (!SHA.test(normalizedFresh)) {
    return finish(VERDICTS.UNREADABLE, { reason: `invalid freshHead: ${freshHead}` })
  }

  const currentBranch = git(worktree, ['symbolic-ref', '--short', '-q', 'HEAD']).stdout.trim()
  if (currentBranch && currentBranch !== prBranch) {
    return finish(VERDICTS.REFUSED, {
      reason: `current branch ${currentBranch} differs from ${prBranch}`,
    })
  }
  const configBranch = currentBranch || prBranch
  const configuredRemote = git(worktree, [
    'config',
    '--get',
    `branch.${configBranch}.remote`,
  ]).stdout.trim()
  const fetchRemote = remote || configuredRemote || 'origin'
  const trackingRef = `refs/remotes/${fetchRemote}/${prBranch}`
  const preFetchTip = revParse(worktree, trackingRef)

  const localTarget = revParse(worktree, normalizedFresh)
  if (localTarget && isAncestor(worktree, localTarget, previousHead)) {
    const preFetchPushed = resolveCommits(worktree, [
      leaseHead,
      preFetchTip,
      ...remoteReflog(worktree, trackingRef),
    ])
    const rewound = hasRewoundCommits(worktree, previousHead, localTarget, preFetchPushed)
    if (!rewound.ok) {
      return finish(VERDICTS.UNREADABLE, { reason: rewound.reason })
    }
    if (!rewound.rewound) {
      return finish(VERDICTS.CURRENT)
    }
  }

  const fetched = fetchWithRetry(
    worktree,
    ['fetch', '--quiet', fetchRemote, `+refs/heads/${prBranch}:${trackingRef}`],
    fetchWait,
  )
  if (!fetched.ok) {
    return finish(VERDICTS.UNREADABLE, {
      reason: `fetch ${fetchRemote} ${prBranch}: ${fetched.stderr}`,
    })
  }
  const target = revParse(worktree, normalizedFresh)
  if (!target) {
    return finish(VERDICTS.UNREADABLE, {
      reason: `freshHead ${normalizedFresh} is not present after fetch`,
    })
  }
  const fetchedTip = revParse(worktree, trackingRef)
  if (fetchedTip !== target) {
    return finish(VERDICTS.UNREADABLE, {
      reason: `remote ${fetchRemote}/${prBranch} is at ${fetchedTip || 'missing'}, not freshHead ${target}`,
    })
  }

  const branchPushed = resolveCommits(worktree, [
    leaseHead,
    preFetchTip,
    ...remoteReflog(worktree, trackingRef),
  ])

  if (isAncestor(worktree, target, previousHead)) {
    const rewound = hasRewoundCommits(worktree, previousHead, target, branchPushed)
    if (!rewound.ok) {
      return finish(VERDICTS.UNREADABLE, { reason: rewound.reason })
    }
    if (!rewound.rewound) {
      return finish(VERDICTS.CURRENT)
    }
  }

  if (!currentBranch) {
    return finish(VERDICTS.REFUSED, { reason: 'HEAD is detached' })
  }

  const dirt = dirtyEntries(worktree)
  if (!dirt.ok) {
    return finish(VERDICTS.UNREADABLE, { reason: dirt.reason })
  }
  const blocking = dirt.tracked.filter((p) => !DEFAULT_INCIDENTAL.includes(p))
  if (blocking.length > 0) {
    return finish(VERDICTS.REFUSED, {
      reason: `tracked changes outside incidental set: ${blocking.join(', ')}`,
    })
  }

  const baseBranch = typeof base === 'string' ? base.trim() : ''
  /** @type {string[]} */
  const baseKnown = []
  if (baseBranch && baseBranch !== prBranch) {
    const baseTrackingRef = `refs/remotes/${fetchRemote}/${baseBranch}`
    fetchWithRetry(
      worktree,
      ['fetch', '--quiet', fetchRemote, `+refs/heads/${baseBranch}:${baseTrackingRef}`],
      fetchWait,
    )
    const remoteBaseTip = revParse(worktree, baseTrackingRef)
    const localBaseTip = revParse(worktree, `refs/heads/${baseBranch}`)
    baseKnown.push(
      ...[remoteBaseTip, localBaseTip, ...remoteReflog(worktree, baseTrackingRef)].filter(Boolean),
    )
  }

  const known = resolveCommits(worktree, [...branchPushed, ...baseKnown])

  const merges = git(worktree, ['rev-list', '--merges', 'HEAD', '--not', target, ...known])
  if (!merges.ok) {
    return finish(VERDICTS.UNREADABLE, { reason: `rev-list --merges: ${merges.stderr}` })
  }
  const mergeShas = lines(merges.stdout)
  if (mergeShas.length > 0) {
    return finish(VERDICTS.REFUSED, {
      reason: `merge commits cannot be replayed: ${mergeShas.join(', ')}`,
    })
  }

  const unpushed = unpushedCommits(worktree, { head: 'HEAD', target, pushed: known })
  if (!unpushed.ok) {
    return finish(VERDICTS.UNREADABLE, { reason: unpushed.reason })
  }

  const copies = rebasedCopies(worktree, unpushed.commits, target)
  const toReplay = unpushed.commits.filter((sha) => !copies.has(sha)).reverse()
  /** @type {DroppedCommit[]} */
  const dropped = [...unpushed.equivalent, ...copies]
    .reverse()
    .map((sha) => ({ sha, why: /** @type {'patch-equivalent'} */ ('patch-equivalent') }))

  const backupRef = `refs/boss-repair/pr-${prNumber}/pre-reconcile-${previousHead.slice(0, 12)}`
  const backed = git(worktree, [
    'update-ref',
    '-m',
    `boss-repair: backup before reconciling PR #${prNumber} onto ${target.slice(0, 12)}`,
    backupRef,
    previousHead,
  ])
  if (!backed.ok) {
    return finish(VERDICTS.UNREADABLE, { reason: `update-ref ${backupRef}: ${backed.stderr}` })
  }

  const backupDirPath = git(worktree, [
    'rev-parse',
    '--git-path',
    `boss-repair/pr-${prNumber}/reconcile-backup`,
  ])
  if (!backupDirPath.ok) {
    return finish(VERDICTS.UNREADABLE, {
      backupRef,
      reason: `git-path: ${backupDirPath.stderr}`,
    })
  }
  const backupDir = path.resolve(worktree, backupDirPath.stdout.trim())
  const incidentalDirt = [...dirt.tracked, ...dirt.untracked].filter((p) =>
    DEFAULT_INCIDENTAL.includes(p),
  )

  const moved = moveTo(worktree, {
    head: previousHead,
    target,
    incidental: incidentalDirt,
    backupDir,
  })
  if (!moved.reset.ok) {
    return finish(VERDICTS.REFUSED, {
      backupRef,
      superseded: moved.superseded,
      reason: `reset --keep refused: ${moved.reset.stderr}`,
    })
  }

  /** @type {string[]} */
  const kept = []
  /**
   * @param {string} detail
   * @param {ReconcileVerdict} verdict
   * @returns {ReconcileResult}
   */
  const restore = (detail, verdict) => {
    const resetMerge = git(worktree, ['reset', '--merge', 'HEAD'])
    const restored = moveTo(worktree, {
      head: revParse(worktree, 'HEAD'),
      target: backupRef,
      incidental: moved.preserved,
      backupDir,
    })
    const restoredHead = revParse(worktree, 'HEAD')
    if (!resetMerge.ok || !restored.reset.ok || restoredHead !== previousHead) {
      return finish(VERDICTS.UNREADABLE, {
        localHead: restoredHead,
        backupRef,
        superseded: moved.superseded,
        reason: `${detail}; restore failed: ${resetMerge.stderr || restored.reset.stderr || 'HEAD mismatch'}`,
      })
    }
    return finish(verdict, {
      localHead: restoredHead,
      backupRef,
      superseded: moved.superseded,
      reason: detail,
    })
  }

  for (const sha of toReplay) {
    const pick = git(worktree, ['cherry-pick', '--no-commit', sha])
    if (!pick.ok) {
      return restore(
        `cherry-pick conflict on ${sha}${pick.stderr ? `: ${pick.stderr}` : ''}`,
        VERDICTS.CONFLICT,
      )
    }
    const staged = git(worktree, ['diff', '--cached', '--quiet'])
    if (staged.status === 0) {
      dropped.push({ sha, why: 'empty' })
      continue
    }
    if (staged.status !== 1) {
      return restore(`diff --cached failed on ${sha}: ${staged.stderr}`, VERDICTS.UNREADABLE)
    }
    const committed = git(worktree, ['commit', '--no-verify', '-C', sha])
    if (!committed.ok) {
      return restore(`commit failed on ${sha}: ${committed.stderr}`, VERDICTS.UNREADABLE)
    }
    kept.push(sha)
  }

  const finalHead = revParse(worktree, 'HEAD')
  return finish(VERDICTS.RECONCILED, {
    localHead: finalHead,
    kept,
    dropped,
    backupRef,
    superseded: moved.superseded,
  })
}
