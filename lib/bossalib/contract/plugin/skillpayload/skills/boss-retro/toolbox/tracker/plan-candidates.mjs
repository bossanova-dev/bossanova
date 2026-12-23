import { labelKey } from '../label-identity.mjs'
import { hasLivePlanClaim } from '../linear-claim.mjs'
import { openBlockers } from '../linear-deps-lib.mjs'
import { CLOSED_STATE_TYPES } from '../rank-work.mjs'
import { unmodelledReferenceTokens } from './reference-forms.mjs'

/**
 * One planning run's work. An epic unit's `identifier` is the parent the run claims; its `children`
 * are the rows the sweep selected, in build order.
 * @typedef {{identifier: string, [key: string]: any}} CandidateRow
 * @typedef {{kind: 'issue'} & CandidateRow} IssueUnit
 * @typedef {{kind: 'epic', identifier: string, parent: CandidateRow, children: CandidateRow[]}} EpicUnit
 */

/** Units one sweep tries before it stops, so refused units neither block the queue nor cost a whole run. */
export const SWEEP_UNIT_LIMIT = 3

function earliestLiveClaim(comments, now) {
  return comments
    .filter((comment) => hasLivePlanClaim([comment], { now }))
    .sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt))[0]
}

/** Split the claim evidence off a row, refusing a row whose adapter did not read it. */
function readClaims(row, excludeLabels) {
  const { planClaimComments: own, ...candidate } = row
  if (!Array.isArray(own))
    throw new Error(`planClaimSelection: ${row.identifier} is missing a planClaimComments array`)
  if (!row.parent) return { candidate, own, parentClaims: null, lockable: false }
  const { planClaimComments: parentClaims, labels, ...parent } = row.parent
  // null is an answer: the adapter cannot claim that parent, so its children stay single tickets.
  if (parentClaims !== null && !Array.isArray(parentClaims))
    throw new Error(
      `planClaimSelection: ${row.identifier} is missing its parent's planClaimComments array`,
    )
  const excluded = new Set(excludeLabels.map(labelKey))
  // A label that keeps an issue out of the queue also keeps a sweep from claiming it as an epic.
  const lockable =
    parentClaims !== null &&
    Array.isArray(labels?.nodes) &&
    !labels.nodes.some(({ name }) => excluded.has(labelKey(name)))
  return { candidate: { ...candidate, parent }, own, parentClaims, lockable }
}

/**
 * Group plannable rows into units. Two or more children of one open, claimable parent form an epic;
 * so does one child of a parent that is itself queued, because the parent is a container and only
 * the run holding it can move it on. A unit sits where its best-ranked child sat.
 */
function groupUnits(plannable, rows, excluded) {
  const queued = new Set(rows.map((row) => row.identifier))
  const containers = new Set(
    rows.map((row) => row.parent?.identifier).filter((identifier) => queued.has(identifier)),
  )
  const children = new Map()
  for (const { candidate, lockable } of plannable) {
    const parent = candidate.parent
    if (
      !lockable ||
      containers.has(candidate.identifier) ||
      CLOSED_STATE_TYPES.has(parent.state?.type)
    )
      continue
    children.set(parent.identifier, [...(children.get(parent.identifier) ?? []), candidate])
  }
  const isEpic = (identifier) =>
    (children.get(identifier)?.length ?? 0) >= (queued.has(identifier) ? 1 : 2)
  /** @type {(IssueUnit | EpicUnit)[]} */
  const units = []
  for (const { candidate } of plannable) {
    const { identifier, parent } = candidate
    const siblings = parent && isEpic(parent.identifier) ? children.get(parent.identifier) : []
    if (siblings.includes(candidate)) {
      if (siblings[0] === candidate)
        units.push({ kind: 'epic', identifier: parent.identifier, parent, children: siblings })
    } else if (!containers.has(identifier)) units.push({ kind: 'issue', ...candidate })
    else if (!isEpic(identifier)) excluded.push({ identifier, reason: 'children-excluded' })
  }
  return units
}

/**
 * Select planning work using the same liveness rule as claim arbitration.
 * @param adapter
 * @param query
 * @param {{now?: string, tolerated?: Set<string>}} [options]
 */
