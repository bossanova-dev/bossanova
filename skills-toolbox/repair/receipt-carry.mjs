#!/usr/bin/env node

// receipt-carry.mjs — may a repair pass's pushed head carry the start head's `boss/build` receipt?
//
//   node receipt-carry.mjs --start-sha <40-hex> --head <40-hex>
//                          [--target-url <url>] [--repo <owner/name>]
//     prints {decision, reasons, startSha, head[, posted]}
//     exit 0 posted (`carry`) · 3 nothing posted (`refused`)
//          1 the post failed, or an internal error · 2 usage error (stderr, nothing printed)
//
// The start head's receipt certifies that the PR had its one clean review round, so the pushed head
// carries it: a repair push gets no further review. A start head with no receipt is refused. The
// post goes through commit-status.mjs, whose ready gate refuses content this worktree did not make
// and push since the start head, and which names the reviewed commit (or a disabled review) on the
// receipt.

import { spawnSync } from 'node:child_process'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { parseArgs } from 'node:util'

import {
  main as commitStatus,
  namedReviewedHead,
  RECEIPT_CONTEXT,
  REVIEW_DISABLED,
} from '../commit-status.mjs'
import { isMainModule } from '../main-module.mjs'
import { commandReader, readyGateReport } from '../build/ready-gate.mjs'

export const DECISIONS = Object.freeze({
  CARRY: 'carry',
  REFUSED: 'refused',
})

const SHA = /^[0-9a-f]{40}$/i
const sha = (value) => typeof value === 'string' && SHA.test(value)
const short = (value) => String(value).slice(0, 12)

/** The decision from the start head's receipt: `success`, `absent`, or `unknown`. */
export function decideCarry({ startReceipt } = {}) {
  if (startReceipt === 'success') return { decision: DECISIONS.CARRY, reasons: [] }
  return {
    decision: DECISIONS.REFUSED,
    reasons: [startReceipt === 'absent' ? 'start-head-not-receipted' : 'start-receipt-unknown'],
  }
}

// The commit the receipt on `receipted` says was reviewed: the one its description names, else, for
// a bossd tree-equal carry, the one the receipt it was carried from names, else `receipted` itself.
// null when a named commit is not in this clone, which the ready gate then refuses.
function reviewedCommit(read, describe, receipted) {
  let target = receipted
  for (let hop = 0; hop < 10; hop += 1) {
    const description = describe(target)
    const named = namedReviewedHead(description)
    const prefix = named ?? description.match(/^carried by bossd from ([0-9a-f]{12})/)?.[1]
    if (!prefix) return target
    const found = read('git', ['rev-parse', '--verify', '--quiet', `${prefix}^{commit}`])
    if (!found.ok || !sha(found.output)) return null
    if (named) return found.output
    target = found.output
  }
  return null
}

function startReceiptState(read) {
  if (read?.verdict === 'present') return read.state === 'success' ? 'success' : 'absent'
  return read?.verdict === 'absent' ? 'absent' : 'unknown'
}

function refuse(report, reason) {
  return { ...report, decision: DECISIONS.REFUSED, reasons: [reason] }
}

/**
 * Read the facts, decide, and post on `carry`.
 * options: {startSha, head, targetUrl, repo}; deps: {spawn (git and gh), cwd}.
 */
