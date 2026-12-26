#!/usr/bin/env node
// skills-toolbox/plan/plan-child-fanout.mjs
//
// The deterministic core of boss-plan's EPIC BATCH route: an issue whose sub-issues carry the
// planning-queue label has those children planned together in one session, one recon and one
// drafter for the set, instead of being planned as one ticket itself. Every decision that can be
// computed is computed here; the skill prose only does I/O and feeds this module files.
//
//   parsePlanArgs        `/boss-plan [<ID|Linear URL>] [--team T] [selection flags]`
//   routeSelectedIssue   single | epic-batch | epic-resume | epic-noop | abort
//   initFanoutLedger     this run's batch, its planning order, and why every other child is skipped
//   recordChildOutcome   the only legal status transitions (queued → planned | failed)
//   fanoutSummary        the per-child report rows
//   parentFlipDecision   the parent's epic label before the first child write, then its last write
//                        once nothing is left to plan
//
// The CLI's `route` and `init` also read planning claims. Each side of a race claims its own issue
// first and then reads the other's, so an epic run and an explicit child run can never both go on.
//
// The ledger file is the run's only batch state and `record` its only mutator, written atomically
// (write-then-rename) so a crash mid-write never leaves half a ledger.
//
// PROJECT-AGNOSTIC BY CONSTRUCTION. This module ships inside the published `boss-plan` core. Every
// label and state name resolves through `labelName` / `stateName` against the caller's config; no
// tracker, team, label or MCP server of any one repo is named here.

import { readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { basename, dirname, join } from 'node:path'

import {
  BLOCKER_CLEARED_STATE_TYPES,
  normalizeTicket,
  parseTicketRef,
} from '../epic/bs-epic-lib.mjs'
import { buildGraph, readyTickets } from '../epic/dag-scheduler.mjs'
import { labelKey } from '../label-identity.mjs'
import { hasLivePlanClaim } from '../linear-claim.mjs'
import { isMainModule } from '../main-module.mjs'
import { detectEpicParent, readLabels, readState } from './plan-epic-phase25.mjs'
import { planIdempotencePrecheck } from './plan-run-guards.mjs'
import { issueSlug } from './plan-slug.mjs'
import { hasSelectionFlags, parseSelectionFlags } from '../selection.mjs'
import { labelName, loadSkillConfig, stateName } from '../skill-config.mjs'
import { resolveTrackerAdapter } from '../tracker/adapter.mjs'
import { configForTicket } from '../tracker/linear-teams.mjs'

/** Children one run plans. The rest keep their queue label for a later sweep. */
export const EPIC_BATCH_CAP = 6

export const SKIP_REASONS = Object.freeze({
  archived: 'archived',
  done: 'done',
  alreadyPlanned: 'already-planned',
  underWay: 'under-way',
  noAgentPlanLabel: 'no-agent-plan-label',
  needsHuman: 'needs-human',
  notUnplanned: 'not-unplanned',
  notSelected: 'not-selected',
  claimed: 'claimed',
  batchFull: 'batch-full',
  otherTeam: 'other-team',
})

// Skipped by this run only: the child still waits in the planning queue.
const STILL_QUEUED = new Set([
  SKIP_REASONS.notSelected,
  SKIP_REASONS.claimed,
  SKIP_REASONS.batchFull,
])

// Nothing is left for a planner to do on the child.
const PAST_PLANNING = new Set([
  SKIP_REASONS.alreadyPlanned,
  SKIP_REASONS.underWay,
  SKIP_REASONS.done,
  SKIP_REASONS.otherTeam,
])

export const CHILD_STATUSES = Object.freeze(['queued', 'planned', 'failed'])

// A label carried by some trackers' agent-readiness workflows that is not a pipeline role in the
// skill config. It is stripped from the parent alongside the role labels because a parent that
// still says "agent-friendly" invites a build run onto a container. Removal only: a repo that never
// uses it is unaffected.
const EXTRA_PARENT_STRIP_LABELS = Object.freeze(['agent-friendly'])

const isPlainObject = (value) =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

const hasLabelsField = (issue) =>
  isPlainObject(issue) &&
  (Array.isArray(issue.labels) ||
    (isPlainObject(issue.labels) && Array.isArray(issue.labels.nodes)))

const hasLabel = (issue, name) =>
  readLabels(issue).some((label) => labelKey(label) === labelKey(name))

const fail = (message) => {
  throw new Error(`plan-child-fanout: ${message}`)
}

// --- args --------------------------------------------------------------------------------------

/**
 * Parse boss-plan's own arguments. At most one positional, a bare ticket id or a pasted Linear
 * issue URL (`parseTicketRef`); none means the unplanned sweep. `--team <name>` and the shared
 * selection flags are passed through. Throws on an unknown flag, a second positional, or a
 * positional that is not a ticket ref.
 *
 * @param {string[]} argv
 * @returns {{mode: 'named'|'sweep', ticketId: string|null, team?: string, selectionFlags?: object}}
 */
export function parsePlanArgs(argv = []) {
  const selection = parseSelectionFlags(Array.isArray(argv) ? argv : [])
  if (selection.error) throw new Error(`parsePlanArgs: ${selection.error}`)
  const rest = selection.positionals
  let ticketId = null
  let team = null
  for (let i = 0; i < rest.length; i += 1) {
    const arg = String(rest[i])
    if (arg === '--team') {
      const raw = rest[(i += 1)]
      if (typeof raw !== 'string' || raw.trim() === '' || raw.startsWith('--') || team !== null) {
        throw new Error(`parsePlanArgs: --team requires one non-empty team name, got ${raw}`)
      }
      team = raw.trim()
    } else if (arg.startsWith('--')) {
      throw new Error(`parsePlanArgs: unknown flag ${arg}`)
    } else {
      const ref = parseTicketRef(arg)
      if (!ref) throw new Error(`parsePlanArgs: not a ticket id or Linear URL: ${arg}`)
      if (ticketId !== null) {
        throw new Error(
          `parsePlanArgs: at most one ticket may be named, got ${ticketId} and ${ref}`,
        )
      }
      ticketId = ref
    }
  }
  return {
    mode: ticketId === null ? 'sweep' : 'named',
    ticketId,
    ...(team === null ? {} : { team }),
    ...(hasSelectionFlags(selection.flags) ? { selectionFlags: selection.flags } : {}),
  }
}

// --- route -------------------------------------------------------------------------------------

function assertBundle(bundle) {
  if (!isPlainObject(bundle)) fail('the route bundle must be an object {parent, children}')
  if (!isPlainObject(bundle.parent)) fail('the route bundle carries no parent issue object')
  if (!Array.isArray(bundle.children)) fail('the route bundle children must be an array')
  const parentId = normalizeTicket(bundle.parent).id
  if (typeof parentId !== 'string' || parentId.trim() === '') {
    fail('the parent issue carries neither an identifier nor an id')
  }
  if (!hasLabelsField(bundle.parent)) {
    fail('the route bundle parent carries no labels array')
  }
  bundle.children.forEach((child, index) => {
    if (!isPlainObject(child)) fail(`child #${index + 1} is not an issue object`)
    const id = normalizeTicket(child).id
    if (typeof id !== 'string' || id.trim() === '') {
      fail(`child #${index + 1} carries neither an identifier nor an id`)
    }
  })
}

const isArchived = (issue) => issue.archivedAt !== undefined && issue.archivedAt !== null

// The tracker UUID, which `read-description --id` takes. MCP payloads carry it as `uuid` beside a
// human `id`; raw GraphQL carries it as `id` beside an `identifier`. Null when neither shape says.
const uuidOf = (issue) => {
  if (typeof issue.uuid === 'string' && issue.uuid !== '') return issue.uuid
  if (typeof issue.identifier === 'string' && typeof issue.id === 'string') return issue.id
  return null
}

function isClosed(ticket, config) {
  if (BLOCKER_CLEARED_STATE_TYPES.has(ticket.stateType)) return true
  let done = null
  try {
    done = stateName(config, 'done')
  } catch {
    done = null
  }
  return done !== null && ticket.stateName !== null && labelKey(ticket.stateName) === labelKey(done)
}

const precheck = (child, config) =>
  planIdempotencePrecheck({ issue: child, selectedID: normalizeTicket(child).id, config })

function childConfig(child, config) {
  try {
    return configForTicket(config, normalizeTicket(child).id)
  } catch {
    return null
  }
}

/** Why this child is not waiting to be planned, or null when it is. */
function skipReason(child, shared) {
  const ticket = normalizeTicket(child)
  if (isArchived(child)) return SKIP_REASONS.archived
  const config = childConfig(child, shared)
  if (config === null) return SKIP_REASONS.otherTeam
  if (isClosed(ticket, config)) return SKIP_REASONS.done
  if (precheck(child, config).action === 'noop') return SKIP_REASONS.alreadyPlanned
  if (!hasLabel(child, labelName(config, 'agentPlan'))) {
    return ticket.stateType === 'started' ? SKIP_REASONS.underWay : SKIP_REASONS.noAgentPlanLabel
  }
  if (hasLabel(child, labelName(config, 'needsHuman'))) return SKIP_REASONS.needsHuman
  if (labelKey(ticket.stateName) !== labelKey(stateName(config, 'unplanned'))) {
    return SKIP_REASONS.notUnplanned
  }
  return null
}

/**
 * Decide how boss-plan treats the issue it selected. Precedence:
 *   `abort`       — an ambiguous epic parent (`detectEpicParent`).
 *   `epic-resume` — a boss-plan-built epic parent, unless it is already planned and a child was
 *                   queued under it since.
 *   `epic-batch`  — a live child carries the planning-queue label; or the parent itself is queued
 *                   and its children are past planning, so only the parent write is left. Never
 *                   for a parent a person `named`.
 *   `epic-noop`   — the issue carries the epic label and has children, none labelled: nothing to
 *                   plan, and planning the container as one ticket would be wrong.
 *   `single`      — everything else; today's single-ticket path.
 *
 * @param {{parent: object, children: object[], config: object, named?: boolean}} input
 * @returns {{verdict: 'single'|'epic-batch'|'epic-resume'|'epic-noop'|'abort', parentId: string,
 *            childCount: number, labelledCount: number, reasons: string[]}}
 */
export function routeSelectedIssue({ parent, children, config, named = false } = {}) {
  assertBundle({ parent, children })
  const parentId = normalizeTicket(parent).id
  const own = configForTicket(config, parentId)
  const agentPlan = labelName(own, 'agentPlan')
  const epicLabel = labelName(own, 'epic')
  const live = children.filter((child) => !isArchived(child))
  const labelled = live.filter((child) => {
    const names = childConfig(child, config)
    return names !== null && hasLabel(child, labelName(names, 'agentPlan'))
  })
  const base = { parentId, childCount: live.length, labelledCount: labelled.length }

  const epic = detectEpicParent(parent)
  const parentUnplanned = labelKey(readState(parent)) === labelKey(stateName(own, 'unplanned'))
  if (
    epic.isEpicParent &&
    (epic.ambiguous || parentUnplanned || !live.some((child) => skipReason(child, config) === null))
  ) {
    return {
      ...base,
      verdict: epic.ambiguous ? 'abort' : 'epic-resume',
      reasons: epic.reasons,
    }
  }
  if (labelled.length > 0) {
    return {
      ...base,
      verdict: 'epic-batch',
      reasons: [`${labelled.length} of ${live.length} child(ren) carry "${agentPlan}"`],
    }
  }
  const isEpic = hasLabel(parent, epicLabel)
  const reasons = live.map((child) => skipReason(child, config))
  const alreadyPlanned = live.filter((_, index) => reasons[index] === SKIP_REASONS.alreadyPlanned)
  // A child can be hand-filed past planning, so on a parent not labelled an epic only a planned one
  // shows a batch ran here.
  const batchRan = isEpic
    ? alreadyPlanned.length > 0 ||
      (live.length > 0 && reasons.every((reason) => PAST_PLANNING.has(reason)))
    : alreadyPlanned.some((child) => !precheck(child, childConfig(child, config)).skippedPlanning)
  if (!named && hasLabel(parent, agentPlan) && batchRan) {
    return {
      ...base,
      verdict: 'epic-batch',
      reasons: [`no child is left to plan; the parent still carries "${agentPlan}"`],
    }
  }
  if (live.length > 0 && isEpic) {
    return {
      ...base,
      verdict: 'epic-noop',
      reasons: [
        `the issue carries "${epicLabel}" and has ${live.length} child(ren), none labelled "${agentPlan}" — nothing to plan; label children "${agentPlan}"`,
      ],
    }
  }
  return {
    ...base,
    verdict: 'single',
    reasons: [
      live.length === 0
        ? 'the issue has no live children'
        : `none of its ${live.length} child(ren) carry "${agentPlan}" and it carries no "${epicLabel}" label`,
    ],
  }
}

// --- init --------------------------------------------------------------------------------------

// Urgent first, None last: 1 > 2 > 3 > 4 > 0 (the dag-scheduler total order).
const PRIORITY_ORDER = [1, 2, 3, 4, 0]
const priorityRank = (priority) => {
  const index = PRIORITY_ORDER.indexOf(priority)
  return index === -1 ? PRIORITY_ORDER.length : index
}
const createdMs = (value) => {
  const ms = new Date(value).getTime()
  return Number.isNaN(ms) ? Number.POSITIVE_INFINITY : ms
}
function byPriorityOldestId(a, b) {
  const rank = priorityRank(a.priority) - priorityRank(b.priority)
  if (rank !== 0) return rank
  const left = createdMs(a.createdAt)
  const right = createdMs(b.createdAt)
  if (left !== right) return left < right ? -1 : 1
  if (a.id === b.id) return 0
  return String(a.id) < String(b.id) ? -1 : 1
}

/**
 * Topological order over the existing intra-sibling `blockedBy` edges (a blocker before its
 * dependent), ties broken by priority, oldest `createdAt`, then id. The ready set comes from the
 * shared `readyTickets`; the pick within it is by priority rather than by unlock count, because
 * planning has no merge critical path to shorten. A cycle does not abort: the whole set falls back
 * to priority order with a warning naming the ids caught in it.
 */
function planningOrder(tickets) {
  const nodes = tickets.map(({ id, blockedBy, priority, createdAt }) => ({
    id,
    blockedBy: Array.isArray(blockedBy) ? blockedBy : [],
    priority,
    createdAt,
  }))
  const graph = buildGraph(nodes)
  // Blockers outside the eligible set (done, skipped or foreign tickets) never gate planning.
  const externallyCleared = new Set([...graph.externalBlockers.values()].flat())
  const placed = new Set()
  const order = []
  while (order.length < nodes.length) {
    const ready = readyTickets(graph, {
      merged: placed,
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared,
    })
    if (ready.length === 0) {
      const stuck = nodes.filter((node) => !placed.has(node.id)).map((node) => node.id)
      return {
        order: [...nodes].sort(byPriorityOldestId).map((node) => node.id),
        warnings: [
          `cycle among existing blockedBy edges between ${stuck.join(', ')} — fell back to priority order`,
        ],
      }
    }
    const next = [...ready].sort(byPriorityOldestId)[0]
    placed.add(next.id)
    order.push(next.id)
  }
  return { order, warnings: [] }
}

/**
 * Build this run's ledger from the hydrated route bundle. Every child outside the batch lands in
 * `skipped` with its reason. `only` limits the batch to the ids a sweep selected; `claimed` names
 * children another run holds, which are dropped before the cap is applied.
 *
 * @param {{parent: object, children: object[], config: object, runScratch?: string,
 *          only?: string[]|null, claimed?: Set<string>}} input
 * @returns {object} the ledger
 */
export function initFanoutLedger({
  parent,
  children,
  config,
  runScratch = '',
  only = null,
  claimed = new Set(),
} = {}) {
  assertBundle({ parent, children })
  const parentTicket = normalizeTicket(parent)
  const skipped = []
  const eligible = []
  const siblingIds = []

  for (const child of children) {
    const ticket = normalizeTicket(child)
    if (!isArchived(child)) siblingIds.push(ticket.id)
    let reason = skipReason(child, config)
    if (reason === null && only && !only.includes(ticket.id)) reason = SKIP_REASONS.notSelected
    if (reason === null && claimed.has(ticket.id)) reason = SKIP_REASONS.claimed
    if (reason === null) eligible.push({ ...ticket, uuid: uuidOf(child) })
    else skipped.push({ id: ticket.id, title: ticket.title ?? '', reason })
  }

  const planned = planningOrder(eligible)
  const order = planned.order.slice(0, EPIC_BATCH_CAP)
  const byId = new Map(eligible.map((ticket) => [ticket.id, ticket]))
  for (const id of planned.order.slice(EPIC_BATCH_CAP)) {
    skipped.push({ id, title: byId.get(id).title ?? '', reason: SKIP_REASONS.batchFull })
  }
  const entries = {}
  for (const id of order) {
    const { title, uuid } = byId.get(id)
    entries[id] = {
      title: title ?? '',
      uuid,
      planPath: join(runScratch, `${issueSlug(id, title)}.md`),
      status: 'queued',
      reason: null,
    }
  }

  return {
    version: 2,
    sweep: only !== null,
    parentId: parentTicket.id,
    parentUuid: uuidOf(parent),
    parentTitle: parentTicket.title ?? '',
    order,
    siblingIds,
    children: entries,
    skipped,
    warnings: planned.warnings,
  }
}

// --- record ------------------------------------------------------------------------------------

function assertLedger(ledger) {
  if (!isPlainObject(ledger)) fail('the ledger must be an object')
  if (!Array.isArray(ledger.order) || !isPlainObject(ledger.children)) {
    fail('the ledger carries no order/children — was it written by `init`?')
  }
  for (const id of ledger.order) {
    const child = ledger.children[id]
    if (!isPlainObject(child) || !CHILD_STATUSES.includes(child.status)) {
      fail(`ledger child ${id} has no valid status`)
    }
  }
}

/**
 * Apply one child outcome. `queued → planned` (its writes verified) and `queued → failed` are the
 * only legal transitions; an unknown, skipped or terminal child throws.
 *
 * @param {object} ledger
 * @param {string} childId
 * @param {'planned'|'failed'} outcome
 * @param {{reason?: string|null}} [options]
 * @returns {{ledger: object, child: object}}
 */
export function recordChildOutcome(ledger, childId, outcome, { reason = null } = {}) {
  assertLedger(ledger)
  const next = structuredClone(ledger)
  const child = next.children[childId]
  if (!isPlainObject(child)) {
    const skipped = (next.skipped ?? []).find((row) => row?.id === childId)
    fail(
      skipped
        ? `child ${childId} was skipped (${skipped.reason}) and cannot be recorded`
        : `child ${childId} is not in this ledger`,
    )
  }
  if (outcome !== 'planned' && outcome !== 'failed') {
    fail(`unknown outcome ${outcome} — expected planned or failed`)
  }
  if (child.status !== 'queued') {
    fail(`illegal transition for ${childId}: ${child.status} → ${outcome}`)
  }
  child.status = outcome
  child.reason = outcome === 'failed' ? (reason ?? 'unspecified') : reason
  return { ledger: next, child: { id: childId, ...child } }
}

// --- summary / parent flip ---------------------------------------------------------------------

/**
 * The per-child report: every ledger child in planning order, then every skipped child.
 * `ok` is true only when the batch is complete and nothing failed.
 */
export function fanoutSummary(ledger) {
  assertLedger(ledger)
  const counts = { planned: 0, failed: 0, queued: 0, skipped: 0 }
  const rows = []
  for (const id of ledger.order) {
    const child = ledger.children[id]
    counts[child.status] += 1
    const outcome =
      child.status === 'failed' ? `failed: ${child.reason ?? 'unspecified'}` : child.status
    rows.push({ id, title: child.title ?? '', outcome })
  }
  for (const row of Array.isArray(ledger.skipped) ? ledger.skipped : []) {
    counts.skipped += 1
    rows.push({ id: row.id, title: row.title ?? '', outcome: `skipped: ${row.reason}` })
  }
  const complete = counts.queued === 0
  return {
    parentId: ledger.parentId,
    complete,
    ok: complete && counts.failed === 0,
    counts,
    rows,
  }
}

/**
 * The single parent write, last: labels = existing ∪ {epic} minus the planning-queue,
 * build-exposure and needs-human labels (read-merge-write — `moveState` `labels` replaces the
 * set), and the planned state only when the parent sits in the unplanned state. The description,
 * estimate and attachments are never part of it. A parent that is not itself queued is never
 * written, nor is one a sweep finds labelled needs-human. Any child still queued (here or for a
 * later sweep) or failed ⇒ `flip: false`, as does an epic where no child was ever planned.
 *
 * `start` asks for the write a batch makes before its first child write: the epic label alone. A run
 * that stops part-way then leaves an epic, not a ticket the next sweep would plan beside its children.
 *
 * @param {{ledger: object, parent: object, config: object, start?: boolean}} input
 * @returns {{flip: boolean, write?: boolean, id?: string, labels?: string[], state?: string|null,
 *            added?: string[], removed?: string[], reasons: string[]}}
 */
export function parentFlipDecision({ ledger, parent, config, start = false } = {}) {
  const summary = fanoutSummary(ledger)
  if (!isPlainObject(parent)) fail('the parent payload must be an issue object')
  const parentIds = [parent.identifier, parent.id, parent.uuid].filter(
    (value) => typeof value === 'string',
  )
  if (!parentIds.includes(ledger.parentId)) {
    fail(
      `the parent payload (${parentIds.join(' / ')}) is not the ledger parent ${ledger.parentId}`,
    )
  }
  if (!hasLabelsField(parent)) {
    fail('the parent payload carries no labels array')
  }
  const agentPlan = labelName(config, 'agentPlan')
  if (!hasLabel(parent, agentPlan)) {
    return { flip: false, reasons: [`the parent carries no "${agentPlan}" label — untouched`] }
  }
  const needsHuman = labelName(config, 'needsHuman')
  if (ledger.sweep === true && hasLabel(parent, needsHuman)) {
    return { flip: false, reasons: [`the parent carries "${needsHuman}" — untouched by a sweep`] }
  }
  const epicLabel = labelName(config, 'epic')
  const isEpic = hasLabel(parent, epicLabel)
  if (start) {
    const added = isEpic ? [] : [epicLabel]
    return {
      flip: false,
      write: !isEpic,
      id: ledger.parentId,
      labels: [...readLabels(parent), ...added],
      state: null,
      added,
      removed: [],
      reasons: [`the parent ${isEpic ? 'already carries' : 'gains'} "${epicLabel}"`],
    }
  }
  const skipped = Array.isArray(ledger.skipped) ? ledger.skipped : []
  const waiting =
    summary.counts.queued + skipped.filter((row) => STILL_QUEUED.has(row?.reason)).length
  if (waiting > 0) {
    return {
      flip: false,
      reasons: [`${waiting} child(ren) still queued — the parent is untouched`],
    }
  }
  if (summary.counts.failed > 0) {
    const failed = ledger.order.filter((id) => ledger.children[id].status === 'failed')
    return {
      flip: false,
      reasons: [
        `${failed.length} child(ren) failed (${failed.join(', ')}) — the parent is untouched`,
      ],
    }
  }

  const alreadyPlanned = skipped.filter((row) => row?.reason === SKIP_REASONS.alreadyPlanned).length
  const live = skipped.filter((row) => row?.reason !== SKIP_REASONS.archived)
  const allPast = live.length > 0 && live.every((row) => PAST_PLANNING.has(row?.reason))
  if (summary.counts.planned === 0 && alreadyPlanned === 0 && !(isEpic && allPast)) {
    return {
      flip: false,
      reasons: ['no child was planned this run or earlier — the parent is untouched'],
    }
  }

  const strip = [
    agentPlan,
    labelName(config, 'agentBuild'),
    needsHuman,
    ...EXTRA_PARENT_STRIP_LABELS,
  ]
  const stripKeys = new Set(strip.map(labelKey))
  const current = readLabels(parent)
  const removed = current.filter((label) => stripKeys.has(labelKey(label)))
  const labels = current.filter((label) => !stripKeys.has(labelKey(label)))
  const added = []
  if (!labels.some((label) => labelKey(label) === labelKey(epicLabel))) {
    labels.push(epicLabel)
    added.push(epicLabel)
  }
  const unplanned = stateName(config, 'unplanned')
  const planned = stateName(config, 'planned')
  const currentState = readState(parent)
  const state = labelKey(currentState) === labelKey(unplanned) ? planned : null
  return {
    flip: true,
    write: added.length > 0 || removed.length > 0 || state !== null,
    id: ledger.parentId,
    labels,
    state,
    added,
    removed,
    reasons: [
      `${summary.counts.planned} child(ren) planned (${alreadyPlanned} already planned)`,
      state === null
        ? `the parent is in "${currentState}", not "${unplanned}" — its state is kept`
        : `the parent moves "${unplanned}" → "${planned}"`,
    ],
  }
}

// --- files -------------------------------------------------------------------------------------

/**
 * Write the ledger atomically: serialise first (a throw leaves the file untouched), write a
 * sibling temp file, then rename over the target.
 */
export function writeLedgerFile(path, ledger) {
  const text = `${JSON.stringify(ledger, null, 2)}\n`
  const tmp = join(dirname(path), `.${basename(path)}.${process.pid}.tmp`)
  try {
    writeFileSync(tmp, text)
    renameSync(tmp, path)
  } catch (error) {
    rmSync(tmp, { force: true })
    throw error
  }
}

const readJSON = (path) => {
  let raw
  try {
    raw = readFileSync(path, 'utf8')
  } catch (error) {
    fail(`cannot read ${path}: ${error.message}`)
  }
  try {
    return JSON.parse(raw)
  } catch (error) {
    fail(`${path} is not JSON: ${error.message}`)
  }
}

function flagValue(argv, flag) {
  const index = argv.indexOf(flag)
  if (index === -1) return null
  const value = argv[index + 1]
  if (typeof value !== 'string' || value === '' || value.startsWith('--')) {
    fail(`${flag} requires a value`)
  }
  return value
}

const USAGE =
  'usage: plan-child-fanout.mjs args [--] <argv…> | route <bundle.json> [--named] | init <bundle.json> <ledger.json> [--children id,id] | record <ledger.json> <child-id> <planned|failed> [--reason r] | summary <ledger.json> | parent-flip <ledger.json> <parent.json> [--start]'

// Age alone decides, so a claim whose owner died still counts until it goes stale.
async function claimReader({ env, resolveAdapter, now }) {
  const adapter = resolveAdapter({ env })
  if (typeof adapter.readClaimComments !== 'function') return null
  return async (id) => {
    const { comments } = await adapter.readClaimComments(id)
    return hasLivePlanClaim(comments, { now: new Date(now).toISOString() })
  }
}

/**
 * The child's side of the race: a live planning claim on the parent means an epic run is planning
 * this issue now. A parent named by URL sits in another repository, where no run can claim it.
 */
async function epicClaimVerdict(bundle, reader) {
  const epicId = bundle.parent?.parentId
  if (typeof epicId !== 'string' || epicId === '' || epicId.includes('://')) return null
  const isClaimed = await reader()
  if (!isClaimed) return { claimCheck: 'unsupported' }
  if (!(await isClaimed(epicId))) return null
  return {
    verdict: 'epic-claimed',
    epicId,
    reasons: [`${epicId} has a live planning claim, so its epic run plans this issue`],
  }
}

/**
 * The epic's side: drop each child another run holds. Only children that would enter the batch are
 * read, so a 30-child epic costs a few reads rather than thirty.
 */
async function initUnclaimed(input, reader) {
  const claimed = new Set()
  const read = new Set()
  for (;;) {
    const ledger = initFanoutLedger({ ...input, claimed })
    const unread = ledger.order.filter((id) => !read.has(id))
    if (unread.length === 0) return ledger
    const isClaimed = await reader()
    if (!isClaimed) return ledger
    for (const id of unread) {
      read.add(id)
      if (await isClaimed(id)) claimed.add(id)
    }
  }
}

/**
 * CLI. Every verb prints exactly one JSON object on stdout. Exit 0 on any verdict, 1 on bad input
 * (named on stderr), 2 on a usage error.
 */
export async function runCli(
  argv,
  {
    now = Date.now(),
    cwd = process.cwd(),
    env = process.env,
    resolveAdapter = resolveTrackerAdapter,
  } = {},
) {
  const [cmd, first, second, third] = argv
  const print = (value) => process.stdout.write(`${JSON.stringify(value)}\n`)
  const config = () => loadSkillConfig({ cwd })
  const reader = () => claimReader({ env, resolveAdapter, now })
  try {
    if (cmd === 'args') {
      const rest = argv.slice(1)
      print(parsePlanArgs(rest[0] === '--' ? rest.slice(1) : rest))
      return 0
    }
    if (cmd === 'route' && first) {
      const bundle = readJSON(first)
      const route = routeSelectedIssue({
        ...bundle,
        config: config(),
        named: argv.includes('--named'),
      })
      const single = route.verdict === 'single'
      print({ ...route, ...(single ? await epicClaimVerdict(bundle, reader) : null) })
      return 0
    }
    if (cmd === 'init' && first && second) {
      const bundle = readJSON(first)
      const only = flagValue(argv, '--children')
      const ledger = await initUnclaimed(
        {
          ...bundle,
          config: config(),
          runScratch: dirname(second),
          only: only === null ? null : only.split(','),
        },
        reader,
      )
      writeLedgerFile(second, ledger)
      print({
        parentId: ledger.parentId,
        order: ledger.order,
        skipped: ledger.skipped,
        warnings: ledger.warnings,
      })
      return 0
    }
    if (cmd === 'record' && first && second && third) {
      const { ledger, child } = recordChildOutcome(readJSON(first), second, third, {
        reason: flagValue(argv, '--reason'),
      })
      writeLedgerFile(first, ledger)
      print(child)
      return 0
    }
    if (cmd === 'summary' && first) {
      print(fanoutSummary(readJSON(first)))
      return 0
    }
    if (cmd === 'parent-flip' && first && second) {
      print(
        parentFlipDecision({
          ledger: readJSON(first),
          parent: readJSON(second),
          config: configForTicket(config(), readJSON(first)?.parentId),
          start: argv.includes('--start'),
        }),
      )
      return 0
    }
  } catch (error) {
    process.stderr.write(`${error?.message ?? error}\n`)
    return 1
  }
  process.stderr.write(`${USAGE}\n`)
  return 2
}

if (isMainModule(import.meta.url)) {
  process.exitCode = await runCli(process.argv.slice(2))
}
