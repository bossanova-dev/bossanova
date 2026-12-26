import { boundEntry, entryForTeam, linearTeamEntries, scopeConfigToTeam } from './linear-teams.mjs'

/** @typedef {import('./linear-teams.mjs').TeamEntry} TeamEntry */
/** `adapter()` throws one printable line when the team's key is missing.
 * @typedef {{entry: TeamEntry, config: any, adapter: () => any}} TeamScope */
/** @typedef {{entry: TeamEntry, error: any}} TeamFailure */

/**
 * The teams a scan covers: every configured one, or the one `team` names by key or name. Null in a
 * one-team repository, and with a tracker that has no teams.
 * @param {any} config @param {any} adapter @param {string} [team] @returns {TeamScope[]|null}
 */
export function teamScopes(config, adapter, team) {
  const entries = linearTeamEntries(config)
  if (!entries.length || typeof adapter?.forTeam !== 'function') return null
  const named = team === undefined ? entries : [entryForTeam(entries, team, boundEntry(config))]
  return named.map((entry) => ({
    entry,
    config: scopeConfigToTeam(config, entry),
    adapter: () => adapter.forTeam(entry.teamKey),
  }))
}

/**
 * The adapter for the team a config is scoped to, so a call that names no ticket, or names it by an
 * opaque id, still goes to that team. Unchanged when the config is scoped to none.
 * @template T @param {any} config @param {T} adapter @returns {T}
 */
export function teamAdapter(config, adapter) {
  const forTeam = /** @type {any} */ (adapter)?.forTeam
  const entry = typeof forTeam === 'function' ? boundEntry(config) : null
  return entry ? forTeam(entry.teamKey) : adapter
}

/**
 * Evaluate every scope at once, keeping each team's failure to itself.
 * @template T @param {TeamScope[]} scopes
 * @param {(scope: {entry: TeamEntry, config: any, adapter: any}) => T|Promise<T>} evaluate
 * @returns {Promise<{done: {entry: TeamEntry, value: T}[], failed: TeamFailure[]}>}
 */
export async function scanTeams(scopes, evaluate) {
  /** @type {{entry: TeamEntry, value: T}[]} */
  const done = []
  /** @type {TeamFailure[]} */
  const failed = []
  const settled = await Promise.allSettled(
    scopes.map(async ({ entry, config, adapter }) =>
      evaluate({ entry, config, adapter: adapter() }),
    ),
  )
  for (const [index, result] of settled.entries()) {
    const { entry } = scopes[index]
    if (result.status === 'fulfilled') done.push({ entry, value: result.value })
    else failed.push({ entry, error: result.reason })
  }
  return { done, failed }
}

/** One line naming the team that failed. @param {TeamFailure} failure */
export function teamFailure({ entry, error }) {
  const reason = String(error?.message ?? error).replace(/\s*[\r\n]+\s*/g, ' ')
  return `team ${entry.teamKey}: ${reason}`
}

/**
 * Teams in the order a stage should serve them: never served first, then the least recently served,
 * and configured order between equals. A worker takes the first row, so a fixed order would starve
 * every team but one.
 * @template {{entry: TeamEntry}} T @param {T[]} teams @param {Record<string, string>} served
 */
export function leastRecentlyServed(teams, served) {
  /** @param {T} team */
  const at = ({ entry }) => Date.parse(served[entry.teamKey]) || 0
  return [...teams].sort((a, b) => at(a) - at(b))
}

/**
 * One cron gate over every team: work in any team opens it, and a team that could not be read
 * matters only when nobody else has work, which throws so the gate reports "could not evaluate".
 * @param {string} gate @param {TeamScope[]} scopes
 * @param {(scope: {entry: TeamEntry, config: any, adapter: any}) => Promise<{hasWork: boolean, reason: string|null}>} evaluate
 * @param {{stderr?: {write: (text: string) => unknown}}} [io]
 * @returns {Promise<{hasWork: boolean, reason: string|null}>}
 */
export async function gateTeams(gate, scopes, evaluate, { stderr = process.stderr } = {}) {
  const prefix = `${gate} gate: `
  const { done, failed } = await scanTeams(scopes, evaluate)
  const failures = failed.map((failure) => teamFailure(failure).replace(prefix, ''))
  if (done.some(({ value }) => value.hasWork)) {
    for (const failure of failures) stderr.write(`${prefix}${failure}\n`)
    return { hasWork: true, reason: null }
  }
  if (failures.length) throw new Error(failures.join('; '))
  const reasons = done.map(
    ({ entry, value }) => `team ${entry.teamKey}: ${String(value.reason).replace(prefix, '')}`,
  )
  return { hasWork: false, reason: `${prefix}${reasons.join('; ')}` }
}
