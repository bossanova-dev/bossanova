import {
  DEFAULT_TRACKER_STATES,
  labelName,
  optionalLabelName,
  stateName,
} from '../skill-config.mjs'
import { BLOCKER_CLEARED_STATE_TYPES } from '../tracker/blocker-clearance.mjs'
import {
  entryForTicket,
  ticketTeamEntries,
  scopeConfigToTeam,
  scopeEnvToTeam,
  teamError,
} from '../tracker/linear-teams.mjs'
import { normalizeTicket } from './bs-epic-lib.mjs'

const STATE_ROLES = ['planned', 'inReview', 'done']

/** @param {any} config the names an epic run reads and writes */
const epicNames = (config) =>
  JSON.stringify([
    STATE_ROLES.map((role) => stateName(config, role)),
    labelName(config, 'agentBuild'),
    optionalLabelName(config, 'needsHuman'),
  ])

/**
 * The config of the team that owns the run's tickets; closed tickets are never written, so they do
 * not count. Unchanged in a one-team repository.
 * @param {any} config @param {any[]} tickets raw or normalized tickets
 */
export function epicTeamConfig(config, tickets) {
  const entries = ticketTeamEntries(config)
  if (!entries.length) return config
  const owners = tickets
    .map(normalizeTicket)
    .filter((ticket) => !BLOCKER_CLEARED_STATE_TYPES.has(ticket.stateType))
    .flatMap((ticket) => entryForTicket(entries, ticket.id) ?? [])
  if (!owners.length) return config
  const own = scopeConfigToTeam(config, owners[0])
  for (const other of new Set(owners)) {
    const pair = `the epic's tickets belong to Linear teams ${owners[0].teamKey} and ${other.teamKey}`
    if (other.apiKeyEnv !== owners[0].apiKeyEnv)
      throw teamError(`${pair}, which use different keys; run one epic for each team`)
    if (epicNames(scopeConfigToTeam(config, other)) !== epicNames(own))
      throw teamError(
        `${pair}, which use different state or label names; run one epic for each team`,
      )
  }
  return own
}

/**
 * A state name the host resolved without a team, as the epic's team spells it. A name that is not
 * the shared one for its role was chosen by the operator and is kept.
 * @param {any} config the config the host read @param {any} own epicTeamConfig's answer
 * @param {'planned'|'inReview'|'done'} role @param {string} given
 */
export function epicStateName(config, own, role, given) {
  if (own === config || !given) return given
  return [stateName(config, role), DEFAULT_TRACKER_STATES[role]].includes(given)
    ? stateName(own, role)
    : given
}

/**
 * runOperation's extra arguments for a call about `ticketId`: the environment of its team, which a
 * call that names only a comment cannot work out. None in a one-team repository.
 * @param {any} config @param {string} ticketId @param {NodeJS.ProcessEnv} env
 * @returns {[]|[{env: NodeJS.ProcessEnv}]}
 */
export function ticketOperationDeps(config, ticketId, env) {
  const entry = entryForTicket(ticketTeamEntries(config), ticketId)
  return entry ? [{ env: scopeEnvToTeam(env, entry) }] : []
}
