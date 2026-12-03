#!/usr/bin/env node

import { readFileSync } from 'node:fs'
import { parseArgs } from 'node:util'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'

/**
 * @typedef {{number: number, headRefOid: string, isCrossRepository: boolean,
 * headRepositoryOwner: {login: string} | null}} MirrorPullRequest
 * @typedef {{outcome: 'selected', number: number} |
 * {outcome: 'stale', number: number, headRefOid: string} |
 * {outcome: 'none'} | {outcome: 'ambiguous', numbers: number[]}} Selection
 */

/**
 * @param {MirrorPullRequest[]} pulls
 * @param {{owner: string, headSha: string}} options
 * @returns {Selection}
 */
export function selectMirrorPullRequest(pulls, { owner, headSha }) {
  const candidates = pulls.filter(
    (pull) =>
      pull.isCrossRepository === false &&
      pull.headRepositoryOwner?.login.toLowerCase() === owner.toLowerCase(),
  )
  if (candidates.length === 0) return { outcome: 'none' }
  if (candidates.length > 1) {
    return { outcome: 'ambiguous', numbers: candidates.map((pull) => pull.number) }
  }
  const candidate = candidates[0]
  return candidate.headRefOid === headSha
    ? { outcome: 'selected', number: candidate.number }
    : { outcome: 'stale', number: candidate.number, headRefOid: candidate.headRefOid }
}

if (isMainModule(import.meta.url)) {
  try {
    const { values } = parseArgs({
      options: { owner: { type: 'string' }, 'head-sha': { type: 'string' } },
      strict: true,
      allowPositionals: false,
    })
    if (!values.owner?.trim() || !/^[a-fA-F0-9]{40}$/.test(values['head-sha'] ?? '')) {
      throw new Error('usage: select-mirror-pr.mjs --owner <login> --head-sha <40-hex sha>')
    }
    const pulls = JSON.parse(readFileSync(0, 'utf8'))
    if (!Array.isArray(pulls)) throw new Error('stdin must be a JSON array of pull requests')
    const result = selectMirrorPullRequest(pulls, {
      owner: values.owner,
      headSha: /** @type {string} */ (values['head-sha']),
    })
    switch (result.outcome) {
      case 'selected':
        console.log(result.number)
        break
      case 'none':
        process.exitCode = 3
        break
      case 'stale':
        console.error(
          `mirror PR #${result.number} head is ${result.headRefOid}; waiting for pushed head`,
        )
        process.exitCode = 4
        break
      case 'ambiguous':
        console.error(`multiple same-repository mirror PRs: ${result.numbers.join(', ')}`)
        process.exitCode = 5
        break
    }
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error))
    process.exitCode = 1
  }
}
