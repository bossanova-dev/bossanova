import crypto from 'node:crypto'
import { mkdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { linearTeamEntries, scopeConfigToTeam, teamError } from './linear-teams.mjs'

const FOLDER = 'boss-tracker-team'

/**
 * This checkout's root, its own git directory and the one its worktrees share, read from disk so a
 * config load starts no process. Null outside a checkout.
 * @param {string} cwd @returns {{root: string, gitDir: string, commonDir: string}|null}
 */
export function findGitDirs(cwd) {
  for (let root = path.resolve(cwd); ; root = path.dirname(root)) {
    const dotGit = path.join(root, '.git')
    const stat = statSync(dotGit, { throwIfNoEntry: false })
    if (stat) {
      const link = stat.isFile() ? /^gitdir: (.+)$/m.exec(readFileSync(dotGit, 'utf8')) : null
      const gitDir = link ? path.resolve(root, link[1].trim()) : dotGit
      return { root, gitDir, commonDir: path.resolve(gitDir, commonDirOf(gitDir)) }
    }
    if (path.dirname(root) === root) return null
  }
}

/** @param {string} gitDir */
function commonDirOf(gitDir) {
  try {
    return readFileSync(path.join(gitDir, 'commondir'), 'utf8').trim()
  } catch {
    return '.' // Only a linked worktree has the file.
  }
}

/** @param {string} gitDir @param {NodeJS.ProcessEnv} env */
function bindingFile(gitDir, env) {
  const run = env.BOSS_AGENT_SESSION_ID || 'local'
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(run))
    throw teamError('BOSS_AGENT_SESSION_ID is not usable as a file name')
  return path.join(gitDir, FOLDER, `${run}.json`)
}

/** @param {string} file @param {object} value */
function writeJson(file, value) {
  mkdirSync(path.dirname(file), { recursive: true })
  const temp = `${file}.${process.pid}.${crypto.randomBytes(6).toString('hex')}.tmp`
  try {
    writeFileSync(temp, `${JSON.stringify(value)}\n`, { flag: 'wx' })
    renameSync(temp, file)
  } finally {
    rmSync(temp, { force: true })
  }
}

/** @param {string} file @returns {any} the parsed file, or null when there is none */
function readJson(file) {
  let text
  try {
    text = readFileSync(file, 'utf8')
  } catch (error) {
    if (/** @type {NodeJS.ErrnoException} */ (error).code === 'ENOENT') return null
    throw error
  }
  return JSON.parse(text)
}

/** Bind this run to a team. @param {string} teamKey
 * @param {{env: NodeJS.ProcessEnv, cwd: string}} run */
export function writeRunTeam(teamKey, { env, cwd }) {
  const dirs = findGitDirs(cwd)
  if (!dirs) throw teamError('cannot remember the team: not inside a git checkout')
  writeJson(bindingFile(dirs.gitDir, env), { teamKey })
}

/** Forget this run's team; fine when it has none. @param {{env: NodeJS.ProcessEnv, cwd: string}} run */
export function clearRunTeam({ env, cwd }) {
  const dirs = findGitDirs(cwd)
  if (dirs) rmSync(bindingFile(dirs.gitDir, env), { force: true })
}

/** @param {{env: NodeJS.ProcessEnv, cwd: string}} run
 * @returns {{teamKey: string, source: string}|null} */
function runTeam({ env, cwd }) {
  const pinned = env.BOSS_TRACKER_TEAM?.trim()
  if (pinned) return { teamKey: pinned, source: 'BOSS_TRACKER_TEAM' }
  const dirs = findGitDirs(cwd)
  if (!dirs) return null
  const file = bindingFile(dirs.gitDir, env)
  let teamKey
  try {
    const bound = readJson(file)
    if (bound === null) return null
    teamKey = bound.teamKey
  } catch {
    teamKey = undefined
  }
  if (typeof teamKey !== 'string' || teamKey === '')
    throw teamError(`the run's team file ${file} is unreadable; run use-team again`)
  return { teamKey, source: `the run's team file ${file}` }
}

/**
 * Scope a loaded `teams` config to this run's team. Returned unchanged when the config lists no
 * teams or the run has none yet; a binding that names no configured team is an error.
 * @template T @param {T} config @param {{env: NodeJS.ProcessEnv, cwd: string}} run @returns {T}
 */
export function bindConfigToRun(config, run) {
  const entries = linearTeamEntries(config)
  const bound = entries.length ? runTeam(run) : null
  if (!bound) return config
  const wanted = bound.teamKey.toLowerCase()
  const entry = entries.find((candidate) => candidate.teamKey.toLowerCase() === wanted)
  if (!entry)
    throw teamError(
      `${bound.source} names Linear team ${bound.teamKey}, which is not configured (configured: ${entries.map((candidate) => candidate.teamKey).join(', ')})`,
    )
  return scopeConfigToTeam(config, entry)
}

/** @param {string} stage @param {string} cwd */
function servedFile(stage, cwd) {
  const dirs = findGitDirs(cwd)
  return dirs && path.join(dirs.commonDir, FOLDER, `served-${stage}.json`)
}

/** When each team was last served at a stage: `{<teamKey>: <ISO time>}`, `{}` when unknown.
 * @param {string} stage @param {{cwd: string}} run @returns {Record<string, string>} */
export function readServedTeams(stage, { cwd }) {
  try {
    const file = servedFile(stage, cwd)
    const served = file && readJson(file)
    return served && typeof served === 'object' && !Array.isArray(served) ? served : {}
  } catch {
    return {}
  }
}

/** @param {string} stage @param {string} teamKey @param {{cwd: string, now: Date}} run */
export function recordServedTeam(stage, teamKey, { cwd, now }) {
  const file = servedFile(stage, cwd)
  if (!file) throw teamError('not inside a git checkout')
  writeJson(file, { ...readServedTeams(stage, { cwd }), [teamKey]: now.toISOString() })
}
