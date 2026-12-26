import { parseArgs } from 'node:util'
import {
  stageSelectionQuery,
  toleratedDescriptionTransforms,
  trackerConfigFor,
} from '../skill-config.mjs'
import { parseSelectionFlags } from '../selection.mjs'
import { leastRecentlyServed, scanTeams, teamFailure, teamScopes } from './linear-team-scan.mjs'
import { readServedTeams } from './linear-team-binding.mjs'
import { linearTeamEntries } from './linear-teams.mjs'
import { candidateRow, listPlanCandidates } from './plan-candidates.mjs'

const LIST_PLANNED_MAX_LIMIT = 250
const LIST_STAGE_FLAGS = new Set(['state', 'limit', 'team'])
const LIST_UNPLANNED_FLAGS = new Set([...LIST_STAGE_FLAGS, 'passed'])

// The --team both team-scoped verbs accept: the run's resolved team, used only when the config
// names none. A configured team always wins; a differing flag is reported on stderr and dropped,
// so the read can never scope to a team the repo did not pin. (A repository that lists several teams
// resolves --team against that list instead: linear-team-scan.mjs.) Returns the team to forward, or
// undefined when there is nothing to forward.
export function effectiveTeamFlag(config, flag, warn) {
  if (flag === undefined) return undefined
  flag = flag.trim()
  const tc = trackerConfigFor(config)
  const configured = typeof tc?.team === 'string' && tc.team !== '' ? tc.team : null
  if (configured === null) return flag
  const key = typeof tc?.teamKey === 'string' ? tc.teamKey.toLowerCase() : null
  if (flag.toLowerCase() !== configured.toLowerCase() && flag.toLowerCase() !== key) {
    warn(`--team ${flag} ignored: trackerConfig.${config.adapters.tracker}.team is ${configured}`)
  }
  return undefined
}

// The list verbs' flag parser: the eight shared selection flags (parsed by selection.mjs, so the
// gate and the worker read them identically) plus --state, --limit and --team. Refuses an unknown
// or valueless flag, an empty value and a repeated non-selection flag, and parses `--limit` as a
// bounded integer, so a malformed invocation is an error rather than a different filter.
/** @param {string[]} rest @param {Set<string>} allowed @returns {{flags?: any, error?: string}} */
export function parseStageFlags(rest, allowed) {
  /** @type {{flags?: any, positionals?: string[], error?: string}} */
  const parsed = parseSelectionFlags(rest)
  if (parsed.error) return { error: parsed.error }
  /** @type {Record<string, any>} */
  const flags = { selection: parsed.flags }
  let values
  try {
    values = parseArgs({
      args: parsed.positionals,
      options: Object.fromEntries(
        [...allowed].map((name) => [name, { type: 'string', multiple: true }]),
      ),
    }).values
  } catch (err) {
    return { error: err.message }
  }
  for (const [name, given] of Object.entries(values)) {
    const [value] = /** @type {string[]} */ (given)
    if (given.length > 1) return { error: `--${name} given more than once` }
    if (value.trim() === '') return { error: `--${name} requires a non-empty value` }
    flags[name] = value
  }
  if (flags.limit !== undefined) {
    const limit = /^\d+$/.test(flags.limit.trim()) ? Number(flags.limit.trim()) : NaN
    if (!(limit >= 1 && limit <= LIST_PLANNED_MAX_LIMIT))
      return {
        error: `--limit must be an integer from 1 to ${LIST_PLANNED_MAX_LIMIT}; got ${flags.limit}`,
      }
    flags.limit = limit
  }
  return { flags }
}

// One line, always: the worker quotes this diagnostic verbatim in its NO_CHANGE reason.
export function oneLine(message) {
  return String(message)
    .replace(/\s*\n\s*/g, ' ')
    .trim()
}

/** @typedef {import('./linear-teams.mjs').TeamEntry} TeamEntry */
/** @typedef {{verb: string, stage: 'build'|'plan', flags: any, errWrite: (text: string) => void}} StageRead */

/**
 * @param {any} adapter @param {any} config @param {StageRead} read @returns {Promise<any[]>}
 */
async function readStageRows(adapter, config, { verb, stage, flags, errWrite }) {
  /** @type {any} */
  let query
  let team
  let tolerated
  try {
    tolerated = toleratedDescriptionTransforms(config)
    query = stageSelectionQuery(config, stage, flags.selection)
    team = effectiveTeamFlag(config, flags.team, (line) => errWrite(`${verb}: ${line}\n`))
  } catch (err) {
    throw new Error(`could not derive the selection from the repo config: ${err?.message ?? err}`)
  }
  if (flags.state !== undefined) query.state = flags.state
  query.limit = flags.limit ?? LIST_PLANNED_MAX_LIMIT
  if (team !== undefined) query.team = team
  let nodes
  try {
    nodes =
      stage === 'plan'
        ? await listPlanCandidates(
            adapter,
            query,
            errWrite,
            /** @type {any} */ ({ tolerated, passed: flags.passed?.split(',') }),
          )
        : await adapter.selectPlanned(query)
  } catch (err) {
    throw new Error(`selectPlanned failed: ${err?.message ?? err}`)
  }
  if (!Array.isArray(nodes))
    throw new Error(
      'selectPlanned returned a non-array result, so the candidate list cannot be read',
    )
  return nodes.map((node) => candidateRow(adapter, node))
}

