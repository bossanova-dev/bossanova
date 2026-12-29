// verify-merge-rules.mjs — what a repository's merge rules did, which rule its owner's own merges
// suggest, and one change to them.
//
//   node verify-merge-rules.mjs report --repo o/r --base main [--dismissed <glob>]…
//                               [--replied <n>@<time>[,…]] [--streak 20]
//   node verify-merge-rules.mjs edit --file .boss-skills.json --change <json>
//
// `report` only reads and prints one JSON object. `--replied` says when the person last wrote to the
// agent of a pull request that was ready: a commit after that means that they sent it back. `edit` changes the file in place: `--change` is
// one of {"add": rule}, {"remove": rule}, {"resume": rule, "since": day} and
// {"alwaysReview": [glob, …]}. Exit 0, 1 when GitHub or the file could not be read, 2 on a usage error.
import { readFileSync, writeFileSync } from 'node:fs'
import { isDeepStrictEqual, parseArgs } from 'node:util'
import { isMainModule } from '../main-module.mjs'
import { globToRegExp, verifyPolicyFromConfigText } from '../skill-config.mjs'
import {
  commandReader,
  parseParkDescription,
  readBasePolicy,
  readBaseTipSha,
} from './verify-gate.mjs'
import { mergeRules } from './verify-merge-policy.mjs'
import { allUnder, pausedBy, readReverts } from './verify-merge-scope.mjs'
import { parseProofLine } from './verify-proof.mjs'
import { reviewPolicyFromBlock } from './verify-review-policy.mjs'
import { VERIFY_DESCRIPTIONS } from './verify-vocabulary.mjs'

/**
 * @typedef {import('./verify-merge-policy.mjs').MergeRule} MergeRule
 * @typedef {import('./verify-merge-scope.mjs').Revert} Revert
 * @typedef {{number: number, title: string, url: string, head: string, isMerged: boolean, at: string, files: string[]|null, status: string, committedAt: string, changesRequested: number}} Pull
 * @typedef {{name: string, rule: MergeRule, pulls: Pull[]}} Suggestion
 */

const PAGE = 50
const MAX_PAGES = 6
const MAX_FILES = 100
export const STREAK = 20
/** How many path groups are checked against the proofs, each one more read. */
const MAX_CHECKED = 3
const DEEPEST = 3
const WEEKS_OF_REVERTS = 26
const DOCS_DIRS = new Set(['docs', 'doc', 'documentation'])

const repoArgs = (repo) => {
  const [owner, name] = repo.split('/')
  return `repository(owner:${JSON.stringify(owner)},name:${JSON.stringify(name)})`
}

const graphql = (read, query) => {
  const r = read('gh', ['api', 'graphql', '-f', `query=${query}`], { json: true })
  if (!r.ok || !r.payload?.data?.repository) throw new Error(r.error ?? 'GitHub gave no answer')
  return r.payload.data.repository
}

/** The newest merged and closed pull requests into `base`, newest first. @returns {Pull[]} */
export function readPulls(read, repo, base) {
  /** @type {Pull[]} */
  const pulls = []
  let after = ''
  for (let page = 0; page < MAX_PAGES; page++) {
    const { pullRequests } = graphql(
      read,
      `query{${repoArgs(repo)}{pullRequests(baseRefName:${JSON.stringify(base)},states:[MERGED,CLOSED],first:${PAGE},orderBy:{field:CREATED_AT,direction:DESC}${after}){nodes{number title url state mergedAt closedAt headRefOid files(first:${MAX_FILES}){totalCount nodes{path}} reviews(states:CHANGES_REQUESTED){totalCount} commits(last:1){nodes{commit{committedDate status{context(name:"boss/verify"){description}}}}}} pageInfo{hasNextPage endCursor}}}}`,
    )
    for (const node of pullRequests.nodes) {
      const { totalCount = 0, nodes = [] } = node.files ?? {}
      pulls.push({
        number: node.number,
        title: node.title,
        url: node.url,
        head: String(node.headRefOid ?? '').toLowerCase(),
        isMerged: node.state === 'MERGED',
        at: node.mergedAt ?? node.closedAt,
        files: totalCount > 0 && totalCount <= MAX_FILES ? nodes.map(({ path }) => path) : null,
        status: node.commits?.nodes?.[0]?.commit?.status?.context?.description ?? '',
        committedAt: node.commits?.nodes?.[0]?.commit?.committedDate ?? '',
        changesRequested: node.reviews?.totalCount ?? 0,
      })
    }
    if (!pullRequests.pageInfo.hasNextPage) break
    after = `,after:${JSON.stringify(pullRequests.pageInfo.endCursor)}`
  }
  return pulls.sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
}

/** Those of `pulls` that verify proved at level high on the head that was merged. */
export function readHigh(read, repo, pulls) {
  if (pulls.length === 0) return new Set()
  const repository = graphql(
    read,
    `query{${repoArgs(repo)}{${pulls.map(({ number }) => `p${number}:pullRequest(number:${number}){comments(last:50){nodes{body}}}`).join(' ')}}}`,
  )
  return new Set(
    pulls
      .filter(({ number, head }) => {
        const proofs = (repository[`p${number}`]?.comments?.nodes ?? [])
          .map(({ body }) => parseProofLine(body))
          .filter((proof) => proof?.head === head)
        return proofs.at(-1)?.level === 'high'
      })
      .map(({ number }) => number),
  )
}

