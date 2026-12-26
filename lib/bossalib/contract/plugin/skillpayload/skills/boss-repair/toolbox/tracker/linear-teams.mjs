// Several Linear teams in one repository: `trackerConfig.linear.teams` lists them, and a ticket's
// prefix names the entry that owns it. This module holds the lookups and the two scopings (config
// and environment); linear-team-binding.mjs holds which team a run works for. No imports, because
// skill-config.mjs loads it everywhere.

/** @typedef {{team: string, teamKey: string, apiKeyEnv: string, paths?: string[], mcpServer?: string,
 *   states?: Record<string, string>, labels?: Record<string, string>}} TeamEntry */

export const TRACKER_TEAM_UNRESOLVED = 'TRACKER_TEAM_UNRESOLVED'

/** A one-line refusal that is safe to print: it never carries a key value. @param {string} message */
export function teamError(message, code = TRACKER_TEAM_UNRESOLVED) {
  return Object.assign(new Error(message), { code })
}

/** @param {any} config @returns {TeamEntry[]} the configured entries; empty in a one-team repository */
export function linearTeamEntries(config) {
  const teams = config?.trackerConfig?.linear?.teams
  return Array.isArray(teams) ? teams : []
}

/** The entries a ticket identifier is looked up in: none when the repository's tracker is not Linear,
 * whose identifiers name no Linear team. @param {any} config @returns {TeamEntry[]} */
export const ticketTeamEntries = (config) =>
  (config?.adapters?.tracker ?? 'linear') === 'linear' ? linearTeamEntries(config) : []

/** @param {TeamEntry[]} entries */
const configuredKeys = (entries) => entries.map((entry) => entry.teamKey).join(', ')
/** @param {string} value */
const folded = (value) => value.trim().toLowerCase()

/** @param {TeamEntry[]} entries */
export function noTeamMessage(entries) {
  return `no Linear team is chosen for this run; run tracker/cli.mjs use-team <TICKET|TEAMKEY> first (configured: ${configuredKeys(entries)})`
}

/** Fill every entry's states, labels and mcpServer from the shared block. @param {any} block */
export function withTeamDefaults(block) {
  if (!Array.isArray(block?.teams)) return block
  const merged = (shared, own) =>
    own === undefined || (own && typeof own === 'object' && !Array.isArray(own))
      ? { ...shared, ...own }
      : own
  return {
    ...block,
    teams: block.teams.map((entry) =>
      entry && typeof entry === 'object' && !Array.isArray(entry)
        ? {
            ...entry,
            mcpServer: entry.mcpServer ?? block.mcpServer,
            states: merged(block.states, entry.states),
            labels: merged(block.labels, entry.labels),
          }
        : entry,
    ),
  }
}

function normalizeFolder(folder) {
  const value = folder.trim().replaceAll('\\', '/')
  const segments = value.split('/').filter((segment) => segment !== '' && segment !== '.')
  return value.startsWith('/') || segments.includes('..') ? null : segments.join('/')
}

/** The rules a schema cannot say, for a config not yet scoped to a team.
 * @param {any} config @returns {string|null} the first fault */
export function teamConfigFault(config) {
  const at = 'trackerConfig.linear.teams'
  const { team, teamKey } = config?.trackerConfig?.linear ?? {}
  if (linearTeamEntries(config).length && (team !== undefined || teamKey !== undefined))
    return `${at} cannot be combined with a shared team or teamKey; name each team in its own entry`
  const keys = new Set()
  const folders = new Set()
  for (const [index, entry] of linearTeamEntries(config).entries()) {
    const key = folded(entry.teamKey)
    if (keys.has(key)) return `${at}[${index}].teamKey ${entry.teamKey} is listed more than once`
    keys.add(key)
    for (const folder of entry.paths ?? []) {
      const normal = normalizeFolder(folder)
      if (normal === null)
        return `${at}[${index}].paths entry ${JSON.stringify(folder)} must be a folder inside the repository`
      if (folders.has(normal))
        return `${at}[${index}].paths entry ${JSON.stringify(folder)} is listed more than once`
      folders.add(normal)
    }
  }
  return null
}

