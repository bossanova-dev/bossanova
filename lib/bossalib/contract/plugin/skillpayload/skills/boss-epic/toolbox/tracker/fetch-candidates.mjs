import crypto from 'node:crypto'
import { renameSync, rmSync, statSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { parseArgs } from 'node:util'
import {
  descriptionAppearsTruncated,
  keyChangesSection,
  trackerConfigFor,
} from '../skill-config.mjs'
import { TRACKER_CREDENTIALS_MISSING } from './adapter-core.mjs'
import { effectiveTeamFlag } from './list-stage.mjs'
import { scanTeams, teamFailure, teamScopes } from './linear-team-scan.mjs'
import {
  TRACKER_TEAM_UNRESOLVED,
  boundEntry,
  entryForTicket,
  linearTeamEntries,
  noTeamMessage,
  teamError,
} from './linear-teams.mjs'

// EX_USAGE (sysexits.h). Distinct from the read-failure code 2 on purpose: a caller falls back to
// the MCP read on exit 2, and a mis-substituted invocation must stop the run instead of silently
// routing every run back through the retyped path.
export const EX_USAGE = 64

class Refusal extends Error {}

/** @param {any} adapter @param {any} config @param {string[]} states @returns {string[]} */
function candidateStates(adapter, config, states) {
  const defaults = trackerConfigFor(config)?.states
  const adapterStates =
    !states.length && typeof adapter.states === 'function' ? adapter.states() : null
  const selected = states.length
    ? states
    : ['planned', 'inProgress', 'inReview'].map((role) => {
        const name = adapterStates?.[role]
        return typeof name === 'string' && name.trim() !== '' ? name : defaults?.[role]
      })
  if (selected.some((state) => typeof state !== 'string' || state.trim() === ''))
    throw new Refusal('configured candidate states missing; could not evaluate')
  return [...new Set(selected)]
}

/** @param {any} candidates */
function checkedRows(candidates) {
  if (!Array.isArray(candidates))
    throw new Refusal('unreadable candidate array; could not evaluate')
  for (const row of candidates) {
    if (
      !row ||
      !['id', 'identifier', 'title', 'stateName', 'stateType'].every(
        (key) => typeof row[key] === 'string' && row[key].trim() !== '',
      ) ||
      typeof row.description !== 'string' ||
      !row.description.isWellFormed() ||
      !Object.hasOwn(row, 'parentId') ||
      (row.parentId !== null && (typeof row.parentId !== 'string' || row.parentId.trim() === '')) ||
      Object.hasOwn(row, 'state') ||
      !['state', 'id'].includes(row.source)
    )
      throw new Refusal('unreadable candidate fields; could not evaluate')
    if (descriptionAppearsTruncated(row.description))
      throw new Refusal('truncated candidate description; could not evaluate')
  }
  return candidates
}

/**
 * @param {import('./linear-team-scan.mjs').TeamScope[]} scanned
 * @param {{all: import('./linear-team-scan.mjs').TeamScope[], config: any, states: string[], ids: string[],
 *   limit: number, needed: import('./linear-teams.mjs').TeamEntry|null, warn: (line: string) => void}} call
 */
async function readTeams(scanned, { all, config, states, ids, limit, needed, warn }) {
  /** @type {Map<string, string[]>} */
  const idsByTeam = new Map()
  for (const id of ids) {
    const owner = entryForTicket(linearTeamEntries(config), id) ?? needed
    if (!owner) throw teamError(noTeamMessage(linearTeamEntries(config)))
    idsByTeam.set(owner.teamKey, [...(idsByTeam.get(owner.teamKey) ?? []), id])
  }
  const scans = new Set(scanned.map(({ entry }) => entry.teamKey))
  const { done, failed } = await scanTeams(
    all.filter(({ entry }) => scans.has(entry.teamKey) || idsByTeam.has(entry.teamKey)),
    async ({ entry, config: own, adapter }) => {
      const rows = checkedRows(
        await adapter.selectCandidates({
          states: candidateStates(adapter, own, states),
          ids: idsByTeam.get(entry.teamKey) ?? [],
          limit,
        }),
      )
      return rows
        .filter((row) => row.source === 'id' || scans.has(entry.teamKey))
        .map((row) => ({ ...row, team: entry.team, teamKey: entry.teamKey }))
    },
  )
  const lines = failed.map(({ entry, error }) =>
    teamFailure({ entry, error: safeReason(error, { named: true }) }),
  )
  const fatal =
    !done.length ||
    failed.some(({ entry }) => idsByTeam.has(entry.teamKey) || entry.teamKey === needed?.teamKey)
  if (fatal) throw new Refusal(lines.join('; '))
  lines.forEach(warn)
  return {
    candidates: done.flatMap(({ value }) => value),
    failedTeams: failed.map(({ entry }) => entry.teamKey),
    partial: failed.some(({ entry }) =>
      done.some((other) => other.entry.apiKeyEnv === entry.apiKeyEnv),
    ),
  }
}

/**
 * Tracker errors can contain response bodies, credentials, and request text. Never echo them. A team
 * refusal, and the missing key of a `named` team, name only the team and the variable.
 * @param {any} err @param {{named?: boolean}} [options]
 */
function safeReason(err, { named = false } = {}) {
  if (err instanceof Refusal || err?.code === TRACKER_TEAM_UNRESOLVED) return err.message
  if (err?.code === TRACKER_CREDENTIALS_MISSING)
    return named ? err.message : 'tracker credential missing; could not evaluate'
  return 'tracker read failed; could not evaluate'
}

/**
 * @param {string[]} rest
 * @param {{write: (text: string) => void, errWrite: (text: string) => void, env: any,
 *   resolveAdapter: (options: any) => any, loadConfig: (options?: any) => any}} io
 */
export async function runFetchCandidates(
  rest,
  { write, errWrite, env, resolveAdapter, loadConfig },
) {
  const fail = (message, code = 2) => {
    errWrite(`fetch-candidates: ${message}\n`)
    return code
  }
  let outFile, teamFlag, limit
  /** @type {string[]} */
  let states = []
  /** @type {string[]} */
  let ids = []
  try {
    const { values } = parseArgs({
      args: rest,
      options: {
        'out-file': { type: 'string', multiple: true },
        state: { type: 'string', multiple: true, default: [] },
        id: { type: 'string', multiple: true, default: [] },
        limit: { type: 'string', multiple: true, default: ['250'] },
        team: { type: 'string', multiple: true },
      },
    })
    for (const name of ['out-file', 'team', 'limit'])
      if (values[name]?.length > 1) return fail(`usage: repeated --${name}`, EX_USAGE)
    if (
      Object.values(values)
        .flat()
        .some((value) => String(value).trim() === '')
    )
      throw new Error('empty value')
    outFile = values['out-file']?.[0]
    teamFlag = values.team?.[0].trim()
    states = values.state.map((state) => state.trim())
    ids = values.id.flatMap((list) => list.split(',').map((id) => id.trim()))
    limit = /^\d+$/.test(values.limit[0]) ? Number(values.limit[0]) : 0
  } catch {
    return fail(
      'usage: expected --out-file <path> [--state <name>]... [--id <id>[,<id>...]]... [--limit <1-250>] [--team <name>]',
      EX_USAGE,
    )
  }
  if (ids.includes('')) return fail('usage: empty --id', EX_USAGE)
  if (limit < 1 || limit > 250) return fail('usage: --limit must be 1-250', EX_USAGE)
  if (!outFile) return fail('usage: --out-file required', EX_USAGE)
  let adapter, config
  try {
    adapter = resolveAdapter({ env, bindTeam: false })
    config = loadConfig({ bindTeam: false })
  } catch {
    return fail('could not resolve tracker configuration')
  }
  if (typeof adapter?.selectCandidates !== 'function')
    return fail('missing selectCandidates capability; could not evaluate')
  let candidates
  /** @type {string[]} */
  let failedTeams = []
  let partial = false
  try {
    const all = teamScopes(config, adapter)
    if (all === null) {
      const team = effectiveTeamFlag(config, teamFlag, (line) =>
        errWrite(`fetch-candidates: ${line}\n`),
      )
      candidates = checkedRows(
        await adapter.selectCandidates({
          states: candidateStates(adapter, config, states),
          ids: [...new Set(ids)],
          limit,
          ...(team === undefined ? {} : { team }),
        }),
      )
    } else {
      const run = loadConfig()
      const scanned = teamScopes(run, adapter, teamFlag) ?? all
      const read = await readTeams(scanned, {
        all,
        config,
        states,
        ids: [...new Set(ids)],
        limit,
        needed: teamFlag === undefined ? boundEntry(run) : scanned[0].entry,
        warn: (line) => errWrite(`fetch-candidates: ${line}\n`),
      })
      candidates = read.candidates
      failedTeams = read.failedTeams
      partial = read.partial
    }
  } catch (err) {
    return fail(safeReason(err))
  }
  let serialized
  try {
    serialized = JSON.stringify(
      // `stateScope` records whether the state scan used the default states: a `--state`
      // override narrows it, so the deps verb must not treat the file as a complete set.
      candidates.map((row) => ({
        ...row,
        keyChanges: keyChangesSection(config, row.description),
        stateScope: states.length || partial ? 'override' : 'default',
      })),
    )
  } catch {
    return fail('could not serialize candidates')
  }
  const target = path.resolve(outFile)
  const temp = path.join(
    path.dirname(target),
    `.${path.basename(target)}.${process.pid}.${crypto.randomBytes(6).toString('hex')}.tmp`,
  )
  let bytes
  try {
    writeFileSync(temp, serialized, { encoding: 'utf8', flag: 'wx', mode: 0o600 })
    renameSync(temp, target)
    bytes = statSync(target).size
  } catch {
    rmSync(temp, { force: true })
    return fail('could not write candidate file')
  }
  write(
    JSON.stringify({
      outcome: 'candidates-written',
      count: candidates.length,
      byState: candidates.filter((row) => row.source === 'state').length,
      byId: candidates.filter((row) => row.source === 'id').length,
      bytes,
      out: outFile,
      ...(failedTeams.length ? { failedTeams } : {}),
    }) + '\n',
  )
  return 0
}
