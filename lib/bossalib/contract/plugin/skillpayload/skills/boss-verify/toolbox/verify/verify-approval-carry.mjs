import { ensureCommit } from './verify-range.mjs'
import { globToRegExp } from '../skill-config.mjs'
import { generationChecksPassed } from './verify-pr-state.mjs'

const isSha = (value) => typeof value === 'string' && /^[0-9a-f]{40}$/i.test(value)

/**
 * The whitespace-exact patch-id of `headSha`'s own change: its diff against its merge base with
 * `baseSha`, paths matching `generatedPaths` left out, binary contents included. `{patchId,
 * mergeBase}` or `{why}` when a commit, the merge base, the diff or the id cannot be read, or
 * nothing is left.
 */
export function readChangePatchId(read, { baseSha, headSha, generatedPaths = [] }) {
  if (!isSha(baseSha) || !isSha(headSha)) return { why: 'no-sha' }
  if (!ensureCommit(read, baseSha) || !ensureCommit(read, headSha))
    return { why: 'commit-unavailable' }
  const mb = read('git', ['merge-base', baseSha, headSha])
  if (!mb.ok || !isSha(mb.output)) return { why: 'merge-base-unreadable' }
  const range = [mb.output, headSha]
  const names = read('git', ['diff', '--name-only', '-z', '--no-renames', ...range], { raw: true })
  if (!names.ok) return { why: 'diff-unreadable' }
  const generated = generatedPaths.map(globToRegExp)
  const kept = names.output
    .split('\0')
    .filter((path) => path && !generated.some((re) => re.test(path)))
  if (kept.length === 0) return { why: 'no-hand-written-change' }
  const diff = read(
    'git',
    [
      'diff',
      '--binary',
      '--no-renames',
      '--no-color',
      '--no-ext-diff',
      '--no-textconv',
      ...range,
      '--',
      ...kept.map((path) => `:(literal)${path}`),
    ],
    { raw: true },
  )
  if (!diff.ok) return { why: 'diff-unreadable' }
  // --verbatim keeps whitespace in the hash: the default strips it, so an indentation-only change
  // to Python or a split shell argument would carry an approval to code nobody saw.
  const id = read('git', ['patch-id', '--verbatim'], { input: diff.output })
  const patchId = id.ok ? id.output.split(/\s+/)[0].toLowerCase() : ''
  return isSha(patchId) ? { patchId, mergeBase: mb.output } : { why: 'patch-id-unreadable' }
}

/**
 * Does an earlier head's approval carry to `headSha`? `{carry: {from, waives, url, patchId}}`, or
 * `{why, from?}`. `policy` is the base tip's.
 * Call it only past the CI gate. Any read that fails is no carry.
 */
export function judgeCarry(read, { headSha, baseSha, rollup, policy }, candidate) {
  if (candidate.why) return candidate
  const { from } = candidate
  const generatedPaths = policy?.generatedPaths ?? []
  const generatedChecks = policy?.generatedChecks ?? []
  // An empty check list proves nothing, so generated paths are left out only when checks are named.
  if (generatedPaths.length > 0 && generatedChecks.length === 0)
    return { why: 'generated-paths-unproven', from }
  if (!generationChecksPassed(rollup, generatedChecks))
    return { why: 'generation-checks-not-passed', from }
  const approved = readChangePatchId(read, { baseSha, headSha: from, generatedPaths })
  if (approved.why) return { why: `approved-head-${approved.why}`, from }
  const current = readChangePatchId(read, { baseSha, headSha, generatedPaths })
  if (current.why) return { why: `head-${current.why}`, from }
  if (approved.patchId !== current.patchId) return { why: 'change-differs', from }
  return { carry: { ...candidate, patchId: current.patchId } }
}