export async function selectPlanCandidates(
  adapter,
  query,
  { now = new Date().toISOString(), tolerated } = {},
) {
  const claimAware = adapter.planClaimSelection === true
  const rows = await adapter.selectPlanned(claimAware ? { ...query, planClaims: true } : query)
  const plannable = [],
    excluded = []
  for (const row of rows) {
    const { identifier } = row
    const { candidate, own, parentClaims, lockable } = claimAware
      ? readClaims(row, query.excludeLabels ?? [])
      : { candidate: row, own: [], parentClaims: null, lockable: false }
    const ownClaim = earliestLiveClaim(own, now)
    const parentClaim = earliestLiveClaim(parentClaims ?? [], now)
    const tokens =
      tolerated === undefined
        ? []
        : unmodelledReferenceTokens(candidate.description, {
            rewrites: adapter.referenceRewrites ?? [],
            tolerated,
          })
    if (ownClaim)
      excluded.push({ identifier, reason: 'live-plan-claim', claimCreatedAt: ownClaim.createdAt })
    else if (parentClaim)
      excluded.push({
        identifier,
        reason: 'epic-claimed',
        parent: candidate.parent.identifier,
        claimCreatedAt: parentClaim.createdAt,
      })
    else if (tokens.length > 0)
      excluded.push({ identifier, reason: 'unmodelled-references', tokens })
    else plannable.push({ candidate, lockable })
  }
  // Without claims there is no lock to hold an epic with, so every row is planned on its own.
  const units = claimAware
    ? groupUnits(plannable, rows, excluded)
    : plannable.map(({ candidate }) => ({ kind: 'issue', ...candidate }))
  return { units, excluded, claimAware }
}

/** A bounded explanation shared by worker diagnostics and the cron gate. */
export function describePlanExclusion(entry, now = Date.now()) {
  if (entry.reason === 'unmodelled-references') {
    const tokens = [...new Set(entry.tokens.map(({ token }) => token))].slice(0, 5)
    const transforms = [...new Set(entry.tokens.map(({ transform }) => transform))]
    return `${entry.identifier} (the tracker rewrites ${tokens.join(', ')} and the tolerated set lacks ${transforms.join(', ')}; declare it under descriptionNormalization.tolerated or edit the description)`
  }
  if (entry.reason === 'children-excluded')
    return `${entry.identifier} (an epic whose queued children are all excluded)`
  const age = Math.floor((now - Date.parse(entry.claimCreatedAt)) / 60000)
  if (entry.reason === 'epic-claimed')
    return `${entry.identifier} (epic ${entry.parent} holds a live peer plan claim, ${age}m old)`
  return `${entry.identifier} (live peer plan claim, ${age}m old)`
}

/**
 * CLI boundary: keep unit stdout free of exclusion diagnostics. `passed` names the units this run
 * already tried and was refused.
 */
export async function listPlanCandidates(
  adapter,
  query,
  errWrite,
  { passed = [], ...options } = {},
) {
  const result = await selectPlanCandidates(adapter, query, options)
  for (const entry of result.excluded) {
    errWrite(`list-unplanned: excluded ${describePlanExclusion(entry)}\n`)
  }
  if (!result.claimAware)
    errWrite(
      'list-unplanned: tracker adapter does not declare planClaimSelection; peer-claimed candidates are not excluded\n',
    )
  if (passed.length >= SWEEP_UNIT_LIMIT) {
    errWrite(`list-unplanned: ${passed.join(', ')} passed over, the limit for one run\n`)
    return []
  }
  return result.units.filter((unit) => !passed.includes(unit.identifier))
}

/** The row a list verb prints: raw relations become a verdict and the ids still blocking it. */
export function candidateRow(adapter, issue) {
  if (issue.kind === 'epic')
    return { ...issue, children: issue.children.map((child) => candidateRow(adapter, child)) }
  const { inverseRelations, relations, ...node } = issue
  const blockerVerdict = adapter.blockerVerdict?.(issue) ?? 'unknown'
  return {
    ...node,
    blockerVerdict,
    openBlockers:
      blockerVerdict === 'blocked' ? openBlockers(issue).map((blocker) => blocker.identifier) : [],
  }
}
