import { memoryClaimHolders } from './verify-stale-claim.mjs'
import { parseEnvelope as recordingEnvelope } from './verify-ui-recording.mjs'
import { extensionEnvelopeFor } from './verify-extension-envelope.mjs'
import { resolutionComment } from './verify-resolution.mjs'
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { pathParkFacts } from './verify-path-parks.mjs'
import { reuseExtensionRecord } from './verify-extension-record.mjs'
import { spawnSync } from 'node:child_process'
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  statSync,
  symlinkSync,
  utimesSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import {
  cleanReviewBody,
  CLAIM_STALE_AFTER_MS,
  MERGE_RETRY_AFTER_MS,
  FOREIGN_BASE_EVENTS,
  HUMAN_REASONS,
  HUMAN_REVIEW_CATEGORIES,
  HUMAN_REVIEW_REASON_PREFIX,
  REPAIR_EXHAUSTED_AFTER,
  UsageError,
  VERIFY_DESCRIPTIONS,
  OPEN_PRS_QUERY,
  mapOpenPrs,
  tickFingerprint,
  EVIDENCE_UNKNOWN_REASONS,
  classifyReadCall,
  writeAwareReader,
  fingerprintSalt,
  classifyHeadCi,
  aggregateExtensions,
  approval,
  approve,
  approveMarker,
  asyncCommandReader,
  cachedReader,
  parseCandidateFlags,
  commandReader,
  readFailureDetail,
  candidates,
  carryMarker,
  extensionsConsulted,
  extensionRecord,
  extensionRecordMarker,
  parseExtensionRecord,
  claimState,
  classifyApproval,
  decideVerdict as rawDecideVerdict,
  judge as rawJudge,
  main,
  materializeTrustedTree,
  reapTrustedTrees,
  TRUSTED_TREE_PREFIX,
  trustedTreeParent,
  trustedTreePath,
  markMerged,
  merge,
  observeMerge,
  operatorDecision,
  operatorMarkers,
  needsHumanDescription,
  parseHumanReasonList,
  parseTicketLine,
  linkTicketsToPrs,
  parseParkDescription,
  classifyHeadStatus,
  PARK_LABEL_SEPARATOR,
  policySurfaceHits,
  post,
  parsePostOptions,
  resolveEffectiveVerdict,
  readOperatorMarkers,
  resolvePriorHead,
  rearm,
  rearmArgv,
  selectBaseOwnCheckRuns,
  sendBackMarker,
  verifyMarker,
  standingPark,
  parkStillRaised,
  extensionRunBeforePark,
  policyFingerprint,
  policyMarker,
  remoteSessionMarker,
} from './verify-gate.mjs'
import { approverMarker } from './verify-approver.mjs'
import * as verifyGate from './verify-gate.mjs'
import { isCannotAssess } from './verify-vocabulary.mjs'
import { encodeJudgeRecord, parseJudgeRecord } from './verify-judge.mjs'
import { VERIFY_RETRY_AFTER_MS, VERIFY_RETRY_ATTEMPTS } from './verify-wake.mjs'
import { judgeTier, storeScanAdmission } from './verify-admission.mjs'
import { tickWasQuiet } from './verify-settlement.mjs'
import { encodeBlockerTrailer, parseBlockerTrailer } from './verify-blockers.mjs'
import { resolveApprovalAnchor } from './verify-range.mjs'
import {
  DEFAULT_CONFIG,
  mergeConfig,
  validateConfig,
  withTrackerDefaults,
  verifyAdmissionPolicy,
} from '../skill-config.mjs'
import { DESCRIPTION_LIMIT, classifyRead } from '../commit-status.mjs'
import { discoverExtensions, validateVerifyContext } from '../skill-extensions.mjs'
import {
  AFTER_MERGE_MARKER,
  PARK_NOTE_MARKER,
  parkCategories,
  parkVerdict,
  parkNoteMarker,
} from './verify-park-note.mjs'

const HEAD = 'a'.repeat(40)
const OTHER = 'd'.repeat(40)
const BASE = 'b'.repeat(40)
const MERGED_SHA = 'c'.repeat(40)
const NOW = Date.parse('2026-10-06T12:00:00Z')
const iso = (msAgo) => new Date(NOW - msAgo).toISOString()
const REPO = 'o/r'
// Where the judge's injected trusted tree (the base snapshot) lives in offline tests.
const TRUSTED = '/trusted/base-tree'
const PR_URL = 'https://github.com/o/r/pull/7'

const BODY = [
  'Linear issue: https://linear.app/acme/issue/BOS-1/some-title',
  '',
  '## Review coverage',
  '',
  'full (3 lenses)',
  '',
].join('\n')

// boss-build's PARTIAL marker, the one explicit hold a PR body carries.
const PARTIAL_BODY = `${BODY}\n## Partial\n\ndo not merge — partial: 2/5 acceptance criteria\n`

// Unrelated policy tests start after a successful, empty model pass.
const decideVerdict = (facts) => rawDecideVerdict({ judgeAreas: [], ...facts })
async function judge(options, deps) {
  if (options.judgeAreas !== undefined) return rawJudge(options, deps)
  const read = (command, args, ...rest) => {
    if (args[1]?.endsWith('/collaborators/judge-fixture/permission'))
      return { ok: true, payload: { permission: 'write' } }
    const result = deps.read(command, args, ...rest)
    if (
      result.ok &&
      /\/issues\/\d+\/comments\?per_page=100$/.test(args[1] ?? '') &&
      Array.isArray(result.payload)
    ) {
      const records = [HEAD, OTHER].map((head) => ({
        id: 0,
        user: { login: 'judge-fixture' },
        author_association: 'MEMBER',
        created_at: iso(7_200_000),
        body: `<!-- boss-judge-record head=${head} areas=W10 -->`,
      }))
      return { ...result, payload: [...result.payload, records] }
    }
    return result
  }
  Object.assign(read, { writeAware: deps.read.writeAware })
  return rawJudge(options, { ...deps, read })
}

const green = [{ name: 'ci', status: 'COMPLETED', conclusion: 'SUCCESS' }]

// When the PR was opened; a ticket description last set at or before it is honoured.
const PR_OPENED = iso(3_600_000)
const BEFORE_PR = iso(7_200_000)
const AFTER_PR = iso(60_000)

function prView(overrides = {}) {
  return {
    additions: 10,
    deletions: 2,
    state: 'OPEN',
    number: 7,
    url: PR_URL,
    title: 'feat: a thing',
    body: BODY,
    isDraft: false,
    headRefOid: HEAD,
    baseRefName: 'main',
    mergeStateStatus: 'CLEAN',
    statusCheckRollup: green,
    reviewDecision: '',
    mergeCommit: null,
    createdAt: PR_OPENED,
    ...overrides,
  }
}

const receipt = () => ({ context: 'boss/build', state: 'success', updated_at: iso(60_000) })
const retryWait = (msAgo) => ({
  context: 'boss/verify',
  state: 'pending',
  description: 'waiting: extension-retry',
  updated_at: iso(msAgo),
})
// Two reruns already spent on the head: a malfunction now is its last attempt, so it parks.
const rerunsSpent = () => [receipt(), retryWait(30_000), retryWait(20_000)]
const parkStatusOf = (description) => ({
  context: 'boss/verify',
  state: 'success',
  description,
  updated_at: iso(40_000),
})

// The approval-anchor GraphQL payload: the PR's reviews plus its commit and force-push timeline.
const ANCHOR = 'e'.repeat(40)
const OLDER = 'f'.repeat(40)
const verifyCtx = (description, createdAt, state = 'SUCCESS') => ({ state, description, createdAt })
const commitNode = (oid, context = null) => ({
  commit: { oid, status: context ? { context } : null },
})
const forcePushNode = (oid, context = null) => ({
  beforeCommit: { oid, status: context ? { context } : null },
})
const reviewNode = (oid, state, submittedAt, authorAssociation = 'MEMBER') => ({
  state,
  submittedAt,
  authorAssociation,
  commit: { oid },
})
function anchorPayload({ reviews = [], timeline = [] } = {}) {
  return {
    data: {
      repository: {
        pullRequest: { reviews: { nodes: reviews }, timelineItems: { nodes: timeline } },
      },
    },
  }
}
// A head approved through `verified (approved)` at `sha`.
const approvedAt = (sha, msAgo = 3_600_000) =>
  anchorPayload({ timeline: [commitNode(sha, verifyCtx('verified (approved)', iso(msAgo)))] })

// The repository-permission read for one comment author: `undefined` is an admin, `null` a failed
// read, 'not-found' a 404 (no collaborator), anything else that permission.
function permissionRead(permission) {
  if (permission === null) return { ok: false, error: 'exit-1', exit: 1, output: '' }
  if (permission === 'not-found')
    return {
      ok: false,
      error: 'exit-1',
      exit: 1,
      payload: { message: 'Not Found', status: '404' },
      output: '',
    }
  const payload = { permission: permission ?? 'admin' }
  return { ok: true, payload, output: JSON.stringify(payload), exit: 0 }
}
// The changed-paths read: the PR's files list, rename sources included.
const isPrFilesRead = (c) =>
  c.command === 'gh' && c.args[0] === 'api' && /^repos\/o\/r\/pulls\/\d+\/files\b/.test(c.args[1])

function daemonEnvelope(view, statuses = []) {
  const latest = new Map()
  for (const s of statuses) if (!latest.has(s.context)) latest.set(s.context, s)
  return {
    head_sha: view.headRefOid,
    checks: [
      ...(view.statusCheckRollup ?? []).map((c) => ({
        name: c.name ?? c.context,
        status: c.status?.toLowerCase(),
        conclusion: c.conclusion?.toLowerCase(),
      })),
      ...[...latest.values()].map((s) => ({
        name: s.context,
        status: s.state === 'pending' ? 'in_progress' : 'completed',
        conclusion: s.state === 'success' ? 'success' : 'failure',
        description: s.description ?? '',
      })),
    ],
  }
}

// Most worlds model a repo whose merge rule lets a high head merge, as verify did before repos owned
// their merge policy; a world with no `merge` block parks every pass `human-merge`.
const AUTO_HIGH = Object.freeze({ auto: [{ level: 'high' }] })
const AUTO_HIGH_CONFIG = JSON.stringify({ verifyDefaults: { merge: AUTO_HIGH } })
const policyText = (verifyDefaults) =>
  JSON.stringify({ verifyDefaults: { merge: AUTO_HIGH, ...verifyDefaults } })

// A scripted world behind one fake reader. Every call is recorded; statuses posted through
// `gh api --method POST …/statuses/<sha>` are prepended to that SHA's list, so read-backs are real.
function world(opts = {}) {
  // `null` is a meaningful value here (an unreadable source), so only an ABSENT key takes the default.
  const pick = (key, fallback) => (key in opts ? opts[key] : fallback)
  const w = {
    pr: prView(opts.pr),
    prAfterMerge: opts.prAfterMerge ?? null,
    statuses: { [HEAD]: opts.statuses ?? [receipt()] },
    statusReadFails: opts.statusReadFails ?? false,
    base: pick('base', {
      runs: [
        {
          total_count: 1,
          check_runs: [{ name: 'ci', status: 'completed', conclusion: 'success' }],
        },
      ],
      statuses: [],
    }),
    diff: pick('diff', ['src/a.go']),
    // The approval-anchor GraphQL read: a readable payload with no approvals by default, `null`
    // for a failed read.
    graphql: pick('graphql', anchorPayload()),
    priorHead: pick('priorHead', priorPayload([])),
    headRuns: pick('headRuns', [
      {
        workflow_runs: [{ name: 'CI', status: 'completed', conclusion: 'success', head_sha: HEAD }],
      },
    ]),
    // Compare reads `<BASE>...<sha>`: `{[sha]: files[] | payload | null}`; a missing key fails.
    compare: opts.compare ?? {},
    // The config file at the base tip: one whose merge rule lets a high head merge by default,
    // absent (a 404) with `baseConfigAbsent` or an explicit `undefined`, `null` for a failed read, a
    // string for its raw contents.
    baseConfig: opts.baseConfigAbsent ? undefined : pick('baseConfig', AUTO_HIGH_CONFIG),
    // A raw read result for the base config, overriding `baseConfig` when set.
    baseConfigRead: opts.baseConfigRead,
    // `null` is an unreadable session list.
    sessions: pick('sessions', [{ id: 'sess-1', pr_url: PR_URL }]),
    show: pick('show', { repo_can_auto_repair: true, last_repair: null }),
    merge: opts.merge ?? { ok: true },
    race: opts.race ?? null,
    // The PR's issue comments; comments POSTed through `…/issues/<n>/comments` are appended (as
    // `poster`, the repo owner by default, stamped after every seeded one), so operator-marker
    // read-backs are real.
    comments: opts.comments ?? [],
    poster: opts.poster ?? { login: 'operator', association: 'OWNER' },
    commentsReadFails: opts.commentsReadFails ?? false,
    // Every comment POST and PATCH is refused, as GitHub refuses one over its size limit.
    commentWritesFail: opts.commentWritesFail ?? false,
    commentPosts: 0,
    // Each comment author's repository permission: 'admin' by default, `null` for a failed read,
    // 'not-found' for an account that is no collaborator (a 404).
    permissions: opts.permissions ?? {},
    user: pick('user', 'operator'),
    // The repo owner a park asks for review by default: an organization (no default reviewer)
    // unless set, `null` for a failed read. `reviewWritesFail` refuses review and assignee POSTs.
    owner: pick('owner', { login: 'o', type: 'Organization' }),
    reviewWritesFail: opts.reviewWritesFail ?? false,
    calls: [],
  }
  w.read = (command, args, { json, env } = {}) => {
    w.calls.push({ command, args: [...args], ...(env ? { env } : {}) })
    const ok = (payload) => ({ ok: true, payload, output: JSON.stringify(payload), exit: 0 })
    const fail = (error = 'exit-1') => ({ ok: false, error, exit: 1, output: '' })
    if (command === 'gh' && args[0] === 'pr' && args[1] === 'view') {
      if (w.pr === null) return fail()
      const merged = w.calls.some((c) => c.command === 'boss' && c.args[0] === 'merge')
      const view = merged && w.prAfterMerge ? w.prAfterMerge : w.pr
      // Like gh, answer only the `--json` fields asked for.
      const at = args.indexOf('--json')
      if (at < 0) return ok(view)
      const fields = args[at + 1].split(',').filter((field) => field in view)
      return ok(Object.fromEntries(fields.map((field) => [field, view[field]])))
    }
    if (command === 'gh' && args[0] === 'pr' && args[1] === 'ready') return ok({})
    if (command === 'gh' && args[0] === 'repo') return ok({ nameWithOwner: REPO })
    if (command === 'gh' && args[0] === 'api') {
      if (args[1] === 'graphql') {
        const payload = args.some((a) => a.includes('timelineItems(last: 30'))
          ? w.priorHead
          : w.graphql
        return payload === null ? fail() : ok(payload)
      }
      // The account approve runs as: 'operator' (an admin by default), `null` for a failed read.
      if (args[1] === 'user') return w.user === null ? fail() : ok({ login: w.user })
      // The PR's files, as `--paginate --slurp` returns them: one array per page of 100. A `diff`
      // entry is a path, or `{filename, previous_filename}` for a rename.
      if (isPrFilesRead({ command, args })) {
        if (w.diff === null) return fail()
        const files = w.diff.map((d) => (typeof d === 'string' ? { filename: d } : d))
        const pages = []
        // gate-region-ok: chunks the fake files list into API pages; not a text section window.
        for (let i = 0; i < files.length; i += 100) pages.push(files.slice(i, i + 100))
        return ok(pages.length > 0 ? pages : [[]])
      }
      const compareMatch = String(args[1]).match(
        /^repos\/o\/r\/compare\/([0-9a-f]{40})\.\.\.([0-9a-f]{40})$/,
      )
      if (compareMatch) {
        const key = `${compareMatch[1]}...${compareMatch[2]}`
        const served = key in w.compare ? w.compare[key] : w.compare[compareMatch[2]]
        if (served === undefined || served === null) return fail()
        return ok(Array.isArray(served) ? { files: served } : served)
      }
      if (args[1] === '--method' && args[2] === 'POST') {
        const path = args[3]
        const fields = Object.fromEntries(
          args
            .slice(4)
            .filter((_, i) => i % 2 === 1)
            .map((kv) => kv.match(/^([^=]*)=(.*)$/s).slice(1)),
        )
        const statusMatch = path.match(/\/statuses\/([0-9a-f]{40})$/)
        if (statusMatch) {
          const list = (w.statuses[statusMatch[1]] ??= [])
          list.unshift({
            context: fields.context,
            state: fields.state,
            description: fields.description ?? '',
            target_url: fields.target_url ?? '',
            updated_at: iso(0),
          })
          if (w.race)
            list.unshift({
              context: 'boss/verify',
              state: 'pending',
              description: `${VERIFY_DESCRIPTIONS.verifying} ${w.race}`,
              updated_at: new Date(NOW + 1000).toISOString(),
            })
          return ok({})
        }
        if (/\/pulls\/\d+\/requested_reviewers$|\/issues\/\d+\/assignees$/.test(path))
          return w.reviewWritesFail ? fail() : ok({})
        if (/\/issues\/\d+\/comments$/.test(path)) {
          if (w.commentWritesFail) return fail()
          const id = 99 + w.commentPosts++
          const comment = {
            id,
            body: fields.body ?? '',
            author_association: w.poster.association,
            user: { login: w.poster.login },
            created_at: new Date(NOW + w.commentPosts * 1000).toISOString(),
            html_url: `${PR_URL}#issuecomment-${id}`,
          }
          w.comments.push(comment)
          return ok({ html_url: comment.html_url })
        }
        return fail()
      }
      if (args[1] === '--method' && args[2] === 'PATCH') {
        const id = Number(String(args[3]).match(/\/issues\/comments\/(\d+)$/)?.[1])
        const comment = w.comments.find((c) => c.id === id)
        if (!comment || w.commentWritesFail) return fail()
        comment.body = String(args[5]).replace(/^body=/s, '')
        return ok({ html_url: comment.html_url })
      }
      const path = args[1]
      if (path === 'repos/o/r') return w.owner === null ? fail() : ok({ owner: w.owner })
      if (path === `repos/o/r/contents/.boss-skills.json?ref=${BASE}`) {
        if (w.baseConfigRead !== undefined) return w.baseConfigRead
        if (w.baseConfig === undefined)
          return {
            ok: false,
            error: 'exit-1',
            exit: 1,
            payload: { message: 'Not Found', status: '404' },
            output: '',
          }
        if (w.baseConfig === null) return fail()
        return ok({
          type: 'file',
          encoding: 'base64',
          content: Buffer.from(w.baseConfig).toString('base64'),
        })
      }
      if (/^repos\/o\/r\/issues\/\d+\/comments\?per_page=100$/.test(path)) {
        if (w.commentsReadFails) return fail()
        return ok([w.comments])
      }
      const permission = path.match(/^repos\/o\/r\/collaborators\/([^/]+)\/permission$/)
      if (permission) return permissionRead(w.permissions[decodeURIComponent(permission[1])])
      const statusList = path.match(/commits\/([0-9a-f]{40})\/statuses/)
      if (statusList) {
        if (w.statusReadFails) return fail()
        return { ok: true, output: JSON.stringify([w.statuses[statusList[1]] ?? []]), exit: 0 }
      }
      if (path === 'repos/o/r/commits/main') {
        if (w.base === null) return fail()
        return ok({ sha: BASE })
      }
      if (/actions\/runs\?head_sha=/.test(path) && !path.includes(BASE))
        return w.headRuns === null ? fail() : ok(w.headRuns)
      if (path.includes(`actions/runs?head_sha=${BASE}`)) {
        if (w.base.workflowRunsFail) return fail()
        return ok(w.base.workflowRuns ?? [{ total_count: 0, workflow_runs: [] }])
      }
      if (path.includes(`commits/${BASE}/check-runs`)) return ok(w.base.runs)
      if (path.includes(`commits/${BASE}/status`)) return ok({ statuses: w.base.statuses })
      return fail()
    }
    if (command === 'boss' && args[0] === 'pr' && args[1] === 'state') {
      if (opts.prStateRead !== undefined) return opts.prStateRead
      if (w.pr === null || w.statusReadFails)
        return { ...fail(), output: '{"error":{"code":"UNKNOWN"}}' }
      return ok(daemonEnvelope(w.pr, w.statuses[w.pr.headRefOid]))
    }
    if (command === 'boss' && args[0] === 'ls') return ok({ sessions: w.sessions })
    if (command === 'boss' && args[0] === 'show') {
      if (w.show === null) return fail()
      return ok({ session: w.show })
    }
    if (command === 'boss' && args[0] === 'merge')
      return w.merge.ok ? ok({ merged: true }) : { ...fail(w.merge.error), payload: {} }
    if (command === 'boss' && args[0] === 'callback') return ok({ id: 'cb-1' })
    if (command === 'boss' && args[0] === 'notes') return ok({ id: 'note-1' })
    return fail('unexpected')
  }
  w.mutating = () =>
    w.calls.filter(
      ({ command, args }) =>
        (command === 'gh' && args[0] === 'api' && args[1] === '--method') ||
        (command === 'gh' && args[0] === 'pr' && ['comment', 'merge'].includes(args[1])) ||
        (command === 'boss' && ['merge', 'callback', 'notes'].includes(args[0])),
    )
  w.statusPosts = () =>
    w
      .mutating()
      .filter((c) => c.command === 'gh' && /\/statuses\//.test(c.args[3]))
      .map((c) => {
        const get = (k) => c.args.find((a) => a.startsWith(`${k}=`))?.slice(k.length + 1)
        return { state: get('state'), description: get('description'), target: get('target_url') }
      })
  w.notes = () => w.calls.filter((c) => c.command === 'boss' && c.args[0] === 'notes')
  // The review requests and assignments a park asked for, as `[path, ...fields]`.
  w.reviewAsks = () =>
    w
      .mutating()
      .filter((c) => /\/requested_reviewers$|\/assignees$/.test(c.args[3]))
      .map((c) => [c.args[3], ...c.args.slice(4).filter((_, i) => i % 2 === 1)])
  w.graphqlReads = () =>
    w.calls.filter(
      (c) =>
        c.args[0] === 'api' &&
        c.args[1] === 'graphql' &&
        c.args.some((a) => a.includes('reviews(last: 100)')),
    )
  w.compareReads = () =>
    w.calls.filter((c) => c.args[0] === 'api' && String(c.args[1]).includes('/compare/'))
  return w
}

// `tickets` gives the adapter a selectPlanned that answers every query with them (`null` throws).
function fakeAdapter({
  labels = ['needs-human'],
  outcome = 'ok',
  missingKey = false,
  tickets = undefined,
  reason = undefined,
  permanent = undefined,
} = {}) {
  const calls = []
  const queries = []
  return {
    calls,
    queries,
    ...(tickets === undefined
      ? {}
      : {
          selectPlanned: async (query) => {
            queries.push(query)
            if (tickets === null) throw new Error('linear unreachable')
            return tickets
          },
        }),
    writeCalls: () =>
      calls.filter((w) =>
        ['addLabels', 'removeLabels', 'comment', 'stateName'].some((k) => k in w),
      ),
    applyIssueWrites: async (writes) => {
      calls.push(writes)
      if (missingKey)
        throw Object.assign(new Error('LINEAR_API_KEY is not set'), {
          code: 'TRACKER_CREDENTIALS_MISSING',
        })
      const isWrite = ['addLabels', 'removeLabels', 'comment', 'stateName'].some((k) => k in writes)
      return {
        ok: !isWrite || outcome === 'ok',
        outcome: isWrite ? outcome : 'ok',
        applied: [],
        issue: { id: 'uuid', identifier: 'BOS-1', labels },
        ...(isWrite && reason !== undefined ? { reason } : {}),
        ...(isWrite && permanent !== undefined ? { permanent } : {}),
      }
    },
  }
}

function memoryRetryStore() {
  const records = new Map()
  return {
    read: (key) => records.get(key),
    write: (key, value) => {
      records.set(key, value)
      return true
    },
  }
}

function deps(w, extra = {}) {
  return {
    read: w.read,
    retryStore: memoryRetryStore(),
    claimHolders: memoryClaimHolders(),
    now: () => NOW,
    randomToken: () => 'feedf00d',
    discover: () => ({ extensions: [], skipped: [] }),
    trustedTree: () => ({ ok: true, root: TRUSTED }),
    // Synthetic SHAs have no local trees; real-git facts are covered by verify-tree-facts.test.mjs.
    treeAreaFacts: pathParkFacts,
    loadConfig: () => ({}),
    adapter: fakeAdapter(),
    exists: () => false,
    ...extra,
  }
}

const tmp = () => mkdtempSync(join(tmpdir(), 'verify-gate-'))
// The first comment a world posts: a park's note, which its status targets.
const NOTE_URL = `${PR_URL}#issuecomment-99`
function jsonFile(dir, name, value) {
  const path = join(dir, name)
  writeFileSync(path, JSON.stringify(value))
  return path
}

// ---------------------------------------------------------------------------
// Pure helpers.

test('VERIFY_DESCRIPTIONS is frozen and carries the BOS-1382 prefixes', () => {
  assert.ok(Object.isFrozen(VERIFY_DESCRIPTIONS))
  assert.equal(VERIFY_DESCRIPTIONS.verifying, 'verifying…')
  assert.equal(VERIFY_DESCRIPTIONS.waiting, 'waiting:')
  assert.equal(VERIFY_DESCRIPTIONS.needsHuman, 'needs human:')
  assert.equal(VERIFY_DESCRIPTIONS.verified, 'verified')
  assert.equal(VERIFY_DESCRIPTIONS.verifiedApproved, 'verified (approved)')
  assert.equal(VERIFY_DESCRIPTIONS.defect, 'defect:')
  assert.equal(REPAIR_EXHAUSTED_AFTER, 5)
  assert.deepEqual(HUMAN_REASONS, [
    'no-receipt',
    'repair-exhausted',
    'always-human-path',
    'partial-build',
    'partial-decision',
    'extension-failed',
    'cannot-assess',
    'no-session',
    'worktree-diverged',
    'worktree-unsynced',
    'approval-required',
    'human-merge',
    'verify-post-failed',
    'ci-absent',
    'trial-policy',
    'human-review:database',
    'human-review:security',
    'human-review:ui',
    'human-review:policy',
    'human-review:judge',
    'human-review:api-contract',
    'human-review:infra',
    'human-review:asks',
    'human-review:size',
    'human-review:unproven',
  ])
  assert.equal(HUMAN_REVIEW_REASON_PREFIX, 'human-review:')
  assert.deepEqual(HUMAN_REVIEW_CATEGORIES, ['database', 'security', 'ui'])
})

test('parseTicketLine reads only the first non-blank line', () => {
  assert.deepEqual(parseTicketLine(BODY), {
    url: 'https://linear.app/acme/issue/BOS-1/some-title',
    id: 'BOS-1',
  })
  assert.deepEqual(parseTicketLine('\n\nLinear issue: https://linear.app/a/issue/ab-12'), {
    url: 'https://linear.app/a/issue/ab-12',
    id: 'AB-12',
  })
  assert.equal(parseTicketLine('Summary\nLinear issue: https://linear.app/a/issue/A-1'), null)
  assert.equal(parseTicketLine('Linear issue: none'), null)
  assert.equal(parseTicketLine(undefined), null)
})

test('claimState tells mine, a fresh foreign claim, a stale one, waiting and terminal apart', () => {
  const claim = (token, msAgo) => ({
    state: 'pending',
    description: `verifying… ${token}`,
    updatedAt: iso(msAgo),
  })
  assert.equal(claimState(null).kind, 'none')
  assert.equal(claimState(claim('t1', 1000), { token: 't1', now: NOW }).kind, 'mine')
  assert.equal(claimState(claim('t2', 1000), { token: 't1', now: NOW }).kind, 'foreign')
  assert.equal(
    claimState(claim('t2', CLAIM_STALE_AFTER_MS + 1), { token: 't1', now: NOW }).kind,
    'stale',
  )
  assert.equal(claimState({ ...claim('t2', 0), updatedAt: 'garbage' }, { now: NOW }).kind, 'stale')
  assert.equal(claimState({ state: 'pending', description: 'waiting: ci' }).kind, 'waiting')
  assert.equal(claimState({ state: 'success', description: 'verified' }).kind, 'terminal')
})

// ---------------------------------------------------------------------------
// judge.

const mergeUnadmittedBase = (baseConfig) => {
  const parsed = baseConfig ? JSON.parse(baseConfig) : {}
  return JSON.stringify({
    ...parsed,
    verifyDefaults: {
      merge: { auto: [{ level: 'high' }] },
      ...(parsed.verifyDefaults ?? {}),
      admission: {
        human: { admit: false, merge: 'auto' },
        ...(parsed.verifyDefaults?.admission ?? {}),
      },
    },
  })
}
const humanWorld = (opts = {}) =>
  world({
    ...opts,
    baseConfig: mergeUnadmittedBase(opts.baseConfig),
    pr: {
      ...opts.pr,
      body: (opts.pr?.body ?? BODY).split('\n').slice(1).join('\n'),
      headRefName: 'feature',
      labels: opts.pr?.labels ?? [{ name: 'boss-merge-on-pass' }],
    },
  })

test('judge passes a green, receipted, clean head and writes nothing', async () => {
  const w = world()
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'pass')
  assert.equal(r.reason, 'verified')
  assert.equal(r.headSha, HEAD)
  assert.equal(r.baseSha, BASE)
  assert.deepEqual(r.ticket, { url: 'https://linear.app/acme/issue/BOS-1/some-title', id: 'BOS-1' })
  assert.equal(w.mutating().length, 0)
  assert.equal(w.calls.filter(isPrFilesRead).length, 1, 'confidence always reads changed files')
})

test('judge excludes boss/* contexts from the head CI judgment', async () => {
  const w = world({
    pr: {
      statusCheckRollup: [
        ...green,
        { context: 'boss/build', state: 'FAILURE' },
        { context: 'boss/verify', state: 'PENDING' },
      ],
    },
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'pass')
  assert.deepEqual(r.facts.ci.excluded, ['boss/build', 'boss/verify'])
})

test('judge does not wait when verify own pending status makes the PR UNSTABLE @sessions.AC224103', async () => {
  for (const description of ['verifying… feedf00d', 'waiting: merge-state-unknown']) {
    const w = world({
      pr: {
        mergeStateStatus: 'UNSTABLE',
        statusCheckRollup: [...green, { context: 'boss/verify', state: 'PENDING' }],
      },
      statuses: [
        { context: 'boss/verify', state: 'pending', description, updated_at: iso(1000) },
        receipt(),
      ],
    })
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.notEqual(r.verdict, 'wait', description)
    assert.equal(r.verdict, 'pass', description)
  }
})

test('judge waits, never defects, on unsettled or red head CI, a draft and a closed PR', async () => {
  for (const [pr, reason] of [
    [{ statusCheckRollup: [{ name: 'ci', status: 'IN_PROGRESS' }] }, 'ci-not-settled'],
    [
      { statusCheckRollup: [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }] },
      'ci-not-green-on-head',
    ],
    [{ isDraft: true }, 'pr-draft'],
    [{ state: 'CLOSED' }, 'pr-not-open'],
    [{ mergeStateStatus: 'DIRTY' }, 'merge-state-dirty'],
    [{ mergeStateStatus: 'UNKNOWN' }, 'merge-state-unknown'],
  ]) {
    const w = world({ pr })
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    const blocking = ['ci-not-green-on-head', 'merge-state-dirty'].includes(reason)
    assert.equal(r.verdict, blocking ? 'blocked' : 'wait', reason)
    assert.equal(r.reason, blocking ? 'blockers' : reason)
    assert.equal(w.mutating().length, 0)
  }
})

test('judge base-red guard: red waits, unreadable waits with a note, pending and green proceed', async () => {
  const redBase = {
    runs: [{ check_runs: [{ name: 'ci', status: 'completed', conclusion: 'failure' }] }],
    statuses: [{ context: 'boss/build', state: 'success' }],
  }
  // A PR merges on its own merits by default: a red base holds it only when the base's policy
  // opts in with requireGreenBase.
  assert.equal(
    (await judge({ pr: 7, repo: REPO }, deps(world({ base: redBase })))).verdict,
    'pass',
    'a red base does not hold a green, judged PR by default',
  )
  const red = world({
    base: redBase,
    baseConfig: JSON.stringify({ verifyDefaults: { requireGreenBase: true } }),
  })
  const r1 = await judge({ pr: 7, repo: REPO }, deps(red))
  assert.equal(r1.verdict, 'wait')
  assert.equal(r1.reason, 'base-ci-red')

  const unreadable = world({ base: null })
  const r2 = await judge({ pr: 7, repo: REPO }, deps(unreadable))
  assert.equal(r2.reason, 'base-ci-unknown')
  assert.deepEqual(
    r2.notes.map((n) => n.trigger),
    ['evidence-unknown'],
  )

  const pending = world({
    base: { runs: [{ check_runs: [{ name: 'ci', status: 'in_progress' }] }], statuses: [] },
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(pending))).verdict, 'pass')

  const bossOnlyRed = world({
    base: {
      runs: [{ check_runs: [{ name: 'ci', status: 'completed', conclusion: 'success' }] }],
      statuses: [{ context: 'boss/verify', state: 'failure' }],
    },
  })
  assert.equal(
    (await judge({ pr: 7, repo: REPO }, deps(bossOnlyRed))).verdict,
    'pass',
    'a red boss/* status on the base is not base CI',
  )
})

// Base-own CI fixtures: a workflow run per suite and an Actions check run attached to it.
const wfRun = (suite, event, name = `wf-${suite}`, headSha = BASE) => ({
  id: suite * 10,
  check_suite_id: suite,
  event,
  name,
  head_sha: headSha,
})
const actionsCheck = (suite, name, conclusion, extra = {}) => ({
  id: suite * 100,
  name,
  app: { slug: 'github-actions' },
  check_suite: { id: suite },
  status: conclusion === null ? 'in_progress' : 'completed',
  conclusion,
  ...extra,
})
// The base guard only runs for a repo that opts in, so these worlds carry a base policy that does.
const REQUIRE_GREEN_BASE = JSON.stringify({
  verifyDefaults: { requireGreenBase: true, merge: AUTO_HIGH },
})

const baseWorld = (workflowRuns, checkRuns, extra = {}) =>
  world({
    base: {
      runs: [{ total_count: checkRuns.length, check_runs: checkRuns }],
      statuses: [],
      workflowRuns: [{ total_count: workflowRuns.length, workflow_runs: workflowRuns }],
      ...extra,
    },
    baseConfig: REQUIRE_GREEN_BASE,
  })

test('selectBaseOwnCheckRuns drops PR-event suites, keeps base-own and non-Actions runs', () => {
  const r = selectBaseOwnCheckRuns({
    sha: BASE,
    workflowRuns: [
      { total_count: 3, workflow_runs: [wfRun(1, 'push'), wfRun(2, 'pull_request')] },
      { total_count: 3, workflow_runs: [wfRun(3, 'merge_group')] },
    ],
    checkRuns: [
      {
        total_count: 4,
        check_runs: [
          actionsCheck(1, 'scripts', 'success'),
          actionsCheck(2, 'web-e2e', 'failure'),
          actionsCheck(3, 'queue', 'failure'),
          { id: 9, name: 'gitguardian', app: { slug: 'gitguardian' }, status: 'completed' },
        ],
      },
    ],
  })
  assert.equal(r.ok, true)
  assert.equal(r.foreign, 2)
  assert.deepEqual(r.checkRuns.map((c) => c.name).sort(), ['gitguardian', 'scripts'])
  assert.ok(Object.isFrozen(FOREIGN_BASE_EVENTS))
})

test('selectBaseOwnCheckRuns names unreadable, truncated and unattributed inputs', () => {
  const page = (runs) => [{ total_count: runs.length, workflow_runs: runs }]
  const checks = (list) => [{ total_count: list.length, check_runs: list }]
  for (const [input, reason] of [
    [{ workflowRuns: null, checkRuns: checks([]) }, 'base-runs-unreadable'],
    [{ workflowRuns: [{ workflow_runs: 'x' }], checkRuns: checks([]) }, 'base-runs-unreadable'],
    [
      {
        workflowRuns: [{ total_count: 2, workflow_runs: [wfRun(1, 'push')] }],
        checkRuns: checks([]),
      },
      'base-runs-truncated',
    ],
    [{ workflowRuns: page([]), checkRuns: null }, 'base-check-runs-unreadable'],
    [
      { workflowRuns: page([]), checkRuns: [{ total_count: 5, check_runs: [] }] },
      'base-check-runs-truncated',
    ],
    [
      {
        workflowRuns: page([wfRun(1, 'push')]),
        checkRuns: checks([actionsCheck(7, 'ci', 'success')]),
      },
      'base-suite-unattributed',
    ],
    [
      {
        workflowRuns: page([wfRun(1, 'push', 'wf', 'c'.repeat(40))]),
        checkRuns: checks([actionsCheck(1, 'ci', 'success')]),
      },
      'base-suite-unattributed',
    ],
    [
      {
        workflowRuns: page([]),
        checkRuns: checks([{ ...actionsCheck(1, 'ci', 'success'), check_suite: undefined }]),
      },
      'base-suite-unattributed',
    ],
  ]) {
    const r = selectBaseOwnCheckRuns({ sha: BASE, ...input })
    assert.deepEqual(r, { ok: false, reason }, reason)
  }
})

test('selectBaseOwnCheckRuns keeps same-named workflows with distinct ids apart', () => {
  const run = (suite, workflowId) => ({ ...wfRun(suite, 'push', 'CI'), workflow_id: workflowId })
  const r = selectBaseOwnCheckRuns({
    sha: BASE,
    workflowRuns: [{ total_count: 2, workflow_runs: [run(1, 11), run(2, 22)] }],
    checkRuns: [
      {
        total_count: 2,
        check_runs: [
          actionsCheck(1, 'test', 'failure', { completed_at: '2026-01-01T00:00:00Z' }),
          actionsCheck(2, 'test', 'success', { completed_at: '2026-01-02T00:00:00Z' }),
        ],
      },
    ],
  })
  assert.equal(r.ok, true)
  assert.deepEqual(
    r.checkRuns.map((c) => c.conclusion).sort(),
    ['failure', 'success'],
    'a newer pass in one workflow must not hide a failure in another workflow of the same name',
  )
})

test('selectBaseOwnCheckRuns lets the newest completed run decide duplicates in one workflow', () => {
  const pick = (checkRuns) =>
    selectBaseOwnCheckRuns({
      sha: BASE,
      workflowRuns: [
        { workflow_runs: [wfRun(1, 'schedule', 'nightly'), wfRun(2, 'schedule', 'nightly')] },
      ],
      checkRuns: [{ check_runs: checkRuns }],
    }).checkRuns
  const older = { completed_at: '2026-10-12T00:00:00Z', started_at: '2026-10-11T23:50:00Z' }
  const newer = { completed_at: '2026-10-12T01:00:00Z', started_at: '2026-10-12T00:50:00Z' }
  const decided = pick([
    actionsCheck(1, 'job', 'failure', older),
    actionsCheck(2, 'job', 'success', newer),
  ])
  assert.deepEqual(
    decided.map((c) => c.conclusion),
    ['success'],
  )
  const pending = pick([
    actionsCheck(1, 'job', null, { started_at: older.started_at }),
    actionsCheck(2, 'job', null, { started_at: newer.started_at }),
  ])
  assert.equal(pending.length, 1)
  assert.equal(pending[0].check_suite.id, 2, 'no completed run keeps the newest')
  const separate = selectBaseOwnCheckRuns({
    sha: BASE,
    workflowRuns: [{ workflow_runs: [wfRun(1, 'push', 'a'), wfRun(2, 'push', 'b')] }],
    checkRuns: [
      { check_runs: [actionsCheck(1, 'test', 'success'), actionsCheck(2, 'test', 'failure')] },
    ],
  }).checkRuns
  assert.equal(separate.length, 2, 'same-named checks in different workflows stay separate')
})

test('judge base-own CI: a failing release-PR run on the base tip does not block the merge', async () => {
  const w = baseWorld(
    [wfRun(1, 'push', 'scripts'), wfRun(2, 'pull_request', 'web (test)')],
    [actionsCheck(1, 'scripts', 'success'), actionsCheck(2, 'web-e2e', 'failure')],
  )
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.notEqual(r.reason, 'base-ci-red')
  assert.equal(r.verdict, 'pass')
  assert.equal(r.facts.base.state, 'ok')
  assert.ok(r.facts.base.foreign >= 1)

  const prOnly = baseWorld(
    [wfRun(2, 'pull_request', 'web (test)'), wfRun(3, 'pull_request', 'web (test)')],
    [actionsCheck(2, 'web-e2e', 'failure'), actionsCheck(3, 'web-e2e', 'success')],
  )
  const r2 = await judge({ pr: 7, repo: REPO }, deps(prOnly))
  assert.equal(r2.verdict, 'pass', 'no base-own gate ran')
  assert.equal(r2.facts.base.foreign, 2)
})

test('judge base-own CI: a failing push, schedule or non-Actions run still waits base-ci-red', async () => {
  for (const event of ['push', 'schedule']) {
    const w = baseWorld(
      [wfRun(1, event), wfRun(2, 'pull_request')],
      [actionsCheck(1, 'ci', 'failure'), actionsCheck(2, 'other', 'success')],
    )
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.equal(r.reason, 'base-ci-red', event)
    assert.equal(r.facts.base.state, 'red')
  }
  const thirdParty = baseWorld(
    [],
    [
      {
        id: 5,
        name: 'gitguardian',
        app: { slug: 'gitguardian' },
        status: 'completed',
        conclusion: 'failure',
      },
    ],
  )
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(thirdParty))).reason, 'base-ci-red')
})

test('judge base-own CI: the newest completed run of one workflow decides', async () => {
  const at = (h) => ({
    completed_at: `2026-10-12T0${h}:00:00Z`,
    started_at: `2026-10-12T0${h}:00:00Z`,
  })
  const runs = [wfRun(1, 'schedule', 'nightly'), wfRun(2, 'schedule', 'nightly')]
  const reasonFor = async (checks) =>
    (await judge({ pr: 7, repo: REPO }, deps(baseWorld(runs, checks)))).reason
  assert.equal(
    await reasonFor([
      actionsCheck(1, 'job', 'failure', at(1)),
      actionsCheck(2, 'job', 'success', at(2)),
    ]),
    'verified',
  )
  assert.equal(
    await reasonFor([
      actionsCheck(1, 'job', 'success', at(1)),
      actionsCheck(2, 'job', 'failure', at(2)),
    ]),
    'base-ci-red',
  )
  assert.equal(
    await reasonFor([
      actionsCheck(1, 'job', 'failure', at(1)),
      actionsCheck(2, 'job', null, { started_at: at(2).started_at }),
    ]),
    'base-ci-red',
    'an in-progress run does not outvote the newest completed failure',
  )
})

test('judge base-own CI: an unattributable, unreadable or truncated read waits base-ci-unknown', async () => {
  const cases = [
    [baseWorld([wfRun(1, 'push')], [actionsCheck(9, 'ci', 'success')]), 'base-suite-unattributed'],
    [baseWorld([], [], { workflowRunsFail: true }), 'base-runs-unreadable'],
    [
      world({
        base: {
          runs: [{ total_count: 0, check_runs: [] }],
          statuses: [],
          workflowRuns: [{ total_count: 150, workflow_runs: [wfRun(1, 'push')] }],
        },
        baseConfig: REQUIRE_GREEN_BASE,
      }),
      'base-runs-truncated',
    ],
  ]
  for (const [w, check] of cases) {
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.equal(r.verdict, 'wait', check)
    assert.equal(r.reason, 'base-ci-unknown', check)
    assert.equal(r.facts.base.check, check)
    assert.deepEqual(
      r.notes.map((n) => n.trigger),
      ['evidence-unknown'],
      check,
    )
  }
})

test('judge routes a missing receipt to a human and an unreadable one to a wait', async () => {
  const none = humanWorld({ statuses: [] })
  const r1 = await judge({ pr: 7, repo: REPO }, deps(none))
  assert.equal(r1.verdict, 'human')
  assert.equal(r1.reason, 'no-receipt')
  const failed = humanWorld({ statuses: [{ ...receipt(), state: 'failure' }] })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(failed))).reason, 'no-receipt')
  const unknown = humanWorld({ statusReadFails: true })
  const r3 = await judge({ pr: 7, repo: REPO }, deps(unknown))
  assert.equal(r3.verdict, 'wait')
  assert.equal(r3.reason, 'receipt-unknown')
})

test("judge parks boss-build's PARTIAL marker, in the body or the title, as partial", async () => {
  for (const pr of [{ body: PARTIAL_BODY }, { title: '[BOS-1] Some title (partial 2/5)' }]) {
    const r = await judge({ pr: 7, repo: REPO }, deps(world({ pr })))
    assert.deepEqual([r.verdict, r.reason], ['human', 'partial-build'], JSON.stringify(pr))
  }
})

// recurser/bossanova#4104: a push and a `gh pr ready` seconds apart start two runs of each workflow
// on one head; the second cancels the first and passes. The head is green, not blocked on the
// cancelled runs.
test('judge passes a head whose cancelled runs a newer passing run of the same check replaced', async () => {
  const run = (name, conclusion, startedAt, completedAt) => ({
    __typename: 'CheckRun',
    name,
    workflowName: 'bazel (test + lint)',
    status: 'COMPLETED',
    conclusion,
    startedAt,
    completedAt,
  })
  const statusCheckRollup = ['go-test', 'go-lint', 'go-ledger'].flatMap((name) => [
    run(name, 'SUCCESS', '2026-11-07T02:06:47Z', '2026-11-07T02:12:43Z'),
    run(name, 'CANCELLED', '2026-11-07T02:02:31Z', '2026-11-07T02:05:52Z'),
  ])
  const r = await judge({ pr: 7, repo: REPO }, deps(world({ pr: { statusCheckRollup } })))
  assert.deepEqual([r.verdict, r.reason], ['pass', 'verified'])

  const newerFailure = statusCheckRollup.map((node) => ({
    ...node,
    conclusion: node.conclusion === 'SUCCESS' ? 'FAILURE' : 'SUCCESS',
  }))
  const red = await judge(
    { pr: 7, repo: REPO },
    deps(world({ pr: { statusCheckRollup: newerFailure } })),
  )
  assert.equal(red.verdict, 'blocked')
  assert.deepEqual(
    red.blockers
      .filter((b) => b.kind === 'check')
      .map((b) => b.id)
      .sort(),
    ['check:go-ledger', 'check:go-lint', 'check:go-test'],
  )
})

test('judge passes a body with no checklist sections, unchecked boxes or "do not merge" prose', async () => {
  for (const pr of [
    { body: BODY },
    {
      body: `${BODY}\n## Acceptance criteria\n\n- [ ] it works\n\n## Human follow-up\n\n- [ ] check prod\n\n## Open questions\n\n- [ ] which way?\n`,
    },
    { title: 'Do not merge yet', body: `${BODY}\nPlease DO NOT MERGE before Friday.\n` },
    { title: 'Feature (partial scope)', body: BODY },
  ]) {
    const r = await judge({ pr: 7, repo: REPO }, deps(world({ pr })))
    assert.deepEqual([r.verdict, r.reason], ['pass', 'verified'], JSON.stringify(pr))
  }
})

test('judge alwaysHumanPaths: an invalid config waits instead of dropping the policy', async () => {
  const w = world({ diff: ['migrations/001.sql'] })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, {
      loadConfig: () => {
        throw new Error(
          'verifyDefaults.alwaysHumanPaths must be an array of non-empty glob strings',
        )
      },
    }),
  )
  assert.equal(r.verdict, 'wait')
  assert.equal(r.reason, 'config-unreadable')
  assert.deepEqual(
    r.notes.map((n) => n.trigger),
    ['evidence-unknown'],
  )
})

test('judge alwaysHumanPaths: a hit is human, an unreadable diff waits with a note', async () => {
  const baseConfig = policyText({ alwaysHumanPaths: ['migrations/**'] })
  const hit = world({ diff: ['src/a.go', 'migrations/001.sql'], baseConfig })
  const r1 = await judge({ pr: 7, repo: REPO }, deps(hit))
  assert.equal(r1.verdict, 'human')
  assert.equal(r1.reason, 'always-human-path')
  assert.ok(r1.facts.areas.some((a) => a.paths.includes('migrations/001.sql')))

  const miss = world({ diff: ['src/a.go'], baseConfig })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(miss))).verdict, 'pass')

  const unreadable = world({ diff: null, baseConfig })
  const r3 = await judge({ pr: 7, repo: REPO }, deps(unreadable))
  assert.equal(r3.verdict, 'human')
  assert.equal(r3.reason, 'cannot-assess')
  assert.deepEqual(
    r3.notes.map((n) => n.trigger),
    [],
  )
})

test('judge counts a rename source as changed: renaming an always-human file away parks', async () => {
  const baseConfig = JSON.stringify({ verifyDefaults: { alwaysHumanPaths: ['migrations/**'] } })
  const w = world({
    diff: [{ filename: 'archive/001.sql', previous_filename: 'migrations/001.sql' }],
    baseConfig,
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'always-human-path')
  assert.ok(r.facts.areas.some((a) => a.paths.includes('migrations/001.sql')))
})

test('the extension envelope lists a renamed file under both its names', async () => {
  const w = world({
    diff: [
      'src/a.go',
      { filename: 'docs/x.md', previous_filename: '.claude/skills/verify/features/x.md' },
    ],
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w, { discover: () => ({ extensions: [EXT] }) }))
  assert.equal(r.verdict, 'extensions-required')
  assert.deepEqual(r.extensionEnvelope.changedPaths, [
    'src/a.go',
    'docs/x.md',
    '.claude/skills/verify/features/x.md',
  ])
})

test('the recording envelope preserves the core UI area across pure renames', async () => {
  const w = world({
    diff: [
      { filename: 'ui/Panel.tsx', status: 'modified', changes: 2 },
      { filename: 'ui/New.tsx', previous_filename: 'ui/Old.tsx', status: 'renamed', changes: 0 },
    ],
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w, { discover: () => ({ extensions: [EXT] }) }))
  assert.equal(r.verdict, 'extensions-required')
  assert.equal(Object.hasOwn(r.extensionEnvelope, 'uiFiles'), false)
  assert.deepEqual(r.extensionUiFiles, ['ui/Panel.tsx'])
  const builtin = extensionEnvelopeFor({ builtin: true }, r.extensionEnvelope, r.extensionUiFiles)
  assert.deepEqual(recordingEnvelope(JSON.stringify(builtin)).uiFiles, ['ui/Panel.tsx'])
  assert.deepEqual(validateVerifyContext(r.extensionEnvelope), { ok: true, errors: [] })
  assert.equal(
    validateVerifyContext({ ...r.extensionEnvelope, uiFiles: ['ui/Other.tsx'] }).ok,
    false,
  )
  assert.equal(validateVerifyContext({ ...r.extensionEnvelope, changedPaths: null }).ok, false)
})

const diffReads = (w) => w.calls.filter(isPrFilesRead).length

test('judge with no policy anywhere reads the base config once, reads no diff and passes', async () => {
  const w = world()
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'pass')
  assert.equal(diffReads(w), 1)
  assert.equal(
    w.calls.filter((c) => c.args[0] === 'api' && String(c.args[1]).includes('/contents/')).length,
    1,
  )
  assert.deepEqual(
    r.facts.areas.filter((a) => a.defaultAsk !== 'never'),
    [],
  )
  assert.equal(r.facts.policySurfaceHit, false)
})

test('judge humanReview: a ui hit parks human-review:ui, a miss passes', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**/*.tsx'], database: ['db/**'] } })
  const hit = world({ diff: ['src/a.go', 'web/src/App.tsx'], baseConfig })
  const r1 = await judge({ pr: 7, repo: REPO }, deps(hit))
  assert.equal(r1.verdict, 'human')
  assert.equal(r1.reason, 'human-review:ui')
  assert.ok(r1.facts.areas.some((a) => a.paths.includes('web/src/App.tsx')))
  assert.equal(r1.facts.policySurfaceHit, false)

  const miss = world({ diff: ['src/a.go'], baseConfig })
  const r2 = await judge({ pr: 7, repo: REPO }, deps(miss))
  assert.equal(r2.verdict, 'pass')
  assert.equal(diffReads(miss), 1, 'a non-empty policy reads the diff')
})

test('judge reads the verify policy from the base tip, never the PR head', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const narrowed = world({ diff: ['web/a.tsx'], baseConfig })
  const headNarrows = { verifyDefaults: { humanReview: { ui: [] } } }
  const r1 = await judge({ pr: 7, repo: REPO }, deps(narrowed, { loadConfig: () => headNarrows }))
  assert.equal(r1.verdict, 'human', "the head's narrowed ui list is ignored")
  assert.equal(r1.reason, 'human-review:ui')

  const widened = world({ diff: ['billing/pay.go'] })
  const headWidens = { verifyDefaults: { alwaysHumanPaths: ['billing/**'] } }
  const r2 = await judge({ pr: 7, repo: REPO }, deps(widened, { loadConfig: () => headWidens }))
  assert.equal(r2.verdict, 'pass', 'a glob only the head adds is ignored')
  assert.deepEqual(
    r2.facts.areas.filter((a) => a.defaultAsk !== 'never'),
    [],
  )
})

test('judge base policy: absent is empty, unreadable or invalid waits config-unreadable', async () => {
  const absent = await judge({ pr: 7, repo: REPO }, deps(world({ baseConfigAbsent: true })))
  assert.deepEqual([absent.verdict, absent.reason], ['human', 'human-merge'])
  for (const baseConfig of [
    null,
    '{not json',
    policyText({ humanReview: { uii: ['web/**'] } }),
    policyText({ alwaysHumanPaths: 'x' }),
  ]) {
    const r = await judge({ pr: 7, repo: REPO }, deps(world({ baseConfig })))
    assert.equal(r.verdict, 'wait', String(baseConfig))
    assert.equal(r.reason, 'config-unreadable', String(baseConfig))
    assert.deepEqual(
      r.notes.map((n) => n.trigger),
      ['evidence-unknown'],
    )
  }
  const otherBlocksBroken = JSON.stringify({
    lensMap: 'nope',
    verifyDefaults: { merge: AUTO_HIGH },
  })
  assert.equal(
    (await judge({ pr: 7, repo: REPO }, deps(world({ baseConfig: otherBlocksBroken })))).verdict,
    'pass',
    'only the base verifyDefaults block is validated',
  )
})

test('judge base policy: a non-404 failure, a non-file payload or a bad humanReview block waits', async () => {
  const content = Buffer.from(policyText({ humanReview: { ui: ['web/**'] } })).toString('base64')
  const okRead = (payload) => ({ ok: true, payload, output: JSON.stringify(payload), exit: 0 })
  for (const [label, baseConfigRead] of [
    [
      'a 500',
      { ok: false, error: 'exit-1', exit: 1, payload: { message: 'Server Error', status: '500' } },
    ],
    ['a directory', okRead([{ type: 'file', name: '.boss-skills.json' }])],
    ['a symlink', okRead({ type: 'symlink', encoding: 'base64', content })],
    ['no encoding', okRead({ type: 'file', encoding: 'none', content })],
    ['no content', okRead({ type: 'file', encoding: 'base64' })],
  ]) {
    const r = await judge({ pr: 7, repo: REPO }, deps(world({ baseConfigRead })))
    assert.equal(r.verdict, 'wait', label)
    assert.equal(r.reason, 'config-unreadable', label)
  }
  for (const humanReview of [{ ui: 'web/**' }, { ui: [7] }, ['web/**'], 'ui']) {
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(world({ baseConfig: policyText({ humanReview }) })),
    )
    assert.equal(r.verdict, 'wait', JSON.stringify(humanReview))
    assert.equal(r.reason, 'config-unreadable', JSON.stringify(humanReview))
  }
})

test('judge policy surface: a config or verify-extension edit hits every category only under a policy', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const edit = world({ diff: ['.boss-skills.json'], baseConfig })
  const r1 = await judge({ pr: 7, repo: REPO }, deps(edit))
  assert.equal(r1.verdict, 'human')
  assert.equal(r1.facts.policySurfaceHit, true)
  assert.equal(r1.reason, 'human-review:asks')

  const unconfigured = world({ diff: ['.boss-skills.json'], baseConfig: policyText({}) })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(unconfigured))).verdict, 'human')

  const deleted = world({ diff: ['.claude/skills/boss-verify-x/SKILL.md'], baseConfig })
  const r3 = await judge({ pr: 7, repo: REPO }, deps(deleted))
  assert.equal(r3.verdict, 'human')
  assert.equal(r3.facts.policySurfaceHit, true)
})

test('policySurfaceHits names the config file and paths under a boss-verify-* extension dir', () => {
  const roots = ['.claude/skills', './.codex/skills/']
  assert.deepEqual(
    policySurfaceHits(
      [
        '.boss-skills.json',
        'nested/.boss-skills.json',
        '.claude/skills/boss-verify-x/SKILL.md',
        '.codex/skills/boss-verify-proof/run.mjs',
        '.claude/skills/boss-review-x/SKILL.md',
        '.claude/skills/boss-verify.md',
        'src/boss-verify-x/a.go',
      ],
      { extensionRoots: roots },
    ),
    [
      '.boss-skills.json',
      '.claude/skills/boss-verify-x/SKILL.md',
      '.codex/skills/boss-verify-proof/run.mjs',
    ],
  )
  assert.deepEqual(policySurfaceHits(['.claude/skills/boss-verify-y/x']), [
    '.claude/skills/boss-verify-y/x',
  ])
})

// ---------------------------------------------------------------------------
// Set-valued parks and waivers.

test('parseHumanReasonList validates every code and normalises to HUMAN_REASONS order', () => {
  assert.deepEqual(parseHumanReasonList('human-review:ui,always-human-path'), [
    'always-human-path',
    'human-review:ui',
  ])
  assert.deepEqual(parseHumanReasonList(' no-receipt , no-receipt '), ['no-receipt'])
  assert.deepEqual(parseHumanReasonList(['human-review:ui', 'partial-build']), [
    'partial-build',
    'human-review:ui',
  ])
  for (const bad of ['', ',', 'human-review:ux', 'no-receipt,bogus', null, undefined, 3])
    assert.equal(parseHumanReasonList(bad), null, String(bad))
})

test('judge parks one status naming every hit category, in HUMAN_REASONS order', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'], database: ['db/**'] } })
  const w = world({ diff: ['web/a.tsx', 'db/001.sql'], baseConfig })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'human-review:database,human-review:ui')
  assert.deepEqual(r.reasons, ['human-review:database', 'human-review:ui'])

  const surface = world({ diff: ['.boss-skills.json'], baseConfig })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(surface))).reason, 'human-review:asks')
})

test('judge: one waiver of the parked set passes, including a mirrored always-human-path', async () => {
  const baseConfig = policyText({
    alwaysHumanPaths: ['web/**'],
    humanReview: { ui: ['web/**'] },
  })
  const w = world({ diff: ['web/a.tsx'], baseConfig })
  const parked = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(parked.reason, 'always-human-path')

  const waived = await judge(
    { pr: 7, repo: REPO, waive: 'human-review:ui,always-human-path' },
    deps(
      approving(world({ diff: ['web/a.tsx'], baseConfig }), 'human-review:ui,always-human-path'),
    ),
  )
  assert.equal(waived.verdict, 'pass')
  assert.equal(waived.reason, 'approved')

  const pw = world()
  const posted = await post(
    { pr: 7, head: HEAD, verdict: 'pass', reason: waived.reason, repo: REPO },
    deps(pw),
  )
  assert.equal(posted.posted, true)
  assert.deepEqual(pw.statusPosts(), [
    { state: 'success', description: 'verified (approved)', target: undefined },
  ])
})

test('judge: a code outside the waived set still parks', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'], database: ['db/**'] } })
  const r = await judge(
    { pr: 7, repo: REPO, waive: 'human-review:database' },
    deps(
      approving(world({ diff: ['web/a.tsx', 'db/001.sql'], baseConfig }), 'human-review:database'),
    ),
  )
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'human-review:ui')
  assert.deepEqual(r.reasons, ['human-review:ui'])
})

test('judge: a state code and a path code park together and one waiver covers both', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const parked = await judge(
    { pr: 7, repo: REPO },
    deps(humanWorld({ statuses: [], diff: ['web/a.tsx'], baseConfig })),
  )
  assert.equal(parked.reason, 'no-receipt,human-review:ui')
  const waived = await judge(
    { pr: 7, repo: REPO, waive: parked.reason },
    deps(approving(humanWorld({ statuses: [], diff: ['web/a.tsx'], baseConfig }), parked.reason)),
  )
  assert.equal(waived.verdict, 'pass')
  assert.equal(waived.reason, 'approved')
})

test('the worst-case judged set description fits the commit-status limit', () => {
  // A state code (no-receipt, partial) parks before extensions run, so extension-failed never
  // joins one; the widest judged set is every state and path code, plus unproven on top of it.
  const worst = [
    'no-receipt',
    'always-human-path',
    'partial-build',
    'human-review:database',
    'human-review:security',
    'human-review:ui',
    'human-review:unproven',
  ]
  const description = needsHumanDescription(parseHumanReasonList(worst).join(','))
  assert.equal(description.length, 137)
  assert.ok(description.length <= DESCRIPTION_LIMIT)
  const expanded = [
    ...worst.filter((code) => !code.startsWith('human-review:')),
    ...HUMAN_REASONS.filter((code) => code.startsWith('human-review:')),
  ]
  const compact = needsHumanDescription(parseHumanReasonList(expanded).join(','))
  assert.ok(compact.length <= DESCRIPTION_LIMIT)
  assert.deepEqual(parseParkDescription(compact).codes, parseHumanReasonList(expanded))
  // Computed codes remain intact in single and representative mixed sets.
  for (const codes of [
    ['human-review:judge'],
    ['human-review:api-contract', 'human-review:infra'],
    ['human-review:policy', 'human-review:asks'],
    ['human-review:size'],
  ]) {
    const description = needsHumanDescription(codes.join(','))
    assert.ok(description.length <= DESCRIPTION_LIMIT)
    assert.deepEqual(parseParkDescription(description).codes, codes)
  }
})

test('post refuses a human set whose description would exceed the commit-status limit', async () => {
  const w = world()
  await assert.rejects(
    post(
      { pr: 7, head: HEAD, verdict: 'human', reason: HUMAN_REASONS.join(','), repo: REPO },
      deps(w),
    ),
    UsageError,
  )
  assert.equal(w.calls.length, 0)
})

const EXT = { name: 'boss-verify-proof', order: 10 }
const envelope = (fields) => ({ ok: true, extension: EXT.name, role: 'verify', ...fields })
const passResult = envelope({
  verdict: 'pass',
  evidence: [{ kind: 'test', ref: 'go test' }],
  findings: [],
})
const failResult = envelope({ verdict: 'fail', evidence: [], findings: [{ title: 'nil deref' }] })

test('judge asks for extensions only when built-ins pass and extensions are installed', async () => {
  const w = world()
  const r = await judge({ pr: 7, repo: REPO }, deps(w, { discover: () => ({ extensions: [EXT] }) }))
  assert.equal(r.verdict, 'extensions-required')
  assert.deepEqual(r.extensionEnvelope.changedPaths, ['src/a.go'])
  assert.equal(r.extensionEnvelope.headSha, HEAD)
  assert.equal(r.extensionEnvelope.baseSha, BASE)
  assert.deepEqual(r.extensionEnvelope.ticket, {
    id: 'BOS-1',
    url: 'https://linear.app/acme/issue/BOS-1/some-title',
  })
  assert.equal(w.mutating().length, 0, 'judge never claims; the caller does')

  const waiting = world({ pr: { isDraft: true } })
  const r2 = await judge(
    { pr: 7, repo: REPO },
    deps(waiting, { discover: () => ({ extensions: [EXT] }) }),
  )
  assert.equal(r2.verdict, 'wait', 'a head that waits never reaches the extension step')
  assert.equal(r2.extensionEnvelope, undefined)
})

// A tracker that also answers readDescription, as the Linear adapter does.
const describingAdapter = (answer) => ({ ...fakeAdapter(), readDescription: answer })
const STORED = '## Feature map changes\n- remove `sessions.AC3`\n'

test("judge puts the ticket's stored description into the extension envelope", async () => {
  const asked = []
  const adapter = describingAdapter(async (id) => {
    asked.push(id)
    return { id: 'uuid', identifier: 'BOS-1', description: STORED, descriptionUpdatedAt: BEFORE_PR }
  })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(world(), { discover: () => ({ extensions: [EXT] }), adapter }),
  )
  assert.equal(r.verdict, 'extensions-required')
  assert.deepEqual(asked, ['BOS-1'])
  assert.deepEqual(r.extensionEnvelope.ticket, {
    id: 'BOS-1',
    url: 'https://linear.app/acme/issue/BOS-1/some-title',
    description: STORED,
  })
  assert.equal(r.facts.ticketDescription, 'read')
  assert.deepEqual(validateVerifyContext(r.extensionEnvelope), { ok: true, errors: [] })

  const waiting = world({ pr: { isDraft: true } })
  const r2 = await judge(
    { pr: 7, repo: REPO },
    deps(waiting, { discover: () => ({ extensions: [EXT] }), adapter }),
  )
  assert.equal(r2.verdict, 'wait')
  assert.deepEqual(asked, ['BOS-1'], 'a head that never reaches the extensions reads nothing')
})

test("judge leaves the description out when it cannot read the ticket's own", async () => {
  const cases = [
    [fakeAdapter(), 'no-capability'],
    [
      describingAdapter(async () => {
        throw Object.assign(new Error('LINEAR_API_KEY is not set'), {
          code: 'TRACKER_CREDENTIALS_MISSING',
        })
      }),
      'TRACKER_CREDENTIALS_MISSING',
    ],
    [describingAdapter(async () => ({ identifier: 'BOS-1', description: null })), 'unreadable'],
    [
      describingAdapter(async () => ({
        id: 'u',
        identifier: 'BOS-2',
        description: STORED,
        descriptionUpdatedAt: BEFORE_PR,
      })),
      'other-issue',
    ],
  ]
  for (const [adapter, why] of cases) {
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(world(), { discover: () => ({ extensions: [EXT] }), adapter }),
    )
    assert.equal(r.verdict, 'extensions-required', why)
    assert.equal('description' in r.extensionEnvelope.ticket, false, why)
    assert.equal(r.facts.ticketDescription, why)
  }
})

test('judge ignores a ticket description edited after the PR opened, or edited at an unknown time', async () => {
  const at = (descriptionUpdatedAt) =>
    describingAdapter(async () => ({
      id: 'uuid',
      identifier: 'BOS-1',
      description: STORED,
      descriptionUpdatedAt,
    }))
  const cases = [
    [at(AFTER_PR), world(), 'edited-after-pr'],
    [at(null), world(), 'edit-time-unknown'],
    [at(undefined), world(), 'edit-time-unknown'],
    [at('not a time'), world(), 'edit-time-unknown'],
    [at(BEFORE_PR), world({ pr: { createdAt: undefined } }), 'edit-time-unknown'],
    [at(BEFORE_PR), world({ pr: { createdAt: 'garbage' } }), 'edit-time-unknown'],
  ]
  for (const [adapter, w, why] of cases) {
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(w, { discover: () => ({ extensions: [EXT] }), adapter }),
    )
    assert.equal(r.verdict, 'extensions-required', why)
    assert.equal('description' in r.extensionEnvelope.ticket, false, why)
    assert.equal(r.facts.ticketDescription, why)
  }

  // Set exactly when the PR opened still counts as planned before it.
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(world(), { discover: () => ({ extensions: [EXT] }), adapter: at(PR_OPENED) }),
  )
  assert.equal(r.facts.ticketDescription, 'read')
  assert.equal(r.extensionEnvelope.ticket.description, STORED)
})

test('judge maps every extension malfunction to human extension-failed with a note', async () => {
  const dir = tmp()
  try {
    for (const [label, entry] of [
      ['invalid result', { extension: EXT.name, result: { ok: true, verdict: 'maybe' } }],
      ['crash', { extension: EXT.name, crashed: true }],
      [
        'pass with empty evidence',
        { extension: EXT.name, result: envelope({ verdict: 'pass', evidence: [], findings: [] }) },
      ],
      ['non-optional timeout', { extension: EXT.name, timedOut: true }],
      ['missing result', null],
    ]) {
      const file = jsonFile(dir, 'r.json', entry ? [entry] : [])
      const w = world({ statuses: rerunsSpent() })
      const r = await judge(
        { pr: 7, repo: REPO, extensionResults: file },
        deps(w, { discover: () => ({ extensions: [EXT] }) }),
      )
      assert.equal(r.verdict, 'human', label)
      assert.equal(r.reason, 'extension-failed', label)
      assert.deepEqual(
        r.notes.map((n) => n.trigger),
        ['extension-failed'],
        label,
      )
    }
    const garbage = join(dir, 'garbage.json')
    writeFileSync(garbage, 'not json')
    const r = await judge(
      { pr: 7, repo: REPO, extensionResults: garbage },
      deps(world(), { discover: () => ({ extensions: [EXT] }) }),
    )
    assert.equal(r.reason, 'extension-failed')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: a timed-out or crashed extension waits to rerun until its head spends its reruns', async () => {
  const dir = tmp()
  try {
    const discover = () => ({ extensions: [EXT] })
    const run = (entry, statuses) =>
      judge(
        { pr: 7, repo: REPO, extensionResults: jsonFile(dir, 'r.json', [entry]) },
        deps(world({ statuses }), { discover }),
      )
    const timedOut = { extension: EXT.name, timedOut: true }
    const crashed = { extension: EXT.name, crashed: true }
    for (const [label, entry, statuses] of [
      ['first timeout', timedOut, [receipt()]],
      ['crash after one rerun', crashed, [receipt(), retryWait(20_000)]],
    ]) {
      const r = await run(entry, statuses)
      assert.deepEqual([r.verdict, r.reason], ['wait', 'extension-retry'], label)
      assert.deepEqual(
        r.notes.map((n) => n.trigger),
        ['extension-failed'],
        label,
      )
    }
    // The third malfunction on a head parks for a person; an earlier park counts as a run.
    for (const statuses of [
      rerunsSpent(),
      [receipt(), parkStatusOf('needs human: extension-failed'), retryWait(20_000)],
    ]) {
      const parked = await run(timedOut, statuses)
      assert.deepEqual([parked.verdict, parked.reason], ['human', 'extension-failed'])
    }
    // A malformed result says the same thing on a rerun, so it parks at once.
    const malformed = await run({ extension: EXT.name, result: { ok: true, verdict: 'maybe' } }, [
      receipt(),
    ])
    assert.deepEqual([malformed.verdict, malformed.reason], ['human', 'extension-failed'])
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: optional timeout abstains, a valid fail is a defect, clean review records a note', async () => {
  const dir = tmp()
  try {
    const optional = { ...EXT, name: 'opt', optional: true }
    const discover = () => ({ extensions: [EXT, optional] })
    const ok = jsonFile(dir, 'ok.json', [
      { extension: EXT.name, result: passResult },
      { extension: 'opt', optional: true, timedOut: true },
    ])
    const r1 = await judge({ pr: 7, repo: REPO, extensionResults: ok }, deps(world(), { discover }))
    assert.equal(r1.verdict, 'pass')

    const bad = jsonFile(dir, 'bad.json', [
      { extension: EXT.name, result: failResult },
      {
        extension: 'opt',
        optional: true,
        result: envelope({ verdict: 'abstain', evidence: [], findings: [] }),
      },
    ])
    const r2 = await judge(
      { pr: 7, repo: REPO, extensionResults: bad },
      deps(world(), { discover }),
    )
    assert.equal(r2.verdict, 'defect')
    assert.deepEqual(r2.findings, [{ extension: EXT.name, title: 'nil deref' }])
    assert.deepEqual(
      r2.notes.map((n) => n.trigger),
      ['verify-failed-after-clean-review'],
    )

    const reviewed = world({ pr: { body: `${BODY}\n## Review findings\n\n- one\n` } })
    const r3 = await judge(
      { pr: 7, repo: REPO, extensionResults: bad },
      deps(reviewed, { discover }),
    )
    assert.equal(r3.verdict, 'defect')
    assert.deepEqual(r3.notes, [], 'a review that already had findings is not a clean review')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('aggregateExtensions treats an unreadable results list as a malfunction', () => {
  assert.equal(aggregateExtensions(null).reason, 'extension-failed')
  assert.equal(aggregateExtensions([], []).verdict, 'pass')
})

// BOS-1484: an extension's human verdict, the malfunction → defect → human → pass precedence, and
// path-code parks that no longer skip extensions.
const OTHER_EXT = { name: 'boss-verify-judge', order: 20 }
const humanResult = (reason, name = OTHER_EXT.name) => ({
  ok: true,
  extension: name,
  role: 'verify',
  verdict: 'human',
  reason,
  evidence: [{ kind: 'video', ref: 'proof.mp4' }],
  findings: [],
})
const both = [EXT, OTHER_EXT]
const discoverBoth = () => ({ extensions: both })

test('aggregateExtensions: malfunction beats defect beats human beats pass', () => {
  const human = { extension: OTHER_EXT.name, result: humanResult('human-review:ui') }
  const pass = { extension: EXT.name, result: passResult }
  const fail = { extension: EXT.name, result: failResult }

  const h = aggregateExtensions([pass, human], both)
  assert.equal(h.verdict, 'human')
  assert.equal(h.reason, 'human-review:ui')
  assert.deepEqual(h.humanReasons, ['human-review:ui'])
  assert.deepEqual(h.failed, [])

  const d = aggregateExtensions([fail, human], both)
  assert.equal(d.verdict, 'defect')
  assert.deepEqual(d.humanReasons, ['human-review:ui'])

  const unknown = aggregateExtensions(
    [pass, { extension: OTHER_EXT.name, result: humanResult('human-review:legal') }],
    both,
  )
  assert.equal(unknown.verdict, 'human')
  assert.equal(unknown.reason, 'extension-failed')
  assert.deepEqual(unknown.failed, [OTHER_EXT.name])
  assert.deepEqual(unknown.humanReasons, [])

  const m = aggregateExtensions([fail, { extension: OTHER_EXT.name, crashed: true }], both)
  assert.equal(m.reason, 'extension-failed')

  const ordered = aggregateExtensions(
    [
      { extension: EXT.name, result: humanResult('human-review:ui', EXT.name) },
      { extension: OTHER_EXT.name, result: humanResult('human-review:database') },
    ],
    both,
  )
  assert.deepEqual(ordered.humanReasons, ['human-review:database', 'human-review:ui'])
  assert.equal(ordered.reason, 'human-review:database,human-review:ui')

  // An optional extension that invents a reason abstains, like every other optional malfunction.
  const optional = aggregateExtensions(
    [
      pass,
      {
        extension: OTHER_EXT.name,
        optional: true,
        result: humanResult('human-review:legal'),
      },
    ],
    both,
  )
  assert.equal(optional.verdict, 'pass')
})

// An extension's `wait` verdict: malfunction → defect → wait → human → pass.
const waitResult = (reason = 'stack-busy') => ({
  ok: true,
  extension: OTHER_EXT.name,
  role: 'verify',
  verdict: 'wait',
  reason,
  evidence: [],
  findings: [],
})

test('aggregateExtensions: a wait sits below malfunction and defect and above human and pass', () => {
  const wait = { extension: OTHER_EXT.name, result: waitResult() }
  const pass = { extension: EXT.name, result: passResult }
  const fail = { extension: EXT.name, result: failResult }

  const w = aggregateExtensions([pass, wait], both)
  assert.equal(w.verdict, 'wait')
  assert.equal(w.reason, 'stack-busy')
  assert.deepEqual(w.failed, [])
  assert.deepEqual(w.findings, [])

  assert.equal(aggregateExtensions([fail, wait], both).verdict, 'defect')
  const m = aggregateExtensions([wait, { extension: EXT.name, crashed: true }], both)
  assert.equal(m.verdict, 'human')
  assert.equal(m.reason, 'extension-failed')

  const human = { extension: EXT.name, result: humanResult('human-review:ui', EXT.name) }
  const wh = aggregateExtensions([human, wait], both)
  assert.equal(wh.verdict, 'wait')
  assert.equal(wh.reason, 'stack-busy')
  assert.deepEqual(wh.humanReasons, ['human-review:ui'], 'human reasons still reported')

  // Several waits: the first in result order names the reason.
  const first = aggregateExtensions(
    [{ extension: EXT.name, result: { ...waitResult('head-moved'), extension: EXT.name } }, wait],
    both,
  )
  assert.equal(first.reason, 'head-moved')

  // Without a wait, the same set aggregates exactly as before.
  assert.equal(aggregateExtensions([pass, human], both).verdict, 'human')
  assert.equal(aggregateExtensions([pass], [EXT]).verdict, 'pass')
})

test('judge: a re-judged extension wait waits, above a path-code park', async () => {
  const dir = tmp()
  try {
    const file = jsonFile(dir, 'r.json', [
      { extension: EXT.name, result: passResult },
      { extension: OTHER_EXT.name, result: waitResult() },
    ])
    const r = await judge(
      { pr: 7, repo: REPO, extensionResults: file },
      deps(world(), { discover: discoverBoth }),
    )
    assert.equal(r.verdict, 'wait')
    assert.equal(r.reason, 'stack-busy')
    assert.equal(r.extensions.outcomes.length, 2)

    const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
    const parked = await judge(
      { pr: 7, repo: REPO, extensionResults: file },
      deps(world({ diff: ['web/a.tsx'], baseConfig }), { discover: discoverBoth }),
    )
    assert.equal(parked.verdict, 'wait', 'evidence that could still find a defect runs first')
    assert.equal(parked.reason, 'stack-busy')

    // Under an extension-failed waiver the malfunction is ignored, and the wait still waits.
    const mixed = jsonFile(dir, 'm.json', [
      { extension: EXT.name, crashed: true },
      { extension: OTHER_EXT.name, result: waitResult() },
    ])
    const waived = await judge(
      { pr: 7, repo: REPO, extensionResults: mixed, waive: 'extension-failed' },
      deps(approving(world(), 'extension-failed'), { discover: discoverBoth }),
    )
    assert.equal(waived.verdict, 'wait')
    assert.equal(waived.reason, 'stack-busy')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('post wait for an extension reason posts waiting only under the run own claim', async () => {
  const claimed = (token) =>
    world({
      statuses: [
        {
          context: 'boss/verify',
          state: 'pending',
          description: `verifying… ${token}`,
          updated_at: iso(1000),
        },
        receipt(),
      ],
    })
  const mine = claimed('feedf00d')
  const r = await post(
    { pr: 7, head: HEAD, verdict: 'wait', reason: 'stack-busy', token: 'feedf00d', repo: REPO },
    deps(mine),
  )
  assert.equal(r.posted, true)
  assert.deepEqual(mine.statusPosts(), [
    { state: 'pending', description: 'waiting: stack-busy', target: undefined },
  ])

  const foreign = claimed('0ther0ne')
  const r2 = await post(
    { pr: 7, head: HEAD, verdict: 'wait', reason: 'stack-busy', token: 'feedf00d', repo: REPO },
    deps(foreign),
  )
  assert.equal(r2.abandoned, 'claim-lost')
  assert.equal(foreign.mutating().length, 0)
})

// A verify extension's declared `malfunctionReason` joins the park when it malfunctions. It is read
// from the installed descriptor only, never from the agent-written results file.
const JUDGE_EXT = {
  name: 'boss-verify-judge',
  order: 20,
  malfunctionReason: 'human-review:security',
}

test('aggregateExtensions adds a malfunctioning extension declared malfunctionReason', () => {
  const installed = [EXT, JUDGE_EXT]
  const pass = { extension: EXT.name, result: passResult }
  for (const [label, entry] of [
    ['crash', { extension: JUDGE_EXT.name, crashed: true }],
    ['timeout', { extension: JUDGE_EXT.name, timedOut: true }],
    ['malformed', { extension: JUDGE_EXT.name, result: { ok: true, verdict: 'maybe' } }],
    ['reported failure', { extension: JUDGE_EXT.name, result: { ok: false } }],
    ['missing entry', null],
  ]) {
    const r = aggregateExtensions(entry ? [pass, entry] : [pass], installed)
    assert.equal(r.verdict, 'human', label)
    assert.equal(r.reason, 'extension-failed', label)
    assert.deepEqual(r.failed, [JUDGE_EXT.name], label)
    assert.deepEqual(r.humanReasons, ['human-review:security'], label)
  }
  // Unreadable results malfunction every installed extension, so the declared reason parks too.
  assert.deepEqual(aggregateExtensions(null, installed).humanReasons, ['human-review:security'])
  // An optional extension abstains on a malfunction, so its declared reason has no effect.
  const optional = { ...JUDGE_EXT, optional: true }
  for (const results of [
    [pass, { extension: JUDGE_EXT.name, optional: true, crashed: true }],
    [pass],
  ]) {
    const r = aggregateExtensions(results, [EXT, optional])
    assert.equal(r.verdict, 'pass')
    assert.deepEqual(r.humanReasons, [])
  }
  assert.deepEqual(aggregateExtensions(null, [EXT, optional]).humanReasons, [])
  // A result that ran cleanly never adds the malfunction reason.
  const ran = aggregateExtensions(
    [pass, { extension: JUDGE_EXT.name, result: passResult }],
    installed,
  )
  assert.equal(ran.verdict, 'pass')
  assert.deepEqual(ran.humanReasons, [])
})

test('aggregateExtensions reads malfunctionReason from the descriptor, never the results file', () => {
  const crashed = { extension: EXT.name, crashed: true, malfunctionReason: 'human-review:security' }
  const r = aggregateExtensions([crashed], [EXT])
  assert.equal(r.reason, 'extension-failed')
  assert.deepEqual(r.humanReasons, [])
  // A declared reason outside HUMAN_REASONS is dropped: the park is extension-failed alone.
  const unknown = { ...JUDGE_EXT, malfunctionReason: 'human-review:legal' }
  assert.ok(!HUMAN_REASONS.includes('human-review:legal'))
  const u = aggregateExtensions([{ extension: JUDGE_EXT.name, crashed: true }], [unknown])
  assert.equal(u.reason, 'extension-failed')
  assert.deepEqual(u.humanReasons, [])
  // Without the key, behaviour is unchanged.
  const plain = aggregateExtensions([{ extension: EXT.name, crashed: true }], [EXT])
  assert.deepEqual(plain.humanReasons, [])
})

test('judge: a malfunctioning judge with malfunctionReason parks it beside extension-failed', async () => {
  const dir = tmp()
  try {
    const discover = () => ({ extensions: [EXT, JUDGE_EXT] })
    const file = jsonFile(dir, 'r.json', [
      { extension: EXT.name, result: passResult },
      { extension: JUDGE_EXT.name, timedOut: true },
    ])
    const parked = await judge(
      { pr: 7, repo: REPO, extensionResults: file },
      deps(world({ statuses: rerunsSpent() }), { discover }),
    )
    assert.equal(parked.verdict, 'human')
    assert.equal(parked.reason, 'extension-failed,human-review:security')

    // A waiver of extension-failed alone still parks the declared security reason.
    const partial = await judge(
      { pr: 7, repo: REPO, extensionResults: file, waive: 'extension-failed' },
      deps(approving(world(), 'extension-failed'), { discover }),
    )
    assert.equal(partial.verdict, 'human')
    assert.equal(partial.reason, 'human-review:security')

    // A waiver of the parked set passes.
    const approved = await judge(
      { pr: 7, repo: REPO, extensionResults: file, waive: parked.reason },
      deps(approving(world(), parked.reason), { discover }),
    )
    assert.equal(approved.verdict, 'pass')
    assert.equal(approved.reason, 'approved')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: an extension human verdict parks with its reason alongside a passing one', async () => {
  const dir = tmp()
  try {
    const file = jsonFile(dir, 'r.json', [
      { extension: EXT.name, result: passResult },
      { extension: OTHER_EXT.name, result: humanResult('human-review:security') },
    ])
    const r = await judge(
      { pr: 7, repo: REPO, extensionResults: file },
      deps(world(), { discover: discoverBoth }),
    )
    assert.equal(r.verdict, 'human')
    assert.equal(r.reason, 'human-review:security')
    assert.deepEqual(r.reasons, ['human-review:security'])
    assert.equal(r.extensions.outcomes.length, 2)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: a path-code park asks for extensions, then parks on pass and defects on fail', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const discover = () => ({ extensions: [EXT] })
  const asked = await judge(
    { pr: 7, repo: REPO },
    deps(world({ diff: ['web/a.tsx'], baseConfig }), { discover }),
  )
  assert.equal(asked.verdict, 'extensions-required')
  assert.deepEqual(asked.extensionEnvelope.changedPaths, ['web/a.tsx'])

  const dir = tmp()
  try {
    const passed = await judge(
      {
        pr: 7,
        repo: REPO,
        extensionResults: jsonFile(dir, 'p.json', [{ extension: EXT.name, result: passResult }]),
      },
      deps(world({ diff: ['web/a.tsx'], baseConfig }), { discover }),
    )
    assert.equal(passed.verdict, 'human')
    assert.equal(passed.reason, 'human-review:ui')

    const failed = await judge(
      {
        pr: 7,
        repo: REPO,
        extensionResults: jsonFile(dir, 'f.json', [{ extension: EXT.name, result: failResult }]),
      },
      deps(world({ diff: ['web/a.tsx'], baseConfig }), { discover }),
    )
    assert.equal(failed.verdict, 'defect', 'findings go to repair before a person is paged')
    assert.deepEqual(failed.findings, [{ extension: EXT.name, title: 'nil deref' }])
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: a waiver lifts an extension human reason only when it names that reason', async () => {
  const dir = tmp()
  try {
    const file = jsonFile(dir, 'r.json', [
      { extension: EXT.name, result: passResult },
      { extension: OTHER_EXT.name, result: humanResult('human-review:security') },
    ])
    const lifted = await judge(
      { pr: 7, repo: REPO, extensionResults: file, waive: 'human-review:security' },
      deps(approving(world(), 'human-review:security'), { discover: discoverBoth }),
    )
    assert.equal(lifted.verdict, 'pass')
    assert.equal(lifted.reason, 'approved')

    const kept = await judge(
      { pr: 7, repo: REPO, extensionResults: file, waive: 'human-review:ui' },
      deps(approving(world(), 'human-review:ui'), { discover: discoverBoth }),
    )
    assert.equal(kept.verdict, 'human')
    assert.equal(kept.reason, 'human-review:security')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

// An approved park whose clean extension run was recorded on the head settles from that record.
const SECURITY = 'human-review:security'
const RECORD = `${EXT.name}:pass,${OTHER_EXT.name}:${SECURITY}`
const recordComment = (head, record, opts) =>
  operatorComment(extensionRecordMarker(head, record), opts)
const judgeWith = (w, options = {}, discover = discoverBoth) =>
  judge({ pr: 7, repo: REPO, ...options }, deps(w, { discover }))

test('judge: an approved park after a clean extension run settles from its recorded run', async () => {
  const dir = tmp()
  try {
    const w = world()
    const results = jsonFile(dir, 'r.json', [
      { extension: EXT.name, result: passResult },
      { extension: OTHER_EXT.name, result: humanResult(SECURITY) },
    ])
    const parked = await judgeWith(w, { extensionResults: results })
    assert.equal(parked.verdict, 'human')
    assert.equal(parked.extensionRecord, RECORD)

    const posted = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'human',
        reason: parked.reason,
        extensionRecord: parked.extensionRecord,
        repo: REPO,
      },
      deps(w),
    )
    assert.equal(posted.posted, true)
    assert.equal(posted.extensionRecord, 'posted')
    assert.ok(
      w.comments.some((c) => c.body.split('\n').at(-1) === extensionRecordMarker(HEAD, RECORD)),
    )

    approving(w, SECURITY)
    const before = w.mutating().length
    for (const options of [{ waive: SECURITY }, {}]) {
      const settled = await judgeWith(w, options)
      assert.equal(settled.verdict, 'pass', 'no extensions-required, so no claim and no dispatch')
      assert.equal(settled.reason, 'approved')
      assert.equal(settled.extensions.reused, true)
      assert.deepEqual(
        settled.extensions.outcomes.map((o) => [o.extension, o.verdict]),
        [
          [EXT.name, 'pass'],
          [OTHER_EXT.name, 'human'],
        ],
      )
      assert.equal(settled.extensionEnvelope, undefined)
    }
    assert.equal(w.mutating().length, before, 'judge never writes')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: a recorded run is reused only under a waiver, on its own head, covering every applicable extension', async () => {
  const unapproved = world({ comments: [recordComment(HEAD, RECORD)] })
  assert.equal((await judgeWith(unapproved)).verdict, 'extensions-required', 'no waiver')
  const facts = {
    prState: 'OPEN',
    isDraft: false,
    ci: { settled: true, green: true },
    receipt: 'success',
    extensions: both,
    changedPaths: [],
    extensionRecord: parseExtensionRecord(RECORD),
  }
  assert.equal(decideVerdict(facts).verdict, 'extensions-required', 'a record without a waiver')
  assert.equal(decideVerdict({ ...facts, waive: SECURITY }).verdict, 'pass')

  const otherHead = approving(world({ comments: [recordComment(OTHER, RECORD)] }), SECURITY)
  assert.equal((await judgeWith(otherHead)).verdict, 'extensions-required', 'another head')

  const onePass = () =>
    approving(world({ comments: [recordComment(HEAD, `${EXT.name}:pass`)] }), SECURITY)
  assert.equal((await judgeWith(onePass())).verdict, 'extensions-required', 'a newly added one')
  assert.equal(
    (await judgeWith(onePass(), {}, () => ({ extensions: [EXT] }))).verdict,
    'pass',
    'the same record covers the one extension installed',
  )
})

test('judge: a record by an account without write access, or one that does not parse, is no record', async () => {
  const cases = [
    {
      comments: [recordComment(HEAD, RECORD, { login: 'mallory' })],
      permissions: { mallory: 'read' },
    },
    { comments: [recordComment(HEAD, RECORD, { association: 'CONTRIBUTOR' })] },
    { comments: [recordComment(HEAD, `${EXT.name}:pass,${OTHER_EXT.name}:fail`)] },
    { comments: [recordComment(HEAD, `${EXT.name}:pass,${EXT.name}:pass`)] },
  ]
  for (const opts of cases) {
    const r = await judgeWith(approving(world(opts), SECURITY))
    assert.equal(r.verdict, 'extensions-required', opts.comments[0].body)
  }
  const unreadable = await judgeWith(
    approving(
      world({ comments: [recordComment(HEAD, RECORD)], commentsReadFails: true }),
      SECURITY,
    ),
  )
  assert.notEqual(unreadable.verdict, 'pass', 'an unreadable comment read never passes')
})

test('judge: a recorded human reason outside the waiver still parks', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const w = approving(
    world({ diff: ['web/a.tsx'], baseConfig, comments: [recordComment(HEAD, RECORD)] }),
    'human-review:ui',
  )
  const r = await judgeWith(w)
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, SECURITY)
})

test('extensionRecord records only a clean run: no malfunction, finding or wait', () => {
  const agg = (entries, installed = []) => aggregateExtensions(entries, installed)
  const abstained = envelope({ verdict: 'abstain', evidence: [], findings: [] })
  assert.equal(
    extensionRecord(
      agg([
        { extension: EXT.name, result: passResult },
        { extension: OTHER_EXT.name, result: humanResult(SECURITY) },
      ]),
    ),
    RECORD,
  )
  assert.equal(
    extensionRecord(agg([{ extension: EXT.name, result: abstained }])),
    `${EXT.name}:abstain`,
  )
  assert.equal(extensionRecord(agg([{ extension: EXT.name, result: failResult }])), null)
  assert.equal(extensionRecord(agg([{ extension: EXT.name, result: waitResult() }])), null)
  const timedOut = agg([{ extension: EXT.name, optional: true, timedOut: true }])
  assert.equal(extensionRecord(timedOut), `${EXT.name}:malfunction`, 'an optional timeout')
  assert.equal(
    reuseExtensionRecord(parseExtensionRecord(`${EXT.name}:malfunction`), [EXT], [], HUMAN_REASONS),
    null,
    'an approval never settles from a malfunction',
  )
  assert.equal(extensionRecord(agg([], [EXT])), null, 'an installed extension with no result')
  assert.deepEqual(parseExtensionRecord(RECORD), [
    { extension: EXT.name, outcome: 'pass' },
    { extension: OTHER_EXT.name, outcome: SECURITY },
  ])
  for (const bad of ['', 'x', ':pass', 'a:pass,', 'a b:pass', 'a:human-review:nope'])
    assert.equal(parseExtensionRecord(bad), null, bad)
})

test('post --extension-record goes with a human verdict only and must parse', async () => {
  for (const options of [
    { verdict: 'pass', extensionRecord: RECORD },
    { verdict: 'human', reason: SECURITY, extensionRecord: 'not a record' },
  ])
    await assert.rejects(
      post({ pr: 7, head: HEAD, repo: REPO, ...options }, deps(world())),
      UsageError,
    )
  const w = world()
  const dry = await post(
    {
      pr: 7,
      head: HEAD,
      verdict: 'human',
      reason: SECURITY,
      extensionRecord: RECORD,
      repo: REPO,
      dryRun: true,
    },
    deps(w),
  )
  const planned = dry.writes.filter((x) => x.kind === 'pr-comment').map((x) => x.body)
  assert.equal(planned.filter((b) => b.endsWith(extensionRecordMarker(HEAD, RECORD))).length, 1)
  const recordComment = planned.find((b) => b.endsWith(extensionRecordMarker(HEAD, RECORD)))
  assert.equal(recordComment.split('\n')[0], parkVerdict([SECURITY], { label: dry.label }).sentence)
  assert.ok(recordComment.includes(`The checks on \`${HEAD.slice(0, 12)}\` passed.`))
  assert.equal(w.mutating().length, 0, 'a dry run plans the record and posts nothing')
})

test('judge: a malfunction parks with the path codes and extension reasons in one status', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const dir = tmp()
  try {
    const crashed = jsonFile(dir, 'c.json', [{ extension: EXT.name, crashed: true }])
    const r1 = await judge(
      { pr: 7, repo: REPO, extensionResults: crashed },
      deps(world({ diff: ['web/a.tsx'], baseConfig, statuses: rerunsSpent() }), {
        discover: () => ({ extensions: [EXT] }),
      }),
    )
    assert.equal(r1.verdict, 'human')
    assert.equal(r1.reason, 'extension-failed,human-review:ui')
    assert.deepEqual(r1.reasons, ['extension-failed', 'human-review:ui'])
    assert.deepEqual(
      r1.notes.map((n) => n.trigger),
      ['extension-failed'],
    )

    const mixed = jsonFile(dir, 'm.json', [
      { extension: EXT.name, crashed: true },
      { extension: OTHER_EXT.name, result: humanResult('human-review:security') },
    ])
    const r2 = await judge(
      { pr: 7, repo: REPO, extensionResults: mixed },
      deps(world({ diff: ['web/a.tsx'], baseConfig, statuses: rerunsSpent() }), {
        discover: discoverBoth,
      }),
    )
    assert.equal(r2.reason, 'extension-failed,human-review:security,human-review:ui')

    // The approval of that park waives the whole set and passes.
    const approved = await judge(
      { pr: 7, repo: REPO, extensionResults: mixed, waive: r2.reason },
      deps(approving(world({ diff: ['web/a.tsx'], baseConfig }), r2.reason), {
        discover: discoverBoth,
      }),
    )
    assert.equal(approved.verdict, 'pass')
    assert.equal(approved.reason, 'approved')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: an extension-failed waiver ignores malfunctions but keeps what ran', async () => {
  const dir = tmp()
  try {
    const human = jsonFile(dir, 'h.json', [
      { extension: EXT.name, crashed: true },
      { extension: OTHER_EXT.name, result: humanResult('human-review:security') },
    ])
    const r1 = await judge(
      { pr: 7, repo: REPO, extensionResults: human, waive: 'extension-failed' },
      deps(approving(world(), 'extension-failed'), { discover: discoverBoth }),
    )
    assert.equal(r1.verdict, 'human')
    assert.equal(r1.reason, 'human-review:security')
    assert.deepEqual(r1.notes, [])

    const fail = jsonFile(dir, 'f.json', [
      { extension: EXT.name, result: failResult },
      { extension: OTHER_EXT.name, crashed: true },
    ])
    const r2 = await judge(
      { pr: 7, repo: REPO, extensionResults: fail, waive: 'extension-failed' },
      deps(approving(world(), 'extension-failed'), { discover: discoverBoth }),
    )
    assert.equal(r2.verdict, 'defect')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: no-receipt still parks with the path codes and never asks for extensions', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(humanWorld({ statuses: [], diff: ['web/a.tsx'], baseConfig }), {
      discover: () => ({ extensions: [EXT] }),
    }),
  )
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'no-receipt,human-review:ui')
  assert.equal(r.extensionEnvelope, undefined)
})

// BOS-1484: an extension's zero-token applicability script (`applies`). Exit 10 means does not
// apply; every other outcome applies.
const GATED = { name: 'boss-verify-gated', order: 30, applies: 'scripts/verify-applies.mjs' }
const exited = (exit) =>
  exit === 0
    ? { ok: true, exit: 0, output: '' }
    : { ok: false, error: exit === null ? 'ETIMEDOUT' : `exit-${exit}`, exit, output: '' }
// Routes applicability-script runs (the node binary with a script argument) to `scripts`, a map of
// script path → reader result or function of the stdin input; every other read goes to the world.
function withApplies(w, scripts) {
  const runs = []
  const read = (command, args, opts = {}) => {
    const script = String(args[0] ?? '').startsWith(`${TRUSTED}/`)
      ? args[0].slice(TRUSTED.length + 1)
      : null
    if (command === process.execPath && args.length === 1 && script in scripts) {
      runs.push({ script, path: args[0], input: opts.input })
      const outcome = scripts[script]
      return typeof outcome === 'function' ? outcome(opts.input) : outcome
    }
    return w.read(command, args, opts)
  }
  return { read, runs }
}

test('judge: an extension whose check exits 10 is not dispatched and a green head passes', async () => {
  const w = world()
  const gated = withApplies(w, { [GATED.applies]: exited(10) })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, { read: gated.read, discover: () => ({ extensions: [GATED] }) }),
  )
  assert.equal(r.verdict, 'pass')
  assert.equal(r.extensionEnvelope, undefined)
  assert.deepEqual(r.facts.extensionsInstalled, [GATED.name])
  assert.deepEqual(r.facts.extensionsApplicable, [])
  assert.deepEqual(r.facts.extensionsNotApplicable, [GATED.name])
  assert.equal(gated.runs.length, 1)
  assert.equal(w.mutating().length, 0)
  assert.equal('notApplicableNotes' in r, false, 'a note-less skip adds no note')
})

test('judge: a not-applicable check that prints a note exposes it beside the split', async () => {
  const w = world()
  const noted = { ...exited(10), output: 'probing…\n{"note":"x: not applicable"}' }
  const gated = withApplies(w, { [GATED.applies]: noted })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, { read: gated.read, discover: () => ({ extensions: [GATED] }) }),
  )
  assert.equal(r.verdict, 'pass')
  assert.deepEqual(r.notApplicableNotes, [{ extension: GATED.name, note: 'x: not applicable' }])
  assert.deepEqual(r.facts.extensionsNotApplicable, [GATED.name])
  assert.deepEqual(r.facts.extensionsApplicable, [])
  const w2 = world()
  const applies = withApplies(w2, {
    [GATED.applies]: { ...exited(0), output: '{"note":"ignored"}' },
  })
  const ran = await judge(
    { pr: 7, repo: REPO },
    deps(w2, { read: applies.read, discover: () => ({ extensions: [GATED] }) }),
  )
  assert.equal(ran.verdict, 'extensions-required')
  assert.equal('notApplicableNotes' in ran, false, 'an applying check never records a note')
})

test('judge: every check outcome but exit 10 dispatches, and no applies always dispatches', async () => {
  for (const [label, outcome] of [
    ['exit 0', exited(0)],
    ['exit 1 (an uncaught throw)', exited(1)],
    ['exit 2', exited(2)],
    ['a timeout', exited(null)],
  ]) {
    const w = world()
    const gated = withApplies(w, { [GATED.applies]: outcome })
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(w, { read: gated.read, discover: () => ({ extensions: [GATED, EXT] }) }),
    )
    assert.equal(r.verdict, 'extensions-required', label)
    assert.deepEqual(r.facts.extensionsApplicable, [GATED.name, EXT.name], label)
    assert.deepEqual(r.facts.extensionsNotApplicable, [], label)
    assert.equal(gated.runs.length, 1, `${label}: only the declared check runs`)
  }
})

test('judge runs real applicability scripts from the repo root with the envelope on stdin', async () => {
  const dir = tmp()
  try {
    mkdirSync(join(dir, 'scripts'))
    const script = (name, body) => writeFileSync(join(dir, 'scripts', name), body)
    // Applies only when the PR touches web/: reads the envelope's changedPaths from stdin.
    script(
      'web-only.mjs',
      [
        "import { readFileSync } from 'node:fs'",
        "const envelope = JSON.parse(readFileSync(0, 'utf8'))",
        "process.exit(envelope.changedPaths.some((p) => p.startsWith('web/')) ? 0 : 10)",
      ].join('\n'),
    )
    script('throws.mjs', "throw new Error('broken check')\n")
    script('two.mjs', 'process.exit(2)\n')
    const real = commandReader({ cwd: dir })
    const ext = (name, applies) => ({ name, order: 10, applies })
    const extensions = [
      ext('boss-verify-web', 'scripts/web-only.mjs'),
      ext('boss-verify-throws', 'scripts/throws.mjs'),
      ext('boss-verify-two', 'scripts/two.mjs'),
      ext('boss-verify-missing', 'scripts/absent.mjs'),
    ]
    const run = async (diff) => {
      const w = world({ diff })
      const read = (command, args, opts) =>
        command === process.execPath ? real(command, args, opts) : w.read(command, args, opts)
      return judge(
        { pr: 7, repo: REPO },
        deps(w, {
          read,
          cwd: dir,
          trustedTree: () => ({ ok: true, root: dir }),
          discover: () => ({ extensions }),
        }),
      )
    }
    const backend = await run(['src/a.go'])
    assert.equal(backend.verdict, 'extensions-required')
    assert.deepEqual(backend.facts.extensionsNotApplicable, ['boss-verify-web'])
    assert.deepEqual(backend.facts.extensionsApplicable, [
      'boss-verify-throws',
      'boss-verify-two',
      'boss-verify-missing',
    ])
    const web = await run(['web/a.tsx'])
    assert.deepEqual(web.facts.extensionsNotApplicable, [])
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge hands the check the same envelope it would give the extension', async () => {
  const w = world({ diff: ['web/a.tsx', 'src/a.go'] })
  const gated = withApplies(w, { [GATED.applies]: exited(0) })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, { read: gated.read, discover: () => ({ extensions: [GATED] }) }),
  )
  assert.equal(r.verdict, 'extensions-required')
  const input = JSON.parse(gated.runs[0].input)
  assert.deepEqual(input, r.extensionEnvelope)
  assert.deepEqual(input.changedPaths, ['web/a.tsx', 'src/a.go'])
})

test('judge: a re-judge with only the applicable results never counts a skipped one as crashed', async () => {
  const dir = tmp()
  try {
    const discover = () => ({ extensions: [GATED, EXT] })
    const onlyApplicable = jsonFile(dir, 'r.json', [{ extension: EXT.name, result: passResult }])
    const w = world()
    const gated = withApplies(w, { [GATED.applies]: exited(10) })
    const r = await judge(
      { pr: 7, repo: REPO, extensionResults: onlyApplicable },
      deps(w, { read: gated.read, discover }),
    )
    assert.equal(r.verdict, 'pass')
    assert.equal(gated.runs.length, 1, 'applicability is recomputed on a re-judge')
    assert.equal(diffReads(w), 1, 'a declared check needs the diff even with results')

    // A result from an extension that does not apply is not judged at all.
    const extra = jsonFile(dir, 'x.json', [
      { extension: EXT.name, result: passResult },
      { extension: GATED.name, crashed: true },
    ])
    const w2 = world()
    const gated2 = withApplies(w2, { [GATED.applies]: exited(10) })
    const r2 = await judge(
      { pr: 7, repo: REPO, extensionResults: extra },
      deps(w2, { read: gated2.read, discover }),
    )
    assert.equal(r2.verdict, 'pass')

    // An unreadable diff waits rather than guessing applicability.
    const w3 = world({ diff: null })
    const r3 = await judge(
      { pr: 7, repo: REPO, extensionResults: onlyApplicable },
      deps(w3, { read: withApplies(w3, {}).read, discover }),
    )
    assert.equal(r3.verdict, 'human')
    assert.equal(r3.reason, 'cannot-assess')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: changing a declared applicability script is a policy-surface hit under a policy', async () => {
  const discover = () => ({ extensions: [GATED] })
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const w = world({ diff: [GATED.applies], baseConfig })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, { read: withApplies(w, { [GATED.applies]: exited(10) }).read, discover }),
  )
  assert.equal(r.facts.policySurfaceHit, true)
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'human-review:asks')

  // Merge rules alone make the policy one a PR could weaken; with neither globs nor rules the hit
  // costs nothing beyond the default human merge.
  for (const [config, hit, reason] of [
    [policyText({}), true, 'human-review:asks'],
    [JSON.stringify({ verifyDefaults: {} }), false, 'human-merge'],
  ]) {
    const other = world({ diff: [GATED.applies], baseConfig: config })
    const r2 = await judge(
      { pr: 7, repo: REPO },
      deps(other, { read: withApplies(other, { [GATED.applies]: exited(10) }).read, discover }),
    )
    assert.equal(r2.facts.policySurfaceHit, hit, config)
    assert.deepEqual([r2.verdict, r2.reason], ['human', reason], config)
  }

  assert.deepEqual(
    policySurfaceHits(['scripts/verify-applies.mjs', './scripts/verify-applies.mjs', 'x.mjs'], {
      extensionRoots: ['.claude/skills'],
      appliesScripts: ['scripts/verify-applies.mjs'],
    }),
    ['scripts/verify-applies.mjs', './scripts/verify-applies.mjs'],
  )
})

test('judge --waive lifts only that code and still refuses on red CI', async () => {
  const none = humanWorld({ statuses: [] })
  const r1 = await judge(
    { pr: 7, repo: REPO, waive: 'no-receipt' },
    deps(approving(none, 'no-receipt')),
  )
  assert.equal(r1.verdict, 'pass')
  assert.equal(r1.reason, 'approved')

  const two = humanWorld({ statuses: [], pr: { body: PARTIAL_BODY } })
  const r2 = await judge(
    { pr: 7, repo: REPO, waive: 'no-receipt' },
    deps(approving(two, 'no-receipt')),
  )
  assert.equal(r2.verdict, 'human')
  assert.equal(r2.reason, 'partial-build', 'only the waived code is lifted')

  const red = humanWorld({
    statuses: [],
    pr: { statusCheckRollup: [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }] },
  })
  const r3 = await judge(
    { pr: 7, repo: REPO, waive: 'no-receipt' },
    deps(approving(red, 'no-receipt')),
  )
  assert.equal(r3.verdict, 'blocked')
  assert.equal(r3.blockers[0].kind, 'check')

  await assert.rejects(
    judge({ pr: 7, repo: REPO, waive: 'ci-not-settled' }, deps(humanWorld())),
    UsageError,
  )
})

// ---------------------------------------------------------------------------
// Approval anchor.

test('judge with no policy and no extensions reads no anchor, compare or diff', async () => {
  const w = world({ graphql: approvedAt(ANCHOR) })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'pass')
  assert.equal(w.graphqlReads().length, 1)
  assert.equal(w.compareReads().length, 1)
  assert.equal(diffReads(w), 1)

  // A second-pass judge carrying extension results consumes no range either.
  const dir = tmp()
  try {
    const results = jsonFile(dir, 'r.json', [{ extension: EXT.name, result: passResult }])
    const second = world({ graphql: approvedAt(ANCHOR) })
    const r2 = await judge(
      { pr: 7, repo: REPO, extensionResults: results },
      deps(second, { discover: () => ({ extensions: [EXT] }) }),
    )
    assert.equal(r2.verdict, 'pass')
    assert.equal(second.graphqlReads().length, 1)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

// ---------------------------------------------------------------------------
// The PR-level delta since the approval anchor.

const cfile = (filename, patch, extra = {}) => ({
  filename,
  status: 'modified',
  sha: `${filename}-blob`,
  ...(patch === undefined ? {} : { patch }),
  ...extra,
})
const UI_PATCH = '@@ -1,2 +1,3 @@ export function App() {\n   return x\n+  // tweak'
const UI_FILE = cfile('web/a.tsx', UI_PATCH)
const TEST_FILE = cfile('src/a_test.go', '@@ -0,0 +1,2 @@\n+package a\n+// test', {
  status: 'added',
})

const uiPolicy = policyText({ humanReview: { ui: ['web/**'], database: ['migrations/**'] } })
const approvedWorld = (opts = {}) =>
  world({ graphql: approvedAt(ANCHOR), baseConfig: uiPolicy, ...opts })

test('judge after an approval: a tests-only push passes on the delta', async () => {
  const w = approvedWorld({
    diff: ['src/a_test.go', 'web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [UI_FILE, TEST_FILE] },
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'pass')
  assert.deepEqual(r.facts.range, { kind: 'delta', anchorSha: ANCHOR })
  assert.deepEqual(
    r.facts.areas.filter((a) => a.defaultAsk !== 'never'),
    [],
  )
  assert.equal(w.graphqlReads().length, 1)
  assert.equal(w.compareReads().length, 3)
  assert.equal(diffReads(w), 0, 'a resolved delta never reads the full diff')
})

test('judge after an approval: a migration push re-parks database naming the anchor', async () => {
  const migration = cfile('migrations/x.sql', '@@ -0,0 +1 @@\n+create table x;', {
    status: 'added',
  })
  const w = approvedWorld({
    diff: ['migrations/x.sql', 'web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [UI_FILE, migration] },
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'human-review:database')
  assert.ok(r.facts.areas.some((a) => a.paths.includes('migrations/x.sql')))
  assert.deepEqual(r.facts.range, { kind: 'delta', anchorSha: ANCHOR })
})

test('judge after an approval: a rebase over base migrations with unchanged patches passes', async () => {
  // Each compare is three-dot, so the base's own migrations appear on neither side; only the hunk
  // headers moved.
  const rebased = cfile('web/a.tsx', UI_PATCH.replace('@@ -1,2 +1,3 @@', '@@ -7,2 +9,3 @@'))
  const w = approvedWorld({
    diff: ['web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [rebased] },
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'pass')
  assert.deepEqual(r.facts.range, { kind: 'delta', anchorSha: ANCHOR })
})

test('judge preserves an operator approval through a conflict block and context-only rebase', async () => {
  for (const realChange of [false, true]) {
    const rebased = cfile(
      'web/a.tsx',
      UI_PATCH.replace('return x', 'return baseChange') + (realChange ? '\n+ // real change' : ''),
    )
    const w = world({
      graphql: anchorPayload({
        timeline: [commitNode(ANCHOR, verifyCtx('blocked: conflict', iso(1), 'FAILURE'))],
      }),
      baseConfig: policyText({ alwaysHumanPaths: ['web/**'], humanReview: { ui: ['web/**'] } }),
      comments: [
        operatorComment(approveMarker(ANCHOR, ['always-human-path', 'human-review:ui']), {
          msAgo: 60000,
        }),
      ],
      diff: ['web/a.tsx'],
      compare: { [ANCHOR]: [UI_FILE], [HEAD]: [rebased], [`${ANCHOR}...${HEAD}`]: [rebased] },
    })
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.equal(r.verdict, realChange ? 'human' : 'pass')
    assert.deepEqual(r.facts.range, { kind: 'delta', anchorSha: ANCHOR })
    if (realChange) assert.match(r.reason, /always-human-path|human-review:ui/)
  }
})

test('judge after an approval: a .boss-skills.json push parks every category', async () => {
  const config = cfile('.boss-skills.json', '@@ -1 +1 @@\n-{}\n+{"x":1}')
  const w = approvedWorld({
    diff: ['.boss-skills.json', 'web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [UI_FILE, config] },
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'human-review:asks')
  assert.equal(r.facts.policySurfaceHit, true)
  assert.equal(r.facts.range.kind, 'delta')
})

test('judge: an unresolvable delta falls back to the full range and re-parks with a reason', async () => {
  const many = Array.from({ length: 300 }, (_, i) => cfile(`src/f${i}.go`, '@@ -1 +1 @@\n+x'))
  for (const [label, compare, why] of [
    ['compare at A fails', { [HEAD]: [UI_FILE, TEST_FILE] }, 'compare-unreadable'],
    ['compare at head fails', { [ANCHOR]: [UI_FILE] }, 'compare-unreadable'],
    [
      'files is not an array',
      { [ANCHOR]: { files: null }, [HEAD]: [UI_FILE] },
      'compare-unreadable',
    ],
    ['A reaches the file cap', { [ANCHOR]: many, [HEAD]: [UI_FILE] }, 'compare-file-cap'],
    ['head reaches the file cap', { [ANCHOR]: [UI_FILE], [HEAD]: many }, 'compare-file-cap'],
  ]) {
    const w = approvedWorld({ diff: ['src/a_test.go', 'web/a.tsx'], compare })
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.equal(r.verdict, 'human', label)
    assert.equal(r.reason, 'human-review:ui', label)
    assert.deepEqual(r.facts.range, { kind: 'full', anchorSha: ANCHOR, why }, label)
    assert.equal(diffReads(w), 1, label)
  }
})

test('judge: a sent-back head never anchors the delta, so its waived paths are judged again', async () => {
  // A passed under a waiver, then the operator sent it back; B is a tests-only push.
  const sentBack = approvedWorld({
    diff: ['src/a_test.go', 'web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [UI_FILE, TEST_FILE] },
    comments: [operatorComment(sendBackMarker(ANCHOR))],
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(sentBack))
  assert.deepEqual([r.verdict, r.reason], ['human', 'human-review:ui'])
  assert.deepEqual(r.facts.range, { kind: 'full', anchorSha: null, why: 'no-anchor' })

  // Re-approved after the send-back, it anchors again; unreadable send-backs anchor nothing.
  const reapproved = approvedWorld({
    diff: ['src/a_test.go', 'web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [UI_FILE, TEST_FILE] },
    comments: [
      operatorComment(sendBackMarker(ANCHOR), { msAgo: 120_000 }),
      operatorComment(approveMarker(ANCHOR, ['human-review:ui']), { msAgo: 60_000 }),
    ],
  })
  assert.deepEqual((await judge({ pr: 7, repo: REPO }, deps(reapproved))).facts.range, {
    kind: 'delta',
    anchorSha: ANCHOR,
  })
  const blind = approvedWorld({
    diff: ['src/a_test.go', 'web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [UI_FILE, TEST_FILE] },
    commentsReadFails: true,
  })
  const b = await judge({ pr: 7, repo: REPO }, deps(blind))
  assert.deepEqual(b.facts.range, { kind: 'full', anchorSha: null, why: 'comments-unreadable' })
  assert.equal(b.verdict, 'wait')
  assert.equal(b.reason, 'approval-unreadable')

  const revoked = (sha) => sha === ANCHOR
  assert.deepEqual(resolveApprovalAnchor(approvedAt(ANCHOR), { revoked }), {
    sha: null,
    why: 'no-anchor',
  })
})

test('judge: no anchor or an unreadable anchor judges the full range', async () => {
  for (const [graphql, why] of [
    [anchorPayload(), 'no-anchor'],
    [null, 'anchor-unreadable'],
    [{ errors: [{ message: 'x' }] }, 'anchor-unreadable'],
  ]) {
    const w = world({ graphql, baseConfig: uiPolicy, diff: ['web/a.tsx'] })
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.equal(r.reason, 'human-review:ui', why)
    assert.deepEqual(r.facts.range, { kind: 'full', anchorSha: null, why })
    assert.equal(w.compareReads().length, 0, why)
  }
})

test('judge: an anchor on the head itself is an empty delta with no compare reads', async () => {
  const w = humanWorld({ graphql: approvedAt(HEAD), baseConfig: uiPolicy, diff: ['web/a.tsx'] })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'pass')
  assert.deepEqual(r.facts.range, { kind: 'delta', anchorSha: HEAD })
  assert.equal(w.compareReads().length, 0)
  assert.equal(diffReads(w), 0)
  // PR-state codes are still judged on the head.
  const noReceipt = humanWorld({
    graphql: approvedAt(HEAD),
    baseConfig: uiPolicy,
    statuses: [],
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(noReceipt))).reason, 'no-receipt')
})

test('judge with nothing consuming a range records facts.range null', async () => {
  const w = world({ graphql: approvedAt(ANCHOR) })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.facts.range.kind, 'full')
  assert.equal(w.graphqlReads().length, 1)
})

test('judge after an approval hands extensions only the delta, marked range delta', async () => {
  const w = world({
    graphql: approvedAt(ANCHOR),
    diff: ['src/a_test.go', 'web/a.tsx'],
    compare: { [ANCHOR]: [UI_FILE], [HEAD]: [UI_FILE, TEST_FILE] },
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w, { discover: () => ({ extensions: [EXT] }) }))
  assert.equal(r.verdict, 'extensions-required')
  assert.deepEqual(r.extensionEnvelope.changedPaths, ['src/a_test.go'])
  assert.deepEqual(r.extensionEnvelope.range, { kind: 'delta', anchorSha: ANCHOR })
  assert.equal(diffReads(w), 0)

  // With no anchor the envelope carries the full diff and a null anchor.
  const full = world()
  const r2 = await judge(
    { pr: 7, repo: REPO },
    deps(full, { discover: () => ({ extensions: [EXT] }) }),
  )
  assert.deepEqual(r2.extensionEnvelope.changedPaths, ['src/a.go'])
  assert.deepEqual(r2.extensionEnvelope.range, { kind: 'full', anchorSha: null })
})

// ---------------------------------------------------------------------------
// policy: the never-writing glob check.

test('policy verb prints unmatched globs as warnings and exits 0; an invalid config throws', async () => {
  const calls = []
  const read = (command, args) => {
    calls.push({ command, args })
    if (command === 'git' && args[0] === 'ls-files')
      return { ok: true, output: ['web/App.tsx', 'migrations/001.sql', ''].join('\0'), exit: 0 }
    return { ok: false, error: 'unexpected', exit: 1, output: '' }
  }
  const config = {
    verifyDefaults: {
      alwaysHumanPaths: ['migrations/**'],
      humanReview: { ui: ['web/**/*.tsx', 'web/**/*.vue'] },
    },
  }
  const r = await main(['policy'], { read, loadConfig: () => config })
  assert.deepEqual(r.policy, {
    review: (await import('./verify-review-policy.mjs')).reviewPolicyFromBlock(
      config.verifyDefaults,
    ),
    alwaysHumanPaths: ['migrations/**'],
    humanReview: { database: [], security: [], ui: ['web/**/*.tsx', 'web/**/*.vue'] },
  })
  assert.deepEqual(r.warnings, [{ list: 'humanReview.ui', glob: 'web/**/*.vue' }])
  assert.deepEqual(calls[0], { command: 'git', args: ['ls-files', '-z'] })
  assert.equal(
    calls.filter((c) => c.command === 'gh').length,
    0,
    'the policy verb never touches the forge',
  )

  const invalid = main(['policy'], {
    read,
    loadConfig: () => {
      throw new Error('verifyDefaults.humanReview.uii is unknown')
    },
  })
  await assert.rejects(invalid, (err) => !(err instanceof UsageError) && /uii/.test(err.message))
  await assert.rejects(main(['policy', '--pr', '7'], { read }), UsageError)
})

// ---------------------------------------------------------------------------
// post: claims.

for (const state of ['MERGED', 'CLOSED']) {
  test(`post claim refuses a ${state} PR without writing`, async () => {
    const w = world({ pr: { state } })
    const r = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(w))
    assert.deepEqual([r.won, r.reason], [false, 'pr-not-open'])
    assert.equal(w.mutating().length, 0)
  })
}

test('post claim refuses an unreadable PR without writing', async () => {
  const w = world()
  w.pr = null
  const r = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(w))
  assert.deepEqual([r.won, r.reason], [false, 'pr-unreadable'])
  assert.equal(w.mutating().length, 0)
})

test('post claim posts a verifying status, reads it back and wins', async () => {
  const w = world()
  const r = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(w))
  assert.equal(r.won, true)
  assert.equal(r.token, 'feedf00d')
  assert.deepEqual(w.statusPosts(), [
    { state: 'pending', description: 'verifying… feedf00d', target: undefined },
  ])
  assert.equal(w.notes().length, 0)
})

// A trial never posts a failure, so one on the head is base policy's. A trial park over it would turn
// the required check green on a head base policy rejected.
test('a trial session neither claims nor parks a head base policy failed; an ordinary run still claims it', async () => {
  const failed = () =>
    world({
      statuses: [
        { context: 'boss/verify', state: 'failure', description: 'defect: 2 finding(s)' },
        receipt(),
      ],
    })
  const w = failed()
  const d = deps(w, { sessionId: 'sess-trial', runDir: null })
  const read = d.read
  d.read = (command, args, ...rest) => {
    if (command === 'boss' && args[0] === 'show') {
      const payload = { session: { is_verify_only: true, policy_ref: 'config/trial' } }
      return { ok: true, exit: 0, payload, output: JSON.stringify(payload) }
    }
    if (command === 'git' && args[0] === 'ls-remote')
      return { ok: true, exit: 0, output: `${'1'.repeat(40)}\trefs/heads/config/trial\n` }
    return read(command, args, ...rest)
  }
  const trial = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, d)
  assert.deepEqual([trial.won, trial.reason], [false, 'base-failure-standing'])
  // The judge turns every trial verdict into a park, which the skill posts without a claim.
  const park = { pr: 7, head: HEAD, verdict: 'human', reason: 'human-merge', repo: REPO }
  const parked = await post(park, d)
  assert.deepEqual([parked.posted, parked.reason], [false, 'base-failure-standing'])
  assert.equal(w.mutating().length, 0)
  // A session that cannot say whether it is a trial never claims, or the guard above could not run.
  const unknown = failed()
  const u = deps(unknown, { sessionId: 'sess-trial', runDir: null })
  const plainRead = u.read
  u.read = (command, args, ...rest) =>
    command === 'boss' ? { ok: false, exit: 1, output: '' } : plainRead(command, args, ...rest)
  const blind = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, u)
  assert.deepEqual([blind.won, blind.reason], [false, 'policy-ref-unreadable'])
  assert.equal(unknown.mutating().length, 0)
  const plain = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(failed()))
  assert.equal(plain.won, true)
})

test('post claim loses to a later token, and a lost claim abandons the terminal post', async () => {
  const w = world({ race: 'cafe0001' })
  const r = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(w))
  assert.equal(r.won, false)

  const before = w.statusPosts().length
  const p = await post(
    { pr: 7, head: HEAD, verdict: 'pass', token: 'feedf00d', repo: REPO },
    deps(w),
  )
  assert.equal(p.abandoned, 'claim-lost')
  assert.equal(w.statusPosts().length, before, 'an abandoned run posts nothing')
})

test('post claim --release re-posts the park beneath only its own claim', async () => {
  const park = {
    context: 'boss/verify',
    state: 'success',
    description: 'needs human: human-review:ui',
    target_url: 'https://github.com/o/r/pull/7#issuecomment-1',
    updated_at: iso(60_000),
  }
  const claim = (token) => ({
    context: 'boss/verify',
    state: 'pending',
    description: `verifying… ${token}`,
    updated_at: iso(1000),
  })
  const release = (statuses) => {
    const w = world({ statuses: [...statuses, receipt()] })
    const opts = { pr: 7, head: HEAD, verdict: 'claim', release: true, token: 'feedf00d' }
    return post({ ...opts, repo: REPO }, deps(w)).then((r) => [r, w.statusPosts()])
  }
  const [mine, posted] = await release([claim('feedf00d'), park])
  assert.equal(mine.released, true)
  assert.deepEqual(posted, [
    { state: 'success', description: park.description, target: park.target_url },
  ])
  const [foreign, none] = await release([claim('cafe0001'), park])
  assert.deepEqual([foreign.released, foreign.reason, none], [false, 'not-mine', []])
  const [bare, kept] = await release([claim('feedf00d')])
  assert.deepEqual(
    [bare.released, kept],
    [true, [{ state: 'pending', description: 'waiting: dispatch-unknown', target: undefined }]],
  )
  await assert.rejects(
    post({ pr: 7, head: HEAD, verdict: 'claim', release: true, repo: REPO }, deps(world())),
    UsageError,
  )
})

test('post claim --heartbeat re-posts only its own claim and reports a lost one', async () => {
  const claim = (token, msAgo) => ({
    context: 'boss/verify',
    state: 'pending',
    description: `verifying… ${token}`,
    updated_at: iso(msAgo),
  })
  const beat = async (statuses) => {
    const w = world({ statuses: [...statuses, receipt()] })
    const opts = { pr: 7, head: HEAD, verdict: 'claim', heartbeat: true, token: 'feedf00d' }
    return [await post({ ...opts, repo: REPO }, deps(w)), w.statusPosts()]
  }
  // Older than the stale window: still this run's own claim, so the beat renews it.
  const [mine, renewed] = await beat([claim('feedf00d', 40 * 60_000)])
  assert.deepEqual([mine.won, mine.refreshed], [true, true])
  assert.deepEqual(renewed, [
    { state: 'pending', description: 'verifying… feedf00d', target: undefined },
  ])
  const [taken, none] = await beat([claim('cafe0001', 1000)])
  assert.deepEqual([taken.won, taken.reason, none], [false, 'claim-lost', []])
  const [settled, kept] = await beat([
    { context: 'boss/verify', state: 'success', description: 'verified', updated_at: iso(1000) },
  ])
  assert.deepEqual([settled.won, settled.reason, kept], [false, 'claim-lost', []])
  // A dry run never posted its claim: the head's park still stands, and the beat holds.
  const dry = async (statuses) => {
    const w = world({ statuses: [...statuses, receipt()] })
    const opts = { pr: 7, head: HEAD, verdict: 'claim', heartbeat: true, token: 'feedf00d' }
    return [await post({ ...opts, repo: REPO, dryRun: true }, deps(w)), w.statusPosts()]
  }
  const parked = { context: 'boss/verify', state: 'pending', description: 'waiting: ci' }
  const [held, unposted] = await dry([{ ...parked, updated_at: iso(1000) }])
  assert.deepEqual([held.won, held.dryRun, unposted], [true, true, []])
  const [peer] = await dry([claim('cafe0001', 1000)])
  assert.deepEqual([peer.won, peer.reason], [false, 'claim-lost'])
  await assert.rejects(
    post({ pr: 7, head: HEAD, verdict: 'claim', heartbeat: true, repo: REPO }, deps(world())),
    UsageError,
  )
})

test('post claim takes over a stale claim with a note but not a fresh foreign one', async () => {
  const stale = world({
    statuses: [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'verifying… 0ld0ld00',
        updated_at: iso(CLAIM_STALE_AFTER_MS + 60_000),
      },
      receipt(),
    ],
  })
  const r1 = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(stale))
  assert.equal(r1.won, true)
  assert.equal(stale.notes().length, 1)
  const noteArgs = stale.notes()[0].args
  assert.ok(noteArgs.includes('--idempotency-key'))
  assert.equal(
    noteArgs[noteArgs.indexOf('--idempotency-key') + 1],
    `verify:stale-claim-taken-over:7:${HEAD.slice(0, 12)}`,
  )
  assert.equal(noteArgs.at(-2), '--', 'the body follows -- so a leading -- is never a flag')

  const fresh = world({
    statuses: [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'verifying… 0ld0ld00',
        updated_at: iso(60_000),
      },
      receipt(),
    ],
  })
  const r2 = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(fresh))
  assert.equal(r2.won, false)
  assert.equal(r2.reason, 'claim-held')
  assert.equal(fresh.mutating().length, 0)
})

const staleHolderWorld = (updatedAt = iso(41 * 60_000)) =>
  world({
    statuses: [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'verifying… 0ld0ld00',
        updated_at: updatedAt,
      },
      receipt(),
    ],
  })

test('claim takeover attributes the stale holder and dispatch without changing the note key', async () => {
  const claimHolders = memoryClaimHolders()
  claimHolders.merge(
    '0ld0ld00',
    {
      session: 'session-old',
      chat: 'chat-old',
      route: 'existing-verify-chat',
      outcome: 'dispatched',
    },
    NOW,
  )
  const w = staleHolderWorld()
  const r = await post(
    { pr: 7, head: HEAD, verdict: 'claim', repo: REPO },
    deps(w, { claimHolders }),
  )
  assert.equal(r.won, true)
  const body = w.notes()[0].args.at(-1)
  assert.ok(body.startsWith('took over a stale verify claim 0ld0ld00 on PR #7'))
  for (const fact of ['41m', 'session-old', 'chat-old', 'dispatched', 'existing-verify-chat'])
    assert.ok(body.includes(fact), fact)
  assert.equal(w.notes().length, 1)
})

test('claim takeover names missing holder and invalid age, surviving throwing stores', async () => {
  for (const claimHolders of [
    memoryClaimHolders(),
    {
      get() {
        throw Error('read')
      },
      merge() {
        throw Error('write')
      },
    },
  ]) {
    const w = staleHolderWorld('invalid')
    const r = await post(
      { pr: 7, head: HEAD, verdict: 'claim', repo: REPO },
      deps(w, { claimHolders }),
    )
    assert.equal(r.won, true)
    assert.match(w.notes()[0].args.at(-1), /age unknown/)
    assert.match(w.notes()[0].args.at(-1), /unrecorded/)
  }
})

test('only a won non-dry claim records its session and chat', async () => {
  const env = { BOSS_SESSION_ID: 'session-new', BOSS_AGENT_SESSION_ID: 'chat-new' }
  const claimHolders = memoryClaimHolders()
  const w = world()
  await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(w, { claimHolders, env }))
  const stored = claimHolders.get('feedf00d')
  assert.equal(stored.pr, 7)
  assert.equal(stored.head, HEAD)
  assert.equal(stored.claimedAt, NOW)
  assert.equal(stored.session, env.BOSS_SESSION_ID)
  assert.equal(stored.chat, env.BOSS_AGENT_SESSION_ID)
  for (const [options, w] of [
    [{ dryRun: true }, world()],
    [{}, world({ race: 'cafe0001' })],
    [
      {},
      world({
        statuses: [
          {
            context: 'boss/verify',
            state: 'pending',
            description: 'verifying… other',
            updated_at: iso(1000),
          },
        ],
      }),
    ],
  ]) {
    const store = memoryClaimHolders()
    await post(
      { pr: 7, head: HEAD, verdict: 'claim', repo: REPO, ...options },
      deps(w, { claimHolders: store, env }),
    )
    assert.equal(store.get('feedf00d'), null)
  }
})

// ---------------------------------------------------------------------------
// post: wait and pass.

const waitStatus = (state, description) => ({
  context: 'boss/verify',
  state,
  description,
  updated_at: iso(1000),
})
const waitPost = (w, reason = 'merge-state-unknown', token = 'feedf00d') =>
  post({ pr: 7, head: HEAD, verdict: 'wait', reason, token, repo: REPO }, deps(w))

test('post wait with no status posts waiting; after a claim it replaces it @sessions.AC224101', async () => {
  const w = world()
  const r = await post(
    { pr: 7, head: HEAD, verdict: 'wait', reason: 'ci-not-settled', repo: REPO },
    deps(w),
  )
  assert.equal(r.posted, true)
  assert.deepEqual(w.statusPosts(), [
    { state: 'pending', description: 'waiting: ci-not-settled', target: undefined },
  ])

  const claimed = world({
    statuses: [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'verifying… feedf00d',
        updated_at: iso(1000),
      },
      receipt(),
    ],
  })
  const r2 = await post(
    { pr: 7, head: HEAD, verdict: 'wait', reason: 'ci-not-settled', token: 'feedf00d', repo: REPO },
    deps(claimed),
  )
  assert.equal(r2.posted, true)
  assert.deepEqual(claimed.statusPosts(), [
    { state: 'pending', description: 'waiting: ci-not-settled', target: undefined },
  ])
})

test('post wait updates a different waiting reason and never re-posts an identical one @sessions.AC224101', async () => {
  const other = world({ statuses: [waitStatus('pending', 'waiting: ci-not-settled'), receipt()] })
  const r = await waitPost(other)
  assert.equal(r.posted, true)
  assert.deepEqual(other.statusPosts(), [
    { state: 'pending', description: 'waiting: merge-state-unknown', target: undefined },
  ])

  const same = world({
    statuses: [waitStatus('pending', 'waiting: merge-state-unknown'), receipt()],
  })
  const r2 = await waitPost(same)
  assert.equal(r2.posted, false)
  assert.equal(r2.skipped, 'already-posted')
  assert.equal(same.mutating().length, 0)
})

test('post wait never writes over a verdict, a cannot-assess hold or another run claim @sessions.AC224101', async () => {
  for (const standing of [
    waitStatus('success', 'verified'),
    waitStatus('success', 'needs human: partial-build'),
    waitStatus('failure', 'defect: 2 findings'),
    waitStatus('failure', 'blocked: 1 blocker'),
    waitStatus('error', 'cannot assess: base-ci-unknown'),
  ]) {
    const w = world({ statuses: [standing, receipt()] })
    const r = await waitPost(w)
    assert.equal(r.posted, false, standing.description)
    assert.equal(r.skipped, 'status-standing', standing.description)
    assert.equal(w.mutating().length, 0, standing.description)
  }
  const stale = world({
    statuses: [{ ...waitStatus('pending', 'verifying… 0ther0ne'), updated_at: iso(3_600_000) }],
  })
  assert.equal((await waitPost(stale)).abandoned, 'claim-lost')
  assert.equal(stale.mutating().length, 0)
})

test('post wait for an unreadable base records an evidence-unknown note', async () => {
  const w = world()
  await post({ pr: 7, head: HEAD, verdict: 'wait', reason: 'base-ci-unknown', repo: REPO }, deps(w))
  assert.deepEqual(
    w.statusPosts().map((s) => s.description),
    ['waiting: base-ci-unknown'],
  )
  assert.equal(w.notes().length, 1)
  assert.ok(w.notes()[0].args.includes(`verify:evidence-unknown:7:${HEAD.slice(0, 12)}`))
})

test('post pass writes verified, and verified (approved) under a waiver', async () => {
  const w = world()
  const r = await post({ pr: 7, head: HEAD, verdict: 'pass', repo: REPO }, deps(w))
  assert.equal(r.posted, true)
  const approved = world()
  await post({ pr: 7, head: HEAD, verdict: 'pass', reason: 'approved', repo: REPO }, deps(approved))
  assert.deepEqual(
    [...w.statusPosts(), ...approved.statusPosts()].map((s) => [s.state, s.description]),
    [
      ['success', 'verified'],
      ['success', 'verified (approved)'],
    ],
  )
})

test('post pass lists the After merge items once per head, and they never hold the verdict', async () => {
  const body = `${BODY}\n\n## After merge\n\n- [ ] Observe the nightly run\n`
  const notes = (w) => w.comments.filter((c) => AFTER_MERGE_MARKER.test(c.body.split('\n').at(-1)))
  const pass = (w) => post({ pr: 7, head: HEAD, verdict: 'pass', repo: REPO }, deps(w))
  const verified = (w) => w.statusPosts().map((s) => [s.state, s.description])

  const w = world({ pr: { body } })
  const first = await pass(w)
  assert.deepEqual([first.verdict, first.posted, first.afterMerge], ['pass', true, 'posted'])
  assert.deepEqual(verified(w), [['success', 'verified']])
  assert.equal(notes(w).length, 1)
  assert.ok(notes(w)[0].body.includes('**After merge, check:**\n- Observe the nightly run'))
  const again = await pass(w)
  assert.deepEqual([again.skipped, again.afterMerge], ['already-posted', 'current'])
  assert.equal(w.comments.length, 1, 'the standing note is the only comment')
  w.pr.body = body.replace('nightly run', 'nightly run\n- [ ] Check the dashboard')
  assert.equal((await pass(w)).afterMerge, 'updated')
  assert.equal(notes(w).length, 1)
  assert.ok(notes(w)[0].body.includes('- Check the dashboard'))

  for (const [opts, outcome] of [
    [{ commentWritesFail: true }, 'failed'],
    [{ commentsReadFails: true }, 'unknown'],
  ]) {
    const held = world({ pr: { body }, ...opts })
    const r = await pass(held)
    assert.deepEqual([r.verdict, r.posted, r.afterMerge], ['pass', true, outcome], outcome)
    assert.deepEqual(verified(held), [['success', 'verified']], outcome)
  }

  const plain = world()
  const none = await pass(plain)
  assert.deepEqual([none.posted, 'afterMerge' in none], [true, false])
  assert.equal(
    plain.calls.some((c) => c.args.some((a) => /\/comments/.test(String(a)))),
    true,
    'a pass reads acceptances even without After merge items',
  )
})

// ---------------------------------------------------------------------------
// post: a verdict that parks nothing clears a needs-human label an older head left.

test('post clears a stale needs-human label only once the head stands on a verdict that parks nothing', async () => {
  const dir = tmp()
  try {
    for (const verdict of ['pass', 'defect']) {
      const w = world()
      const adapter = fakeAdapter()
      const r = await post(
        { pr: 7, head: HEAD, verdict, findings: findingsFile(dir), repo: REPO },
        deps(w, { adapter }),
      )
      assert.deepEqual([r.verdict, r.posted, r.staleLabel], [verdict, true, { outcome: 'ok' }])
      assert.deepEqual(
        adapter.writeCalls(),
        [{ issueId: 'BOS-1', removeLabels: ['needs-human'] }],
        verdict,
      )
    }
    const parked = world()
    const parkAdapter = fakeAdapter()
    const park = await post(
      { pr: 7, head: HEAD, verdict: 'human', reason: 'partial-build', repo: REPO },
      deps(parked, { adapter: parkAdapter }),
    )
    assert.equal(park.posted, true)
    assert.equal(park.staleLabel, undefined)
    assert.deepEqual(
      parkAdapter.writeCalls().map((c) => [c.addLabels, c.removeLabels]),
      [[['needs-human'], undefined]],
    )
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('post keeps the needs-human label when the head moved after its verdict', async () => {
  const w = world()
  const read = w.read
  w.read = (command, args, o) => {
    const r = read(command, args, o)
    if (command === 'gh' && args[1] === '--method' && /\/statuses\//.test(args[3]))
      w.pr = prView({ headRefOid: OTHER })
    return r
  }
  const adapter = fakeAdapter()
  const r = await post({ pr: 7, head: HEAD, verdict: 'pass', repo: REPO }, deps(w, { adapter }))
  assert.deepEqual([r.posted, r.staleLabel], [true, { outcome: 'skipped', why: 'head-moved' }])
  assert.deepEqual(adapter.writeCalls(), [])
})

// ---------------------------------------------------------------------------
// post: defect.

function findingsFile(dir) {
  return jsonFile(dir, 'findings.json', [{ title: 'nil deref', file: 'a.go', line: 3 }])
}

test('post defect with auto-repair on: findings comment, then failure targeting it, no tracker writes', async () => {
  const dir = tmp()
  try {
    const w = world()
    const adapter = fakeAdapter({ labels: ['agent-build'] })
    const r = await post(
      { pr: 7, head: HEAD, verdict: 'defect', findings: findingsFile(dir), repo: REPO },
      deps(w, { adapter }),
    )
    assert.equal(r.verdict, 'defect')
    assert.equal(r.draft, 'converted')
    const comment = w.calls.find((c) => c.args[3] === 'repos/o/r/issues/7/comments')
    assert.ok(
      comment.args.some((a) => a.includes(`boss-verify draft ${HEAD}\nboss-verify head ${HEAD}`)),
    )
    assert.equal(r.staleLabel, undefined)
    const order = w
      .mutating()
      .filter((c) => c.command === 'gh')
      .map((c) => c.args[3])
    assert.deepEqual(order, ['repos/o/r/issues/7/comments', `repos/o/r/statuses/${HEAD}`])
    assert.deepEqual(w.statusPosts(), [
      {
        state: 'failure',
        description: 'defect: 1 finding(s)',
        target: `${PR_URL}#issuecomment-99`,
      },
    ])
    assert.equal(adapter.writeCalls().length, 0)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('post defect with auto-repair off or unreadable also parks to a human', async () => {
  const dir = tmp()
  try {
    for (const w of [
      world({ show: { repo_can_auto_repair: false, last_repair: null } }),
      world({ show: { repo_can_auto_repair: null } }),
      world({ show: null }),
      world({ sessions: [] }),
    ]) {
      const adapter = fakeAdapter()
      const r = await post(
        { pr: 7, head: HEAD, verdict: 'defect', findings: findingsFile(dir), repo: REPO },
        deps(w, { adapter }),
      )
      assert.equal(r.verdict, 'defect')
      assert.equal(adapter.writeCalls().length, 1)
      const write = adapter.writeCalls()[0]
      assert.deepEqual(write.addLabels, ['needs-human'])
      assert.equal(write.mentionCreator, true)
      assert.equal(write.marker, verifyMarker(HEAD))
      assert.match(write.comment, /issuecomment-99/)
      assert.deepEqual(w.statusPosts(), [
        {
          state: 'failure',
          description: 'defect: 1 finding(s), needs human',
          target: `${PR_URL}#issuecomment-99`,
        },
      ])
    }
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('post defect after repair is exhausted becomes human repair-exhausted, never failure', async () => {
  const dir = tmp()
  try {
    const w = world({
      show: { repo_can_auto_repair: true, last_repair: { attempt_count: REPAIR_EXHAUSTED_AFTER } },
    })
    const adapter = fakeAdapter()
    const r = await post(
      { pr: 7, head: HEAD, verdict: 'defect', findings: findingsFile(dir), repo: REPO },
      deps(w, { adapter }),
    )
    assert.equal(r.verdict, 'human')
    assert.equal(r.reason, 'repair-exhausted')
    assert.deepEqual(w.statusPosts(), [
      { state: 'success', description: 'needs human: repair-exhausted', target: NOTE_URL },
    ])
    assert.ok(w.statusPosts().every((s) => s.state !== 'failure'))
    assert.equal(adapter.writeCalls().length, 1)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

// ---------------------------------------------------------------------------
// post: human.

test('every human reason posts needs human, adds the label and writes exactly one marked comment', async () => {
  for (const code of HUMAN_REASONS) {
    const w = world()
    const adapter = fakeAdapter()
    const r = await post(
      { pr: 7, head: HEAD, verdict: 'human', reason: code, repo: REPO },
      deps(w, { adapter }),
    )
    assert.equal(r.posted, true, code)
    assert.deepEqual(w.statusPosts(), [
      { state: 'success', description: needsHumanDescription(code, r.label), target: NOTE_URL },
    ])
    const writes = adapter.writeCalls()
    assert.equal(writes.length, 1, code)
    assert.equal(writes[0].issueId, 'BOS-1')
    assert.deepEqual(writes[0].addLabels, ['needs-human'])
    assert.equal(writes[0].mentionCreator, true)
    assert.equal(writes[0].marker, `boss-verify head ${HEAD}`)
    assert.equal(writes[0].comment.split('\n')[0], parkVerdict([code], { label: r.label }).sentence)
    assert.ok(!writes[0].comment.includes(code), `${code} shown to people: ${writes[0].comment}`)
    assert.equal(
      w.notes().length,
      code === 'extension-failed' ? 1 : 0,
      `${code}: only an extension malfunction records a note`,
    )
  }
})

test('post --reason accepts a comma list, normalises its order and names the set', async () => {
  const w = world()
  const adapter = fakeAdapter()
  const r = await post(
    {
      pr: 7,
      head: HEAD,
      verdict: 'human',
      reason: 'human-review:ui,always-human-path',
      repo: REPO,
    },
    deps(w, { adapter }),
  )
  assert.equal(r.posted, true)
  assert.equal(r.reason, 'always-human-path,human-review:ui')
  assert.deepEqual(w.statusPosts(), [
    {
      state: 'success',
      description: needsHumanDescription(r.reason, r.label),
      target: NOTE_URL,
    },
  ])
  assert.equal(
    adapter.writeCalls()[0].comment,
    `Not verified · waiting for you · this PR changes ${r.label}\n\nPR #7 (${PR_URL}).`,
  )

  await assert.rejects(
    post(
      { pr: 7, head: HEAD, verdict: 'human', reason: 'human-review:ui,bogus', repo: REPO },
      deps(world()),
    ),
    UsageError,
  )
})

test('post never writes a human or defect status without its tracker writes', async () => {
  const dir = tmp()
  try {
    for (const adapter of [null, {}, fakeAdapter({ missingKey: true })]) {
      for (const options of [
        { verdict: 'human', reason: 'no-receipt' },
        { verdict: 'defect', findings: findingsFile(dir) },
      ]) {
        const w = world({ show: { repo_can_auto_repair: false } })
        const r = await post({ pr: 7, head: HEAD, repo: REPO, ...options }, deps(w, { adapter }))
        assert.equal(r.trackerWrites, 'unavailable')
        assert.equal(r.posted, false)
        assert.equal(w.mutating().length, 0, 'no status, no PR comment')
        assert.ok(r.writes.some((write) => write.kind === 'tracker'))
      }
    }
    // A cron PR whose body lost its ticket line is not ticketless while a ticket may still stand
    // behind it: its session names one, there is no session row, or the session list cannot be read.
    for (const sessions of [[{ id: 'sess-1', pr_url: PR_URL, tracker_id: 'BOS-1' }], [], null]) {
      const noTicket = world({
        pr: {
          body: BODY.replace(/^Linear issue:.*\n/, ''),
          headRefName: 'cron-build-1',
        },
        sessions,
      })
      const r = await post(
        { pr: 7, head: HEAD, verdict: 'human', reason: 'no-receipt', repo: REPO },
        deps(noTicket),
      )
      assert.equal(r.trackerWrites, 'unavailable')
      assert.equal(noTicket.statusPosts().length, 0)
    }
    // An unclaimed non-cron PR with no ticket line posts with trackerWrites: 'none' by default.
    const unclaimedHuman = world({
      pr: { body: BODY.replace(/^Linear issue:.*\n/, ''), headRefName: 'feature/no-ticket' },
      sessions: [],
    })
    const posted = await post(
      { pr: 7, head: HEAD, verdict: 'human', reason: 'no-receipt', repo: REPO },
      deps(unclaimedHuman, { adapter: fakeAdapter({ tickets: [] }) }),
    )
    assert.equal(posted.trackerWrites, 'none')
    assert.equal(posted.posted, true)
    assert.equal(unclaimedHuman.statusPosts().length, 1)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('post holds the status when the tracker write fails or is indeterminate', async () => {
  for (const outcome of ['failed', 'indeterminate']) {
    const w = world()
    const r = await post(
      { pr: 7, head: HEAD, verdict: 'human', reason: 'no-receipt', repo: REPO },
      deps(w, { adapter: fakeAdapter({ outcome }) }),
    )
    assert.equal(r.trackerWrites, outcome)
    assert.equal(w.statusPosts().length, 0)
  }
})

test('post --dry-run plans every verdict and calls nothing mutating', async () => {
  const dir = tmp()
  try {
    for (const options of [
      { verdict: 'claim' },
      { verdict: 'wait', reason: 'base-ci-unknown' },
      { verdict: 'pass' },
      { verdict: 'defect', findings: findingsFile(dir) },
      { verdict: 'human', reason: 'partial-build' },
    ]) {
      const w = world({ show: { repo_can_auto_repair: false } })
      const adapter = fakeAdapter()
      const r = await post(
        { pr: 7, head: HEAD, repo: REPO, dryRun: true, ...options },
        deps(w, { adapter }),
      )
      assert.equal(r.dryRun, true, options.verdict)
      assert.equal(w.mutating().length, 0, options.verdict)
      assert.equal(adapter.writeCalls().length, 0, options.verdict)
      assert.ok(r.writes.length > 0, `${options.verdict} lists its planned writes`)
    }
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('post rejects malformed input before any read', async () => {
  const w = world()
  for (const options of [
    { verdict: 'pass', head: 'abc' },
    { verdict: 'nope', head: HEAD },
    { verdict: 'human', head: HEAD, reason: 'ci-not-settled' },
    { verdict: 'wait', head: HEAD },
    { verdict: 'defect', head: HEAD, findings: '/nonexistent/findings.json' },
  ]) {
    await assert.rejects(post({ pr: 7, repo: REPO, ...options }, deps(w)), UsageError)
  }
  assert.equal(w.calls.length, 0)
})

test('resolveEffectiveVerdict preserves verdicts and downgrades only exhausted defects', () => {
  for (const [input, expected] of [
    [
      { verdict: 'defect', reason: 'found', repairAttempts: 1, exhaustedAfter: 2 },
      { effective: 'defect', reason: 'found' },
    ],
    [
      { verdict: 'defect', reason: 'found', repairAttempts: 2, exhaustedAfter: 2 },
      { effective: 'human', reason: 'repair-exhausted' },
    ],
    [
      { verdict: 'defect', reason: 'found', repairAttempts: null },
      { effective: 'defect', reason: 'found' },
    ],
    [
      {
        verdict: 'human',
        humanCodes: ['human-review:security', 'human-review:ui'],
        reason: 'ignored',
      },
      { effective: 'human', reason: 'human-review:security,human-review:ui' },
    ],
    [
      { verdict: 'pass', reason: 'approved', repairAttempts: 99 },
      { effective: 'pass', reason: 'approved' },
    ],
    [
      { verdict: 'wait', reason: 'stack-busy' },
      { effective: 'wait', reason: 'stack-busy' },
    ],
  ])
    assert.deepEqual(resolveEffectiveVerdict(input), expected)
})

test('parsePostOptions preserves validation order and every invalid option diagnostic', () => {
  const valid = { verdict: 'pass', head: HEAD }
  for (const [options, message] of [
    [{ verdict: 'invalid', head: 'bad' }, 'post needs --head'],
    [{ verdict: 'invalid' }, 'post --verdict must be'],
    [{ verdict: 'human', reason: 'invalid' }, 'post --verdict human needs --reason'],
    [{ verdict: 'human', reason: HUMAN_REASONS.join(',') }, 'post --reason set is too long'],
    [{ verdict: 'wait' }, 'post --verdict wait needs --reason'],
    [{ extensionRecord: 'bad' }, 'post --extension-record takes'],
    [{ carryRecord: 'bad' }, 'post --carry-record takes'],
    [{ policy: 'bad' }, 'post --policy takes'],
    [{ reviewers: 'alice' }, 'post --reviewers takes'],
    [{ verdict: 'human', reason: 'no-receipt', reviewers: 'not a login' }, 'post --reviewers'],
    [{ verdict: 'human', reason: 'no-receipt', reviewers: ' , ' }, 'post --reviewers'],
    [{ extensionResults: 'bad' }, 'post --extension-results takes'],
    [
      { verdict: 'defect', findings: '/nonexistent/findings.json' },
      'post --verdict defect needs --findings',
    ],
  ])
    assert.throws(
      () => parsePostOptions({ ...valid, ...options }),
      (error) => error instanceof UsageError && error.message.includes(message),
    )
  assert.deepEqual(parsePostOptions({ ...valid, head: HEAD.toUpperCase(), pr: 7, dryRun: true }), {
    verdict: 'pass',
    headSha: HEAD,
    pr: 7,
    dryRun: true,
    humanCodes: null,
    confidence: null,
    record: null,
    judgeRecord: null,
    carryRecord: null,
    extensionResults: undefined,
    findings: [],
    reviewers: null,
  })
})

// ---------------------------------------------------------------------------
// merge.

const verified = () => [
  { context: 'boss/verify', state: 'success', description: 'verified', updated_at: iso(1000) },
  receipt(),
]

test('merge runs the one pinned argv, observes MERGED, then moves the ticket to Done', async () => {
  const w = world({
    statuses: verified(),
    prAfterMerge: prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }),
  })
  const adapter = fakeAdapter()
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w, { adapter }))
  assert.equal(r.merged, true)
  assert.equal(r.mergeSha, MERGED_SHA)
  const mergeCall = w.calls.find((c) => c.command === 'boss' && c.args[0] === 'merge')
  assert.deepEqual(mergeCall.args, ['merge', 'sess-1', '--yes', '--json', '--match-head', HEAD])
  assert.deepEqual(adapter.writeCalls(), [
    { issueId: 'BOS-1', stateName: 'Done', removeLabels: ['needs-human'] },
  ])
  assert.equal(r.trackerWrites, 'ok')
})

test('merge returns reverify on HEAD_MISMATCH and on a moved head without calling boss merge', async () => {
  const mismatch = world({ statuses: verified(), merge: { ok: false, error: 'HEAD_MISMATCH' } })
  const r1 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(mismatch))
  assert.equal(r1.verdict, 'reverify')
  assert.equal(r1.merged, false)

  const moved = world({ statuses: verified(), pr: { headRefOid: OTHER } })
  const r2 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(moved))
  assert.equal(r2.verdict, 'reverify')
  assert.equal(moved.calls.filter((c) => c.command === 'boss' && c.args[0] === 'merge').length, 0)
})

const elsewhere = [{ id: 'other', pr_url: 'https://github.com/o/r/pull/8' }]
const remoteNotices = (w) =>
  w.comments.filter((c) => c.body.split('\n').at(-1) === remoteSessionMarker(HEAD))

test('merge with no session row says so on the PR once per head and never merges', async () => {
  const w = world({ statuses: verified(), sessions: elsewhere })
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
  assert.deepEqual(
    [r.merged, r.verdict, r.reason, r.notice],
    [false, 'human', 'no-session', 'posted'],
  )
  const [notice] = remoteNotices(w)
  assert.equal(
    notice.body.split('\n')[0],
    `Verified at \`${HEAD.slice(0, 12)}\`, but this PR's session isn't on this machine, so this machine can't merge it.`,
  )
  assert.equal(w.mutating().length, 1, 'the one notice, and no merge or status write')
  assert.equal(w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'merge').length, 0)

  // The notice stands, so a second merge on the same head posts nothing.
  const again = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
  assert.equal(again.notice, 'standing')
  assert.equal(w.commentPosts, 1)
  assert.equal(remoteNotices(w).length, 1)

  // A notice for an older head does not speak for this one.
  const older = world({
    statuses: verified(),
    sessions: elsewhere,
    comments: [operatorComment(remoteSessionMarker(OTHER))],
  })
  assert.equal((await merge({ pr: 7, head: HEAD, repo: REPO }, deps(older))).notice, 'posted')

  const dry = world({ statuses: verified(), sessions: elsewhere })
  const planned = await merge({ pr: 7, head: HEAD, repo: REPO, dryRun: true }, deps(dry))
  assert.equal(planned.notice, 'planned')
  assert.deepEqual(dry.mutating(), [])

  const refused = world({ statuses: verified(), sessions: elsewhere, commentWritesFail: true })
  assert.equal((await merge({ pr: 7, head: HEAD, repo: REPO }, deps(refused))).notice, 'failed')
})

test('merge with no session row posts no notice on a head that is not ready to merge', async () => {
  const sentBack = world({
    statuses: verified(),
    sessions: elsewhere,
    comments: [operatorComment(sendBackMarker(HEAD))],
  })
  const r1 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(sentBack))
  assert.deepEqual([r1.verdict, r1.reason], ['wait', 'sent-back'])
  assert.deepEqual(sentBack.mutating(), [])

  const blocked = world({
    statuses: verified(),
    sessions: elsewhere,
    pr: { mergeStateStatus: 'BLOCKED' },
  })
  assert.equal((await merge({ pr: 7, head: HEAD, repo: REPO }, deps(blocked))).verdict, 'wait')
  assert.deepEqual(blocked.mutating(), [])

  const unread = world({ statuses: verified(), sessions: elsewhere, commentsReadFails: true })
  const r3 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(unread))
  assert.deepEqual([r3.verdict, r3.reason], ['wait', 'comments-unreadable'])
  assert.deepEqual(unread.mutating(), [])
})

test('merge reads fresh daemon status before the head-pinned merge without reading gh statuses', async () => {
  const w = world({
    statuses: verified(),
    prAfterMerge: prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }),
  })
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
  assert.equal(r.merged, true)
  assert.deepEqual(
    w.calls.filter((c) => c.command === 'boss' && c.args[0] === 'pr').map((c) => c.args),
    [['pr', 'state', '7', '--repo', REPO, '--json', '--fresh']],
  )
  assert.equal(
    w.calls.some((c) => c.args[1]?.includes('/statuses?')),
    false,
  )
  assert.equal(w.calls.filter((c) => c.command === 'boss' && c.args[0] === 'merge').length, 1)
})

test('merge refuses a moved daemon head or quota error without a gh statuses retry', async () => {
  for (const [prStateRead, verdict, reason] of [
    [{ ok: true, payload: { head_sha: OTHER, checks: [] }, exit: 0 }, 'reverify', 'head-moved'],
    [
      { ok: false, payload: { error: { code: 'RESOURCE_EXHAUSTED' } }, exit: 1 },
      'wait',
      'status-unreadable',
    ],
  ]) {
    const w = world({ statuses: verified(), prStateRead })
    const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
    assert.deepEqual([r.merged, r.verdict, r.reason], [false, verdict, reason])
    assert.equal(
      w.calls.some((c) => c.args[1]?.includes('/statuses?')),
      false,
    )
    assert.deepEqual(w.mutating(), [])
  }
})

test('merge labels the gh statuses fallback when no daemon answers', async () => {
  const w = world({
    statuses: verified(),
    prAfterMerge: prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }),
    prStateRead: {
      ok: false,
      payload: { error: { code: 'UNAVAILABLE' } },
      exit: 1,
    },
  })
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
  assert.equal(r.merged, true)
  assert.deepEqual(
    w.calls.filter((c) => c.args[1]?.includes('/statuses?')).map((c) => c.env),
    [{ BOSS_GH_USAGE_LABEL: 'fallback:verify-gate' }],
  )
})

test('merge re-checks eligibility and the verified status before merging', async () => {
  const blocked = world({ statuses: verified(), pr: { mergeStateStatus: 'BLOCKED' } })
  const r1 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(blocked))
  assert.equal(r1.verdict, 'wait')
  assert.ok(r1.reasons.includes('merge-state-blocked'))
  assert.equal(blocked.mutating().length, 0)

  const unverified = world()
  const r2 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(unverified))
  assert.equal(r2.reason, 'not-verified')
  assert.equal(unverified.mutating().length, 0)

  const claimed = world({
    statuses: [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'verifying… 11112222',
        updated_at: iso(1000),
      },
    ],
  })
  const r3 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(claimed))
  assert.equal(r3.abandoned, 'claim-lost')
})

test('merge honours an approved partial waiver but still enforces merge state', async () => {
  const openBody = PARTIAL_BODY
  const approvedStatuses = () => [
    { ...verified()[0], description: 'verified (approved)' },
    ...verified().slice(1),
  ]
  const waived = world({
    statuses: approvedStatuses(),
    pr: { body: openBody },
    prAfterMerge: prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }),
  })
  const r1 = await merge(
    { pr: 7, head: HEAD, repo: REPO },
    deps(waived, { adapter: fakeAdapter() }),
  )
  assert.equal(r1.merged, true)

  const unwaived = world({ statuses: verified(), pr: { body: openBody } })
  const r2 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(unwaived))
  assert.equal(r2.verdict, 'wait')
  assert.ok(r2.reasons.includes('partial-marker'))
  assert.equal(unwaived.mutating().length, 0)

  const blocked = world({
    statuses: approvedStatuses(),
    pr: { body: openBody, mergeStateStatus: 'BLOCKED' },
  })
  const r3 = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(blocked))
  assert.equal(r3.verdict, 'wait')
  assert.deepEqual(r3.reasons, ['merge-state-blocked'])
})

test('merge --dry-run plans the merge and the Done move and calls nothing mutating', async () => {
  const w = world({ statuses: verified() })
  const adapter = fakeAdapter()
  const r = await merge({ pr: 7, head: HEAD, repo: REPO, dryRun: true }, deps(w, { adapter }))
  assert.equal(r.dryRun, true)
  assert.equal(w.mutating().length, 0)
  assert.equal(adapter.writeCalls().length, 0)
  assert.deepEqual(
    r.writes.map((write) => write.kind),
    ['merge', 'tracker'],
  )
  assert.deepEqual(r.writes[0].argv, ['merge', 'sess-1', '--yes', '--json', '--match-head', HEAD])
})

// ---------------------------------------------------------------------------
// observe-merge.

test('observe-merge reports a merged PR and its merge commit without merging or writing', async () => {
  const w = world({ pr: { state: 'MERGED', mergeCommit: { oid: MERGED_SHA } } })
  const adapter = fakeAdapter()
  const r = await observeMerge({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual(r, { merged: true, mergeSha: MERGED_SHA, observed: 'merged' })
  assert.equal(w.mutating().length, 0)
  assert.equal(
    w.calls.some((c) => c.command === 'boss'),
    false,
    'observe-merge never calls boss',
  )
  assert.equal(adapter.calls.length, 0, 'observe-merge never touches the tracker')
})

test('observe-merge: an open PR, a merged PR without a merge sha and a failed read are not merged', async () => {
  const open = world()
  assert.deepEqual(await observeMerge({ pr: 7, repo: REPO }, deps(open)), {
    merged: false,
    state: 'OPEN',
  })
  const noSha = world({ pr: { state: 'MERGED', mergeCommit: null } })
  assert.deepEqual(await observeMerge({ pr: 7, repo: REPO }, deps(noSha)), {
    merged: false,
    state: 'MERGED',
  })
  const unreadable = world()
  unreadable.pr = null
  assert.deepEqual(await observeMerge({ pr: 7, repo: REPO }, deps(unreadable)), {
    merged: false,
    reason: 'pr-unreadable',
  })
  for (const w of [open, noSha, unreadable]) {
    assert.equal(w.mutating().length, 0)
    assert.equal(
      w.calls.some((c) => c.command === 'boss'),
      false,
    )
  }
})

test('main dispatches observe-merge and refuses a merge-only flag on it', async () => {
  const w = world({ pr: { state: 'MERGED', mergeCommit: { oid: MERGED_SHA } } })
  const r = await main(['observe-merge', '--pr', '7', '--repo', REPO], deps(w))
  assert.equal(r.merged, true)
  const fresh = world()
  for (const argv of [
    ['observe-merge'],
    ['observe-merge', '--pr', '7', '--head', HEAD],
    ['observe-merge', '--pr', '7', '--dry-run'],
  ])
    await assert.rejects(main(argv, deps(fresh)), UsageError, JSON.stringify(argv))
  assert.equal(fresh.calls.length, 0)
})

// ---------------------------------------------------------------------------
// approval.

// Grants `codes` on the world's head the way a person does: a park of exactly those codes stands
// on it and the operator's approval record names them, so a judge run is handed that waiver.
function approving(w, codes) {
  const list = parseHumanReasonList(codes)
  w.statuses[HEAD] = [
    {
      context: 'boss/verify',
      state: 'pending',
      description: `needs human: ${list.join(',')}`,
      updated_at: iso(500),
    },
    ...(w.statuses[HEAD] ?? []),
  ]
  w.comments.push(operatorComment(approveMarker(HEAD, list)))
  return w
}

// A PR comment carrying an operator marker as its last line, by a trusted author unless told otherwise.
let operatorCommentId = 1
const operatorComment = (
  marker,
  { association = 'OWNER', login = 'operator', msAgo = 60_000, id = operatorCommentId++ } = {},
) => ({
  id,
  body: `**Operator**\n\n${marker}`,
  author_association: association,
  user: { login },
  created_at: iso(msAgo),
  html_url: `${PR_URL}#issuecomment-${id}`,
})

const parkedHuman = (code) => [
  {
    context: 'boss/verify',
    state: 'pending',
    description: `needs human: ${code}`,
    updated_at: iso(1000),
  },
  receipt(),
]

test('approval: label removal alone never waives a park; a head-bound record waives only its codes', async () => {
  const unlabelled = () => ({
    applyIssueWrites: async () => {
      assert.fail('a policy park never probes the tracker')
    },
  })
  const bare = humanWorld({ statuses: parkedHuman('no-receipt') })
  assert.deepEqual(await approval({ pr: 7, repo: REPO }, deps(bare, { adapter: unlabelled() })), {
    approval: 'none',
    headSha: HEAD,
    park: 'no-receipt',
  })

  const w = humanWorld({
    statuses: parkedHuman('no-receipt'),
    comments: [operatorComment(approveMarker(HEAD, ['no-receipt']))],
  })
  const r = await approval({ pr: 7, repo: REPO }, deps(w, { adapter: unlabelled() }))
  assert.deepEqual(
    { approval: r.approval, waive: r.waive, via: r.via },
    { approval: 'policy-park-approved', waive: 'no-receipt', via: 'operator-approved' },
  )
  assert.equal(w.mutating().length, 0)

  // The waived judge still refuses on red CI.
  const red = humanWorld({
    statuses: [],
    pr: { statusCheckRollup: [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }] },
  })
  const j = await judge({ pr: 7, repo: REPO, waive: r.waive }, deps(approving(red, r.waive)))
  assert.equal(j.verdict, 'blocked')
})

test('standingPark: the newest park survives a later wait or claim, not a later verdict', () => {
  const v = (state, description, msAgo) => ({
    context: 'boss/verify',
    state,
    description,
    updated_at: iso(msAgo),
  })
  const park = v('pending', 'needs human: partial-build', 3000)
  assert.deepEqual(standingPark([v('pending', 'waiting: stack-busy', 1000), park, receipt()]), {
    state: 'pending',
    description: 'needs human: partial-build',
  })
  assert.equal(
    standingPark([v('pending', 'verifying… abc', 1000), park]).description,
    'needs human: partial-build',
  )
  assert.equal(standingPark([v('success', 'verified', 1000), park]), null)
  assert.equal(standingPark([v('failure', 'defect: x', 1000), park]), null)
  assert.equal(standingPark([v('pending', 'waiting: stack-busy', 1000), receipt()]), null)
  assert.equal(standingPark(null), null)
})

test('approval and judge: an approved park survives a stack-busy wait', async () => {
  const statuses = [
    {
      context: 'boss/verify',
      state: 'pending',
      description: 'waiting: stack-busy',
      updated_at: iso(500),
    },
    ...parkedHuman('partial-build'),
  ]
  const comments = () => [operatorComment(approveMarker(HEAD, ['partial-build']))]
  const approved = () =>
    deps(world({ statuses, comments: comments() }), {
      adapter: fakeAdapter({ labels: ['agent-build'] }),
    })
  const r = await approval({ pr: 7, repo: REPO }, approved())
  assert.deepEqual(
    { approval: r.approval, waive: r.waive, via: r.via },
    { approval: 'policy-park-approved', waive: 'partial-build', via: 'operator-approved' },
  )

  // The run re-entering after the wait passes no --waive; it must not re-park on the approved code.
  const partialPr = { body: PARTIAL_BODY }
  const reentered = deps(world({ statuses, pr: partialPr, comments: comments() }), {
    adapter: fakeAdapter({ labels: ['agent-build'] }),
  })
  const j = await judge({ pr: 7, repo: REPO }, reentered)
  assert.notEqual(j.reason, 'partial-build')
  assert.notEqual(j.verdict, 'human')

  // Without the approval record the same re-entry parks again, label or no label.
  const unapproved = deps(world({ statuses, pr: partialPr }), {
    adapter: fakeAdapter({ labels: ['agent-build'] }),
  })
  const u = await judge({ pr: 7, repo: REPO }, unapproved)
  assert.equal(u.verdict, 'human')
  assert.match(u.reason, /partial/)
})

test('approval: a review approval counts, a human merge counts, otherwise none', async () => {
  const approved = world({
    statuses: parkedHuman('partial-build'),
    pr: { reviewDecision: 'APPROVED' },
  })
  const r1 = await approval({ pr: 7, repo: REPO }, deps(approved))
  assert.equal(r1.approval, 'policy-park-approved')
  assert.equal(r1.via, 'review-approved')
  assert.equal(r1.waive, 'partial-build')

  const merged = world({ pr: { state: 'MERGED', mergeCommit: { oid: MERGED_SHA } } })
  assert.equal((await approval({ pr: 7, repo: REPO }, deps(merged))).approval, 'merged-by-human')

  const still = world({ statuses: parkedHuman('partial-build') })
  assert.equal((await approval({ pr: 7, repo: REPO }, deps(still))).approval, 'none')
})

test('classifyApproval: a set park returns the whole set as the waiver; an unknown code returns none', () => {
  const status = (description) => ({ state: 'pending', description })
  const operator = { decision: 'approved', waives: 'always-human-path,human-review:ui' }
  assert.deepEqual(
    classifyApproval({
      status: status('needs human: always-human-path,human-review:ui'),
      labels: ['agent-build'],
      operator,
    }),
    {
      approval: 'policy-park-approved',
      waive: 'always-human-path,human-review:ui',
      via: 'operator-approved',
    },
  )
  assert.deepEqual(
    classifyApproval({
      status: status('needs human: always-human-path,human-review:ui'),
      labels: ['agent-build'],
    }),
    { approval: 'none' },
    'the label alone is not bound to a head, so it waives nothing',
  )
  assert.deepEqual(
    classifyApproval({
      status: status('needs human: always-human-path,human-review:ui'),
      operator: { decision: 'approved', waives: 'always-human-path' },
    }),
    { approval: 'none' },
    'a record for a different code set waives nothing',
  )
  assert.deepEqual(
    classifyApproval({
      status: status('needs human: always-human-path,human-review:ux'),
      labels: ['agent-build'],
      reviewDecision: 'APPROVED',
    }),
    { approval: 'none' },
  )
  assert.deepEqual(
    classifyApproval({ status: status('needs human: no-receipt'), reviewDecision: 'APPROVED' }),
    { approval: 'policy-park-approved', waive: 'no-receipt', via: 'review-approved' },
    'a single-code park behaves as before',
  )
})

// ---------------------------------------------------------------------------
// Operator-written labels on a park.

const labelledPolicy = () =>
  policyText({
    alwaysHumanPaths: [{ glob: 'gate/**', label: 'verify gate rules' }],
    humanReview: {
      security: [
        { glob: 'gate/**', label: 'verify gate rules' },
        { glob: 'ci/**', label: 'CI workflows' },
      ],
      ui: [{ glob: 'web/**', label: 'web UI' }],
    },
  })

test('judge returns the labels of the matched globs, deduped, beside the codes', async () => {
  const w = world({
    diff: ['gate/rules.mjs', 'ci/build.yml', 'src/a.go'],
    baseConfig: labelledPolicy(),
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'always-human-path,human-review:security')
  assert.deepEqual(r.labels, ['verify gate rules', 'CI workflows'])

  const unlabelled = await judge(
    { pr: 7, repo: REPO },
    deps(
      world({ diff: ['web/a.tsx'], baseConfig: policyText({ humanReview: { ui: ['web/**'] } }) }),
    ),
  )
  assert.equal(unlabelled.reason, 'human-review:ui')
  assert.deepEqual(unlabelled.labels, ['UI'])
})

test('judge drops the labels of a waived code and keeps those still parked', async () => {
  const r = await judge(
    { pr: 7, repo: REPO, waive: 'always-human-path,human-review:security' },
    deps(
      approving(
        world({ diff: ['gate/rules.mjs', 'web/a.tsx'], baseConfig: labelledPolicy() }),
        'always-human-path,human-review:security',
      ),
    ),
  )
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'human-review:ui')
  assert.deepEqual(r.labels, ['web UI'])
})

test('needsHumanDescription appends the label after the separator and never truncates codes', () => {
  assert.equal(PARK_LABEL_SEPARATOR, ' · ')
  assert.equal(needsHumanDescription('partial-build'), 'needs human: partial-build')
  assert.equal(needsHumanDescription('partial-build', '  '), 'needs human: partial-build')
  assert.equal(
    needsHumanDescription('human-review:security', 'verify gate rules'),
    'needs human: human-review:security · verify gate rules',
  )
  assert.equal(
    needsHumanDescription('partial-build', 'two\nlines'),
    'needs human: partial-build · two lines',
    'whitespace runs collapse to one space',
  )
  const codes = 'always-human-path,human-review:security'
  const long = needsHumanDescription(codes, 'x'.repeat(200))
  assert.equal(Array.from(long).length, DESCRIPTION_LIMIT)
  assert.ok(long.startsWith(`needs human: ${codes} · x`))
  assert.ok(long.endsWith('…'))
  const worst = parseHumanReasonList([
    'no-receipt',
    'always-human-path',
    'partial-build',
    'human-review:database',
    'human-review:security',
    'human-review:ui',
    'human-review:unproven',
  ]).join(',')
  const crowded = needsHumanDescription(worst, 'verify gate rules')
  assert.ok(Array.from(crowded).length <= DESCRIPTION_LIMIT)
  assert.ok(crowded.startsWith(`needs human: ${worst}`), 'codes are intact')
  // When not even one label character fits beside the codes, the label is dropped entirely.
  const full = 'x'.repeat(DESCRIPTION_LIMIT - 'needs human: '.length - 3)
  assert.equal(needsHumanDescription(full, 'label'), `needs human: ${full}`)
})

test('parseParkDescription splits codes from the label; unlabelled parks parse as before', () => {
  assert.deepEqual(parseParkDescription('needs human: human-review:security · verify gate rules'), {
    codes: ['human-review:security'],
    codesText: 'human-review:security',
    label: 'verify gate rules',
  })
  assert.deepEqual(parseParkDescription('needs human: human-review:ui,always-human-path'), {
    codes: ['always-human-path', 'human-review:ui'],
    codesText: 'human-review:ui,always-human-path',
    label: '',
  })
  assert.deepEqual(parseParkDescription('needs human: bogus · a · b'), {
    codes: null,
    codesText: 'bogus',
    label: 'a · b',
  })
  for (const notPark of ['verified', 'waiting: stack-busy', '', null, undefined, 3])
    assert.equal(parseParkDescription(notPark), null, String(notPark))
})

test('main post rejects the removed label flag', async () => {
  await assert.rejects(
    main(
      [
        'post',
        '--pr',
        '7',
        '--head',
        HEAD,
        '--verdict',
        'human',
        '--reason',
        'no-receipt',
        '--label',
        'invented',
      ],
      deps(world()),
    ),
    UsageError,
  )
})

const humanPost = (reason, extra = {}) => ({
  pr: 7,
  head: HEAD,
  repo: REPO,
  verdict: 'human',
  reason,
  ...extra,
})

test('post keeps repair-exhausted defects unlabelled', async () => {
  const w = world({
    diff: ['gate/rules.mjs'],
    baseConfig: labelledPolicy(),
    show: { repo_can_auto_repair: true, last_repair: { attempt_count: REPAIR_EXHAUSTED_AFTER } },
  })
  const dir = tmp()
  let r
  try {
    r = await post({ ...humanPost(''), verdict: 'defect', findings: findingsFile(dir) }, deps(w))
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
  assert.equal(r.reason, 'repair-exhausted')
  assert.equal(r.label, '')
  assert.equal(w.statusPosts()[0].description, 'needs human: repair-exhausted')
})

test('approval of a labelled park waives exactly its codes, never the label', async () => {
  const status = {
    state: 'pending',
    description: 'needs human: human-review:security,always-human-path · verify gate rules',
  }
  const operator = { decision: 'approved', waives: 'always-human-path,human-review:security' }
  assert.deepEqual(classifyApproval({ status, operator }), {
    approval: 'policy-park-approved',
    waive: 'always-human-path,human-review:security',
    via: 'operator-approved',
  })
  assert.deepEqual(
    classifyApproval({
      status: { state: 'pending', description: 'needs human: human-review:ux · verify gate rules' },
      reviewDecision: 'APPROVED',
    }),
    { approval: 'none' },
    'an unknown code in a labelled park still approves nothing',
  )

  const w = world({ statuses: parkedHuman('human-review:security · verify gate rules') })
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter: fakeAdapter() }))
  assert.equal(r.approved, true)
  assert.equal(r.waives, 'human-review:security')

  const v = (state, description, msAgo) => ({
    context: 'boss/verify',
    state,
    description,
    updated_at: iso(msAgo),
  })
  const park = v('pending', 'needs human: partial-build · verify gate rules', 3000)
  assert.equal(
    standingPark([v('pending', 'waiting: stack-busy', 1000), park]).description,
    park.description,
  )
  assert.deepEqual(
    classifyHeadStatus({ state: 'pending', description: park.description }, Date.now()),
    {
      claim: 'none',
      parked: 'parked',
    },
  )
})

test('judge --waive rejects a list with an unknown code before any read', async () => {
  const w = world()
  await assert.rejects(
    judge({ pr: 7, repo: REPO, waive: 'human-review:ui,ci-not-settled' }, deps(w)),
    UsageError,
  )
  assert.equal(w.calls.filter((c) => c.args[1] === 'view').length, 0)
})

test('approval: label removal on a parked defect head means reverify, not merge', async () => {
  const w = world({
    statuses: [
      {
        context: 'boss/verify',
        state: 'failure',
        description: 'defect: 2 finding(s), needs human',
        updated_at: iso(1000),
      },
      receipt(),
    ],
  })
  let probes = 0
  const adapter = fakeAdapter({ labels: [] })
  const apply = adapter.applyIssueWrites
  adapter.applyIssueWrites = async (...args) => {
    probes++
    return apply(...args)
  }
  const r = await approval({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.equal(probes, 1)
  assert.equal(r.approval, 'reverify')
  assert.equal(r.waive, undefined)
})

test('classifyApproval: a repair-path defect has no label to remove; unreadable labels never approve', () => {
  const repairDefect = { state: 'failure', description: 'defect: 1 finding(s)' }
  assert.equal(
    classifyApproval({ prState: 'OPEN', status: repairDefect, labels: [] }).approval,
    'none',
  )
  assert.equal(
    classifyApproval({ prState: 'OPEN', status: repairDefect, reviewDecision: 'APPROVED' })
      .approval,
    'reverify',
  )
  const park = { state: 'pending', description: 'needs human: no-receipt' }
  assert.equal(classifyApproval({ prState: 'OPEN', status: park, labels: null }).approval, 'none')
  assert.equal(
    classifyApproval({
      prState: 'OPEN',
      status: { state: 'success', description: 'verified' },
      labels: [],
    }).approval,
    'none',
  )
})

// ---------------------------------------------------------------------------
// rearm and CLI.

const red = [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }]
const redRuns = [
  { workflow_runs: [{ name: 'CI', status: 'completed', conclusion: 'failure', head_sha: HEAD }] },
]
// A sleep that records its calls instead of blocking.
const sleeper = () => {
  const calls = []
  return { calls, sleep: (ms) => calls.push(ms) }
}

test('rearm arms the checks_passed_ready on-transition callback for a CI wait on red checks @sessions.AC216602', async () => {
  const expected = [
    'callback',
    'add',
    '7',
    'checks_passed_ready',
    '--on-transition',
    '--chat',
    'chat-1',
    '--repo',
    'o/r',
    '--message',
    '/boss-verify 7',
    '--json',
  ]
  assert.deepEqual(rearmArgv({ pr: 7, chat: 'chat-1', repo: REPO }), expected)
  const failing = () => world({ pr: { statusCheckRollup: red }, headRuns: redRuns })
  const ciWait = {
    pr: 7,
    chat: 'chat-1',
    repo: REPO,
    verdict: 'wait',
    reason: 'ci-not-green-on-head',
  }
  const w = failing()
  const s = sleeper()
  const r = await rearm(ciWait, deps(w, { sleep: s.sleep }))
  assert.equal(r.armed, true)
  assert.equal(r.owner, 'verify')
  assert.equal(r.waitingOn, 'ci')
  assert.deepEqual(w.mutating()[0].args, expected)
  assert.deepEqual(s.calls, [])

  const dry = failing()
  const d = await rearm({ ...ciWait, dryRun: true }, deps(dry, { sleep: s.sleep }))
  assert.equal(d.dryRun, true)
  assert.equal(dry.mutating().length, 0)
  assert.deepEqual(d.writes, [{ kind: 'callback', argv: expected }])
})

test('rearm retries a merge-state wait on a green ready PR instead of arming a callback @sessions.AC224102', async () => {
  for (const mergeStateStatus of ['UNKNOWN', 'BEHIND', 'BLOCKED', 'UNSTABLE']) {
    const reason = `merge-state-${mergeStateStatus.toLowerCase()}`
    const w = world({ pr: { mergeStateStatus } })
    const s = sleeper()
    const argv = ['rearm', '--pr', '7', '--chat', 'chat-1', '--repo', REPO, '--verdict', 'wait']
    const r = await main(
      [...argv, '--reason', reason, '--attempt', '2'],
      deps(w, { sleep: s.sleep }),
    )
    assert.equal(r.armed, false, reason)
    assert.equal(r.waitingOn, 'merge-state', reason)
    assert.deepEqual(r.retry, {
      attempt: 2,
      of: VERIFY_RETRY_ATTEMPTS,
      afterMs: VERIFY_RETRY_AFTER_MS,
    })
    assert.deepEqual(s.calls, [VERIFY_RETRY_AFTER_MS], reason)
    assert.equal(w.mutating().length, 0, reason)
  }
})

test('rearm falls back to the gate once the retries run out, and a dry run never sleeps @sessions.AC224102', async () => {
  const wait = { pr: 7, chat: 'chat-1', repo: REPO, verdict: 'wait', reason: 'merge-state-unknown' }
  const w = world({ pr: { mergeStateStatus: 'UNKNOWN' } })
  const s = sleeper()
  const out = await rearm(
    { ...wait, attempt: String(VERIFY_RETRY_ATTEMPTS + 1) },
    deps(w, { sleep: s.sleep }),
  )
  assert.equal(out.armed, false)
  assert.equal(out.fallback, 'gate')
  assert.equal(out.retry, undefined)
  assert.deepEqual(s.calls, [])
  assert.equal(w.mutating().length, 0)

  const dry = world({ pr: { mergeStateStatus: 'UNKNOWN' } })
  const d = await rearm({ ...wait, dryRun: true }, deps(dry, { sleep: s.sleep }))
  assert.equal(d.dryRun, true)
  assert.equal(d.retry.attempt, 1)
  assert.deepEqual(s.calls, [])
  assert.equal(dry.mutating().length, 0)
})

test('rearm reads the PR once and chooses the draft owner wake through CLI flags @sessions.AC216602', async () => {
  const w = world({ pr: { isDraft: true } })
  const r = await main(
    [
      'rearm',
      '--pr',
      '7',
      '--chat',
      'chat-1',
      '--repo',
      REPO,
      '--verdict',
      'wait',
      '--reason',
      'pr-draft',
    ],
    deps(w),
  )
  assert.equal(r.armed, true)
  assert.equal(r.owner, 'person')
  assert.equal(r.waitingOn, 'draft')
  assert.equal(r.trigger, 'checks_passed_ready')
  assert.equal(w.mutating()[0].args[3], 'checks_passed_ready')
  assert.equal(w.mutating()[0].args[4], '--on-transition')
  assert.equal(
    w.calls.filter((c) => c.command === 'gh' && c.args[0] === 'pr' && c.args[1] === 'view').length,
    1,
  )
})

test('rearm retries instead of arming a blind callback when the PR read fails @sessions.AC224102', async () => {
  const w = world()
  w.pr = null
  const s = sleeper()
  const r = await rearm({ pr: 7, chat: 'chat-1', repo: REPO }, deps(w, { sleep: s.sleep }))
  assert.equal(r.armed, false)
  assert.equal(r.owner, 'unknown')
  assert.equal(r.retry.attempt, 1)
  assert.deepEqual(s.calls, [VERIFY_RETRY_AFTER_MS])
  assert.equal(w.mutating().length, 0)
})

test('main dispatches verbs and rejects usage errors before any read', async () => {
  const w = world()
  const r = await main(['judge', '--pr', '7', '--repo', REPO], deps(w))
  assert.equal(r.verdict, 'judge-required')
  const dry = await main(
    ['post', '--pr', '7', '--head', HEAD, '--verdict', 'pass', '--repo', REPO, '--dry-run'],
    deps(world()),
  )
  assert.equal(dry.dryRun, true)
  const fresh = world()
  for (const argv of [
    [],
    ['nope', '--pr', '7'],
    ['judge'],
    ['judge', '--pr', 'x'],
    ['judge', '--pr', '7', '--bogus', '1'],
    ['rearm', '--pr', '7'],
    ...['0', 'x', '1.5', ''].map((n) => ['rearm', '--pr', '7', '--chat', 'c', '--attempt', n]),
  ]) {
    await assert.rejects(main(argv, deps(fresh)), UsageError, JSON.stringify(argv))
  }
  assert.equal(fresh.calls.length, 0)
})

// ---------------------------------------------------------------------------
// candidates.

const SHA_OF = (n) => n.toString(16).padStart(40, '0')
const ticketBody = (id) => `Linear issue: https://linear.app/acme/issue/${id}/t\n\nbody`

/** A validated config whose tracker adapter carries the given `selection` value (or none). */
function candidateConfig(selection) {
  const config = mergeConfig(DEFAULT_CONFIG, {
    adapters: { ...DEFAULT_CONFIG.adapters, tracker: 'demo' },
    trackerConfig: {
      demo: {
        mcpServer: 'demo-tracker',
        team: 'Demo',
        states: { inReview: 'In Review' },
        labels: {
          agentBuild: 'agent-build',
          agentQuestion: 'agent-question',
          needsHuman: 'needs-human',
        },
        ...(selection === undefined ? {} : { selection }),
      },
    },
  })
  validateConfig(config, 'test')
  return config
}

// The batched open-PR read (OPEN_PRS_QUERY), answered from the same fixtures the per-head REST
// routes serve, so a test world stays one source of truth. `statusesOf(sha)` is the head's REST
// status list, `rollupOf(pr)` its `gh pr view` rollup. `malformed: {status, rollup}` and `gaps:
// {head, contexts}` list PR numbers whose node is broken that way; `errors` are GraphQL errors.
const isOpenPrsRead = (command, args) =>
  command === 'gh' &&
  args[0] === 'api' &&
  args[1] === 'graphql' &&
  args.some((a) => a.includes('pullRequests(states: OPEN'))
function graphqlContext(c) {
  if (typeof c?.context === 'string')
    return {
      __typename: 'StatusContext',
      context: c.context,
      state: c.state,
      targetUrl: c.targetUrl ?? '',
      createdAt: c.startedAt ?? '',
    }
  return {
    __typename: 'CheckRun',
    name: c.name,
    status: c.status || null,
    conclusion: c.conclusion || null,
    startedAt: c.startedAt || null,
    completedAt: c.completedAt || null,
    detailsUrl: c.detailsUrl || null,
    checkSuite: c.workflowName ? { workflowRun: { workflow: { name: c.workflowName } } } : null,
  }
}
function openPrsNode(pr, { statuses, rollup, baseTip, mergeStateStatus, updatedAt, broken = {} }) {
  const latest = classifyRead({
    exit: 0,
    stdout: JSON.stringify([statuses ?? []]),
    context: 'boss/verify',
  }).contexts?.['boss/verify']
  const head = String(pr.headRefOid ?? '')
  return {
    number: pr.number,
    url: pr.url,
    title: pr.title ?? '',
    body: pr.body,
    headRefOid: pr.headRefOid,
    headRefName: pr.headRefName ?? `feat/${pr.number}`,
    isDraft: pr.isDraft,
    baseRefName: pr.baseRefName ?? 'main',
    reviewDecision: pr.reviewDecision,
    isCrossRepository: pr.isCrossRepository ?? false,
    author: pr.author ?? null,
    labels: { nodes: (pr.labels ?? []).map((name) => ({ name })) },
    mergeStateStatus: mergeStateStatus ?? 'CLEAN',
    updatedAt: updatedAt ?? '2026-10-06T11:00:00Z',
    baseRef: { target: { oid: baseTip ?? BASE } },
    commits: {
      nodes: [
        {
          commit: {
            oid: broken.head ? OTHER : head,
            status: broken.status
              ? { context: { state: 7 } }
              : latest
                ? {
                    context: {
                      state: latest.state.toUpperCase(),
                      description: latest.description,
                      createdAt: latest.updatedAt,
                    },
                  }
                : null,
            statusCheckRollup: broken.rollup
              ? { contexts: 'unreadable' }
              : {
                  contexts: {
                    pageInfo: { hasNextPage: broken.contexts === true },
                    nodes: (rollup ?? []).map(graphqlContext),
                  },
                },
          },
        },
      ],
    },
  }
}
// One page of the batched read for `nodes`, honouring the request's cursor (an offset).
function openPrsPage(args, nodes, { errors } = {}) {
  const cursorArg = args.find((a) => a.startsWith('cursor='))
  const from = cursorArg ? Number(cursorArg.slice('cursor='.length)) : 0
  // gate-region-ok: pages the fake PR list by the request's cursor; not a text section window.
  const page = nodes.slice(from, from + 100)
  const payload = {
    data: {
      repository: {
        pullRequests: {
          pageInfo: {
            hasNextPage: from + 100 < nodes.length,
            endCursor: String(from + page.length),
          },
          nodes: page,
        },
      },
    },
    ...(errors ? { errors } : {}),
  }
  return { ok: true, payload, output: JSON.stringify(payload), exit: 0 }
}
const openPrsReads = (w) => w.calls.filter((c) => isOpenPrsRead(c.command, c.args))
const rollupViews = (w) =>
  w.calls.filter(
    (c) =>
      c.args[0] === 'pr' &&
      c.args[1] === 'view' &&
      c.args.at(-1) === 'headRefOid,statusCheckRollup',
  )
const prListReads = (w) => w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'list')

// One open PR per ticket by default: PR n carries ticket BOS-n in its body, head SHA_OF(n).
function candidateWorld(opts = {}) {
  const tickets = opts.tickets ?? [
    { identifier: 'BOS-1', labels: ['agent-build'], attachments: [] },
  ]
  const prs =
    opts.prs ??
    tickets.map((t) => {
      const n = Number(t.identifier.split('-')[1])
      return {
        number: n,
        url: `https://github.com/o/r/pull/${n}`,
        body: ticketBody(t.identifier),
        headRefOid: SHA_OF(n),
        isDraft: false,
      }
    })
  const w = { calls: [], queries: [], probes: [] }
  w.adapter = {
    selectPlanned: async (query) => {
      w.queries.push(query)
      if (opts.trackerThrows) throw new Error('linear unreachable')
      return tickets
    },
    applyIssueWrites: async (writes) => {
      w.probes.push(writes)
      return { outcome: 'ok', issue: { labels: opts.labels?.[writes.issueId] ?? ['agent-build'] } }
    },
  }
  w.read = (command, args) => {
    w.calls.push({ command, args: [...args] })
    const ok = (payload) => ({ ok: true, payload, output: JSON.stringify(payload), exit: 0 })
    const fail = () => ({ ok: false, error: 'exit-1', exit: 1, output: '' })
    if (command === 'boss' && args[0] === 'ls')
      return opts.sessions === undefined ? fail() : ok({ sessions: opts.sessions })
    if (command === 'boss' && args[0] === 'pr' && args[1] === 'state') {
      const n = Number(args[2])
      const pr = prs.find((p) => p.number === n)
      if (!pr || opts.viewFails?.includes(n)) return ok({ error: { code: 'UNKNOWN' } })
      return ok(daemonEnvelope({ ...pr, statusCheckRollup: opts.rollups?.[n] ?? green }))
    }
    if (command !== 'gh') return fail()
    if (args[0] === 'repo') return ok({ nameWithOwner: REPO })
    if (isOpenPrsRead(command, args)) {
      if (opts.listFails) return fail()
      const has = (kind, n) => opts.malformed?.[kind]?.includes(n) || opts.gaps?.[kind]?.includes(n)
      const nodes = prs.map((pr) =>
        openPrsNode(
          { ...pr, reviewDecision: opts.reviews?.[pr.number] },
          {
            statuses: opts.statuses?.[pr.headRefOid],
            rollup: opts.rollups?.[pr.number] ?? green,
            baseTip: opts.baseTips?.[pr.baseRefName ?? 'main'],
            mergeStateStatus: opts.mergeStates?.[pr.number],
            updatedAt: opts.updatedAt?.[pr.number],
            broken: {
              status: has('status', pr.number),
              rollup: has('rollup', pr.number),
              head: has('head', pr.number),
              contexts: has('contexts', pr.number),
            },
          },
        ),
      )
      return openPrsPage(args, nodes, { errors: opts.batchErrors })
    }
    if (args[0] === 'pr' && args[1] === 'view') {
      const n = Number(args[2])
      const pr = prs.find((p) => p.number === n)
      if (!pr || opts.viewFails?.includes(n)) return fail()
      return ok({
        ...prView({ number: n, url: pr.url, body: pr.body, headRefOid: pr.headRefOid }),
        statusCheckRollup: opts.rollups?.[n] ?? green,
        reviewDecision: opts.reviews?.[n] ?? '',
      })
    }
    if (args[0] === 'api') {
      const runHead = args[1].match(/actions\/runs\?head_sha=([0-9a-f]{40})/)?.[1]
      if (runHead) return opts.headRuns?.[runHead] ? ok(opts.headRuns[runHead]) : fail()
      const pr = args[1].match(/^repos\/o\/r\/issues\/(\d+)\/comments\?per_page=100$/)?.[1]
      if (pr)
        return opts.commentsFail?.includes(Number(pr)) ? fail() : ok([opts.comments?.[pr] ?? []])
      const login = args[1].match(/^repos\/o\/r\/collaborators\/([^/]+)\/permission$/)?.[1]
      if (login) return permissionRead(opts.permissions?.[login])
      const sha = args[1].match(/commits\/([0-9a-f]{40})\/statuses/)?.[1]
      if (!sha) return fail()
      if (opts.statusFails?.includes(sha)) return fail()
      return { ok: true, output: JSON.stringify([opts.statuses?.[sha] ?? []]), exit: 0 }
    }
    return fail()
  }
  w.statusReads = () =>
    w.calls.filter((c) => c.args[0] === 'api' && /\/statuses/.test(c.args[1])).map((c) => c.args[1])
  return w
}

const candDeps = (w, config = candidateConfig()) => ({
  read: w.read,
  now: () => NOW,
  loadConfig: () => config,
  adapter: w.adapter,
})
const verifyStatus = (state, description, msAgo = 1000) => [
  { context: 'boss/verify', state, description, updated_at: iso(msAgo) },
]

test('candidates: the selection matrix pins state to inReview, requires the build label and re-admits needs-human', async () => {
  const cases = [
    [
      'config only',
      { labels: { include: ['backend'] }, stages: { verify: { labels: { exclude: ['infra'] } } } },
      {},
      { include: ['backend'], exclude: ['infra'] },
    ],
    [
      'flag only',
      undefined,
      { labels: { exclude: ['infra'] } },
      { include: [], exclude: ['infra'] },
    ],
    [
      'flag over config',
      { labels: { include: ['backend'], exclude: ['shared-out'] } },
      { labels: { exclude: ['flag-out'] } },
      { include: ['backend'], exclude: ['flag-out'] },
    ],
  ]
  for (const [name, selection, flags, labels] of cases) {
    const w = candidateWorld()
    await candidates({ repo: REPO, selection: flags }, candDeps(w, candidateConfig(selection)))
    assert.equal(w.queries.length, 1, name)
    const q = w.queries[0]
    assert.equal(q.state, 'In Review', name)
    assert.deepEqual(q.requireLabels, ['agent-build'], name)
    assert.deepEqual(q.excludeLabels, [], name)
    assert.deepEqual(q.selection.labels, labels, name)
  }

  // --ticket bypasses the selection (flags and config) but keeps the core rules.
  const w = candidateWorld({
    tickets: [
      { identifier: 'BOS-1', labels: ['agent-build'], attachments: [] },
      { identifier: 'BOS-2', labels: ['agent-build'], attachments: [] },
    ],
  })
  const r = await candidates(
    { repo: REPO, ticket: 'bos-2', selection: { labels: { include: ['x'] } } },
    candDeps(w, candidateConfig({ labels: { include: ['backend'] } })),
  )
  assert.deepEqual(w.queries[0].selection.labels, { include: [], exclude: [] })
  assert.deepEqual(w.queries[0].requireLabels, ['agent-build'])
  assert.deepEqual(
    r.candidates.map((c) => c.pr),
    [2],
  )
  const missing = await candidates({ repo: REPO, ticket: 'BOS-9' }, candDeps(candidateWorld()))
  assert.deepEqual(missing.candidates, [])
  assert.deepEqual(missing.skipped, [{ ticket: 'BOS-9', reason: 'no-open-pr' }])
})

test('candidates: a clean head is a candidate with its PR, head, repo and claim none', async () => {
  const w = candidateWorld()
  const { fingerprint, skippable, admission, ranks, ...r } = await candidates(
    { repo: REPO },
    candDeps(w),
  )
  assert.match(fingerprint, /^[0-9a-f]{64}$/)
  assert.equal(skippable, true)
  assert.deepEqual(r, {
    candidates: [
      {
        ticket: 'BOS-1',
        pr: 1,
        url: 'https://github.com/o/r/pull/1',
        headSha: SHA_OF(1),
        repo: REPO,
        claim: 'none',
      },
    ],
    skipped: [],
    mergeRetries: [],
  })
})

test('candidates: a candidate carries its PR title, so a session made for it is named after it', async () => {
  const pr = {
    number: 1,
    url: 'https://github.com/o/r/pull/1',
    body: ticketBody('BOS-1'),
    headRefOid: SHA_OF(1),
    isDraft: false,
    title: 'feat: label sessions',
  }
  const w = candidateWorld({ prs: [pr] })
  const { candidates: found } = await candidates({ repo: REPO }, candDeps(w))
  assert.equal(found[0]?.title, 'feat: label sessions')
})

test('candidates: the skip rules — verified, claimed, stale and waiting admitted, CI, draft, no PR, ambiguous', async () => {
  const ids = [1, 2, 3, 4, 5, 6]
  const tickets = [...ids, 7, 8, 9, 10].map((n) => ({
    identifier: `BOS-${n}`,
    labels: ['agent-build'],
    attachments: [],
  }))
  const prs = ids.map((n) => ({
    number: n,
    url: `https://github.com/o/r/pull/${n}`,
    body: ticketBody(`BOS-${n}`),
    headRefOid: SHA_OF(n),
    isDraft: false,
  }))
  // BOS-7: draft. BOS-8: no PR. BOS-9: two open PRs. BOS-10: attached PR whose body names BOS-1.
  prs.push({
    number: 7,
    url: 'u7',
    body: ticketBody('BOS-7'),
    headRefOid: SHA_OF(7),
    isDraft: true,
  })
  prs.push({
    number: 90,
    url: 'u90',
    body: ticketBody('BOS-9'),
    headRefOid: SHA_OF(90),
    isDraft: false,
  })
  prs.push({
    number: 91,
    url: 'u91',
    body: ticketBody('BOS-9'),
    headRefOid: SHA_OF(91),
    isDraft: false,
  })
  tickets[9].attachments = [{ url: 'https://github.com/o/r/pull/1' }]
  const w = candidateWorld({
    tickets,
    prs,
    statuses: {
      [SHA_OF(1)]: verifyStatus('success', 'verified'),
      [SHA_OF(2)]: verifyStatus('pending', 'verifying… t1', 60_000),
      [SHA_OF(3)]: verifyStatus('pending', 'verifying… t1', CLAIM_STALE_AFTER_MS + 1),
      [SHA_OF(4)]: verifyStatus('pending', 'waiting: ci-not-settled'),
    },
    rollups: {
      5: [{ name: 'ci', status: 'IN_PROGRESS', conclusion: '' }],
      6: [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }],
    },
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.pr, c.claim]),
    [
      [3, 'stale'],
      [4, 'waiting'],
    ],
  )
  const reasons = Object.fromEntries(r.skipped.map((s) => [s.ticket, s.reason]))
  assert.deepEqual(reasons, {
    'BOS-1': 'verified',
    'BOS-2': 'claimed',
    'BOS-5': 'ci-unsettled',
    'BOS-6': 'ci-red',
    'BOS-7': 'draft',
    'BOS-8': 'no-open-pr',
    'BOS-9': 'ambiguous-pr',
    'BOS-10': 'ambiguous-pr',
  })
})

test('candidates: an attachment links a PR whose body carries no ticket line', async () => {
  const w = candidateWorld({
    tickets: [
      {
        identifier: 'BOS-4',
        labels: ['agent-build'],
        attachments: [{ url: 'https://github.com/O/R/pull/12' }],
      },
    ],
    prs: [
      { number: 12, url: 'u12', body: 'no ticket line', headRefOid: SHA_OF(12), isDraft: false },
    ],
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.ticket, c.pr]),
    [['BOS-4', 12]],
  )
})

test('candidates: a parked needs-human head is excluded unless approval hands it back', async () => {
  const nh = (n) => ({
    identifier: `BOS-${n}`,
    labels: ['agent-build', 'needs-human'],
    attachments: [],
  })
  const w = candidateWorld({
    tickets: [nh(1), nh(2), nh(3), nh(4)],
    statuses: {
      [SHA_OF(2)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(3)]: verifyStatus('failure', 'defect: 2 finding(s), needs human'),
      [SHA_OF(4)]: verifyStatus('pending', 'needs human: no-receipt'),
    },
    // A review approval hands BOS-2 and BOS-3 back; BOS-4 is still parked.
    reviews: { 2: 'APPROVED', 3: 'APPROVED' },
    labels: { 'BOS-2': ['needs-human'], 'BOS-3': ['needs-human'], 'BOS-4': ['needs-human'] },
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.equal(w.probes.length, 1, 'only the defect probes the tracker')
  assert.deepEqual(
    r.candidates.map((c) => ({ pr: c.pr, approval: c.approval, waive: c.waive })),
    [
      { pr: 1, approval: undefined, waive: undefined },
      { pr: 2, approval: 'policy-park-approved', waive: 'partial-build' },
      { pr: 3, approval: 'reverify', waive: undefined },
    ],
  )
  assert.deepEqual(
    r.skipped.map((s) => [s.ticket, s.reason]),
    [['BOS-4', 'parked']],
  )
})

test('candidates: warmed reads give the unwarmed answer, never cost more reads, and serve every read the loop is sure to make', async () => {
  const nh = (n) => ({
    identifier: `BOS-${n}`,
    labels: ['agent-build', 'needs-human'],
    attachments: [],
  })
  const scan = () =>
    candidateWorld({
      tickets: [nh(1), nh(2), nh(3), nh(4)],
      statuses: {
        [SHA_OF(2)]: verifyStatus('pending', 'needs human: partial-build'),
        [SHA_OF(3)]: verifyStatus('failure', 'defect: 2 finding(s), needs human'),
        [SHA_OF(4)]: verifyStatus('pending', 'needs human: no-receipt'),
      },
      reviews: { 2: 'APPROVED', 3: 'APPROVED' },
      labels: { 'BOS-2': ['needs-human'], 'BOS-3': ['needs-human'], 'BOS-4': ['needs-human'] },
    })
  const cold = scan()
  const want = await candidates({ repo: REPO }, candDeps(cold))

  const w = scan()
  const sync = []
  const warmed = []
  const r = await candidates(
    { repo: REPO },
    {
      ...candDeps(w),
      read: (command, args, opts) => {
        sync.push(args)
        return w.read(command, args, opts)
      },
      readAsync: async (command, args, opts) => {
        warmed.push(args)
        return w.read(command, args, opts)
      },
    },
  )
  assert.deepEqual(r, want)
  const perPr = (args) =>
    (args[0] === 'pr' && args[1] === 'view') || /\/(statuses|comments)\?/.test(String(args[1]))
  // The rollups of the heads approval hands back come from the batched read, so every per-PR read
  // the loop makes was warmed.
  assert.deepEqual(
    sync.filter(perPr).map((args) => [args[2], args.at(-1)]),
    [],
    'no per-PR read is made outside the warm',
  )
  const key = (args) => JSON.stringify(args)
  assert.equal(new Set(warmed.map(key)).size, warmed.length, 'each read warmed once')
  assert.ok(
    warmed.length + sync.length <= cold.calls.length,
    `${warmed.length + sync.length} reads warmed and cached, against ${cold.calls.length} cold`,
  )
})

test('candidates: --pr-urls skips every other PR as remote-session before any read of its own', async () => {
  const w = candidateWorld({
    tickets: [1, 2, 3].map((n) => ({
      identifier: `BOS-${n}`,
      labels: ['agent-build'],
      attachments: [],
    })),
  })
  const r = await candidates({ repo: REPO, prUrls: ['https://github.com/o/r/pull/2'] }, candDeps(w))
  assert.deepEqual(
    r.candidates.map((c) => c.pr),
    [2],
  )
  assert.deepEqual(
    r.skipped.filter((s) => s.reason === 'remote-session'),
    [
      { ticket: 'BOS-1', pr: 1, reason: 'remote-session' },
      { ticket: 'BOS-3', pr: 3, reason: 'remote-session' },
    ],
  )
  assert.deepEqual(
    r.admission.map(({ pr, state }) => ({ pr, state })),
    [
      { pr: 1, state: 'admitted' },
      { pr: 2, state: 'admitted' },
      { pr: 3, state: 'admitted' },
    ],
  )
  const named = (n) =>
    w.calls.filter((c) => c.args.includes(String(n)) || c.args.some((a) => a.includes(SHA_OF(n))))
  // The batched read carries the listed PR's status and rollup too, so no PR costs a read of its own.
  assert.deepEqual([named(1), named(2), named(3)], [[], [], []])
  assert.equal(openPrsReads(w).length, 1)
})

test('candidates: --pr-urls parses a comma list and drops empty entries', () => {
  assert.deepEqual(
    parseCandidateFlags(['--pr-urls', 'https://x/pull/1,,https://x/pull/2']).prUrls,
    ['https://x/pull/1', 'https://x/pull/2'],
  )
  assert.deepEqual(parseCandidateFlags(['--pr-urls', '']).prUrls, [])
  assert.equal(parseCandidateFlags([]).prUrls, undefined)
})

test('candidates: excluded URLs skip parked, retry and ticketless PRs before their own reads', async () => {
  const w = candidateWorld({
    tickets: [fpTicket(1), fpTicket(2), fpTicket(3)],
    prs: [ticketedPr(1, 'BOS-1'), ticketedPr(2, 'BOS-2'), ticketedPr(3, 'BOS-3'), cronPr(5)],
    statuses: {
      [SHA_OF(2)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(3)]: verifyStatus('success', 'verified', MERGE_RETRY_AFTER_MS + 1),
    },
    sessions: [{ id: 's5', pr_url: 'https://github.com/o/r/pull/5', tracker_id: null }],
  })
  const r = await candidates(
    { repo: REPO, excludePrUrls: [2, 3, 5].map((n) => `https://github.com/o/r/pull/${n}`) },
    { ...candDeps(w), readAsync: async (...args) => w.read(...args) },
  )
  assert.deepEqual(
    r.candidates.map((c) => c.pr),
    [1],
  )
  assert.deepEqual(r.mergeRetries, [])
  assert.deepEqual(r.skipped, [
    { ticket: 'BOS-2', pr: 2, reason: 'remote-session' },
    { ticket: 'BOS-3', pr: 3, reason: 'remote-session' },
    { ticket: null, pr: 5, reason: 'remote-session' },
  ])
  assert.deepEqual(
    w.calls.filter((c) => c.command === 'gh' && !isOpenPrsRead(c.command, c.args)),
    [],
  )
  assert.equal(
    w.queries.length,
    2,
    'admission reads attachment claims for excluded factory PRs too',
  )
  assert.equal(r.admission.find((entry) => entry.pr === 5).state, 'admitted')
})

test('candidates: excluded rows do not affect the quiet fingerprint and an archived owner reopens them', async () => {
  const options = { repo: REPO, excludePrUrls: ['https://github.com/o/r/pull/2'] }
  const world = (mergeStates) =>
    candidateWorld({ tickets: [fpTicket(1), fpTicket(2)], mergeStates })
  const first = await candidates(options, candDeps(world()))
  const remoteChanged = await candidates(
    { ...options, quietFingerprint: first.fingerprint },
    candDeps(world({ 2: 'DIRTY' })),
  )
  assert.equal(remoteChanged.unchanged, true)
  assert.equal(remoteChanged.fingerprint, first.fingerprint)
  const archived = await candidates(
    { repo: REPO, excludePrUrls: [], quietFingerprint: first.fingerprint },
    candDeps(world()),
  )
  assert.notEqual(archived.fingerprint, first.fingerprint)
  assert.equal(archived.unchanged, undefined)
  assert.deepEqual(
    archived.candidates.map((c) => c.pr),
    [1, 2],
  )
})

test('candidates: --exclude-pr-urls parses comma lists and rejects --pr-urls together', () => {
  assert.deepEqual(
    parseCandidateFlags(['--exclude-pr-urls', 'https://x/pull/1,,https://x/pull/2']).excludePrUrls,
    ['https://x/pull/1', 'https://x/pull/2'],
  )
  assert.deepEqual(parseCandidateFlags(['--exclude-pr-urls', '']).excludePrUrls, [])
  assert.equal(parseCandidateFlags([]).excludePrUrls, undefined)
  assert.throws(() => parseCandidateFlags(['--pr-urls', '', '--exclude-pr-urls', '']), UsageError)
})

// The newest status first; `at` is ms ago.
const verifyNodes = (...nodes) =>
  nodes.map(([state, description, at]) => ({
    context: 'boss/verify',
    state,
    description,
    updated_at: iso(at),
  }))

test('candidates: needs-human holds only a head its own park stands on', async () => {
  const nh = (n) => ({
    identifier: `BOS-${n}`,
    labels: ['agent-build', 'needs-human'],
    attachments: [],
  })
  const w = candidateWorld({
    tickets: [1, 2, 3, 4, 5, 6].map(nh),
    statuses: {
      // BOS-1: a new head with no verify status. BOS-2: the park sits on an older head only.
      [SHA_OF(102)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(3)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(4)]: verifyNodes(
        ['pending', 'waiting: stack-busy', 1000],
        ['pending', 'needs human: no-receipt', 5000],
      ),
      [SHA_OF(5)]: verifyNodes(
        ['pending', 'waiting: stack-busy', 1000],
        ['failure', 'defect: 1 finding(s)', 5000],
      ),
      [SHA_OF(6)]: verifyNodes(
        ['pending', 'verifying… t0k3n', 3_600_000],
        ['failure', 'defect: 2 finding(s), needs human', 3_700_000],
      ),
    },
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.ticket, c.headSha, c.claim]),
    [
      ['BOS-1', SHA_OF(1), 'none'],
      ['BOS-2', SHA_OF(2), 'none'],
      ['BOS-5', SHA_OF(5), 'waiting'],
    ],
  )
  assert.deepEqual(
    r.skipped.map((s) => [s.ticket, s.reason]),
    [
      ['BOS-3', 'parked'],
      ['BOS-4', 'needs-human'],
      ['BOS-6', 'needs-human'],
    ],
  )
})

test("candidates: a needs-human head's park check reuses the head's one statuses read", async () => {
  const w = candidateWorld({
    tickets: [{ identifier: 'BOS-1', labels: ['agent-build', 'needs-human'], attachments: [] }],
    statuses: { [SHA_OF(1)]: verifyStatus('pending', 'waiting: stack-busy') },
  })
  const read = w.read
  let statusReads = 0
  w.read = (command, args, o) => {
    if (command === 'gh' && args[0] === 'api' && /\/statuses/.test(args[1]) && ++statusReads > 1)
      return { ok: false, error: 'exit-1', exit: 1, output: '' }
    return read(command, args, o)
  }
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.ticket, c.claim]),
    [['BOS-1', 'waiting']],
  )
  assert.deepEqual(r.skipped, [])
  assert.equal(statusReads, 1)
})

// Restated for the batched read (KTD-2): the per-head statuses and rollup reads this test once failed
// are no longer made, so the unreadable evidence is a malformed node in the batch instead.
test('candidates: unreadable per-head evidence is unknown:<what>, never a candidate', async () => {
  const w = candidateWorld({
    tickets: [1, 2].map((n) => ({
      identifier: `BOS-${n}`,
      labels: ['agent-build'],
      attachments: [],
    })),
    malformed: { status: [1], rollup: [2] },
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(r.candidates, [])
  assert.deepEqual(
    r.skipped.map((s) => s.reason),
    ['unknown:status', 'unknown:rollup'],
  )
  assert.deepEqual([w.statusReads(), rollupViews(w)], [[], []])
})

test('candidates: a PR the batch cannot stand for reads its own status and rollup, with the old outcomes', async () => {
  const tickets = [1, 2, 3, 4].map((n) => ({
    identifier: `BOS-${n}`,
    labels: ['agent-build'],
    attachments: [],
  }))
  const scan = (opts) =>
    candidateWorld({
      tickets,
      rollups: { 3: [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }] },
      ...opts,
    })
  const want = await candidates({ repo: REPO }, candDeps(scan()))
  for (const [name, opts, gapped] of [
    [
      'an error under one PR',
      {
        batchErrors: [
          { message: 'timeout', path: ['repository', 'pullRequests', 'nodes', 2, 'commits'] },
        ],
      },
      3,
    ],
    ['more contexts than one page', { gaps: { contexts: [2] } }, 2],
    ['a last commit that is not the head', { gaps: { head: [4] } }, 4],
  ]) {
    const w = scan(opts)
    const r = await candidates(
      { repo: REPO },
      candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
    )
    assert.deepEqual(
      { candidates: r.candidates, skipped: r.skipped, mergeRetries: r.mergeRetries },
      { candidates: want.candidates, skipped: want.skipped, mergeRetries: want.mergeRetries },
      name,
    )
    assert.deepEqual(
      w.statusReads(),
      [`repos/o/r/commits/${SHA_OF(gapped)}/statuses?per_page=100`],
      name,
    )
    assert.deepEqual(
      w.calls.filter((c) => c.command === 'boss' && c.args[0] === 'pr').map((c) => c.args[2]),
      [String(gapped)],
      name,
    )
    assert.deepEqual(rollupViews(w), [], name)
  }
  // The fallback keeps today's failure paths: an unreadable statuses or rollup read on that PR.
  const failed = await candidates(
    { repo: REPO },
    candDeps(scan({ gaps: { head: [1, 2] }, statusFails: [SHA_OF(1)], viewFails: [2] })),
  )
  assert.deepEqual(
    failed.skipped.map((s) => [s.pr, s.reason]),
    [
      [1, 'unknown:status'],
      [2, 'unknown:rollup'],
      [3, 'ci-red'],
    ],
  )
})

test('candidates: one batched read serves discovery; only parked and needs-human-under-claim heads read their own', async () => {
  const ticket = (n, labels = ['agent-build']) => ({
    identifier: `BOS-${n}`,
    labels,
    attachments: [],
  })
  const w = candidateWorld({
    tickets: [
      ticket(1),
      ticket(2, ['agent-build', 'needs-human']),
      ticket(3),
      ticket(4),
      ticket(5, ['agent-build', 'needs-human']),
      ticket(6),
    ],
    statuses: {
      [SHA_OF(1)]: verifyStatus('success', 'verified'),
      [SHA_OF(2)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(3)]: verifyStatus('pending', 'waiting: ci-not-settled'),
      [SHA_OF(4)]: verifyStatus('pending', 'verifying… t1', 60_000),
      [SHA_OF(5)]: verifyNodes(
        ['pending', 'waiting: stack-busy', 1000],
        ['pending', 'needs human: no-receipt', 5000],
      ),
    },
    labels: { 'BOS-2': ['needs-human'], 'BOS-5': ['needs-human'] },
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.pr, c.claim]),
    [
      [3, 'waiting'],
      [6, 'none'],
    ],
  )
  assert.deepEqual(
    r.skipped.map((s) => [s.pr, s.reason]),
    [
      [1, 'verified'],
      [2, 'parked'],
      [4, 'claimed'],
      [5, 'needs-human'],
    ],
  )
  assert.equal(openPrsReads(w).length, 1, 'one GraphQL discovery read')
  assert.deepEqual([prListReads(w), rollupViews(w)], [[], []])
  assert.deepEqual(w.statusReads().sort(), [`repos/o/r/commits/${SHA_OF(5)}/statuses?per_page=100`])
  const views = w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'view')
  assert.deepEqual(
    views.map((c) => c.args[2]),
    [],
    'the batched park needs no PR read',
  )
  assert.deepEqual(
    w.calls.filter((c) => /\/comments\?/.test(String(c.args[1]))).map((c) => c.args[1]),
    ['repos/o/r/issues/2/comments?per_page=100'],
  )
})

test('candidates: batched parks cost only comments, and report ordered phases', async () => {
  const tickets = Array.from({ length: 12 }, (_, i) => ({
    identifier: `BOS-${i + 1}`,
    labels: ['agent-build', 'needs-human'],
    attachments: [],
  }))
  const statuses = Object.fromEntries(
    tickets.map((_, i) => [SHA_OF(i + 1), verifyStatus('pending', 'needs human: no-receipt')]),
  )
  const w = candidateWorld({ tickets, statuses })
  const phases = []
  const result = await candidates(
    { repo: REPO },
    { ...candDeps(w), phase: (name) => phases.push(name) },
  )
  assert.equal(result.candidates.length, 0)
  assert.equal(result.skipped.filter((s) => s.reason === 'parked').length, tickets.length)
  assert.equal(openPrsReads(w).length, 1)
  assert.equal(w.calls.filter((c) => /\/comments\?/.test(String(c.args[1]))).length, tickets.length)
  assert.deepEqual(w.statusReads(), [])
  assert.deepEqual(
    w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'view'),
    [],
  )
  assert.deepEqual(w.probes, [])
  assert.deepEqual(phases, [
    'config',
    'tracker',
    'open-prs',
    'fingerprint',
    'admission',
    'warm',
    ...tickets.map((_, i) => `approval ${i + 1}`),
  ])
})

test('candidates: a gapped park retains status, PR and comment reads', async () => {
  const w = candidateWorld({
    statuses: { [SHA_OF(1)]: verifyStatus('pending', 'needs human: no-receipt') },
    gaps: { head: [1] },
  })
  const result = await candidates({ repo: REPO }, candDeps(w))
  assert.equal(result.skipped[0].reason, 'parked')
  assert.equal(w.statusReads().length, 1)
  assert.equal(w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'view').length, 1)
  assert.equal(w.calls.filter((c) => /\/comments\?/.test(String(c.args[1]))).length, 1)
})

test('candidates: rollup phase follows warm for an unparked head', async () => {
  const phases = []
  await candidates(
    { repo: REPO },
    { ...candDeps(candidateWorld()), phase: (name) => phases.push(name) },
  )
  assert.deepEqual(phases, [
    'config',
    'tracker',
    'open-prs',
    'fingerprint',
    'admission',
    'warm',
    'rollup 1',
  ])
})

test('candidates: the batched read pages newest first by cursor and stops at the 200-PR cap', async () => {
  const prsOf = (count) =>
    Array.from({ length: count }, (_, i) => {
      const n = count - i
      return {
        number: n,
        url: `https://github.com/o/r/pull/${n}`,
        body: ticketBody(`BOS-${n}`),
        headRefOid: SHA_OF(n),
        isDraft: false,
      }
    })
  const ticket = (n) => ({ identifier: `BOS-${n}`, labels: ['agent-build'], attachments: [] })

  const w = candidateWorld({ tickets: [ticket(1), ticket(150)], prs: prsOf(150) })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => c.pr),
    Array.from({ length: 150 }, (_, i) => i + 1),
  )
  const pages = openPrsReads(w)
  assert.equal(pages.length, 2)
  assert.equal(
    pages[0].args.some((a) => a.startsWith('cursor=')),
    false,
  )
  assert.equal(pages[1].args.includes('cursor=100'), true)
  assert.match(OPEN_PRS_QUERY, /orderBy: \{field: CREATED_AT, direction: DESC\}/)
  assert.match(OPEN_PRS_QUERY, /first: 100/)

  // The 50 oldest of 250 open PRs are past the cap: BOS-1's PR is not seen at all.
  const capped = candidateWorld({ tickets: [ticket(1), ticket(250)], prs: prsOf(250) })
  const c = await candidates({ repo: REPO }, candDeps(capped))
  assert.equal(openPrsReads(capped).length, 2)
  assert.deepEqual(
    c.candidates.map((x) => x.pr),
    Array.from({ length: 200 }, (_, i) => i + 51),
  )
  assert.deepEqual(c.skipped, [{ ticket: 'BOS-1', reason: 'no-open-pr' }])
})

test('mapOpenPrs maps a page into the per-head reads’ shapes', () => {
  const pr = {
    number: 3,
    url: 'u3',
    body: ticketBody('BOS-3'),
    headRefOid: SHA_OF(3),
    isDraft: false,
    title: 't',
    headRefName: 'feat/x',
    baseRefName: 'main',
  }
  const rollup = [
    { name: 'ci', status: 'COMPLETED', conclusion: 'SUCCESS', workflowName: 'CI' },
    { context: 'boss/verify', state: 'PENDING', startedAt: iso(1000) },
    { context: 'ext/ci', state: 'SUCCESS', targetUrl: 'https://x', startedAt: iso(2000) },
  ]
  const node = openPrsNode(pr, {
    statuses: verifyStatus('pending', 'waiting: ci-not-settled', 5000),
    rollup,
    baseTip: OTHER,
    mergeStateStatus: 'BLOCKED',
    updatedAt: iso(10),
  })
  const page = (nodes, extra = {}) => ({
    data: {
      repository: { pullRequests: { pageInfo: { hasNextPage: false, endCursor: 'x' }, nodes } },
    },
    ...extra,
  })
  const { rows, hasNextPage } = mapOpenPrs(page([node]))
  assert.equal(hasNextPage, false)
  assert.equal(rows[0].reviewDecision, '')
  for (const value of [null, {}, 7, 'approved']) {
    assert.equal(mapOpenPrs(page([{ ...node, reviewDecision: value }])).rows[0].reviewDecision, '')
  }
  assert.equal(
    mapOpenPrs(page([{ ...node, reviewDecision: 'APPROVED' }])).rows[0].reviewDecision,
    'APPROVED',
  )
  const [row] = rows
  assert.deepEqual(row.pr, {
    number: 3,
    url: 'u3',
    title: 't',
    body: ticketBody('BOS-3'),
    headRefOid: SHA_OF(3),
    headRefName: 'feat/x',
    isDraft: false,
    baseRefName: 'main',
    isCrossRepository: false,
    author: null,
    labels: [],
  })
  assert.deepEqual(
    [row.mergeStateStatus, row.updatedAt, row.baseTip, row.gap],
    ['BLOCKED', iso(10), OTHER, null],
  )
  // State lower-cased and createdAt read as updatedAt, as the REST status read gives it.
  assert.deepEqual(row.status, {
    state: 'pending',
    description: 'waiting: ci-not-settled',
    updatedAt: iso(5000),
  })
  assert.deepEqual(classifyHeadStatus(row.status, NOW), { claim: 'waiting' })
  // The rollup in `gh pr view` form; boss/* is still excluded by classifyHeadCi, so this is green.
  assert.deepEqual(row.view.statusCheckRollup, [
    {
      __typename: 'CheckRun',
      name: 'ci',
      status: 'COMPLETED',
      conclusion: 'SUCCESS',
      startedAt: '',
      completedAt: '',
      detailsUrl: '',
      workflowName: 'CI',
    },
    {
      __typename: 'StatusContext',
      context: 'boss/verify',
      state: 'PENDING',
      targetUrl: '',
      startedAt: iso(1000),
    },
    {
      __typename: 'StatusContext',
      context: 'ext/ci',
      state: 'SUCCESS',
      targetUrl: 'https://x',
      startedAt: iso(2000),
    },
  ])
  assert.equal(classifyHeadCi(row.view, SHA_OF(3)), null)

  // No boss/verify status is no claim; no rollup at all is an empty one.
  const bare = mapOpenPrs(page([openPrsNode(pr, {})])).rows[0]
  assert.equal(bare.status, null)
  assert.deepEqual(classifyHeadStatus(bare.status, NOW), { claim: 'none' })
  const noRollup = structuredClone(node)
  noRollup.commits.nodes[0].commit.statusCheckRollup = null
  assert.deepEqual(mapOpenPrs(page([noRollup])).rows[0].view.statusCheckRollup, [])

  // Malformed nodes are unknown, never "none" or green.
  const broken = mapOpenPrs(page([openPrsNode(pr, { broken: { status: true, rollup: true } })]))
    .rows[0]
  assert.deepEqual([broken.status, broken.view, broken.gap], [undefined, null, null])

  // Gaps: an error under one PR, a last commit that is not the head, contexts past one page.
  const errored = mapOpenPrs(
    page([node, node], {
      errors: [{ message: 'x', path: ['repository', 'pullRequests', 'nodes', 1, 'commits'] }],
    }),
  ).rows
  assert.deepEqual(
    errored.map((x) => x.gap),
    [null, 'error'],
  )
  assert.equal(mapOpenPrs(page([openPrsNode(pr, { broken: { head: true } })])).rows[0].gap, 'head')
  assert.equal(
    mapOpenPrs(page([openPrsNode(pr, { broken: { contexts: true } })])).rows[0].gap,
    'contexts',
  )

  // The whole page is unreadable: no data, an error naming no single PR, a null PR, no page info.
  for (const payload of [
    null,
    'text',
    { errors: [{ message: 'boom' }] },
    page([node], { errors: [{ message: 'x', path: ['repository'] }] }),
    page([null]),
    { data: { repository: { pullRequests: { nodes: [] } } } },
  ])
    assert.throws(() => mapOpenPrs(payload), /open-PR read is unreadable/, JSON.stringify(payload))
})

// ---------------------------------------------------------------------------
// The tick fingerprint.

const fpRows = (nodes) =>
  mapOpenPrs({
    data: { repository: { pullRequests: { pageInfo: { hasNextPage: false }, nodes } } },
  }).rows
const fpPr = (n, extra = {}) => ({
  number: n,
  url: `https://github.com/o/r/pull/${n}`,
  body: ticketBody(`BOS-${n}`),
  headRefOid: SHA_OF(n),
  isDraft: false,
  ...extra,
})
const fpTicket = (n, extra = {}) => ({
  identifier: `BOS-${n}`,
  labels: ['agent-build'],
  attachments: [],
  ...extra,
})
// Three heads: a waiting one with pending CI, a parked one on main, a verified one on release.
const fpNodes = (over = {}) => [
  openPrsNode(fpPr(1, over.pr1), {
    statuses: verifyStatus('pending', 'waiting: ci-not-settled'),
    rollup: [
      { name: 'ci', status: 'IN_PROGRESS', conclusion: '' },
      { context: 'boss/verify', state: 'PENDING', startedAt: iso(1000) },
    ],
    ...over.node1,
  }),
  openPrsNode(fpPr(2), {
    statuses: verifyStatus('pending', 'needs human: partial-build'),
    rollup: green,
    baseTip: BASE,
    ...over.node2,
  }),
  openPrsNode(fpPr(3, { baseRefName: 'release' }), {
    statuses: verifyStatus('success', 'verified'),
    rollup: green,
    baseTip: OTHER,
    ...over.node3,
  }),
]
const fpInput = (over = {}) => ({
  tickets: [fpTicket(1), fpTicket(2), fpTicket(3)],
  rows: fpRows(fpNodes()),
  sessions: [{ id: 's1', pr_url: 'https://github.com/o/r/pull/1' }],
  claimed: 'unread',
  repo: REPO,
  salt: 'salt-1',
  now: NOW,
  ...over,
})

test('tickFingerprint moves with every signal a verdict rests on, and only with those', () => {
  const base = tickFingerprint(fpInput())
  assert.match(base, /^[0-9a-f]{64}$/)
  assert.equal(tickFingerprint(fpInput()), base, 'deterministic')
  const changes = [
    ['a ticket enters review', { tickets: [fpTicket(1), fpTicket(2), fpTicket(3), fpTicket(4)] }],
    ['a ticket leaves review', { tickets: [fpTicket(1), fpTicket(2)] }],
    [
      'a label changes',
      {
        tickets: [
          fpTicket(1, { labels: ['agent-build', 'needs-human'] }),
          fpTicket(2),
          fpTicket(3),
        ],
      },
    ],
    [
      'an attached PR changes',
      {
        tickets: [
          fpTicket(1, { attachments: [{ url: 'https://github.com/o/r/pull/9' }] }),
          fpTicket(2),
          fpTicket(3),
        ],
      },
    ],
    ['a head moves', { rows: fpRows(fpNodes({ pr1: { headRefOid: SHA_OF(11) } })) }],
    ['updatedAt moves', { rows: fpRows(fpNodes({ node1: { updatedAt: iso(5) } })) }],
    [
      'the merge state changes',
      { rows: fpRows(fpNodes({ node1: { mergeStateStatus: 'DIRTY' } })) },
    ],
    [
      'the verify state changes',
      {
        rows: fpRows(
          fpNodes({ node1: { statuses: verifyStatus('failure', 'waiting: ci-not-settled') } }),
        ),
      },
    ],
    [
      'the verify description changes',
      {
        rows: fpRows(
          fpNodes({ node1: { statuses: verifyStatus('pending', 'waiting: stack-busy') } }),
        ),
      },
    ],
    [
      'the parked head’s base tip moves',
      { rows: fpRows(fpNodes({ node2: { baseTip: MERGED_SHA } })) },
    ],
    [
      'a live session appears',
      {
        sessions: [
          { id: 's1', pr_url: 'https://github.com/o/r/pull/1' },
          { id: 's2', pr_url: 'https://github.com/o/r/pull/2' },
        ],
      },
    ],
    ['a live session disappears', { sessions: [] }],
    ['the session list turns unreadable', { sessions: null }],
    ['the version salt changes', { salt: 'salt-2' }],
    [
      'an off-review ticket is reassigned',
      { tickets: [fpTicket(1), fpTicket(2), { ...fpTicket(3), assigneeId: 'user-2' }] },
    ],
  ]
  for (const [name, over] of changes) assert.notEqual(tickFingerprint(fpInput(over)), base, name)

  // CI settling under a pending `waiting:` status: the raw rollup state counts boss/verify and stays
  // PENDING, but the CI class (boss/* excluded) moves, and so does the fingerprint.
  const settled = fpNodes({
    node1: {
      rollup: [
        { name: 'ci', status: 'COMPLETED', conclusion: 'SUCCESS' },
        { context: 'boss/verify', state: 'PENDING', startedAt: iso(1000) },
      ],
    },
  })
  const [before] = fpRows(fpNodes())
  const [after] = fpRows(settled)
  assert.deepEqual(
    [classifyHeadCi(before.view, SHA_OF(1)), classifyHeadCi(after.view, SHA_OF(1))],
    ['ci-unsettled', null],
  )
  assert.notEqual(tickFingerprint(fpInput({ rows: fpRows(settled) })), base, 'CI class moves')

  // A base no parked head stands on is not part of it.
  assert.equal(
    tickFingerprint(fpInput({ rows: fpRows(fpNodes({ node3: { baseTip: MERGED_SHA } })) })),
    base,
    'an unparked head’s base tip moving changes nothing',
  )

  // Time alone: a live claim going stale, a verified head coming due for a merge retry.
  const claim = (now) =>
    tickFingerprint(
      fpInput({
        rows: fpRows(
          fpNodes({ node1: { statuses: verifyStatus('pending', 'verifying… t1', 60_000) } }),
        ),
        now,
      }),
    )
  assert.equal(claim(NOW + 1000), claim(NOW), 'a live claim still live')
  assert.notEqual(
    claim(NOW + CLAIM_STALE_AFTER_MS),
    claim(NOW),
    'a claim crossing CLAIM_STALE_AFTER_MS',
  )
  const verified = (now) => tickFingerprint(fpInput({ now }))
  assert.notEqual(
    verified(NOW + MERGE_RETRY_AFTER_MS),
    verified(NOW),
    'a verified head due a merge retry',
  )

  // Order does not matter.
  const shuffled = fpInput()
  shuffled.rows = [...shuffled.rows].reverse()
  shuffled.tickets = [...shuffled.tickets].reverse()
  shuffled.tickets[0] = {
    ...shuffled.tickets[0],
    labels: [...shuffled.tickets[0].labels].reverse(),
  }
  assert.equal(tickFingerprint(shuffled), base)
})

test('fingerprintSalt moves with the config and the scan scope', () => {
  const salt = fingerprintSalt({ config: { a: 1 }, query: { state: 'In Review' }, limit: 25 })
  assert.equal(
    fingerprintSalt({ config: { a: 1 }, query: { state: 'In Review' }, limit: 25 }),
    salt,
  )
  assert.notEqual(
    fingerprintSalt({ config: { a: 2 }, query: { state: 'In Review' }, limit: 25 }),
    salt,
  )
  assert.notEqual(fingerprintSalt({ config: { a: 1 }, query: { state: 'Done' }, limit: 25 }), salt)
  assert.notEqual(
    fingerprintSalt({ config: { a: 1 }, query: { state: 'In Review' }, limit: 3 }),
    salt,
  )
})

// A world whose tick would otherwise make per-PR reads: a parked head and a needs-human head under a
// wait, plus a verified head due a merge retry.
const quietWorld = (opts = {}) =>
  candidateWorld({
    tickets: [
      fpTicket(1),
      fpTicket(2, { labels: ['agent-build', 'needs-human'] }),
      fpTicket(3, { labels: ['agent-build', 'needs-human'] }),
      fpTicket(4),
    ],
    statuses: {
      [SHA_OF(2)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(3)]: verifyNodes(
        ['pending', 'waiting: stack-busy', 1000],
        ['pending', 'needs human: no-receipt', 5000],
      ),
      [SHA_OF(4)]: verifyStatus('success', 'verified', MERGE_RETRY_AFTER_MS + 1),
    },
    rollups: { 1: [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }] },
    ...opts,
  })

test('candidates --quiet-fingerprint: a matching tick ends after the batched read, with no per-PR read', async () => {
  const first = quietWorld()
  const full = await candidates({}, candDeps(first))
  assert.equal(full.skippable, true)
  assert.match(full.fingerprint, /^[0-9a-f]{64}$/)
  assert.ok(first.calls.filter((c) => c.command === 'gh').length > 2, 'a full tick reads per PR')

  const w = quietWorld()
  const r = await main(['candidates', '--quiet-fingerprint', full.fingerprint], candDeps(w))
  assert.deepEqual(r, {
    candidates: [],
    skipped: [],
    mergeRetries: [],
    unchanged: true,
    ranks: [],
    fingerprint: full.fingerprint,
  })
  const gh = w.calls.filter((c) => c.command === 'gh')
  assert.deepEqual(
    gh.map((c) => (isOpenPrsRead(c.command, c.args) ? 'graphql' : c.args.slice(0, 2).join(' '))),
    ['repo view', 'graphql'],
    'repo view plus one GraphQL page',
  )

  // Anything else is a full tick: a stale fingerprint, or a change since.
  const stale = await candidates({ quietFingerprint: 'f'.repeat(64) }, candDeps(quietWorld()))
  assert.equal(stale.unchanged, undefined)
  assert.deepEqual(stale.skipped, full.skipped)
  const moved = await candidates(
    { quietFingerprint: full.fingerprint },
    candDeps(quietWorld({ mergeStates: { 1: 'DIRTY' } })),
  )
  assert.equal(moved.unchanged, undefined)
  assert.notEqual(moved.fingerprint, full.fingerprint)
})

test('candidates --quiet-fingerprint: a gap, a truncated list or a named ticket never skips', async () => {
  const gapped = (opts) => quietWorld({ gaps: { contexts: [1] }, ...opts })
  const first = await candidates({}, candDeps(gapped()))
  assert.equal(first.skippable, false)
  const again = await candidates({ quietFingerprint: first.fingerprint }, candDeps(gapped()))
  assert.equal(again.unchanged, undefined)
  assert.deepEqual([again.skippable, again.skipped], [false, first.skipped])

  const prs = Array.from({ length: 250 }, (_, i) => fpPr(250 - i))
  const capped = await candidates({}, candDeps(candidateWorld({ tickets: [fpTicket(250)], prs })))
  assert.equal(capped.skippable, false, 'a truncated list is never complete')

  const ticketScan = await candidates(
    { ticket: 'BOS-1', quietFingerprint: first.fingerprint },
    candDeps(quietWorld()),
  )
  assert.equal(ticketScan.unchanged, undefined)
  assert.equal('fingerprint' in ticketScan, false)
  assert.deepEqual(
    ticketScan.skipped.map((s) => s.reason),
    ['ci-red'],
  )
})

test('candidates: a failed tracker read or open-PR read throws, never an empty list', async () => {
  await assert.rejects(
    candidates({ repo: REPO }, candDeps(candidateWorld({ trackerThrows: true }))),
    /linear unreachable/,
  )
  await assert.rejects(
    candidates({ repo: REPO }, candDeps(candidateWorld({ listFails: true }))),
    /open-PR read failed/,
  )
  // A GraphQL error that names no single PR fails the whole page.
  await assert.rejects(
    candidates(
      { repo: REPO },
      candDeps(candidateWorld({ batchErrors: [{ message: 'something went wrong' }] })),
    ),
    /open-PR read is unreadable/,
  )
  // Through the CLI: an ordinary Error (exit 1), not a UsageError (exit 2).
  const err = await main(
    ['candidates', '--repo', REPO],
    candDeps(candidateWorld({ listFails: true })),
  ).catch((e) => e)
  assert.ok(err instanceof Error && !(err instanceof UsageError))
  await assert.rejects(main(['candidates', 'BOS-1'], candDeps(candidateWorld())), UsageError)
  await assert.rejects(main(['candidates', '--limit', '0'], candDeps(candidateWorld())), UsageError)
})

test('candidates: --limit bounds fresh CI reads while status discovery continues', async () => {
  const w = candidateWorld({
    tickets: [3, 1, 2].map((n) => ({
      identifier: `BOS-${n}`,
      labels: ['agent-build'],
      attachments: [],
    })),
  })
  const r = await main(['candidates', '--repo', REPO, '--limit', '2'], candDeps(w))
  assert.deepEqual(
    r.candidates.map((c) => c.pr),
    [1, 2],
  )
  // Status discovery is the batched read, which covers #3 too; no head reads its own statuses.
  assert.deepEqual([openPrsReads(w).length, w.statusReads()], [1, []])
  assert.equal(
    w.calls.some((c) => c.args[0] === 'pr' && c.args[1] === 'view' && c.args[2] === '3'),
    false,
  )
})

test('extensionsConsulted answers the same on a first judge and a re-judge', () => {
  const facts = {
    prState: 'OPEN',
    isDraft: false,
    ci: { settled: true, green: true },
    eligibilityReasons: [],
    baseState: 'green',
    receipt: 'success',
    changedPaths: [],
    extensions: [{ name: 'boss-verify-x' }],
  }
  assert.equal(extensionsConsulted(facts), true)
  for (const extensionResults of [[], null, [{ extension: 'boss-verify-x', crashed: true }]])
    assert.equal(extensionsConsulted({ ...facts, extensionResults }), true)
  assert.equal(extensionsConsulted({ ...facts, extensions: [] }), false)
  assert.equal(extensionsConsulted({ ...facts, receipt: 'absent' }), false)
  assert.equal(extensionsConsulted({ ...facts, isDraft: true }), false)
})

// ---------------------------------------------------------------------------
// The trusted tree: extensions come from the base revision, never the PR worktree.

function writeVerifyExtension(root, name, { applies } = {}) {
  const dir = join(root, '.claude', 'skills', name)
  mkdirSync(dir, { recursive: true })
  writeFileSync(
    join(dir, 'SKILL.md'),
    [
      '---',
      `name: ${name}`,
      `description: ${name} test extension`,
      'x-boss-extension:',
      '  extends: boss-verify',
      '  role: verify',
      '  order: 10',
      ...(applies ? [`  applies: ${applies}`] : []),
      '---',
      '',
      `# ${name}`,
      '',
    ].join('\n'),
  )
}

test('judge discovers verify extensions from the trusted base tree, never the working tree', async () => {
  const head = tmp()
  const base = tmp()
  try {
    writeVerifyExtension(head, 'boss-verify-x')
    writeVerifyExtension(base, 'boss-verify-y')
    const roots = []
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(world(), {
        cwd: head,
        trustedTree: ({ baseSha, cwd }) => {
          assert.equal(baseSha, BASE)
          assert.equal(cwd, head)
          return { ok: true, root: base }
        },
        discover: (options) => {
          roots.push(options.root)
          return discoverExtensions({ ...options, builtinDir: null })
        },
      }),
    )
    assert.deepEqual(roots, [base])
    assert.equal(r.verdict, 'extensions-required')
    assert.deepEqual(r.facts.extensionsInstalled, ['boss-verify-y'])
    assert.deepEqual(r.facts.extensionsApplicable, ['boss-verify-y'])
    assert.equal(r.facts.trustedRoot, base)
    assert.equal(r.facts.extensionPaths.length, 1)
    assert.ok(r.facts.extensionPaths[0].skillPath.startsWith(base))
    assert.ok(r.facts.extensionPaths[0].dir.startsWith(base))
  } finally {
    rmSync(head, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    rmSync(base, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge runs applies as node <trustedRoot>/<applies>', async () => {
  const w = world()
  const gated = withApplies(w, { [GATED.applies]: exited(0) })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, { read: gated.read, discover: () => ({ extensions: [GATED] }) }),
  )
  assert.equal(r.verdict, 'extensions-required')
  assert.equal(r.facts.trustedRoot, TRUSTED)
  assert.deepEqual(
    gated.runs.map((run) => run.path),
    [join(TRUSTED, GATED.applies)],
  )
})

test('legacy base extensions execute UI applies and verify with their frozen context contract', async () => {
  const { repo } = gitRepo()
  const snapshots = tmp()
  const installed = tmp()
  try {
    mkdirSync(join(repo, 'lib'))
    mkdirSync(join(repo, 'scripts'))
    copyFileSync(
      new URL('./fixtures/legacy-verify-context.mjs', import.meta.url),
      join(repo, 'lib/context.mjs'),
    )
    const parse = [
      "import fs from 'node:fs'",
      "import { validateVerifyContext } from '../lib/context.mjs'",
      "const input = JSON.parse(fs.readFileSync(0, 'utf8'))",
      'const context = input.context ?? input',
      'const valid = validateVerifyContext(context)',
      'if (!valid.ok) { console.error(valid.errors.join("; ")); process.exit(2) }',
      'if (!context.changedPaths.includes("ui/Panel.tsx")) process.exit(3)',
    ]
    writeFileSync(join(repo, 'scripts/applies.mjs'), [...parse, 'process.exit(0)'].join('\n'))
    writeFileSync(
      join(repo, 'scripts/verify.mjs'),
      [
        ...parse,
        'console.log(JSON.stringify({ok:true, role:"verify", extension:"boss-verify-legacy", verdict:"pass", evidence:[{kind:"test",ref:"ui/Panel.tsx"}], findings:[], summary:"UI checked"}))',
      ].join('\n'),
    )
    writeVerifyExtension(repo, 'boss-verify-legacy', { applies: 'scripts/applies.mjs' })
    git(repo, 'add', '-A')
    git(repo, 'commit', '-q', '-m', 'legacy base')
    const base = materializeTrustedTree({
      baseSha: git(repo, 'rev-parse', 'HEAD'),
      cwd: repo,
      tmpRoot: snapshots,
    })
    assert.equal(base.ok, true)
    writeFileSync(
      join(repo, 'lib/context.mjs'),
      `export {validateVerifyContext} from ${JSON.stringify(new URL('./verify-contract.mjs', import.meta.url).href)}\n`,
    )
    writeFileSync(
      join(installed, 'applies.mjs'),
      [
        "import fs from 'node:fs'",
        "const c = JSON.parse(fs.readFileSync(0, 'utf8'))",
        'process.exit(JSON.stringify(c.uiFiles) === JSON.stringify(["ui/Panel.tsx"]) ? 0 : 2)',
      ].join('\n'),
    )
    const builtin = {
      name: 'builtin-recording',
      builtin: true,
      dir: installed,
      applies: 'applies.mjs',
    }
    const w = world({
      diff: [
        { filename: 'ui/Panel.tsx', status: 'modified', changes: 2 },
        { filename: 'ui/New.tsx', previous_filename: 'ui/Old.tsx', status: 'renamed', changes: 0 },
      ],
    })
    const real = commandReader({ cwd: repo })
    const runs = []
    const read = (command, args, opts) => {
      if (command !== process.execPath) return w.read(command, args, opts)
      const result = real(command, args, opts)
      runs.push(result)
      return result
    }
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(w, {
        read,
        cwd: repo,
        trustedTree: () => base,
        discover: () => ({
          extensions: [
            ...discoverExtensions({
              root: base.root,
              core: 'boss-verify',
              role: 'verify',
              builtinDir: null,
            }).extensions.filter((e) => e.name === 'boss-verify-legacy'),
            builtin,
          ],
        }),
      }),
    )
    assert.equal(r.verdict, 'extensions-required')
    assert.deepEqual(
      runs.map((run) => run.exit),
      [0, 0],
    )
    assert.deepEqual(r.facts.extensionsApplicable, ['boss-verify-legacy', builtin.name])
    const judgeFile = join(repo, 'judge.json')
    const contextFile = join(repo, 'intent.json')
    writeFileSync(judgeFile, JSON.stringify(r))
    writeFileSync(
      contextFile,
      JSON.stringify({ ...r.extensionEnvelope, intent: { source: 'unknown', bullets: [] } }),
    )
    const select = (isBuiltin) => {
      const out = join(repo, isBuiltin ? 'builtin.json' : 'legacy.json')
      const selected = spawnSync(
        process.execPath,
        [
          new URL('./verify-extension-envelope.mjs', import.meta.url).pathname,
          '--judge',
          judgeFile,
          '--context',
          contextFile,
          '--out',
          out,
          ...(isBuiltin ? ['--builtin'] : []),
        ],
        { encoding: 'utf8' },
      )
      assert.equal(selected.status, 0, selected.stderr)
      return JSON.parse(readFileSync(out, 'utf8'))
    }
    const legacy = select(false)
    assert.equal(Object.hasOwn(legacy, 'uiFiles'), false)
    const verified = spawnSync(process.execPath, [join(base.root, 'scripts/verify.mjs')], {
      cwd: repo,
      encoding: 'utf8',
      input: JSON.stringify({ role: 'verify', core: 'boss-verify', context: legacy }),
    })
    assert.equal(verified.status, 0, verified.stderr)
    assert.equal(JSON.parse(verified.stdout).verdict, 'pass')
    const selectedBuiltin = select(true)
    assert.deepEqual(selectedBuiltin.intent, legacy.intent)
    assert.deepEqual(recordingEnvelope(JSON.stringify(selectedBuiltin)).uiFiles, ['ui/Panel.tsx'])
  } finally {
    for (const dir of [repo, snapshots, installed])
      rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('a head-only edit to what an applies script imports changes nothing; cwd stays the checkout', async () => {
  const head = tmp()
  const base = tmp()
  try {
    // The same script in both trees; only the module it imports differs. The base copy says
    // "does not apply" (10) — but only when the cwd is the checkout (the marker is head-only).
    for (const [root, code] of [
      [base, 10],
      [head, 0],
    ]) {
      mkdirSync(join(root, 'scripts'), { recursive: true })
      writeFileSync(join(root, 'scripts', 'lib.mjs'), `export const code = ${code}\n`)
      writeFileSync(
        join(root, 'scripts', 'verify-applies.mjs'),
        [
          "import { existsSync } from 'node:fs'",
          "import { code } from './lib.mjs'",
          "process.exit(existsSync('HEAD_MARKER') ? code : 3)",
        ].join('\n'),
      )
    }
    writeFileSync(join(head, 'HEAD_MARKER'), '')
    const real = commandReader({ cwd: head })
    const w = world()
    const read = (command, args, opts) =>
      command === process.execPath ? real(command, args, opts) : w.read(command, args, opts)
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(w, {
        read,
        cwd: head,
        trustedTree: () => ({ ok: true, root: base }),
        discover: () => ({ extensions: [GATED] }),
      }),
    )
    assert.equal(r.verdict, 'pass')
    assert.deepEqual(r.facts.extensionsNotApplicable, [GATED.name])
  } finally {
    rmSync(head, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    rmSync(base, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('judge: a trusted tree reaped after discovery waits and discards what it discovered', async () => {
  const w = world()
  const gated = withApplies(w, { [GATED.applies]: exited(0) })
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, {
      read: gated.read,
      treeExists: () => false,
      discover: () => ({ extensions: [GATED, EXT] }),
    }),
  )
  assert.equal(r.verdict, 'wait')
  assert.equal(r.reason, 'trusted-tree-unavailable')
  assert.deepEqual(r.facts.extensionsInstalled, [])
  assert.equal(r.extensionEnvelope, undefined)
})

test('judge waits trusted-tree-unavailable, notes evidence-unknown, and consults no extension', async () => {
  const w = world()
  const gated = withApplies(w, { [GATED.applies]: exited(0) })
  let discovered = 0
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(w, {
      read: gated.read,
      trustedTree: () => ({ ok: false, why: 'commit-unavailable' }),
      discover: () => {
        discovered += 1
        return { extensions: [GATED, EXT] }
      },
    }),
  )
  assert.equal(r.verdict, 'wait')
  assert.equal(r.reason, 'trusted-tree-unavailable')
  assert.deepEqual(
    r.notes.map((n) => n.trigger),
    ['evidence-unknown'],
  )
  assert.equal(discovered, 0)
  assert.equal(gated.runs.length, 0)
  assert.equal(r.extensionEnvelope, undefined)
  assert.equal(r.facts.trustedRoot, '')
  assert.equal(r.facts.trustedTree, 'commit-unavailable')
  assert.deepEqual(r.facts.extensionsInstalled, [])
  assert.equal(w.mutating().length, 0)
})

const git = (cwd, ...args) => {
  const r = spawnSync(
    'git',
    ['-c', 'user.name=t', '-c', 'user.email=t@t', '-c', 'commit.gpgsign=false', ...args],
    { cwd, encoding: 'utf8' },
  )
  assert.equal(r.status, 0, `git ${args.join(' ')}: ${r.stderr}`)
  return r.stdout.trim()
}

function gitRepo() {
  const repo = tmp()
  git(repo, 'init', '-q')
  writeVerifyExtension(repo, 'boss-verify-y')
  writeFileSync(join(repo, 'a.txt'), 'base\n')
  git(repo, 'add', '-A')
  git(repo, 'commit', '-q', '-m', 'base')
  return { repo, sha: git(repo, 'rev-parse', 'HEAD') }
}

test('materializeTrustedTree extracts the commit into a content-addressed path and reuses it', () => {
  const { repo, sha } = gitRepo()
  const tmpRoot = tmp()
  try {
    // An abandoned staging sibling from a crashed run is never mistaken for the tree.
    mkdirSync(trustedTreeParent(tmpRoot), { mode: 0o700 })
    const partial = `${trustedTreePath(sha, tmpRoot)}.partial-crashed`
    mkdirSync(partial)
    writeFileSync(join(partial, 'junk'), '')
    writeFileSync(join(repo, 'a.txt'), 'working tree edit\n')

    const first = materializeTrustedTree({ baseSha: sha, cwd: repo, tmpRoot })
    assert.deepEqual(first, { ok: true, root: trustedTreePath(sha, tmpRoot), reused: false })
    assert.equal(readFileSync(join(first.root, 'a.txt'), 'utf8'), 'base\n')
    assert.ok(existsSync(join(first.root, '.claude', 'skills', 'boss-verify-y', 'SKILL.md')))
    assert.equal(existsSync(join(first.root, 'junk')), false)
    assert.ok(existsSync(partial), 'a fresh staging sibling is not reaped')

    // A reuse never writes: a marker dropped into the tree survives.
    writeFileSync(join(first.root, 'marker'), '')
    const second = materializeTrustedTree({ baseSha: sha, cwd: repo, tmpRoot })
    assert.deepEqual(second, { ok: true, root: first.root, reused: true })
    assert.ok(existsSync(join(first.root, 'marker')))

    // A snapshot, not a worktree: nothing is registered in the repo's worktree list.
    assert.equal(git(repo, 'worktree', 'list', '--porcelain').split('\n\n').length, 1)
  } finally {
    rmSync(repo, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('materializeTrustedTree reports an unfetchable commit as unavailable', () => {
  const { repo } = gitRepo()
  const tmpRoot = tmp()
  try {
    const r = materializeTrustedTree({ baseSha: 'e'.repeat(40), cwd: repo, tmpRoot })
    assert.deepEqual(r, { ok: false, why: 'commit-unavailable' })
    assert.equal(existsSync(trustedTreePath('e'.repeat(40), tmpRoot)), false)
    assert.deepEqual(materializeTrustedTree({ baseSha: 'nope', cwd: repo, tmpRoot }), {
      ok: false,
      why: 'no-base-sha',
    })
  } finally {
    rmSync(repo, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('materializeTrustedTree refuses a group/world-writable or symlinked trusted parent', () => {
  const { repo, sha } = gitRepo()
  const tmpRoot = tmp()
  try {
    const parent = trustedTreeParent(tmpRoot)
    mkdirSync(parent)
    chmodSync(parent, 0o777)
    mkdirSync(trustedTreePath(sha, tmpRoot))
    assert.deepEqual(materializeTrustedTree({ baseSha: sha, cwd: repo, tmpRoot }), {
      ok: false,
      why: 'untrusted-parent',
    })
    rmSync(parent, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    const elsewhere = join(tmpRoot, 'planted')
    mkdirSync(elsewhere, { mode: 0o700 })
    symlinkSync(elsewhere, parent)
    assert.deepEqual(materializeTrustedTree({ baseSha: sha, cwd: repo, tmpRoot }), {
      ok: false,
      why: 'untrusted-parent',
    })
  } finally {
    rmSync(repo, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('materializeTrustedTree creates a private 0700 parent', () => {
  const { repo, sha } = gitRepo()
  const tmpRoot = tmp()
  try {
    const r = materializeTrustedTree({ baseSha: sha, cwd: repo, tmpRoot })
    assert.equal(r.ok, true)
    assert.equal(statSync(trustedTreeParent(tmpRoot)).mode & 0o777, 0o700)
  } finally {
    rmSync(repo, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('the reaper renames a stale tree out of the prefixed namespace before deleting it', () => {
  const tmpRoot = tmp()
  try {
    const parent = trustedTreeParent(tmpRoot)
    mkdirSync(parent, { mode: 0o700 })
    const stale = trustedTreePath('f'.repeat(40), tmpRoot)
    mkdirSync(join(stale, 'locked'), { recursive: true })
    writeFileSync(join(stale, 'locked', 'f'), 'x')
    const old = new Date(NOW - 3 * 60 * 60 * 1000)
    utimesSync(stale, old, old)
    assert.deepEqual(reapTrustedTrees({ tmpRoot, now: NOW }), [stale])
    assert.equal(existsSync(stale), false)
    assert.deepEqual(
      readdirSync(parent).filter((n) => n.startsWith(TRUSTED_TREE_PREFIX)),
      [],
      'no prefixed path is left behind',
    )
  } finally {
    rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('the reaper removes stale trees for other bases and keeps the current one', () => {
  const { repo, sha } = gitRepo()
  const tmpRoot = tmp()
  try {
    const old = new Date(NOW - 3 * 60 * 60 * 1000)
    const current = trustedTreePath(sha, tmpRoot)
    const stale = trustedTreePath('f'.repeat(40), tmpRoot)
    const fresh = trustedTreePath('9'.repeat(40), tmpRoot)
    const unrelated = join(trustedTreeParent(tmpRoot), 'something-else')
    mkdirSync(trustedTreeParent(tmpRoot), { mode: 0o700 })
    for (const dir of [current, stale, fresh, unrelated]) mkdirSync(dir)
    for (const dir of [current, stale, unrelated]) utimesSync(dir, old, old)
    utimesSync(fresh, new Date(NOW), new Date(NOW))

    const r = materializeTrustedTree({ baseSha: sha, cwd: repo, tmpRoot, now: NOW })
    assert.deepEqual(r, { ok: true, root: current, reused: true })
    assert.ok(existsSync(current), 'the tree this call returns is never reaped')
    assert.equal(existsSync(stale), false)
    assert.ok(existsSync(fresh))
    assert.ok(existsSync(unrelated))
    assert.deepEqual(reapTrustedTrees({ tmpRoot, keep: current, now: NOW }), [])
  } finally {
    rmSync(repo, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    rmSync(tmpRoot, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

// ---------------------------------------------------------------------------
// approve: the operator verb, and the approval an operator merge records.

const trackerRemovals = (adapter) => adapter.calls.filter((c) => 'removeLabels' in c)

test('approve removes exactly the needs-human label for a standing, fully known park', async () => {
  const w = world({ statuses: parkedHuman('always-human-path,human-review:ui') })
  const adapter = fakeAdapter()
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.equal(r.approved, true)
  assert.equal(r.waives, 'always-human-path,human-review:ui')
  assert.equal(r.headSha, HEAD)
  assert.equal(r.trackerWrites, 'ok')
  assert.deepEqual(trackerRemovals(adapter), [{ issueId: 'BOS-1', removeLabels: ['needs-human'] }])
  assert.deepEqual(
    adapter.writeCalls().map((c) => Object.keys(c).sort()),
    [['issueId', 'removeLabels']],
    'approve adds nothing, comments nothing on the ticket and moves no state',
  )
  const posts = w.mutating()
  assert.equal(posts.length, 1, 'approve writes exactly one PR comment and no status')
  assert.equal(posts[0].args[3], 'repos/o/r/issues/7/comments')
  const body = posts[0].args.find((a) => a.startsWith('body=')).slice('body='.length)
  assert.ok(body.trimEnd().endsWith(approveMarker(HEAD, ['always-human-path', 'human-review:ui'])))
  assert.equal(r.approvalUrl, `${PR_URL}#issuecomment-99`)
  assert.equal(
    approveMarker(HEAD, ['partial-build']),
    `<!-- boss-approve head=${HEAD} waives=partial-build -->`,
  )
})

test('approve uses the configured needs-human label name', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const adapter = fakeAdapter({ labels: ['agent-parked'] })
  const r = await approve(
    { pr: 7, repo: REPO },
    deps(w, {
      adapter,
      loadConfig: () => ({
        adapters: { tracker: 'demo' },
        trackerConfig: { demo: { labels: { needsHuman: 'agent-parked' } } },
      }),
    }),
  )
  assert.equal(r.approved, true)
  assert.deepEqual(trackerRemovals(adapter)[0].removeLabels, ['agent-parked'])
})

test('approve judges the park beneath a later wait or claim', async () => {
  const statuses = [
    {
      context: 'boss/verify',
      state: 'pending',
      description: 'waiting: stack-busy',
      updated_at: iso(500),
    },
    ...parkedHuman('partial-build'),
  ]
  const adapter = fakeAdapter()
  const r = await approve({ pr: 7, repo: REPO }, deps(world({ statuses }), { adapter }))
  assert.equal(r.approved, true)
  assert.equal(r.waives, 'partial-build')
})

test('approve refuses with no park, a superseded park, an older-head park or an unknown code', async () => {
  const cases = [
    ['no status at all', world({ statuses: [receipt()] }), 'no-standing-park'],
    [
      'a later verdict superseded the park',
      world({
        statuses: [
          {
            context: 'boss/verify',
            state: 'success',
            description: 'verified',
            updated_at: iso(10),
          },
          ...parkedHuman('partial-build'),
        ],
      }),
      'no-standing-park',
    ],
    [
      'the park stands on an older head',
      (() => {
        const w = world({ statuses: [receipt()] })
        w.statuses[OTHER] = parkedHuman('partial-build')
        return w
      })(),
      'no-standing-park',
    ],
    [
      'the park names a code outside the vocabulary',
      world({ statuses: parkedHuman('partial-build,human-review:ux') }),
      'park-codes-unknown',
    ],
    [
      'a trial-policy run raised the park, so base policy never judged the head',
      world({ statuses: parkedHuman('human-merge,trial-policy') }),
      'trial-park',
    ],
    [
      'GitHub still requires the review, which only GitHub lifts',
      world({ statuses: parkedHuman('approval-required,human-merge') }),
      'approval-required',
    ],
  ]
  for (const [name, w, reason] of cases) {
    const adapter = fakeAdapter()
    const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
    assert.equal(r.approved, false, name)
    assert.equal(r.reason, reason, name)
    assert.equal(r.headSha, HEAD, name)
    assert.deepEqual(adapter.writeCalls(), [], `${name}: no tracker write`)
    assert.deepEqual(w.mutating(), [], `${name}: no PR write`)
  }
})

test('approve takes an approval-required park once GitHub has approved the PR', async () => {
  const w = world({
    statuses: parkedHuman('approval-required,human-merge'),
    pr: { reviewDecision: 'APPROVED' },
  })
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter: fakeAdapter() }))
  assert.deepEqual([r.approved, r.waives], [true, 'approval-required,human-merge'])
})

test('approve posts nothing for a head pushed after it read the park', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const read = w.read
  let views = 0
  w.read = (command, args, opts) => {
    // approve reads HEAD and its park; the push lands before its pre-post check.
    if (command === 'gh' && args[0] === 'pr' && args[1] === 'view' && ++views === 2) {
      w.pr.headRefOid = OTHER
      w.statuses[OTHER] = parkedHuman('partial-build,human-review:ui')
    }
    return read(command, args, opts)
  }
  const adapter = fakeAdapter()
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual([r.approved, r.reason, r.headSha], [false, 'head-moved', HEAD])
  assert.equal(w.mutating().length, 0, 'no record for a park nobody inspected')
  assert.deepEqual(adapter.writeCalls(), [])
})

test('approve refuses a closed or merged PR and an unreadable PR or status', async () => {
  const merged = world({
    statuses: parkedHuman('partial-build'),
    pr: { state: 'MERGED', mergeCommit: { oid: MERGED_SHA } },
  })
  assert.equal((await approve({ pr: 7, repo: REPO }, deps(merged))).reason, 'pr-not-open')
  const unreadable = world({ pr: null })
  unreadable.pr = null
  assert.equal((await approve({ pr: 7, repo: REPO }, deps(unreadable))).reason, 'pr-unreadable')
  const blind = world({ statuses: parkedHuman('partial-build'), statusReadFails: true })
  assert.equal((await approve({ pr: 7, repo: REPO }, deps(blind))).reason, 'status-unreadable')
})

test('approve names why the PR read failed, as gh said it, with any token redacted', async () => {
  // delta, PR 6671: a stale GITHUB_TOKEN in the worktree .env made every gh read a 401.
  const w = world({ statuses: parkedHuman('partial-build') })
  const read = (command, args, opts) =>
    command === 'gh' && args[0] === 'pr' && args[1] === 'view'
      ? {
          ok: false,
          error: 'exit-1',
          exit: 1,
          output: '',
          stderr:
            'HTTP 401: Bad credentials (https://api.github.com/graphql)\nTry authenticating with:  gh auth login -h github.com',
        }
      : w.read(command, args, opts)
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { read }))
  assert.deepEqual(
    [r.approved, r.reason, r.detail],
    [false, 'pr-unreadable', 'gh: HTTP 401: Bad credentials (https://api.github.com/graphql)'],
  )
  assert.equal(
    readFailureDetail('gh', { error: 'exit-1', stderr: `bad token ghp_${'a'.repeat(36)} here` }),
    'gh: bad token ghp_REDACTED here',
  )
  assert.equal(readFailureDetail('gh', { error: 'ENOENT', stderr: '' }), 'gh: ENOENT')
})

test('readFailureDetail redacts every GitHub token shape and leaves a commit SHA alone', () => {
  const tok = 'a1B2'.repeat(9)
  const hex = '0123456789abcdef0123456789abcdef01234567'
  for (const [stderr, want] of [
    [`bad github_pat_${'Ab9_'.repeat(20)} here`, 'bad github_pat_REDACTED here'],
    [`MY_ghp_${tok} set`, 'MY_ghp_REDACTED set'],
    [`tokenghs_${tok}`, 'tokenghs_REDACTED'],
    [`ghp_${tok}_x`, 'ghp_REDACTED_x'],
    [`Authorization: token ${hex}`, 'Authorization: token REDACTED'],
    [`Authorization: Bearer ${hex}`, 'Authorization: Bearer REDACTED'],
    [`GET /user?access_token=${hex}&x=1`, 'GET /user?access_token=REDACTED&x=1'],
    [`GITHUB_TOKEN="${hex}"`, 'GITHUB_TOKEN="REDACTED"'],
    [
      `https://x-access-token:${hex}@github.com/o/r`,
      'https://x-access-token:REDACTED@github.com/o/r',
    ],
    [`https://${hex}@github.com/o/r`, 'https://REDACTED@github.com/o/r'],
    [`{"token":"${hex}"}`, '{"token":"REDACTED"}'],
    [`{"access_token": "${hex}"}`, '{"access_token": "REDACTED"}'],
    [`{'token': '${hex}'}`, `{'token': 'REDACTED'}`],
    [`password=${hex}`, 'password=REDACTED'],
    [`{"password":"${hex}"}`, '{"password":"REDACTED"}'],
    [`no commit ${hex} on main`, `no commit ${hex} on main`],
    [`{"sha":"${hex}"}`, `{"sha":"${hex}"}`],
    [`{"head": "${hex}", "base": "${hex}"}`, `{"head": "${hex}", "base": "${hex}"}`],
  ])
    assert.equal(readFailureDetail('gh', { error: 'exit-1', stderr }), `gh: ${want}`, stderr)
})

test('command readers pass fallback usage labels while preserving the process environment', async () => {
  let spawned
  commandReader({
    spawn: (command, args, opts) => {
      spawned = opts
      return { status: 0, stdout: '{}' }
    },
  })('gh', [], { json: true, env: { BOSS_GH_USAGE_LABEL: 'fallback:verify-gate' } })
  assert.deepEqual(spawned.env, { ...process.env, BOSS_GH_USAGE_LABEL: 'fallback:verify-gate' })
  const opts = { json: true, env: { BOSS_GH_USAGE_LABEL: 'fallback:verify-gate' } }
  const args = [
    '-e',
    'console.log(JSON.stringify({label:process.env.BOSS_GH_USAGE_LABEL,path:process.env.PATH}))',
  ]
  for (const reader of [commandReader(), asyncCommandReader()]) {
    const r = await reader(process.execPath, args, opts)
    assert.deepEqual(r.payload, { label: 'fallback:verify-gate', path: process.env.PATH })
  }
})

test("commandReader keeps a failed command's stderr, so a refusal can say why", () => {
  const spawn = () => ({ status: 1, stdout: '', stderr: 'HTTP 401: Bad credentials\n' })
  const r = commandReader({ spawn })('gh', ['pr', 'view', '7', '--json', 'state'], { json: true })
  assert.deepEqual([r.ok, r.error, r.stderr], [false, 'exit-1', 'HTTP 401: Bad credentials'])
})

test('asyncCommandReader returns what commandReader returns for the same command', async () => {
  const node = process.execPath
  for (const [args, opts] of [
    [['-e', 'console.log(JSON.stringify({ a: 1 }))'], { json: true }],
    [['-e', 'console.log("  padded  ")'], { raw: true }],
    [['-e', 'console.error("HTTP 404: Not Found"); process.exit(3)'], {}],
    [['-e', 'console.log("not json")'], { json: true }],
  ])
    assert.deepEqual(
      await asyncCommandReader()(node, args, opts),
      commandReader()(node, args, opts),
      args[1],
    )
  const missing = ['/nonexistent/boss-verify-test-binary', []]
  assert.deepEqual(await asyncCommandReader()(...missing), commandReader()(...missing))
})

test('cachedReader runs each distinct read once and serves warmed reads without re-running them', async () => {
  const calls = []
  const read = (command, args, opts) => {
    calls.push(['sync', args[0], opts])
    return { ok: true, output: `sync ${args[0]}`, exit: 0 }
  }
  let live = 0
  let peak = 0
  const readAsync = async (command, args) => {
    calls.push(['async', args[0]])
    live++
    peak = Math.max(peak, live)
    await new Promise((resolve) => setTimeout(resolve, 5))
    live--
    if (args[0] === 'rejects') throw new Error('spawn blew up')
    return { ok: args[0] !== 'fails', output: `async ${args[0]}`, exit: 0 }
  }
  const cached = cachedReader(read, readAsync, { concurrency: 2 })
  assert.equal(cached.warms, true)
  assert.equal(cached('gh', ['a']).output, 'sync a')
  assert.equal(cached('gh', ['a']).output, 'sync a')
  assert.equal(cached('gh', ['a'], { json: true }).output, 'sync a', 'other opts are another read')
  await cached.warm([
    ['gh', ['a']],
    ['gh', ['b']],
    ['gh', ['b']],
    ['gh', ['c']],
    ['gh', ['fails']],
    ['gh', ['rejects']],
  ])
  assert.equal(peak, 2, 'warm keeps to its concurrency')
  assert.deepEqual(
    ['b', 'c', 'fails', 'rejects'].map((x) => cached('gh', [x]).output),
    ['async b', 'async c', 'async fails', 'sync rejects'],
  )
  assert.equal(cached('gh', ['fails']).ok, false, 'a failed warm read is the answer, not a retry')
  assert.deepEqual(calls, [
    ['sync', 'a', undefined],
    ['sync', 'a', { json: true }],
    ['async', 'b'],
    ['async', 'c'],
    ['async', 'fails'],
    ['async', 'rejects'],
    ['sync', 'rejects', undefined],
  ])

  const cold = cachedReader(read)
  assert.equal(cold.warms, false)
  await cold.warm([['gh', ['z']]])
  assert.equal(cold('gh', ['z']).output, 'sync z')
})

// ---------------------------------------------------------------------------
// The write-aware reader judge and post read through.

test('classifyReadCall caches gh reads, clears on any other gh call and passes everything else', () => {
  const cases = [
    [['gh', ['pr', 'view', '7', '--json', 'headRefOid']], 'cached'],
    [['gh', ['repo', 'view', '--json', 'nameWithOwner']], 'cached'],
    [
      ['gh', ['api', 'repos/o/r/commits/abc/statuses?per_page=100', '--paginate', '--slurp']],
      'cached',
    ],
    [['gh', ['api', 'repos/o/r/commits/main', '--method', 'GET']], 'cached'],
    [['gh', ['api', '-X', 'GET', 'repos/o/r/issues', '-f', 'state=open']], 'cached'],
    [['gh', ['api', '-H', 'Accept: x', 'repos/o/r/pulls/7/files']], 'cached'],
    [['gh', ['api', 'graphql', '-f', 'query=query { viewer { login } }']], 'cached'],
    [['gh', ['api', 'graphql', '-f', `query=${OPEN_PRS_QUERY}`, '-f', 'owner=o']], 'cached'],
    [['gh', ['api', 'repos/o/r/statuses/abc', '-f', 'state=success']], 'invalidating'],
    [['gh', ['api', 'repos/o/r/issues/7/comments', '--raw-field', 'body=x']], 'invalidating'],
    [
      ['gh', ['api', '--method', 'POST', 'repos/o/r/statuses/abc', '-f', 'state=pending']],
      'invalidating',
    ],
    [
      ['gh', ['api', '--method=PATCH', 'repos/o/r/issues/comments/9', '-f', 'body=x']],
      'invalidating',
    ],
    [['gh', ['api', 'repos/o/r/x', '--input', 'body.json']], 'invalidating'],
    [['gh', ['api', 'graphql', '-f', 'query=mutation { addComment { id } }']], 'invalidating'],
    [['gh', ['api', 'graphql', '-f', 'query=  mutation X { y }']], 'invalidating'],
    [['gh', ['pr', 'merge', '7']], 'invalidating'],
    [['gh', ['pr', 'comment', '7', '--body', 'x']], 'invalidating'],
    [['git', ['cat-file', '-e', 'abc^{commit}']], 'pass'],
    [['git', ['fetch', '--no-tags', 'origin', 'abc']], 'pass'],
    [['tar', ['-xf', 'a.tar']], 'pass'],
    [['boss', ['ls', '--json']], 'pass'],
    [[process.execPath, ['notes-record.mjs', 'add']], 'pass'],
  ]
  for (const [[command, args], want] of cases)
    assert.equal(classifyReadCall(command, args), want, `${command} ${args.join(' ')}`)
})

test('writeAwareReader reads each GET once until a write, and never caches or clears on a non-gh call', () => {
  const answers = { n: 0 }
  const calls = []
  const read = (command, args) => {
    calls.push([command, ...args].join(' '))
    answers.n++
    return { ok: answers.n % 2 === 1, output: String(answers.n), exit: 0 }
  }
  const r = writeAwareReader(read)
  assert.equal(writeAwareReader(r), r, 'wrapping twice is the same reader')
  const cached = cachedReader(read)
  assert.equal(writeAwareReader(cached), cached, 'a cachedReader is left as it is')
  const get = ['api', 'repos/o/r/commits/abc/statuses?per_page=100']
  const first = r('gh', get)
  assert.equal(r('gh', get), first, 'a second GET is the cached answer')
  // A failed GET is cached for the run too.
  const failing = r('gh', ['pr', 'view', '7'])
  assert.equal(failing.ok, false)
  assert.equal(r('gh', ['pr', 'view', '7']), failing)
  // Non-gh calls run every time and leave the cache alone.
  r('git', ['cat-file', '-e', 'x'])
  r('git', ['cat-file', '-e', 'x'])
  assert.equal(r('gh', get), first)
  // A write clears everything, the failed read included.
  r('gh', ['api', '--method', 'POST', 'repos/o/r/statuses/abc', '-f', 'state=pending'])
  assert.notEqual(r('gh', get), first)
  assert.notEqual(r('gh', ['pr', 'view', '7']), failing)
  assert.deepEqual(
    calls.filter((c) => c.startsWith('git')),
    ['git cat-file -e x', 'git cat-file -e x'],
  )

  // ensureCommit's check, fetch, re-check: the re-check is a fresh read that finds the fetched commit.
  let fetched = false
  const git = writeAwareReader((command, args) => {
    if (args[0] === 'fetch') fetched = true
    return { ok: args[0] !== 'cat-file' || fetched, output: '', exit: 0 }
  })
  assert.equal(git('git', ['cat-file', '-e', 'x^{commit}']).ok, false)
  git('git', ['fetch', '--no-tags', '--quiet', 'origin', 'x'])
  assert.equal(git('git', ['cat-file', '-e', 'x^{commit}']).ok, true)
})

const statusListReads = (w) =>
  w.calls.filter(
    (c) => c.command === 'gh' && /commits\/[0-9a-f]{40}\/statuses/.test(String(c.args[1])),
  )
const prFieldViews = (w) =>
  w.calls.filter(
    (c) =>
      c.args[0] === 'pr' &&
      c.args[1] === 'view' &&
      String(c.args.at(-1)).includes('reviewDecision'),
  )
// The same reader without the cache, for an uncached run in the same world.
const uncached = (w) => Object.assign((...a) => w.read(...a), { writeAware: true })

test('judge reads its head’s statuses and its PR view once, and judges as an uncached run would', async () => {
  const parkedUnderClaim = () => {
    const w = world({ pr: { body: PARTIAL_BODY } })
    w.statuses[HEAD] = [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'verifying… t1',
        updated_at: iso(100),
      },
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'needs human: partial-build',
        updated_at: iso(500),
      },
      receipt(),
    ]
    return w
  }
  const w = parkedUnderClaim()
  const j = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(statusListReads(w).length, 1, 'one statuses read')
  assert.equal(prFieldViews(w).length, 1, 'one PR view')

  const cold = parkedUnderClaim()
  const want = await judge({ pr: 7, repo: REPO }, deps(cold, { read: uncached(cold) }))
  assert.ok(statusListReads(cold).length > 1, 'the uncached run reads the statuses more than once')
  assert.deepEqual(j, want)
})

test('post reads each GET once before its first write', async () => {
  const w = world({ pr: { body: PARTIAL_BODY } })
  await post({ pr: 7, head: HEAD, verdict: 'human', reason: 'partial-build', repo: REPO }, deps(w))
  const firstWrite = w.calls.findIndex(
    (c) => classifyReadCall(c.command, c.args) === 'invalidating',
  )
  assert.ok(firstWrite > 0)
  const gets = w.calls
    .slice(0, firstWrite)
    .filter((c) => classifyReadCall(c.command, c.args) === 'cached')
    .map((c) => JSON.stringify(c.args))
  assert.ok(
    gets.some((g) => g.includes('"view"')),
    'the PR view is read',
  )
  assert.equal(new Set(gets).size, gets.length, `a GET repeated: ${gets.join('\n')}`)
})

test('post observes its own writes: the claim read-back and the stale-label clear', async () => {
  // The claim: the read-back after the POST must see the new claim.
  const w = world()
  const claim = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(w))
  assert.deepEqual([claim.won, claim.token], [true, 'feedf00d'])
  const naive = world()
  const naiveCache = cachedReader(naive.read)
  const lost = await post(
    { pr: 7, head: HEAD, verdict: 'claim', repo: REPO },
    deps(naive, { read: (...args) => naiveCache(...args), sleep: () => {} }),
  )
  assert.equal(lost.won, false, 'a naive cache hides the claim it just posted')

  // The pass: clearStaleLabel's re-read must see the success it just posted, and remove the label.
  const adapter = fakeAdapter()
  const p = world()
  const passed = await post(
    { pr: 7, head: HEAD, verdict: 'pass', repo: REPO },
    deps(p, { adapter }),
  )
  assert.deepEqual([passed.posted, passed.staleLabel], [true, { outcome: 'ok' }])
  assert.deepEqual(adapter.writeCalls(), [{ issueId: 'BOS-1', removeLabels: ['needs-human'] }])
  const stale = world()
  const naivePass = await post(
    { pr: 7, head: HEAD, verdict: 'pass', repo: REPO },
    deps(stale, { read: cachedReader(stale.read), adapter: fakeAdapter() }),
  )
  assert.notDeepEqual(naivePass.staleLabel, { outcome: 'ok' }, 'a naive cache leaves the label')
})

test('approve: the label removal is housekeeping, so a tracker that cannot be written never refuses', async () => {
  for (const [name, w, adapter, outcome, why] of [
    [
      'missing credentials',
      world({ statuses: parkedHuman('no-receipt') }),
      fakeAdapter({ missingKey: true }),
      'unavailable',
      'TRACKER_CREDENTIALS_MISSING',
    ],
    [
      'no ticket line',
      world({ statuses: parkedHuman('no-receipt'), pr: { body: 'no ticket line' } }),
      fakeAdapter(),
      'unavailable',
      'no-ticket-line',
    ],
    [
      'a failed write',
      world({ statuses: parkedHuman('no-receipt') }),
      fakeAdapter({ outcome: 'failed' }),
      'failed',
      undefined,
    ],
  ]) {
    const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
    assert.deepEqual(
      [r.approved, r.trackerWrites, r.why, r.approvalUrl],
      [true, outcome, why, `${PR_URL}#issuecomment-99`],
      name,
    )
    assert.equal((await approval({ pr: 7, repo: REPO }, deps(w))).approval, 'policy-park-approved')
  }
})

test('approve refuses, posting nothing, when the account it runs as cannot write to the repo', async () => {
  // A park to approve, and a send-back of a verified head to lift: both need a writer's record.
  const heads = {
    park: { statuses: parkedHuman('partial-build') },
    // The send-back is a writer's; only the account approve runs as varies.
    lift: {
      statuses: verified(),
      comments: [operatorComment(sendBackMarker(HEAD), { login: 'lead' })],
    },
  }
  for (const [kind, head] of Object.entries(heads))
    for (const [opts, reason] of [
      [{ permissions: { operator: 'read' } }, 'approver-not-writer'],
      [{ permissions: { operator: 'not-found' } }, 'approver-not-writer'],
      [{ permissions: { operator: null } }, 'approver-unreadable'],
      [{ user: null }, 'approver-unreadable'],
    ])
      for (const dryRun of [false, true]) {
        const w = world({ ...head, ...opts })
        const adapter = fakeAdapter()
        const r = await approve({ pr: 7, repo: REPO, dryRun }, deps(w, { adapter }))
        const name = `${kind} ${JSON.stringify(opts)} dryRun=${dryRun}`
        assert.deepEqual([r.approved, r.reason, r.planned], [false, reason, undefined], name)
        assert.equal(w.mutating().length, 0, name)
        assert.deepEqual(adapter.writeCalls(), [], name)
      }
})

test('judge waits, never re-parks, when the approval read cannot be read', async () => {
  const partialPr = { body: PARTIAL_BODY }
  for (const waive of [undefined, 'partial-build']) {
    const w = approving(world({ pr: partialPr }), 'partial-build')
    w.commentsReadFails = true
    const j = await judge({ pr: 7, repo: REPO, ...(waive ? { waive } : {}) }, deps(w))
    assert.deepEqual([j.verdict, j.reason], ['wait', 'approval-unreadable'], String(waive))
    assert.ok(
      j.notes.some((n) => n.trigger === 'evidence-unknown'),
      'an unreadable approval is evidence-unknown',
    )
  }
})

// Restated for the write-aware reader (R7): the newest-status read and the full list the park is
// found in are one statuses read now, so they can no longer disagree; an unreadable list is unknown.
test('judge waits when the park beneath a claim cannot be read', async () => {
  const partialPr = { body: PARTIAL_BODY }
  const w = approving(world({ pr: partialPr }), 'partial-build')
  // The run claimed the approved park, so the park is judged beneath the claim.
  w.statuses[HEAD].unshift({
    context: 'boss/verify',
    state: 'pending',
    description: 'verifying… t1',
    updated_at: iso(100),
  })
  const read = w.read
  let statusReads = 0
  w.read = (command, args, opts) => {
    if (command === 'gh' && /commits\/[0-9a-f]{40}\/statuses/.test(String(args[1]))) {
      statusReads++
      return { ok: false, error: 'exit-1', exit: 1, output: '' }
    }
    return read(command, args, opts)
  }
  const j = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(j.verdict, 'wait')
  assert.ok(EVIDENCE_UNKNOWN_REASONS.includes(j.reason), j.reason)
  assert.equal(statusReads, 1, 'one statuses read, shared by the approval and the judge')
})

test('approve reports the precise reason a head stopped standing', async () => {
  // A PR read that fails after the record settled: the label stays, and the reason says so.
  const w = world({ statuses: parkedHuman('partial-build') })
  const probe = fakeAdapter()
  const adapter = {
    ...probe,
    applyIssueWrites: async (writes) => {
      if (!('removeLabels' in writes)) w.pr = null
      return probe.applyIssueWrites(writes)
    },
  }
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual([r.approved, r.trackerWrites, r.why], [true, 'unavailable', 'pr-unreadable'])

  // A PR closed while the record is posted: nothing that stands is approved.
  const closing = world({ statuses: parkedHuman('partial-build') })
  const read = closing.read
  closing.read = (command, args, opts) => {
    const out = read(command, args, opts)
    if (command === 'gh' && args[2] === 'POST') closing.pr.state = 'CLOSED'
    return out
  }
  const c = await approve({ pr: 7, repo: REPO }, deps(closing))
  assert.deepEqual([c.approved, c.reason], [false, 'pr-not-open'])

  // A PR or status read that fails right after the post leaves the record's effect unknown.
  for (const fail of [(w) => (w.pr = null), (w) => (w.statusReadFails = true)]) {
    const blind = world({ statuses: parkedHuman('partial-build') })
    const inner = blind.read
    blind.read = (command, args, opts) => {
      const out = inner(command, args, opts)
      if (command === 'gh' && args[2] === 'POST') fail(blind)
      return out
    }
    const adapter = fakeAdapter()
    const u = await approve({ pr: 7, repo: REPO }, deps(blind, { adapter }))
    assert.deepEqual(
      [u.approved, u.reason, u.approvalUrl],
      [false, 'approval-unconfirmed', `${PR_URL}#issuecomment-99`],
    )
    assert.deepEqual(adapter.writeCalls(), [])
  }
})

test('approve keeps the label when the head cannot be re-read after the tracker probe', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const probe = fakeAdapter()
  const adapter = {
    ...probe,
    applyIssueWrites: async (writes) => {
      // The record has settled; the status read fails while the tracker is probed.
      if (!('removeLabels' in writes)) w.statusReadFails = true
      return probe.applyIssueWrites(writes)
    },
  }
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual([r.approved, r.trackerWrites, r.why], [true, 'unavailable', 'status-unreadable'])
  assert.deepEqual(trackerRemovals(probe), [])
})

test('approve keeps the label of a head pushed while the tracker is probed, and lists only the writes it made', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const probe = fakeAdapter()
  const adapter = {
    ...probe,
    applyIssueWrites: async (writes) => {
      // The record has settled on HEAD; a push lands while the tracker is probed.
      if (!('removeLabels' in writes)) {
        w.pr.headRefOid = OTHER
        w.statuses[OTHER] = parkedHuman('partial-build')
      }
      return probe.applyIssueWrites(writes)
    },
  }
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual(
    [r.approved, r.trackerWrites, r.why, r.headSha],
    [true, 'skipped', 'head-moved', HEAD],
  )
  assert.deepEqual(trackerRemovals(probe), [], 'the newly parked head keeps its label')
  assert.deepEqual(
    r.writes.map((x) => x.kind),
    ['pr-comment'],
  )

  // A refusal lists the record it posted and no label write; an unavailable tracker lists none.
  const moved = world({ statuses: parkedHuman('partial-build') })
  const read = moved.read
  moved.read = (command, args, opts) => {
    const out = read(command, args, opts)
    if (command === 'gh' && args[2] === 'POST') moved.pr.headRefOid = OTHER
    return out
  }
  const m = await approve({ pr: 7, repo: REPO }, deps(moved))
  assert.deepEqual([m.reason, m.writes.map((x) => x.kind)], ['head-moved', ['pr-comment']])
  const bare = world({ statuses: parkedHuman('partial-build'), pr: { body: 'no ticket line' } })
  const b = await approve({ pr: 7, repo: REPO }, deps(bare))
  assert.deepEqual(
    [b.approved, b.trackerWrites, b.writes.map((x) => x.kind)],
    [true, 'unavailable', ['pr-comment']],
  )
})

test('approve --dry-run plans the record and the removal and writes nothing', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const adapter = fakeAdapter()
  const r = await approve({ pr: 7, repo: REPO, dryRun: true }, deps(w, { adapter }))
  assert.equal(r.dryRun, true)
  assert.equal(r.approved, false)
  assert.equal(r.planned, true)
  assert.equal(r.waives, 'partial-build')
  assert.deepEqual(
    r.writes.map((x) => x.kind),
    ['pr-comment', 'tracker'],
  )
  assert.ok(r.writes[0].body.endsWith(approveMarker(HEAD, ['partial-build'])))
  assert.deepEqual(r.writes[1], {
    kind: 'tracker',
    issueId: 'BOS-1',
    removeLabels: ['needs-human'],
  })
  assert.deepEqual(adapter.writeCalls(), [])
  assert.equal(w.mutating().length, 0)
})

test('approve through the waiver path: the next verify run waives exactly the parked codes', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const r = await approve({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.approved, true)
  // The record is on the PR; approval (what the verify run reads) waives exactly that set, whatever
  // the tracker label says.
  const after = await approval({ pr: 7, repo: REPO }, deps(w))
  assert.equal(after.approval, 'policy-park-approved')
  assert.equal(after.via, 'operator-approved')
  assert.equal(after.waive, r.waives)
})

// The bodies of the PR comments a world was sent.
const commentBodies = (w) =>
  w
    .mutating()
    .filter((c) => c.command === 'gh' && /\/issues\/\d+\/comments$/.test(c.args[3] ?? ''))
    .map((c) => c.args.find((a) => a.startsWith('body=')).slice('body='.length))

test('approve --head refuses a head other than the one pinned, before any read past the PR or any write', async () => {
  for (const dryRun of [false, true]) {
    const w = world({ statuses: parkedHuman('partial-build') })
    const adapter = fakeAdapter()
    const r = await approve({ pr: 7, repo: REPO, head: OTHER, dryRun }, deps(w, { adapter }))
    assert.deepEqual(
      [r.approved, r.reason, r.headSha, r.planned],
      [false, 'head-moved', HEAD, undefined],
      `dryRun=${dryRun}`,
    )
    assert.deepEqual(r.writes, [])
    assert.deepEqual(
      w.calls.map((c) => c.args.slice(0, 2)),
      [['pr', 'view']],
      'only the PR is read',
    )
    assert.equal(w.mutating().length, 0, 'no comment POST')
    assert.deepEqual(adapter.calls, [], 'no tracker probe or write')
  }
  // The pinned head is compared without regard to case.
  const w = world({ statuses: parkedHuman('partial-build') })
  const r = await approve({ pr: 7, repo: REPO, head: HEAD.toUpperCase() }, deps(w))
  assert.deepEqual([r.approved, r.waives], [true, 'partial-build'])
})

test('approve --waives refuses unless exactly the pinned codes stand, before any write', async () => {
  const cases = [
    ['another park stands', parkedHuman('partial-build,human-review:ui'), 'partial-build'],
    ['a park stands where none was pinned', parkedHuman('partial-build'), ''],
    ['the pinned park is gone', verified(), 'partial-build'],
    [
      'the park names a code outside the vocabulary',
      parkedHuman('human-review:ux'),
      'partial-build',
    ],
  ]
  for (const [name, statuses, waives] of cases)
    for (const forMerge of [false, true]) {
      const w = world({ statuses })
      const adapter = fakeAdapter()
      const r = await approve(
        { pr: 7, repo: REPO, head: HEAD, waives, forMerge },
        deps(w, { adapter }),
      )
      const park = statuses[0].state === 'pending' ? statuses[0].description : ''
      assert.deepEqual(
        r,
        { approved: false, reason: 'park-changed', waives, park, headSha: HEAD, writes: [] },
        `${name} forMerge=${forMerge}`,
      )
      assert.equal(w.mutating().length, 0, name)
      assert.deepEqual(adapter.calls, [], name)
    }
  // The pinned codes standing: a plain approval of the park, label removal included.
  const w = world({ statuses: parkedHuman('partial-build') })
  const adapter = fakeAdapter()
  const r = await approve(
    { pr: 7, repo: REPO, head: HEAD, waives: 'partial-build', forMerge: true },
    deps(w, { adapter }),
  )
  assert.deepEqual(
    [r.approved, r.waives, r.trackerWrites, r.signOff, r.lifted],
    [true, 'partial-build', 'ok', undefined, undefined],
  )
  assert.deepEqual(trackerRemovals(adapter), [{ issueId: 'BOS-1', removeLabels: ['needs-human'] }])
})

test('approve --for-merge on an unparked head records an approval that waives nothing', async () => {
  for (const statuses of [verified(), [receipt()]]) {
    const w = world({ statuses })
    const adapter = fakeAdapter()
    const pins = { pr: 7, repo: REPO, head: HEAD, waives: '', forMerge: true }
    const planned = await approve({ ...pins, dryRun: true }, deps(w, { adapter }))
    assert.deepEqual(
      [planned.dryRun, planned.approved, planned.planned, planned.waives, planned.signOff],
      [true, false, true, '', 'merge'],
    )
    assert.deepEqual(
      planned.writes.map((x) => x.kind),
      ['pr-comment'],
    )
    assert.equal(w.mutating().length, 0, 'a dry run posts nothing')

    const r = await approve(pins, deps(w, { adapter }))
    assert.deepEqual(r, {
      approved: true,
      waives: '',
      headSha: HEAD,
      approvalUrl: `${PR_URL}#issuecomment-99`,
      signOff: 'merge',
      writes: [planned.writes[0]],
    })
    assert.deepEqual(adapter.writeCalls(), [], 'no tracker label write')
    assert.deepEqual(commentBodies(w), [
      [
        '**Approved by the operator**',
        `Signed off for a merge of \`${HEAD}\`; nothing was waiting, so it waives nothing.`,
        approveMarker(HEAD, []),
      ].join('\n\n'),
    ])
    const decision = operatorDecision(operatorMarkers(w.comments), HEAD)
    assert.deepEqual([decision.decision, decision.waives], ['approved', ''])
  }
  // Without --for-merge an unparked head is still refused.
  const plain = await approve(
    { pr: 7, repo: REPO, head: HEAD, waives: '' },
    deps(world({ statuses: verified() })),
  )
  assert.equal(plain.reason, 'no-standing-park')
})

test('an agent chat approval names the chat and still waives the park', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const env = {
    BOSS_APPROVER_KIND: 'agent-chat',
    BOSS_APPROVER_ROLE: 'build',
    BOSS_APPROVER_CHAT: 'chat-build',
    BOSS_APPROVER_SESSION: 'sess-build',
    BOSS_APPROVER_FORWARDED_FROM: 'laptop',
  }
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { env }))
  assert.equal(r.approved, true)
  const [body] = commentBodies(w)
  const lines = body.split('\n\n')
  assert.match(lines[0], /build chat `chat-build` \(session `sess-build`\)/)
  assert.equal(
    lines.at(-1),
    approveMarker(HEAD, ['partial-build']),
    'the approve marker stays last',
  )
  const [entry] = operatorMarkers(w.comments).filter((m) => m.kind === 'approve')
  assert.deepEqual(entry.approver, {
    kind: 'agent-chat',
    role: 'build',
    chat: 'chat-build',
    session: 'sess-build',
    forwardedFrom: 'laptop',
  })
  const operator = operatorDecision(operatorMarkers(w.comments), HEAD)
  assert.deepEqual(
    classifyApproval({ prState: 'OPEN', status: parkedHuman('partial-build')[0], operator }),
    { approval: 'policy-park-approved', waive: 'partial-build', via: 'operator-approved' },
  )
})

test('an approval from a direct toolbox run carries no approver line', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { env: {} }))
  assert.equal(r.approved, true)
  const [body] = commentBodies(w)
  assert.ok(body.startsWith('**Approved by the operator**'))
  assert.ok(!body.includes('boss-approver'))
  const [entry] = operatorMarkers(w.comments).filter((m) => m.kind === 'approve')
  assert.equal(entry.approver, undefined)
})

test('approve --for-merge refuses a non-writer, and a park raised before the post, posting nothing', async () => {
  const pins = { pr: 7, repo: REPO, head: HEAD, waives: '', forMerge: true }
  for (const dryRun of [false, true]) {
    const w = world({ statuses: verified(), permissions: { operator: 'read' } })
    const r = await approve({ ...pins, dryRun }, deps(w))
    assert.deepEqual([r.approved, r.reason, r.planned], [false, 'approver-not-writer', undefined])
    assert.equal(w.mutating().length, 0)
  }
  const w = world({ statuses: verified() })
  const read = w.read
  let views = 0
  w.read = (command, args, opts) => {
    // A park lands on the head between approve's read and its pre-post check.
    if (command === 'gh' && args[0] === 'pr' && args[1] === 'view' && ++views === 2)
      w.statuses[HEAD] = parkedHuman('partial-build')
    return read(command, args, opts)
  }
  const r = await approve(pins, deps(w))
  assert.deepEqual([r.approved, r.reason], [false, 'head-moved'])
  assert.equal(w.mutating().length, 0)
})

test('approve --for-merge needs both pins, and --head a full sha', async () => {
  const w = world({ statuses: verified() })
  for (const options of [
    { forMerge: true },
    { forMerge: true, head: HEAD },
    { forMerge: true, waives: '' },
    { head: 'abc123' },
    { head: '' },
  ])
    await assert.rejects(
      approve({ pr: 7, repo: REPO, ...options }, deps(w)),
      UsageError,
      JSON.stringify(options),
    )
  assert.deepEqual(w.calls, [], 'a usage error reads nothing')
})

// ---------------------------------------------------------------------------
// mark-merged: the tracker bookkeeping after an operator merge.

const mergedPr = { state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }

test('mark-merged makes the same tracker write merge makes, without merging or posting', async () => {
  const viaMerge = fakeAdapter()
  const m = await merge(
    { pr: 7, head: HEAD, repo: REPO },
    deps(world({ statuses: verified(), prAfterMerge: prView(mergedPr) }), { adapter: viaMerge }),
  )
  assert.equal(m.trackerWrites, 'ok')
  const w = world({ pr: mergedPr })
  const adapter = fakeAdapter()
  const r = await markMerged({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual(r, {
    merged: true,
    mergeSha: MERGED_SHA,
    trackerWrites: 'ok',
    writes: m.writes.filter((x) => x.kind === 'tracker'),
  })
  assert.deepEqual(adapter.writeCalls(), [
    { issueId: 'BOS-1', stateName: 'Done', removeLabels: ['needs-human'] },
  ])
  assert.deepEqual(adapter.writeCalls(), viaMerge.writeCalls())
  assert.equal(w.mutating().length, 0, 'it never merges, comments or posts a status')
})

test('mark-merged reports a ticketless PR, an unwritable tracker and a dry run', async () => {
  const base = ticketlessWorld()
  const ticketless = ticketlessWorld({ pr: { ...base.pr, ...mergedPr } })
  const none = fakeAdapter({ tickets: [] })
  const t = await markMerged({ pr: 7, repo: REPO }, deps(ticketless, { adapter: none }))
  assert.deepEqual([t.merged, t.trackerWrites, t.why, t.writes], [true, 'none', 'no-ticket', []])
  assert.deepEqual(none.calls, [])

  const locked = fakeAdapter({ missingKey: true })
  const u = await markMerged(
    { pr: 7, repo: REPO },
    deps(world({ pr: mergedPr }), { adapter: locked }),
  )
  assert.deepEqual(
    [u.merged, u.trackerWrites, u.why],
    [true, 'unavailable', 'TRACKER_CREDENTIALS_MISSING'],
  )
  assert.deepEqual(locked.writeCalls(), [])

  const adapter = fakeAdapter()
  const w = world({ pr: mergedPr })
  const d = await markMerged({ pr: 7, repo: REPO, dryRun: true }, deps(w, { adapter }))
  assert.deepEqual(d, {
    dryRun: true,
    merged: true,
    mergeSha: MERGED_SHA,
    writes: [
      { kind: 'tracker', issueId: 'BOS-1', stateName: 'Done', removeLabels: ['needs-human'] },
    ],
  })
  assert.deepEqual(adapter.writeCalls(), [], 'a dry run applies nothing')
  assert.equal(w.mutating().length, 0)
})

test('mark-merged reports a write the tracker refuses for good as permanent, with the reason', async () => {
  const cases = [
    [{ outcome: 'failed', reason: 'state-not-found: Done', permanent: true }, 'permanent'],
    [{ outcome: 'failed', reason: 'issue-read-failed: socket hang up' }, 'failed'],
    [{ outcome: 'indeterminate', reason: 'removeLabel: socket hang up' }, 'indeterminate'],
  ]
  for (const [answer, trackerWrites] of cases) {
    const adapter = fakeAdapter(answer)
    const r = await markMerged({ pr: 7, repo: REPO }, deps(world({ pr: mergedPr }), { adapter }))
    assert.deepEqual(
      [r.merged, r.trackerWrites, r.why, r.writes[0].issueId],
      [true, trackerWrites, answer.reason, 'BOS-1'],
      JSON.stringify(answer),
    )
  }
})

test('mark-merged re-reads a PR not yet merged once, then reports it not merged or unreadable', async () => {
  const views = (w) => w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'view').length
  const lag = world()
  const read = lag.read
  lag.read = (command, args, opts) => {
    // GitHub shows the merge only on the second read.
    if (command === 'gh' && args[0] === 'pr' && args[1] === 'view' && views(lag) === 1)
      lag.pr = prView(mergedPr)
    return read(command, args, opts)
  }
  const l = await markMerged({ pr: 7, repo: REPO }, deps(lag))
  assert.deepEqual([l.merged, l.mergeSha, views(lag)], [true, MERGED_SHA, 2])

  const open = world()
  const adapter = fakeAdapter()
  const o = await markMerged({ pr: 7, repo: REPO }, deps(open, { adapter }))
  assert.deepEqual(o, { merged: false, reason: 'not-merged', state: 'OPEN', writes: [] })
  assert.equal(views(open), 2)
  assert.deepEqual(adapter.calls, [])

  const noCommit = world({ pr: { state: 'MERGED', mergeCommit: null } })
  assert.equal((await markMerged({ pr: 7, repo: REPO }, deps(noCommit))).reason, 'not-merged')

  const blind = world()
  blind.pr = null
  assert.deepEqual(await markMerged({ pr: 7, repo: REPO }, deps(blind)), {
    merged: false,
    reason: 'pr-unreadable',
    writes: [],
  })
})

// ---------------------------------------------------------------------------
// Head-bound operator decisions (BOS-1611): an approval waives only the head it names, and a
// legacy send-back marker on that head revokes it.

// A legacy send-back record on `head`, posted through the world so it is stamped after every
// comment already there (older toolboxes wrote these; open PRs may still carry one).
const legacySendBack = (w, head) =>
  w.read('gh', [
    'api',
    '--method',
    'POST',
    'repos/o/r/issues/7/comments',
    '-f',
    `body=**Sent back by the operator**

not like this

${sendBackMarker(head)}`,
  ])

const mergeCalls = (w) => w.calls.filter((c) => c.command === 'boss' && c.args[0] === 'merge')

test('race: a head pushed and parked while approve writes its record is never waived', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const read = w.read
  // The push lands after approve's last pre-write check, while the record POST is in flight.
  w.read = (command, args, opts) => {
    const r = read(command, args, opts)
    if (command === 'gh' && args[2] === 'POST' && /\/comments$/.test(args[3])) {
      w.pr.headRefOid = OTHER
      w.statuses[OTHER] = parkedHuman('partial-build')
    }
    return r
  }
  const adapter = fakeAdapter()
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual(
    [r.approved, r.reason, r.approvalUrl],
    [false, 'head-moved', `${PR_URL}#issuecomment-99`],
  )
  assert.deepEqual(trackerRemovals(adapter), [], 'the label stays, so the new head stays queued')

  // Label or no label, the new head is not approved, and the record for the old one is inert.
  const unlabelled = () => deps(w, { adapter: fakeAdapter({ labels: ['agent-build'] }) })
  const after = await approval({ pr: 7, repo: REPO }, unlabelled())
  assert.deepEqual([after.approval, after.headSha], ['none', OTHER])
  const j = await judge({ pr: 7, repo: REPO }, unlabelled())
  assert.notEqual(j.reason, 'approved', 'the new head is judged on its own merits, unwaived')
})

// Restated for the write-aware reader (R7, KTD-8): judge shares one PR read with its approval read,
// so a push can no longer land between them; the waiver and the verdict bind to the head that one
// read saw. A push before it is judged afresh, with no waiver.
test("race: judge's approval read and its own read are one read, so a waiver binds to the head judged", async () => {
  const partialPr = { body: PARTIAL_BODY }
  for (const waive of [undefined, 'partial-build']) {
    const w = approving(world({ pr: partialPr }), 'partial-build')
    w.statuses[OTHER] = [receipt()]
    const read = w.read
    let views = 0
    w.read = (command, args, opts) => {
      // A push lands after the first PR read; a second read would see it.
      if (command === 'gh' && args[0] === 'pr' && args[1] === 'view' && ++views === 2)
        w.pr.headRefOid = OTHER
      return read(command, args, opts)
    }
    const j = await judge({ pr: 7, repo: REPO, ...(waive ? { waive } : {}) }, deps(w))
    assert.deepEqual(
      [j.verdict, j.reason, j.headSha, views],
      ['pass', 'approved', HEAD, 1],
      String(waive),
    )

    const pushed = approving(world({ pr: partialPr }), 'partial-build')
    pushed.statuses[OTHER] = [receipt()]
    pushed.pr.headRefOid = OTHER
    const k = await judge({ pr: 7, repo: REPO, ...(waive ? { waive } : {}) }, deps(pushed))
    assert.deepEqual(
      [k.verdict, k.reason, k.headSha],
      ['human', 'partial-build', OTHER],
      String(waive),
    )
  }
})

test('judge: a waiver handed over for one head is dropped when another head is judged', async () => {
  const partialPr = { body: PARTIAL_BODY }
  const w = approving(world({ pr: partialPr }), 'partial-build')
  // The router read HEAD's approval; a push lands before the judge runs.
  w.pr.headRefOid = OTHER
  w.statuses[OTHER] = [receipt()]
  const j = await judge({ pr: 7, repo: REPO, waive: 'partial-build' }, deps(w))
  assert.deepEqual([j.verdict, j.reason], ['human', 'partial-build'])

  // On the approved head the same waiver stands; a waiver wider than the approval does not.
  const ok = approving(world({ pr: partialPr }), 'partial-build')
  const k = await judge({ pr: 7, repo: REPO, waive: 'partial-build' }, deps(ok))
  assert.deepEqual([k.verdict, k.reason], ['pass', 'approved'])
  const wide = approving(world({ pr: partialPr }), 'partial-build')
  const x = await judge({ pr: 7, repo: REPO, waive: 'partial-build,no-receipt' }, deps(wide))
  assert.equal(x.verdict, 'human')
})

test('approval: a record binds to its head, codes covering the park and a trusted author', async () => {
  const run = async (comments, statuses = parkedHuman('partial-build')) => {
    const w = world({ statuses, comments })
    const r = await approval(
      { pr: 7, repo: REPO },
      deps(w, { adapter: fakeAdapter({ labels: [] }) }),
    )
    return r.approval
  }
  assert.equal(
    await run([operatorComment(approveMarker(HEAD, ['partial-build']))]),
    'policy-park-approved',
  )
  assert.equal(await run([operatorComment(approveMarker(OTHER, ['partial-build']))]), 'none')
  assert.equal(
    await run([operatorComment(approveMarker(HEAD, ['partial-build', 'human-review:ui']))]),
    'policy-park-approved',
    'a record waiving every parked code covers the park',
  )
  assert.equal(await run([operatorComment(approveMarker(HEAD, ['human-review:ui']))]), 'none')
  assert.equal(
    await run(
      [operatorComment(approveMarker(HEAD, ['partial-build']))],
      parkedHuman('partial-build,human-review:ui'),
    ),
    'none',
    'a parked code no record waives',
  )
  assert.equal(
    await run([operatorComment(approveMarker(HEAD, ['partial-build']), { association: 'NONE' })]),
    'none',
  )
  assert.equal(
    await run([
      operatorComment(approveMarker(HEAD, ['partial-build']), { association: 'CONTRIBUTOR' }),
    ]),
    'none',
  )
})

test('race: a legacy send-back after an approval revokes it until a later approve of the same head', async () => {
  const partialPr = { body: PARTIAL_BODY }
  const w = world({ statuses: parkedHuman('partial-build'), pr: partialPr })
  const unlabelled = () => deps(w, { adapter: fakeAdapter({ labels: ['agent-build'] }) })
  assert.equal((await approve({ pr: 7, repo: REPO }, deps(w))).approved, true)
  assert.equal(
    (await approval({ pr: 7, repo: REPO }, unlabelled())).approval,
    'policy-park-approved',
  )

  assert.equal(legacySendBack(w, HEAD).ok, true)
  assert.deepEqual(await approval({ pr: 7, repo: REPO }, unlabelled()), {
    approval: 'none',
    reason: 'sent-back',
    headSha: HEAD,
    park: 'partial-build',
  })
  // The verify run re-entering with no --waive re-parks the rejected head.
  const j = await judge({ pr: 7, repo: REPO }, unlabelled())
  assert.equal(j.verdict, 'human')
  assert.match(j.reason, /partial/)
  // A review approval of the same head does not override the send-back either.
  w.pr.reviewDecision = 'APPROVED'
  assert.equal((await approval({ pr: 7, repo: REPO }, unlabelled())).reason, 'sent-back')
  w.pr.reviewDecision = ''

  // The operator changing their mind: the newest marker for the head wins.
  assert.equal((await approve({ pr: 7, repo: REPO }, deps(w))).approved, true)
  assert.equal(
    (await approval({ pr: 7, repo: REPO }, unlabelled())).approval,
    'policy-park-approved',
  )
})

test('approval: an untrusted send-back marker revokes nothing; a parked defect still re-judges', async () => {
  const w = world({
    statuses: parkedHuman('partial-build'),
    comments: [
      operatorComment(approveMarker(HEAD, ['partial-build']), { msAgo: 60_000 }),
      operatorComment(sendBackMarker(HEAD), { association: 'NONE', msAgo: 1000 }),
    ],
  })
  const r = await approval({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.approval, 'policy-park-approved')

  const defect = world({
    statuses: [
      {
        context: 'boss/verify',
        state: 'failure',
        description: 'defect: 2 finding(s), needs human',
        updated_at: iso(1000),
      },
      receipt(),
    ],
    comments: [operatorComment(sendBackMarker(HEAD))],
  })
  const unlabelled = deps(defect, { adapter: fakeAdapter({ labels: [] }) })
  assert.equal((await approval({ pr: 7, repo: REPO }, unlabelled)).reason, 'sent-back')
  defect.comments = []
  assert.equal((await approval({ pr: 7, repo: REPO }, unlabelled)).approval, 'reverify')
})

test('merge refuses a sent-back head, whatever verdict it carries, until a later approve', async () => {
  const approvedStatuses = () => [
    { ...verified()[0], description: 'verified (approved)' },
    ...verified().slice(1),
  ]
  const after = prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } })
  for (const statuses of [approvedStatuses(), verified()]) {
    const w = world({ statuses, comments: [operatorComment(sendBackMarker(HEAD))] })
    const adapter = fakeAdapter()
    const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w, { adapter }))
    assert.deepEqual([r.merged, r.verdict, r.reason], [false, 'wait', 'sent-back'])
    assert.equal(mergeCalls(w).length, 0)
    assert.equal(w.mutating().length, 0)
    assert.deepEqual(adapter.writeCalls(), [])
  }

  const elsewhere = world({
    statuses: approvedStatuses(),
    prAfterMerge: after,
    comments: [operatorComment(sendBackMarker(OTHER))],
  })
  assert.equal((await merge({ pr: 7, head: HEAD, repo: REPO }, deps(elsewhere))).merged, true)

  const reapproved = world({
    statuses: approvedStatuses(),
    prAfterMerge: after,
    comments: [
      operatorComment(sendBackMarker(HEAD), { msAgo: 60_000 }),
      operatorComment(approveMarker(HEAD, ['partial-build']), { msAgo: 1000 }),
    ],
  })
  assert.equal((await merge({ pr: 7, head: HEAD, repo: REPO }, deps(reapproved))).merged, true)
})

test('an unreadable comment read is unknown: approval none, merge waits, never empty', async () => {
  const blind = world({
    statuses: parkedHuman('partial-build'),
    pr: { reviewDecision: 'APPROVED' },
    commentsReadFails: true,
  })
  assert.deepEqual(await approval({ pr: 7, repo: REPO }, deps(blind)), {
    approval: 'none',
    reason: 'comments-unreadable',
    headSha: HEAD,
  })
  const m = world({ statuses: verified(), commentsReadFails: true })
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(m))
  assert.deepEqual([r.merged, r.verdict, r.reason], [false, 'wait', 'comments-unreadable'])
  assert.equal(mergeCalls(m).length, 0)

  // A verified head with no park never needs the read.
  const quiet = world({ statuses: verified(), commentsReadFails: true })
  assert.deepEqual(await approval({ pr: 7, repo: REPO }, deps(quiet)), {
    approval: 'none',
    headSha: HEAD,
  })
})

test('candidates: a park is handed back only by a record for its own head', async () => {
  const nh = (n) => ({ identifier: `BOS-${n}`, labels: ['agent-build'], attachments: [] })
  const w = candidateWorld({
    tickets: [nh(2), nh(3), nh(4), nh(5)],
    statuses: Object.fromEntries(
      [2, 3, 4, 5].map((n) => [SHA_OF(n), verifyStatus('pending', 'needs human: partial-build')]),
    ),
    reviews: { 5: 'APPROVED' },
    comments: {
      2: [operatorComment(approveMarker(SHA_OF(2), ['partial-build']))],
      3: [operatorComment(approveMarker(OTHER, ['partial-build']))],
      5: [operatorComment(sendBackMarker(SHA_OF(5)))],
    },
    commentsFail: [4],
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.pr, c.approval, c.waive]),
    [[2, 'policy-park-approved', 'partial-build']],
  )
  assert.deepEqual(
    r.skipped.map((x) => [x.ticket, x.reason]),
    [
      ['BOS-3', 'parked'],
      ['BOS-4', 'unknown:approval'],
      ['BOS-5', 'parked'],
    ],
  )
})

test('approve: a failed post approves nothing and writes nothing else; a lost response is read back', async () => {
  const failing = (w, { lands = false } = {}) => {
    const read = w.read
    w.read = (command, args, opts) => {
      if (command === 'gh' && args[2] === 'POST') {
        if (lands) read(command, args, opts)
        return { ok: false, error: 'exit-1', exit: 1, output: '' }
      }
      return read(command, args, opts)
    }
    return w
  }
  const adapter = fakeAdapter()
  const r = await approve(
    { pr: 7, repo: REPO },
    deps(failing(world({ statuses: parkedHuman('partial-build') })), { adapter }),
  )
  assert.deepEqual(
    [r.approved, r.reason, r.approvalUrl],
    [false, 'approval-record-failed', undefined],
  )
  assert.deepEqual(adapter.writeCalls(), [], 'the label is never touched')

  // GitHub took the comment but the response was lost: the read-back finds the record.
  const landed = failing(world({ statuses: parkedHuman('partial-build') }), { lands: true })
  const l = await approve({ pr: 7, repo: REPO }, deps(landed))
  assert.deepEqual(
    [l.approved, l.approvalUrl, l.trackerWrites],
    [true, `${PR_URL}#issuecomment-99`, 'ok'],
  )
})

test('approve: an unreadable settle is unconfirmed, and a send-back racing the record supersedes it', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const read = w.read
  w.read = (command, args, opts) => {
    const r = read(command, args, opts)
    if (command === 'gh' && args[2] === 'POST') w.commentsReadFails = true
    return r
  }
  const adapter = fakeAdapter()
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual(
    [r.approved, r.reason, r.approvalUrl],
    [false, 'approval-unconfirmed', `${PR_URL}#issuecomment-99`],
  )
  assert.deepEqual(adapter.writeCalls(), [])

  const raced = world({ statuses: parkedHuman('partial-build') })
  const inner = raced.read
  raced.read = (command, args, opts) => {
    const out = inner(command, args, opts)
    if (command === 'gh' && args[2] === 'POST' && raced.comments.length === 1)
      raced.comments.push(operatorComment(sendBackMarker(HEAD), { msAgo: -60_000 }))
    return out
  }
  const s = await approve({ pr: 7, repo: REPO }, deps(raced))
  assert.deepEqual([s.approved, s.reason], [false, 'approval-superseded'])
})

test('approve lifts a send-back of a head verify passed outright, and only then', async () => {
  const w = world({ statuses: verified(), comments: [operatorComment(sendBackMarker(HEAD))] })
  const adapter = fakeAdapter()
  const planned = await approve({ pr: 7, repo: REPO, dryRun: true }, deps(w, { adapter }))
  assert.deepEqual([planned.planned, planned.lifted], [true, 'sent-back'])
  assert.deepEqual(
    planned.writes.map((x) => x.kind),
    ['pr-comment'],
  )
  const r = await approve({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual(
    [r.approved, r.lifted, r.waives, r.approvalUrl],
    [true, 'sent-back', '', `${PR_URL}#issuecomment-99`],
  )
  assert.deepEqual(adapter.writeCalls(), [], 'a lift touches no tracker state')
  const posted = w.mutating()[0].args.find((a) => a.startsWith('body='))
  assert.ok(posted.endsWith(`<!-- boss-approve head=${HEAD} -->`), posted)
  // The re-run verify then judges the head plainly and merges it.
  w.prAfterMerge = prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(w))).verdict, 'pass')
  assert.equal((await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))).merged, true)

  // A head that passed under a waiver is re-judged and its re-raised park approved instead.
  const waived = world({
    statuses: [{ ...verified()[0], description: 'verified (approved)' }, ...verified().slice(1)],
    comments: [operatorComment(sendBackMarker(HEAD))],
  })
  const a = await approve({ pr: 7, repo: REPO }, deps(waived))
  assert.deepEqual([a.approved, a.reason], [false, 'sent-back-approved-head'])
  assert.equal(waived.mutating().length, 0)

  // A verified head nobody sent back, or one whose comments cannot be read, has nothing to lift.
  const plain = await approve({ pr: 7, repo: REPO }, deps(world({ statuses: verified() })))
  assert.equal(plain.reason, 'no-standing-park')
  const blind = world({ statuses: verified(), commentsReadFails: true })
  assert.equal((await approve({ pr: 7, repo: REPO }, deps(blind))).reason, 'comments-unreadable')
})

test('approval: only markers by an author with write access count', async () => {
  const run = async (permissions, marker = approveMarker(HEAD, ['partial-build'])) => {
    const w = world({
      statuses: parkedHuman('partial-build'),
      comments: [operatorComment(marker, { association: 'MEMBER', login: 'someone' })],
      permissions,
    })
    return approval({ pr: 7, repo: REPO }, deps(w))
  }
  assert.equal((await run({ someone: 'write' })).approval, 'policy-park-approved')
  assert.equal((await run({ someone: 'read' })).approval, 'none', 'a read-only collaborator')
  assert.equal(
    (await run({ someone: 'not-found' })).approval,
    'none',
    'an org member with no access',
  )
  assert.deepEqual(
    [(await run({ someone: null })).approval, (await run({ someone: null })).reason],
    ['none', 'comments-unreadable'],
  )
  // A read-only account's send-back revokes nothing either.
  const w = world({
    statuses: parkedHuman('partial-build'),
    comments: [
      operatorComment(approveMarker(HEAD, ['partial-build']), { msAgo: 60_000 }),
      operatorComment(sendBackMarker(HEAD), { login: 'reader', msAgo: 1000 }),
    ],
    permissions: { reader: 'read' },
  })
  assert.equal((await approval({ pr: 7, repo: REPO }, deps(w))).approval, 'policy-park-approved')
})

test('approval: operator approvals of one head add up, so a re-judge that swaps codes stays approved', async () => {
  const approvalBy = (kind, head, codes, opts = {}) =>
    operatorComment(
      `${approverMarker(kind === 'operator' ? { kind } : { kind, chat: 'chat-1' })}\n\n${approveMarker(head, codes)}`,
      opts,
    )
  const read = async (park, comments, permissions) => {
    const w = world({ statuses: parkedHuman(park), comments, permissions })
    return approval({ pr: 7, repo: REPO }, deps(w))
  }
  const judgeThenUnproven = (older = {}) => [
    approvalBy('operator', HEAD, ['human-review:judge'], { msAgo: 120_000, ...older }),
    approvalBy('operator', HEAD, ['human-review:unproven'], { msAgo: 60_000 }),
  ]

  // #4364: the judge parked `judge`, then `unproven`, then `judge` again on one head; each park was
  // approved, and the older approval must still cover the re-raised code.
  const covered = await read('human-review:judge', judgeThenUnproven())
  assert.equal(covered.approval, 'policy-park-approved')
  assert.deepEqual(parseHumanReasonList(covered.waive), [
    'human-review:judge',
    'human-review:unproven',
  ])
  assert.equal(
    (await read('human-review:judge,human-review:unproven', judgeThenUnproven())).approval,
    'policy-park-approved',
  )
  assert.equal(
    (await read('human-review:judge,human-review:security', judgeThenUnproven())).approval,
    'none',
    'a code no approval names is still parked',
  )

  // What must still never count towards the union.
  for (const [why, comments, permissions] of [
    [
      'an approval of another head',
      judgeThenUnproven().with(
        0,
        approvalBy('operator', OTHER, ['human-review:judge'], { msAgo: 120_000 }),
      ),
    ],
    [
      'a non-operator approver',
      judgeThenUnproven().with(
        0,
        approvalBy('agent-chat', HEAD, ['human-review:judge'], { msAgo: 120_000 }),
      ),
    ],
    ['an untrusted association', judgeThenUnproven({ association: 'NONE' })],
    ['a read-only author', judgeThenUnproven({ login: 'reader' }), { reader: 'read' }],
    [
      'an approval a later send-back revoked',
      [...judgeThenUnproven(), operatorComment(sendBackMarker(HEAD), { msAgo: 90_000 })],
    ],
  ])
    assert.equal((await read('human-review:judge', comments, permissions)).approval, 'none', why)

  // The re-judge waives the whole union: a head re-entering on a park of one approved code passes
  // the other approved code it raises instead of parking it again.
  const swapped = [
    approvalBy('operator', HEAD, ['partial-build'], { msAgo: 120_000 }),
    approvalBy('operator', HEAD, ['no-receipt'], { msAgo: 60_000 }),
  ]
  const j = await judge(
    { pr: 7, repo: REPO },
    deps(
      world({ statuses: parkedHuman('no-receipt'), pr: { body: PARTIAL_BODY }, comments: swapped }),
    ),
  )
  assert.deepEqual([j.verdict, j.reason], ['pass', 'approved'])
})

test('operatorMarkers keeps only well-formed trusted last-line markers; operatorDecision takes the newest', () => {
  const c = (body, extra = {}) => ({
    id: 1,
    body,
    author_association: 'MEMBER',
    user: { login: 'op' },
    created_at: iso(1000),
    html_url: 'https://x/1',
    ...extra,
  })
  const markers = operatorMarkers([
    c(approveMarker(HEAD, ['human-review:ui', 'partial-build'])),
    c(sendBackMarker(OTHER), { author_association: 'COLLABORATOR' }),
    c(approveMarker(HEAD, [])),
    c(`${approveMarker(HEAD, ['partial-build'])}\n\nquoted afterwards`),
    c(approveMarker(HEAD, ['partial-build']), { author_association: 'NONE' }),
    c(approveMarker(HEAD, ['partial-build']), { user: null }),
    c(approveMarker(HEAD, ['partial-build', 'human-review:ux'])),
    c(`<!-- boss-approve head=${HEAD} waives= -->`),
    c(`<!-- boss-send-back head=${HEAD} waives=partial-build -->`),
    c(`<!-- boss-approve head=${HEAD.slice(1)} waives=partial-build -->`),
    c(null),
    null,
  ])
  assert.deepEqual(
    markers.map((m) => [m.kind, m.head, m.waives, m.login]),
    [
      ['approve', HEAD, 'partial-build,human-review:ui', 'op'],
      ['send-back', OTHER, undefined, 'op'],
      ['approve', HEAD, '', 'op'],
    ],
  )
  assert.deepEqual(operatorMarkers(null), [])

  const m = (kind, head, at, id, waives) => ({ kind, head, at, id, waives, url: `u${id}` })
  assert.deepEqual(
    operatorDecision([m('approve', HEAD, 1, 1, 'partial-build')], HEAD.toUpperCase()),
    { decision: 'approved', waives: 'partial-build', covers: 'partial-build', url: 'u1' },
  )
  assert.deepEqual(
    operatorDecision([m('send-back', HEAD, 2, 1), m('approve', HEAD, 1, 9, 'partial-build')], HEAD),
    { decision: 'sent-back', url: 'u1' },
  )
  assert.deepEqual(
    operatorDecision([m('approve', HEAD, 2, 2, 'partial-build'), m('send-back', HEAD, 2, 1)], HEAD),
    { decision: 'approved', waives: 'partial-build', covers: 'partial-build', url: 'u2' },
    'the larger id breaks a timestamp tie',
  )
  assert.deepEqual(operatorDecision([m('send-back', OTHER, 9, 9)], HEAD), { decision: null })
  assert.deepEqual(operatorDecision([], ''), { decision: null })
})

test('readOperatorMarkers: a failed or malformed read is unreadable, never an empty list', () => {
  const reader =
    (result, permission = { ok: true, payload: { permission: 'admin' } }) =>
    (command, args) =>
      /\/permission$/.test(args[1]) ? permission : result
  const ok = (payload) => ({ ok: true, payload })
  const good = {
    id: 1,
    body: sendBackMarker(HEAD),
    author_association: 'OWNER',
    user: { login: 'op' },
    created_at: iso(0),
  }
  assert.equal(readOperatorMarkers(reader(ok([[good], []])), REPO, 7).markers.length, 1)
  assert.deepEqual(readOperatorMarkers(reader(ok([[]])), REPO, 7), { readable: true, markers: [] })
  for (const bad of [
    { ok: false, error: 'exit-1' },
    ok(null),
    ok({ message: 'Not Found' }),
    ok([{ id: 1 }]),
    ok([[null]]),
    ok([[{ ...good, created_at: 'garbage' }]]),
  ])
    assert.deepEqual(
      readOperatorMarkers(reader(bad), REPO, 7),
      { readable: false },
      JSON.stringify(bad),
    )
  // A permission read that fails, or answers without a permission, is unknown too.
  for (const permission of [{ ok: false, error: 'exit-1' }, ok({})])
    assert.deepEqual(readOperatorMarkers(reader(ok([[good]]), permission), REPO, 7), {
      readable: false,
    })
})

test('main wires approve and mark-merged, accepts --json and rejects stray flags', async () => {
  const w = world({ statuses: parkedHuman('partial-build') })
  const a = await main(['approve', '--pr', '7', '--repo', REPO, '--dry-run', '--json'], deps(w))
  assert.equal(a.planned, true)
  const merged = world({ pr: mergedPr })
  const m = await main(
    ['mark-merged', '--pr', '7', '--repo', REPO, '--dry-run', '--json'],
    deps(merged),
  )
  assert.deepEqual([m.dryRun, m.merged, m.mergeSha], [true, true, MERGED_SHA])
  for (const argv of [
    ['approve', '--pr', '7', '--note', 'x'],
    ['send-back', '--pr', '7', '--note', 'x'],
    ['mark-merged', '--pr', '7', '--head', HEAD],
    ['approve', '--pr', '7', '--for-merge', '--head', HEAD],
    ['approve', '--pr', '7', '--for-merge=yes', '--head', HEAD, '--waives='],
    ['approve'],
  ])
    await assert.rejects(main(argv, deps(world())), UsageError, JSON.stringify(argv))
  assert.equal(w.mutating().length + merged.mutating().length, 0)
})

test('main passes the approve pins through, an empty --waives= included', async () => {
  const w = world({ statuses: verified() })
  const r = await main(
    ['approve', '--pr=7', `--repo=${REPO}`, `--head=${HEAD}`, '--waives=', '--for-merge', '--json'],
    deps(w),
  )
  assert.deepEqual([r.approved, r.waives, r.signOff], [true, '', 'merge'])
  const moved = await main(
    ['approve', '--pr', '7', '--repo', REPO, '--head', OTHER, '--waives', 'partial-build'],
    deps(world({ statuses: parkedHuman('partial-build') })),
  )
  assert.equal(moved.reason, 'head-moved')
  await assert.rejects(main(['approve', '--pr=7', '--dry-run=yes'], deps(world())), UsageError)
})

// ---------------------------------------------------------------------------
// Stale parks: a park the base's current verify policy would no longer raise is re-judged.

const OLD_POLICY = 'f'.repeat(16)
const UI_POLICY = policyText({ humanReview: { ui: ['web/**'] } })
const parkStatus = (description, msAgo = 1000) => ({
  context: 'boss/verify',
  state: 'pending',
  description,
  updated_at: iso(msAgo),
})
const claimStatus = (msAgo) => parkStatus('verifying… t0k3n', msAgo)

// The single-PR world, also answering the candidates read for its one PR on ticket BOS-1.
function sweepWorld(opts = {}) {
  const w = world(opts)
  const read = w.read
  w.read = (command, args, o) => {
    if (isOpenPrsRead(command, args)) {
      w.calls.push({ command, args: [...args] })
      const node = openPrsNode(w.pr, {
        statuses: w.statuses[w.pr.headRefOid],
        rollup: w.pr.statusCheckRollup,
        mergeStateStatus: w.pr.mergeStateStatus,
        ...(opts.baseTip ? { baseTip: opts.baseTip } : {}),
      })
      return openPrsPage(args, [node])
    }
    return read(command, args, o)
  }
  return w
}
function sweepDeps(w, { discover = () => ({ extensions: [] }), adapter = fakeAdapter() } = {}) {
  const ticket = { identifier: 'BOS-1', labels: ['agent-build', 'needs-human'], attachments: [] }
  return deps(w, {
    discover,
    loadConfig: () => candidateConfig(),
    adapter: { ...adapter, selectPlanned: async () => [ticket] },
  })
}
const judged = (w, d) => judge({ pr: 7, repo: REPO }, d)
const parkPost = (j, d) =>
  post(
    {
      pr: 7,
      head: j.headSha,
      verdict: 'human',
      reason: j.reason,
      policy: j.policyFingerprint,
      repo: REPO,
    },
    d,
  )
const policyComments = (w) =>
  w.comments.filter((c) => c.body.trim().split('\n').at(-1).startsWith('<!-- boss-policy-record'))

test('a park raised under a path list that is now empty is re-judged, passes and merges', async () => {
  const w = sweepWorld({
    statuses: [parkStatus('needs human: human-review:security'), receipt()],
    baseConfig: policyText({ humanReview: { security: [] } }),
    diff: ['src/auth/login.go'],
    comments: [operatorComment(policyMarker(HEAD, OLD_POLICY))],
    prAfterMerge: prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }),
  })
  const adapter = fakeAdapter()
  const d = sweepDeps(w, { adapter })
  const found = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    found.candidates.map((c) => [c.pr, c.rejudge, c.approval]),
    [[7, 'policy-changed', undefined]],
  )
  const j = await judged(w, d)
  assert.deepEqual([j.verdict, j.reason, j.held], ['pass', 'verified', undefined])
  const passed = await post({ pr: 7, head: j.headSha, verdict: 'pass', repo: REPO }, d)
  assert.equal(passed.posted, true)
  const merged = await merge({ pr: 7, head: j.headSha, repo: REPO }, d)
  assert.deepEqual([merged.merged, merged.mergeSha], [true, MERGED_SHA])
  assert.deepEqual(w.statusPosts(), [
    { state: 'success', description: 'verified', target: undefined },
  ])
  // The pass clears the label the superseded park left; the merge's Done write repeats it.
  assert.deepEqual(
    adapter.writeCalls().map((c) => c.removeLabels),
    [['needs-human'], ['needs-human']],
  )
})

test('a new head under a needs-human label an older head left is judged, and its pass clears the label', async () => {
  const w = sweepWorld({ statuses: [receipt()] })
  const adapter = fakeAdapter()
  const d = sweepDeps(w, { adapter })
  const found = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    found.candidates.map((c) => [c.pr, c.headSha, c.claim]),
    [[7, HEAD, 'none']],
  )
  const j = await judged(w, d)
  assert.deepEqual([j.verdict, j.reason], ['pass', 'verified'])
  const passed = await post({ pr: 7, head: j.headSha, verdict: 'pass', repo: REPO }, d)
  assert.deepEqual([passed.posted, passed.staleLabel], [true, { outcome: 'ok' }])
  assert.deepEqual(adapter.writeCalls(), [{ issueId: 'BOS-1', removeLabels: ['needs-human'] }])
})

test('an unmarked extension-failed park is re-judged once to rerun its extensions until its head spends its reruns', async () => {
  const discover = () => ({ extensions: [EXT] })
  const parkedWorld = (statuses) =>
    sweepWorld({
      // The claim beneath the park is the run whose extensions malfunctioned.
      statuses: [parkStatus('needs human: extension-failed'), claimStatus(2000), ...statuses],
    })
  const fresh = parkedWorld([receipt()])
  const d = sweepDeps(fresh, { discover })
  const found = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    found.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'unrecorded']],
  )
  const rerun = await judged(fresh, d)
  assert.deepEqual([rerun.verdict, rerun.held], ['extensions-required', undefined])

  const spent = parkedWorld([retryWait(30_000), retryWait(20_000), receipt()])
  const spentDeps = sweepDeps(spent, { discover })
  const held = await judged(spent, spentDeps)
  assert.deepEqual([held.verdict, held.reason, held.held], ['human', 'extension-failed', true])
  // Recorded under the current policy, the spent park is no longer a candidate.
  spent.comments.push(operatorComment(policyMarker(HEAD, held.policyFingerprint)))
  const skipped = await candidates({ repo: REPO }, spentDeps)
  assert.deepEqual(skipped.candidates, [])
  assert.deepEqual(spent.mutating(), [])
})

test('waiting: extension-retry over a standing extension-failed park keeps reruns and approvals live under needs-human', async () => {
  const discover = () => ({ extensions: [EXT] })
  const retryStatuses = [
    retryWait(10_000),
    claimStatus(15_000),
    parkStatusOf('needs human: extension-failed'),
    claimStatus(50_000),
    receipt(),
  ]
  const w = sweepWorld({ statuses: retryStatuses })
  const d = sweepDeps(w, { discover })
  const found = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    found.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'extension-retry']],
  )
  const beforeClaim = await judged(w, d)
  assert.deepEqual([beforeClaim.verdict, beforeClaim.held], ['extensions-required', undefined])

  // Once a live claim sits over the retry wait, judge still runs the extensions.
  const claimed = sweepWorld({ statuses: [claimStatus(5_000), ...retryStatuses] })
  const underClaim = await judged(claimed, sweepDeps(claimed, { discover }))
  assert.deepEqual([underClaim.verdict, underClaim.held], ['extensions-required', undefined])

  // A GitHub PR approval arriving during the retry wait reaches approval() instead of skipping needs-human.
  const approved = sweepWorld({
    statuses: retryStatuses,
    pr: prView({ reviewDecision: 'APPROVED' }),
  })
  const approvedFound = await candidates({ repo: REPO }, sweepDeps(approved, { discover }))
  assert.deepEqual(
    approvedFound.candidates.map((c) => [c.pr, c.approval, c.waive]),
    [[7, 'policy-park-approved', 'extension-failed']],
  )
})

test('claim withdrawals over an extension-failed park or extension-retry wait do not consume extension reruns', async () => {
  const discover = () => ({ extensions: [EXT] })
  // Case 1: failed dispatch over [waiting: extension-retry, verifying…, needs human: extension-failed]
  const retryWorld = sweepWorld({
    statuses: [
      retryWait(10_000),
      claimStatus(15_000),
      parkStatusOf('needs human: extension-failed'),
      claimStatus(50_000),
      receipt(),
    ],
  })
  const retryDeps = sweepDeps(retryWorld, { discover })
  const retryClaim = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, retryDeps)
  assert.equal(retryClaim.won, true)
  const retryRelease = await post(
    { pr: 7, head: HEAD, verdict: 'claim', release: true, token: retryClaim.token, repo: REPO },
    retryDeps,
  )
  assert.equal(retryRelease.released, true)
  assert.equal(retryWorld.statuses[HEAD][0].description, 'waiting: dispatch-unknown')
  const retryFound = await candidates({ repo: REPO }, retryDeps)
  assert.deepEqual(
    retryFound.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'extension-retry']],
  )
  const retryJudged = await judged(retryWorld, retryDeps)
  assert.deepEqual([retryJudged.verdict, retryJudged.held], ['extensions-required', undefined])

  // A GitHub PR approval arriving after a claim withdrawal over the retry wait still reaches approval().
  const retryApproved = sweepWorld({
    statuses: retryWorld.statuses[HEAD],
    pr: prView({ reviewDecision: 'APPROVED' }),
  })
  const retryApprovedFound = await candidates(
    { repo: REPO },
    sweepDeps(retryApproved, { discover }),
  )
  assert.deepEqual(
    retryApprovedFound.candidates.map((c) => [c.pr, c.approval, c.waive]),
    [[7, 'policy-park-approved', 'extension-failed']],
  )

  // Case 2: repeated failed dispatches over an unrecorded extension-failed park never exhaust its reruns.
  const parkWorld = sweepWorld({
    statuses: [parkStatusOf('needs human: extension-failed'), claimStatus(50_000), receipt()],
  })
  const parkDeps = sweepDeps(parkWorld, { discover })
  for (let i = 0; i < 3; i++) {
    const claimed = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, parkDeps)
    assert.equal(claimed.won, true)
    const released = await post(
      { pr: 7, head: HEAD, verdict: 'claim', release: true, token: claimed.token, repo: REPO },
      parkDeps,
    )
    assert.equal(released.released, true)
    assert.equal(parkWorld.statuses[HEAD][0].description, 'waiting: dispatch-unknown')
  }
  const parkFound = await candidates({ repo: REPO }, parkDeps)
  assert.deepEqual(
    parkFound.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'unrecorded']],
  )
  const parkJudged = await judged(parkWorld, parkDeps)
  assert.deepEqual([parkJudged.verdict, parkJudged.held], ['extensions-required', undefined])
})

test('ordinary waits over an extension-failed park on a needs-human ticket preserve retry eligibility', async () => {
  const discover = () => ({ extensions: [EXT] })

  // Case 1: unrecorded older extension-failed park on a needs-human ticket sitting under waiting: stack-busy.
  const unrecordedWorld = sweepWorld({
    statuses: [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'waiting: stack-busy',
        updated_at: iso(5_000),
      },
      claimStatus(15_000),
      parkStatusOf('needs human: extension-failed'),
      claimStatus(50_000),
      receipt(),
    ],
  })
  const unrecordedDeps = sweepDeps(unrecordedWorld, { discover })
  const unrecordedFound = await candidates({ repo: REPO }, unrecordedDeps)
  assert.deepEqual(
    unrecordedFound.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'unrecorded']],
  )
  const unrecordedJudged = await judged(unrecordedWorld, unrecordedDeps)
  assert.deepEqual(
    [unrecordedJudged.verdict, unrecordedJudged.held],
    ['extensions-required', undefined],
  )

  // Case 2: recorded extension-failed park with active waiting: extension-retry beneath waiting: stack-busy.
  const fp = (
    await judged(sweepWorld({ statuses: [receipt()] }), sweepDeps(sweepWorld(), { discover }))
  ).policyFingerprint
  const retryBusyWorld = sweepWorld({
    statuses: [
      {
        context: 'boss/verify',
        state: 'pending',
        description: 'waiting: stack-busy',
        updated_at: iso(5_000),
      },
      claimStatus(8_000),
      retryWait(10_000),
      claimStatus(15_000),
      parkStatusOf('needs human: extension-failed'),
      claimStatus(50_000),
      receipt(),
    ],
    comments: [operatorComment(policyMarker(HEAD, fp))],
  })
  const retryBusyDeps = sweepDeps(retryBusyWorld, { discover })
  const retryBusyFound = await candidates({ repo: REPO }, retryBusyDeps)
  assert.deepEqual(
    retryBusyFound.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'extension-retry']],
  )
  const retryBusyJudged = await judged(retryBusyWorld, retryBusyDeps)
  assert.deepEqual(
    [retryBusyJudged.verdict, retryBusyJudged.held],
    ['extensions-required', undefined],
  )

  // Case 3: an operator send-back still holds the needs-human ticket.
  const sentBackWorld = sweepWorld({
    statuses: retryBusyWorld.statuses[HEAD],
    comments: [operatorComment(policyMarker(HEAD, fp)), operatorComment(sendBackMarker(HEAD))],
  })
  const sentBackFound = await candidates({ repo: REPO }, sweepDeps(sentBackWorld, { discover }))
  assert.deepEqual(sentBackFound.candidates, [])
  assert.deepEqual(
    sentBackFound.skipped.map((x) => [x.pr, x.reason]),
    [[7, 'needs-human']],
  )
})

test('claim-release and retry waits over a recorded standing park re-judge to restore the park status', async () => {
  const discover = () => ({ extensions: [EXT] })
  const fp = (
    await judged(sweepWorld({ statuses: [receipt()] }), sweepDeps(sweepWorld(), { discover }))
  ).policyFingerprint

  for (const [label, waitDesc, parkDesc, expectedReason, prOverrides] of [
    [
      'claim withdrawal over recorded extension-failed park',
      'waiting: dispatch-unknown',
      'needs human: extension-failed',
      'extension-failed',
      {},
    ],
    [
      'extension-retry wait over recorded non-extension-failed park',
      'waiting: extension-retry',
      'needs human: partial-build',
      'partial-build',
      { body: PARTIAL_BODY },
    ],
    [
      'claim-expired wait over recorded standing park',
      'waiting: claim-expired',
      'needs human: partial-build',
      'partial-build',
      { body: PARTIAL_BODY },
    ],
  ]) {
    const w = sweepWorld({
      pr: prView(prOverrides),
      statuses: [
        { context: 'boss/verify', state: 'pending', description: waitDesc, updated_at: iso(5_000) },
        claimStatus(10_000),
        parkStatusOf(parkDesc),
        claimStatus(50_000),
        receipt(),
      ],
      comments: [operatorComment(policyMarker(HEAD, fp))],
    })
    const d = sweepDeps(w, { discover })
    const found = await candidates({ repo: REPO }, d)
    assert.deepEqual(
      found.candidates.map((c) => [c.pr, c.rejudge]),
      [[7, 'restore-park']],
      label,
    )
    const held = await judged(w, d)
    assert.deepEqual([held.verdict, held.reason, held.held], ['human', expectedReason, true], label)
    const posted = await parkPost(held, d)
    assert.equal(posted.posted, true, label)
    assert.equal(w.statuses[HEAD][0].state, 'success', label)
    assert.equal(w.statuses[HEAD][0].description, parkDesc, label)

    const next = await candidates({ repo: REPO }, d)
    assert.deepEqual(next.candidates, [], `${label}: settles after restore`)
    assert.deepEqual(
      next.skipped.map((x) => [x.pr, x.reason]),
      [[7, 'parked']],
      `${label}: skipped as parked after restore`,
    )
  }
})

test('re-posting an extension-failed park via restore-park or prior re-posts does not consume extension attempts', async () => {
  const dir = tmp()
  try {
    const discover = () => ({ extensions: [EXT] })
    const timedOut = jsonFile(dir, 'timed-out.json', [{ extension: EXT.name, timedOut: true }])
    const baseConfigV1 = UI_POLICY
    const baseConfigV2 = policyText({ humanReview: { security: [] } })
    const fpV1 = (
      await judged(
        sweepWorld({ statuses: [receipt()], baseConfig: baseConfigV1 }),
        sweepDeps(sweepWorld({ baseConfig: baseConfigV1 }), { discover }),
      )
    ).policyFingerprint

    // Path 1: repeated restore-park cycles over a recorded extension-failed park never spend
    // EXTENSION_ATTEMPTS, so a later policy change still reruns and preserves its retry budget.
    const w = sweepWorld({
      baseConfig: baseConfigV1,
      statuses: [
        parkStatus('needs human: extension-failed', 60_000),
        claimStatus(70_000),
        receipt(),
      ],
      comments: [operatorComment(policyMarker(HEAD, fpV1))],
    })
    const d1 = sweepDeps(w, { discover })
    for (const [waitDesc, age] of [
      ['waiting: dispatch-unknown', 40_000],
      ['waiting: claim-expired', 30_000],
      ['waiting: extension-retry · stack-busy', 20_000],
    ]) {
      w.statuses[HEAD].unshift(
        { context: 'boss/verify', state: 'pending', description: waitDesc, updated_at: iso(age) },
        claimStatus(age + 2_000),
      )
      const found = await candidates({ repo: REPO }, d1)
      assert.deepEqual(
        found.candidates.map((c) => [c.pr, c.rejudge]),
        [[7, 'restore-park']],
        waitDesc,
      )
      const held = await judged(w, d1)
      assert.deepEqual([held.verdict, held.reason, held.held], ['human', 'extension-failed', true])
      const posted = await parkPost(held, d1)
      assert.equal(posted.posted, true, waitDesc)
      w.statuses[HEAD][0].updated_at = iso(age - 1_000)
    }
    // Four extension-failed park entries now sit in history, all from one malfunction episode.
    assert.equal(
      w.statuses[HEAD].filter((s) => s.description === 'needs human: extension-failed').length,
      4,
    )
    // When base policy changes, the single episode still reruns and a transient failure waits.
    w.baseConfig = baseConfigV2
    const d2 = sweepDeps(w, { discover })
    const afterPolicy = await candidates({ repo: REPO }, d2)
    assert.deepEqual(
      afterPolicy.candidates.map((c) => [c.pr, c.rejudge]),
      [[7, 'policy-changed']],
    )
    const rerun = await judged(w, d2)
    assert.deepEqual([rerun.verdict, rerun.held], ['extensions-required', undefined])
    const retryAfterRestore = await judge({ pr: 7, repo: REPO, extensionResults: timedOut }, d2)
    assert.deepEqual(
      [retryAfterRestore.verdict, retryAfterRestore.reason],
      ['wait', 'extension-retry'],
    )

    // Path 2: legacy pending->success park upgrade and pre-change claim withdrawals that
    // re-posted needs human: extension-failed still count as one malfunction on PARK_HOLD_REVISION
    // rerun, leaving two reruns before exhaustion.
    const legacy = sweepWorld({
      statuses: [
        parkStatus('needs human: extension-failed', 10_000),
        claimStatus(15_000),
        parkStatus('needs human: extension-failed', 20_000),
        claimStatus(25_000),
        parkStatus('needs human: extension-failed', 30_000),
        {
          context: 'boss/verify',
          state: 'pending',
          description: 'needs human: extension-failed',
          updated_at: iso(40_000),
        },
        claimStatus(50_000),
        receipt(),
      ],
    })
    const legacyDeps = sweepDeps(legacy, { discover })
    const legacyFound = await candidates({ repo: REPO }, legacyDeps)
    assert.deepEqual(
      legacyFound.candidates.map((c) => [c.pr, c.rejudge]),
      [[7, 'unrecorded']],
    )
    const legacyJudged = await judged(legacy, legacyDeps)
    assert.deepEqual([legacyJudged.verdict, legacyJudged.held], ['extensions-required', undefined])
    const legacyRetry = await judge({ pr: 7, repo: REPO, extensionResults: timedOut }, legacyDeps)
    assert.deepEqual([legacyRetry.verdict, legacyRetry.reason], ['wait', 'extension-retry'])

    // After an intervening waiting: extension-retry, a second retry + final park spends all 3.
    const exhausted = sweepWorld({
      statuses: [
        parkStatus('needs human: extension-failed', 5_000),
        claimStatus(7_000),
        retryWait(10_000),
        claimStatus(15_000),
        ...legacy.statuses[HEAD],
      ],
    })
    const exhaustedJudged = await judged(exhausted, sweepDeps(exhausted, { discover }))
    assert.deepEqual(
      [exhaustedJudged.verdict, exhaustedJudged.reason, exhaustedJudged.held],
      ['human', 'extension-failed', true],
    )

    // A non-extension-failed verdict between two extension-failed parks starts a new episode.
    const resetEpisode = sweepWorld({
      statuses: [
        parkStatus('needs human: extension-failed', 10_000),
        claimStatus(15_000),
        {
          context: 'boss/verify',
          state: 'failure',
          description: 'defect: 1 finding(s)',
          updated_at: iso(25_000),
        },
        parkStatus('needs human: extension-failed', 40_000),
        claimStatus(50_000),
        receipt(),
      ],
    })
    const thirdMalfunction = await judge(
      { pr: 7, repo: REPO, extensionResults: timedOut },
      sweepDeps(resetEpisode, { discover }),
    )
    assert.deepEqual(
      [thirdMalfunction.verdict, thirdMalfunction.reason],
      ['human', 'extension-failed'],
    )
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('tickFingerprint includes baseTip for heads sitting under replacesPark statuses (waits, cannot-assess, and claims)', () => {
  for (const [state, description, ageMs] of [
    ['pending', 'waiting: extension-retry', 5_000],
    ['pending', 'waiting: claim-unconfirmed', 5_000],
    ['pending', 'waiting: dispatch-unknown', 5_000],
    ['pending', 'waiting: claim-expired', 5_000],
    ['pending', 'waiting: stack-busy', 5_000],
    ['pending', 'verifying… stale-run', CLAIM_STALE_AFTER_MS + 60_000],
    ['pending', 'verifying… live-run', 5_000],
    ['error', 'cannot assess: pr-unreadable', 5_000],
  ]) {
    const mk = (baseTip) =>
      tickFingerprint(
        fpInput({
          tickets: [fpTicket(3)],
          rows: fpRows([
            openPrsNode(fpPr(3, { baseRefName: 'release' }), {
              statuses: verifyStatus(state, description, ageMs),
              rollup: green,
              baseTip,
            }),
          ]),
        }),
      )
    assert.notEqual(mk(MERGED_SHA), mk(OTHER), `${state}: ${description}`)
  }
})

test('stale claim over a recorded extension-failed park on a needs-human ticket invalidates quietFingerprint when baseTip moves', async () => {
  const discover = () => ({ extensions: [EXT] })
  const baseConfigV1 = UI_POLICY
  const baseConfigV2 = policyText({ humanReview: { security: [] } })
  const fpV1 = (
    await judged(
      sweepWorld({ statuses: [receipt()], baseConfig: baseConfigV1 }),
      sweepDeps(sweepWorld({ baseConfig: baseConfigV1 }), { discover }),
    )
  ).policyFingerprint
  const staleStatuses = [
    claimStatus(CLAIM_STALE_AFTER_MS + 60_000),
    parkStatus('needs human: extension-failed', CLAIM_STALE_AFTER_MS + 120_000),
    claimStatus(CLAIM_STALE_AFTER_MS + 180_000),
    receipt(),
  ]
  const w1 = sweepWorld({
    statuses: staleStatuses,
    comments: [operatorComment(policyMarker(HEAD, fpV1))],
    baseConfig: baseConfigV1,
  })
  const first = await candidates({ repo: REPO }, sweepDeps(w1, { discover }))
  assert.deepEqual(first.candidates, [])
  assert.deepEqual(
    first.skipped.map((s) => [s.pr, s.reason]),
    [[7, 'needs-human']],
  )
  assert.equal(first.skippable, true)
  assert.equal(first.wakeAt, undefined)

  const quiet = await candidates(
    { repo: REPO, quietFingerprint: first.fingerprint },
    sweepDeps(
      sweepWorld({
        statuses: staleStatuses,
        comments: [operatorComment(policyMarker(HEAD, fpV1))],
        baseConfig: baseConfigV1,
      }),
      { discover },
    ),
  )
  assert.equal(quiet.unchanged, true)

  const movedWorld = sweepWorld({
    statuses: staleStatuses,
    comments: [operatorComment(policyMarker(HEAD, fpV1))],
    baseConfig: baseConfigV2,
    baseTip: OTHER,
  })
  const moved = await candidates(
    { repo: REPO, quietFingerprint: first.fingerprint },
    sweepDeps(movedWorld, { discover }),
  )
  assert.equal(moved.unchanged, undefined)
  assert.deepEqual(
    moved.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'policy-changed']],
  )
})

test('candidates admit off-selection PRs sitting on extension-retry and claim-release waits', async () => {
  const discover = () => ({ extensions: [EXT] })
  const baseConfig = UI_POLICY
  const fp = (
    await judged(
      sweepWorld({ statuses: [receipt()], baseConfig }),
      sweepDeps(sweepWorld({ baseConfig }), { discover }),
    )
  ).policyFingerprint

  const prs = [1, 2, 3, 4, 5].map((n) => ({
    number: n,
    url: `https://github.com/o/r/pull/${n}`,
    body: n === 4 ? `${ticketBody(`BOS-${n}`)}\n${PARTIAL_BODY}` : ticketBody(`BOS-${n}`),
    headRefOid: SHA_OF(n),
    isDraft: false,
  }))
  const w = candidateWorld({
    tickets: [],
    prs,
    labels: {
      'BOS-1': ['bug'],
      'BOS-2': ['needs-human'],
      'BOS-3': ['needs-human'],
      'BOS-4': ['bug'],
      'BOS-5': ['needs-human'],
    },
    statuses: {
      // Off-selection PR with first transient extension malfunction (no standing park beneath).
      [SHA_OF(1)]: verifyNodes(['pending', 'waiting: extension-retry', 5_000]),
      // Off-selection needs-human PR with extension-retry over standing extension-failed park.
      [SHA_OF(2)]: verifyNodes(
        ['pending', 'waiting: extension-retry', 5_000],
        ['pending', 'needs human: extension-failed', 20_000],
      ),
      // Off-selection needs-human PR with extension-retry over standing park, approved by human.
      [SHA_OF(3)]: verifyNodes(
        ['pending', 'waiting: extension-retry', 5_000],
        ['pending', 'needs human: extension-failed', 20_000],
      ),
      // Off-selection PR with extension-retry over recorded non-extension-failed park -> restore-park.
      [SHA_OF(4)]: verifyNodes(
        ['pending', 'waiting: extension-retry', 5_000],
        ['pending', 'needs human: partial-build', 20_000],
      ),
      // Off-selection needs-human PR with withdrawn claim over unrecorded extension-failed park.
      [SHA_OF(5)]: verifyNodes(
        ['pending', 'waiting: dispatch-unknown', 5_000],
        ['pending', 'needs human: extension-failed', 20_000],
      ),
    },
    reviews: { 3: 'APPROVED' },
    comments: {
      4: [operatorComment(policyMarker(SHA_OF(4), fp))],
    },
  })
  const baseRead = w.read
  w.read = (command, args, opts) => {
    if (command === 'gh' && args[0] === 'api' && args[1] === `repos/${REPO}/commits/main`) {
      const payload = { sha: BASE }
      return { ok: true, payload, output: JSON.stringify(payload), exit: 0 }
    }
    if (command === 'gh' && args[0] === 'api' && args[1]?.includes('/contents/.boss-skills.json')) {
      const payload = {
        type: 'file',
        encoding: 'base64',
        content: Buffer.from(baseConfig).toString('base64'),
      }
      return { ok: true, payload, output: JSON.stringify(payload), exit: 0 }
    }
    return baseRead(command, args, opts)
  }
  const result = await candidates(
    { repo: REPO },
    deps(w, { discover, adapter: w.adapter, loadConfig: () => candidateConfig() }),
  )
  assert.deepEqual(
    result.candidates.map((c) => [c.pr, c.approval ?? null, c.rejudge ?? null]),
    [
      [1, null, null],
      [2, null, 'extension-retry'],
      [3, 'policy-park-approved', null],
      [4, null, 'restore-park'],
      [5, null, 'unrecorded'],
    ],
  )
  for (const n of [1, 2, 3, 4, 5])
    assert.deepEqual(
      result.admission.find(({ pr }) => pr === n),
      {
        pr: n,
        head: SHA_OF(n),
        state: 'admitted',
        reason: 'judged',
      },
    )
})

test('ordinary waits during extension-retry or extension-failed reruns preserve off-selection admission and retry budget', async () => {
  const dir = tmp()
  try {
    const discover = () => ({ extensions: [EXT] })
    const baseConfig = UI_POLICY
    const fp = (
      await judged(
        sweepWorld({ statuses: [receipt()], baseConfig }),
        sweepDeps(sweepWorld({ baseConfig }), { discover }),
      )
    ).policyFingerprint

    // 1. postWait prefixes ordinary waits over an active extension-retry or extension-failed park,
    // without touching claim-release waits or ordinary non-extension-failed parks.
    const stackBusyFile = jsonFile(dir, 'stack-busy.json', [
      { extension: EXT.name, result: { ...waitResult('stack-busy'), extension: EXT.name } },
    ])
    const timedOutFile = jsonFile(dir, 'timed-out.json', [{ extension: EXT.name, timedOut: true }])

    const retryWorld = sweepWorld({
      statuses: [retryWait(10_000), claimStatus(20_000), receipt()],
      baseConfig,
    })
    const retryDeps = sweepDeps(retryWorld, { discover })
    const claimed = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, retryDeps)
    assert.equal(claimed.won, true)
    const busyVerdict = await judge(
      { pr: 7, repo: REPO, extensionResults: stackBusyFile },
      retryDeps,
    )
    assert.deepEqual([busyVerdict.verdict, busyVerdict.reason], ['wait', 'stack-busy'])
    const postedBusy = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'wait',
        reason: busyVerdict.reason,
        token: claimed.token,
        repo: REPO,
      },
      retryDeps,
    )
    assert.equal(postedBusy.posted, true)
    assert.equal(retryWorld.statuses[HEAD][0].description, 'waiting: extension-retry · stack-busy')
    // Re-posting the same wait without a new claim is a no-op and never downgrades to plain waiting.
    const repost = await post(
      { pr: 7, head: HEAD, verdict: 'wait', reason: 'stack-busy', repo: REPO },
      retryDeps,
    )
    assert.equal(repost.skipped, 'already-posted')
    assert.equal(retryWorld.statuses[HEAD][0].description, 'waiting: extension-retry · stack-busy')
    // The stack-busy wait did not consume retry budget: a second transient malfunction still waits.
    const claimed2 = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, retryDeps)
    assert.equal(claimed2.won, true)
    const secondMalfunction = await judge(
      { pr: 7, repo: REPO, extensionResults: timedOutFile },
      retryDeps,
    )
    assert.deepEqual(
      [secondMalfunction.verdict, secondMalfunction.reason],
      ['wait', 'extension-retry'],
    )

    // Unrecorded extension-failed park: postWait also tags ordinary waits, while claim-expired stays exact.
    const parkWorld = sweepWorld({
      statuses: [parkStatusOf('needs human: extension-failed'), claimStatus(50_000), receipt()],
      baseConfig,
    })
    const parkDeps = sweepDeps(parkWorld, { discover })
    const parkClaim = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, parkDeps)
    assert.equal(parkClaim.won, true)
    const parkBusy = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'wait',
        reason: 'stack-busy',
        token: parkClaim.token,
        repo: REPO,
      },
      parkDeps,
    )
    assert.equal(parkBusy.posted, true)
    assert.equal(parkWorld.statuses[HEAD][0].description, 'waiting: extension-retry · stack-busy')
    const parkExpired = await post(
      { pr: 7, head: HEAD, verdict: 'wait', reason: 'claim-expired', repo: REPO },
      parkDeps,
    )
    assert.equal(parkExpired.posted, true)
    assert.equal(parkWorld.statuses[HEAD][0].description, 'waiting: claim-expired')

    // Non-extension-failed park (partial-build) keeps plain waiting: stack-busy.
    const partialWorld = sweepWorld({
      statuses: [claimStatus(5_000), parkStatusOf('needs human: partial-build'), receipt()],
      baseConfig,
    })
    const partialBusy = await post(
      { pr: 7, head: HEAD, verdict: 'wait', reason: 'stack-busy', token: 't0k3n', repo: REPO },
      sweepDeps(partialWorld, { discover }),
    )
    assert.equal(partialBusy.posted, true)
    assert.equal(partialWorld.statuses[HEAD][0].description, 'waiting: stack-busy')

    // 2. Subsequent candidates() scans admit off-selection PRs carrying the tagged ordinary wait
    // across fallback: 'gate' for both ticket-not-selected and ticket-needs-person tickets.
    const prs = [1, 2, 3, 4, 5].map((n) => ({
      number: n,
      url: `https://github.com/o/r/pull/${n}`,
      body: ticketBody(`BOS-${n}`),
      headRefOid: SHA_OF(n),
      isDraft: false,
    }))
    const w = candidateWorld({
      tickets: [],
      prs,
      labels: {
        'BOS-1': ['bug'],
        'BOS-2': ['needs-human'],
        'BOS-3': ['needs-human'],
        'BOS-4': ['needs-human'],
        'BOS-5': ['needs-human'],
      },
      statuses: {
        // Off-selection PR (ticket-not-selected) on follow-up wait after first transient malfunction.
        [SHA_OF(1)]: verifyNodes(
          ['pending', 'waiting: extension-retry · stack-busy', 2_000],
          ['pending', 'verifying… t2', 4_000],
          ['pending', 'waiting: extension-retry', 10_000],
        ),
        // Off-selection needs-human PR on follow-up wait over recorded extension-failed + active retry.
        [SHA_OF(2)]: verifyNodes(
          ['pending', 'waiting: extension-retry · stack-busy', 2_000],
          ['pending', 'verifying… t2', 4_000],
          ['pending', 'waiting: extension-retry', 10_000],
          ['pending', 'needs human: extension-failed', 20_000],
        ),
        // Off-selection needs-human PR on follow-up wait over unrecorded extension-failed park.
        [SHA_OF(3)]: verifyNodes(
          ['pending', 'waiting: extension-retry · stack-busy', 2_000],
          ['pending', 'verifying… t2', 4_000],
          ['pending', 'needs human: extension-failed', 20_000],
        ),
        // Off-selection needs-human PR on follow-up wait over recorded extension-failed park, approved.
        [SHA_OF(4)]: verifyNodes(
          ['pending', 'waiting: extension-retry · stack-busy', 2_000],
          ['pending', 'verifying… t2', 4_000],
          ['pending', 'needs human: extension-failed', 20_000],
        ),
        // Off-selection needs-human PR on follow-up wait over recorded extension-failed park with no
        // active extension-retry and no approval -> restore-park (never falsely reruns as extension-retry).
        [SHA_OF(5)]: verifyNodes(
          ['pending', 'waiting: extension-retry · stack-busy', 2_000],
          ['pending', 'verifying… t2', 4_000],
          ['pending', 'needs human: extension-failed', 20_000],
        ),
      },
      reviews: { 4: 'APPROVED' },
      comments: {
        2: [operatorComment(policyMarker(SHA_OF(2), fp))],
        4: [operatorComment(policyMarker(SHA_OF(4), fp))],
        5: [operatorComment(policyMarker(SHA_OF(5), fp))],
      },
    })
    const baseRead = w.read
    w.read = (command, args, opts) => {
      if (command === 'gh' && args[0] === 'api' && args[1] === `repos/${REPO}/commits/main`) {
        const payload = { sha: BASE }
        return { ok: true, payload, output: JSON.stringify(payload), exit: 0 }
      }
      if (
        command === 'gh' &&
        args[0] === 'api' &&
        args[1]?.includes('/contents/.boss-skills.json')
      ) {
        const payload = {
          type: 'file',
          encoding: 'base64',
          content: Buffer.from(baseConfig).toString('base64'),
        }
        return { ok: true, payload, output: JSON.stringify(payload), exit: 0 }
      }
      return baseRead(command, args, opts)
    }
    const result = await candidates(
      { repo: REPO },
      deps(w, { discover, adapter: w.adapter, loadConfig: () => candidateConfig() }),
    )
    assert.deepEqual(
      result.candidates.map((c) => [c.pr, c.approval ?? null, c.rejudge ?? null]),
      [
        [1, null, null],
        [2, null, 'extension-retry'],
        [3, null, 'unrecorded'],
        [4, 'policy-park-approved', null],
        [5, null, 'restore-park'],
      ],
    )
    for (const n of [1, 2, 3, 4, 5])
      assert.deepEqual(
        result.admission.find(({ pr }) => pr === n),
        {
          pr: n,
          head: SHA_OF(n),
          state: 'admitted',
          reason: 'judged',
        },
      )
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('off-selection claim-release waits and cannot-assess holds require a standing park or active extension-retry', async () => {
  const prs = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10].map((n) => ({
    number: n,
    url: `https://github.com/o/r/pull/${n}`,
    body: ticketBody(`BOS-${n}`),
    headRefOid: SHA_OF(n),
    isDraft: false,
  }))
  const w = candidateWorld({
    tickets: [],
    prs,
    labels: {
      'BOS-1': ['bug'],
      'BOS-2': ['bug'],
      'BOS-3': ['bug'],
      'BOS-4': ['bug'],
      'BOS-5': ['needs-human'],
      'BOS-6': ['needs-human'],
      'BOS-7': ['bug'],
      'BOS-8': ['needs-human'],
      'BOS-9': ['needs-human'],
      'BOS-10': ['bug'],
    },
    statuses: {
      // Unparked off-selection PRs with claim-release waits, cannot-assess, or unbacked follow-up wait.
      [SHA_OF(1)]: verifyNodes(['pending', 'waiting: claim-unconfirmed', 5_000]),
      [SHA_OF(2)]: verifyNodes(['pending', 'waiting: dispatch-unknown', 5_000]),
      [SHA_OF(3)]: verifyNodes(['pending', 'waiting: claim-expired', 5_000]),
      [SHA_OF(4)]: verifyNodes(['error', 'cannot assess: pr-unreadable', 5_000]),
      [SHA_OF(5)]: verifyNodes(['pending', 'waiting: dispatch-unknown', 5_000]),
      [SHA_OF(6)]: verifyNodes(['error', 'cannot assess: pr-unreadable', 5_000]),
      [SHA_OF(7)]: verifyNodes(['pending', 'waiting: extension-retry · stack-busy', 5_000]),
      // Standing park beneath cannot-assess (unapproved): admitted as judged, held as parked.
      [SHA_OF(8)]: verifyNodes(
        ['error', 'cannot assess: pr-unreadable', 5_000],
        ['pending', 'needs human: partial-build', 20_000],
      ),
      // Standing park beneath cannot-assess (approved): admitted as judged and emitted with approval.
      [SHA_OF(9)]: verifyNodes(
        ['error', 'cannot assess: pr-unreadable', 5_000],
        ['pending', 'needs human: partial-build', 20_000],
      ),
      // Active extension-retry beneath claim-release wait: still admitted as judged.
      [SHA_OF(10)]: verifyNodes(
        ['pending', 'waiting: dispatch-unknown', 5_000],
        ['pending', 'verifying… t2', 10_000],
        ['pending', 'waiting: extension-retry', 20_000],
      ),
    },
    reviews: { 9: 'APPROVED' },
  })
  const result = await candidates(
    { repo: REPO },
    deps(w, { adapter: w.adapter, loadConfig: () => candidateConfig() }),
  )
  assert.deepEqual(
    result.candidates.map((c) => [c.pr, c.approval ?? null]),
    [
      [9, 'policy-park-approved'],
      [10, null],
    ],
  )
  assert.deepEqual(
    result.skipped.find((s) => s.pr === 8),
    { ticket: 'BOS-8', pr: 8, reason: 'parked' },
  )
  for (const n of [1, 2, 3, 4, 7]) {
    assert.deepEqual(
      result.admission.find(({ pr }) => pr === n),
      {
        pr: n,
        head: SHA_OF(n),
        state: 'pending',
        reason: 'ticket-not-selected',
        rule: 'labels',
      },
    )
  }
  for (const n of [5, 6]) {
    assert.deepEqual(
      result.admission.find(({ pr }) => pr === n),
      {
        pr: n,
        head: SHA_OF(n),
        state: 'pending',
        reason: 'ticket-needs-person',
      },
    )
  }
  for (const n of [8, 9, 10]) {
    assert.deepEqual(
      result.admission.find(({ pr }) => pr === n),
      {
        pr: n,
        head: SHA_OF(n),
        state: 'admitted',
        reason: 'judged',
      },
    )
  }

  // Unreadable status history during off-selection judgedHead check fails closed: never admitted as
  // a candidate and never marked skippable for a quiet tick.
  const unreadPr = {
    number: 11,
    url: 'https://github.com/o/r/pull/11',
    body: ticketBody('BOS-11'),
    headRefOid: SHA_OF(11),
    isDraft: false,
  }
  const unreadWorld = candidateWorld({
    tickets: [],
    prs: [unreadPr],
    labels: { 'BOS-11': ['bug'] },
    statuses: {
      [SHA_OF(11)]: verifyNodes(
        ['pending', 'waiting: dispatch-unknown', 5_000],
        ['pending', 'needs human: extension-failed', 20_000],
      ),
    },
  })
  const unreadBaseRead = unreadWorld.read
  unreadWorld.read = (command, args, opts) => {
    if (
      command === 'gh' &&
      args[0] === 'api' &&
      typeof args[1] === 'string' &&
      args[1].includes(`/commits/${SHA_OF(11)}/status`)
    ) {
      return { ok: false, exit: 1, output: '502 Bad Gateway' }
    }
    return unreadBaseRead(command, args, opts)
  }
  const unreadResult = await candidates(
    { repo: REPO },
    deps(unreadWorld, { adapter: unreadWorld.adapter, loadConfig: () => candidateConfig() }),
  )
  assert.deepEqual(unreadResult.candidates, [])
  assert.equal(unreadResult.skippable, false)
  assert.deepEqual(
    unreadResult.admission.find(({ pr }) => pr === 11),
    {
      pr: 11,
      head: SHA_OF(11),
      state: 'pending',
      reason: 'candidate-unread',
    },
  )
})

test('an unusable-review extension-failed park records its policy once and settles to a quiet tick', async () => {
  const baseConfig = admissionText({ human: { admit: true } })
  const pr = { ...handView({ labels: [{ name: 'boss-merge-on-pass' }] }), number: 7 }
  const w = sweepWorld({
    pr,
    statuses: [parkStatusOf('needs human: extension-failed'), claimStatus(50_000)],
    baseConfig,
  })
  const d = deps(w, {
    discover: () => ({ extensions: [] }),
    loadConfig: () => candidateConfig(),
    adapter: { ...fakeAdapter(), selectPlanned: async () => [] },
  })
  const first = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    first.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'unrecorded']],
  )
  const held = await judged(w, d)
  assert.deepEqual([held.verdict, held.reason, held.held], ['human', 'extension-failed', true])
  const posted = await parkPost(held, d)
  assert.deepEqual([posted.skipped, posted.policyRecord], ['already-posted', 'posted'])

  const second = await candidates({ repo: REPO }, d)
  assert.deepEqual(second.candidates, [])
  assert.deepEqual(
    second.skipped.map((x) => [x.pr, x.reason]),
    [[7, 'parked']],
  )
  assert.equal(tickWasQuiet(second, [], false), true)
})

test('a non-transient extension-failed park holds at once under its recorded policy without rerunning', async () => {
  const dir = tmp()
  try {
    const discover = () => ({ extensions: [EXT] })
    const malformed = jsonFile(dir, 'malformed.json', [
      { extension: EXT.name, result: { ok: true, verdict: 'maybe' } },
    ])
    const w = sweepWorld({ statuses: [receipt()] })
    const d = sweepDeps(w, { discover })
    const claimed = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, d)
    assert.equal(claimed.won, true)
    const parked = await judge({ pr: 7, repo: REPO, extensionResults: malformed }, d)
    assert.deepEqual([parked.verdict, parked.reason], ['human', 'extension-failed'])
    const posted = await post(
      {
        pr: 7,
        head: parked.headSha,
        verdict: 'human',
        reason: parked.reason,
        policy: parked.policyFingerprint,
        token: claimed.token,
        repo: REPO,
      },
      d,
    )
    assert.deepEqual([posted.posted, posted.policyRecord], [true, 'posted'])

    const next = await candidates({ repo: REPO }, d)
    assert.deepEqual(next.candidates, [])
    assert.deepEqual(
      next.skipped.map((x) => [x.pr, x.reason]),
      [[7, 'parked']],
    )
    assert.equal(tickWasQuiet(next, [], false), true)

    const rejudged = await judged(w, d)
    assert.deepEqual(
      [rejudged.verdict, rejudged.reason, rejudged.held],
      ['human', 'extension-failed', true],
    )
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('a park whose codes still stand under the recorded policy is never re-judged and writes nothing', async () => {
  const fingerprint = policyFingerprint(JSON.parse(UI_POLICY).verifyDefaults, [], { root: TRUSTED })
  const w = sweepWorld({
    statuses: [parkStatus('needs human: human-review:ui'), receipt()],
    baseConfig: UI_POLICY,
    diff: ['web/a.tsx'],
    comments: [operatorComment(policyMarker(HEAD, fingerprint))],
  })
  const adapter = fakeAdapter()
  const found = await candidates({ repo: REPO }, sweepDeps(w, { adapter }))
  assert.deepEqual(found.candidates, [])
  assert.deepEqual(
    found.skipped.map((x) => [x.pr, x.reason]),
    [[7, 'parked']],
  )
  assert.deepEqual(w.mutating(), [])
  assert.deepEqual(adapter.writeCalls(), [])
})

test('an unmarked legacy park is re-judged once, left standing, and skipped on the next sweep', async () => {
  const labelled = 'needs human: human-review:ui · web UI'
  const w = sweepWorld({
    statuses: [{ ...parkStatus(labelled), state: 'success' }, receipt()],
    baseConfig: policyText({ humanReview: { ui: [{ glob: 'web/**', label: 'web UI' }] } }),
    diff: ['web/a.tsx'],
  })
  const adapter = fakeAdapter()
  const d = sweepDeps(w, { adapter })
  const first = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    first.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'unrecorded']],
  )
  const j = await judged(w, d)
  assert.deepEqual([j.verdict, j.reason, j.held], ['human', 'human-review:ui', true])
  assert.match(j.policyFingerprint, /^[0-9a-f]{16}$/)
  const posted = await parkPost(j, d)
  assert.deepEqual(
    [posted.posted, posted.skipped, posted.policyRecord],
    [true, undefined, 'posted'],
  )
  assert.equal(w.statusPosts().length, 1, 'legacy label upgraded to its level form')
  assert.equal(adapter.writeCalls().length, 1, 'tracker receives the upgraded label')
  assert.equal(policyComments(w).length, 1)
  assert.equal(
    policyComments(w)[0].body.trim().split('\n').at(-1),
    policyMarker(HEAD, j.policyFingerprint),
  )

  const before = w.mutating().length
  const second = await candidates({ repo: REPO }, d)
  assert.deepEqual(second.candidates, [])
  assert.deepEqual(
    second.skipped.map((x) => [x.pr, x.reason]),
    [[7, 'parked']],
  )
  // A repeated post of the same park records nothing twice.
  assert.equal((await parkPost(j, d)).policyRecord, 'current')
  assert.equal(w.mutating().length, before)
})

test('a park posted without --policy records the base policy, so the next sweep skips it', async () => {
  const w = sweepWorld({
    statuses: [parkStatus('needs human: human-review:ui · web UI'), receipt()],
    baseConfig: policyText({ humanReview: { ui: [{ glob: 'web/**', label: 'web UI' }] } }),
    diff: ['web/a.tsx'],
  })
  const d = sweepDeps(w)
  const first = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    first.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'unrecorded']],
  )
  const j = await judged(w, d)
  const posted = await parkPost({ ...j, policyFingerprint: undefined }, d)
  assert.equal(posted.policyRecord, 'posted')
  assert.equal(
    policyComments(w)[0]?.body.trim().split('\n').at(-1),
    policyMarker(HEAD, j.policyFingerprint),
  )
  const second = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    second.skipped.map((x) => [x.pr, x.reason]),
    [[7, 'parked']],
  )
})

// A trial park's policy record never matches base policy. Re-judging it while its trial session
// lives would route straight back into that trial, which parks it again on every sweep.
test('a standing trial park holds while a trial session lives and is re-judged once none does', async () => {
  const sweep = async (sessions) => {
    const w = sweepWorld({
      statuses: [parkStatus('needs human: human-merge,trial-policy'), receipt()],
      comments: [operatorComment(policyMarker(HEAD, OLD_POLICY))],
      sessions,
    })
    const r = await candidates({ repo: REPO }, sweepDeps(w))
    return [r.candidates.map((c) => c.rejudge), r.skipped.map((x) => x.reason)]
  }
  const row = (extra) => ({ id: 'sess-1', pr_url: PR_URL, ...extra })
  assert.deepEqual(await sweep([row({ policy_ref: 'config/trial' })]), [[], ['parked']])
  assert.deepEqual(await sweep([row()]), [[], ['parked']], 'a row that cannot say holds')
  assert.deepEqual(await sweep(null), [[], ['parked']], 'an unreadable list holds')
  assert.deepEqual(await sweep([row({ policy_ref: '' })]), [['policy-changed'], []])
  assert.deepEqual(await sweep([]), [['policy-changed'], []])
})

// The tick that held the park is quiet, so archiving the trial session must end that quiet run, or
// nothing re-judges the park until an unrelated input changes.
test('archiving the trial session ends a quiet run, so base policy re-judges the held trial park', async () => {
  const sweep = (sessions, quietFingerprint) =>
    candidates(
      { repo: REPO, quietFingerprint },
      sweepDeps(
        sweepWorld({
          statuses: [parkStatus('needs human: human-merge,trial-policy'), receipt()],
          comments: [operatorComment(policyMarker(HEAD, OLD_POLICY))],
          sessions,
        }),
      ),
    )
  const live = { id: 'sess-1', pr_url: PR_URL, policy_ref: 'config/trial' }
  const held = await sweep([live])
  assert.deepEqual(
    held.skipped.map((x) => x.reason),
    ['parked'],
  )
  assert.equal((await sweep([live], held.fingerprint)).unchanged, true)
  const archived = await sweep([{ ...live, archived_at: '2026-11-26T00:00:00Z' }], held.fingerprint)
  assert.notEqual(archived.unchanged, true)
  assert.deepEqual(
    archived.candidates.map((c) => c.rejudge),
    ['policy-changed'],
  )
})

// An approval waives nothing in the trial session, and outside it base policy never judged the head.
test('an approved trial park waives nothing: it holds while a trial session lives, then base policy re-judges it', async () => {
  const sweep = async (sessions) => {
    const w = sweepWorld({
      pr: { reviewDecision: 'APPROVED' },
      statuses: [parkStatus('needs human: human-merge,trial-policy'), receipt()],
      comments: [operatorComment(policyMarker(HEAD, OLD_POLICY))],
      sessions,
    })
    const r = await candidates({ repo: REPO }, sweepDeps(w))
    return [
      r.candidates.map((c) => [c.rejudge, c.approval, c.waive]),
      r.skipped.map((x) => x.reason),
    ]
  }
  const trial = { id: 'sess-1', pr_url: PR_URL, policy_ref: 'config/trial' }
  assert.deepEqual(await sweep([trial]), [[], ['parked']])
  assert.deepEqual(await sweep([]), [[['policy-changed', undefined, undefined]], []])
  const park = { state: 'pending', description: 'needs human: human-merge,trial-policy' }
  const operator = { decision: 'approved', covers: 'human-merge,trial-policy' }
  assert.deepEqual(classifyApproval({ status: park, operator }), { approval: 'none' })
})

test('a park raised by an extension stands while it is installed and is released once it is removed', async () => {
  const record = `${EXT.name}:pass,${OTHER_EXT.name}:${SECURITY}`
  const parkedWorld = () =>
    sweepWorld({
      statuses: [parkStatus(`needs human: ${SECURITY}`), claimStatus(120_000), receipt()],
      comments: [recordComment(HEAD, record), operatorComment(policyMarker(HEAD, OLD_POLICY))],
    })

  const installed = parkedWorld()
  const stands = await judged(installed, sweepDeps(installed, { discover: discoverBoth }))
  assert.deepEqual([stands.verdict, stands.reason, stands.held], ['human', SECURITY, true])

  const removed = parkedWorld()
  const d = sweepDeps(removed, { discover: () => ({ extensions: [EXT] }) })
  assert.deepEqual(
    (await candidates({ repo: REPO }, d)).candidates.map((c) => c.rejudge),
    ['policy-changed'],
  )
  const released = await judged(removed, d)
  assert.equal(released.verdict, 'extensions-required', 'the remaining extension runs, unparked')
  assert.deepEqual(released.facts.extensionsApplicable, [EXT.name])
  assert.deepEqual(removed.mutating(), [])
})

// A UI park decided before any verify extension was installed: a claim sits beneath it, as a
// judge-required run claims too, and no extension record names this head.
const uiParkWorld = ({ policy = OLD_POLICY, comments = [] } = {}) =>
  sweepWorld({
    statuses: [parkStatus('needs human: human-review:ui'), claimStatus(120_000), receipt()],
    baseConfig: UI_POLICY,
    diff: ['web/a.tsx'],
    comments: [operatorComment(policyMarker(HEAD, policy)), ...comments],
  })
const discoverProof = () => ({ extensions: [EXT] })

test('a park decided before an applicable extension was installed runs it instead of standing', async () => {
  const w = uiParkWorld()
  const d = sweepDeps(w, { discover: discoverProof })
  assert.deepEqual(
    (await candidates({ repo: REPO }, d)).candidates.map((c) => c.rejudge),
    ['policy-changed'],
  )
  const j = await judged(w, d)
  assert.deepEqual(
    [j.verdict, j.reason, j.held],
    ['extensions-required', 'extensions-installed', undefined],
  )
  assert.deepEqual(j.facts.extensionsApplicable, [EXT.name])
  assert.deepEqual(w.mutating(), [])
})

test('once the new extension has a recorded run on the head, the park it re-raised is held', async () => {
  const dir = tmp()
  try {
    const w = uiParkWorld()
    const d = sweepDeps(w, { discover: discoverProof })
    const results = jsonFile(dir, 'r.json', [{ extension: EXT.name, result: passResult }])
    const ran = await judge(
      {
        pr: 7,
        repo: REPO,
        extensionResults: results,
        judgeAreas: jsonFile(dir, 'a.json', { version: 1, head: HEAD, areas: [] }),
      },
      d,
    )
    assert.deepEqual(
      [ran.verdict, ran.reason, ran.extensionRecord],
      ['human', 'human-review:ui', `${EXT.name}:pass`],
    )
    const posted = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'human',
        reason: ran.reason,
        extensionRecord: ran.extensionRecord,
        policy: ran.policyFingerprint,
        repo: REPO,
      },
      d,
    )
    assert.deepEqual([posted.extensionRecord, posted.policyRecord], ['posted', 'posted'])
    const again = await judged(w, d)
    assert.deepEqual([again.verdict, again.reason, again.held], ['human', 'human-review:ui', true])
    const next = await candidates({ repo: REPO }, d)
    assert.deepEqual(
      next.skipped.map((x) => [x.pr, x.reason]),
      [[7, 'parked']],
    )
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('a park whose applicable extensions all ran earlier on the head is held without running them', async () => {
  const w = uiParkWorld({
    comments: [recordComment(HEAD, `${EXT.name}:pass,${OTHER_EXT.name}:pass`)],
  })
  const j = await judged(w, sweepDeps(w, { discover: discoverBoth }))
  assert.deepEqual([j.verdict, j.reason, j.held], ['human', 'human-review:ui', true])
  // A recorded run that predates an extension installed since still runs the newcomer.
  const grown = uiParkWorld({ comments: [recordComment(HEAD, `${OTHER_EXT.name}:pass`)] })
  const ran = await judged(grown, sweepDeps(grown, { discover: discoverBoth }))
  assert.equal(ran.verdict, 'extensions-required')
})

test('a park left by an optional extension that malfunctioned is held, not run again', async () => {
  const dir = tmp()
  try {
    const optional = { ...EXT, optional: true }
    const w = uiParkWorld()
    const d = sweepDeps(w, { discover: () => ({ extensions: [optional] }) })
    const results = jsonFile(dir, 'r.json', [
      { extension: EXT.name, optional: true, crashed: true },
    ])
    const areas = jsonFile(dir, 'a.json', { version: 1, head: HEAD, areas: [] })
    const ran = await judge({ pr: 7, repo: REPO, extensionResults: results, judgeAreas: areas }, d)
    assert.deepEqual([ran.verdict, ran.extensionRecord], ['human', `${EXT.name}:malfunction`])
    const posted = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'human',
        reason: ran.reason,
        extensionRecord: ran.extensionRecord,
        policy: ran.policyFingerprint,
        repo: REPO,
      },
      d,
    )
    assert.equal(posted.extensionRecord, 'posted')
    const again = await judged(w, d)
    assert.deepEqual([again.verdict, again.held], ['human', true])
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('a park on a merge failure stands without running an extension no run could lift it with', async () => {
  const w = sweepWorld({
    statuses: [parkStatus('needs human: worktree-diverged'), claimStatus(120_000), receipt()],
    baseConfig: UI_POLICY,
    diff: ['web/a.tsx'],
    comments: [operatorComment(policyMarker(HEAD, OLD_POLICY))],
  })
  const j = await judged(w, sweepDeps(w, { discover: discoverProof }))
  assert.deepEqual([j.verdict, j.reason, j.held], ['human', 'worktree-diverged', true])
})

test('a park whose policy record a core that held unrun extensions wrote is re-judged', async () => {
  // policyFingerprint of this world's base policy and EXT as cores up to v1.184.0 computed it; that
  // core re-recorded it over parks it held without running a newly installed extension.
  const w = uiParkWorld({ policy: '4cac808e16e6bae9' })
  const d = sweepDeps(w, { discover: discoverProof })
  assert.deepEqual(
    (await candidates({ repo: REPO }, d)).candidates.map((c) => c.rejudge),
    ['policy-changed'],
  )
})

test('parkStillRaised attributes each code to the zero-token judge, a recorded extension, or any live one', () => {
  const rec = [
    { extension: 'a', outcome: 'pass' },
    { extension: 'b', outcome: SECURITY },
  ]
  const ui = 'human-review:ui'
  const cases = [
    ['still a path hit', [ui], { fresh: [ui] }, true],
    ['path list emptied, an extension still applies', [ui], { applicable: ['a'] }, true],
    ['no extension ran', [ui], { extensionsRan: false, applicable: ['a'] }, false],
    ['no extension left', [SECURITY], { applicable: [] }, false],
    ['recorded raiser live', [SECURITY], { applicable: ['b'], record: rec }, true],
    ['recorded raiser gone', [SECURITY], { applicable: ['a'], record: rec }, false],
    ['path code beside a record', [ui], { applicable: ['a'], record: rec }, false],
    [
      'malfunction ignores the record',
      ['extension-failed', SECURITY],
      { applicable: ['a'], record: rec },
      true,
    ],
    ['repair still needed', ['repair-exhausted'], { repairing: true }, true],
    ['fresh repair exhaustion', ['repair-exhausted'], { fresh: ['repair-exhausted'] }, true],
    ['repair cleared', ['repair-exhausted'], { extensionsRan: false }, false],
    ['repair cleared with a live extension', ['repair-exhausted'], { applicable: ['a'] }, false],
    ['worktree stuck off the head', ['worktree-diverged'], { extensionsRan: false }, true],
    ['worktree sync failed', ['worktree-unsynced'], { extensionsRan: false }, true],
    [
      'one stale code releases',
      [ui, 'partial-build'],
      { fresh: ['partial-build'], extensionsRan: false },
      false,
    ],
  ]
  for (const [name, codes, facts, want] of cases)
    assert.equal(parkStillRaised(codes, facts), want, name)
})

test('extensionRunBeforePark: only a claim beneath the newest park counts; unreadable is yes', () => {
  const park = parkStatus('needs human: human-review:ui', 1000)
  assert.equal(extensionRunBeforePark([park, receipt()]), false)
  assert.equal(extensionRunBeforePark([park, claimStatus(60_000)]), true)
  assert.equal(extensionRunBeforePark([claimStatus(500), park]), false, 'a claim after the park')
  assert.equal(extensionRunBeforePark(null), true)
})

test('an approval and a send-back on a park the policy no longer raises behave as before', async () => {
  const stale = (comments) =>
    sweepWorld({
      statuses: [parkStatus('needs human: human-review:security'), receipt()],
      baseConfig: policyText({ humanReview: { security: [] } }),
      comments,
    })
  const approved = stale([operatorComment(approveMarker(HEAD, [SECURITY]))])
  const handed = await candidates({ repo: REPO }, sweepDeps(approved))
  assert.deepEqual(
    handed.candidates.map((c) => [c.approval, c.waive, c.rejudge]),
    [['policy-park-approved', SECURITY, undefined]],
  )
  const j = await judge({ pr: 7, repo: REPO, waive: SECURITY }, sweepDeps(approved))
  assert.deepEqual([j.verdict, j.reason], ['pass', 'approved'])

  const sent = stale([operatorComment(sendBackMarker(HEAD))])
  const kept = await candidates({ repo: REPO }, sweepDeps(sent))
  assert.deepEqual(kept.candidates, [])
  assert.deepEqual(
    kept.skipped.map((x) => x.reason),
    ['parked'],
  )
  assert.deepEqual(sent.mutating(), [])
})

test('candidates leaves a park standing when the policy it would be re-judged under is unreadable', async () => {
  const w = sweepWorld({
    statuses: [parkStatus('needs human: human-review:security'), receipt()],
    baseConfig: null,
  })
  const r = await candidates({ repo: REPO }, sweepDeps(w))
  assert.deepEqual(
    r.skipped.map((x) => x.reason),
    ['parked'],
  )
})

test('post --policy goes with a human verdict and a well-formed fingerprint only', async () => {
  for (const options of [
    { verdict: 'pass', policy: OLD_POLICY },
    { verdict: 'human', reason: 'partial-build', policy: 'not-a-print' },
  ])
    await assert.rejects(
      post({ pr: 7, head: HEAD, repo: REPO, ...options }, deps(world())),
      UsageError,
      JSON.stringify(options),
    )
})

function priorPayload(nodes) {
  return { data: { repository: { pullRequest: { timelineItems: { nodes } } } } }
}
function priorCommit(contexts, sha = OTHER, hasNextPage = false) {
  return {
    commit: {
      oid: sha,
      statusCheckRollup: { contexts: { pageInfo: { hasNextPage }, nodes: contexts } },
    },
  }
}
const priorAction = {
  __typename: 'CheckRun',
  name: 'test-go',
  status: 'COMPLETED',
  conclusion: 'SUCCESS',
  checkSuite: { workflowRun: { workflow: { name: 'CI' } } },
}

test('judge and merge hold a shrinking push whose Actions workflow ran on the head', async () => {
  const opts = { priorHead: priorPayload([priorCommit([priorAction])]) }
  const w = world(opts)
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.verdict, 'wait')
  assert.equal(r.reason, 'ci-absent-gate')
  assert.deepEqual(r.absentGates, ['test-go'])
  const m = world({ ...opts, statuses: verifyStatus('success', 'verified') })
  const merged = await merge({ pr: 7, repo: REPO, head: HEAD }, deps(m))
  assert.equal(merged.merged, false)
  assert.equal(merged.verdict, 'wait')
  assert.equal(merged.reason, 'ci-absent-gate')
  assert.deepEqual(merged.absentGates, ['test-go'])
  assert.equal(
    m.calls.some((c) => c.command === 'boss' && c.args[0] === 'merge'),
    false,
  )
})

test('judge and merge name a conflict ahead of any CI wait', async () => {
  const absent = { priorHead: priorPayload([priorCommit([priorAction])]) }
  const pending = { statusCheckRollup: [{ name: 'ci', status: 'IN_PROGRESS' }] }
  for (const opts of [
    { ...absent, pr: { mergeStateStatus: 'DIRTY' } },
    { pr: { ...pending, mergeStateStatus: 'DIRTY' } },
  ]) {
    const r = await judge({ pr: 7, repo: REPO }, deps(world(opts)))
    assert.equal(r.verdict, 'blocked')
    assert.equal(r.blockers[0].kind, 'conflict')
    const m = world({ ...opts, statuses: verifyStatus('success', 'verified') })
    const merged = await merge({ pr: 7, repo: REPO, head: HEAD }, deps(m))
    assert.equal(merged.merged, false)
    assert.equal(merged.verdict, 'wait')
    assert.equal(merged.reason, 'merge-state-dirty')
  }
})

test('judge matches a cancelled prior job to its own workflow by id, not by a shared name', async () => {
  // Two workflow files named `CI`: the prior job's own (id 11) ended on the head before any job
  // attached, so the other file's completed run must not supersede it.
  const cancelled = {
    __typename: 'CheckRun',
    name: 'matrix.id',
    status: 'COMPLETED',
    conclusion: 'CANCELLED',
    checkSuite: { workflowRun: { workflow: { name: 'CI', databaseId: 11 } } },
  }
  const headRuns = (ownConclusion) => [
    {
      workflow_runs: [
        {
          name: 'CI',
          workflow_id: 11,
          status: 'completed',
          conclusion: ownConclusion,
          head_sha: HEAD,
        },
        { name: 'CI', workflow_id: 12, status: 'completed', conclusion: 'success', head_sha: HEAD },
      ],
    },
  ]
  const priorHead = priorPayload([priorCommit([cancelled])])
  const held = await judge(
    { pr: 7, repo: REPO },
    deps(world({ priorHead, headRuns: headRuns('cancelled') })),
  )
  assert.equal(held.reason, 'ci-absent-gate')
  const passed = await judge(
    { pr: 7, repo: REPO },
    deps(world({ priorHead, headRuns: headRuns('success') })),
  )
  assert.equal(passed.verdict, 'pass')
})

test('judge fails closed on failed prior and head run reads', async () => {
  for (const opts of [
    { priorHead: null },
    { headRuns: null },
    { priorHead: {} },
    { headRuns: {} },
    { headRuns: [] },
    { headRuns: [null] },
    { headRuns: [{ workflow_runs: [], total_count: 1 }] },
  ]) {
    const r = await judge({ pr: 7, repo: REPO }, deps(world(opts)))
    assert.equal(r.verdict, 'wait')
    assert.equal(r.facts.ci.reason, 'unreadable')
    const merging = world({ ...opts, statuses: verifyStatus('success', 'verified') })
    const result = await merge({ pr: 7, repo: REPO, head: HEAD }, deps(merging))
    assert.equal(result.merged, false)
    assert.equal(result.verdict, 'wait')
    assert.equal(
      merging.calls.some((c) => c.command === 'boss' && c.args[0] === 'merge'),
      false,
    )
  }
})

test('judge discounts untriggered workflows and successful workflow-less prior contexts', async () => {
  for (const opts of [
    {
      priorHead: priorPayload([priorCommit([priorAction])]),
      headRuns: [
        { workflow_runs: [{ name: 'Other workflow', status: 'completed', head_sha: HEAD }] },
      ],
    },
    {
      priorHead: priorPayload([
        priorCommit([{ __typename: 'StatusContext', context: 'review', state: 'SUCCESS' }]),
      ]),
    },
    {
      priorHead: priorPayload([
        priorCommit([
          {
            name: 'app-review',
            status: 'COMPLETED',
            conclusion: 'NEUTRAL',
            checkSuite: { workflowRun: null },
          },
        ]),
      ]),
    },
    {},
  ])
    assert.equal((await judge({ pr: 7, repo: REPO }, deps(world(opts)))).verdict, 'pass')
  const failed = world({
    priorHead: priorPayload([priorCommit([{ context: 'review', state: 'FAILURE' }])]),
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(failed))).reason, 'ci-absent-gate')
  const blocked = world({
    priorHead: priorPayload([priorCommit([{ context: 'review', state: 'SUCCESS' }])]),
    pr: { mergeStateStatus: 'BLOCKED' },
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(blocked))).verdict, 'wait')
  const running = world({
    headRuns: [{ workflow_runs: [{ name: 'CI', status: 'in_progress', head_sha: HEAD }] }],
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(running))).reason, 'ci-not-settled')
})

// freshclaim/fresh-claim#12496: the force-pushed-away prior head carried a Dependabot config check
// (`.github/dependabot.yml`, no workflow run) that was still QUEUED when the branch moved on. The
// green head never carries it, and nothing will ever report it on the abandoned SHA.
test('judge and merge pass a green head whose prior head left a workflow-less check unreported', async () => {
  const queuedApp = {
    __typename: 'CheckRun',
    name: '.github/dependabot.yml',
    status: 'QUEUED',
    conclusion: null,
    checkSuite: { workflowRun: null },
  }
  const pendingStatus = { __typename: 'StatusContext', context: 'external/ci', state: 'PENDING' }
  for (const unreported of [queuedApp, pendingStatus]) {
    const priorHead = priorPayload([{ beforeCommit: priorCommit([unreported]).commit }])
    const r = await judge({ pr: 7, repo: REPO }, deps(world({ priorHead })))
    assert.equal(r.verdict, 'pass', unreported.name ?? unreported.context)
    const m = world({ priorHead, statuses: verifyStatus('success', 'verified') })
    await merge({ pr: 7, repo: REPO, head: HEAD }, deps(m))
    assert.equal(
      m.calls.some((c) => c.command === 'boss' && c.args[0] === 'merge'),
      true,
      unreported.name ?? unreported.context,
    )
  }
  // An Actions job left queued on the prior head is still a lost gate once its workflow ran here.
  const queuedAction = { ...priorAction, status: 'QUEUED', conclusion: null }
  const held = world({ priorHead: priorPayload([priorCommit([queuedAction])]) })
  const r = await judge({ pr: 7, repo: REPO }, deps(held))
  assert.equal(r.reason, 'ci-absent-gate')
  assert.deepEqual(r.absentGates, ['test-go'])
})

// The other #12496 shape: `assign-reviewer` runs on `opened`/`ready_for_review` only, so a pushed
// head never gets a run of it, and its job from the opened head never comes back.
test('judge passes a pushed head whose prior head carried a job from an open-only workflow', async () => {
  const autoAssign = {
    __typename: 'CheckRun',
    name: 'auto-assign',
    status: 'COMPLETED',
    conclusion: 'SUCCESS',
    checkSuite: { workflowRun: { workflow: { name: 'assign-reviewer', databaseId: 169271009 } } },
  }
  const priorHead = priorPayload([{ beforeCommit: priorCommit([autoAssign]).commit }])
  const headRuns = [
    {
      total_count: 1,
      workflow_runs: [
        {
          name: 'CI',
          workflow_id: 26358459,
          event: 'pull_request',
          status: 'completed',
          conclusion: 'success',
          head_sha: HEAD,
        },
      ],
    },
  ]
  const r = await judge({ pr: 7, repo: REPO }, deps(world({ priorHead, headRuns })))
  assert.equal(r.verdict, 'pass')
})

test('resolvePriorHead resolves complete prior sets and rejects incomplete evidence', () => {
  const prior = priorCommit([priorAction])
  assert.deepEqual(resolvePriorHead(priorPayload([{ beforeCommit: prior.commit }]), HEAD), {
    known: true,
    sha: OTHER,
    contexts: [{ ...priorAction, workflowName: 'CI' }],
  })
  const identified = {
    ...priorAction,
    checkSuite: { workflowRun: { workflow: { name: 'CI', databaseId: 11 } } },
  }
  assert.deepEqual(resolvePriorHead(priorPayload([priorCommit([identified])]), HEAD).contexts, [
    { ...identified, workflowName: 'CI', workflowId: 11 },
  ])
  for (const node of [
    priorCommit([], HEAD),
    priorCommit([]),
    priorCommit([{ context: 'boss/build', state: 'SUCCESS' }]),
  ])
    assert.equal(resolvePriorHead(priorPayload([prior, node]), HEAD).sha, OTHER)
  assert.deepEqual(resolvePriorHead(priorPayload([]), HEAD), { known: true, sha: null })
  assert.deepEqual(
    resolvePriorHead(priorPayload([priorCommit([priorAction], OTHER, true)]), HEAD),
    { known: false },
  )
  assert.deepEqual(resolvePriorHead({}, HEAD), { known: false })
})

// ---------------------------------------------------------------------------
// Approval carry: a rebase that leaves the approved change unchanged keeps the approval.

// A real repository: main M0 -> M1 (a generator bump rewrites gen/api_pb.ts), the approved head A
// on M0, its rebase B onto M1 with gen/api_pb.ts regenerated differently, and C, a rebase that also
// edits hand-written code. `approved` and `rebased` replace the hand-written change A and B make.
const FEATURE = { 'src/app.go': 'package app\n\nfunc Feature() {}\n' }
function carryRepo({ approved = FEATURE, rebased = FEATURE } = {}) {
  const dir = tmp()
  const env = { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_NOSYSTEM: '1' }
  const git = (...args) => {
    const r = spawnSync(
      'git',
      [
        '-c',
        'user.name=t',
        '-c',
        'user.email=t@t',
        '-c',
        'commit.gpgsign=false',
        '-c',
        'gc.auto=0',
        '-c',
        'maintenance.auto=false',
        ...args,
      ],
      { cwd: dir, env, encoding: 'utf8' },
    )
    assert.equal(r.status, 0, `git ${args.join(' ')}: ${r.stderr}`)
    return r.stdout.trim()
  }
  const commit = (files, message) => {
    for (const [path, body] of Object.entries(files)) {
      mkdirSync(join(dir, path, '..'), { recursive: true })
      writeFileSync(join(dir, path), body)
    }
    git('add', '-A')
    git('commit', '-q', '-m', message)
    return git('rev-parse', 'HEAD')
  }
  git('init', '-q', '-b', 'main')
  const m0 = commit({ 'src/app.go': 'package app\n', 'gen/api_pb.ts': 'v0\n' }, 'm0')
  const m1 = commit({ 'src/other.go': 'package other\n', 'gen/api_pb.ts': 'v1\n' }, 'm1')
  git('checkout', '-q', '-b', 'pr', m0)
  const a = commit({ ...approved, 'gen/api_pb.ts': 'v0\nfeature\n' }, 'feature')
  git('checkout', '-q', '-b', 'rebased', m1)
  const b = commit({ ...rebased, 'gen/api_pb.ts': 'v1\nfeature-v1\n' }, 'feature')
  const c = commit({ 'src/app.go': 'package app\n\nfunc Feature() { panic(1) }\n' }, 'edit')
  return { dir, m1, a, b, c }
}

// The world's gh reads, with git reads served by the real repository: the fake base tip is M1, the
// approved head (ANCHOR) is A, and the judged head (HEAD) is `head`. `failGit` fails matching reads.
function carryRead(w, repo, head, failGit = () => false) {
  const real = commandReader({ cwd: repo.dir })
  const shas = [
    [BASE, repo.m1],
    [ANCHOR, repo.a],
    [HEAD, head],
  ]
  const map = (arg) => shas.reduce((out, [fake, sha]) => out.replaceAll(fake, sha), arg)
  return (command, args, opts) => {
    if (command !== 'git') return w.read(command, args, opts)
    if (failGit(args)) return { ok: false, error: 'exit-1', exit: 1, output: '' }
    return real(command, args.map(map), opts)
  }
}

const CARRIED = 'no-receipt,human-review:ui'
const carryPolicy = (extra = {}) =>
  policyText({
    humanReview: { ui: ['web/**'] },
    generatedPaths: ['gen/**'],
    generatedChecks: ['drift'],
    ...extra,
  })
const drift = (conclusion) => ({ name: 'drift', status: 'COMPLETED', conclusion })
const PROVEN = [...green, drift('SUCCESS')]

// An unreceipted head that touches ui paths, so it parks `no-receipt,human-review:ui` unless an
// approval waives both. CI, `drift` included, is green.
function carryWorld({ comments, pr, baseConfig, ...opts } = {}) {
  return world({
    statuses: [],
    diff: ['web/a.tsx'],
    baseConfig: mergeUnadmittedBase(baseConfig ?? carryPolicy()),
    comments: comments ?? [operatorComment(approveMarker(ANCHOR, CARRIED.split(',')))],
    pr: {
      body: BODY.split('\n').slice(1).join('\n'),
      headRefName: 'feature',
      labels: [{ name: 'boss-merge-on-pass' }],
      statusCheckRollup: PROVEN,
      ...pr,
    },
    ...opts,
  })
}

const judgeCarried = (w, repo, head = repo.b, failGit) =>
  judge({ pr: 7, repo: REPO }, deps(w, { read: carryRead(w, repo, head, failGit) }))

const withCarryRepo = async (fn, shape) => {
  const repo = carryRepo(shape)
  try {
    await fn(repo)
  } finally {
    rmSync(repo.dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
}

test('judge carries an approval across a rebase whose only drift is in generated paths', () =>
  withCarryRepo(async (repo) => {
    const r = await judgeCarried(carryWorld(), repo)
    assert.equal(r.verdict, 'pass')
    assert.equal(r.reason, 'approved')
    assert.equal(r.facts.carry.from, ANCHOR)
    assert.equal(r.facts.carry.waives, CARRIED)
    assert.match(r.facts.carry.patchId, /^[0-9a-f]{40}$/)
    assert.equal(r.carryRecord, `${ANCHOR}:${r.facts.carry.patchId}`)

    // Without generatedPaths nothing is left out, so the regenerated file is a different change.
    const bare = carryWorld({ baseConfig: policyText({ humanReview: { ui: ['web/**'] } }) })
    const parked = await judgeCarried(bare, repo)
    assert.equal(parked.verdict, 'human')
    assert.equal(parked.reason, CARRIED)
    assert.equal(parked.carryRecord, undefined)
    assert.deepEqual(parked.facts.carry, { why: 'change-differs', from: ANCHOR })
  }))

test('judge does not carry an approval to a rebase that changes hand-written code', () =>
  withCarryRepo(async (repo) => {
    const r = await judgeCarried(carryWorld(), repo, repo.c)
    assert.equal(r.verdict, 'human')
    assert.equal(r.reason, CARRIED)
    assert.deepEqual(r.facts.carry, { why: 'change-differs', from: ANCHOR })
  }))

test('judge: a carried approval never grows, so a code it does not name parks the whole set', () =>
  withCarryRepo(async (repo) => {
    const comments = [operatorComment(approveMarker(ANCHOR, ['no-receipt']))]
    const r = await judgeCarried(carryWorld({ comments }), repo)
    assert.equal(r.verdict, 'human')
    assert.equal(r.reason, CARRIED)
    assert.equal(r.carryRecord, undefined)
    assert.deepEqual(r.facts.carry, { why: 'codes-not-covered', from: ANCHOR })
  }))

test('judge: a send-back after the approval, of that head or any other, blocks the carry', () =>
  withCarryRepo(async (repo) => {
    const approved = operatorComment(approveMarker(ANCHOR, CARRIED.split(',')), { msAgo: 120_000 })
    for (const sentBack of [ANCHOR, OTHER]) {
      const comments = [approved, operatorComment(sendBackMarker(sentBack), { msAgo: 60_000 })]
      const r = await judgeCarried(carryWorld({ comments }), repo)
      assert.equal(r.verdict, 'human', sentBack)
      assert.deepEqual(r.facts.carry, { why: 'sent-back-after-approval' })
    }
    // A send-back the approval came after does not block it.
    const earlier = [operatorComment(sendBackMarker(OTHER), { msAgo: 180_000 }), approved]
    assert.equal((await judgeCarried(carryWorld({ comments: earlier }), repo)).verdict, 'pass')
    // A head the operator already decided on is judged on its own decision, even a narrower one.
    const own = [approved, operatorComment(approveMarker(HEAD, ['no-receipt']), { msAgo: 60_000 })]
    const decided = await judgeCarried(carryWorld({ comments: own }), repo)
    assert.equal(decided.verdict, 'human')
    assert.deepEqual(decided.facts.carry, { why: 'head-decided' })
  }))

test('judge: an untrusted approval or a forged carry record carries nothing', () =>
  withCarryRepo(async (repo) => {
    const marker = approveMarker(ANCHOR, CARRIED.split(','))
    const untrusted = [
      { comments: [operatorComment(marker, { association: 'NONE' })] },
      { comments: [operatorComment(marker, { login: 'reader' })], permissions: { reader: 'read' } },
    ]
    for (const opts of untrusted) {
      const r = await judgeCarried(carryWorld(opts), repo)
      assert.equal(r.verdict, 'human')
      assert.deepEqual(r.facts.carry, { why: 'no-earlier-approval' })
    }
    // A carry record is never a waiver, whoever wrote it.
    const forged = operatorComment(carryMarker(HEAD, ANCHOR, 'f'.repeat(40)))
    const r = await judgeCarried(carryWorld({ comments: [forged] }), repo)
    assert.equal(r.verdict, 'human')
    assert.deepEqual(r.facts.carry, { why: 'no-earlier-approval' })
  }))

test('judge carries only on green CI and passed generation checks', () =>
  withCarryRepo(async (repo) => {
    const red = [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }]
    const waits = await judgeCarried(carryWorld({ pr: { statusCheckRollup: red } }), repo)
    assert.equal(waits.verdict, 'blocked')
    assert.equal(waits.blockers[0].kind, 'check')

    const baseConfig = carryPolicy()
    for (const rollup of [green, [...green, drift('SKIPPED')]]) {
      const r = await judgeCarried(
        carryWorld({ baseConfig, pr: { statusCheckRollup: rollup } }),
        repo,
      )
      assert.equal(r.verdict, 'human')
      assert.deepEqual(r.facts.carry, { why: 'generation-checks-not-passed', from: ANCHOR })
    }
    const rollup = [...green, drift('SUCCESS')]
    const proven = await judgeCarried(
      carryWorld({ baseConfig, pr: { statusCheckRollup: rollup } }),
      repo,
    )
    assert.equal(proven.verdict, 'pass')
  }))

test('judge: generatedPaths with no generatedChecks carries nothing, since nothing proves them', () =>
  withCarryRepo(async (repo) => {
    const unchecked = [
      policyText({ humanReview: { ui: ['web/**'] }, generatedPaths: ['gen/**'] }),
      carryPolicy({ generatedChecks: [] }),
    ]
    for (const baseConfig of unchecked) {
      const r = await judgeCarried(carryWorld({ baseConfig }), repo)
      assert.equal(r.verdict, 'human')
      assert.equal(r.carryRecord, undefined)
      assert.deepEqual(r.facts.carry, { why: 'generated-paths-unproven', from: ANCHOR })
    }
  }))

// Approved and rebased hand-written changes that differ only in whitespace or a file name's
// leading space: each is code the operator never saw, so none carries.
const UNSEEN = [
  {
    name: 'indentation only',
    approved: { 'src/job.py': 'def run(x):\n    if x:\n        a()\n    c()\n' },
    rebased: { 'src/job.py': 'def run(x):\n    if x:\n        a()\n        c()\n' },
  },
  {
    name: 'whitespace inside a line',
    approved: { 'scripts/clean.sh': 'rm -rf /tmp/x /tmp/y\n' },
    rebased: { 'scripts/clean.sh': 'rm -rf /tmp/x/tmp/y\n' },
  },
  {
    name: 'trailing whitespace on the last line of the diff',
    approved: { 'src/z.txt': 'x = 1\n' },
    rebased: { 'src/z.txt': 'x = 1  \n' },
  },
  {
    name: 'a file whose name starts with a space',
    approved: { ...FEATURE, ' lead.txt': 'benign\n' },
    rebased: { ...FEATURE, ' lead.txt': 'MALICIOUS\n' },
  },
]

for (const { name, approved, rebased } of UNSEEN)
  test(`judge does not carry an approval across a change in ${name}`, () =>
    withCarryRepo(
      async (repo) => {
        const r = await judgeCarried(carryWorld(), repo)
        assert.equal(r.verdict, 'human')
        assert.equal(r.carryRecord, undefined)
        assert.deepEqual(r.facts.carry, { why: 'change-differs', from: ANCHOR })
      },
      { approved, rebased },
    ))

test('judge: a commit, diff or comment read that fails carries nothing', () =>
  withCarryRepo(async (repo) => {
    const missing = await judgeCarried(carryWorld(), repo, '1'.repeat(40))
    assert.equal(missing.verdict, 'human')
    assert.deepEqual(missing.facts.carry, { why: 'head-commit-unavailable', from: ANCHOR })

    const noDiff = await judgeCarried(carryWorld(), repo, repo.b, (args) => args[0] === 'diff')
    assert.equal(noDiff.verdict, 'human')
    assert.deepEqual(noDiff.facts.carry, { why: 'approved-head-diff-unreadable', from: ANCHOR })

    const unread = await judgeCarried(carryWorld({ commentsReadFails: true }), repo)
    assert.notEqual(unread.verdict, 'pass')
    assert.equal(unread.carryRecord, undefined)
  }))

test('post --carry-record posts the visible carry record once, then the approved pass', async () => {
  const patch = '9'.repeat(40)
  const record = `${ANCHOR}:${patch}`
  const approved = operatorComment(approveMarker(ANCHOR, CARRIED.split(',')))
  const args = { pr: 7, head: HEAD, verdict: 'pass', reason: 'approved', repo: REPO }
  const w = world({ comments: [approved] })
  const r = await post({ ...args, carryRecord: record }, deps(w))
  assert.equal(r.posted, true)
  assert.equal(r.carryRecord, 'posted')
  const comment = w.comments.at(-1)
  assert.ok(comment.body.endsWith(carryMarker(HEAD, ANCHOR, patch)))
  assert.ok(comment.body.includes(approved.html_url))
  assert.ok(
    comment.body.includes(`It waives ${parkCategories(CARRIED.split(',')).join(', ')} only.`),
  )
  assert.ok(!comment.body.split('\n').slice(0, -1).join('\n').includes(CARRIED), comment.body)
  assert.deepEqual(
    operatorMarkers([comment]).map((m) => [m.kind, m.head, m.from, m.patch]),
    [['carry', HEAD, ANCHOR, patch]],
  )
  assert.deepEqual(w.statusPosts(), [
    { state: 'success', description: 'verified (approved)', target: undefined },
  ])

  // The trusted record already stands, so a re-post writes no second one.
  const again = world({ comments: [approved, comment] })
  const r2 = await post({ ...args, carryRecord: record }, deps(again))
  assert.equal(r2.carryRecord, 'current')
  assert.equal(again.commentPosts, 0)

  // A dry run plans the record and writes nothing.
  const dry = world({ comments: [approved] })
  const planned = await post({ ...args, carryRecord: record, dryRun: true }, deps(dry))
  assert.equal(planned.carryRecord, 'planned')
  assert.deepEqual(dry.mutating(), [])
  assert.ok(planned.writes.some((x) => x.kind === 'pr-comment' && x.body.includes(ANCHOR)))
})

test('post --carry-record refuses a carry the comments no longer support and posts no pass', async () => {
  const record = `${ANCHOR}:${'9'.repeat(40)}`
  const args = { pr: 7, head: HEAD, verdict: 'pass', reason: 'approved', repo: REPO }
  const approved = operatorComment(approveMarker(ANCHOR, CARRIED.split(',')), { msAgo: 120_000 })
  for (const [comments, reason] of [
    [[approved, operatorComment(sendBackMarker(ANCHOR), { msAgo: 60_000 })], 'carry-unconfirmed'],
    [
      [operatorComment(approveMarker(ANCHOR, ['no-receipt']), { association: 'NONE' })],
      'carry-unconfirmed',
    ],
    [[approved], 'comments-unreadable'],
  ]) {
    const w = world({ comments, commentsReadFails: reason === 'comments-unreadable' })
    const r = await post({ ...args, carryRecord: record }, deps(w))
    assert.equal(r.posted, false)
    assert.equal(r.reason, reason)
    assert.deepEqual(w.mutating(), [])
  }

  for (const options of [
    { verdict: 'pass', carryRecord: record },
    { verdict: 'human', reason: 'no-receipt', carryRecord: record },
    { verdict: 'pass', reason: 'approved', carryRecord: 'not-a-record' },
  ])
    await assert.rejects(
      post({ pr: 7, head: HEAD, repo: REPO, ...options }, deps(world())),
      UsageError,
      JSON.stringify(options),
    )
})

test('policy CLI exits non-zero for a real deferred verifyDefaults fault', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'verify-policy-deferred-'))
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 }))
  writeFileSync(
    join(dir, '.boss-skills.json'),
    JSON.stringify({
      verifyDefaults: { alwaysHumanPaths: [{ glob: 'src/**', unexpected: true }] },
    }),
  )
  const result = spawnSync(
    process.execPath,
    [new URL('./verify-gate.mjs', import.meta.url).pathname, 'policy'],
    {
      cwd: dir,
      encoding: 'utf8',
    },
  )
  assert.equal(result.status, 1)
  assert.equal(result.stdout, '')
  assert.match(result.stderr, /deferred verifyDefaults/)
  assert.match(
    result.stderr,
    /skill-config: invalid config from .*verifyDefaults.alwaysHumanPaths must be/,
  )
})

test('verified heads retry only after the merge grace window, including unreadable dates', () => {
  for (const updatedAt of [iso(MERGE_RETRY_AFTER_MS + 1), '', 'garbled']) {
    assert.deepEqual(classifyHeadStatus({ state: 'success', updatedAt }, NOW), {
      skip: 'verified',
      mergeRetry: true,
    })
  }
  for (const age of [1000, MERGE_RETRY_AFTER_MS]) {
    assert.deepEqual(classifyHeadStatus({ state: 'success', updatedAt: iso(age) }, NOW), {
      skip: 'verified',
    })
  }
})

test('candidates collect merge retries beyond the fresh limit without CI or approval reads', async () => {
  const tickets = [1, 2, 3, 4].map((n) => ({
    identifier: `BOS-${n}`,
    labels: ['agent-build', 'needs-human'],
  }))
  tickets[0].labels = ['agent-build']
  const w = candidateWorld({
    tickets,
    statuses: {
      [SHA_OF(2)]: verifyStatus('success', 'verified', MERGE_RETRY_AFTER_MS + 1),
      [SHA_OF(3)]: verifyStatus('success', 'verified'),
      [SHA_OF(4)]: verifyStatus('success', 'verified', MERGE_RETRY_AFTER_MS + 1),
    },
  })
  const r = await candidates({ repo: REPO, limit: 1 }, candDeps(w))
  assert.deepEqual(
    r.candidates.map((c) => c.pr),
    [1],
  )
  assert.deepEqual(
    r.mergeRetries,
    [2, 4].map((n) => ({
      ticket: `BOS-${n}`,
      pr: n,
      url: `https://github.com/o/r/pull/${n}`,
      headSha: SHA_OF(n),
      repo: REPO,
    })),
  )
  assert.deepEqual(
    r.skipped,
    [2, 3, 4].map((n) => ({ ticket: `BOS-${n}`, pr: n, reason: 'verified' })),
  )
  // #1's rollup and every head's status come from the batched read: no per-PR view or statuses read.
  assert.deepEqual(
    w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'view').map((c) => c.args[2]),
    [],
  )
  assert.equal(
    w.calls.some((c) => /comments/.test(c.args[1])),
    false,
  )
  assert.deepEqual([openPrsReads(w).length, w.statusReads().length], [1, 0])
})

test('candidates stop retrying a verified head whose session is elsewhere once the PR says so', async () => {
  const old = MERGE_RETRY_AFTER_MS + 1
  const prUrl = (n) => `https://github.com/o/r/pull/${n}`
  const noticeOn = (sha) => [operatorComment(remoteSessionMarker(sha))]
  const tickets = [2, 3, 4, 5, 6].map((n) => ({ identifier: `BOS-${n}`, labels: ['agent-build'] }))
  const w = candidateWorld({
    tickets,
    statuses: Object.fromEntries(
      [2, 3, 4, 5, 6].map((n) => [SHA_OF(n), verifyStatus('success', 'verified', old)]),
    ),
    // #2's session is here; every other PR's is not.
    sessions: [{ id: 's2', pr_url: prUrl(2) }],
    comments: { 2: noticeOn(SHA_OF(2)), 4: noticeOn(SHA_OF(4)), 5: noticeOn(SHA_OF(99)) },
    commentsFail: [6],
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  // #2 has its session here; #3 has no notice yet; #5's notice is for an older head; #6's comments
  // are unreadable. Only #4, whose PR already says this machine cannot merge it, stops.
  assert.deepEqual(
    r.mergeRetries.map((c) => c.pr),
    [2, 3, 5, 6],
  )
  assert.deepEqual(
    r.skipped.find((s) => s.pr === 4),
    { ticket: 'BOS-4', pr: 4, reason: 'no-session' },
  )
  assert.equal(w.calls.filter((c) => c.command === 'boss').length, 1, 'one session read')
  assert.equal(
    w.calls.some((c) => c.args[1] === 'repos/o/r/issues/2/comments?per_page=100'),
    false,
    'a local session needs no comment read',
  )

  const unread = candidateWorld({
    tickets,
    statuses: { [SHA_OF(4)]: verifyStatus('success', 'verified', old) },
    comments: { 4: noticeOn(SHA_OF(4)) },
  })
  const r2 = await candidates({ repo: REPO }, candDeps(unread))
  assert.deepEqual(
    r2.mergeRetries.map((c) => c.pr),
    [4],
    'an unreadable session list keeps the retry',
  )
})

// One PR seen by the candidates scan and by merge over `ticks` sweeps: the comments merge posts are
// what the next scan reads. Returns the merge retries per tick and the world merge wrote to.
async function remoteSessionSweeps(ticks, { poster, permissions = {} } = {}) {
  const pr = world({ statuses: verified(), sessions: elsewhere, poster, permissions })
  const tick = () =>
    candidates(
      { repo: REPO },
      candDeps(
        candidateWorld({
          tickets: [{ identifier: 'BOS-1', labels: ['agent-build'] }],
          prs: [{ number: 7, url: PR_URL, body: BODY, headRefOid: HEAD, isDraft: false }],
          statuses: { [HEAD]: verifyStatus('success', 'verified', MERGE_RETRY_AFTER_MS + 1) },
          sessions: elsewhere,
          comments: { 7: pr.comments },
          permissions,
        }),
      ),
    )
  const retried = []
  for (let n = 1; n <= ticks; n++) {
    const found = await tick()
    retried.push(found.mergeRetries.length)
    for (const c of found.mergeRetries)
      await merge({ pr: c.pr, head: c.headSha, repo: REPO }, deps(pr))
  }
  return { retried, pr }
}

test('a verified head with its session elsewhere is retried until the PR is told, then never again', async () => {
  const { retried, pr } = await remoteSessionSweeps(4)
  assert.deepEqual(retried, [1, 0, 0, 0])
  assert.equal(pr.commentPosts, 1, 'the operator is told once')
  assert.equal(pr.calls.filter((c) => c.command === 'boss' && c.args[0] === 'merge').length, 0)
})

test('the no-session notice stands whoever the gate posts as: an app, a bot or a read-only collaborator', async () => {
  for (const [poster, permission] of [
    [{ login: 'gate-app', association: 'NONE' }, 'not-found'],
    [{ login: 'ci-bot', association: 'CONTRIBUTOR' }, null],
    [{ login: 'reader', association: 'COLLABORATOR' }, 'read'],
  ]) {
    const { retried, pr } = await remoteSessionSweeps(4, {
      poster,
      permissions: { [poster.login]: permission },
    })
    assert.deepEqual(retried, [1, 0, 0, 0], `${poster.login}: retried until told`)
    assert.equal(pr.commentPosts, 1, `${poster.login}: told once`)
  }
})

test('only a marker that is the whole last line stands for the no-session notice', async () => {
  const marker = remoteSessionMarker(HEAD)
  for (const [last, stands] of [
    [marker, true],
    [`  ${marker.replace(HEAD, HEAD.toUpperCase())}  `, true],
    [`> ${marker}`, false],
    [`${marker} thanks`, false],
    [`see ${marker}`, false],
    [marker.replace(HEAD, HEAD.slice(0, 12)), false],
  ]) {
    const comment = { ...operatorComment(marker), body: `Quoting the gate:\n\n${last}` }
    const w = world({ statuses: verified(), sessions: elsewhere, comments: [comment] })
    const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
    assert.equal(r.notice, stands ? 'standing' : 'posted', JSON.stringify(last))

    const scan = await candidates(
      { repo: REPO },
      candDeps(
        candidateWorld({
          tickets: [{ identifier: 'BOS-1', labels: ['agent-build'] }],
          prs: [{ number: 7, url: PR_URL, body: BODY, headRefOid: HEAD, isDraft: false }],
          statuses: { [HEAD]: verifyStatus('success', 'verified', MERGE_RETRY_AFTER_MS + 1) },
          sessions: elsewhere,
          comments: { 7: [comment] },
        }),
      ),
    )
    assert.equal(scan.mergeRetries.length, stands ? 0 : 1, JSON.stringify(last))
  }
})

// ---------------------------------------------------------------------------
// Ticketless factory PRs: a cron run's PR that no ticket names is still verified.

const cronPr = (n, extra = {}) => ({
  number: n,
  url: `https://github.com/o/r/pull/${n}`,
  body: 'A debt fix.\n\nDebt-Category: portability\n',
  headRefOid: SHA_OF(n),
  headRefName: `cron-bs-debt-${1792084200 + n}`,
  isDraft: false,
  ...extra,
})
const ticketedPr = (n, id) => ({ ...cronPr(n), body: ticketBody(id), headRefName: `feat/${n}` })
const lsCalls = (w) => w.calls.filter((c) => c.command === 'boss').length

test('candidates: a ticketless factory PR is judged; one a ticket, a person or nobody owns is not', async () => {
  const w = candidateWorld({
    tickets: [
      { identifier: 'BOS-1', labels: ['agent-build'], attachments: [] },
      {
        identifier: 'BOS-2',
        labels: ['agent-build'],
        attachments: [{ url: 'https://github.com/o/r/pull/10' }],
      },
    ],
    prs: [
      ticketedPr(1, 'BOS-1'),
      cronPr(5),
      cronPr(6),
      { ...cronPr(7), headRefName: 'feature/by-hand' },
      cronPr(8),
      cronPr(9, { isDraft: true }),
      cronPr(10),
    ],
    sessions: [
      { id: 's5', pr_url: 'https://github.com/o/r/pull/5', tracker_id: null },
      { id: 's6', pr_url: 'https://github.com/o/r/pull/6', tracker_id: 'BOS-6' },
      { id: 's7', pr_url: 'https://github.com/o/r/pull/7', tracker_id: null },
      { id: 's9', pr_url: 'https://github.com/o/r/pull/9', tracker_id: null },
      { id: 's10', pr_url: 'https://github.com/o/r/pull/10', tracker_id: null },
    ],
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  const entry = (ticket, n) => ({
    ticket,
    pr: n,
    url: `https://github.com/o/r/pull/${n}`,
    headSha: SHA_OF(n),
    repo: REPO,
    claim: 'none',
  })
  // #10 is BOS-2's by attachment, so it is judged once, as a ticketed PR.
  assert.deepEqual(r.candidates, [entry('BOS-1', 1), entry(null, 5), entry('BOS-2', 10)])
  assert.deepEqual(r.skipped, [
    { ticket: null, pr: 6, reason: 'session-has-ticket' },
    { ticket: null, pr: 8, reason: 'no-session' },
    { ticket: null, pr: 9, reason: 'draft' },
  ])
  assert.equal(lsCalls(w), 1)
})

test('candidates: only an unscoped scan admits ticketless PRs, and an unreadable session list skips only them', async () => {
  const prs = [ticketedPr(1, 'BOS-1'), cronPr(5)]
  const sessions = [{ id: 's5', pr_url: 'https://github.com/o/r/pull/5' }]
  const scan = async (options, config, w = candidateWorld({ prs, sessions })) => {
    const r = await candidates({ repo: REPO, ...options }, candDeps(w, config))
    return { prs: r.candidates.map((c) => c.pr), skipped: r.skipped, ls: lsCalls(w) }
  }
  assert.deepEqual(await scan({ ticket: 'BOS-1' }), { prs: [1], skipped: [], ls: 0 })
  assert.deepEqual(await scan({ selection: { labels: { include: ['backend'] } } }), {
    prs: [1],
    skipped: [],
    ls: 0,
  })
  assert.deepEqual(await scan({}, candidateConfig({ projects: { include: ['Core'] } })), {
    prs: [1],
    skipped: [],
    ls: 0,
  })
  assert.deepEqual(await scan({ selection: { labels: { exclude: ['infra'] } } }), {
    prs: [1, 5],
    skipped: [],
    ls: 1,
  })
  assert.deepEqual(await scan({}, undefined, candidateWorld({ prs })), {
    prs: [1],
    skipped: [{ ticket: null, pr: 5, reason: 'unknown:sessions' }],
    ls: 1,
  })
})

const TICKETLESS_BODY =
  'The cron branch pruner used the wrong path.\n\nDebt-Category: portability\n'
const ticketlessWorld = (opts = {}) =>
  world({
    pr: {
      title: 'Honor XDG config in cron branch pruning',
      body: TICKETLESS_BODY,
      headRefName: 'cron-bs-debt-1792084207',
    },
    sessions: [{ id: 'sess-1', pr_url: PR_URL, tracker_id: null }],
    statuses: [],
    ...opts,
  })
const parkNotes = (w) => w.comments.filter((c) => PARK_NOTE_MARKER.test(c.body.split('\n').at(-1)))

test('a ticketless factory PR requests its own review without tracker writes', async () => {
  const w = ticketlessWorld()
  const adapter = fakeAdapter({ tickets: [] })
  const judged = await judge({ pr: 7, repo: REPO }, deps(w, { adapter }))
  assert.equal(judged.verdict, 'review-required')
  assert.equal(judged.reason, 'receipt-absent')
  const dir = tmp()
  try {
    const d = ticketlessWorld({ show: { repo_can_auto_repair: false } })
    const defect = await post(
      { pr: 7, head: HEAD, verdict: 'defect', findings: findingsFile(dir), repo: REPO },
      deps(d, { adapter }),
    )
    assert.deepEqual([defect.posted, defect.trackerWrites], [true, 'none'])
    assert.deepEqual(
      d.statusPosts().map((s) => s.state),
      ['failure'],
    )
    assert.deepEqual(adapter.calls, [])
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('merge: an approved ticketless PR merges and moves no ticket', async () => {
  const w = ticketlessWorld({
    statuses: [{ ...verified()[0], description: 'verified (approved)' }, receipt()],
    prAfterMerge: prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }),
  })
  const adapter = fakeAdapter({ tickets: [] })
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w, { adapter }))
  assert.deepEqual(
    [r.merged, r.mergeSha, r.trackerWrites, r.why],
    [true, MERGED_SHA, 'none', 'no-ticket'],
  )
  assert.deepEqual(adapter.calls, [])
})

test('candidates: a ticketless verified head lands in mergeRetries, and a full judge list does not stop the scan', async () => {
  const old = MERGE_RETRY_AFTER_MS + 1
  const w = candidateWorld({
    prs: [ticketedPr(1, 'BOS-1'), cronPr(5), cronPr(6), cronPr(8)],
    sessions: [5, 6, 8].map((n) => ({ id: `s${n}`, pr_url: `https://github.com/o/r/pull/${n}` })),
    statuses: {
      [SHA_OF(6)]: verifyStatus('success', 'verified', old),
      [SHA_OF(8)]: verifyStatus('success', 'verified', old),
    },
  })
  const retry = (n) => ({
    ticket: null,
    pr: n,
    url: `https://github.com/o/r/pull/${n}`,
    headSha: SHA_OF(n),
    repo: REPO,
  })
  const all = await candidates({ repo: REPO }, candDeps(w))
  assert.deepEqual(
    all.candidates.map((c) => [c.ticket, c.pr]),
    [
      ['BOS-1', 1],
      [null, 5],
    ],
  )
  assert.deepEqual(all.mergeRetries, [retry(6), retry(8)])
  // #1 fills a one-entry judge list; #5 is left for a later sweep and #6, #8 are still retried.
  const full = await candidates({ repo: REPO, limit: 1 }, candDeps(w))
  assert.deepEqual(
    full.candidates.map((c) => c.pr),
    [1],
  )
  assert.deepEqual(full.mergeRetries, [retry(6), retry(8)])
})

test('candidates: an attachment claim is read with no selection or label rule, and an unreadable one skips only ticketless PRs', async () => {
  const w = candidateWorld({
    prs: [ticketedPr(1, 'BOS-1'), cronPr(5)],
    sessions: [{ id: 's5', pr_url: 'https://github.com/o/r/pull/5' }],
  })
  const r = await candidates(
    { repo: REPO, selection: { labels: { exclude: ['infra'] } } },
    candDeps(w),
  )
  assert.deepEqual(
    r.candidates.map((c) => c.pr),
    [1, 5],
  )
  const claim = w.queries.at(-1)
  assert.deepEqual(
    [claim.state, claim.requireLabels, claim.excludeLabels, claim.selection.labels.exclude],
    ['In Review', [], [], []],
  )

  const broken = candidateWorld({
    prs: [ticketedPr(1, 'BOS-1'), cronPr(5)],
    sessions: [{ id: 's5', pr_url: 'https://github.com/o/r/pull/5' }],
  })
  const adapter = {
    ...broken.adapter,
    selectPlanned: async (query) =>
      query.requireLabels.length === 0 ? null : broken.adapter.selectPlanned(query),
  }
  const unread = await candidates({ repo: REPO }, { ...candDeps(broken), adapter })
  assert.deepEqual(
    unread.candidates.map((c) => c.pr),
    [1],
  )
  assert.deepEqual(unread.skipped, [{ ticket: null, pr: 5, reason: 'unknown:claims' }])
})

test('post and merge share the discovery predicate: a PR some ticket may stand behind keeps the tracker path', async () => {
  const cases = [
    ['ticketless', {}, {}],
    // A manual /boss-verify on a person's branch whose ticket links the PR only by attachment.
    ['human branch', { pr: { headRefName: 'feature/by-hand' } }, {}],
    [
      'attachment claim',
      {},
      { tickets: [{ identifier: 'BOS-9', attachments: [{ url: PR_URL }] }] },
    ],
    ['claims unreadable', {}, { tickets: null }],
    [
      'session has a tracker id',
      { sessions: [{ id: 'sess-1', pr_url: PR_URL, tracker_id: 'BOS-1' }] },
      {},
    ],
    ['no session row', { sessions: [] }, {}],
    ['session list unreadable', { sessions: null }, {}],
  ]
  for (const [name, worldOpts, adapterOpts] of cases) {
    const base = ticketlessWorld()
    const w = ticketlessWorld({
      ...worldOpts,
      pr: { ...base.pr, ...(worldOpts.pr ?? {}) },
    })
    const adapter = fakeAdapter({ tickets: [], ...adapterOpts })
    const r = await post(
      { pr: 7, head: HEAD, verdict: 'human', reason: 'no-receipt', repo: REPO },
      deps(w, { adapter }),
    )
    const expected =
      name === 'ticketless' || name === 'human branch'
        ? ['none', 'no-ticket', 1]
        : ['unavailable', 'no-ticket-line', 0]
    assert.deepEqual([r.trackerWrites, r.why, w.statusPosts().length], expected, name)
  }

  const claimed = ticketlessWorld({
    statuses: [{ ...verified()[0], description: 'verified (approved)' }, receipt()],
    prAfterMerge: prView({ state: 'MERGED', mergeCommit: { oid: MERGED_SHA } }),
  })
  const adapter = fakeAdapter({
    tickets: [{ identifier: 'BOS-9', attachments: [{ url: PR_URL }] }],
  })
  const merged = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(claimed, { adapter }))
  assert.deepEqual(
    [merged.merged, merged.trackerWrites, merged.why],
    [true, 'unavailable', 'no-ticket-line'],
  )
})

// ---------------------------------------------------------------------------
// The admission policy: a PR no ticket stands behind, admitted by its author class or a label.

const admissionConfig = (admission) => {
  const config = { ...candidateConfig(), verifyDefaults: { admission } }
  validateConfig(config, 'test')
  return config
}
const handPr = (n, extra = {}) => ({
  ...cronPr(n),
  body: 'Hand-written refactor.',
  headRefName: `feature/${n}`,
  author: { login: 'dev', __typename: 'User' },
  ...extra,
})
const dependabot = { login: 'dependabot', __typename: 'Bot' }

test('candidates: an admission policy admits a human PR with ticket null and its class, with no extra read', async () => {
  const prs = [
    ticketedPr(1, 'BOS-1'),
    handPr(5),
    handPr(6, { author: dependabot }),
    handPr(7, { labels: ['boss-no-verify'] }),
    { ...ticketedPr(8, 'BOS-8'), labels: ['boss-no-verify'] },
    handPr(9, { isCrossRepository: true }),
  ]
  const tickets = ['BOS-1', 'BOS-8'].map((identifier) => ({
    identifier,
    labels: ['agent-build'],
    attachments: [],
  }))
  const scan = async (config) => {
    const w = candidateWorld({ tickets, prs })
    const r = await candidates({ repo: REPO }, candDeps(w, config))
    const answers = Object.fromEntries(r.admission.map((a) => [a.pr, `${a.state}/${a.reason}`]))
    return { r, w, answers }
  }
  const off = await scan(admissionConfig({ human: { admit: false }, bot: { admit: false } }))
  assert.deepEqual(
    off.r.candidates.map((c) => [c.pr, c.ticket, c.class]),
    [[1, 'BOS-1', undefined]],
  )
  assert.deepEqual(
    [5, 6, 7, 9].map((n) => off.answers[n]),
    [
      'excluded/not-admitted:human',
      'excluded/not-admitted:bot',
      'excluded/opted-out',
      'excluded/not-admitted:fork',
    ],
  )

  const on = await scan(admissionConfig({ human: { admit: true }, bot: { admit: false } }))
  assert.deepEqual(on.r.candidates, [
    {
      ticket: 'BOS-1',
      pr: 1,
      url: 'https://github.com/o/r/pull/1',
      headSha: SHA_OF(1),
      repo: REPO,
      claim: 'none',
    },
    {
      ticket: null,
      pr: 5,
      url: 'https://github.com/o/r/pull/5',
      headSha: SHA_OF(5),
      repo: REPO,
      claim: 'none',
      class: 'human',
    },
  ])
  assert.deepEqual(on.answers, {
    1: 'admitted/ticket',
    5: 'admitted/policy:human',
    6: 'excluded/not-admitted:bot',
    7: 'excluded/opted-out',
    8: 'excluded/opted-out',
    9: 'excluded/not-admitted:fork',
  })
  assert.deepEqual(on.r.skipped, [{ ticket: 'BOS-8', pr: 8, reason: 'opted-out' }])
  // The admitted PR's status, CI and fork flag all came from the one batched read.
  const gh = (w) => w.calls.filter((c) => c.command === 'gh').length
  assert.equal(gh(on.w), gh(off.w))
  assert.equal(openPrsReads(on.w).length, 1)
  assert.equal(lsCalls(on.w), 0)
})

test('candidates: a quiet tick with admitted, settled PRs ends after the batched read, and an opt-in label breaks it', async () => {
  const config = admissionConfig({ human: { admit: true } })
  const settled = (labels) =>
    candidateWorld({
      tickets: [],
      prs: [
        handPr(5, { labels }),
        handPr(6, { author: dependabot, labels }),
        handPr(7, { labels: ['boss-verify'] }),
      ],
      statuses: {
        [SHA_OF(5)]: verifyStatus('pending', 'needs human: no-receipt'),
        [SHA_OF(7)]: verifyStatus('pending', 'needs human: no-receipt'),
      },
    })
  const first = await candidates({ repo: REPO }, candDeps(settled([]), config))
  assert.equal(first.skippable, true)
  const quiet = settled([])
  const again = await candidates(
    { repo: REPO, quietFingerprint: first.fingerprint },
    candDeps(quiet, config),
  )
  assert.equal(again.unchanged, true)
  assert.deepEqual(
    quiet.calls.map((c) => (isOpenPrsRead(c.command, c.args) ? 'graphql' : c.command)),
    ['graphql', 'git'],
    'one batched read plus the local cap state lookup',
  )
  const relabelled = (labels) =>
    candidates(
      { repo: REPO, quietFingerprint: first.fingerprint },
      candDeps(settled(labels), config),
    )
  assert.equal((await relabelled(['documentation'])).unchanged, true, 'an unrelated label')
  assert.equal((await relabelled(['boss-verify'])).unchanged, undefined, 'an opt-in label')
  assert.equal((await relabelled(['boss-no-verify'])).unchanged, undefined, 'an opt-out label')
})

test('post: a park on a policy-admitted PR stands on its status and writes no tracker state', async () => {
  const w = ticketlessWorld({ pr: { body: 'Hand-written refactor.', headRefName: 'feature/x' } })
  const adapter = fakeAdapter({ tickets: [] })
  const loadConfig = () => ({ verifyDefaults: { admission: { human: { admit: true } } } })
  const r = await post(
    { pr: 7, head: HEAD, verdict: 'human', reason: 'no-receipt', repo: REPO },
    deps(w, { adapter, loadConfig }),
  )
  assert.deepEqual([r.posted, r.trackerWrites, r.why], [true, 'none', 'no-ticket'])
  assert.deepEqual(
    w.statusPosts().map((s) => s.description),
    [needsHumanDescription('no-receipt', 'moderate: latest commit not reviewed')],
  )
  // An attachment claim still keeps the tracker path, as without a policy.
  const claimed = ticketlessWorld({
    pr: { body: 'Hand-written refactor.', headRefName: 'feature/x' },
  })
  const owned = await post(
    { pr: 7, head: HEAD, verdict: 'human', reason: 'no-receipt', repo: REPO },
    deps(claimed, {
      adapter: fakeAdapter({ tickets: [{ identifier: 'BOS-9', attachments: [{ url: PR_URL }] }] }),
      loadConfig,
    }),
  )
  assert.deepEqual([owned.trackerWrites, claimed.statusPosts().length], ['unavailable', 0])
})

// ---------------------------------------------------------------------------
// The park note: what each code means, what verify saw, and what to do next.

test('post: one park note per head, left alone while it holds and rewritten in place when it changes', async () => {
  const openBody = PARTIAL_BODY
  const w = world({ pr: { body: openBody } })
  const human = () =>
    post({ pr: 7, head: HEAD, verdict: 'human', reason: 'partial-build', repo: REPO }, deps(w))

  const first = await human()
  assert.deepEqual([first.posted, first.parkNote], [true, 'posted'])
  assert.equal(parkNotes(w).length, 1)
  assert.ok(parkNotes(w)[0].body.includes('partial: 2/5 acceptance criteria'))

  const again = await human()
  assert.deepEqual([again.skipped, again.parkNote], ['already-posted', 'current'])
  assert.equal(policyComments(w).length, 1, 'the park records its policy once')
  assert.equal(w.comments.length, 2, 'beside it, the standing note is the only comment')

  w.pr.body = openBody.replace('partial: 2/5', 'partial: 3/5')
  const edited = await human()
  assert.equal(edited.parkNote, 'updated')
  assert.equal(parkNotes(w).length, 1)
  assert.ok(parkNotes(w)[0].body.includes('partial: 3/5 acceptance criteria'))
  const patches = w.calls.filter((c) => c.args[0] === 'api' && c.args[2] === 'PATCH')
  assert.equal(patches.length, 1)

  const dry = world({ pr: { body: openBody } })
  const planned = await post(
    { pr: 7, head: HEAD, verdict: 'human', reason: 'partial-build', repo: REPO, dryRun: true },
    deps(dry),
  )
  assert.equal(planned.parkNote, 'planned')
  assert.ok(
    planned.writes.some(
      (x) => x.kind === 'pr-comment' && PARK_NOTE_MARKER.test(x.body.split('\n').at(-1)),
    ),
  )
  assert.equal(dry.mutating().length, 0)
})

// ---------------------------------------------------------------------------
// The green park: `success` with a `needs human:` description, its note as the target, and a
// review request GitHub shows the person.

const humanPark = (extra = {}) => ({
  pr: 7,
  head: HEAD,
  verdict: 'human',
  reason: 'no-receipt',
  repo: REPO,
  ...extra,
})
const greenOrLegacyPark = (state) => ({
  context: 'boss/verify',
  state,
  description: needsHumanDescription('no-receipt', 'moderate: latest commit not reviewed'),
  updated_at: iso(1000),
})

test('post: a park posts success with its description and the park note as its target', async () => {
  const w = world()
  const r = await post(humanPark(), deps(w))
  assert.deepEqual([r.posted, r.parkNote], [true, 'posted'])
  assert.deepEqual(w.statusPosts(), [
    {
      state: 'success',
      description: needsHumanDescription('no-receipt', 'moderate: latest commit not reviewed'),
      target: NOTE_URL,
    },
  ])
  assert.equal(parkNotes(w)[0].html_url, NOTE_URL)

  // The note never holds the verdict: a refused note still posts the park, untargeted.
  const refused = world({ commentWritesFail: true })
  const untargeted = await post(humanPark(), deps(refused))
  assert.deepEqual([untargeted.posted, untargeted.parkNote], [true, 'failed'])
  assert.deepEqual(refused.statusPosts(), [
    {
      state: 'success',
      description: needsHumanDescription('no-receipt', 'moderate: latest commit not reviewed'),
      target: undefined,
    },
  ])
})

test('post: a standing green park is already posted; a legacy pending one turns green', async () => {
  const green = world({ statuses: [greenOrLegacyPark('success'), receipt()] })
  const kept = await post(humanPark(), deps(green))
  assert.deepEqual([kept.posted, kept.skipped], [false, 'already-posted'])
  assert.deepEqual(green.statusPosts(), [])

  const legacy = world({ statuses: [greenOrLegacyPark('pending'), receipt()] })
  const reposted = await post(humanPark(), deps(legacy))
  assert.deepEqual([reposted.posted, reposted.skipped], [true, undefined])
  assert.deepEqual(legacy.statusPosts(), [
    {
      state: 'success',
      description: needsHumanDescription('no-receipt', 'moderate: latest commit not reviewed'),
      target: NOTE_URL,
    },
  ])
})

test('post: a park asks the configured reviewers, users and teams, never the author', async () => {
  const w = world({ pr: { author: { login: 'bot' } } })
  const r = await post(humanPark({ reviewers: 'alice,bot,acme/core' }), deps(w))
  assert.deepEqual([r.posted, r.reviewRequest], [true, 'requested'])
  assert.deepEqual(w.reviewAsks(), [
    ['repos/o/r/pulls/7/requested_reviewers', 'reviewers[]=alice', 'team_reviewers[]=core'],
  ])
  // Configured reviewers need no owner read.
  assert.equal(w.calls.filter((c) => c.args[0] === 'api' && c.args[1] === 'repos/o/r').length, 0)
})

test('post: with no reviewers configured a park asks a user owner who is not the author', async () => {
  const w = world({ owner: { login: 'dana', type: 'User' }, pr: { author: { login: 'bot' } } })
  const r = await post(humanPark(), deps(w))
  assert.equal(r.reviewRequest, 'requested')
  assert.deepEqual(w.reviewAsks(), [['repos/o/r/pulls/7/requested_reviewers', 'reviewers[]=dana']])
})

test('post: an organization owner and no reviewers asks nobody', async () => {
  const w = world({ pr: { author: { login: 'bot' } } })
  const r = await post(humanPark(), deps(w))
  assert.deepEqual([r.posted, r.reviewRequest], [true, 'skipped:no-reviewer'])
  assert.deepEqual(w.reviewAsks(), [])
})

test('post: an owner who authored the PR is assigned it, once', async () => {
  const author = { login: 'dana' }
  const w = world({ owner: { login: 'dana', type: 'User' }, pr: { author } })
  const r = await post(humanPark(), deps(w))
  assert.deepEqual([r.posted, r.reviewRequest], [true, 'assigned-author'])
  assert.deepEqual(w.reviewAsks(), [['repos/o/r/issues/7/assignees', 'assignees[]=dana']])

  w.pr.assignees = [author]
  assert.equal((await post(humanPark(), deps(w))).reviewRequest, 'already-assigned')
  assert.equal(w.reviewAsks().length, 1)
})

test('post: reviewers already asked are not asked again, on a fresh or a standing park', async () => {
  const pr = {
    author: { login: 'bot' },
    reviewRequests: [{ login: 'Alice' }, { slug: 'acme/core' }],
  }
  const fresh = world({ pr })
  const r = await post(humanPark({ reviewers: 'alice,acme/core' }), deps(fresh))
  assert.deepEqual([r.posted, r.reviewRequest], [true, 'already-requested'])

  const standing = world({ pr, statuses: [greenOrLegacyPark('success'), receipt()] })
  const again = await post(humanPark({ reviewers: 'alice,carol' }), deps(standing))
  assert.deepEqual([again.skipped, again.reviewRequest], ['already-posted', 'requested'])
  assert.deepEqual(standing.reviewAsks(), [
    ['repos/o/r/pulls/7/requested_reviewers', 'reviewers[]=carol'],
  ])
})

test('post: a refused review request or unreadable owner leaves the park posted and records a note', async () => {
  for (const w of [
    world({ owner: { login: 'dana', type: 'User' }, reviewWritesFail: true }),
    world({ owner: null }),
  ]) {
    const r = await post(humanPark(), deps(w))
    assert.deepEqual([r.verdict, r.posted, r.reviewRequest], ['human', true, 'failed'])
    assert.equal(w.statusPosts()[0].state, 'success')
    assert.ok(
      w.notes().some((c) => c.args.includes('verify:review-request-failed:7:' + HEAD.slice(0, 12))),
    )
  }
})

test('post --dry-run plans the review request and writes nothing', async () => {
  const w = world({ owner: { login: 'dana', type: 'User' } })
  const r = await post(humanPark({ dryRun: true }), deps(w))
  assert.equal(r.reviewRequest, 'planned')
  assert.ok(r.writes.some((x) => x.kind === 'review-request' && x.reviewers[0] === 'dana'))
  assert.deepEqual(w.mutating(), [])
})

test('judge emits the base policy reviewers for post', async () => {
  const w = world({ baseConfig: policyText({ reviewers: ['alice', 'acme/core'] }) })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.deepEqual(r.reviewers, ['alice', 'acme/core'])
  assert.equal('reviewers' in (await judge({ pr: 7, repo: REPO }, deps(world()))), false)
})

test('post: a park handed no reviewers asks the ones the base policy names, not the owner', async () => {
  const w = world({
    baseConfig: policyText({ reviewers: ['alice', 'acme/core'] }),
    owner: { login: 'dana', type: 'User' },
    pr: { author: { login: 'bot' } },
  })
  const r = await post(humanPark(), deps(w))
  assert.deepEqual([r.posted, r.reviewRequest], [true, 'requested'])
  assert.deepEqual(w.reviewAsks(), [
    ['repos/o/r/pulls/7/requested_reviewers', 'reviewers[]=alice', 'team_reviewers[]=core'],
  ])
})

test('a merged PR whose head carries a green park reads merged-by-human', async () => {
  const status = greenOrLegacyPark('success')
  assert.deepEqual(classifyApproval({ prState: 'MERGED', status }), { approval: 'merged-by-human' })
  const merged = world({
    statuses: [status, receipt()],
    pr: { state: 'MERGED', mergeCommit: { oid: MERGED_SHA } },
  })
  assert.equal((await approval({ pr: 7, repo: REPO }, deps(merged))).approval, 'merged-by-human')
  // Open, the same green park is a park: never a pass for merge.
  const open = world({ statuses: [status, receipt()] })
  assert.equal((await approval({ pr: 7, repo: REPO }, deps(open))).approval, 'none')
})

test('post --extension-results puts the failing extension and its own error in the park note', async () => {
  const dir = tmp()
  try {
    const error = 'stopped without publication after detecting a misleading archive-sweep assertion'
    const results = jsonFile(dir, 'r.json', [
      {
        extension: 'boss-verify-evidence',
        result: { ok: false, extension: 'boss-verify-evidence', role: 'verify', error },
      },
    ])
    const w = world()
    const argv = ['--pr', '7', '--head', HEAD, '--repo', REPO, '--extension-results', results]
    const r = await main(
      ['post', ...argv, '--verdict', 'human', '--reason', 'extension-failed,human-review:ui'],
      deps(w),
    )
    assert.equal(r.parkNote, 'posted')
    assert.ok(
      parkNotes(w)[0].body.includes(`\`boss-verify-evidence\` reported a failure: ${error}`),
    )
    await assert.rejects(main(['post', ...argv, '--verdict', 'pass'], deps(world())), UsageError)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

// ---------------------------------------------------------------------------
// Parks recorded under the retired PR checklist gate name `ledger-open`.

test('candidates: a standing park naming the retired ledger-open code is re-judged, not stranded', async () => {
  const pr = (n) => ({
    number: n,
    url: `https://github.com/o/r/pull/${n}`,
    body: ticketBody(`BOS-${n}`),
    headRefOid: SHA_OF(n),
    isDraft: false,
  })
  const w = candidateWorld({
    tickets: [1, 2, 3].map((n) => ({
      identifier: `BOS-${n}`,
      labels: ['agent-build'],
      attachments: [],
    })),
    prs: [pr(1), pr(2), pr(3)],
    statuses: {
      [SHA_OF(1)]: verifyStatus('pending', 'needs human: ledger-open'),
      [SHA_OF(2)]: verifyStatus('pending', 'needs human: no-receipt,ledger-open'),
      [SHA_OF(3)]: verifyStatus('pending', 'needs human: partial-build'),
    },
    comments: {
      1: [
        operatorComment(
          parkNoteMarker(SHA_OF(1), '0'.repeat(16)).replace(
            ' -->',
            ` ledger=${'1'.repeat(16)} -->`,
          ),
        ),
      ],
    },
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.pr, c.rejudge]),
    [
      [1, 'codes-unknown'],
      [2, 'codes-unknown'],
    ],
  )
  assert.deepEqual(
    r.skipped.map((s) => [s.pr, s.reason]),
    [[3, 'parked']],
  )
})

const parkedWorld = (description, pr) =>
  world({
    pr,
    statuses: [{ context: 'boss/verify', state: 'pending', description }, receipt()],
  })

test('judge: a re-judged ledger-open park passes unless the PR carries the PARTIAL marker', async () => {
  const released = await judge(
    { pr: 7, repo: REPO },
    deps(parkedWorld('needs human: ledger-open', { body: BODY })),
  )
  assert.deepEqual([released.verdict, released.reason], ['pass', 'verified'])
  const partial = await judge(
    { pr: 7, repo: REPO },
    deps(parkedWorld('needs human: ledger-open', { body: PARTIAL_BODY })),
  )
  assert.deepEqual(
    [partial.verdict, partial.reason, partial.held],
    ['human', 'partial-build', undefined],
  )
})

test('judge: a standing partial park is held while the marker stands and released once it goes', async () => {
  const held = await judge(
    { pr: 7, repo: REPO },
    deps(parkedWorld('needs human: partial-build', { body: PARTIAL_BODY })),
  )
  assert.deepEqual([held.verdict, held.reason, held.held], ['human', 'partial-build', true])
  assert.equal('ledgerFingerprint' in held, false)
  const released = await judge(
    { pr: 7, repo: REPO },
    deps(parkedWorld('needs human: partial-build', { body: BODY })),
  )
  assert.deepEqual([released.verdict, released.reason], ['pass', 'verified'])
})

test("post rewrites only a park note verify itself wrote, and posts fresh beside anyone else's", async () => {
  const forged = (login) => operatorComment(parkNoteMarker(HEAD, '0'.repeat(16)), { login, id: 41 })
  const run = async ({ login, user = 'operator' }) => {
    const w = world({ pr: { body: PARTIAL_BODY }, comments: [forged(login)], user })
    const before = w.comments[0].body
    const r = await post(
      { pr: 7, head: HEAD, verdict: 'human', reason: 'partial-build', repo: REPO },
      deps(w),
    )
    const patched = w.calls.some((c) => c.args[0] === 'api' && c.args[2] === 'PATCH')
    // The policy record a park leaves beside its note is not a park note.
    const notes = w.comments.length - policyComments(w).length
    return [r.parkNote, patched, w.comments[0].body === before, notes]
  }
  assert.deepEqual(await run({ login: 'operator' }), ['updated', true, false, 1])
  assert.deepEqual(await run({ login: 'collaborator' }), ['posted', false, true, 2])
  assert.deepEqual(await run({ login: 'operator', user: null }), ['posted', false, true, 2])
})

test('post no longer takes --ledger', async () => {
  await assert.rejects(
    main(
      [
        'post',
        '--pr',
        '7',
        '--head',
        HEAD,
        '--verdict',
        'human',
        '--reason',
        'partial-build',
        '--ledger',
        '0123456789abcdef',
      ],
      deps(world()),
    ),
    UsageError,
  )
})

test('policy verb reports legacy deprecations without changing unmatched warnings', async () => {
  const r = await main(['policy'], {
    read: () => ({ ok: true, output: 'db/001.sql\0web/App.tsx\0', exit: 0 }),
    loadConfig: () => ({
      verifyDefaults: {
        alwaysHumanPaths: ['db/**'],
        humanReview: { database: ['db/**'], ui: ['web/**'] },
      },
    }),
  })
  assert.equal(r.deprecations.length, 2)
  assert.deepEqual(r.warnings, [])
})

test('candidates admission invalidates a quiet tick when a narrowed-out PR head moves', async () => {
  const options = { repo: REPO, prUrls: ['https://github.com/o/r/pull/1'] }
  const make = (head) =>
    candidateWorld({
      tickets: [fpTicket(1)],
      prs: [ticketedPr(1, 'BOS-1'), { ...ticketedPr(2, 'BOS-2'), headRefOid: head }],
    })
  const first = await candidates(options, candDeps(make(SHA_OF(2))))
  const next = await candidates(
    { ...options, quietFingerprint: first.fingerprint },
    candDeps(make(SHA_OF(3))),
  )
  assert.equal(next.unchanged, undefined)
  assert.equal(next.admission.find((entry) => entry.pr === 2).head, SHA_OF(3))
})

test('ticket lines resolve GitHub issue URLs and retain Linear identifiers', () => {
  for (const label of ['Linear issue', 'Tracker issue', 'tRaCkEr IsSuE']) {
    for (const suffix of ['', '/', '#comment-1', '?view=all', '/?view=all#comment-1']) {
      const url = `https://github.example/acme/tasks/issues/3${suffix}`
      assert.deepEqual(parseTicketLine(`\n ${label}: ${url} \nSummary`), { url, id: 'GH-3' })
    }
    const linear = 'https://linear.app/acme/issue/bos-1/title'
    assert.deepEqual(parseTicketLine(`${label}: ${linear}`), { url: linear, id: 'BOS-1' })
    for (const path of ['pull/3', 'issues/03', 'issues/0', 'issues/abc', 'issues/-3'])
      assert.equal(parseTicketLine(`${label}: https://github.com/acme/tasks/${path}`), null)
    assert.equal(parseTicketLine(`Summary\n${label}: https://github.com/acme/tasks/issues/3`), null)
  }
})

test('GitHub ticket identifiers link to the open PR named in its body', () => {
  const ticket = { identifier: 'GH-3', attachments: [] }
  const pr = prView({ body: 'Linear issue: https://github.com/acme/tasks/issues/3' })
  assert.deepEqual(linkTicketsToPrs([ticket], [pr], REPO), {
    linked: [{ ticket, pr }],
    skipped: [],
  })
})

test('merge closes a GitHub ticket using configured tracker names and preserves Linear writes', async () => {
  for (const [body, config, issueId, stateName] of [
    [
      'Linear issue: https://github.com/acme/tasks/issues/3',
      withTrackerDefaults({
        adapters: { tracker: 'github' },
        trackerConfig: { github: { repository: 'acme/tasks' } },
      }),
      'GH-3',
      'closed:completed',
    ],
    [BODY, {}, 'BOS-1', 'Done'],
  ]) {
    const adapter = fakeAdapter()
    const w = world({
      pr: { body },
      statuses: verified(),
      prAfterMerge: prView({ ...mergedPr, body }),
    })
    const result = await merge(
      { pr: 7, head: HEAD, repo: REPO },
      deps(w, { adapter, loadConfig: () => config }),
    )
    assert.equal(result.trackerWrites, 'ok')
    assert.deepEqual(adapter.writeCalls(), [{ issueId, stateName, removeLabels: ['needs-human'] }])
  }
})

// ---------------------------------------------------------------------------
// Merge authority and the trust boundary: judge's tier, read from the base tip's admission policy.

const tierOf = (cls, merge = 'human') => ({
  class: cls,
  admitted: true,
  review: cls === 'fork' ? 'none' : cls === 'boss' ? 'receipt' : 'verify',
  merge,
})
const ranPass = [{ extension: EXT.name, result: passResult }]
const ranFail = [{ extension: EXT.name, result: failResult }]
const greenFacts = (extra = {}) => ({
  changedPaths: [],
  prState: 'OPEN',
  isDraft: false,
  ci: { settled: true, green: true },
  receipt: 'success',
  extensions: [],
  mergePolicy: AUTO_HIGH,
  ...extra,
})

test('the changed-files collector retries twice, recovers a transient read, and parks persistent failure @sessions.AC208502', async () => {
  for (const failures of [2, 3]) {
    let attempts = 0
    const w = world()
    const collectorRead = (command, args, opts) =>
      isPrFilesRead({ command, args }) && ++attempts <= failures
        ? { ok: false, exit: 1, output: '', error: 'offline' }
        : w.read(command, args, opts)
    const r = await judge({ pr: 7, repo: REPO }, deps(w, { collectorRead }))
    assert.equal(attempts, 3)
    assert.equal(r.verdict, failures === 2 ? 'pass' : 'human')
    assert.equal(r.confidence.level, failures === 2 ? 'high' : 'cannot-assess')
    if (failures === 3) assert.equal(r.reason, 'cannot-assess')
  }
  const w = world({ diff: null })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(r.reason, 'cannot-assess')
  assert.equal(diffReads(w), 3)
})

test('a zero-ask head far larger than any merged PR is high and merges under a high-only rule', async () => {
  const w = world({ pr: { additions: 400_000, deletions: 100_000 } })
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.deepEqual([r.verdict, r.reason, r.confidence.level], ['pass', 'verified', 'high'])
  assert.deepEqual(r.confidence.loweredBy, [])
})

test('verify reads no merged-PR history, so a repository without any is not cannot-assess', async () => {
  const w = world()
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.deepEqual([r.verdict, r.reason, r.confidence.level], ['pass', 'verified', 'high'])
  const historyReads = w.calls.filter((c) => c.args[0] === 'pr' && c.args[1] === 'list')
  assert.deepEqual(historyReads, [])
})

test('candidates: a standing park naming the retired human-review:size code is re-judged, not stranded', async () => {
  const pr = (n) => ({
    number: n,
    url: `https://github.com/o/r/pull/${n}`,
    body: ticketBody(`BOS-${n}`),
    headRefOid: SHA_OF(n),
    isDraft: false,
  })
  const w = candidateWorld({
    tickets: [1, 2, 3].map((n) => ({
      identifier: `BOS-${n}`,
      labels: ['agent-build'],
      attachments: [],
    })),
    prs: [pr(1), pr(2), pr(3)],
    statuses: {
      [SHA_OF(1)]: verifyStatus('pending', 'needs human: human-review:size · low: 4,210 lines'),
      [SHA_OF(2)]: verifyStatus('pending', 'needs human: human-review:ui,human-review:size'),
      [SHA_OF(3)]: verifyStatus('pending', 'needs human: human-review:ui'),
    },
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.candidates.map((c) => [c.pr, c.rejudge]),
    [
      [1, 'codes-retired'],
      [2, 'codes-retired'],
    ],
  )
  assert.deepEqual(
    r.skipped.map((s) => [s.pr, s.reason]),
    [[3, 'parked']],
  )
})

test('judge: an approval recorded with the retired human-review:size code still waives the codes beside it', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] } })
  const codes = 'human-review:ui,human-review:size'
  const r = await judge(
    { pr: 7, repo: REPO, waive: codes },
    deps(approving(world({ diff: ['web/a.tsx'], baseConfig }), codes)),
  )
  assert.deepEqual([r.verdict, r.reason], ['pass', 'approved'])
})

test('a cannot-assess park is discovered again and releases once evidence is readable @sessions.AC208502', async () => {
  const w = sweepWorld({ statuses: [parkStatus('needs human: cannot-assess'), receipt()] })
  const d = sweepDeps(w)
  const found = await candidates({ repo: REPO }, d)
  assert.equal(found.candidates[0].rejudge, 'cannot-assess')
  const next = await candidates({ repo: REPO, quietFingerprint: found.fingerprint }, d)
  assert.equal(next.skippable, false)
  assert.equal(next.candidates[0].rejudge, 'cannot-assess')
  const result = await judged(w, d)
  assert.equal(result.verdict, 'pass')
  assert.equal(result.confidence.level, 'high')
})

test('a cannot-assess park after a claimed extension run releases when evidence recovers @sessions.AC208502', async () => {
  const w = sweepWorld()
  const d = sweepDeps(w, { discover: () => ({ extensions: [EXT] }) })
  const dir = tmp()
  try {
    const results = jsonFile(dir, 'extensions.json', ranPass)
    assert.equal((await judged(w, d)).verdict, 'extensions-required')
    const claim = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, d)
    assert.equal(claim.won, true)
    const files = w.diff
    w.diff = null
    const parked = await judge({ pr: 7, repo: REPO, extensionResults: results }, d)
    assert.equal(parked.reason, 'cannot-assess')
    assert.equal(parked.extensionRecord, undefined)
    const posted = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'human',
        reason: parked.reason,
        policy: parked.policyFingerprint,
        token: claim.token,
        repo: REPO,
      },
      d,
    )
    assert.equal(posted.posted, true, JSON.stringify(posted))
    assert.equal(extensionRunBeforePark(w.statuses[HEAD]), true)
    w.diff = files
    const recovered = await judged(w, d)
    assert.equal(recovered.verdict, 'extensions-required')
    assert.equal(recovered.held, undefined)
    assert.equal(recovered.confidence.level, 'high')
    assert.equal((await judge({ pr: 7, repo: REPO, extensionResults: results }, d)).verdict, 'pass')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('zero-config migration parks by level; explicit confidence posts the same lead @sessions.AC208501', async () => {
  const w = world({ diff: ['migrations/001.sql'] })
  const j = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(j.reason, 'human-review:database')
  assert.equal(j.confidence.level, 'moderate')
  const dir = tmp()
  try {
    const file = jsonFile(dir, 'confidence.json', j.confidence)
    const r = await post(
      {
        pr: 7,
        repo: REPO,
        head: HEAD,
        verdict: 'human',
        reason: j.reason,
        confidence: file,
        dryRun: true,
      },
      deps(w),
    )
    assert.equal(
      parseParkDescription(r.writes.find((x) => x.kind === 'status').description).label,
      j.label,
    )
    const note = r.writes.find((x) => x.kind === 'pr-comment' && x.body.includes('boss-park-note'))
    assert.ok(note.body.startsWith(j.label))
    assert.equal(w.mutating().length, 0)
    assert.throws(
      () =>
        parsePostOptions({
          pr: 7,
          head: HEAD,
          verdict: 'human',
          reason: j.reason,
          confidence: jsonFile(dir, 'invalid.json', { level: 'made-up', asks: [], reasons: [] }),
        }),
      UsageError,
    )
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('blocked verdict and confidence agree; Low retains every ask', () => {
  const blocked = decideVerdict(greenFacts({ reviewFindings: [{ ...p2Review, verified: true }] }))
  assert.equal(blocked.verdict, 'blocked')
  assert.equal(blocked.confidence.level, 'blocked')
  const low = decideVerdict(
    greenFacts({
      areas: ['migrations', 'api', 'infra', 'rules'].map((area) => ({
        area,
        label: area,
        defaultAsk: 'always',
      })),
    }),
  )
  assert.equal(low.confidence.level, 'low')
  assert.equal(low.labels.length, 4)
  assert.match(low.label, /\+1$/)
})

test('decideVerdict: no tier, or a boss tier, judges every case as before', () => {
  const cases = [
    greenFacts(),
    greenFacts({ receipt: 'pending' }),
    greenFacts({
      areas: [
        { area: 'config:Migration', label: 'Migration', source: 'config', defaultAsk: 'always' },
      ],
    }),
    greenFacts({ extensions: [EXT] }),
    greenFacts({ extensions: [EXT], extensionResults: ranPass }),
    greenFacts({ extensions: [EXT], extensionResults: ranFail }),
  ]
  for (const facts of cases) {
    const before = decideVerdict(facts)
    assert.deepEqual(decideVerdict({ ...facts, tier: null }), before)
    assert.deepEqual(decideVerdict({ ...facts, tier: tierOf('boss', 'auto') }), before)
  }
})

test('decideVerdict: a human or bot pass parks human-merge unless the tier merges on pass', () => {
  for (const cls of ['human', 'bot']) {
    const tier = tierOf(cls)
    const plain = decideVerdict(greenFacts({ tier }))
    assert.deepEqual([plain.verdict, plain.reason], ['human', 'human-merge'], cls)
    const ran = decideVerdict(greenFacts({ tier, extensions: [EXT], extensionResults: ranPass }))
    assert.deepEqual([ran.verdict, ran.reason], ['human', 'human-merge'], cls)
    assert.ok(ran.extensionRecord, 'the park after a clean run carries its record')
    const paths = decideVerdict(
      greenFacts({
        tier,
        areas: [
          { area: 'config:Migration', label: 'Migration', source: 'config', defaultAsk: 'always' },
        ],
      }),
    )
    assert.equal(paths.reason, 'always-human-path,human-merge', 'one approval covers the set')
    assert.equal(
      decideVerdict(greenFacts({ tier: tierOf(cls, 'auto') })).verdict,
      'pass',
      `${cls} merging on pass`,
    )
    const defect = decideVerdict(greenFacts({ tier, extensions: [EXT], extensionResults: ranFail }))
    assert.equal(defect.verdict, 'defect', 'findings beat the merge park')
    assert.equal(decideVerdict(greenFacts({ tier, receipt: 'pending' })).reason, 'receipt-pending')
    // A missing receipt asks for verify's own review instead of parking.
    const unreceipted = decideVerdict(greenFacts({ tier, receipt: 'absent' }))
    assert.equal(unreceipted.verdict, 'review-required')
  }
})

test('decideVerdict: an admitted human or bot head with no receipt is review-required, never no-receipt', () => {
  for (const cls of ['human', 'bot']) {
    for (const merge of ['human', 'auto']) {
      const tier = tierOf(cls, merge)
      for (const extra of [
        {},
        { extensions: [EXT] },
        {
          areas: [
            {
              area: 'config:Migration',
              label: 'Migration',
              source: 'config',
              defaultAsk: 'always',
            },
          ],
        },
        { extensions: [EXT], extensionResults: ranFail },
      ]) {
        const r = decideVerdict(greenFacts({ tier, receipt: 'absent', ...extra }))
        assert.equal(r.verdict, 'review-required', `${cls}/${merge} ${JSON.stringify(extra)}`)
        assert.equal(r.reasons, undefined, 'not a park')
      }
      // Every wait still comes first: an unreadable or pending receipt, a red head.
      assert.equal(
        decideVerdict(greenFacts({ tier, receipt: 'pending' })).reason,
        'receipt-pending',
      )
      assert.equal(
        decideVerdict(greenFacts({ tier, receipt: 'unknown' })).reason,
        'receipt-unknown',
      )
      const red = decideVerdict(
        greenFacts({ tier, receipt: 'absent', ci: { settled: true, green: false } }),
      )
      assert.equal(red.verdict, 'wait')
      for (const late of [{ configUnreadable: true }, { approvalUnreadable: true }])
        assert.equal(
          decideVerdict(greenFacts({ tier, receipt: 'absent', ...late })).verdict,
          'wait',
          JSON.stringify(late),
        )
    }
  }
  // The review runs before any extension.
  assert.equal(
    extensionsConsulted(
      greenFacts({ tier: tierOf('human'), receipt: 'absent', extensions: [EXT] }),
    ),
    false,
  )
})

test('decideVerdict: review-required covers boss tiers but excludes forks and unadmitted humans', () => {
  const unadmitted = { class: 'human', admitted: false, review: 'receipt', merge: 'auto' }
  for (const [tier, reason] of [
    [tierOf('fork'), 'no-receipt,human-merge'],
    [unadmitted, 'no-receipt'],
    [tierOf('boss', 'auto'), 'receipt-absent'],
    [null, 'no-receipt'],
  ]) {
    const r = decideVerdict(greenFacts({ tier, receipt: 'absent', extensions: [EXT] }))
    assert.deepEqual(
      [r.verdict, r.reason],
      [tier?.class === 'boss' ? 'review-required' : 'human', reason],
      JSON.stringify(tier),
    )
  }
})

test('decideVerdict: an approved no-receipt park is not sent back for review', () => {
  const tier = tierOf('human', 'auto')
  const r = decideVerdict(greenFacts({ tier, receipt: 'absent', waive: 'no-receipt' }))
  assert.deepEqual([r.verdict, r.reason], ['pass', 'approved'])
})

test('decideVerdict: approving a human-merge park passes it as approved', () => {
  const tier = tierOf('human')
  const waived = decideVerdict(greenFacts({ tier, waive: 'human-merge' }))
  assert.deepEqual([waived.verdict, waived.reason], ['pass', 'approved'])
  const both = decideVerdict(
    greenFacts({ tier, receipt: 'absent', waive: 'no-receipt,human-merge' }),
  )
  assert.deepEqual([both.verdict, both.reason], ['pass', 'approved'])
  const partly = decideVerdict(greenFacts({ tier, receipt: 'absent', waive: 'no-receipt' }))
  assert.equal(partly.reason, 'human-merge', 'a waiver lifts only the codes it names')
})

test('decideVerdict: a fork parks no-receipt,human-merge at the state level and never consults an extension', () => {
  const tier = tierOf('fork')
  const parked = decideVerdict(greenFacts({ tier, receipt: 'absent', extensions: [EXT] }))
  assert.deepEqual([parked.verdict, parked.reason], ['human', 'no-receipt,human-merge'])
  assert.equal(
    extensionsConsulted(greenFacts({ tier, receipt: 'absent', extensions: [EXT] })),
    false,
  )
  for (const facts of [
    greenFacts({ tier, extensions: [EXT] }),
    greenFacts({ tier, extensions: [EXT], receipt: 'absent', waive: 'no-receipt,human-merge' }),
    greenFacts({ tier, extensions: [EXT], waive: 'human-merge' }),
  ]) {
    const r = decideVerdict(facts)
    assert.notEqual(r.verdict, 'extensions-required', JSON.stringify(facts.waive ?? null))
    assert.equal(r.extensions, undefined, 'no extension outcome is judged')
  }
  const approved = decideVerdict(
    greenFacts({ tier, extensions: [EXT], receipt: 'absent', waive: 'no-receipt,human-merge' }),
  )
  assert.deepEqual([approved.verdict, approved.reason], ['pass', 'approved'])
})

const handView = (extra = {}) => ({
  body: 'Hand-written refactor.',
  headRefName: 'feature/7',
  author: { login: 'dev', __typename: 'User' },
  isCrossRepository: false,
  labels: [],
  ...extra,
})
const admissionText = (admission) => policyText({ admission })
const workingTreeAdmits = (admission) => () => ({ verifyDefaults: { admission } })

test('judge reads the tier from the base tip, never the working tree', async () => {
  // The working tree admits humans with merge on pass; the base explicitly opts out.
  const head = { human: { admit: true, merge: 'auto' } }
  const selfAdmitted = world({
    pr: handView({ labels: [{ name: 'boss-merge-on-pass' }] }),
    statuses: [],
    baseConfig: admissionText({ human: { admit: false } }),
  })
  const r1 = await judge(
    { pr: 7, repo: REPO },
    deps(selfAdmitted, { loadConfig: workingTreeAdmits(head) }),
  )
  assert.deepEqual([r1.verdict, r1.reason], ['human', 'no-receipt,human-merge'])
  assert.equal(r1.facts.tier.admitted, false, 'base opt-out holds against working tree')
  // The base admits humans and leaves their merge to a person; the head says merge on pass.
  const based = world({
    pr: handView({ labels: [{ name: 'boss-merge-on-pass' }] }),
    baseConfig: admissionText({ human: { admit: true } }),
  })
  const r2 = await judge(
    { pr: 7, repo: REPO },
    deps(based, { loadConfig: workingTreeAdmits(head) }),
  )
  assert.deepEqual([r2.verdict, r2.reason], ['human', 'human-merge'])
  assert.deepEqual(r2.facts.tier, {
    class: 'human',
    admitted: true,
    review: 'verify',
    merge: 'human',
  })
  // Only the base can grant automatic merge, and with no label: a head asking for it on its own
  // (no label, working tree says auto, base says human) is still a person's merge.
  const unlabelled = world({
    pr: handView(),
    baseConfig: admissionText({ human: { admit: true } }),
  })
  const r3 = await judge(
    { pr: 7, repo: REPO },
    deps(unlabelled, { loadConfig: workingTreeAdmits(head) }),
  )
  assert.deepEqual([r3.verdict, r3.reason], ['human', 'human-merge'])
  const granted = world({
    pr: handView(),
    baseConfig: admissionText({ human: { admit: true, merge: 'auto' } }),
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(granted))).verdict, 'pass')
  const grantedBot = world({
    pr: handView({ author: { login: 'app/dependabot', is_bot: true } }),
    baseConfig: admissionText({ bot: { admit: true, merge: 'auto' } }),
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(grantedBot))).verdict, 'pass')
  const fork = world({
    pr: handView({ isCrossRepository: true }),
    baseConfig: admissionText({ human: { merge: 'auto' }, fork: { admit: true } }),
  })
  assert.equal((await judge({ pr: 7, repo: REPO }, deps(fork))).verdict, 'human')
})

test('judge: verify reviews a pull request opened outside Bossanova, and a person merges it @sessions.AC561906', async () => {
  // This base would merge a person's pull request by itself.
  const outside = (/** @type {object} */ over) =>
    world({
      pr: handView(),
      sessions: [{ id: 'sess-1', pr_url: PR_URL, is_opened_outside: true }],
      baseConfig: admissionText({ human: { admit: true, merge: 'auto' } }),
      ...over,
    })
  const passed = await judge({ pr: 7, repo: REPO }, deps(outside({})))
  assert.deepEqual([passed.verdict, passed.reason], ['human', 'human-merge'])
  const unreviewed = await judge({ pr: 7, repo: REPO }, deps(outside({ statuses: [] })))
  assert.equal(unreviewed.verdict, 'review-required')
})

test('judge: an admitted human head with no receipt is review-required, an unadmitted one parks', async () => {
  const admitted = world({
    pr: handView(),
    statuses: [],
    baseConfig: admissionText({ human: { admit: true } }),
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(admitted))
  assert.equal(r.verdict, 'review-required')
  assert.equal(r.facts.tier.review, 'verify')
  const optedOut = world({
    pr: handView({ labels: [{ name: 'boss-no-verify' }] }),
    statuses: [],
    baseConfig: admissionText({ human: { admit: true } }),
  })
  const parked = await judge({ pr: 7, repo: REPO }, deps(optedOut))
  assert.deepEqual([parked.verdict, parked.reason], ['human', 'no-receipt,human-merge'])
})

test('judge: opting out a human head verify already receipted still leaves its merge to a person', async () => {
  const optedOut = world({
    pr: handView({ labels: [{ name: 'boss-no-verify' }] }),
    baseConfig: admissionText({ human: { admit: true } }),
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(optedOut))
  assert.deepEqual([r.verdict, r.reason], ['human', 'human-merge'])
})

test('judge: an unusable review park stands on re-judge, and approving it passes without another review', async () => {
  const parkedOn = (tier) =>
    world({
      pr: handView({ labels: [{ name: 'boss-merge-on-pass' }] }),
      statuses: [parkStatus('needs human: extension-failed')],
      baseConfig: admissionText({ human: tier }),
    })
  // No policy marker rides the park, so a sweep re-judges it; the review it stands for is still due.
  const held = await judge({ pr: 7, repo: REPO }, deps(parkedOn({ admit: true })))
  assert.deepEqual([held.verdict, held.reason, held.held], ['human', 'extension-failed', true])
  for (const [tier, want] of [
    [{ admit: true }, ['human', 'human-merge']],
    [{ admit: true, merge: 'auto' }, ['pass', 'approved']],
  ]) {
    const approved = approving(parkedOn(tier), 'extension-failed')
    const r = await judge({ pr: 7, repo: REPO }, deps(approved))
    assert.deepEqual([r.verdict, r.reason], want, JSON.stringify(tier))
  }
})

test('judge: a fork runs no extension and no applicability check, whatever its policy says', async () => {
  const discover = () => ({ extensions: [{ ...EXT, applies: 'applies.mjs' }] })
  const w = world({
    pr: handView({ isCrossRepository: true, labels: [{ name: 'boss-verify' }] }),
    statuses: [],
    baseConfig: admissionText({ fork: { admit: true } }),
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(w, { discover, nodeBin: 'node-applies' }))
  assert.deepEqual([r.verdict, r.reason], ['human', 'no-receipt,human-merge'])
  assert.deepEqual(r.facts.extensionsApplicable, [])
  assert.equal(r.facts.tier.class, 'fork')
  assert.equal(w.calls.filter((c) => c.command === 'node-applies').length, 0)
  // Approved, it passes with no extension run, so the merge stops at no-session for a person.
  const approved = approving(
    world({
      pr: handView({ isCrossRepository: true }),
      statuses: [],
      baseConfig: admissionText({ fork: { admit: true } }),
    }),
    'no-receipt,human-merge',
  )
  const passed = await judge(
    { pr: 7, repo: REPO },
    deps(approved, { discover, nodeBin: 'node-applies' }),
  )
  assert.deepEqual([passed.verdict, passed.reason], ['pass', 'approved'])
  assert.equal(approved.calls.filter((c) => c.command === 'node-applies').length, 0)
})

test('candidates preserve off-review duplicate ambiguity in event-scoped scans', async () => {
  const prs = [7, 8].map((number) => ({
    number,
    url: `https://github.com/o/r/pull/${number}`,
    body: ticketBody('BOS-7'),
    headRefOid: SHA_OF(number),
    isDraft: false,
  }))
  for (const options of [{ prUrls: [prs[0].url] }, {}]) {
    const w = candidateWorld({ tickets: [], prs })
    const result = await candidates({ repo: REPO, ...options }, candDeps(w))
    assert.equal(
      result.candidates.some((candidate) => candidate.pr === 7),
      false,
    )
    assert.deepEqual(
      result.skipped.find((skip) => skip.pr === 7),
      {
        ticket: 'BOS-7',
        pr: 7,
        reason: 'ambiguous-pr',
      },
    )
    const { state, reason } = result.admission.find((entry) => entry.pr === 7)
    assert.deepEqual({ state, reason }, { state: 'pending', reason: 'ambiguous-pr' })
    assert.deepEqual(w.probes, [])
  }
})

test('candidates record pending person admission for configured off-review ticket labels', async () => {
  const config = candidateConfig()
  Object.assign(config.trackerConfig.demo.labels, {
    agentQuestion: 'question-for-person',
    needsHuman: 'person-needed',
  })
  validateConfig(config, 'test')
  for (const label of ['question-for-person', 'person-needed']) {
    const w = candidateWorld({
      tickets: [],
      labels: { 'ABC-7': [label] },
      prs: [
        {
          number: 7,
          url: 'https://github.com/o/r/pull/7',
          body: ticketBody('ABC-7'),
          headRefOid: SHA_OF(7),
          isDraft: false,
        },
      ],
    })
    const result = await candidates({ repo: REPO }, candDeps(w, config))
    assert.deepEqual(result.candidates, [])
    assert.deepEqual(result.skipped, [{ ticket: 'ABC-7', pr: 7, reason: 'ticket-needs-person' }])
    assert.deepEqual(result.admission, [
      {
        pr: 7,
        head: SHA_OF(7),
        state: 'pending',
        reason: 'ticket-needs-person',
      },
    ])
  }
})

test('candidates match off-review tickets against the resolved selection and record the failed rule', async () => {
  const config = candidateConfig({ assignees: { include: ['me'] } })
  const prs = [1, 2].map((n) => ({
    number: n,
    url: `https://github.com/o/r/pull/${n}`,
    body: ticketBody(`BOS-${n}`),
    headRefOid: SHA_OF(n),
    isDraft: false,
  }))
  const w = candidateWorld({ tickets: [], prs })
  const assignee = { 'BOS-1': 'usr-me', 'BOS-2': 'usr-other' }
  w.adapter.applyIssueWrites = async ({ issueId }) => ({
    outcome: 'ok',
    issue: { labels: ['agent-build'], assigneeId: assignee[issueId], creatorId: 'usr-c' },
  })
  const resolutions = []
  w.adapter.resolveSelection = async (query) => {
    resolutions.push(query.selection)
    return { ...query.selection, assignees: { include: ['usr-me'], exclude: [] } }
  }
  const result = await candidates({ repo: REPO }, candDeps(w, config))
  assert.deepEqual(
    result.candidates.map(({ pr }) => pr),
    [1],
  )
  assert.deepEqual(result.skipped, [
    { ticket: 'BOS-2', pr: 2, reason: 'ticket-not-selected', rule: 'assignees' },
  ])
  assert.deepEqual(
    result.admission.find(({ pr }) => pr === 2),
    {
      pr: 2,
      head: SHA_OF(2),
      state: 'pending',
      reason: 'ticket-not-selected',
      rule: 'assignees',
    },
  )
  assert.equal(resolutions.length, 1)
  assert.deepEqual(resolutions[0].assignees.include, ['me'])
  delete w.adapter.resolveSelection
  const unresolved = await candidates({ repo: REPO }, candDeps(w, config))
  assert.deepEqual(
    unresolved.skipped.map(({ pr, reason }) => [pr, reason]),
    [
      [1, 'unknown:selection'],
      [2, 'unknown:selection'],
    ],
  )
})

test('candidates admit off-selection heads already judged by verify within this scan', async () => {
  const prs = Array.from({ length: 11 }, (_, i) => ({
    number: i + 1,
    url: `https://github.com/o/r/pull/${i + 1}`,
    body: ticketBody(`BOS-${i + 1}`),
    headRefOid: SHA_OF(i + 1),
    isDraft: false,
  }))
  const w = candidateWorld({
    tickets: [],
    prs,
    labels: Object.fromEntries(
      prs.map(({ number }) => [`BOS-${number}`, number === 6 ? ['needs-human'] : ['bug']]),
    ),
    statuses: {
      [SHA_OF(1)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(2)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(3)]: verifyStatus('success', 'verified', MERGE_RETRY_AFTER_MS + 1),
      [SHA_OF(4)]: verifyStatus('failure', 'defect: 1 finding(s), needs human'),
      [SHA_OF(105)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(6)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(7)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(9)]: verifyNodes(
        ['pending', 'waiting: stack-busy', 1000],
        ['pending', 'needs human: partial-build', 5000],
      ),
      [SHA_OF(10)]: verifyStatus('success', 'verified'),
      [SHA_OF(11)]: verifyStatus('pending', 'needs human: partial-build'),
    },
    gaps: { status: [11] },
    reviews: { 1: 'APPROVED', 4: 'APPROVED', 6: 'APPROVED' },
  })
  const result = await candidates({ repo: REPO, excludePrUrls: [prs[6].url] }, candDeps(w))
  assert.deepEqual(
    result.candidates.map(({ pr, approval }) => [pr, approval]),
    [
      [1, 'policy-park-approved'],
      [4, 'reverify'],
      [6, 'policy-park-approved'],
    ],
  )
  assert.deepEqual(
    result.mergeRetries.map(({ pr }) => pr),
    [3],
  )
  assert.deepEqual(
    result.skipped.map(({ pr, reason }) => [pr, reason]).sort((a, b) => a[0] - b[0]),
    [
      [2, 'parked'],
      [3, 'verified'],
      [5, 'ticket-not-selected'],
      [7, 'remote-session'],
      [8, 'ticket-not-selected'],
      [9, 'ticket-not-selected'],
      [10, 'verified'],
      [11, 'ticket-not-selected'],
    ],
  )
  for (const n of [1, 2, 3, 4, 6, 10])
    assert.deepEqual(
      result.admission.find(({ pr }) => pr === n),
      {
        pr: n,
        head: SHA_OF(n),
        state: 'admitted',
        reason: 'judged',
      },
    )
  for (const n of [5, 8, 9, 11])
    assert.equal(result.admission.find(({ pr }) => pr === n).state, 'pending')
  assert.equal(
    w.probes.some(({ issueId }) => issueId === 'BOS-7'),
    false,
  )
  assert.deepEqual(w.statusReads(), [])
})

test('candidates discover ticket-line heads outside In Review, including named scans and fingerprints', async () => {
  const prs = [
    {
      number: 7,
      url: 'https://github.com/o/r/pull/7',
      body: ticketBody('BOS-7'),
      headRefOid: SHA_OF(7),
      isDraft: false,
    },
  ]
  const opts = { tickets: [], prs }
  const scan = (over = {}, options = {}) =>
    candidates({ repo: REPO, ...options }, candDeps(candidateWorld({ ...opts, ...over })))
  const first = await scan()
  assert.equal(first.candidates[0]?.ticket, 'BOS-7')
  assert.equal(first.candidates[0]?.claim, 'none')
  assert.equal(first.candidates[0]?.headSha, SHA_OF(7))
  assert.equal(first.admission[0].reason, 'ticket')
  assert.equal(first.admission[0].state, 'admitted')
  assert.equal((await scan({}, { ticket: 'BOS-7' })).candidates[0]?.pr, 7)
  assert.deepEqual((await scan({}, { ticket: 'BOS-9' })).skipped, [
    { ticket: 'BOS-9', reason: 'no-open-pr' },
  ])
  const held = await scan({
    labels: { 'BOS-7': ['agent-build', 'needs-human'] },
    statuses: {
      [SHA_OF(7)]: verifyNodes(
        ['pending', 'waiting: stack-busy', 1000],
        ['pending', 'needs human: no-receipt', 5000],
      ),
    },
  })
  assert.deepEqual(held.skipped, [{ ticket: 'BOS-7', pr: 7, reason: 'needs-human' }])
  const changed = await scan(
    { labels: { 'BOS-7': ['agent-build', 'changed'] } },
    { quietFingerprint: first.fingerprint },
  )
  assert.notEqual(changed.fingerprint, first.fingerprint)
  const w = candidateWorld(opts)
  w.adapter.applyIssueWrites = async () => {
    throw new Error('offline')
  }
  const failed = await candidates({ repo: REPO, quietFingerprint: first.fingerprint }, candDeps(w))
  assert.notEqual(failed.unchanged, true)
  assert.equal(failed.skipped[0].reason, 'unknown:ticket')
  const repeated = await candidates(
    { repo: REPO, quietFingerprint: failed.fingerprint },
    candDeps(w),
  )
  assert.notEqual(repeated.unchanged, true)
})

// BOS-2344: an admitted head the candidate step sets aside is stored as a hold, never as queued.
const heldTicket = (n, labels = ['agent-build']) => ({
  identifier: `BOS-${n}`,
  labels,
  attachments: [],
})
const cancelledBeside = [
  { name: 'ci', status: 'COMPLETED', conclusion: 'SUCCESS' },
  { name: 'matrix', status: 'COMPLETED', conclusion: 'CANCELLED' },
]
const admissionOf = (result, n) => {
  const { state, reason } = result.admission.find((entry) => entry.pr === n)
  return `${state}/${reason}`
}

test('candidates reconcile cancelled-only red heads with replacement workflow runs', async () => {
  const rollup = cancelledBeside.map((c) => ({ ...c, workflowName: 'CI' }))
  const runPage = (status, conclusion = '') => [
    {
      total_count: 1,
      workflow_runs: [{ name: 'CI', head_sha: SHA_OF(1), status, conclusion }],
    },
  ]
  for (const [runs, reason] of [
    [runPage('completed', 'success'), null],
    [runPage('in_progress'), 'ci-unsettled'],
    [null, 'ci-red'],
    [[{ ...runPage('completed', 'success')[0], total_count: 2 }], 'ci-red'],
  ]) {
    const w = candidateWorld({ rollups: { 1: rollup }, headRuns: { [SHA_OF(1)]: runs } })
    const result = await candidates({ repo: REPO }, candDeps(w))
    assert.equal(result.skipped.find((s) => s.pr === 1)?.reason ?? null, reason)
    assert.equal(
      result.candidates.some((c) => c.pr === 1),
      reason === null,
    )
  }
})

test('candidates read workflow runs only for cancelled-only red heads with workflow identity', async () => {
  const w = candidateWorld({
    tickets: [heldTicket(1), heldTicket(2), heldTicket(3), heldTicket(4)],
    rollups: {
      2: cancelledBeside,
      3: [{ name: 'ci', workflowName: 'CI', status: 'COMPLETED', conclusion: 'FAILURE' }],
      4: [{ name: 'ci', workflowName: 'CI', status: 'IN_PROGRESS', conclusion: '' }],
    },
  })
  await candidates({ repo: REPO }, candDeps(w))
  assert.deepEqual(
    w.calls.filter((c) => c.args.some((arg) => arg.includes('actions/runs?'))),
    [],
  )
})

test('judge reports only real failures beside superseded and replacement-pending cancellations', async () => {
  for (const [status, conclusion] of [
    ['completed', 'success'],
    ['in_progress', ''],
  ]) {
    const r = await judge(
      { pr: 7, repo: REPO },
      deps(
        world({
          pr: {
            statusCheckRollup: [
              { name: 'ci', workflowName: 'CI', status: 'COMPLETED', conclusion: 'SUCCESS' },
              { name: 'notify', workflowName: 'CI', status: 'COMPLETED', conclusion: 'CANCELLED' },
              { name: 'lint', workflowName: 'lint', status: 'COMPLETED', conclusion: 'FAILURE' },
            ],
          },
          headRuns: [{ workflow_runs: [{ name: 'CI', head_sha: HEAD, status, conclusion }] }],
        }),
      ),
    )
    assert.equal(r.verdict, 'blocked')
    assert.deepEqual(
      r.blockers.filter((b) => b.kind === 'check').map((b) => b.id),
      ['check:lint'],
    )
  }
})

test('candidates store an admitted head skipped for CI or an unread step as pending under its hold @sessions.AC234401 @sessions.AC234402', async () => {
  const w = candidateWorld({
    tickets: [1, 2, 3, 4, 5, 6, 7].map((n) => heldTicket(n)),
    rollups: {
      1: cancelledBeside,
      2: [{ name: 'ci', status: 'IN_PROGRESS', conclusion: '' }],
      3: [],
    },
    malformed: { status: [4], rollup: [5] },
    statuses: { [SHA_OF(6)]: verifyStatus('pending', 'needs human: partial-build') },
    commentsFail: [6],
  })
  const r = await candidates(
    { repo: REPO },
    candDeps(w, admissionConfig({ human: { admit: false }, bot: { admit: false } })),
  )
  assert.deepEqual(
    r.skipped.map(({ pr, reason }) => [pr, reason]),
    [
      [1, 'ci-red'],
      [2, 'ci-unsettled'],
      [3, 'unknown:ci'],
      [4, 'unknown:status'],
      [5, 'unknown:rollup'],
      [6, 'unknown:approval'],
    ],
  )
  // The #4008 shape: a stale cancelled job beside a green one, admitted through its ticket.
  assert.deepEqual(
    r.admission.find((entry) => entry.pr === 1),
    { pr: 1, head: SHA_OF(1), state: 'pending', reason: 'ci-red' },
  )
  assert.deepEqual(
    [1, 2, 3, 4, 5, 6, 7].map((n) => admissionOf(r, n)),
    [
      'pending/ci-red',
      'pending/ci-unsettled',
      'pending/candidate-unread',
      'pending/candidate-unread',
      'pending/candidate-unread',
      'pending/candidate-unread',
      'admitted/ticket',
    ],
  )
})

test('candidates leave admitted the heads the daemon already shows, and those past the judge limit', async () => {
  const w = candidateWorld({
    tickets: [1, 2, 3, 4, 5, 6].map((n) =>
      heldTicket(n, n === 4 ? ['agent-build', 'needs-human'] : ['agent-build']),
    ),
    statuses: {
      [SHA_OF(1)]: verifyStatus('success', 'verified'),
      [SHA_OF(2)]: verifyStatus('pending', 'verifying… t1', 60_000),
      [SHA_OF(3)]: verifyStatus('pending', 'needs human: partial-build'),
      [SHA_OF(4)]: verifyNodes(
        ['pending', 'waiting: stack-busy', 1000],
        ['pending', 'needs human: no-receipt', 5000],
      ),
    },
  })
  const r = await candidates(
    { repo: REPO, excludePrUrls: ['https://github.com/o/r/pull/6'] },
    candDeps(w),
  )
  assert.deepEqual(
    r.skipped.map(({ pr, reason }) => [pr, reason]).sort((a, b) => a[0] - b[0]),
    [
      [1, 'verified'],
      [2, 'claimed'],
      [3, 'parked'],
      [4, 'needs-human'],
      [6, 'remote-session'],
    ],
  )
  for (const n of [1, 2, 3, 4, 5, 6]) assert.equal(admissionOf(r, n), 'admitted/ticket', `#${n}`)
  const limited = await candidates(
    { repo: REPO, limit: 1 },
    candDeps(candidateWorld({ tickets: [1, 2, 3].map((n) => heldTicket(n)) })),
  )
  assert.deepEqual(
    limited.candidates.map(({ pr }) => pr),
    [1],
  )
  for (const n of [1, 2, 3]) assert.equal(admissionOf(limited, n), 'admitted/ticket', `#${n}`)
})

test('a stored CI hold clears on the next sweep once CI recovers; read-gap holds never go quiet @sessions.AC234402', async () => {
  const dir = tmp()
  try {
    const file = join(dir, 'verify-admission.json')
    const at = new Date(NOW).toISOString()
    const stored = () => JSON.parse(readFileSync(file, 'utf8')).scopes.scope.prs
    const scan = (rollups, options = {}) =>
      candidates(
        { repo: REPO, ...options },
        candDeps(candidateWorld({ tickets: [heldTicket(1), heldTicket(2)], rollups })),
      )
    for (const rollup of [cancelledBeside, [{ name: 'ci', status: 'QUEUED', conclusion: '' }]]) {
      const held = await scan({ 1: rollup })
      assert.equal(storeScanAdmission(file, 'scope', held, at), true)
      assert.equal(stored()['1'].state, 'pending')
      // A CI hold may go quiet: the head's CI reading, its way out, is in the fingerprint.
      assert.equal(
        (await scan({ 1: rollup }, { quietFingerprint: held.fingerprint })).unchanged,
        true,
      )
      const recovered = await scan({}, { quietFingerprint: held.fingerprint })
      assert.notEqual(recovered.unchanged, true)
      assert.notEqual(recovered.fingerprint, held.fingerprint)
      assert.equal(storeScanAdmission(file, 'scope', recovered, at), true)
      assert.deepEqual(stored()['1'], { head: SHA_OF(1), state: 'admitted', reason: 'ticket' })
    }
    // An event for the held PR rewrites only its own entry.
    const event = await scan(
      { 1: cancelledBeside, 2: cancelledBeside },
      {
        prUrls: ['https://github.com/o/r/pull/1'],
      },
    )
    assert.equal(storeScanAdmission(file, 'scope', event, at, { eventPr: 1 }), true)
    assert.deepEqual([stored()['1'].reason, stored()['2'].reason], ['ci-red', 'ticket'])
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
  for (const opts of [
    { rollups: { 1: [] } },
    { malformed: { status: [1] } },
    { malformed: { rollup: [1] } },
    {
      statuses: { [SHA_OF(1)]: verifyStatus('pending', 'needs human: partial-build') },
      commentsFail: [1],
    },
  ]) {
    const r = await candidates(
      { repo: REPO },
      candDeps(candidateWorld({ tickets: [heldTicket(1)], ...opts })),
    )
    assert.equal(admissionOf(r, 1), 'pending/candidate-unread')
    assert.equal(tickWasQuiet(r, [], null), false, JSON.stringify(opts))
  }
})

test('candidates admit a PR whose ticket moved back to In Progress after In Review', async () => {
  const pr7 = {
    number: 7,
    url: 'https://github.com/o/r/pull/7',
    body: ticketBody('BOS-7'),
    headRefOid: SHA_OF(7),
    isDraft: false,
  }
  const inReview = await candidates(
    { repo: REPO },
    candDeps(candidateWorld({ tickets: [heldTicket(7)], prs: [pr7] })),
  )
  assert.equal(admissionOf(inReview, 7), 'admitted/ticket')
  // The In Review fetch no longer returns BOS-7; its probed labels still match the selection.
  const w = candidateWorld({ tickets: [], prs: [pr7] })
  const moved = await candidates({ repo: REPO }, candDeps(w))
  assert.deepEqual(w.probes, [{ issueId: 'BOS-7' }])
  assert.equal(admissionOf(moved, 7), 'admitted/ticket')
  assert.deepEqual(
    moved.candidates.map(({ ticket, pr }) => [ticket, pr]),
    [['BOS-7', 7]],
  )
})

test('candidates record a ticket-line PR no scan step decided as not scanned @sessions.AC234403', async () => {
  const w = candidateWorld({
    tickets: [],
    prs: [1, 2].map((n) => ({
      number: n,
      url: `https://github.com/o/r/pull/${n}`,
      body: ticketBody(`BOS-${n}`),
      headRefOid: SHA_OF(n),
      isDraft: false,
    })),
  })
  const r = await candidates({ repo: REPO, prUrls: ['https://github.com/o/r/pull/1'] }, candDeps(w))
  assert.equal(admissionOf(r, 1), 'admitted/ticket')
  assert.deepEqual(
    r.admission.find((entry) => entry.pr === 2),
    { pr: 2, head: SHA_OF(2), state: 'pending', reason: 'not-scanned' },
  )
})

const p2Review = {
  id: 'reciprocal-publication',
  severity: 'P2',
  file: 'services/bosso/api/orchestrator/agentaccounts/credentials.go',
  line: 198,
  title: 'Synchronous peer acknowledgements create reciprocal publication waits',
  evidence: 'Each publication awaits its peer --> reciprocal wait.',
  introduced: true,
}
const standingReport = (findings, extra = {}) =>
  operatorComment(
    `<!-- bs-review -->\n<!-- bs-review-findings v1 base=${BASE} head=${OTHER} ${Buffer.from(JSON.stringify(findings)).toString('base64url')} -->`,
    extra,
  )
test('standing writer reports expose P2 blockers and notes, with newest update superseding older heads', async () => {
  const older = standingReport([p2Review], { id: 10, msAgo: 60_000 })
  const r = await judge({ pr: 7, repo: REPO }, deps(world({ comments: [older] })))
  assert.equal(r.verdict, 'resolution-required')
  assert.deepEqual(
    [r.blockers[0].severity, r.blockers[0].file, r.blockers[0].line],
    ['P2', p2Review.file, 198],
  )
  const note = { ...p2Review, severity: 'P3' }
  const newer = { ...standingReport([note], { id: 11, msAgo: 120_000 }), updated_at: iso(10_000) }
  const superseded = await judge({ pr: 7, repo: REPO }, deps(world({ comments: [older, newer] })))
  assert.equal(superseded.verdict, 'pass')
  assert.equal(superseded.findingNotes.length, 1)
  const forged = { ...newer, user: { login: 'reader' }, updated_at: iso(0) }
  const trusted = await judge(
    { pr: 7, repo: REPO },
    deps(world({ comments: [older, forged], permissions: { reader: 'read' } })),
  )
  assert.equal(trusted.verdict, 'resolution-required')
  const unknown = await judge(
    { pr: 7, repo: REPO },
    deps(world({ comments: [older], commentsReadFails: true })),
  )
  assert.equal(unknown.reason, 'approval-unreadable')
})
test('judge --resolution discharges only valid evidence on its head and excludes forks', async (t) => {
  const dir = tmp()
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5 }))
  const report = standingReport([p2Review])
  const pending = await judge({ pr: 7, repo: REPO }, deps(world({ comments: [report] })))
  const id = pending.resolutionEnvelope.findings[0].id
  const file = jsonFile(dir, 'resolution.json', {
    version: 1,
    head: HEAD,
    entries: [
      {
        id,
        status: 'resolved',
        file: p2Review.file,
        line: 1,
        test: 'existing regression',
        command: 'node --test regression.test.mjs',
        exitCode: 0,
      },
    ],
  })
  for (const [fork, policy] of [
    [false, false],
    [true, true],
    [true, false],
  ]) {
    const w = world({
      comments: [report],
      ...(fork
        ? {
            pr: handView({ isCrossRepository: true }),
            ...(policy ? { baseConfig: admissionText({ fork: { admit: true } }) } : {}),
          }
        : {}),
    })
    let treeReads = 0
    const read = (cmd, args, options) =>
      cmd === 'git' && args[0] === 'show' && args[1] === `${HEAD}:${p2Review.file}`
        ? (treeReads++, { ok: true, output: 'fixed\n' })
        : cmd === 'git' && args[0] === 'cat-file' && args[2] === `${HEAD}:${p2Review.file}`
          ? { ok: true, output: 'blob' }
          : w.read(cmd, args, options)
    const result = await main(
      ['judge', '--pr', '7', '--repo', REPO, '--resolution', file],
      deps(w, { read }),
    )
    assert.equal(result.verdict, fork ? 'blocked' : 'judge-required')
    assert.equal(treeReads, fork ? 0 : 1)
  }
  const marker = operatorComment(
    resolutionComment(HEAD, JSON.parse(readFileSync(file, 'utf8')).entries).body,
  )
  const recorded = await judge({ pr: 7, repo: REPO }, deps(world({ comments: [report, marker] })))
  assert.notEqual(recorded.verdict, 'resolution-required')
  const w = world({ comments: [report] })
  assert.equal(
    (
      await main(
        ['judge', '--pr', '7', '--repo', REPO, '--resolution', join(dir, 'absent')],
        deps(w),
      )
    ).verdict,
    'blocked',
  )
  const fresh = { ...report, body: report.body.replace(`head=${OTHER}`, `head=${HEAD}`) }
  assert.equal(
    (await judge({ pr: 7, repo: REPO }, deps(world({ comments: [fresh] })))).verdict,
    'blocked',
  )
})
test('a v2 report carries what review fixed and certified to the judge output', async () => {
  const fixed = { ...p2Review, id: 'gone', line: 40 }
  delete fixed.introduced
  const acceptance = [
    {
      id: 'AC1',
      text: 'Publishes once',
      result: 'met',
      check: 'go test ./agentaccounts',
      head: OTHER,
    },
  ]
  const note = { ...p2Review, severity: 'P3' }
  const payload = { findings: [note], fixed: [fixed], acceptance }
  const report = operatorComment(
    `<!-- bs-review -->\n<!-- bs-review-findings v2 base=${BASE} head=${OTHER} ${Buffer.from(JSON.stringify(payload)).toString('base64url')} -->`,
  )
  const r = await judge({ pr: 7, repo: REPO }, deps(world({ comments: [report] })))
  assert.equal(r.verdict, 'pass')
  assert.deepEqual(r.reviewFixed, [fixed])
  assert.deepEqual(r.reviewAcceptance, acceptance)
  assert.deepEqual(r.reviewUnfixed, [{ ...note, verified: true, fixed: false }])
  const v1 = await judge({ pr: 7, repo: REPO }, deps(world({ comments: [standingReport([note])] })))
  assert.deepEqual([v1.reviewFixed, v1.reviewAcceptance], [undefined, undefined])
})
test('a clean superseding report releases a same-head repair-exhausted park', async () => {
  const older = standingReport([p2Review], { id: 10, msAgo: 60_000 })
  const newest = standingReport([], { id: 11, msAgo: 500 })
  for (const policy of [false, true]) {
    const w = world({
      statuses: [
        parkStatus(`needs human: repair-exhausted${policy ? ',human-review:ui' : ''}`),
        receipt(),
      ],
      comments: [older, newest],
      ...(policy ? { baseConfig: UI_POLICY, diff: ['web/a.tsx'] } : {}),
    })
    const result = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.deepEqual(
      [result.verdict, result.reason, result.held],
      policy ? ['human', 'human-review:ui', undefined] : ['pass', 'verified', undefined],
    )
    assert.deepEqual(w.mutating(), [])
  }
})
test('a same-head repair-exhausted park does not hide remaining review blockers', async () => {
  const w = world({
    statuses: [parkStatus('needs human: repair-exhausted'), receipt()],
    comments: [standingReport([p2Review])],
  })
  const result = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.equal(result.verdict, 'resolution-required')
  assert.equal(result.blockers[0].file, p2Review.file)
  assert.equal(result.held, undefined)
})

test('a same-head repair-exhausted park still sends fresh extension defects to repair', async (t) => {
  const dir = tmp()
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5 }))
  const w = world({
    statuses: [parkStatus('needs human: repair-exhausted'), receipt()],
    comments: [standingReport([])],
  })
  const result = await judge(
    {
      pr: 7,
      repo: REPO,
      extensionResults: jsonFile(dir, 'results.json', [
        { extension: EXT.name, result: failResult },
      ]),
    },
    deps(w, { discover: () => ({ extensions: [EXT] }) }),
  )
  assert.equal(result.verdict, 'defect')
  assert.equal(result.findings[0].title, 'nil deref')
  assert.equal(
    parkStillRaised(['repair-exhausted'], { repairing: result.verdict === 'defect' }),
    true,
  )
})

test('blocked posts comment then failure and recovers identical head-bound blocker files from writer comments', async () => {
  const dir = tmp()
  try {
    for (const autoRepair of [true, false]) {
      const w = world({
        comments: [standingReport([p2Review])],
        show: { repo_can_auto_repair: autoRepair },
      })
      const adapter = fakeAdapter({ labels: ['agent-build'] })
      const judged = await judge({ pr: 7, repo: REPO }, deps(w))
      const file = { version: 1, pr: 7, head: HEAD, blockers: judged.blockers }
      const input = jsonFile(dir, 'blockers.json', file)
      const options = { pr: 7, head: HEAD, verdict: 'blocked', blockers: input, repo: REPO }
      const planned = await post({ ...options, dryRun: true }, deps(w, { adapter }))
      assert.equal(planned.writes[0].kind, 'pr-comment')
      const posted = await post(options, deps(w, { adapter }))
      assert.equal(posted.posted, true)
      assert.deepEqual(w.statusPosts(), [
        {
          state: 'failure',
          description: `blocked: 1 P2${autoRepair ? '' : ', needs human'}`,
          target: `${PR_URL}#issuecomment-99`,
        },
      ])
      assert.equal(adapter.writeCalls().length, autoRepair ? 0 : 1)
      const out = join(dir, 'recovered.json')
      const recovered = await main(['blockers', '--pr', '7', '--repo', REPO, '--out', out], deps(w))
      assert.equal(recovered.outcome, 'written')
      assert.deepEqual(JSON.parse(readFileSync(out, 'utf8')), file)
    }
    for (const bad of [{}, { version: 1, pr: 7, head: HEAD, blockers: [] }]) {
      assert.throws(
        () =>
          parsePostOptions({
            pr: 7,
            head: HEAD,
            verdict: 'blocked',
            blockers: jsonFile(dir, 'bad.json', bad),
          }),
        UsageError,
      )
    }
    const exhausted = world({
      show: { repo_can_auto_repair: true, last_repair: { attempt_count: 5 } },
    })
    const blocked = {
      version: 1,
      pr: 7,
      head: HEAD,
      blockers: (
        await judge({ pr: 7, repo: REPO }, deps(world({ comments: [standingReport([p2Review])] })))
      ).blockers,
    }
    const exhaustedPost = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'blocked',
        blockers: jsonFile(dir, 'exhausted.json', blocked),
        repo: REPO,
      },
      deps(exhausted, { adapter: fakeAdapter() }),
    )
    assert.equal(exhaustedPost.verdict, 'human')
    assert.equal(exhausted.statusPosts()[0].description, 'needs human: repair-exhausted')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

for (const state of ['pending', 'success']) {
  const description = 'needs human: partial-build · review the schema'
  const park = () => ({ ...parkStatus(description, 1000), state })
  test(`state-free park readers: predicate and approval classification (${state})`, () => {
    assert.deepEqual(verifyGate.parkOfStatus(park()), {
      codes: ['partial-build'],
      codesText: 'partial-build',
      label: 'review the schema',
    })
    for (const description of ['verified', 'verifying… token', 'waiting: ci', 'defect: 1'])
      assert.equal(verifyGate.parkOfStatus({ state, description }), null)
    for (const [extra, via] of [
      [{ operator: { decision: 'approved', waives: 'partial-build' } }, 'operator-approved'],
      [{ reviewDecision: 'APPROVED' }, 'review-approved'],
    ])
      assert.deepEqual(classifyApproval({ status: park(), ...extra }), {
        approval: 'policy-park-approved',
        waive: 'partial-build',
        via,
      })
    assert.deepEqual(classifyApproval({ status: park() }), { approval: 'none' })
  })
  test(`state-free park readers: standing history and extension history (${state})`, () => {
    for (const description of ['waiting: stack-busy', 'verifying… token']) {
      const later = { ...parkStatus(description, 100), state: 'pending' }
      assert.deepEqual(standingPark([later, park()]), { state, description: park().description })
    }
    for (const [state, description] of [
      ['success', 'verified'],
      ['failure', 'defect: 1'],
      ['pending', 'unknown'],
    ])
      assert.equal(standingPark([{ ...parkStatus(description, 100), state }, park()]), null)
  })
  test(`state-free park readers: newest park bounds extension history (${state})`, () => {
    assert.equal(extensionRunBeforePark([park(), receipt()]), false)
    assert.equal(extensionRunBeforePark([park(), claimStatus(60_000)]), true)
    assert.equal(extensionRunBeforePark([claimStatus(100), park()]), false)
  })
  test(`state-free park readers: supplied approval reads markers (${state})`, async () => {
    let reads = 0
    const readMarkers = () => {
      reads++
      return {
        readable: true,
        markers: operatorMarkers([operatorComment(approveMarker(HEAD, ['partial-build']))]),
      }
    }
    const w = world({ statuses: [] })
    const r = await approval({ pr: 7, repo: REPO, status: park(), readMarkers }, deps(w))
    assert.equal(reads, 1)
    assert.equal(r.park, 'partial-build')
    assert.equal(r.approval, 'policy-park-approved')
  })
  test(`state-free park readers: approval holds the standing park (${state})`, async () => {
    const w = world({ statuses: [park(), receipt()] })
    const r = await approve({ pr: 7, repo: REPO, head: HEAD, waives: 'partial-build' }, deps(w))
    assert.equal(r.approved, true)
    assert.equal(r.waives, 'partial-build')
  })
  test(`state-free park readers: discovery never retries a parked head (${state})`, () => {
    for (const age of [0, MERGE_RETRY_AFTER_MS + 1])
      assert.deepEqual(classifyHeadStatus({ ...park(), updatedAt: iso(age) }, NOW), {
        claim: 'none',
        parked: 'parked',
      })
    assert.deepEqual(
      classifyHeadStatus({ state: 'success', description: 'verified', updatedAt: iso(0) }, NOW),
      { skip: 'verified' },
    )
  })
  test(`state-free park readers: merge refuses the park before any merge command (${state})`, async () => {
    const w = world({ statuses: [park(), receipt()] })
    const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
    assert.deepEqual([r.merged, r.verdict, r.reason], [false, 'wait', 'not-verified'])
    assert.equal(
      w.calls.some((c) => c.command === 'boss' && c.args[0] === 'merge'),
      false,
    )
  })
}

test('merge refuses a success that is not an exact verify pass', async () => {
  const w = world({
    statuses: [{ ...verified()[0], description: 'hand-posted success' }, receipt()],
  })
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
  assert.equal(r.reason, 'not-verified')
  assert.equal(
    w.calls.some((c) => c.command === 'boss' && c.args[0] === 'merge'),
    false,
  )
})

test('accepted finding is omitted while unaccepted blockers still block', () => {
  const finding = {
    verified: true,
    introduced: true,
    severity: 'P1',
    file: 'a.mjs',
    line: 2,
    title: 'unsafe',
    evidence: 'proof',
  }
  const first = decideVerdict(greenFacts({ reviewFindings: [finding] }))
  const id = first.blockers[0].id
  const accepted = new Map([[id, { ticket: 'TASK-7' }]])
  const pass = decideVerdict(greenFacts({ reviewFindings: [finding], accepted }))
  assert.equal(pass.verdict, 'pass')
  assert.deepEqual(pass.accepted, [{ id, ticket: 'TASK-7' }])
  const blocked = decideVerdict(
    greenFacts({ reviewFindings: [finding], accepted, eligibilityReasons: ['merge-state-dirty'] }),
  )
  assert.deepEqual(
    blocked.blockers.map((b) => b.id),
    ['conflict'],
  )
  assert.equal(
    decideVerdict(
      greenFacts({
        eligibilityReasons: ['merge-state-dirty'],
        accepted: new Map([['conflict', { ticket: 'TASK-8' }]]),
      }),
    ).verdict,
    'blocked',
  )
})

test('blocked status re-admits only a newer acceptance with a readable status timestamp', () => {
  const status = {
    state: 'failure',
    description: 'blocked: 1 P1',
    updatedAt: '2026-10-01T00:00:00Z',
  }
  assert.deepEqual(classifyApproval({ status, accepted: Date.parse('2026-10-02T00:00:00Z') }), {
    approval: 'reverify',
    via: 'blocker-accepted',
  })
  for (const changed of [
    { ...status, updatedAt: 'invalid' },
    { ...status, updatedAt: '2026-10-03T00:00:00Z' },
    { ...status, description: 'defect: 1 finding(s)' },
  ])
    assert.deepEqual(
      classifyApproval({ status: changed, accepted: Date.parse('2026-10-02T00:00:00Z') }),
      { approval: 'none' },
    )
})

test('pass records one accepted-note per head and leaves an identical note current', async () => {
  const marker = `<!-- boss-accept head=${HEAD} blocker=review:012345abcdef ticket=TASK-7 -->`
  const w = world({ comments: [operatorComment(marker)] })
  const first = await post({ pr: 7, head: HEAD, verdict: 'pass', repo: REPO }, deps(w))
  assert.equal(first.acceptedNote, 'posted')
  const notes = () => w.comments.filter((c) => c.body.includes('<!-- boss-accepted-note head='))
  assert.equal(notes().length, 1)
  assert.match(notes()[0].body, /TASK-7/)
  const second = await post({ pr: 7, head: HEAD, verdict: 'pass', repo: REPO }, deps(w))
  assert.equal(second.acceptedNote, 'current')
  assert.equal(notes().length, 1)
  const plain = await post({ pr: 7, head: HEAD, verdict: 'pass', repo: REPO }, deps(world()))
  assert.equal(plain.acceptedNote, undefined)
})

test('judge applies writer acceptance on its pinned head and candidates re-admit a newly accepted blocked head @sessions.AC156', async () => {
  const report = standingReport([p2Review])
  const before = await judge({ pr: 7, repo: REPO }, deps(world({ comments: [report] })))
  const id = before.blockers[0].id
  const accepted = (head) =>
    operatorComment(`<!-- boss-accept head=${head} blocker=${id} ticket=TASK-7 -->`, {
      msAgo: 1000,
    })
  assert.equal(
    (await judge({ pr: 7, repo: REPO }, deps(world({ comments: [report, accepted(HEAD)] }))))
      .verdict,
    'pass',
  )
  assert.equal(
    (await judge({ pr: 7, repo: REPO }, deps(world({ comments: [report, accepted(OTHER)] }))))
      .verdict,
    'resolution-required',
  )
  const fixture = (comments) =>
    candidateWorld({
      statuses: { [SHA_OF(1)]: verifyStatus('failure', 'blocked: 1 P2', 120000) },
      comments,
    })
  const closed = await candidates({ repo: REPO }, candDeps(fixture({ 1: [] })))
  assert.equal(closed.candidates.length, 0)
  const opened = await candidates({ repo: REPO }, candDeps(fixture({ 1: [accepted(SHA_OF(1))] })))
  assert.equal(opened.candidates.length, 1)
  assert.equal(opened.candidates[0].approval, 'reverify')
})

test('candidates: only classed PRs carrying the configured repair label opt into repair', async () => {
  for (const repair of [undefined, 'allow-repair']) {
    const label = repair ?? 'boss-repair'
    const config = admissionConfig({
      human: { admit: true },
      bot: { admit: true },
      ...(repair ? { labels: { repair } } : {}),
    })
    const w = candidateWorld({
      tickets: [{ identifier: 'BOS-1', labels: ['agent-build'], attachments: [] }],
      prs: [
        { ...ticketedPr(1, 'BOS-1'), labels: [label] },
        { ...cronPr(2), labels: [label] },
        handPr(3, { labels: [label.toUpperCase()] }),
        handPr(4),
        handPr(5, { author: dependabot, labels: [label] }),
        handPr(6, { labels: ['unrelated', ...(repair ? ['boss-repair'] : [])] }),
      ],
      sessions: [{ id: 's2', pr_url: 'https://github.com/o/r/pull/2' }],
    })
    const result = await candidates({ repo: REPO }, candDeps(w, config))
    assert.deepEqual(
      result.candidates.map((c) => [c.pr, c.class, c.repairOptIn]),
      [
        [1, undefined, undefined],
        [2, undefined, undefined],
        [3, 'human', true],
        [4, 'human', undefined],
        [5, 'bot', true],
        [6, 'human', undefined],
      ],
    )
    for (const candidate of result.candidates.filter((c) => c.repairOptIn !== true))
      assert.equal(Object.hasOwn(candidate, 'repairOptIn'), false)
  }
})

for (const verdict of ['blocked', 'defect']) {
  test(`post ${verdict}: verify-only parks a human send-back and preserves its author notification`, async () => {
    const dir = tmp()
    try {
      const blockerFile = {
        version: 1,
        pr: 7,
        head: HEAD,
        blockers: decideVerdict(greenFacts({ reviewFindings: [{ ...p2Review, verified: true }] }))
          .blockers,
      }
      const evidence =
        verdict === 'blocked'
          ? { blockers: jsonFile(dir, 'blockers.json', blockerFile) }
          : { findings: findingsFile(dir) }
      for (const verifyOnly of [true, false]) {
        const w = ticketlessWorld({
          pr: {
            body: 'Hand-written refactor.',
            headRefName: 'feature/x',
            author: { login: 'alice', __typename: 'User' },
          },
          show: { repo_can_auto_repair: true, is_verify_only: verifyOnly },
        })
        const adapter = fakeAdapter({ tickets: [] })
        const loadConfig = workingTreeAdmits({ human: { admit: true } })
        const result = await post(
          { pr: 7, head: HEAD, verdict, repo: REPO, ...evidence },
          deps(w, { adapter, loadConfig }),
        )
        assert.equal(result.posted, true)
        assert.deepEqual(adapter.writeCalls(), [])
        if (verifyOnly) assert.deepEqual([result.trackerWrites, result.why], ['none', 'no-ticket'])
        const body = w.comments[0].body
        assert.ok(body.startsWith('@alice\n\n'), body)
        if (verdict === 'blocked') {
          assert.deepEqual(parseBlockerTrailer(body), blockerFile)
          assert.ok(body.endsWith(encodeBlockerTrailer(blockerFile)))
        }
        assert.deepEqual(w.statusPosts(), [
          {
            state: 'failure',
            description: `${verdict}: ${verdict === 'blocked' ? '1 P2' : '1 finding(s)'}${verifyOnly ? ', needs human' : ''}`,
            target: `${PR_URL}#issuecomment-99`,
          },
        ])
      }
      const boss = world({ pr: { author: { login: 'alice', __typename: 'User' } } })
      await post({ pr: 7, head: HEAD, verdict, repo: REPO, ...evidence }, deps(boss))
      assert.ok(boss.comments[0].body.startsWith('### '))
      assert.equal(boss.comments[0].body.includes('@alice'), false)
    } finally {
      rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    }
  })
}

test('decideVerdict: identical findings, red checks and conflicts block human, bot and boss tiers equally', () => {
  const facts = greenFacts({
    reviewFindings: [{ ...p2Review, verified: true }],
    ci: { settled: true, green: false, state: 'failing' },
    failedChecks: [{ name: 'integration', text: 'database unavailable' }],
    eligibilityReasons: ['merge-state-dirty'],
  })
  const decisions = [tierOf('human'), tierOf('bot'), tierOf('boss', 'auto')].map((tier) =>
    decideVerdict({ ...facts, tier }),
  )
  for (const decision of decisions) {
    assert.equal(decision.verdict, 'blocked')
    assert.deepEqual(
      decision.blockers.map((b) => b.kind),
      ['review-finding', 'check', 'conflict'],
    )
    assert.deepEqual(decision.blockers, decisions[0].blockers)
  }
})

test('admission merge authority: a human or bot pass merges on the base policy alone, never on a label', () => {
  for (const cls of ['human', 'bot']) {
    for (const merge of ['human', 'auto']) {
      for (const labelled of [false, true]) {
        const policy = verifyAdmissionPolicy(admissionConfig({ [cls]: { admit: true, merge } }))
        const pr = handPr(7, {
          author: cls === 'bot' ? dependabot : { login: 'alice', __typename: 'User' },
          labels: labelled ? ['boss-merge-on-pass'] : [],
        })
        const tier = judgeTier(pr, policy)
        const result = decideVerdict(greenFacts({ tier }))
        const auto = merge === 'auto'
        assert.equal(result.verdict, auto ? 'pass' : 'human', `${cls}/${merge}/${labelled}`)
        if (!auto) assert.equal(result.reason, 'human-merge')
      }
    }
  }
})

test('admission merge authority: a fork never merges and an opt-out leaves the merge to a person', () => {
  const policy = verifyAdmissionPolicy(
    admissionConfig({
      human: { admit: true, merge: 'auto' },
      bot: { admit: true, merge: 'auto' },
      fork: { admit: true },
    }),
  )
  const person = { login: 'alice', __typename: 'User' }
  const heads = [
    handPr(7, { author: person, isCrossRepository: true }),
    handPr(7, { author: dependabot, isCrossRepository: true }),
    handPr(7, { author: person, labels: ['boss-no-verify'] }),
    handPr(7, { author: dependabot, labels: ['boss-no-verify', 'boss-merge-on-pass'] }),
  ]
  for (const pr of heads) {
    const result = decideVerdict(greenFacts({ tier: judgeTier(pr, policy) }))
    assert.equal(result.verdict, 'human')
    assert.equal(result.reason, 'human-merge')
  }
})

test('new review areas park using the base policy and their area label', async () => {
  const baseConfig = policyText({
    alwaysReview: { 'API schema': ['entity/**'] },
    noSignOff: ['**'],
  })
  const r = await judge({ pr: 1 }, deps(world({ baseConfig, diff: ['entity/hospital.go'] })))
  assert.equal(r.verdict, 'human')
  assert.equal(r.reason, 'always-human-path')
  assert.deepEqual(r.labels, ['API schema'])
  assert.deepEqual(r.policyDeprecations, [])
})
test('judge exposes legacy deprecations and noSignOff cannot quiet policy edits', async () => {
  const baseConfig = policyText({ humanReview: { ui: ['web/**'] }, noSignOff: ['**'] })
  const r = await judge({ pr: 1 }, deps(world({ baseConfig, diff: ['.boss-skills.json'] })))
  assert.equal(r.verdict, 'human')
  assert.deepEqual(r.reasons, ['human-review:asks'])
  assert.equal(r.policyDeprecations.length, 1)
  assert.match(r.policyDeprecations[0], /humanReview.*deprecated/)
  const empty = await judge({ pr: 1 }, deps(world()))
  assert.deepEqual(empty.policyDeprecations, [])
})
test('policy verb reports normalized new areas, deprecations and unmatched globs', async () => {
  const r = await main(['policy'], {
    read: () => ({ ok: true, output: 'entity/hospital.go\0', exit: 0 }),
    loadConfig: () => ({
      verifyDefaults: {
        alwaysReview: { 'API schema': ['entity/**', 'gone/**'] },
        noSignOff: ['dbt/**'],
      },
    }),
  })
  assert.equal(r.policy.review.alwaysReview[0].name, 'API schema')
  assert.deepEqual(r.policy.review.noSignOff, ['dbt/**'])
  assert.deepEqual(r.deprecations, [])
  assert.deepEqual(r.warnings, [
    { list: 'alwaysReview.API schema', glob: 'gone/**' },
    { list: 'noSignOff', glob: 'dbt/**' },
  ])
  const alias = await main(['policy'], {
    read: () => ({ ok: true, output: 'entity/hospital.go\0', exit: 0 }),
    loadConfig: () => ({ verifyDefaults: { neverReview: ['dbt/**'] } }),
  })
  assert.deepEqual(alias.policy.review.noSignOff, ['dbt/**'])
  assert.deepEqual(alias.warnings, [{ list: 'noSignOff', glob: 'dbt/**' }])
  assert.deepEqual(alias.deprecations, [
    'verifyDefaults.neverReview is deprecated: rename it to verifyDefaults.noSignOff',
  ])
})

test('cannot-assess vocabulary recognizes only the description prefix', () => {
  assert.equal(VERIFY_DESCRIPTIONS.cannotAssess, 'cannot assess:')
  assert.equal(isCannotAssess({ description: 'cannot assess: review-unreadable' }), true)
  for (const status of [null, {}, { description: 3 }, { description: 'unknown' }])
    assert.equal(isCannotAssess(status), false)
})

for (const state of ['error', 'pending', 'success', 'failure']) {
  const hold = () => ({ ...parkStatus('cannot assess: pr-unreadable', 100), state })
  test(`cannot-assess readers wait and re-judge (${state})`, () => {
    assert.deepEqual(claimState(hold()), { kind: 'waiting' })
    assert.deepEqual(classifyHeadStatus(hold(), NOW), { claim: 'waiting' })
    assert.equal(verifyGate.parkOfStatus(hold()), null)
  })
  test(`cannot-assess preserves the standing park for approval (${state})`, async () => {
    const park = parkStatus('needs human: partial-build', 1000)
    assert.deepEqual(standingPark([hold(), park]), {
      state: park.state,
      description: park.description,
    })
    const w = world({
      statuses: [hold(), park, receipt()],
      comments: [operatorComment(approveMarker(HEAD, ['partial-build']))],
    })
    const result = await approval({ pr: 7, repo: REPO }, deps(w))
    assert.equal(result.approval, 'policy-park-approved')
    assert.equal(result.waive, 'partial-build')
  })
}

test('cannot-assess error can be claimed for another verify run', async () => {
  const w = world({
    statuses: [{ ...parkStatus('cannot assess: pr-unreadable', 100), state: 'error' }, receipt()],
  })
  const result = await post({ pr: 7, head: HEAD, verdict: 'claim', repo: REPO }, deps(w))
  assert.equal(result.won, true)
  assert.equal(result.token, 'feedf00d')
  assert.deepEqual(w.statusPosts(), [
    { state: 'pending', description: 'verifying… feedf00d', target: undefined },
  ])
})

for (const state of ['error', 'pending', 'success', 'failure']) {
  test(`candidates: cannot-assess retains approval policy without a needs-human label (${state})`, async () => {
    for (const asynchronous of [false, true]) {
      for (const action of ['none', 'approve', 'no-park', 'unreadable']) {
        const sha = SHA_OF(1)
        const fingerprint = policyFingerprint({}, [], { root: TRUSTED })
        const w = candidateWorld({
          statuses: {
            [sha]: verifyNodes(
              [state, 'cannot assess: review-unreadable', 100],
              ...(action === 'no-park' ? [] : [['pending', 'needs human: partial-build', 1000]]),
            ),
          },
          statusFails: action === 'unreadable' ? [sha] : [],
          comments: {
            1: [
              operatorComment(policyMarker(sha, fingerprint)),
              ...(action === 'approve'
                ? [operatorComment(approveMarker(sha, ['partial-build']))]
                : []),
            ],
          },
        })
        const d = candDeps(w)
        if (asynchronous) d.readAsync = async (...args) => w.read(...args)
        const result = await candidates({ repo: REPO }, d)
        const label = `${action}, async=${asynchronous}`
        if (action === 'none' || action === 'unreadable') {
          assert.deepEqual(result.candidates, [], label)
          assert.deepEqual(
            result.skipped.map((s) => s.reason),
            [action === 'none' ? 'parked' : 'unknown:status'],
            label,
          )
        } else {
          assert.equal(result.candidates.length, 1, label)
          const [candidate] = result.candidates
          assert.equal(candidate.claim, 'waiting', label)
          assert.equal(
            candidate.approval,
            action === 'approve' ? 'policy-park-approved' : undefined,
            label,
          )
          assert.equal(candidate.rejudge, undefined, label)
        }
        assert.equal(w.statusReads().length, 1, label)
      }
    }
  })
}

test('candidates: cannot-assess re-judges a standing park under changed policy', async () => {
  const w = sweepWorld({
    statuses: [
      { ...parkStatus('cannot assess: review-unreadable', 100), state: 'error' },
      parkStatus('needs human: human-review:security'),
      receipt(),
    ],
    baseConfig: policyText({ humanReview: { security: [] } }),
    comments: [operatorComment(policyMarker(HEAD, OLD_POLICY))],
  })
  const d = sweepDeps(w)
  d.adapter.selectPlanned = async () => [
    { identifier: 'BOS-1', labels: ['agent-build'], attachments: [] },
  ]
  const result = await candidates({ repo: REPO }, d)
  assert.deepEqual(
    result.candidates.map((c) => [c.pr, c.claim, c.rejudge]),
    [[7, 'waiting', 'policy-changed']],
  )
})

// ci.required: the base tip's list holds a head whose required check did not run.
const REQUIRE_GO_TEST = JSON.stringify({ ci: { required: { checks: ['go-test'] } } })

test('judge and merge wait with ci-not-requested for a head missing a base-required check @sessions.AC223102', async () => {
  const r = await judge({ pr: 7, repo: REPO }, deps(world({ baseConfig: REQUIRE_GO_TEST })))
  assert.equal(r.verdict, 'wait')
  assert.equal(r.reason, 'ci-not-requested')
  assert.equal(r.facts.ci.reason, 'not-requested')

  const skipped = [...green, { name: 'go-test', status: 'COMPLETED', conclusion: 'SKIPPED' }]
  const s = await judge(
    { pr: 7, repo: REPO },
    deps(world({ baseConfig: REQUIRE_GO_TEST, pr: { statusCheckRollup: skipped } })),
  )
  assert.equal(s.reason, 'ci-not-requested')

  const m = world({ baseConfig: REQUIRE_GO_TEST, statuses: verifyStatus('success', 'verified') })
  const merged = await merge({ pr: 7, repo: REPO, head: HEAD }, deps(m))
  assert.equal(merged.merged, false)
  assert.equal(merged.verdict, 'wait')
  assert.equal(merged.reason, 'ci-not-requested')
  assert.equal(
    m.calls.some((c) => c.command === 'boss' && c.args[0] === 'merge'),
    false,
  )
})

test('judge reads the required checks from the base tip, never the head config @sessions.AC223102', async () => {
  const ran = [...green, { name: 'go-test', status: 'COMPLETED', conclusion: 'SUCCESS' }]
  const satisfied = await judge(
    { pr: 7, repo: REPO },
    deps(world({ baseConfig: REQUIRE_GO_TEST, pr: { statusCheckRollup: ran } })),
  )
  assert.notEqual(satisfied.reason, 'ci-not-requested')
  // A head config cannot drop the base's requirement…
  const dropped = await judge(
    { pr: 7, repo: REPO },
    deps(world({ baseConfig: REQUIRE_GO_TEST }), { loadConfig: () => ({ ci: {} }) }),
  )
  assert.equal(dropped.reason, 'ci-not-requested')
  // …and a head config alone adds none.
  const headOnly = await judge(
    { pr: 7, repo: REPO },
    deps(world(), { loadConfig: () => JSON.parse(REQUIRE_GO_TEST) }),
  )
  assert.notEqual(headOnly.reason, 'ci-not-requested')
  // An exempt base requires nothing.
  const exempt = JSON.stringify({
    ci: { required: { checks: ['go-test'], exemptBases: ['main'] } },
  })
  const onExempt = await judge({ pr: 7, repo: REPO }, deps(world({ baseConfig: exempt })))
  assert.notEqual(onExempt.reason, 'ci-not-requested')
})

test('rearm arms a CI callback for a ci-not-requested wait', async () => {
  const w = world({ baseConfig: REQUIRE_GO_TEST })
  const s = sleeper()
  const r = await rearm(
    { pr: 7, chat: 'chat-1', repo: REPO, verdict: 'wait', reason: 'ci-not-requested' },
    deps(w, { sleep: s.sleep }),
  )
  assert.equal(r.waitingOn, 'ci')
  assert.equal(r.wake, 'callback')
  assert.deepEqual(s.calls, [])
})

test('an unjudged head reaches the model only after extensions and before confidence settles', () => {
  assert.equal(rawDecideVerdict(greenFacts()).verdict, 'judge-required')
  assert.equal(rawDecideVerdict(greenFacts({ extensions: [EXT] })).verdict, 'extensions-required')
  assert.equal(
    rawDecideVerdict(greenFacts({ extensions: [EXT], extensionResults: ranPass })).verdict,
    'judge-required',
  )
  assert.equal(rawDecideVerdict(greenFacts({ judgeAreas: [] })).verdict, 'pass')
  assert.equal(rawDecideVerdict(greenFacts({ waive: 'always-human-path' })).reason, 'approved')
})

test('judge additions persist through trusted per-head records and keep a standing park', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'verify-model-'))
  try {
    const w = world()
    const initial = await rawJudge({ pr: 7 }, deps(w))
    assert.equal(initial.verdict, 'judge-required')
    assert.equal(initial.judgeEnvelope.headSha, HEAD)
    const file = jsonFile(dir, 'judge.json', {
      version: 1,
      head: HEAD,
      areas: [{ label: 'Access', path: 'src/a.go', reason: 'Access checks removed' }],
    })
    const judged = await rawJudge({ pr: 7, judgeAreas: file }, deps(w))
    assert.equal(judged.verdict, 'human')
    assert.equal(judged.confidence.level, 'moderate')
    assert.deepEqual(judged.reasons, ['human-review:judge'])
    assert.ok(judged.judgeRecord)
    const posted = await post(
      {
        pr: 7,
        head: HEAD,
        verdict: 'human',
        reason: judged.reason,
        judgeRecord: judged.judgeRecord,
        dryRun: true,
      },
      deps(w),
    )
    const comment = posted.writes.find(
      (write) => write.kind === 'pr-comment' && write.body.includes('boss-judge-record'),
    )
    assert.ok(comment)
    assert.ok(comment.body.includes('src/a.go'))
    w.comments.push({
      id: 99,
      user: { login: 'operator' },
      author_association: 'MEMBER',
      created_at: iso(1),
      body: comment.body,
    })
    const recorded = await rawJudge({ pr: 7 }, deps(w))
    assert.equal(recorded.verdict, 'human')
    assert.ok(recorded.confidence.asks.some((ask) => ask.source === 'judge'))
    w.statuses[HEAD].unshift({
      context: 'boss/verify',
      state: 'success',
      description: needsHumanDescription('human-review:judge'),
      updated_at: iso(1),
    })
    const standing = await rawJudge({ pr: 7 }, deps(w))
    assert.equal(standing.verdict, 'human')
    assert.equal(standing.held, true)
    const empty = jsonFile(dir, 'empty.json', { version: 1, head: HEAD, areas: [] })
    const later = await rawJudge({ pr: 7, judgeAreas: empty }, deps(w))
    assert.equal(later.verdict, 'human', 'a fresh empty pass cannot retract a recorded addition')
    const untrusted = world({ comments: [w.comments.at(-1)], permissions: { operator: 'read' } })
    assert.equal((await rawJudge({ pr: 7 }, deps(untrusted))).verdict, 'judge-required')
    w.statuses[HEAD] = w.statuses[HEAD].filter((status) => status.context !== 'boss/verify')
    approving(w, 'always-human-path')
    const approved = await rawJudge({ pr: 7 }, deps(w))
    assert.equal(approved.verdict, 'pass')
    assert.equal(approved.reason, 'approved')
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('an unusable model output parks cannot-assess; empty output passes', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'verify-model-output-'))
  try {
    const w = world()
    const file = jsonFile(dir, 'judge.json', { version: 1, head: HEAD, areas: [] })
    assert.equal((await rawJudge({ pr: 7, judgeAreas: file }, deps(w))).verdict, 'pass')
    writeFileSync(file, '{')
    const failed = await rawJudge({ pr: 7, judgeAreas: file }, deps(w))
    assert.equal(failed.confidence.level, 'cannot-assess')
    assert.equal(failed.reason, 'cannot-assess')
    await assert.rejects(
      post({ pr: 7, head: HEAD, verdict: 'pass', judgeRecord: 'W10' }, deps(w)),
      UsageError,
    )
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('judge asks count toward Low and hostile keys only produce health warnings', () => {
  const area = {
    area: 'judge:access',
    label: 'Access',
    paths: ['src/a.go'],
    defaultAsk: 'always',
    source: 'judge',
    reason: 'Checks removed',
  }
  const result = rawDecideVerdict(
    greenFacts({
      judgeAreas: [area],
      judgeHealth: ['judge-keys-ignored'],
      areas: ['one', 'two', 'three'].map((area) => ({ area, label: area, defaultAsk: 'always' })),
    }),
  )
  assert.equal(result.confidence.level, 'low')
  assert.equal(result.confidence.asks.length, 4)
  assert.ok(result.confidence.health.includes('judge-keys-ignored'))
})

test('a judge park is never published if its durable record cannot be written', async () => {
  const w = world({ commentWritesFail: true })
  const record = Buffer.from(
    JSON.stringify([{ label: 'Access', path: 'src/a.go', reason: 'Checks removed' }]),
  ).toString('base64url')
  const result = await post(
    { pr: 7, head: HEAD, verdict: 'human', reason: 'always-human-path', judgeRecord: record },
    deps(w),
  )
  assert.equal(result.posted, false)
  assert.equal(result.reason, 'judge-record-failed')
  assert.ok(!w.statuses[HEAD].some((status) => status.context === 'boss/verify'))
})

test('missing changed-file evidence cannot persist an empty assessment or replace trusted asks', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'verify-judge-files-'))
  try {
    const file = jsonFile(dir, 'judge.json', {
      version: 1,
      head: HEAD,
      areas: [{ label: 'Access', path: 'src/a.go', reason: 'Access checks removed' }],
    })
    for (const previouslyJudged of [false, true]) {
      const w = world()
      assert.equal((await rawJudge({ pr: 7 }, deps(w))).verdict, 'judge-required')
      if (previouslyJudged) {
        const valid = await rawJudge({ pr: 7, judgeAreas: file }, deps(w))
        await post(
          {
            pr: 7,
            head: HEAD,
            verdict: 'human',
            reason: valid.reason,
            judgeRecord: valid.judgeRecord,
          },
          deps(w),
        )
      }
      w.diff = null
      const missing = await rawJudge({ pr: 7, judgeAreas: file }, deps(w))
      assert.equal(missing.verdict, 'human')
      assert.equal(missing.confidence.level, 'cannot-assess')
      assert.equal(
        missing.judgeRecord,
        undefined,
        'unknown files must never certify an empty model pass',
      )
      await post({ pr: 7, head: HEAD, verdict: 'human', reason: missing.reason }, deps(w))
      w.diff = ['src/a.go']
      const recovered = await rawJudge({ pr: 7 }, deps(w))
      assert.equal(recovered.verdict, previouslyJudged ? 'human' : 'judge-required')
      if (previouslyJudged)
        assert.ok(
          recovered.confidence.asks.some((ask) => ask.source === 'judge' && ask.label === 'Access'),
        )
    }
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})
test('judge reads local cap state and caps only matching module heads', async () => {
  const cap = {
    key: 'other:src',
    label: 'src',
    cappedAt: iso(86400000),
    escapes: [
      { original: 1, fix: 3, fixMergedAt: iso(86400000) },
      { original: 2, fix: 4, fixMergedAt: iso(2 * 86400000) },
    ],
  }
  for (const [diff, expected] of [
    [['src/a.go'], 'human'],
    [['lib/b.go'], 'pass'],
  ]) {
    const w = world({ diff })
    const read = (command, args, options) =>
      command === 'git' && args[1] === '--git-common-dir'
        ? { ok: true, output: '/fixture/git' }
        : w.read(command, args, options)
    const capFs = {
      readFileSync: () => JSON.stringify({ v: 1, repo: REPO, refreshedAt: iso(0), caps: [cap] }),
    }
    const result = await judge({ pr: 7, repo: REPO }, deps(w, { read, capFs }))
    assert.equal(result.verdict, expected)
    assert.equal(
      result.policyFingerprint,
      policyFingerprint({ merge: AUTO_HIGH }, [], { root: TRUSTED, capKeys: [cap.key] }),
    )
    assert.equal(result.confidence.level, expected === 'human' ? 'moderate' : 'high')
  }
})

test('clearing area caps invalidates quiet ticks and reconsiders cap-only standing parks', async () => {
  const cap = {
    key: 'other:src',
    label: 'src',
    cappedAt: iso(1000),
    escapes: [
      { original: 1, fix: 3, fixMergedAt: iso(1000) },
      { original: 2, fix: 4, fixMergedAt: iso(1000) },
    ],
  }
  let caps = [cap]
  let refreshedAt = iso(0)
  const capFs = { readFileSync: () => JSON.stringify({ v: 1, repo: REPO, refreshedAt, caps }) }
  const recorded = policyFingerprint({ merge: AUTO_HIGH }, [], {
    root: TRUSTED,
    capKeys: [cap.key],
  })
  const scan = async (quietFingerprint) => {
    const w = sweepWorld({
      statuses: [parkStatus('needs human: always-human-path'), receipt()],
      comments: [operatorComment(policyMarker(HEAD, recorded))],
    })
    const d = sweepDeps(w)
    const originalRead = d.read
    d.read = (command, args, options) =>
      command === 'git' && args[1] === '--git-common-dir'
        ? { ok: true, output: '/fixture/git' }
        : originalRead(command, args, options)
    d.capFs = capFs
    return candidates({ repo: REPO, quietFingerprint }, d)
  }
  const first = await scan()
  assert.ok(first.skipped.some((skip) => skip.reason === 'parked'))
  refreshedAt = iso(100)
  assert.equal(
    (await scan(first.fingerprint)).unchanged,
    true,
    'refresh alone keeps the tick quiet',
  )
  caps = []
  const cleared = await scan(first.fingerprint)
  assert.notEqual(cleared.unchanged, true)
  assert.deepEqual(
    cleared.candidates.map((c) => [c.pr, c.rejudge]),
    [[7, 'policy-changed']],
  )
})

for (const attempt of [undefined, 1]) {
  test(`rearm owns the retry budget with caller attempt ${attempt} @sessions.AC229401`, async () => {
    const w = world({ pr: { mergeStateStatus: 'UNKNOWN' } })
    const s = sleeper()
    const io = deps(w, { sleep: s.sleep })
    const wait = {
      pr: 7,
      chat: 'chat-1',
      repo: REPO,
      verdict: 'wait',
      reason: 'merge-state-unknown',
      attempt,
    }
    for (let n = 1; n <= VERIFY_RETRY_ATTEMPTS; n++) {
      const result = await rearm(wait, io)
      assert.equal(result.wake, 'retry')
      assert.equal(result.retry.attempt, n)
    }
    const exhausted = await rearm(wait, io)
    assert.equal(exhausted.fallback, 'gate')
    assert.equal(exhausted.armed, false)
    assert.deepEqual(exhausted.writes, [])
    assert.equal(s.calls.length, VERIFY_RETRY_ATTEMPTS)
    assert.equal(w.mutating().length, 0)
    w.pr.headRefOid = OTHER
    assert.equal((await rearm(wait, io)).retry.attempt, 1)
  })
}

test('rearm fails closed before sleeping on unavailable retry state @sessions.AC229401', async () => {
  for (const retryStore of [
    { read: () => null, write: () => false },
    {
      read: () => {
        throw new Error('unreadable')
      },
      write: () => true,
    },
    {
      read: () => null,
      write: () => {
        throw new Error('unwritable')
      },
    },
  ]) {
    const s = sleeper()
    const result = await rearm(
      { pr: 7, chat: 'chat-1', repo: REPO, reason: 'merge-state-unknown' },
      deps(world(), { retryStore, sleep: s.sleep }),
    )
    assert.equal(result.fallback, 'gate')
    assert.equal(result.why, 'retry-state-unavailable')
    assert.equal(result.armed, false)
    assert.deepEqual(s.calls, [])
  }
})

test('rearm dry runs derive the attempt without spending it; higher floors shorten retries @sessions.AC229401', async () => {
  const s = sleeper()
  const io = deps(world(), { sleep: s.sleep })
  const wait = { pr: 7, chat: 'chat-1', repo: REPO, reason: 'merge-state-unknown' }
  assert.equal((await rearm({ ...wait, attempt: 2 }, io)).retry.attempt, 2)
  for (let n = 0; n < 2; n++)
    assert.equal((await rearm({ ...wait, dryRun: true }, io)).retry.attempt, 3)
  assert.equal((await rearm(wait, io)).retry.attempt, 3)
  assert.equal((await rearm(wait, io)).fallback, 'gate')
  assert.equal(s.calls.length, 2)
})

test('callback and closed waits never touch retry state @sessions.AC229401', async () => {
  const retryStore = {
    read: () => assert.fail('retry read'),
    write: () => assert.fail('retry write'),
  }
  for (const [reason, pr, extra] of [
    ['ci-not-green-on-head', { statusCheckRollup: red }, { headRuns: redRuns }],
    ['merge-state-dirty', { mergeStateStatus: 'DIRTY' }, {}],
    ['pr-draft', { isDraft: true }, {}],
    ['pr-not-open', { state: 'CLOSED' }, {}],
  ]) {
    const result = await rearm(
      { pr: 7, chat: 'chat-1', repo: REPO, reason },
      deps(world({ pr, ...extra }), { retryStore }),
    )
    assert.equal(result.wake, reason === 'pr-not-open' ? 'none' : 'callback')
  }
})

test('unreadable PR reads share a budget and a stale floor above one cannot reset it @sessions.AC229401', async () => {
  const w = world()
  w.pr = null
  const s = sleeper()
  const io = deps(w, { sleep: s.sleep })
  const wait = { pr: 7, chat: 'chat-1', repo: REPO, attempt: 2 }
  assert.equal((await rearm(wait, io)).retry.attempt, 2)
  assert.equal((await rearm(wait, io)).retry.attempt, 3)
  assert.equal((await rearm(wait, io)).fallback, 'gate')
  assert.equal(s.calls.length, 2)
})

test('an interrupted sleep still spends its retry @sessions.AC229401', async () => {
  const io = deps(world(), {
    sleep: () => {
      throw new Error('interrupted')
    },
  })
  const wait = { pr: 7, chat: 'chat-1', repo: REPO, reason: 'merge-state-unknown' }
  await assert.rejects(rearm(wait, io), /interrupted/)
  const resumed = await rearm({ ...wait, dryRun: true }, io)
  assert.equal(resumed.retry.attempt, 2)
})

test('split judge waivers preserve the legacy umbrella without waiving protected paths', () => {
  const area = {
    area: 'judge:access',
    label: 'Access',
    paths: ['src/a.go'],
    defaultAsk: 'always',
    source: 'judge',
    reason: 'Checks removed',
  }
  assert.deepEqual(rawDecideVerdict(greenFacts({ judgeAreas: [area] })).reasons, [
    'human-review:judge',
  ])
  assert.equal(
    rawDecideVerdict(greenFacts({ judgeAreas: [area], waive: 'always-human-path' })).verdict,
    'pass',
  )
  assert.deepEqual(
    rawDecideVerdict(
      greenFacts({
        judgeAreas: [],
        areas: [
          { area: 'config:Protected', label: 'Protected', defaultAsk: 'always', source: 'config' },
        ],
        review: { alwaysReview: [{ name: 'Protected', parkCode: 'always-human-path' }] },
        waive: 'human-review:judge',
      }),
    ).reasons,
    ['always-human-path'],
  )
})

test('noSignOff suppresses four persisted judge asks without lowering confidence', async () => {
  const record = Buffer.from(
    JSON.stringify(
      ['One', 'Two', 'Three', 'Four'].map((label) => ({
        label,
        path: 'docs/x.md',
        reason: 'Review docs',
      })),
    ),
  ).toString('base64url')
  const w = world({
    baseConfig: policyText({ noSignOff: ['docs/**'] }),
    diff: ['docs/x.md'],
    comments: [
      {
        id: 1,
        user: { login: 'operator' },
        author_association: 'MEMBER',
        created_at: iso(1),
        body: `<!-- boss-judge-record head=${HEAD} areas=${record} -->`,
      },
    ],
  })
  const result = await rawJudge({ pr: 7 }, deps(w))
  assert.equal(result.verdict, 'pass')
  assert.equal(result.confidence.level, 'high')
  assert.deepEqual(result.confidence.asks, [])
  assert.equal(result.judgeNotes.length, 4)
  assert.deepEqual(result.judgeNotes[0], { label: 'One', path: 'docs/x.md', reason: 'Review docs' })
  assert.deepEqual(
    result.facts.areas.map((a) => [a.area, a.defaultAsk, a.paths]),
    [['no-sign-off', 'never', ['docs/x.md']]],
  )
})

test('a dbt-only diff under noSignOff passes high with the judge finding as a note', async () => {
  const noSignOff = ['services/dbt/**']
  const record = encodeJudgeRecord([
    {
      area: 'model-a',
      label: 'Model A',
      paths: ['services/dbt/models/a.sql'],
      defaultAsk: 'always',
      source: 'judge',
      reason: 'Drops a column the dashboard reads',
    },
  ])
  const judgeComment = {
    id: 1,
    user: { login: 'operator' },
    author_association: 'MEMBER',
    created_at: iso(1),
    body: `<!-- boss-judge-record head=${HEAD} areas=${record} -->`,
  }
  for (const key of ['noSignOff', 'neverReview']) {
    const w = world({
      baseConfig: policyText({ [key]: noSignOff }),
      diff: ['services/dbt/models/a.sql'],
      comments: [judgeComment],
    })
    const result = await rawJudge({ pr: 7 }, deps(w))
    assert.equal(result.verdict, 'pass', key)
    assert.equal(result.confidence.level, 'high', key)
    assert.deepEqual(result.confidence.asks, [], key)
    assert.deepEqual(result.judgeNotes, [
      {
        label: 'Model A',
        path: 'services/dbt/models/a.sql',
        reason: 'Drops a column the dashboard reads',
      },
    ])
    assert.ok(
      result.facts.areas.some((a) => a.area === 'no-sign-off'),
      key,
    )
    assert.deepEqual(
      result.policyDeprecations,
      key === 'neverReview'
        ? ['verifyDefaults.neverReview is deprecated: rename it to verifyDefaults.noSignOff']
        : [],
    )
  }
  const asked = await rawJudge(
    { pr: 7 },
    deps(
      world({
        baseConfig: policyText({}),
        diff: ['services/dbt/models/a.sql'],
        comments: [judgeComment],
      }),
    ),
  )
  assert.equal(asked.verdict, 'human')
  assert.equal(asked.judgeNotes, undefined)
})

test('a judge file naming only noSignOff paths records them and does not park', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'verify-no-signoff-'))
  try {
    const w = world({
      baseConfig: policyText({ noSignOff: ['docs/**'] }),
      diff: ['docs/x.md'],
    })
    const file = jsonFile(dir, 'judge.json', {
      version: 1,
      head: HEAD,
      areas: [{ label: 'Docs drift', path: 'docs/x.md', reason: 'Stale example' }],
    })
    const judged = await rawJudge({ pr: 7, judgeAreas: file }, deps(w))
    assert.notEqual(judged.verdict, 'human')
    assert.deepEqual(judged.confidence.asks, [])
    assert.deepEqual(judged.judgeNotes, [
      { label: 'Docs drift', path: 'docs/x.md', reason: 'Stale example' },
    ])
    // A record rides only a human verdict (it is posted with the park), so a pass carries none.
    assert.equal(judged.judgeRecord, undefined)
    // When another finding parks the head, the persisted record keeps the noted finding too.
    const mixed = world({
      baseConfig: policyText({ noSignOff: ['docs/**'] }),
      diff: ['docs/x.md', 'src/a.go'],
    })
    const both = jsonFile(dir, 'both.json', {
      version: 1,
      head: HEAD,
      areas: [
        { label: 'Docs drift', path: 'docs/x.md', reason: 'Stale example' },
        { label: 'Access', path: 'src/a.go', reason: 'Access checks removed' },
      ],
    })
    const parked = await rawJudge({ pr: 7, judgeAreas: both }, deps(mixed))
    assert.equal(parked.verdict, 'human')
    assert.deepEqual(parked.reasons, ['human-review:judge'])
    assert.deepEqual(parked.labels, ['Access'])
    assert.deepEqual(parked.judgeNotes, [
      { label: 'Docs drift', path: 'docs/x.md', reason: 'Stale example' },
    ])
    assert.deepEqual(parseJudgeRecord(parked.judgeRecord), [
      { label: 'Docs drift', path: 'docs/x.md', reason: 'Stale example' },
      { label: 'Access', path: 'src/a.go', reason: 'Access checks removed' },
    ])
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('post publishes broad computed-code sets without losing their approval codes', async () => {
  const w = world()
  const codes = [
    'human-review:database',
    'human-review:security',
    'human-review:ui',
    'human-review:judge',
    'human-review:api-contract',
    'human-review:infra',
    'human-review:asks',
  ]
  const description = needsHumanDescription(codes.join(','), 'low: many areas')
  assert.ok(description.length <= DESCRIPTION_LIMIT)
  assert.deepEqual(parseParkDescription(description).codes, codes)
  const result = await post(
    { pr: 7, head: HEAD, verdict: 'human', reason: codes.join(','), repo: REPO },
    deps(w),
  )
  assert.equal(result.posted, true)
  assert.deepEqual(parseParkDescription(w.statusPosts()[0].description).codes, codes)
  const approved = approving(world(), codes.join(','))
  approved.statuses[HEAD][0].description = description
  const verdict = await judge({ pr: 7, repo: REPO, waive: codes.join(',') }, deps(approved))
  assert.equal(verdict.verdict, 'pass')
  assert.equal(verdict.reason, 'approved')
  assert.equal(parseHumanReasonList('+unknown'), null)
  assert.equal(parseHumanReasonList('+always-human-path'), null)
})

test('judge publishes tree facts and excludes proven dbt models from database asks', async () => {
  const model = 'warehouse/models/x.sql'
  const facts = {
    dbtRoots: ['warehouse'],
    policySurfaceHit: false,
    areas: [
      {
        area: 'other',
        label: 'Other changes',
        paths: [model],
        defaultAsk: 'never',
        source: 'builtin',
      },
    ],
  }
  const result = await judge(
    { pr: 7, repo: REPO },
    deps(world({ diff: [model] }), { treeAreaFacts: () => facts }),
  )
  assert.equal(result.verdict, 'pass')
  assert.ok(!(result.reasons ?? []).includes('human-review:database'))
  assert.ok(!result.facts.areas.some((area) => area.area === 'migrations'))
  const api = {
    area: 'api-contract',
    label: 'API contract',
    paths: ['schema.gql'],
    defaultAsk: 'always',
    source: 'builtin',
    change: 'additive',
    changeReasons: ['Query.field added'],
  }
  const changed = await judge(
    { pr: 7, repo: REPO },
    deps(world({ diff: ['schema.gql'] }), {
      treeAreaFacts: () => ({ ...facts, dbtRoots: [], areas: [api] }),
    }),
  )
  assert.equal(changed.verdict, 'human')
  assert.equal(changed.facts.areas[0].change, 'additive')
  assert.deepEqual(changed.facts.areas[0].changeReasons, ['Query.field added'])
  assert.equal(changed.facts.areas[0].defaultAsk, 'always')
})

test('recording proof survives the extension record and approval re-judge', () => {
  const recording = {
    ...passResult,
    evidence: [{ kind: 'recording', ref: 'https://example.test/video' }],
  }
  const facts = greenFacts({
    judgeAreas: [],
    changedPaths: ['src/Button.tsx'],
    areas: [{ area: 'ui', label: 'UI', defaultAsk: 'unless-proven' }],
    extensions: [EXT],
    extensionResults: [{ extension: EXT.name, result: recording }],
  })
  assert.equal(decideVerdict(facts).verdict, 'pass')
  const agg = aggregateExtensions(facts.extensionResults, [EXT])
  const record = extensionRecord(agg)
  assert.equal(record, `${EXT.name}:recorded`)
  const parsed = parseExtensionRecord(record)
  assert.equal(parsed[0].outcome, 'recorded')
  const reused = decideVerdict({
    ...facts,
    extensionResults: undefined,
    extensionRecord: parsed,
    waive: ['human-review:security'],
  })
  assert.equal(reused.verdict, 'pass')
  assert.equal(reused.extensions.outcomes[0].recorded, true)
  assert.equal(
    decideVerdict({
      ...facts,
      extensionResults: [{ extension: EXT.name, result: passResult }],
    }).reasons.includes('human-review:ui'),
    true,
  )
})

test('partial coverage remains a clean review for the verify judge', () => {
  const body = '## Review coverage\n\npartial: security (thread limit)\n'
  assert.equal(cleanReviewBody(body), true)
  assert.equal(cleanReviewBody(`${body}\n## Review findings\n- [ ] real defect`), false)
})

test('judge infers missing packages for tree extensions without ever installing', async () => {
  const dir = tmp()
  const root = join(dir, 'base')
  mkdirSync(root)
  writeFileSync(join(root, 'pnpm-lock.yaml'), '')
  const results = join(dir, 'results.json')
  const ext = {
    name: 'package-check',
    dir: join(root, '.claude/skills/package-check'),
    optional: true,
  }
  writeFileSync(results, JSON.stringify([{ extension: ext.name, optional: true, crashed: true }]))
  const spawns = []
  const injected = (extension) =>
    deps(world(), {
      trustedTree: () => ({ ok: true, root }),
      discover: () => ({ extensions: [extension], skipped: [] }),
      ensureTrustedDeps: () => assert.fail('judge attempted deps preparation'),
      install: () => assert.fail('judge attempted package installation'),
      spawn: (bin) => {
        spawns.push(bin)
        assert.ok(!['pnpm', 'npm'].includes(bin))
        return { status: 0, stdout: '' }
      },
    })
  try {
    const r = await judge({ pr: 7, repo: REPO, extensionResults: results }, injected(ext))
    assert.equal(r.extensions.outcomes[0].reason, 'extension-deps-missing')
    assert.ok(
      r.notes.some((note) => note.trigger === 'evidence-unknown' && note.body.includes(ext.name)),
    )
    assert.equal(
      spawns.some((bin) => ['pnpm', 'npm'].includes(bin)),
      false,
    )
    mkdirSync(root + '-deps')
    const reused = await judge({ pr: 7, repo: REPO, extensionResults: results }, injected(ext))
    assert.equal(reused.extensions.outcomes[0].reason, 'crashed')
    rmSync(root + '-deps', { recursive: true, force: true, maxRetries: 3 })
    writeFileSync(results, JSON.stringify([{ extension: ext.name, crashed: true }]))
    const required = await judge(
      { pr: 7, repo: REPO, extensionResults: results },
      injected({ ...ext, optional: false }),
    )
    assert.equal(required.extensions.outcomes[0].reason, 'extension-deps-missing')
    assert.ok(required.reason.includes('extension-failed'))
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

// ---------------------------------------------------------------------------
// A head no CI reported on: `verifyDefaults.ci.whenAbsent`.

const NO_CI = { pr: { statusCheckRollup: [] }, headRuns: [{ total_count: 0, workflow_runs: [] }] }
const isHeadPushRead = (args) =>
  args[1] === 'graphql' && args.some((a) => String(a).includes('READY_FOR_REVIEW_EVENT'))
// A world whose head was pushed `pushedMsAgo` before NOW, reached through the head-push read.
function absentCiWorld(opts = {}, pushedMsAgo = 3_600_000, make = world) {
  const w = make({ ...NO_CI, ...opts, pr: { ...NO_CI.pr, ...opts.pr } })
  const read = w.read
  w.read = (command, args, o) => {
    if (command !== 'gh' || !isHeadPushRead(args)) return read(command, args, o)
    w.calls.push({ command, args: [...args] })
    const payload = {
      data: {
        repository: {
          object: { committedDate: iso(pushedMsAgo) },
          pullRequest: { createdAt: iso(pushedMsAgo), timelineItems: { nodes: [] } },
        },
      },
    }
    return { ok: true, payload, output: JSON.stringify(payload), exit: 0 }
  }
  return w
}

test('judge parks a head with no CI once the grace has passed, after judging the rest', async () => {
  const r = await judge({ pr: 7, repo: REPO }, deps(absentCiWorld()))
  assert.equal(r.verdict, 'human')
  assert.deepEqual(r.reasons, ['ci-absent'])
  assert.equal(r.facts.ciAbsent, true)
  // The rest of judging still runs: the model judge is asked for before the park.
  const raw = await rawJudge({ pr: 7, repo: REPO }, deps(absentCiWorld()))
  assert.equal(raw.verdict, 'judge-required')
})

test('judge keeps waiting on a head with no CI inside the grace, under whenAbsent wait, or on an unreadable push time', async () => {
  const withinGrace = await judge({ pr: 7, repo: REPO }, deps(absentCiWorld({}, 5 * 60_000)))
  assert.deepEqual([withinGrace.verdict, withinGrace.reason], ['wait', 'ci-not-green-on-head'])
  const shortGrace = policyText({ ci: { absentGraceMinutes: 1 } })
  const parked = await judge(
    { pr: 7, repo: REPO },
    deps(absentCiWorld({ baseConfig: shortGrace }, 5 * 60_000)),
  )
  assert.deepEqual(parked.reasons, ['ci-absent'])
  const waits = policyText({ ci: { whenAbsent: 'wait' } })
  const w = absentCiWorld({ baseConfig: waits })
  const waited = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.deepEqual([waited.verdict, waited.reason], ['wait', 'ci-not-green-on-head'])
  assert.equal(w.calls.filter((c) => isHeadPushRead(c.args)).length, 0)
  const unreadable = await judge({ pr: 7, repo: REPO }, deps(world(NO_CI)))
  assert.deepEqual([unreadable.verdict, unreadable.reason], ['wait', 'ci-not-green-on-head'])
})

test('judge never parks ci-absent while the base requires checks', async () => {
  const required = JSON.stringify({
    verifyDefaults: { merge: AUTO_HIGH },
    ci: { required: { checks: ['go-test'] } },
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(absentCiWorld({ baseConfig: required })))
  assert.equal(r.verdict, 'wait')
})

test('no approval lifts ci-absent, so verify never passes or merges a head with no CI', async () => {
  const w = approving(absentCiWorld(), 'ci-absent')
  const r = await judge({ pr: 7, repo: REPO, waive: 'ci-absent' }, deps(w))
  assert.equal(r.verdict, 'human')
  assert.deepEqual(r.reasons, ['ci-absent'])
  const facts = greenFacts({ ci: { settled: true, green: false, absent: true } })
  for (const waive of [undefined, 'ci-absent'])
    assert.equal(decideVerdict({ ...facts, waive }).reason, 'ci-absent')
  assert.equal(decideVerdict(greenFacts({ ci: { settled: true, green: false } })).verdict, 'wait')
  const park = { context: 'boss/verify', state: 'pending', description: 'needs human: ci-absent' }
  const operator = { decision: 'approved', covers: 'ci-absent' }
  assert.equal(classifyApproval({ status: park, operator }).approval, 'none')
  assert.equal(classifyApproval({ status: park, reviewDecision: 'APPROVED' }).approval, 'none')
})

test('a head that later gains CI is judged as usual', async () => {
  const r = await judge(
    { pr: 7, repo: REPO },
    deps(absentCiWorld({ pr: { statusCheckRollup: green } })),
  )
  assert.equal(r.verdict, 'pass')
})

test('candidates admit a no-CI head after the grace and re-judge its park once CI reports', async () => {
  const late = absentCiWorld({ statuses: [receipt()] }, 3_600_000, sweepWorld)
  const found = await candidates({ repo: REPO }, sweepDeps(late))
  assert.deepEqual(
    found.candidates.map((c) => c.pr),
    [7],
  )
  const early = absentCiWorld({ statuses: [receipt()] }, 60_000, sweepWorld)
  const held = await candidates({ repo: REPO }, sweepDeps(early))
  assert.deepEqual(held.candidates, [])
  assert.deepEqual(
    held.skipped.map((s) => [s.pr, s.reason]),
    [[7, 'unknown:ci']],
  )
  const d = sweepDeps(late)
  const j = await judged(late, d)
  assert.deepEqual(j.reasons, ['ci-absent'])
  assert.equal((await parkPost(j, d)).posted, true)
  const kept = await candidates({ repo: REPO }, d)
  assert.deepEqual(kept.candidates, [])
  late.pr.statusCheckRollup = green
  const rejudged = await candidates({ repo: REPO }, d)
  assert.equal(rejudged.candidates[0]?.rejudge, 'ci-arrived')
  assert.equal((await judged(late, d)).verdict, 'pass')
})

test('judge parks a no-CI head whose earlier head ran Actions checks, as the candidate scan admits it', async () => {
  const earlier = { priorHead: priorPayload([priorCommit([priorAction])]) }
  const r = await judge({ pr: 7, repo: REPO }, deps(absentCiWorld(earlier)))
  assert.equal(r.verdict, 'human')
  assert.deepEqual(r.reasons, ['ci-absent'])
  const early = await judge({ pr: 7, repo: REPO }, deps(absentCiWorld(earlier, 5 * 60_000)))
  assert.deepEqual([early.verdict, early.reason], ['wait', 'ci-absent-gate'])
  const late = absentCiWorld({ ...earlier, statuses: [receipt()] }, 3_600_000, sweepWorld)
  const d = sweepDeps(late)
  assert.deepEqual(
    (await candidates({ repo: REPO }, d)).candidates.map((c) => c.pr),
    [7],
  )
  assert.deepEqual((await judged(late, d)).reasons, ['ci-absent'])
  const queued = { ...NO_CI.headRuns[0], total_count: 1 }
  queued.workflow_runs = [{ id: 1, name: 'CI', status: 'queued', conclusion: null, head_sha: HEAD }]
  const pending = await judge(
    { pr: 7, repo: REPO },
    deps(absentCiWorld({ ...earlier, headRuns: [queued] })),
  )
  assert.equal(pending.verdict, 'wait')
})

// A ruleset that requires a code-owner approval reports every unapproved PR as BLOCKED, with CI green
// and `mergeable: MERGEABLE`.
const reviewBlocked = (pr = {}, extra = {}) =>
  world({ ...extra, pr: { mergeStateStatus: 'BLOCKED', reviewDecision: 'REVIEW_REQUIRED', ...pr } })

test('judge judges a head GitHub blocks only for a required review and parks it for an approval', async () => {
  const w = reviewBlocked()
  const r = await judge({ pr: 7, repo: REPO }, deps(w))
  assert.deepEqual([r.verdict, r.reasons], ['human', ['approval-required']])
  assert.equal(w.calls.filter(isPrFilesRead).length, 1, 'the head was judged, not waited on')
  assert.equal(w.mutating().length, 0)
  // Once GitHub records the approval, the waived head passes and merge's own clean-state rule decides.
  const approved = world({ pr: { reviewDecision: 'APPROVED' } })
  const waived = await judge({ pr: 7, repo: REPO, waive: 'approval-required' }, deps(approved))
  assert.equal(waived.verdict, 'pass')
})

test('judge waits on a BLOCKED head whose block a review cannot explain', async () => {
  const cases = {
    approved: reviewBlocked({ reviewDecision: 'APPROVED' }),
    'no review rule': reviewBlocked({ reviewDecision: '' }),
  }
  for (const [name, w] of Object.entries(cases)) {
    const r = await judge({ pr: 7, repo: REPO }, deps(w))
    assert.deepEqual([r.verdict, r.reason], ['wait', 'merge-state-blocked'], name)
  }
  // A required check that is not CI is still a rollup context, so it waits as CI before merge state.
  const pending = reviewBlocked({
    statusCheckRollup: [...green, { context: 'compliance/sign-off', state: 'PENDING' }],
  })
  const r = await judge({ pr: 7, repo: REPO }, deps(pending))
  assert.deepEqual([r.verdict, r.reason], ['wait', 'ci-not-settled'])
  for (const state of ['UNKNOWN', 'BEHIND']) {
    const r = await judge({ pr: 7, repo: REPO }, deps(reviewBlocked({ mergeStateStatus: state })))
    assert.deepEqual([r.verdict, r.reason], ['wait', `merge-state-${state.toLowerCase()}`], state)
  }
})

test('merge never merges a verified head GitHub blocks for a required review', async () => {
  const w = reviewBlocked({}, { statuses: verified() })
  const r = await merge({ pr: 7, head: HEAD, repo: REPO }, deps(w))
  assert.deepEqual([r.merged, r.verdict, r.reasons], [false, 'wait', ['merge-state-blocked']])
  assert.deepEqual(w.mutating(), [])
})

// A trial session (`--verify-only --policy-ref`) whose trial branch serves the base config.
const TRIAL_SHA = '1'.repeat(40)
function trialDeps(w) {
  const d = deps(w, { sessionId: 'sess-trial', runDir: null })
  const read = d.read
  d.read = (command, args, ...rest) => {
    if (command === 'boss' && args[0] === 'show') {
      const payload = { session: { is_verify_only: true, policy_ref: 'config/trial' } }
      return { ok: true, exit: 0, payload, output: JSON.stringify(payload) }
    }
    if (command === 'git' && args[0] === 'ls-remote')
      return { ok: true, exit: 0, output: `${TRIAL_SHA}\trefs/heads/config/trial\n` }
    const swapped = args.map((a) => (typeof a === 'string' ? a.replaceAll(TRIAL_SHA, BASE) : a))
    return read(command, swapped, ...rest)
  }
  return d
}

test('a trial session judges a head GitHub blocks or holds behind its base, since it never merges', async () => {
  for (const pr of [
    { mergeStateStatus: 'BLOCKED', reviewDecision: '' },
    { mergeStateStatus: 'BEHIND' },
    {},
  ]) {
    const r = await judge({ pr: 7, repo: REPO }, trialDeps(world({ pr })))
    assert.deepEqual([r.verdict, r.reason, r.trialOf?.verdict], ['human', 'trial-policy', 'pass'])
  }
  const unknown = await judge(
    { pr: 7, repo: REPO },
    trialDeps(world({ pr: { mergeStateStatus: 'UNKNOWN' } })),
  )
  assert.deepEqual([unknown.verdict, unknown.reason], ['wait', 'merge-state-unknown'])
})

const CONFLICT_DEFERRED_NOTE = {
  trigger: 'conflict-deferred',
  body: 'the head conflicts with its base; it is rebased once after approval',
}

test('judge holds an unapproved standing park when re-judge finds only a base conflict, and post writes no new status', async (t) => {
  const dir = tmp()
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5 }))
  const securityPolicy = policyText({ humanReview: { security: ['src/auth/**'] } })
  const makeConflictedPark = async ({ withConfidence }) => {
    const w = sweepWorld({
      statuses: [receipt()],
      baseConfig: securityPolicy,
      diff: ['src/auth/login.go'],
    })
    const d = sweepDeps(w)
    const initial = await judged(w, d)
    assert.deepEqual([initial.verdict, initial.reason], ['human', 'human-review:security'])
    const initialPost = withConfidence
      ? await post(
          {
            pr: 7,
            head: initial.headSha,
            verdict: 'human',
            reason: initial.reason,
            policy: initial.policyFingerprint,
            confidence: jsonFile(dir, 'initial-confidence.json', initial.confidence),
            repo: REPO,
          },
          d,
        )
      : await parkPost(initial, d)
    assert.equal(initialPost.posted, true)
    const statusesBefore = [...w.statuses[HEAD]]
    const postsBefore = w.statusPosts().length

    w.pr.mergeStateStatus = 'DIRTY'
    w.pr.mergeable = 'CONFLICTING'
    const held = await judged(w, d)
    assert.deepEqual(
      [held.verdict, held.reason, held.reasons, held.held],
      ['human', 'human-review:security', ['human-review:security'], true],
    )
    assert.deepEqual(held.notes, [CONFLICT_DEFERRED_NOTE])
    assert.deepEqual(held.confidence, initial.confidence)
    assert.equal(held.label, initial.label)
    assert.deepEqual(held.labels, initial.labels)

    const repost = withConfidence
      ? await post(
          {
            pr: 7,
            head: held.headSha,
            verdict: 'human',
            reason: held.reason,
            policy: held.policyFingerprint,
            confidence: jsonFile(dir, 'held-confidence.json', held.confidence),
            repo: REPO,
          },
          d,
        )
      : await parkPost(held, d)
    assert.deepEqual([repost.posted, repost.skipped], [false, 'already-posted'])
    assert.equal(w.statusPosts().length, postsBefore)
    assert.deepEqual(w.statuses[HEAD], statusesBefore)
  }

  await makeConflictedPark({ withConfidence: false })
  await makeConflictedPark({ withConfidence: true })
})

test('judge keeps returning blocked when a conflicted standing park also has a failing check, blocking review finding, partial build, or unsettled CI', async () => {
  const securityPolicy = policyText({ humanReview: { security: ['src/auth/**'] } })
  const basePark = (overrides = {}) =>
    world({
      statuses: [
        { ...parkStatus('needs human: human-review:security'), state: 'success' },
        receipt(),
      ],
      baseConfig: securityPolicy,
      diff: ['src/auth/login.go'],
      ...overrides,
      pr: { mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING', ...overrides.pr },
    })

  const failingCheck = await judge(
    { pr: 7, repo: REPO },
    deps(
      basePark({
        pr: { statusCheckRollup: [{ name: 'ci', status: 'COMPLETED', conclusion: 'FAILURE' }] },
      }),
    ),
  )
  assert.deepEqual([failingCheck.verdict, failingCheck.held], ['blocked', undefined])
  assert.deepEqual(
    failingCheck.blockers.map((b) => b.kind),
    ['check', 'conflict'],
  )

  const headReviewReport = operatorComment(
    `<!-- bs-review -->\n<!-- bs-review-findings v1 base=${BASE} head=${HEAD} ${Buffer.from(JSON.stringify([p2Review])).toString('base64url')} -->`,
  )
  const reviewFinding = await judge(
    { pr: 7, repo: REPO },
    deps(basePark({ comments: [headReviewReport] })),
  )
  assert.deepEqual([reviewFinding.verdict, reviewFinding.held], ['blocked', undefined])
  assert.deepEqual(
    reviewFinding.blockers.map((b) => b.kind),
    ['review-finding', 'conflict'],
  )

  const partialBuild = await judge(
    { pr: 7, repo: REPO },
    deps(
      world({
        statuses: [{ ...parkStatus('needs human: partial-build'), state: 'success' }, receipt()],
        pr: { body: PARTIAL_BODY, mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING' },
      }),
    ),
  )
  assert.deepEqual([partialBuild.verdict, partialBuild.held], ['blocked', undefined])
  assert.deepEqual(
    partialBuild.blockers.map((b) => b.kind),
    ['conflict'],
  )

  const unsettledCi = await judge(
    { pr: 7, repo: REPO },
    deps(
      basePark({
        pr: { statusCheckRollup: [{ name: 'ci', status: 'IN_PROGRESS', conclusion: null }] },
      }),
    ),
  )
  assert.deepEqual([unsettledCi.verdict, unsettledCi.held], ['blocked', undefined])
  assert.deepEqual(
    unsettledCi.blockers.map((b) => b.kind),
    ['conflict'],
  )
})

test('judge returns blocked with conflict on an approved park and when a standing park policy has cleared', async () => {
  const securityPolicy = policyText({ humanReview: { security: ['src/auth/**'] } })
  const approvedWorld = approving(
    world({
      baseConfig: securityPolicy,
      diff: ['src/auth/login.go'],
      pr: { mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING' },
    }),
    'human-review:security',
  )
  const approved = await judge(
    { pr: 7, repo: REPO, waive: 'human-review:security' },
    deps(approvedWorld),
  )
  assert.deepEqual([approved.verdict, approved.held], ['blocked', undefined])
  assert.deepEqual(
    approved.blockers.map((b) => b.kind),
    ['conflict'],
  )

  const clearedWorld = world({
    statuses: [
      { ...parkStatus('needs human: human-review:security'), state: 'success' },
      receipt(),
    ],
    baseConfig: policyText({ humanReview: { security: [] } }),
    diff: ['src/auth/login.go'],
    pr: { mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING' },
  })
  const cleared = await judge({ pr: 7, repo: REPO }, deps(clearedWorld))
  assert.deepEqual([cleared.verdict, cleared.held], ['blocked', undefined])
  assert.deepEqual(
    cleared.blockers.map((b) => b.kind),
    ['conflict'],
  )
})

test('judge holds an extension-raised park on conflict-only re-judge while the extension is installed, and returns blocked once removed', async () => {
  const record = `${EXT.name}:pass,${OTHER_EXT.name}:${SECURITY}`
  const parkedWorld = () =>
    sweepWorld({
      pr: { mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING' },
      statuses: [parkStatus(`needs human: ${SECURITY}`), claimStatus(120_000), receipt()],
      comments: [recordComment(HEAD, record), operatorComment(policyMarker(HEAD, OLD_POLICY))],
    })

  const installed = parkedWorld()
  const stands = await judged(installed, sweepDeps(installed, { discover: discoverBoth }))
  assert.deepEqual(
    [stands.verdict, stands.reason, stands.reasons, stands.held],
    ['human', SECURITY, [SECURITY], true],
  )
  assert.deepEqual(stands.notes, [CONFLICT_DEFERRED_NOTE])
  assert.deepEqual(installed.mutating(), [])

  const removed = parkedWorld()
  const released = await judged(
    removed,
    sweepDeps(removed, { discover: () => ({ extensions: [EXT] }) }),
  )
  assert.deepEqual([released.verdict, released.held], ['blocked', undefined])
  assert.deepEqual(
    released.blockers.map((b) => b.kind),
    ['conflict'],
  )
  assert.deepEqual(removed.mutating(), [])
})

test('judge holds an approval-required park when DIRTY masks BLOCKED, and releases it once approval is granted or no longer required', async (t) => {
  const dir = tmp()
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5 }))
  for (const reviewDecision of ['REVIEW_REQUIRED', 'CHANGES_REQUESTED']) {
    const w = sweepWorld({
      statuses: [receipt()],
      pr: { mergeStateStatus: 'BLOCKED', reviewDecision },
    })
    const d = sweepDeps(w)
    const initial = await judged(w, d)
    assert.deepEqual([initial.verdict, initial.reason], ['human', 'approval-required'])
    const posted = await post(
      {
        pr: 7,
        head: initial.headSha,
        verdict: 'human',
        reason: initial.reason,
        policy: initial.policyFingerprint,
        confidence: jsonFile(dir, `approval-${reviewDecision}-init.json`, initial.confidence),
        repo: REPO,
      },
      d,
    )
    assert.equal(posted.posted, true)
    const postsBefore = w.statusPosts().length

    w.pr.mergeStateStatus = 'DIRTY'
    w.pr.mergeable = 'CONFLICTING'
    const held = await judged(w, d)
    assert.deepEqual(
      [held.verdict, held.reason, held.reasons, held.held],
      ['human', 'approval-required', ['approval-required'], true],
    )
    assert.deepEqual(held.notes, [CONFLICT_DEFERRED_NOTE])

    const repost = await post(
      {
        pr: 7,
        head: held.headSha,
        verdict: 'human',
        reason: held.reason,
        policy: held.policyFingerprint,
        confidence: jsonFile(dir, `approval-${reviewDecision}-held.json`, held.confidence),
        repo: REPO,
      },
      d,
    )
    assert.deepEqual([repost.posted, repost.skipped], [false, 'already-posted'])
    assert.equal(w.statusPosts().length, postsBefore)
  }

  // Once GitHub records APPROVED, the approval-required park releases to blocked (conflict).
  const approvedWorld = sweepWorld({
    statuses: [
      {
        ...parkStatus('needs human: approval-required · high: Review evidence'),
        state: 'success',
      },
      receipt(),
    ],
    pr: { mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING', reviewDecision: 'APPROVED' },
  })
  const approved = await judged(approvedWorld, sweepDeps(approvedWorld))
  assert.deepEqual([approved.verdict, approved.held], ['blocked', undefined])
  assert.deepEqual(
    approved.blockers.map((b) => b.kind),
    ['conflict'],
  )

  // If branch protection stops requiring review while conflicted, the combined park releases too.
  const securityPolicy = policyText({ humanReview: { security: ['src/auth/**'] } })
  const unrequiredWorld = sweepWorld({
    statuses: [
      {
        ...parkStatus('needs human: approval-required,human-review:security · moderate: Security'),
        state: 'success',
      },
      receipt(),
    ],
    baseConfig: securityPolicy,
    diff: ['src/auth/login.go'],
    pr: { mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING', reviewDecision: '' },
  })
  const unrequired = await judged(unrequiredWorld, sweepDeps(unrequiredWorld))
  assert.deepEqual([unrequired.verdict, unrequired.held], ['blocked', undefined])
  assert.deepEqual(
    unrequired.blockers.map((b) => b.kind),
    ['conflict'],
  )
})

test('held extension-raised parks preserve extension confidence and label on both non-conflicted and conflicted re-judge so post writes no new status or note', async (t) => {
  const dir = tmp()
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 5 }))
  for (const [extCode, expectedLabel] of [
    [SECURITY, 'moderate: security'],
    ['human-review:unproven', 'moderate: Unproven behavior'],
  ]) {
    for (const conflicted of [false, true]) {
      const w = sweepWorld({ statuses: [claimStatus(120_000), receipt()] })
      const d = sweepDeps(w, { discover: discoverBoth })
      const resultsFile = jsonFile(dir, `ext-${extCode}-${conflicted}.json`, [
        { extension: EXT.name, result: passResult },
        { extension: OTHER_EXT.name, result: humanResult(extCode) },
      ])
      const areasFile = jsonFile(dir, `areas-${extCode}-${conflicted}.json`, {
        version: 1,
        head: HEAD,
        areas: [],
      })
      const initial = await judge(
        { pr: 7, repo: REPO, extensionResults: resultsFile, judgeAreas: areasFile },
        d,
      )
      assert.deepEqual(
        [initial.verdict, initial.reason, initial.label],
        ['human', extCode, expectedLabel],
      )
      const initialPost = await post(
        {
          pr: 7,
          head: initial.headSha,
          verdict: 'human',
          reason: initial.reason,
          extensionRecord: initial.extensionRecord,
          policy: OLD_POLICY,
          confidence: jsonFile(dir, `conf-init-${extCode}-${conflicted}.json`, initial.confidence),
          token: 't0k3n',
          repo: REPO,
        },
        d,
      )
      assert.equal(initialPost.posted, true)
      const statusesBefore = [...w.statuses[HEAD]]
      const postsBefore = w.statusPosts().length
      const noteBefore = w.comments.find((c) => c.body.includes('boss-park-note'))?.body

      if (conflicted) {
        w.pr.mergeStateStatus = 'DIRTY'
        w.pr.mergeable = 'CONFLICTING'
      }
      const held = await judged(w, d)
      assert.deepEqual(
        [held.verdict, held.reason, held.reasons, held.held],
        ['human', extCode, [extCode], true],
      )
      assert.deepEqual(held.confidence, initial.confidence)
      assert.equal(held.label, expectedLabel)
      assert.deepEqual(held.labels, initial.labels)
      assert.deepEqual(held.notes, conflicted ? [CONFLICT_DEFERRED_NOTE] : [])

      const repost = await post(
        {
          pr: 7,
          head: held.headSha,
          verdict: 'human',
          reason: held.reason,
          policy: held.policyFingerprint,
          confidence: jsonFile(dir, `conf-held-${extCode}-${conflicted}.json`, held.confidence),
          repo: REPO,
        },
        d,
      )
      assert.deepEqual(
        [repost.posted, repost.skipped, repost.parkNote],
        [false, 'already-posted', 'current'],
      )
      assert.equal(w.statusPosts().length, postsBefore)
      assert.deepEqual(w.statuses[HEAD], statusesBefore)
      assert.equal(w.comments.find((c) => c.body.includes('boss-park-note'))?.body, noteBefore)
    }
  }
})

test('judge waits trusted-tree-unavailable instead of releasing an extension park to blocked when the trusted tree is reaped during conflict-only applicability checks', async () => {
  const record = `${EXT.name}:pass,${OTHER_EXT.name}:${SECURITY}`
  for (const [label, statuses, comments] of [
    [
      'extension-raised park',
      [parkStatus(`needs human: ${SECURITY}`), claimStatus(120_000), receipt()],
      [recordComment(HEAD, record), operatorComment(policyMarker(HEAD, OLD_POLICY))],
    ],
    [
      'extension-failed park',
      [parkStatus('needs human: extension-failed'), claimStatus(120_000), receipt()],
      [operatorComment(policyMarker(HEAD, OLD_POLICY))],
    ],
  ]) {
    const w = sweepWorld({
      pr: { mergeStateStatus: 'DIRTY', mergeable: 'CONFLICTING' },
      statuses,
      comments,
    })
    let checks = 0
    const waited = await judged(w, {
      ...sweepDeps(w, { discover: discoverBoth }),
      treeExists: () => ++checks === 1,
    })
    assert.deepEqual(
      [waited.verdict, waited.reason, waited.held],
      ['wait', 'trusted-tree-unavailable', undefined],
      label,
    )
    assert.deepEqual(waited.facts.extensionsApplicable, [], label)
    assert.deepEqual(w.mutating(), [], label)
  }
})
