import { spawnSync } from 'node:child_process'
import { globToRegExp } from '../skill-config.mjs'

/**
 * What limits a merge rule to some files, and what pauses it. A rule with `paths` holds only for a
 * pull request all of whose files are under them. With `since` it pauses itself once a change under
 * its paths was reverted on the base branch from that day on. The base branch's own history says
 * so, so every computer sees the same pause without keeping one.
 *
 * @typedef {import('./verify-merge-policy.mjs').MergeRule} MergeRule
 * @typedef {{sha: string, at: string, subject: string, reverted: number|null, paths: string[]}} Revert
 * @typedef {(command: string, args: string[], options: {cwd?: string, encoding: 'utf8', maxBuffer: number, timeout: number}) => {status: number|null, stdout?: string}} Run
 */

// A revert by GitHub's button or `git revert`, or a `revert:` commit. Not a revert of a revert,
// which puts the change back.
const REVERT = /^(?:Revert "(?!Revert ")|revert(?:\([^)]*\))?!?: )/
const NUMBER_IN_BODY = /^Reverts (?:[\w.-]+\/[\w.-]+)?#(\d+)\s*$/m
const NUMBERS_IN_SUBJECT = /#(\d+)/g

/** @param {readonly string[]} paths @param {readonly string[]} globs */
export function allUnder(paths, globs) {
  const patterns = globs.map(globToRegExp)
  return paths.length > 0 && paths.every((path) => patterns.some((pattern) => pattern.test(path)))
}

/** The revert that pauses `rule`, or null.
 * @param {MergeRule} rule @param {readonly Revert[]} reverts */
export function pausedBy(rule, reverts) {
  const { paths, since } = rule
  if (!paths || !since) return null
  return (
    reverts.find(
      (revert) => Date.parse(revert.at) >= Date.parse(since) && allUnder(revert.paths, paths),
    ) ?? null
  )
}

/**
 * Whether the rule may be used for a head: every one of its files is under the rule's paths, and
 * nothing pauses the rule. Files or a history that could not be read never let one through.
 * @param {MergeRule} rule @param {{files?: readonly string[]|null, reverts?: readonly Revert[]|null}} facts
 */
export function inScope(rule, { files, reverts }) {
  if (rule.paths && !(files && allUnder(files, rule.paths))) return false
  if (rule.paths && rule.since) return Boolean(reverts) && pausedBy(rule, reverts ?? []) === null
  return true
}

/** The day from which `rules` need the history, or null when none does.
 * @param {readonly MergeRule[]|null} rules */
export function historyNeeded(rules) {
  const days = (rules ?? []).flatMap((rule) => (rule.paths && rule.since ? [rule.since] : []))
  return days.length > 0 ? days.sort()[0] : null
}

/** The number of the pull request a revert took back, when its message says.
 * @param {string} subject @param {string} body */
function revertedNumber(subject, body) {
  const named = NUMBER_IN_BODY.exec(body)?.[1]
  // `Revert "Faster search (#12)" (#15)`: the first is the one taken back.
  const inSubject = [...subject.matchAll(NUMBERS_IN_SUBJECT)].map((match) => match[1])
  const number = named ?? (inSubject.length > 1 ? inSubject[0] : undefined)
  return number === undefined ? null : Number(number)
}

/**
 * The reverts on the first-parent history of `sha` since a day, newest first, or null when that
 * history cannot be read whole.
 * @param {{sha: string, since: string, cwd?: string, run?: Run}} options @returns {Revert[]|null}
 */
export function readReverts({ sha, since, cwd, run = spawnSync }) {
  /** @param {string[]} args */
  const git = (args) => {
    const result = run('git', args, {
      cwd,
      encoding: 'utf8',
      maxBuffer: 64 * 1024 * 1024,
      timeout: 60_000,
    })
    return result.status === 0 ? String(result.stdout ?? '') : null
  }
  const hasCommit = () => git(['cat-file', '-e', `${sha}^{commit}`]) !== null
  if (!hasCommit()) {
    git(['fetch', '--no-tags', '--quiet', 'origin', sha])
    if (!hasCommit()) return null
  }
  if (git(['rev-parse', '--is-shallow-repository'])?.trim() !== 'false') return null
  const out = git([
    'log',
    '--first-parent',
    '--diff-merges=first-parent',
    '--no-renames',
    `--since=${since}T00:00:00Z`,
    '-i',
    '--grep=^revert',
    '--name-only',
    '-z',
    '--format=%x01%H%x02%cI%x02%s%x02%b%x02',
    sha,
    '--',
  ])
  if (out === null) return null
  return out
    .split('\x01')
    .slice(1)
    .flatMap((entry) => {
      const [commit, at, subject, body, names] = entry.split('\x02')
      if (!REVERT.test(subject)) return []
      const paths = names.split('\0').flatMap((name) => name.replace(/^\n+/, '') || [])
      return [{ sha: commit, at, subject, reverted: revertedNumber(subject, body), paths }]
    })
}