/** The entry that owns a ticket, or null when `id` is not a ticket identifier (a UUID, say).
 * @param {TeamEntry[]} entries @param {unknown} id @returns {TeamEntry|null} */
export function entryForTicket(entries, id) {
  const prefix = typeof id === 'string' ? /^([A-Za-z0-9_]+)-\d+$/.exec(id.trim())?.[1] : undefined
  if (prefix === undefined) return null
  const entry = entries.find((candidate) => folded(candidate.teamKey) === folded(prefix))
  if (!entry)
    throw teamError(
      `no configured Linear team has the ticket prefix ${prefix} (configured: ${configuredKeys(entries)})`,
    )
  return entry
}

/**
 * The entry for a team key, or else a team name. Teams of two workspaces may share a name, which in a
 * run bound to one of them means that one: `use-team` prints the name, and callers pass it back.
 * @param {TeamEntry[]} entries @param {string} team @param {TeamEntry|null} [bound]
 */
export function entryForTeam(entries, team, bound = null) {
  const wanted = folded(team)
  const byKey = entries.find((entry) => folded(entry.teamKey) === wanted)
  if (byKey) return byKey
  const named = entries.filter((entry) => folded(entry.team) === wanted)
  if (named.length === 1) return named[0]
  const own = named.find((entry) => entry.teamKey === bound?.teamKey)
  if (own) return own
  throw teamError(
    named.length > 1
      ? `several configured Linear teams are named ${team.trim()}; use a team key (${configuredKeys(named)})`
      : `no configured Linear team is named ${team.trim()} (configured: ${configuredKeys(entries)})`,
  )
}

/** The entry whose folder is the longest prefix of a repository-relative path, or null.
 * @param {TeamEntry[]} entries @param {string} path @returns {TeamEntry|null} */
export function entryForPath(entries, path) {
  const target = normalizeFolder(path)
  if (target === null) return null
  let best = null
  let length = -1
  for (const entry of entries) {
    for (const folder of entry.paths ?? []) {
      const normal = normalizeFolder(folder)
      if (normal === null || normal.length <= length) continue
      if (normal !== '' && target !== normal && !target.startsWith(`${normal}/`)) continue
      best = entry
      length = normal.length
    }
  }
  return best
}

/**
 * The entry one tracker call belongs to: a team it names, else the team of its tickets, else the
 * run's bound team. One call uses one key, so tickets from two workspaces are refused.
 * @param {TeamEntry[]} entries
 * @param {{tickets?: unknown[], team?: string, bound?: TeamEntry|null}} call @returns {TeamEntry}
 */
export function entryForCall(entries, { tickets = [], team, bound = null }) {
  const owners = tickets.flatMap((id) => entryForTicket(entries, id) ?? [])
  const entry = (team === undefined ? owners[0] : entryForTeam(entries, team, bound)) ?? bound
  if (!entry) throw teamError(noTeamMessage(entries))
  const foreign = owners.find((owner) => owner.apiKeyEnv !== entry.apiKeyEnv)
  if (foreign)
    throw teamError(
      `teams ${entry.teamKey} and ${foreign.teamKey} use different Linear keys, so one call cannot cover both`,
    )
  return entry
}

/** The entry a loaded config is scoped to, or null. @param {any} config @returns {TeamEntry|null} */
export function boundEntry(config) {
  const key = config?.trackerConfig?.linear?.teamKey
  return typeof key === 'string'
    ? (linearTeamEntries(config).find((entry) => folded(entry.teamKey) === folded(key)) ?? null)
    : null
}

/**
 * The config as an ordinary one-team config for `entry`. `teams` stays listed, so a scoped config
 * can still be scoped to another entry. Property descriptors are copied because loadSkillConfig
 * keeps its deferred faults in a hidden property.
 * @template T @param {T} config @param {TeamEntry} entry @returns {T}
 */
export function scopeConfigToTeam(config, entry) {
  const source = /** @type {any} */ (config)
  const scoped = Object.create(
    Object.getPrototypeOf(source),
    Object.getOwnPropertyDescriptors(source),
  )
  const { team, teamKey, mcpServer, states, labels } = entry
  scoped.trackerConfig = {
    ...source.trackerConfig,
    linear: { ...source.trackerConfig.linear, team, teamKey, mcpServer, states, labels },
  }
  return scoped
}

