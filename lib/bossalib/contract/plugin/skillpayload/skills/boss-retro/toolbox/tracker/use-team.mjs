import path from 'node:path'
import { parseArgs } from 'node:util'
import { trackerConfigFor } from '../skill-config.mjs'
import { entryForPath, entryForTeam, entryForTicket, linearTeamEntries } from './linear-teams.mjs'
import {
  clearRunTeam,
  findGitDirs,
  recordServedTeam,
  writeRunTeam,
} from './linear-team-binding.mjs'

export const USE_TEAM_USAGE = `  use-team <TICKET|TEAMKEY> [--stage build|plan]
  use-team --path <folder or file> [--stage build|plan]
      Choose the Linear team later calls of this run use, in a repository that lists several.
      Prints {"team","teamKey","states","labels","mcpServer"}. --stage also records the team as
      served, so the next scan of that stage starts elsewhere. With one team it only prints it.
      exit 2 when no team matches, 64 on usage.
  use-team --clear
      Forget this run's team, so that later calls cover every team again.
  use-team --filing
      Choose the team for tickets no other ticket names: BOSS_TRACKER_TEAM, else the team whose
      paths cover the repository root, else the first listed. An earlier choice does not carry over.
`
const oneLine = (error) =>
  String(error instanceof Error ? error.message : error).replace(/[\r\n]+/g, ' ')

/** @param {string[]} rest */
function parseTarget(rest) {
  const { values, positionals } = parseArgs({
    args: rest,
    strict: true,
    allowPositionals: true,
    options: {
      path: { type: 'string' },
      stage: { type: 'string' },
      clear: { type: 'boolean' },
      filing: { type: 'boolean' },
    },
  })
  const targets = [...positionals, ...(values.path === undefined ? [] : [values.path])]
  if (values.clear || values.filing) {
    if (targets.length || values.stage !== undefined || (values.clear && values.filing))
      throw new Error('--clear and --filing take no ticket, team key, --path or --stage')
    return { clear: values.clear, filing: values.filing }
  }
  if (targets.length !== 1 || !targets[0].trim())
    throw new Error('expected one ticket, team key or --path <folder or file>')
  if (values.stage !== undefined && !['build', 'plan'].includes(values.stage))
    throw new Error('--stage must be build or plan')
  return { name: positionals[0], folder: values.path, stage: values.stage }
}

/** @param {import('./linear-teams.mjs').TeamEntry[]} entries @param {string} target @param {string} cwd */
function entryForFolder(entries, target, cwd) {
  const root = findGitDirs(cwd)?.root ?? cwd
  const relative = path.relative(root, path.resolve(cwd, target))
  const entry = entryForPath(entries, relative.split(path.sep).join('/'))
  if (!entry) throw new Error(`no configured Linear team covers the path ${target}`)
  return entry
}

/** @param {import('./linear-teams.mjs').TeamEntry[]} entries @param {string} [pinned] */
const filingEntry = (entries, pinned) =>
  pinned ? entryForTeam(entries, pinned) : (entryForPath(entries, '') ?? entries[0])

/**
 * @param {string[]} rest
 * @param {{write: (text: string) => void, errWrite: (text: string) => void, env: NodeJS.ProcessEnv,
 *   loadConfig: (options: {bindTeam: boolean}) => any, cwd?: string, now?: () => number}} io
 */
export function runUseTeam(
  rest,
  { write, errWrite, env, loadConfig, cwd = process.cwd(), now = Date.now },
) {
  /** @param {unknown} error @param {number} code */
  const fail = (error, code) => {
    errWrite(`use-team: ${oneLine(error)}\n`)
    return code
  }
  let target
  try {
    target = parseTarget(rest)
  } catch (error) {
    return fail(error, 64)
  }
  try {
    const config = loadConfig({ bindTeam: false })
    const entries = linearTeamEntries(config)
    if (target.clear) {
      if (entries.length) clearRunTeam({ env, cwd })
      return 0
    }
    /** @type {Partial<import('./linear-teams.mjs').TeamEntry>} */
    let chosen = trackerConfigFor(config) ?? {}
    if (entries.length && config.adapters?.tracker === 'linear') {
      const pinned = env.BOSS_TRACKER_TEAM?.trim()
      const entry = target.filing
        ? filingEntry(entries, pinned)
        : target.folder !== undefined
          ? entryForFolder(entries, target.folder, cwd)
          : (entryForTicket(entries, target.name) ?? entryForTeam(entries, target.name))
      if (pinned && pinned.toLowerCase() !== entry.teamKey.toLowerCase())
        throw new Error(
          `BOSS_TRACKER_TEAM fixes this run to team ${pinned}, so it cannot use ${entry.teamKey}`,
        )
      writeRunTeam(entry.teamKey, { env, cwd })
      if (target.stage !== undefined) {
        try {
          recordServedTeam(target.stage, entry.teamKey, { cwd, now: new Date(now()) })
        } catch (error) {
          errWrite(`use-team: could not record the served team: ${oneLine(error)}\n`)
        }
      }
      chosen = entry
    }
    const { team = null, teamKey = null, states = {}, labels = {}, mcpServer = null } = chosen
    write(`${JSON.stringify({ team, teamKey, states, labels, mcpServer })}\n`)
    return 0
  } catch (error) {
    return fail(error, 2)
  }
}
