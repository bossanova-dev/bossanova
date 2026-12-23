#!/usr/bin/env node

// ready-gate.mjs — may this head be marked finished (PR readied, ticket In Review, `boss/build`
// success)? Only when one review round completed clean (or the operator's BOSS_BS_REVIEW=0 opt-out,
// `disabled`) and recorded the head it reviewed. That one round covers the PR: commits after the
// reviewed head get no further review. CI and boss-verify's own evidence decide them, and
// commit-status.mjs names the reviewed head on the receipt. That holds only for the factory's own
// later pushes: changed content is ready only when `pushedFromHere` proves it.
//
//   node ready-gate.mjs [--review-verdict-file <path>] [--reviewed-head-file <path>]
//                       [--route-file <path>] [--partial]
//     prints {ready, reasons, reviewVerdict, reviewedHead[, admittedFor]}
//     (in process, given `head`, the report also says `laterChanges`)
//     exit 0 ready · 3 not ready · 2 usage error (stderr, nothing printed) · 1 internal error
//
// A waiver admits review-quality reasons only, never provenance or an unknown review verdict.
// The partial exception admits a capped review (`review-not-clean`) for boss-build's PARTIAL route;
// every other reason still refuses, and the verdict says `admittedFor: 'partial'` when it applied.
// The CLI applies it when `--partial` is given or the route file (default
// `<git-dir>/boss-build-ready-route`, written by boss-build's Step 9) reads `partial`, so the route
// survives between shell invocations. In-process callers get it only by asking: commit-status.mjs
// never does, because a `boss/build` receipt is REVIEW_READY-only.
//
// completion-gate.mjs shares the reason vocabulary from here.

import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { parseArgs } from 'node:util'

import { isMainModule } from '../main-module.mjs'

const SHA = /^[0-9a-f]{40}$/i
const text = (value) => typeof value === 'string' && value.trim() !== ''
const sha = (value) => typeof value === 'string' && SHA.test(value)

function readText(path) {
  try {
    return readFileSync(path, 'utf8').trim()
  } catch {
    return ''
  }
}

// A failed read is `{ok: false, status, output}`, never an empty successful payload; `status` is
// the exit code (null when the command did not run to an exit).
export function commandReader({ spawn = spawnSync, cwd = process.cwd(), bossBin = 'boss' } = {}) {
  return (command, args, { json = false, timeout = 30000 } = {}) => {
    let response
    try {
      response = spawn(command === 'boss' ? bossBin : command, args, {
        cwd,
        encoding: 'utf8',
        timeout,
        maxBuffer: 64 * 1024 * 1024,
        killSignal: 'SIGKILL',
      })
    } catch (error) {
      return { ok: false, status: null, error: error.code ?? 'spawn-error' }
    }
    let payload
    if (json) {
      try {
        payload = JSON.parse(response.stdout)
      } catch {
        /* Failure remains unknown. */
      }
    }
    if (response.error || response.status !== 0)
      return {
        ok: false,
        status: response.status ?? null,
        error:
          payload?.error?.code ??
          payload?.code ??
          response.error?.code ??
          `exit-${response.status}`,
        payload,
        output: String(response.stdout ?? '').trim(),
      }
    if (json && payload === undefined) return { ok: false, status: 0, error: 'unreadable-json' }
    return { ok: true, payload, output: String(response.stdout ?? '').trim() }
  }
}

// The reason vocabulary the ready gate and completion-gate.mjs's merge eligibility share.
export const READY_GATE_REASONS = Object.freeze([
  'review-verdict-unknown',
  'review-not-clean',
  'reviewed-head-unknown',
  'reviewed-head-unrelated',
  'later-push-not-proven',
])

// A missing, `none` or unrecognised verdict is unknown; `capped` and `disabled` are not clean.
// Waivers admit review quality only; the reviewed head must still be recorded.
export function reviewReasons(verdict) {
  const value = text(verdict) ? verdict.trim() : ''
  if (value === 'clean') return []
  if (value === 'capped' || value === 'disabled') return ['review-not-clean']
  return ['review-verdict-unknown']
}

