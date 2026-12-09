import { parseArgs } from 'node:util'

import {
  MERGE_TREE_CLEAN,
  MERGE_TREE_CONFLICTS,
  MERGE_TREE_SKIPPED,
  UNEVALUATED,
  baseDrift,
  formatDriftNote,
  runGit,
} from './base-drift.mjs'
import { generatedPathMatchers, isGenerated } from './generated-paths.mjs'

/** @type {'proceed'} */
export const ACTION_PROCEED = 'proceed'
/** @type {'rebase'} */
export const ACTION_REBASE = 'rebase'
/** @type {'unevaluated'} */
export const ACTION_UNEVALUATED = 'unevaluated'

export const EXIT_PROCEED = 0
export const EXIT_UNEVALUATED = 1
export const EXIT_USAGE = 2
export const EXIT_REBASE = 3

/**
 * @typedef {'proceed'|'rebase'|'unevaluated'} SettleAction
 * @typedef {'fetch-failed'|'behind-unreadable'|'merge-tree-unevaluated'|'base-unchanged'|'base-moved-disjoint'|'conflicts'|'generated-overlap'|'base-moved-clean-overlap'} SettleReason
 * @typedef {ReturnType<typeof baseDrift> & {nextAction: SettleAction, reason: SettleReason, generatedOverlap: string[]}} SettleReport
 * @typedef {{write: (chunk: string) => unknown}} TextWriter
 * @typedef {{stdout: TextWriter, stderr: TextWriter}} CliIo
 */

export const SETTLE_USAGE = `  settle --base <ref> [--head <ref>] [--repo <dir>] [--fetch-failed]
      Decide whether a moving <ref> requires another rebase before continuing.
      Writes a one-line note to stderr and the JSON report to stdout.
      Exit codes: 0 proceed, 3 rebase, 1 unevaluated, 2 usage.
      --head <ref>      grade this ref instead of HEAD
      --repo <dir>      run against this checkout instead of the cwd
      --fetch-failed    the base ref could not be refreshed; grade as unevaluated`

/**
 * @param {ReturnType<typeof baseDrift>} drift
 * @param {SettleAction} nextAction
 * @param {SettleReason} reason
 * @param {string[]} [generatedOverlap]
 * @returns {SettleReport}
 */
function makeReport(drift, nextAction, reason, generatedOverlap = []) {
  return { ...drift, nextAction, reason, generatedOverlap }
}

/**
 * @param {string} repo
 * @param {string} base
 * @param {string[]} intersection
 * @param {typeof runGit} run
 * @returns {string[]}
 */
function findGeneratedOverlap(repo, base, intersection, run) {
  const read = (_command, args) => {
    const res = run(repo, args)
    return { ok: res.status === 0, status: res.status, output: res.stdout }
  }
  const matchers = generatedPathMatchers(read, base)
  if (matchers.length === 0) return []
  return intersection.filter((p) => isGenerated(matchers, p)).sort()
}

/**
 * Decide whether a moving base branch requires another rebase before continuing.
 * @param {{repo: string, base: string, head?: string, fetchFailed?: boolean, run?: typeof runGit}} opts
 * @returns {SettleReport}
 */
export function settle({ repo, base, head = 'HEAD', fetchFailed = false, run = runGit }) {
  const drift = baseDrift({ repo, base, head, fetchFailed, run })
  if (drift.fetchFailed) return makeReport(drift, ACTION_UNEVALUATED, 'fetch-failed')
  if (drift.behind === UNEVALUATED)
    return makeReport(drift, ACTION_UNEVALUATED, 'behind-unreadable')
  if (drift.mergeTree === UNEVALUATED) {
    return makeReport(drift, ACTION_UNEVALUATED, 'merge-tree-unevaluated')
  }
  if (drift.behind === 0) return makeReport(drift, ACTION_PROCEED, 'base-unchanged')
  if (drift.mergeTree === MERGE_TREE_SKIPPED) {
    return makeReport(drift, ACTION_PROCEED, 'base-moved-disjoint')
  }
  if (drift.mergeTree === MERGE_TREE_CONFLICTS) {
    return makeReport(drift, ACTION_REBASE, 'conflicts')
  }
  if (drift.mergeTree === MERGE_TREE_CLEAN) {
    const generatedOverlap = findGeneratedOverlap(repo, base, drift.intersection, run)
    if (generatedOverlap.length > 0) {
      return makeReport(drift, ACTION_REBASE, 'generated-overlap', generatedOverlap)
    }
    return makeReport(drift, ACTION_PROCEED, 'base-moved-clean-overlap')
  }
  return makeReport(drift, ACTION_UNEVALUATED, 'merge-tree-unevaluated')
}

/**
 * One-line human summary of a settle report.
 * @param {SettleReport} report
 * @returns {string}
 */
export function formatSettleNote(report) {
  return `${formatDriftNote(report)} Next: ${report.nextAction} (${report.reason}).`
}

/**
 * Parse `settle` arguments, write the note on stderr and JSON on stdout, and return the exit code
 * (0 proceed, 3 rebase, 1 unevaluated, 2 usage).
 * @param {string[]} args
 * @param {CliIo} [io]
 * @returns {number}
 */
export function runSettleCli(args, io = process) {
  let values
  try {
    ;({ values } = parseArgs({
      args,
      strict: true,
      allowPositionals: false,
      options: {
        base: { type: 'string' },
        head: { type: 'string' },
        repo: { type: 'string' },
        'fetch-failed': { type: 'boolean' },
      },
    }))
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    io.stderr.write(`post-rebase-audit settle: ${message}\n${SETTLE_USAGE}\n`)
    return EXIT_USAGE
  }
  if (!values.base) {
    io.stderr.write(`post-rebase-audit settle: --base is required\n${SETTLE_USAGE}\n`)
    return EXIT_USAGE
  }
  const report = settle({
    repo: values.repo || process.cwd(),
    base: values.base,
    head: values.head || 'HEAD',
    fetchFailed: Boolean(values['fetch-failed']),
  })
  io.stderr.write(`${formatSettleNote(report)}\n`)
  io.stdout.write(`${JSON.stringify(report)}\n`)
  if (report.nextAction === ACTION_PROCEED) return EXIT_PROCEED
  if (report.nextAction === ACTION_REBASE) return EXIT_REBASE
  return EXIT_UNEVALUATED
}