/**
 * @param {TeamEntry[]} entries @param {string} identifier
 */
function ownerOf(entries, identifier) {
  const prefix = identifier.slice(0, identifier.lastIndexOf('-')).toLowerCase()
  return entries.find((entry) => entry.teamKey.toLowerCase() === prefix) ?? null
}

/**
 * @param {{entry: TeamEntry, value: any[]}[]} done
 * @param {{entries: TeamEntry[], failed: TeamEntry[], served: Record<string, string>, passed: string[]}} run
 */
function mergeTeamRows(done, { entries, failed, served, passed }) {
  /** @type {Map<TeamEntry, any[]>} */
  const byOwner = new Map(done.map(({ entry }) => [entry, []]))
  for (const { entry, value } of done)
    for (const row of value) {
      const owner = row.kind === 'epic' ? ownerOf(entries, row.identifier) : entry
      const claimable = owner !== null && !failed.includes(owner)
      const rows = claimable
        ? [row]
        : row.children
            .filter((child) => !passed.includes(child.identifier))
            .map((child) => ({ kind: 'issue', ...child }))
      const team = claimable ? owner : entry
      byOwner.set(team, [
        ...(byOwner.get(team) ?? []),
        ...rows.map((item) => ({ ...item, team: team.team, teamKey: team.teamKey })),
      ])
    }
  const lists = [...byOwner].map(([entry, rows]) => ({ entry, rows }))
  // Each team stays whole: a worker takes the first row it can use, so rows of two teams mixed
  // together would let one blocked head hand its turn away. A team with a refused unit was recorded
  // as served but got nothing, so it still holds the turn.
  const owed = new Set(passed.map((identifier) => ownerOf(entries, identifier)))
  return leastRecentlyServed(lists, served)
    .sort((a, b) => Number(owed.has(b.entry)) - Number(owed.has(a.entry)))
    .flatMap(({ rows }) => rows)
}

/**
 * @param {string} verb @param {'build'|'plan'} stage @param {string[]} rest
 * @param {{write: (text: string) => void, errWrite: (text: string) => void, env: any,
 *   resolveAdapter: (options: any) => any, loadConfig: (options?: any) => any, cwd?: string}} io
 */
export async function runListStage(
  verb,
  stage,
  rest,
  { write, errWrite, env, resolveAdapter, loadConfig, cwd = process.cwd() },
) {
  const fail = (message) => {
    errWrite(`${verb}: ${oneLine(message)}\n`)
    return 2
  }
  const { flags, error } = parseStageFlags(
    rest,
    stage === 'plan' ? LIST_UNPLANNED_FLAGS : LIST_STAGE_FLAGS,
  )
  if (error) return fail(error)
  let adapter
  try {
    adapter = resolveAdapter({ env, bindTeam: false })
  } catch (err) {
    return fail(`could not resolve the tracker adapter: ${err?.message ?? err}`)
  }
  // A narrowed selection cannot fall back to the unfiltered operation descriptor.
  if (typeof adapter?.selectPlanned !== 'function') {
    return fail(
      'resolved tracker adapter has no selectPlanned capability, so a configured selection filter cannot be applied',
    )
  }
  let config
  try {
    config = loadConfig({ bindTeam: false })
  } catch (err) {
    return fail(`could not derive the selection from the repo config: ${err?.message ?? err}`)
  }
  let rows
  try {
    const scopes = teamScopes(config, adapter, flags.team)
    if (scopes === null) {
      rows = await readStageRows(adapter, config, { verb, stage, flags, errWrite })
    } else {
      const printed = new Set()
      const once = (line) => {
        if (!printed.has(line)) errWrite(line)
        printed.add(line)
      }
      const read = { verb, stage, flags: { ...flags, team: undefined }, errWrite: once }
      const { done, failed } = await scanTeams(scopes, (scope) =>
        readStageRows(scope.adapter, scope.config, read),
      )
      for (const failure of failed) errWrite(`${verb}: ${teamFailure(failure)}\n`)
      if (!done.length) return 2
      rows = mergeTeamRows(done, {
        entries: linearTeamEntries(config),
        failed: failed.map(({ entry }) => entry),
        served: readServedTeams(stage, { cwd }),
        passed: flags.passed?.split(',') ?? [],
      })
    }
  } catch (err) {
    return fail(err?.message ?? err)
  }
  write(JSON.stringify(rows) + '\n')
  return 0
}
