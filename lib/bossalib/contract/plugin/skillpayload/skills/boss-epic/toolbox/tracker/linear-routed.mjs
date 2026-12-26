import {
  linearTeamEntries,
  boundEntry,
  entryForCall,
  entryForTeam,
  scopeConfigToTeam,
  teamError,
} from './linear-teams.mjs'
import { scanTeams, teamFailure } from './linear-team-scan.mjs'
import { requireTeamEnv } from './linear-team-scope.mjs'
import { linearEndpoint } from './linear-endpoint.mjs'
import { createLinearAdapter } from './linear.mjs'

/** @typedef {import('./linear-teams.mjs').TeamEntry} TeamEntry */

/**
 * @param {{config: any, env: NodeJS.ProcessEnv, fetchImpl?: typeof fetch}} options
 * @returns {import('./adapter-core.mjs').TrackerAdapter}
 */
export function createRoutedLinearAdapter({ config, env, fetchImpl }) {
  const entries = linearTeamEntries(config)
  const bound = boundEntry(config)
  const endpoint = linearEndpoint({ env, config })
  /** @type {Map<TeamEntry, any>} */
  const adapters = new Map()
  /** @param {TeamEntry} entry */
  const adapterFor = (entry) => {
    if (!adapters.has(entry)) {
      const scoped = requireTeamEnv(env, entry)
      adapters.set(
        entry,
        createLinearAdapter({
          apiKey: /** @type {string} */ (scoped.LINEAR_API_KEY),
          fetchImpl,
          endpoint,
          env: scoped,
          config: scopeConfigToTeam(config, entry),
        }),
      )
    }
    return adapters.get(entry)
  }
  /** @param {{tickets?: unknown[], team?: string}} [call] */
  const pick = (call = {}) => adapterFor(entryForCall(entries, { ...call, bound }))
  /** Split tickets by a property of their team, resolving every key before any request.
   * @param {string[]} ids @param {(entry: TeamEntry) => unknown} property */
  const group = (ids, property) => {
    /** @type {Map<unknown, {entry: TeamEntry, ids: string[]}>} */
    const groups = new Map()
    for (const id of ids) {
      const entry = entryForCall(entries, { tickets: [id], bound })
      const known = groups.get(property(entry))
      if (known) known.ids.push(id)
      else groups.set(property(entry), { entry, ids: [id] })
    }
    return [...groups.values()].map((part) => ({ ...part, adapter: adapterFor(part.entry) }))
  }
  /** Marker dedupe spans every workspace whatever team the run chose, so one that cannot be read
   * fails the scan: its tickets would otherwise look untracked. @param {any} query */
  const selectMarked = async (query) => {
    const workspaces = [...new Map(entries.map((entry) => [entry.apiKeyEnv, entry])).values()]
    const { done, failed } = await scanTeams(
      workspaces.map((entry) => ({ entry, config, adapter: () => adapterFor(entry) })),
      ({ adapter }) => adapter.selectMarked(query),
    )
    if (failed.length) throw teamError(failed.map(teamFailure).join('; '))
    const rows = done.flatMap(({ value }) => value)
    return [...new Map(rows.map((row) => [row.identifier, row])).values()]
  }
  /** @param {string} method */
  const byTicket = (method) => async (issueId) => pick({ tickets: [issueId] })[method](issueId)
  /** @param {string} method */
  const byRun =
    (method) =>
    async (query = {}, ...rest) =>
      pick({ team: query?.team })[method](query, ...rest)

  /** @type {Record<string, any>} */
  const routed = {
    ...createLinearAdapter({ apiKey: '', fetchImpl, endpoint, env, config }),
    forTeam: (team) => adapterFor(entryForTeam(entries, team)),
    hasWork: byRun('hasWork'),
    hasUnblockedWork: byRun('hasUnblockedWork'),
    selectPlanned: byRun('selectPlanned'),
    resolveSelection: async (query) => pick().resolveSelection(query),
    selectMarked,
    applyIssueCreate: async (input) => pick().applyIssueCreate(input),
    selectCandidates: async (query = {}) => {
      const team = query?.team ?? bound?.teamKey
      return pick({ team, tickets: query?.ids }).selectCandidates(query)
    },
    readDescription: byTicket('readDescription'),
    readIssueSnapshot: byTicket('readIssueSnapshot'),
    readClaimComments: byTicket('readClaimComments'),
    readIssueState: byTicket('readIssueState'),
    applyIssueWrites: async (writes = {}) =>
      pick({ tickets: [writes?.issueId, writes?.addBlockedBy ?? []].flat() }).applyIssueWrites(
        writes,
      ),
    readBlockers: async (ids, options) => {
      const found = new Map()
      for (const part of group(ids, (entry) => entry.teamKey))
        for (const row of await part.adapter.readBlockers(part.ids, options)) found.set(row.id, row)
      return ids.map((id) => found.get(id))
    },
    readBlockerGraph: async ({ ids, maxNodes = 100 }) => {
      const graph = { seeds: [...new Set(ids)], maxNodes, complete: true, nodes: [] }
      const seen = new Set()
      for (const part of group(graph.seeds, (entry) => entry.apiKeyEnv)) {
        const left = maxNodes - graph.nodes.length
        if (left < 1) return { ...graph, complete: false }
        const walked = await part.adapter.readBlockerGraph({ ids: part.ids, maxNodes: left })
        graph.complete &&= walked.complete
        for (const node of walked.nodes) if (!seen.has(node.id)) graph.nodes.push(node)
        for (const node of walked.nodes) seen.add(node.id)
      }
      return graph
    },
  }
  return /** @type {import('./adapter-core.mjs').TrackerAdapter} */ (routed)
}