/** The directories that hold every file, deepest first, as globs. @param {readonly string[]} files */
function groupsOf(files) {
  const split = files.map((file) => file.split('/').slice(0, -1))
  const shared = []
  for (const [depth, dir] of split[0].slice(0, DEEPEST).entries()) {
    if (!split.every((dirs) => dirs[depth] === dir)) break
    shared.push(dir)
  }
  // `.github` and the like hold what decides about the others.
  if (shared.length === 0 || shared[0].startsWith('.')) return []
  return shared.map((_, depth) => `${shared.slice(0, depth + 1).join('/')}/**`).reverse()
}

/** @param {string} glob */
function nameOf(glob) {
  const dir = glob.slice(0, -'/**'.length)
  return DOCS_DIRS.has(dir) ? 'Docs changes' : `Changes in ${dir}`
}

/** A person merged it. Verify's own merges say nothing about what they would do. */
const byPerson = ({ status }) => status !== VERIFY_DESCRIPTIONS.verified
const parkedHigh = ({ status }) => {
  const codes = parseParkDescription(status)?.codes
  return codes?.length === 1 && codes[0] === 'human-merge'
}
const wasApproved = ({ status }) => status === VERIFY_DESCRIPTIONS.verifiedApproved

/**
 * The narrowest directory whose last `streak` pull requests a person all merged as they were, each
 * proved at level high, or null.
 * @param {readonly Pull[]} pulls newest first
 * @param {{rules: readonly MergeRule[], reverts: readonly Revert[], alwaysReview: readonly string[], dismissed: readonly string[], replies: ReadonlyMap<number, string>, streak?: number, readHigh: (pulls: Pull[]) => Set<number>}} facts
 * @returns {Suggestion|null}
 */
export function suggest(pulls, facts) {
  const { rules, reverts, alwaysReview, dismissed, replies, streak = STREAK } = facts
  if (rules.some((rule) => rule.level === 'high' && !rule.area && !rule.paths)) return null
  const reverted = new Set(reverts.map((revert) => revert.reverted))
  const protectedPaths = alwaysReview.map(globToRegExp)
  const isGood = (pull) =>
    pull.isMerged &&
    pull.changesRequested === 0 &&
    !(Date.parse(replies.get(pull.number) ?? '') < Date.parse(pull.committedAt)) &&
    !reverted.has(pull.number) &&
    (parkedHigh(pull) || wasApproved(pull)) &&
    !pull.files.some((file) => protectedPaths.some((pattern) => pattern.test(file)))
  /** @type {Map<string, Pull[]>} */
  const groups = new Map()
  for (const pull of pulls.filter((one) => one.files && byPerson(one)))
    for (const glob of groupsOf(pull.files)) groups.set(glob, [...(groups.get(glob) ?? []), pull])
  const isKnown = (glob) =>
    dismissed.includes(glob) ||
    rules.some((rule) => rule.paths && allUnder([glob.replace(/\*\*$/, 'x')], rule.paths))
  const candidates = [...groups]
    .map(([glob, all]) => ({ glob, last: all.slice(0, streak) }))
    .filter(({ glob, last }) => last.length === streak && last.every(isGood) && !isKnown(glob))
    .sort((a, b) => b.glob.split('/').length - a.glob.split('/').length)
  for (const { glob, last } of candidates.slice(0, MAX_CHECKED)) {
    const unsure = last.filter((pull) => !parkedHigh(pull))
    const high = unsure.length > 0 ? facts.readHigh(unsure) : new Set()
    if (unsure.every(({ number }) => high.has(number)))
      return {
        name: nameOf(glob),
        rule: { name: nameOf(glob), level: 'high', paths: [glob] },
        pulls: last,
      }
  }
  return null
}

const day = (at) => new Date(at).toISOString().slice(0, 10)

/** What `rule` did: the merges verify made by itself under its paths, and what paused it. A rule
 * without paths covers too much to tell its merges from another's. */
export function ruleReport(rule, pulls, reverts) {
  const { paths, since = null } = rule
  const pause = pausedBy(rule, reverts)
  const merged = paths
    ? pulls.filter(
        (pull) =>
          pull.isMerged &&
          !byPerson(pull) &&
          (!since || day(pull.at) >= since) &&
          pull.files &&
          allUnder(pull.files, paths),
      ).length
    : null
  return {
    rule,
    merged,
    paused: pause && { at: pause.at, reverted: pause.reverted },
  }
}

