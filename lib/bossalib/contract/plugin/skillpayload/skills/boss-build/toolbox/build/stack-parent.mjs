import { spawnSync } from 'node:child_process'

import { classifyBlocker, isInReview, prUrlsOf } from '../tracker/blocker-clearance.mjs'

/** @typedef {{ number: number, baseRefName: string, headRefName: string }} OpenPart */

// How many pull requests an agent piles up without being asked. Each one waits for all below it.
export const MAX_STACK = 4

const PR_URL = /^https?:\/\/github\.com\/([^/\s]+\/[^/\s]+)\/pull\/(\d+)$/i

/** The checkout's GitHub repository as `owner/name`, or null. */
export function originRepo({ run = spawnSync } = {}) {
  const result = run('git', ['remote', 'get-url', 'origin'], { encoding: 'utf8', timeout: 5_000 })
  const match =
    result?.status === 0 &&
    String(result.stdout)
      .trim()
      .match(/github\.com[:/]([^/\s]+\/[^/\s]+?)(?:\.git)?\/?$/i)
  return match ? match[1] : null
}

/**
 * Find the open pull request whose head is `branch`; null when there is none. Throws when the
 * answer cannot be read.
 * @param {string} repo @param {string} branch @returns {OpenPart|null}
 */
export function openPrByHead(repo, branch, { run = spawnSync } = {}) {
  const fields = 'number,baseRefName,headRefName'
  const result = run(
    'gh',
    ['pr', 'list', '--repo', repo, '--head', branch, '--state', 'open', '--json', fields],
    { encoding: 'utf8', timeout: 10_000, stdio: ['ignore', 'pipe', 'pipe'] },
  )
  if (result?.status !== 0) throw new Error(`could not read the pull request of ${branch}`)
  return JSON.parse(String(result.stdout))[0] ?? null
}

/**
 * Choose the open pull request a ticket's work can start on: finished and green, in this
 * repository, and already containing every other open one the ticket needs. Null when the blockers
 * form no single line, or the line is as long as an agent may make it.
 * @param {{
 *   blockers: any[], prFacts: Map<string, any>, inReviewState?: string, repo: string|null,
 *   prByHead?: (repo: string, branch: string) => OpenPart|null,
 * }} params
 * @returns {{ id: string, pr: string, number: number, also: string[] }|null}
 */
export function stackParent({ blockers, prFacts, inReviewState, repo, prByHead = openPrByHead }) {
  const needed = []
  for (const blocker of blockers) {
    if (classifyBlocker(blocker, { prFacts }).clearance === 'cleared') continue
    const open = prUrlsOf(blocker).filter((url) => prFacts.get(url)?.state === 'OPEN')
    const [url, ...others] = open
    const facts = prFacts.get(url)
    const [, prRepo, number] = url?.match(PR_URL) ?? []
    if (
      others.length > 0 ||
      !isInReview(blocker, inReviewState) ||
      facts?.isDraft !== false ||
      facts.green !== true ||
      !facts.headRefName ||
      !facts.baseRefName ||
      !repo ||
      prRepo?.toLowerCase() !== repo.toLowerCase()
    )
      return null
    needed.push({ id: blocker.id, pr: url, number: Number(number), facts })
  }
  for (const top of needed) {
    const missing = new Set(needed.map((entry) => entry.number))
    missing.delete(top.number)
    let base = top.facts.baseRefName
    let parts = 1
    try {
      for (let below; parts < MAX_STACK && (below = prByHead(repo, base)); parts++) {
        missing.delete(below.number)
        base = below.baseRefName
      }
    } catch {
      return null
    }
    if (missing.size > 0) continue
    if (parts >= MAX_STACK) return null
    const also = needed.filter((entry) => entry !== top).map((entry) => entry.id)
    return { id: top.id, pr: top.pr, number: top.number, also }
  }
  return null
}