export function carryReport(options, deps = {}) {
  const spawn = deps.spawn ?? spawnSync
  const cwd = deps.cwd ?? process.cwd()
  const read = commandReader({ spawn, cwd })
  const startSha = options.startSha.toLowerCase()
  const head = options.head.toLowerCase()
  const repoFlag = options.repo ? ['--repo', options.repo] : []

  const degraded = []
  const descriptions = new Map()
  const receiptOf = (target) => {
    const { result } = commitStatus(
      ['read', '--sha', target, '--context', RECEIPT_CONTEXT, ...repoFlag],
      { spawn },
    )
    if (result.degraded) {
      degraded.push({ read: 'receipt', sha: target, ...result.degraded })
      process.stderr.write(
        `DEGRADED_READ read=receipt transport=${result.degraded.transport} reason=${result.degraded.reason}\n`,
      )
    }
    descriptions.set(target, result.contexts?.[RECEIPT_CONTEXT]?.description ?? '')
    return startReceiptState(result)
  }
  const describe = (target) => {
    if (!descriptions.has(target)) receiptOf(target)
    return descriptions.get(target)
  }
  const startReceipt = receiptOf(startSha)
  const report = { startSha, head }
  if (degraded.length) report.degraded = degraded
  Object.assign(report, decideCarry({ startReceipt }))
  if (report.decision !== DECISIONS.CARRY) return report

  // The ready gate reads its review from files: the start head's receipt is that review.
  const gitDir = read('git', ['rev-parse', '--absolute-git-dir'])
  if (!gitDir.ok) return refuse(report, 'git-dir-unknown')
  const dir = join(gitDir.output, 'boss-repair', 'receipt', short(head))
  mkdirSync(dir, { recursive: true })
  const verdictFile = join(dir, 'review-verdict')
  const reviewedHeadFile = join(dir, 'reviewed-head')
  const verdict = describe(startSha).includes(REVIEW_DISABLED) ? 'disabled' : 'clean'
  writeFileSync(verdictFile, `REVIEW_VERDICT=${verdict}\n`)
  writeFileSync(reviewedHeadFile, `${reviewedCommit(read, describe, startSha) ?? ''}\n`)

  const post = [
    'post',
    '--context',
    RECEIPT_CONTEXT,
    '--state',
    'success',
    '--sha',
    head,
    '--description',
    `Automatic repair pushed ${short(head)}`,
    ...(options.targetUrl ? ['--target-url', options.targetUrl] : []),
    ...repoFlag,
    '--review-verdict-file',
    verdictFile,
    '--reviewed-head-file',
    reviewedHeadFile,
  ]
  report.posted = commitStatus(post, {
    spawn,
    readyGateReport: (gateOptions) =>
      readyGateReport({ ...gateOptions, vouchedHead: startSha }, { spawn, cwd }),
  }).result
  if (report.posted.verdict !== 'refused') return report
  return { ...report, decision: DECISIONS.REFUSED, reasons: report.posted.reasons }
}

export class UsageError extends Error {}

const OPTIONS = {
  'start-sha': { type: 'string' },
  head: { type: 'string' },
  'target-url': { type: 'string' },
  repo: { type: 'string' },
}

export function parseCli(args) {
  let values
  try {
    ;({ values } = parseArgs({ args, options: OPTIONS, strict: true, allowPositionals: false }))
  } catch (error) {
    throw new UsageError(`receipt-carry: ${error.message}`)
  }
  for (const name of ['start-sha', 'head'])
    if (!sha(values[name]))
      throw new UsageError(`receipt-carry: --${name} must be a 40-character hex SHA`)
  const optional = (value) => (typeof value === 'string' && value.trim() !== '' ? value : undefined)
  return {
    startSha: values['start-sha'],
    head: values.head,
    targetUrl: optional(values['target-url']),
    repo: optional(values.repo),
  }
}

export function exitCodeFor(report) {
  if (report.decision !== DECISIONS.CARRY) return 3
  if (report.posted?.verdict === 'posted') return 0
  return report.posted?.verdict === 'refused' ? 3 : 1
}

if (isMainModule(import.meta.url)) {
  try {
    const report = carryReport(parseCli(process.argv.slice(2)))
    process.stdout.write(`${JSON.stringify(report)}\n`)
    process.exitCode = exitCodeFor(report)
  } catch (error) {
    process.stderr.write(`${error instanceof Error ? error.message : String(error)}\n`)
    process.exitCode = error instanceof UsageError ? 2 : 1
  }
}