// The gate. `partial` admits `review-not-clean` and nothing else.
export const READY_GATE_WAIVERS = Object.freeze({
  disabled: Object.freeze(['review-not-clean']),
  partial: Object.freeze(['review-not-clean']),
})

export function readyGate({ reviewVerdict, reviewedHead, partial } = {}) {
  const verdict = text(reviewVerdict) ? reviewVerdict.trim() : ''
  let reasons = reviewReasons(verdict)
  if (!sha(reviewedHead)) reasons.push('reviewed-head-unknown')
  let admittedFor
  for (const waiver of [verdict === 'disabled' && 'disabled', partial === true && 'partial']) {
    if (!waiver) continue
    const admitted = READY_GATE_WAIVERS[waiver]
    if (reasons.some((reason) => admitted.includes(reason))) {
      reasons = reasons.filter((reason) => !admitted.includes(reason))
      admittedFor ??= waiver
    }
  }
  return { ready: reasons.length === 0, reasons, ...(admittedFor ? { admittedFor } : {}) }
}

// The review files boss-build's Step 6/7 write in the git dir, and the route file its Step 9
// writes, unless the caller names others.
export function reviewFiles(read, options = {}) {
  const gitDirRead = read('git', ['rev-parse', '--absolute-git-dir'])
  const gitDir = gitDirRead.ok ? gitDirRead.output : ''
  const inGitDir = (name) => (gitDir ? resolve(gitDir, name) : '')
  const reviewVerdictFile = options.reviewVerdictFile ?? inGitDir('boss-build-review-verdict')
  const reviewedHeadFile = options.reviewedHeadFile ?? inGitDir('boss-build-reviewed-head')
  const routeFile = options.routeFile ?? inGitDir('boss-build-ready-route')
  return {
    reviewVerdictFile,
    reviewedHeadFile,
    routeFile,
    reviewVerdict:
      readText(reviewVerdictFile)
        .match(/^REVIEW_VERDICT=(.*)$/m)?.[1]
        ?.trim() ?? '',
    reviewedHead: readText(reviewedHeadFile),
    route: readText(routeFile),
  }
}

// Whether `head` holds content the review did not see: any tree but the reviewed one. A message-only
// rewrite keeps the tree, and a tree that cannot be read counts as changed.
function changedSinceReview(read, reviewedHead, head) {
  if (!sha(reviewedHead) || !sha(head) || reviewedHead.toLowerCase() === head.toLowerCase())
    return false
  const tree = (ref) => read('git', ['rev-parse', '--verify', '--quiet', `${ref}^{tree}`])
  const reviewed = tree(reviewedHead)
  const pushed = tree(head)
  return !reviewed.ok || !pushed.ok || reviewed.output !== pushed.output
}

// Whether this HEAD reflog subject records making the commit, rather than moving onto one.
function madeHere(subject = '') {
  if (/^(cherry-pick|rebase[^:]*): fast-forward$/.test(subject)) return false
  if (/^(commit|cherry-pick|revert)/.test(subject)) return true
  if (/^merge [^:]*: Merge made by/.test(subject)) return true
  return subject.startsWith('rebase') && !subject.includes('(start)')
}

