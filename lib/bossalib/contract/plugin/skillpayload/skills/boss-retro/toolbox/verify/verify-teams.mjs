import {
  DEFAULT_PIPELINE_LABELS,
  DEFAULT_TRACKER_STATES,
  labelName,
  stateName,
  verifyTicketRules,
} from '../skill-config.mjs'
import { effectiveSelection } from '../selection.mjs'
import { scanTeams, teamAdapter, teamFailure, teamScopes } from '../tracker/linear-team-scan.mjs'
import {
  boundEntry,
  configForTicket,
  entryForTicket,
  ticketTeamEntries,
  noTeamMessage,
  teamError,
} from '../tracker/linear-teams.mjs'
import {
  attachedPrNumbers,
  offReviewLinks,
  parseTicketLine,
  resolvedRules,
  trackerProbe,
} from './verify-admission.mjs'

function roleName(fn, config, role, fallback) {
  try {
    return fn(config, role)
  } catch {
    return fallback
  }
}

function ticketConfig(config, ticketId) {
  try {
    return configForTicket(config, ticketId)
  } catch {
    return config
  }
}

/** The label and state names of a ticket's own team.
 * @param {any} config @param {string} [ticketId] */
export function ticketNames(config, ticketId) {
  const own = ticketConfig(config, ticketId)
  return {
    needsHuman: roleName(labelName, own, 'needsHuman', DEFAULT_PIPELINE_LABELS.needsHuman),
    done: roleName(stateName, own, 'done', DEFAULT_TRACKER_STATES.done),
  }
}

export function candidateQuery(config, flags, ticket) {
  // The label rules are shared with boss-build's named-ticket admission (`verifyTicketRules`).
  const rules = verifyTicketRules(config, ticket ? {} : flags)
  return {
    state: stateName(config, 'inReview'),
    // Naming a ticket bypasses the selection; the core label rules still apply.
    selection: ticket ? effectiveSelection(null, 'verify') : rules.selection,
    requireLabels: rules.requireLabels,
    excludeLabels: rules.excludeLabels,
    limit: 250,
  }
}

// What an attachment claim is read under: every in-review ticket, with no stage selection or label
// rule, so a ticket the scan's selection hides still owns its PR.
function claimQuery(config) {
  return {
    state: roleName(stateName, config, 'inReview', DEFAULT_TRACKER_STATES.inReview),
    selection: effectiveSelection(null, 'verify'),
    requireLabels: [],
    excludeLabels: [],
    limit: 250,
  }
}

/**
 * The PR numbers in-review tickets' attachments name in `repo`, or null when unreadable. One
 * unreadable team makes it null too: its tickets may own any PR.
 */
export async function claimedPrNumbers(adapter, config, repo) {
  if (typeof adapter?.selectPlanned !== 'function') return null
  try {
    const teams = teamScopes(config, adapter) ?? [{ config, adapter: () => adapter }]
    const lists = await Promise.all(
      teams.map(async (team) => team.adapter().selectPlanned(claimQuery(team.config))),
    )
    if (!lists.every(Array.isArray)) return null
    return new Set(lists.flat().flatMap((ticket) => [...attachedPrNumbers(ticket, repo)]))
  } catch {
    return null
  }
}

/**
 * The in-review tickets a candidates scan starts from: every team's, or the one that owns the named
 * ticket. `failures` names each team that could not be read; it throws when none could.
 * @param {{adapter: any, config: any, flags: object, ticketRef: string}} scan
 * @returns {Promise<{tickets: any, failures: string[]}>}
 */
export async function reviewTickets({ adapter, config, flags, ticketRef }) {
  const entries = ticketTeamEntries(config)
  const owner = ticketRef && entries.length ? entryForTicket(entries, ticketRef) : null
  const scopes = teamScopes(config, adapter, owner?.teamKey)
  if (scopes === null)
    return {
      tickets: await adapter.selectPlanned(candidateQuery(config, flags, ticketRef)),
      failures: [],
    }
  const { done, failed } = await scanTeams(scopes, async (team) => {
    const found = await team.adapter.selectPlanned(candidateQuery(team.config, flags, ticketRef))
    if (!Array.isArray(found)) throw new Error('the tracker returned an unreadable ticket list')
    return found
  })
  const failures = failed.map(teamFailure)
  if (!done.length) throw new Error(`verify-gate candidates: ${failures.join('; ')}`)
  return { tickets: done.flatMap(({ value }) => value), failures }
}

/**
 * offReviewLinks with each PR judged by its own ticket's team: that team's label names, states and
 * selection. A ticket no team owns is probed like any other, and reads as unknown.
 */
export async function offReviewLinksByTeam(
  prs,
  { adapter, config, flags, ticketRef, included, ...options },
) {
  /** @type {Map<string, {own: any, tracker: () => any, prs: any[]}>} */
  const groups = new Map([['', { own: config, tracker: () => adapter, prs: [] }]])
  for (const pr of prs) {
    const own = ticketConfig(config, parseTicketLine(pr.body)?.id)
    const key = own === config ? '' : boundEntry(own).teamKey
    if (!groups.has(key)) groups.set(key, { own, tracker: () => adapter.forTeam(key), prs: [] })
    groups.get(key).prs.push(pr)
  }
  const results = await Promise.all(
    [...groups.values()].map((group) => {
      const rules = candidateQuery(group.own, flags, ticketRef)
      return offReviewLinks(group.prs, {
        ...options,
        included,
        rules,
        probe: (ticket) => trackerProbe(adapter, ticket),
        resolveRules: async () => resolvedRules(group.tracker(), rules),
        personLabels: [labelName(group.own, 'agentQuestion'), ticketNames(group.own).needsHuman],
      })
    }),
  )
  return {
    linked: results.flatMap((result) => result.linked),
    skipped: results.flatMap((result) => result.skipped),
    tickets: results.flatMap((result) => result.tickets),
  }
}

/**
 * The config and adapter that file a follow-up of a ticket: its own team's, or the run's team for a
 * PR with no ticket. Throws one line when neither names a team.
 * @param {any} config @param {any} adapter @param {string} [ticketId]
 */
export function followUpTeam(config, adapter, ticketId) {
  const own = configForTicket(config, ticketId)
  const entries = ticketTeamEntries(config)
  if (entries.length && !boundEntry(own)) throw teamError(noTeamMessage(entries))
  return { config: own, adapter: teamAdapter(own, adapter) }
}