/**
 * The config of the team that owns a ticket, whatever team the run is bound to: its state and label
 * names are the ones that ticket uses. The first id with a team decides, so an issue's identifier and
 * its opaque id can both be given. Unchanged when no id names a team; an unknown prefix is refused.
 * @template T @param {T} config @param {...unknown} ids @returns {T}
 */
export function configForTicket(config, ...ids) {
  const entries = ticketTeamEntries(config)
  if (!entries.length) return config
  for (const id of ids) {
    const entry = entryForTicket(entries, id)
    if (entry) return scopeConfigToTeam(config, entry)
  }
  return config
}

const AMBIENT_KEY = Symbol('ambientLinearApiKey')

/** @param {any} env @param {string} name @returns {string} */
function keyValue(env, name) {
  const value =
    name === 'LINEAR_API_KEY' && Object.hasOwn(env, AMBIENT_KEY) ? env[AMBIENT_KEY] : env[name]
  return typeof value === 'string' ? value.trim() : ''
}

/** Why `entry` has no usable key, or null. Names the team and the variable, never a value.
 * @param {NodeJS.ProcessEnv} env @param {TeamEntry} entry @returns {string|null} */
export function teamKeyGap(env, entry) {
  const value = keyValue(env, entry.apiKeyEnv)
  const team = `Linear team ${entry.teamKey} (${entry.team})`
  if (value === '') return `${entry.apiKeyEnv} is not set, so ${team} cannot be reached`
  // An HTTP client quotes a header value it refuses, which would print the key.
  if (!/^[\x21-\x7e]+$/.test(value))
    return `${entry.apiKeyEnv} does not hold a usable key, so ${team} cannot be reached`
  return null
}

/**
 * A copy of `env` whose LINEAR_API_KEY is this team's key, or '' when it has none: never another
 * team's key, and never the ambient one. BOSS_TRACKER_TEAM pins the team for whatever reads the
 * copy. Hand a child process `childProcessEnv(scoped)`, not the copy itself.
 * @param {NodeJS.ProcessEnv} env @param {TeamEntry} entry @returns {NodeJS.ProcessEnv}
 */
export function scopeEnvToTeam(env, entry) {
  const ambient = Object.hasOwn(env, AMBIENT_KEY)
    ? /** @type {any} */ (env)[AMBIENT_KEY]
    : env.LINEAR_API_KEY
  return /** @type {NodeJS.ProcessEnv} */ ({
    ...env,
    LINEAR_API_KEY: teamKeyGap(env, entry) === null ? keyValue(env, entry.apiKeyEnv) : '',
    BOSS_TRACKER_TEAM: entry.teamKey,
    [AMBIENT_KEY]: ambient,
  })
}

/** `env` for a child that resolves its own team: the pin stays, the substituted key goes.
 * @param {NodeJS.ProcessEnv} env @returns {NodeJS.ProcessEnv} */
export function childProcessEnv(env) {
  if (!Object.hasOwn(env, AMBIENT_KEY)) return env
  const { LINEAR_API_KEY: _scoped, [AMBIENT_KEY]: ambient, ...rest } = /** @type {any} */ (env)
  return ambient === undefined ? rest : { ...rest, LINEAR_API_KEY: ambient }
}

/**
 * resolveTrackerTeam's answer for a `teams` config: the flag picks an entry, else the bound team,
 * else every team with none chosen. Null when the config lists no teams.
 * @param {any} config @param {string|null} flag
 */
export function resolveConfiguredTeam(config, flag) {
  const entries = linearTeamEntries(config)
  if (!entries.length) return null
  const teams = entries.map(({ team, teamKey }) => ({ team, teamKey }))
  try {
    const entry = flag === null ? boundEntry(config) : entryForTeam(entries, flag)
    return {
      configured: true,
      team: entry?.team ?? null,
      teamKey: entry?.teamKey ?? null,
      source: flag === null ? 'config' : 'flag',
      reason: null,
      message: '',
      teams,
    }
  } catch (error) {
    return {
      configured: false,
      team: null,
      teamKey: null,
      source: null,
      reason: 'unknown-team',
      message: error instanceof Error ? error.message : String(error),
      teams,
    }
  }
}