// Whether everything between `from` and `head` provably came from this worktree. Any read that fails
// is false.
// - origin/<branch>'s reflog runs from `head` back to `from` through `update by push` entries only:
//   a fetch or pull entry is someone else's push.
// - HEAD's reflog, which is per-worktree, made every head pushed since `from`. A peer worktree's push
//   logs as a push too, and a later rebase or amend here would give its commit a new oid.
// - It also made every commit `head` adds that no other origin branch holds: FETCH_HEAD leaves no
//   tracking entry.
function pushedFromHere(read, from, head) {
  const branch = read('git', ['symbolic-ref', '--quiet', '--short', 'HEAD'])
  if (!branch.ok) return false
  const reflog = (ref) => read('git', ['reflog', 'show', '--format=%H %gs', ref])
  const tracking = reflog(`refs/remotes/origin/${branch.output}`)
  const local = reflog('HEAD')
  const added = read('git', [
    'rev-list',
    head,
    '--not',
    from,
    `--exclude=origin/${branch.output}`,
    '--remotes=origin',
  ])
  if (!tracking.ok || !local.ok || !added.ok) return false
  const entries = (log) => log.output.split('\n').map((line) => [line.slice(0, 40), line.slice(41)])
  const pushes = entries(tracking)
  const newest = pushes.findIndex(([oid]) => oid === head)
  const oldest = pushes.findLastIndex(([oid], index) => index >= newest && oid === from)
  if (newest < 0 || oldest < 0) return false
  if (pushes.slice(newest, oldest).some(([, subject]) => subject !== 'update by push')) return false
  // Newest first, so the Map keeps each commit's oldest entry: how it first arrived.
  const arrived = new Map(entries(local))
  if (!pushes.slice(newest, oldest).every(([oid]) => madeHere(arrived.get(oid)))) return false
  return added.output
    .split('\n')
    .filter(Boolean)
    .every((oid) => madeHere(arrived.get(oid)))
}

// Why content past the reviewed head may not ride its review, if anything.
function laterChangeReasons(read, reviewedHead, vouchedHead, head) {
  if (!read('git', ['merge-base', reviewedHead, head]).ok) return ['reviewed-head-unrelated']
  return pushedFromHere(read, vouchedHead.toLowerCase(), head.toLowerCase())
    ? []
    : ['later-push-not-proven']
}

// options: {head, vouchedHead, reviewVerdictFile, reviewedHeadFile, routeFile, partial, honourRoute};
// `vouchedHead` (default: the reviewed head) is the newest head already certified, where the proof
// that later content is this worktree's own starts.
// deps: {spawn, cwd}. The partial exception applies when `partial` is true, or when `honourRoute`
// is true and the route file reads `partial`; a caller that sets neither never gets it.
export function readyGateReport(options = {}, deps = {}) {
  const read = commandReader(deps)
  const { reviewVerdict, reviewedHead, route } = reviewFiles(read, options)
  const verdict = readyGate({
    reviewVerdict,
    reviewedHead,
    partial:
      options.partial === true ||
      (options.honourRoute === true && route.toLowerCase() === 'partial'),
  })
  const report = { ...verdict, reviewVerdict, reviewedHead }
  if (!changedSinceReview(read, reviewedHead, options.head)) return report
  const reasons = [
    ...report.reasons,
    ...laterChangeReasons(read, reviewedHead, options.vouchedHead ?? reviewedHead, options.head),
  ]
  return { ...report, ready: reasons.length === 0, reasons, laterChanges: true }
}

export class UsageError extends Error {}

const OPTIONS = {
  'review-verdict-file': { type: 'string' },
  'reviewed-head-file': { type: 'string' },
  'route-file': { type: 'string' },
  partial: { type: 'boolean' },
}

export function main(args, deps = {}) {
  let values
  try {
    ;({ values } = parseArgs({ args, options: OPTIONS, strict: true, allowPositionals: false }))
  } catch (error) {
    throw new UsageError(`ready-gate: ${error.message}`)
  }
  return readyGateReport(
    {
      reviewVerdictFile: values['review-verdict-file'],
      reviewedHeadFile: values['reviewed-head-file'],
      routeFile: values['route-file'],
      partial: values.partial === true,
      honourRoute: true,
    },
    deps,
  )
}

if (isMainModule(import.meta.url)) {
  try {
    const result = main(process.argv.slice(2))
    process.stdout.write(`${JSON.stringify(result)}\n`)
    process.exitCode = result.ready ? 0 : 3
  } catch (error) {
    process.stderr.write(`${error.message}\n`)
    process.exitCode = error instanceof UsageError ? 2 : 1
  }
}
