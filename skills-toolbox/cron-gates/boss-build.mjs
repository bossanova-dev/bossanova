#!/usr/bin/env node
// Cron gate for boss-build.
// The scan uses the configured tracker team, matching the worker’s list verb. A repository that lists
// several Linear teams is scanned team by team: work in any of them opens the gate, and a team that
// cannot be read is named on stderr and decides the outcome (69) only when no other team has work.
//
// Exit 0 (run the implementer) iff at least one tracker issue is in the configured
// planned state (`trackerConfigFor(config).states.planned`), carries the
// `agent-build` label, AND is not blocked by an uncleared
// blocker. Completed/canceled states and merged PRs clear strictly; configured review-state
// blockers with green, open, non-draft PRs are prefiltered and confirmed with Step 2’s
// selection-mode blocker test (Key changes paths read from the description, file-disjointness,
// fail closed).
//
// Still a LOOSE superset of the skill's exact filter: it reads descriptions only when
// confirming soft-cleared candidates, so a rare false-positive (fires, finds only tickets
// with no readable plan attachment and no title or description text, exits NO_CHANGE) is
// possible. It scans the same candidate window the skill selects from (Step 2's
// `list_issues … limit=250`), so within that window it is never a false-negative — it cannot
// skip a run while an unblocked candidate the skill would have picked exists.
//
// Selection: the scan is `stageSelectionQuery(config, 'build', flags)` — the planned
// state, AND the build label, AND NOT `needs-human`, narrowed by `trackerConfig.<adapter>.selection`
// (shared block, then `stages.build`) and by the shared selection flags passed on the gate command
// line (`--label`, `--exclude-label`, `--assignee`, `--creator`, `--project` and their `--exclude-`
// forms), per slot, flag first. Any other argument is refused (exit 69): a token this gate ignored
// would be a filter the operator believes is applied.
//
// Opt-in open-PR limit: `--max-open-prs N` exits 1 while the repository has N or more open PRs
// (drafts included, read through `gh`), before the tracker scan. An unreadable count exits 69.
//
// NARROWING IS NOT SAFE ON ITS OWN. The worker must select through the tracker CLI's
// `list-planned` verb with the same flags, which derives its query from the same
// `stageSelectionQuery`, and stop rather than fall back to the unfiltered descriptor.
//
// Outcomes: 0 = work, 1 = no work, 69 = could not evaluate.
// Fail-closed: missing key, network failure, or API error exits non-zero with a
// one-line reason on stderr (captured in the scheduler's gate_output log).
//
// Register on the cron job (gate cwd = repo root):
//   node skills-toolbox/cron-gates/boss-build.mjs [selection flags...]
// A repo that carries no skills-toolbox/ (and a launcher wrapper that execs this gate) runs the
// INSTALLED global copy instead, via the recipe in boss-build's references/cron-gate.md:
//   ~/.claude/skills/boss-build/toolbox/cron-gates/boss-build.mjs   (Codex: ~/.codex/skills/...)
// That copy picks up a repo-side edit to this file only after the install is refreshed
// (`boss skills sync`); toolbox-drift.mjs is the probe that reports the two diverging.

import { createPrLookup } from '../build/blocker-pr-facts.mjs'
import { evaluateBlockerRows } from '../build/blocker-verdict.mjs'
import { originRepo } from '../build/stack-parent.mjs'
import { checkOpenPrLimit, createOpenPrLister, readOpenPrLimit } from '../build/open-pr-limit.mjs'
import { gateExit, gateFail } from '../linear-gate-lib.mjs'
import { isMainModule } from '../main-module.mjs'
import { describeEmptyScan, gateSelectionFlags } from '../selection.mjs'
import { resolveTrackerAdapter } from '../tracker/adapter.mjs'
import { gateTeams, teamScopes } from '../tracker/linear-team-scan.mjs'
import { loadSkillConfig, stageSelectionQuery, trackerConfigFor } from '../skill-config.mjs'

const MAX_REPORTED_REJECTED = 3

/** @typedef {{ id: string, verdict: string, blockers: Array<{ id: string, prs: string[], clearance: string }>, noPaths: boolean }} RejectedCandidate */

/** @param {RejectedCandidate} entry */
function formatRejectedCandidate(entry) {
  if (entry.noPaths) return `${entry.id} (no Key changes paths)`
  const held = entry.blockers
    .filter((blocker) => !['cleared', 'review-clearable'].includes(blocker.clearance))
    .map((blocker) =>
      blocker.prs.length > 0 ? `${blocker.id} PR ${blocker.prs.join(', ')}` : blocker.id,
    )
  const detail = held.length > 0 ? held.join(', ') : entry.verdict
  return `${entry.id} (${detail})`
}

