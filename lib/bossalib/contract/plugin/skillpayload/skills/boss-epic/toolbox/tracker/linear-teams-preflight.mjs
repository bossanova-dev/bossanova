import { DEFAULT_PIPELINE_LABELS } from '../skill-config.mjs'
import { linearRequest } from '../linear-gate-lib.mjs'
import { linearEndpoint } from './linear-endpoint.mjs'
import { requireTeamEnv } from './linear-team-scope.mjs'
import { boundEntry, linearTeamEntries } from './linear-teams.mjs'

const LABELS_QUERY = `query PreflightLabels($names: [String!]!) {
  issueLabels(first: 250, filter: { name: { in: $names } }) {
    nodes { name team { id } } pageInfo { hasNextPage }
  }
}`

/** @typedef {import('./linear-teams.mjs').TeamEntry} TeamEntry */
/** @typedef {{teamKey: string, team: string, ok: boolean, reason: string|null}} TeamResult */
/** @typedef {{result: TeamResult, teams: any[], hasNextPage: boolean}} TeamCheck */

/** @param {any} team @param {string[]} names @param {any} labels */
function missingLabels(team, names, labels) {
  if (!Array.isArray(labels?.nodes) || labels.pageInfo?.hasNextPage !== false) return []
  const usable = labels.nodes.filter((node) => !node.team || node.team.id === team.id)
  return names.filter((name) => !usable.some((node) => node.name === name))
}

/** @param {TeamEntry} entry @param {{env: NodeJS.ProcessEnv, fetchImpl?: typeof fetch, teamsQuery: string,
 * endpoint?: string}} deps
 * @returns {Promise<TeamCheck>} */
async function checkTeam(entry, { env, fetchImpl, teamsQuery, endpoint }) {
  const check = { teams: [], hasNextPage: false }
  /** @param {string|null} reason */
  const done = (reason) => ({
    ...check,
    result: { teamKey: entry.teamKey, team: entry.team, ok: reason === null, reason },
  })
  try {
    const scoped = requireTeamEnv(env, entry)
    /** @param {string} query @param {object} [variables] */
    const read = (query, variables) =>
      linearRequest({
        apiKey: /** @type {string} */ (scoped.LINEAR_API_KEY),
        endpoint,
        fetchImpl,
        query,
        variables,
      })
    const { viewer, teams } = (await read(teamsQuery)) ?? {}
    if (!viewer?.id || !Array.isArray(teams?.nodes))
      return done('Linear returned no viewer or teams')
    check.teams = teams.nodes
    check.hasNextPage = teams.pageInfo?.hasNextPage !== false
    const seen = teams.nodes.find((node) => node.name === entry.team)
    if (!seen)
      return done(
        check.hasNextPage
          ? null
          : `${entry.apiKeyEnv} cannot see the team ${JSON.stringify(entry.team)}; it may belong to another workspace`,
      )
    if (typeof seen.key === 'string' && seen.key.toLowerCase() !== entry.teamKey.toLowerCase())
      return done(
        `Linear gives the team ${JSON.stringify(entry.team)} the key ${seen.key}, not ${entry.teamKey}`,
      )
    const names = Object.keys(DEFAULT_PIPELINE_LABELS).flatMap((role) => entry.labels?.[role] ?? [])
    const labels = (await read(LABELS_QUERY, { names: [...new Set(names)] }))?.issueLabels
    const missing = missingLabels(seen, [...new Set(names)], labels)
    return done(missing.length ? `missing pipeline labels: ${missing.join(', ')}` : null)
  } catch (error) {
    return done(error instanceof Error ? error.message : String(error))
  }
}

/**
 * Null when the config lists no teams. Throws one line naming every checked team when none is usable.
 * @param {any} config
 * @param {{env: NodeJS.ProcessEnv, fetchImpl?: typeof fetch, teamsQuery: string}} deps
 */
export async function preflightLinearTeams(config, deps) {
  const entries = linearTeamEntries(config)
  if (!entries.length) return null
  const bound = boundEntry(config)
  const endpoint = linearEndpoint({ env: deps.env, config })
  const checks = await Promise.all(
    (bound ? [bound] : entries).map((entry) => checkTeam(entry, { ...deps, endpoint })),
  )
  const teamResults = checks.map((check) => check.result)
  if (!teamResults.some((result) => result.ok))
    throw new Error(
      `tracker preflight: ${teamResults.map(({ teamKey, reason }) => `team ${teamKey}: ${reason}`).join('; ')}`,
    )
  return {
    ok: true,
    teams: [
      ...new Map(checks.flatMap((check) => check.teams).map((team) => [team.id, team])).values(),
    ],
    hasNextPage: checks.some((check) => check.hasNextPage),
    teamResults,
  }
}