export function report(
  read,
  { repo, base, dismissed = [], replies = new Map(), streak, cwd = '.', run = undefined, now = Date.now },
) {
  const sha = readBaseTipSha(read, repo, base)
  if (!sha) throw new Error('the base branch could not be read')
  const { state, policy, block, why } = readBasePolicy(read, repo, sha)
  if (!policy) return { state, why }
  const rules = mergeRules(block?.merge) ?? []
  const alwaysReview = reviewPolicyFromBlock(block).alwaysReview.flatMap(({ globs }) => globs)
  const oldest = day(now() - WEEKS_OF_REVERTS * 7 * 86_400_000)
  const since = [oldest, ...rules.flatMap((rule) => rule.since ?? [])].sort()[0]
  const reverts = readReverts({ sha, since, cwd, run })
  if (!reverts) throw new Error('the history of the base branch could not be read')
  const pulls = readPulls(read, repo, base)
  const found = suggest(pulls, {
    rules,
    reverts,
    alwaysReview,
    dismissed,
    replies,
    streak,
    readHigh: (unsure) => readHigh(read, repo, unsure),
  })
  return {
    state: 'ok',
    rules: rules.map((rule) => ruleReport(rule, pulls, reverts)),
    alwaysReview,
    suggestion: found && {
      ...found,
      pulls: found.pulls.map(({ number, title, url, at }) => ({ number, title, url, at })),
    },
  }
}

/** The globs of `block`'s own always-review areas, changed to `globs`: each stays in the area that
 * names it, and a new one goes into the first. */
function withAlwaysReview(block, globs) {
  const areas = Object.entries(block.alwaysReview ?? {}).map(([name, own]) => [
    name,
    own.filter((glob) => globs.includes(glob)),
  ])
  const known = new Set(areas.flatMap(([, own]) => own))
  const fresh = globs.filter((glob) => !known.has(glob))
  if (fresh.length > 0) {
    if (areas.length === 0) areas.push(['Always ask', []])
    areas[0][1].push(...fresh)
  }
  const kept = Object.fromEntries(areas.filter(([, own]) => own.length > 0))
  const { alwaysReview: _, ...rest } = block
  return Object.keys(kept).length > 0 ? { ...rest, alwaysReview: kept } : rest
}

/** The text of a `.boss-skills.json` after one change to its rules. */
export function editConfig(text, change) {
  const config = text.trim() === '' ? {} : JSON.parse(text)
  const block = config.verifyDefaults ?? {}
  const auto = block.merge?.auto ?? []
  const target = change.remove ?? change.resume
  if (target && !auto.some((rule) => isDeepStrictEqual(rule, target)))
    throw new Error('the file has no such rule')
  const withRules = (rules) => ({ ...block, merge: { ...block.merge, auto: rules } })
  if (change.add) config.verifyDefaults = withRules([...auto, change.add])
  else if (change.remove)
    config.verifyDefaults = withRules(auto.filter((rule) => !isDeepStrictEqual(rule, target)))
  else if (change.resume)
    config.verifyDefaults = withRules(
      auto.map((rule) =>
        isDeepStrictEqual(rule, target) ? { ...rule, since: change.since } : rule,
      ),
    )
  else if (Array.isArray(change.alwaysReview))
    config.verifyDefaults = withAlwaysReview(block, change.alwaysReview)
  else throw new Error('the change names nothing to do')
  const indent = /^\{\r?\n([ \t]+)"/.exec(text)?.[1] ?? '  '
  const out = `${JSON.stringify(config, null, indent)}\n`
  verifyPolicyFromConfigText(out, 'the changed file')
  return out
}

function main(argv) {
  const { positionals, values } = parseArgs({
    args: argv,
    allowPositionals: true,
    options: {
      repo: { type: 'string' },
      base: { type: 'string' },
      dismissed: { type: 'string', multiple: true },
      replied: { type: 'string' },
      streak: { type: 'string' },
      file: { type: 'string' },
      change: { type: 'string' },
    },
  })
  if (positionals[0] === 'report' && values.repo && values.base) {
    const out = report(commandReader(), {
      repo: values.repo,
      base: values.base,
      dismissed: values.dismissed,
      replies: new Map(
        (values.replied ?? '')
          .split(',')
          .filter(Boolean)
          .map((reply) => {
            const [number, at] = reply.split('@')
            return [Number(number), at]
          }),
      ),
      streak: values.streak ? Number(values.streak) : undefined,
    })
    process.stdout.write(`${JSON.stringify(out)}\n`)
    return 0
  }
  if (positionals[0] === 'edit' && values.file && values.change) {
    let before = ''
    try {
      before = readFileSync(values.file, 'utf8')
    } catch (error) {
      if (error.code !== 'ENOENT') throw error
    }
    writeFileSync(values.file, editConfig(before, JSON.parse(values.change)))
    return 0
  }
  process.stderr.write(
    'Usage: verify-merge-rules.mjs report --repo o/r --base <branch> | edit --file <file> --change <json>\n',
  )
  return 2
}

if (isMainModule(import.meta.url)) {
  try {
    process.exitCode = main(process.argv.slice(2))
  } catch (error) {
    process.stderr.write(
      `verify-merge-rules: ${error instanceof Error ? error.message : String(error)}\n`,
    )
    process.exitCode = 1
  }
}