/** @param {RejectedCandidate[]} rejected */
function formatRejectionSuffix(rejected) {
  if (rejected.length === 0) return ''
  const listed = rejected.slice(0, MAX_REPORTED_REJECTED).map(formatRejectedCandidate).join(', ')
  const tail = rejected.length > MAX_REPORTED_REJECTED ? ', …' : ''
  return `; ${rejected.length} review-clearable candidate(s) failed Step 2's file test: ${listed}${tail}`
}

/**
 * Decide the gate from an injected config, tracker and argv, and say what it filtered on.
 *
 * Split out of the entry point below so the decision is reachable from a unit test with a synthetic
 * config: the module-level code exits the process. `stderr` names a team that could not be read
 * while another had work.
 *
 * @returns {Promise<{hasWork: boolean, reason: string|null}>} `reason` is null when there IS work.
 */
export async function evaluateBossBuildGate({
  config,
  tracker,
  argv = [],
  prLookup = createPrLookup(),
  listOpenPrs = createOpenPrLister(),
  stderr = process.stderr,
}) {
  const { limit, rest } = readOpenPrLimit(argv)
  const flags = gateSelectionFlags('boss-build', rest)
  const query = stageSelectionQuery(config, 'build', flags)
  const openPrs = await checkOpenPrLimit({ limit, listOpenPrs })
  if (openPrs.blocked) return { hasWork: false, reason: `boss-build gate: ${openPrs.reason}` }
  const scopes = teamScopes(config, tracker)
  if (scopes === null) return scanForWork({ config, tracker, query, prLookup })
  return gateTeams(
    'boss-build',
    scopes,
    (team) =>
      scanForWork({
        config: team.config,
        tracker: team.adapter,
        query: stageSelectionQuery(team.config, 'build', flags),
        prLookup,
      }),
    { stderr },
  )
}

/**
 * @param {{config: any, tracker: any, query: ReturnType<typeof stageSelectionQuery>, prLookup: any}} scan
 * @returns {Promise<{hasWork: boolean, reason: string|null}>}
 */
async function scanForWork({ config, tracker, query, prLookup }) {
  // The whole query — state, the build label, the needs-human exclusion and the selection — comes
  // from the one helper the worker's `list-planned` verb also reads, so the gate and the worker
  // cannot narrow differently.
  /** @type {RejectedCandidate[]} */
  const rejected = []
  /** @type {string[]} */
  const failures = []
  /** @param {string} id */
  const confirmSoftCleared = async (id) => {
    try {
      const {
        rows: [row],
        dependentPathCounts,
      } = await evaluateBlockerRows({
        ids: [id],
        mode: 'selection',
        tracker,
        prLookup,
        config,
        stack: { repo: originRepo() },
      })
      if (row.verdict === 'unblocked') return true
      rejected.push({ ...row, noPaths: dependentPathCounts[id] === 0 })
      return false
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error)
      failures.push(`${id}: ${message}`)
      return false
    }
  }
  const hasWork = await tracker.hasUnblockedWork(query, {
    prLookup,
    inReviewState: trackerConfigFor(config).states.inReview,
    confirmSoftCleared,
  })
  if (!hasWork && failures.length > 0) {
    throw new Error(
      `boss-build gate: could not confirm ${failures.length} review-clearable candidate(s): ${failures[0]}`,
    )
  }
  return {
    hasWork,
    reason: hasWork
      ? null
      : describeEmptyScan('boss-build', query, { unblocked: true }) +
        formatRejectionSuffix(rejected),
  }
}

/**
 * Run the gate on an argv and exit with its outcome. A wrapper entry point that adds fixed
 * arguments calls this, so it and this module's own entry point share one decision.
 *
 * @param {string[]} argv
 * @param {Partial<Parameters<typeof evaluateBossBuildGate>[0]> & Parameters<typeof gateExit>[2]} [deps]
 *   replaces the gate's inputs and its exit sink in tests.
 */
export async function runBossBuildGate(argv, { exit, stderr, ...inputs } = {}) {
  try {
    const { hasWork, reason } = await evaluateBossBuildGate({
      ...inputs,
      ...(stderr ? { stderr } : {}),
      config: inputs.config ?? loadSkillConfig({ bindTeam: false }),
      tracker: inputs.tracker ?? resolveTrackerAdapter({ bindTeam: false }),
      argv,
    })
    gateExit(hasWork, reason, { exit, stderr })
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err)
    gateFail(message.startsWith('boss-build gate: ') ? message : `boss-build gate: ${message}`, {
      exit,
      stderr,
    })
  }
}

if (isMainModule(import.meta.url)) await runBossBuildGate(process.argv.slice(2))
