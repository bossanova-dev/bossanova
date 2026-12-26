import { loadSkillConfig } from '../skill-config.mjs'
import { TRACKER_CREDENTIALS_MISSING } from './adapter-core.mjs'
import {
  boundEntry,
  entryForCall,
  linearTeamEntries,
  scopeEnvToTeam,
  teamError,
  teamKeyGap,
} from './linear-teams.mjs'

/** @typedef {import('./linear-teams.mjs').TeamEntry} TeamEntry */

/** The team's environment, refused when its key is missing.
 * @param {NodeJS.ProcessEnv} env @param {TeamEntry} entry */
export function requireTeamEnv(env, entry) {
  const gap = teamKeyGap(env, entry)
  if (gap) throw teamError(gap, TRACKER_CREDENTIALS_MISSING)
  return scopeEnvToTeam(env, entry)
}

/**
 * @param {{env: NodeJS.ProcessEnv, cwd?: string, tickets?: unknown[], team?: string}} call
 * @returns {{env: NodeJS.ProcessEnv, entry: TeamEntry|null}} `entry` is null in a one-team repository
 */
export function scopeLinearCall({ env, cwd, tickets, team }) {
  const config = loadSkillConfig({ env, cwd })
  const entries = linearTeamEntries(config)
  if (!entries.length) return { env, entry: null }
  const entry = entryForCall(entries, { tickets, team, bound: boundEntry(config) })
  return { env: requireTeamEnv(env, entry), entry }
}

/**
 * Why no Linear call can succeed for a credential, or null: the bound team's key, or with no bound
 * team the lack of a key for every team. Undefined when the config lists no teams.
 * @param {any} config @param {NodeJS.ProcessEnv} env
 */
export function teamsCredentialGap(config, env) {
  const entries = linearTeamEntries(config)
  if (!entries.length) return undefined
  const bound = boundEntry(config)
  const gaps = (bound ? [bound] : entries).map((entry) => teamKeyGap(env, entry))
  return gaps.includes(null) ? null : gaps.join('; ')
}
