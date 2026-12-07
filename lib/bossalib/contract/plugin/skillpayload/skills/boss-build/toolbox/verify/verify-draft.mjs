#!/usr/bin/env node
import { parseArgs } from 'node:util'
import { readFileSync, writeFileSync, mkdirSync, renameSync, unlinkSync } from 'node:fs'
import { dirname } from 'node:path'
import { setTimeout as pause } from 'node:timers/promises'
import { isMainModule } from '../main-module.mjs'
import {
  blockedComment,
  findingsComment,
  parseBlockerTrailer,
  parseOutcomesTrailer,
} from './verify-blockers.mjs'
import { acceptedLines } from './verify-accept.mjs'
import { VERIFY_CONTEXT, VERIFY_DESCRIPTIONS, isSendBack } from './verify-vocabulary.mjs'
import {
  readAcrossQuotas,
  recordDegraded,
  pullCoreRest,
  draftTransitionsRest,
  issueCommentsGraphql,
} from '../ci/gh-quota-alternates.mjs'
import { classifyEntry, normalizeRollup } from '../pr-check-state.mjs'
import { isPartial } from '../epic/merge-eligibility.mjs'

const isSha = (sha) => typeof sha === 'string' && /^[a-f0-9]{40}$/i.test(sha)
export const draftMarker = (sha) => `boss-verify draft ${sha.toLowerCase()}`
const headMarker = (sha) => `boss-verify head ${sha.toLowerCase()}`
const hasLine = (body, line) =>
  typeof body === 'string' && body.split('\n').some((value) => value.trim() === line)
export const hasDraftMarker = (body, sha) => hasLine(body, draftMarker(sha))
export function withDraftMarker(body, sha) {
  return body
    .split('\n')
    .flatMap((line) => (line.trim() === headMarker(sha) ? [draftMarker(sha), line] : [line]))
    .join('\n')
}

const draftIntent = (facts) => !facts.parked && facts.p.isDraft === false
export function sendBackComment(parsed, facts, sha, mention) {
  const body =
    parsed.verdict === 'blocked'
      ? blockedComment(
          parsed.blockers,
          headMarker(sha),
          acceptedLines(facts.operatorMarkers?.markers, sha),
          mention,
        )
      : findingsComment(parsed.findings, sha, mention)
  return draftIntent(facts) ? withDraftMarker(body, sha) : body
}

export function convertToDraft(read, repo, pr) {
  return read('gh', ['pr', 'ready', String(pr), '--undo', '--repo', repo]).ok
    ? 'converted'
    : 'failed'
}

export function draftSendBack(ctx, facts, posted) {
  if (!draftIntent(facts) || !posted) return {}
  if (ctx.dryRun) {
    ctx.writes.push({ kind: 'pr-draft' })
    return { draft: 'planned' }
  }
  return { draft: convertToDraft(ctx.read, ctx.repo, ctx.pr) }
}

export function fileRecovery(path) {
  return {
    load() {
      try {
        return JSON.parse(readFileSync(path, 'utf8'))
      } catch (error) {
        if (error.code === 'ENOENT') return null
        throw error
      }
    },
    save(value) {
      mkdirSync(dirname(path), { recursive: true })
      const pending = `${path}.${process.pid}.tmp`
      try {
        writeFileSync(pending, JSON.stringify(value) + '\n')
        renameSync(pending, path)
      } finally {
        try {
          unlinkSync(pending)
        } catch (error) {
          if (error.code !== 'ENOENT') throw error
        }
      }
    },
    clear() {
      try {
        unlinkSync(path)
      } catch (error) {
        if (error.code !== 'ENOENT') throw error
      }
    },
  }
}

const UNREADABLE = Symbol('unreadable')
const MAX_OUTCOME_HOPS = 20
const TRANSITIONS = ['ReadyForReviewEvent', 'ConvertToDraftEvent']
const DRAFT_HISTORY_QUERY = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      timelineItems(last: 2, itemTypes: [READY_FOR_REVIEW_EVENT, CONVERT_TO_DRAFT_EVENT]) {
        nodes { __typename ... on ReadyForReviewEvent { createdAt } ... on ConvertToDraftEvent { createdAt } }
      }
    }
  }
}`

// Walks posted repair outcomes from a pushed head back to its blockers head, trusting only
// writer-authored hops, until a head carries a verify status. Returns that head when the status
// is a send-back, null when the chain ends elsewhere, or UNREADABLE.
function sendBackThroughOutcomes(startSha, comments, writer, statusOf) {
  const links = comments.flatMap((comment) => {
    const file = parseOutcomesTrailer(comment.body)
    if (!file) return []
    return [{ comment, from: file.blockersHead.toLowerCase(), to: file.pushedHead.toLowerCase() }]
  })
  const seen = new Set([startSha])
  let frontier = [startSha]
  for (let hop = 0; hop < MAX_OUTCOME_HOPS && frontier.length > 0; hop++) {
    const next = []
    for (const link of links) {
      if (!frontier.includes(link.to) || seen.has(link.from)) continue
      const trust = writer(link.comment)
      if (trust === null) return UNREADABLE
      if (!trust) continue
      seen.add(link.from)
      const status = statusOf(link.from)
      if (status === UNREADABLE) return UNREADABLE
      if (!status) next.push(link.from)
      else if (status.state === 'failure' && isSendBack(status.description))
        return { sha: link.from, status }
    }
    frontier = next
  }
  return null
}

// Verify still holds the draft when the only ready/draft transition since its latest marker
// comment is one convert to draft. A later ready-and-redraft pair is a person's hold. null when
// the timeline cannot be read.
function verifyHoldsDraft(read, repo, pr, markedAt, degraded) {
  const [owner, name] = repo.split('/')
  const call = [
    'gh',
    [
      'api',
      'graphql',
      '-f',
      `query=${DRAFT_HISTORY_QUERY}`,
      '-f',
      `owner=${owner}`,
      '-f',
      `name=${name}`,
      '-F',
      `number=${pr}`,
    ],
    { json: true },
  ]
  const result = readAcrossQuotas(
    read,
    { call, normalize: (p) => p?.data?.repository?.pullRequest?.timelineItems?.nodes },
    draftTransitionsRest(repo, pr),
  )
  recordDegraded(result, 'draft-history', degraded)
  const nodes = result.value
  if (!result.ok || !Array.isArray(nodes) || nodes.length > 2) return null
  const times = nodes.map((node) => Date.parse(node?.createdAt))
  if (
    nodes.some((node, i) => !TRANSITIONS.includes(node?.__typename) || !Number.isFinite(times[i]))
  )
    return null
  return (
    nodes.at(-1)?.__typename === 'ConvertToDraftEvent' &&
    times.at(-1) >= markedAt &&
    (nodes.length < 2 || times[0] < markedAt)
  )
}

const OBSERVABLE_KINDS = ['conflict', 'check']

/**
 * The blockers of a verify draft hold that the PR's head still carries. Only a conflict and a failed
 * check can be seen cleared: a conflict once GitHub reports the head MERGEABLE, a check once its
 * newest run on the head passed. A skipped, neutral or stale run proves nothing: a draft PR's gating
 * jobs may skip, so the fix never ran. Any other blocker stays open, as does a hold whose
 * comment carries no blocker list (a findings send-back). `unknown` while mergeability is unobserved.
 * @param {{blockers: {id: string, kind: string}[]} | null} file
 * @param {{mergeable?: unknown, statusCheckRollup?: unknown}} head
 * @returns {{state: 'cleared' | 'open' | 'unknown', open: string[]}}
 */
export function openHoldBlockers(file, head) {
  if (!file) return { state: 'open', open: ['findings'] }
  const checks = normalizeRollup(head.statusCheckRollup ?? [])
  let unobserved = false
  const open = file.blockers
    .filter((blocker) => {
      if (blocker.kind === 'conflict') {
        if (head.mergeable === 'MERGEABLE') return false
        unobserved ||= head.mergeable !== 'CONFLICTING'
        return true
      }
      if (!OBSERVABLE_KINDS.includes(blocker.kind)) return true
      const runs = checks.filter((entry) => `check:${entry.name}` === blocker.id)
      return !runs.length || !runs.every((entry) => classifyEntry(entry) === 'passed')
    })
    .map((blocker) => blocker.id)
  if (!open.length) return { state: 'cleared', open }
  return { state: unobserved ? 'unknown' : 'open', open }
}

const DRAFT_LINE = /^boss-verify draft ([a-f0-9]{40})$/i

// The newest writer-authored comment with which verify drafted the PR, or null; UNREADABLE when a
// writer or a time cannot be read.
function newestHoldComment(comments, writer) {
  let newest = null
  for (const comment of comments) {
    const sha = comment.body
      .split('\n')
      .map((line) => DRAFT_LINE.exec(line.trim())?.[1]?.toLowerCase())
      .find(Boolean)
    if (!sha || !hasLine(comment.body, headMarker(sha))) continue
    const trust = writer(comment)
    if (trust === null) return UNREADABLE
    if (!trust) continue
    const at = Date.parse(comment.created_at)
    if (!Number.isFinite(at)) return UNREADABLE
    if (!newest || at >= newest.at) newest = { comment, sha, at }
  }
  return newest
}

// A push made outside repair (an operator's rebase, a plain agent prompt) links no repair outcomes
// back to verify's send-back, so the start head carries no send-back of its own. Verify still owns
// the draft when its newest hold comment is the last draft conversion, the PR is no partial build,
// and the head now clears every blocker that comment named.
function clearedHold(ctx) {
  const { read, repo, pr, target, comments, writer, statusOf, degraded } = ctx
  const no = (reason) => ({ outcome: 'not-verify-drafted', reason })
  const hold = newestHoldComment(comments, writer)
  if (hold === UNREADABLE) return { outcome: 'unreadable' }
  if (!hold) return no('no-send-back')
  const status = statusOf(hold.sha)
  if (status === UNREADABLE) return { outcome: 'unreadable' }
  if (status?.state !== 'failure' || !isSendBack(status.description)) return no('no-send-back')
  if (status.description.endsWith(VERIFY_DESCRIPTIONS.defectParkedSuffix)) return no('parked')
  const held = verifyHoldsDraft(read, repo, pr, hold.at, degraded)
  if (held === null) return { outcome: 'unreadable' }
  if (!held) return no('redrafted')
  const trailer = parseBlockerTrailer(hold.comment.body)
  const file = trailer?.head === hold.sha ? trailer : null
  const unseen = file
    ? file.blockers.filter((b) => !OBSERVABLE_KINDS.includes(b.kind)).map((b) => b.id)
    : ['findings']
  if (unseen.length) return { outcome: 'verify-held', open: unseen }
  const view = read(
    'gh',
    [
      'pr',
      'view',
      String(pr),
      '--repo',
      repo,
      '--json',
      'title,body,headRefOid,mergeable,statusCheckRollup',
    ],
    { json: true },
  )
  const head = view.payload
  if (!view.ok || typeof head?.title !== 'string' || head.headRefOid !== target)
    return { outcome: 'unreadable' }
  if (isPartial(head)) return no('partial-build')
  const left = openHoldBlockers(file, head)
  if (left.state === 'unknown') return { outcome: 'unreadable' }
  if (left.state === 'open') return { outcome: 'verify-held', open: left.open }
  return { outcome: 'cleared' }
}

export async function runReady(options, deps, helpers) {
  const degraded = []
  const trace = { resumed: false }
  const result = await readyAttempt(options, deps, helpers, degraded, trace)
  return {
    ...result,
    ...(options.noPush && trace.resumed ? { resumed: true } : {}),
    ...(degraded.length ? { degraded } : {}),
  }
}

async function readyAttempt(options, deps, helpers, degraded, trace) {
  const { readPr, readStatus, repoFor, commandReader, canWrite, commentsReadCall } = helpers
  const read = deps.read ?? commandReader(deps)
  const repo = repoFor(read, options.repo, degraded)
  const unreadable = () => ({ outcome: 'unreadable' })
  if (!repo) return unreadable()
  let recovery
  try {
    const path = deps.recovery
      ? null
      : read('git', ['rev-parse', '--git-path', `boss-repair/verify-draft-${options.pr}.json`])
    if (!deps.recovery && (!path.ok || !path.output)) return unreadable()
    recovery = deps.recovery ?? fileRecovery(path.output)
  } catch {
    return unreadable()
  }
  let startSha = options.startSha
  let target
  try {
    const saved = recovery.load()
    const local = read('git', ['rev-parse', 'HEAD'])
    target = local.output?.trim()
    if (!local.ok || !isSha(target)) return unreadable()
    if (
      saved?.repo === repo &&
      saved.pr === options.pr &&
      isSha(saved.startSha) &&
      (saved.headSha === options.startSha ||
        (saved.headSha === target && saved.requestSha === options.startSha))
    ) {
      // START_SHA identifies the PR head this repair captured before its push, even
      // when a rebase rewrites ancestry. The checkpoint selects evidence to re-read;
      // only the original GitHub status, marker and writer permission grant ownership, with
      // writer-authored repair outcomes linking a later start head back to that status.
      startSha = saved.startSha
      // A pass that pushed nothing still owes the ready an earlier push on this head earned.
      trace.resumed = saved.headSha === target
    }
    // Only the pushing path checkpoints; a pass that pushed nothing leaves any checkpoint as found.
    if (!options.dryRun && (!options.noPush || trace.resumed))
      recovery.save({
        repo,
        pr: options.pr,
        startSha,
        headSha: target,
        requestSha: options.startSha,
      })
  } catch {
    return unreadable()
  }
  const primary = readPr(read, options.pr, repo)
  let first = true
  const viewed = readAcrossQuotas(
    (...call) => {
      if (first) {
        first = false
        return primary
      }
      return read(...call)
    },
    { call: ['gh', ['pr', 'view']], normalize: (p) => p },
    pullCoreRest(repo, options.pr),
  )
  recordDegraded(viewed, 'pull-request', degraded)
  const view = { ok: viewed.ok, payload: viewed.value }
  if (
    !view.ok ||
    typeof view.payload?.state !== 'string' ||
    typeof view.payload?.isDraft !== 'boolean'
  )
    return unreadable()
  const no = (reason) => ({ outcome: 'not-verify-drafted', reason })
  if (view.payload.state !== 'OPEN') return no('no-send-back')
  if (!view.payload.isDraft) return { outcome: 'not-draft' }
  if (view.payload.headRefOid !== target) return unreadable()
  const statusOf = (sha) => {
    const result = readStatus(read, sha, repo, VERIFY_CONTEXT)
    return result.verdict === 'unknown' ? UNREADABLE : (result.contexts?.[VERIFY_CONTEXT] ?? null)
  }
  const readComments = () => {
    const result = readAcrossQuotas(
      read,
      { call: commentsReadCall(repo, options.pr), normalize: (p) => p },
      issueCommentsGraphql(repo, options.pr),
    )
    recordDegraded(result, 'issue-comments', degraded)
    const r = { ok: result.ok, payload: result.value }
    if (!r.ok || !Array.isArray(r.payload) || r.payload.some((p) => !Array.isArray(p))) return null
    const list = r.payload.flat()
    return list.every((c) => typeof c?.body === 'string') ? list : null
  }
  const writers = new Map()
  const writer = (comment) => {
    const login = comment.user?.login
    if (typeof login !== 'string' || !login) return null
    if (!writers.has(login)) writers.set(login, canWrite(read, repo, login, degraded))
    return writers.get(login)
  }
  const fromHold = (comments) => {
    const ctx = { read, repo, pr: options.pr, target, comments, writer, statusOf, degraded }
    const hold = clearedHold(ctx)
    return hold.outcome === 'cleared' ? finishReady(options, read, repo) : hold
  }
  // A pass that pushed nothing repaired nothing: only a hold its unchanged head already clears.
  if (options.noPush && !trace.resumed) {
    const comments = readComments()
    return comments ? fromHold(comments) : unreadable()
  }
  const direct = statusOf(startSha)
  if (direct === UNREADABLE) return unreadable()
  // A repair that starts from a head verify never judged inherits the hold of the send-back its
  // writer-authored outcomes chain reaches, but only while verify's own draft is the latest one.
  let comments = null
  let owner = { sha: startSha, status: direct, chained: false }
  if (!direct) {
    comments = readComments()
    if (!comments) return unreadable()
    const reached = sendBackThroughOutcomes(startSha, comments, writer, statusOf)
    if (reached === UNREADABLE) return unreadable()
    owner = reached ? { ...reached, chained: true } : null
  }
  const { status } = owner ?? {}
  const sentBack = status?.state === 'failure' && isSendBack(status.description)
  if (sentBack && status.description.endsWith(VERIFY_DESCRIPTIONS.defectParkedSuffix))
    return no('parked')
  comments ??= readComments()
  if (!comments) return unreadable()
  if (!sentBack) return fromHold(comments)
  let trusted = false
  let markedAt = -Infinity
  for (const comment of comments) {
    if (!hasDraftMarker(comment.body, owner.sha) || !hasLine(comment.body, headMarker(owner.sha)))
      continue
    const trust = writer(comment)
    if (trust === null) return unreadable()
    if (!trust) continue
    trusted = true
    if (!owner.chained) continue
    const at = Date.parse(comment.created_at)
    if (!Number.isFinite(at)) return unreadable()
    markedAt = Math.max(markedAt, at)
  }
  if (!trusted) return no('no-marker')
  if (owner.chained) {
    const held = verifyHoldsDraft(read, repo, options.pr, markedAt, degraded)
    if (held === null) return unreadable()
    if (!held) return no('redrafted')
  }
  return finishReady(options, read, repo)
}

function finishReady(options, read, repo) {
  if (options.dryRun) return { outcome: 'planned' }
  return {
    outcome: read('gh', ['pr', 'ready', String(options.pr), '--repo', repo]).ok
      ? 'readied'
      : 'failed',
  }
}

export async function main(argv = process.argv.slice(2), deps = {}) {
  return readyWith(readyOptions(argv), deps)
}

function readyOptions(argv) {
  let parsed
  try {
    parsed = parseArgs({
      args: argv,
      strict: true,
      allowPositionals: true,
      options: {
        pr: { type: 'string' },
        'start-sha': { type: 'string' },
        repo: { type: 'string' },
        'dry-run': { type: 'boolean' },
        'no-push': { type: 'boolean' },
      },
    })
    const command = parsed.positionals[0]
    if (
      parsed.positionals.length !== 1 ||
      command !== 'ready' ||
      !/^[1-9][0-9]*$/.test(parsed.values.pr ?? '') ||
      !isSha(parsed.values['start-sha'])
    )
      throw new Error('invalid arguments')
  } catch (cause) {
    throw Object.assign(
      new Error('verify-draft: ready needs --pr <n> --start-sha <40-hex sha> [--no-push]', {
        cause,
      }),
      { exitCode: 2 },
    )
  }
  return {
    pr: Number(parsed.values.pr),
    startSha: parsed.values['start-sha'].toLowerCase(),
    repo: parsed.values.repo,
    dryRun: parsed.values['dry-run'] === true,
    noPush: parsed.values['no-push'] === true,
  }
}

async function readyWith(options, deps) {
  const helpers = await import('./verify-gate.mjs')
  let result
  for (let attempt = 0; attempt < 3; attempt++) {
    result = await runReady(options, deps, helpers)
    if (!['unreadable', 'failed'].includes(result.outcome)) break
    if (attempt < 2) await (deps.pause ?? pause)(1000)
  }
  // Failed attempts keep the original ownership for the next repair pass. A cache is
  // never authority: runReady revalidates all GitHub evidence on every attempt.
  const settled = !['unreadable', 'failed'].includes(result.outcome)
  const clears = options.noPush && !result.resumed ? result.outcome === 'readied' : settled
  if (!options.dryRun && clears) {
    try {
      const read = deps.read ?? helpers.commandReader(deps)
      const path = deps.recovery
        ? null
        : read('git', ['rev-parse', '--git-path', `boss-repair/verify-draft-${options.pr}.json`])
      if (deps.recovery) deps.recovery.clear()
      else if (path.ok && path.output) fileRecovery(path.output).clear()
    } catch {
      return { outcome: 'unreadable' }
    }
  }
  return result
}

export const EXIT_LEFT_ALONE = 3

// Exit 0 arms re-verification. After a push any reviewable PR earns it, as does a pass that pushed
// nothing but resumed a push's checkpointed ready; otherwise after no push only a draft this run
// readied does, so an unchanged ready head keeps its earlier arming decision.
export function readyExitCode(result, { noPush = false } = {}) {
  if (['unreadable', 'failed'].includes(result.outcome)) return 1
  if (noPush && !result.resumed)
    return ['readied', 'planned'].includes(result.outcome) ? 0 : EXIT_LEFT_ALONE
  return ['not-verify-drafted', 'verify-held'].includes(result.outcome) ? EXIT_LEFT_ALONE : 0
}

export async function runCli(argv = process.argv.slice(2), deps = {}) {
  const options = readyOptions(argv)
  const result = await readyWith(options, deps)
  return { exitCode: readyExitCode(result, options), line: JSON.stringify(result) + '\n' }
}

if (isMainModule(import.meta.url)) {
  runCli()
    .then(({ exitCode, line }) => {
      process.stdout.write(line)
      process.exitCode = exitCode
    })
    .catch((error) => {
      process.stderr.write(error.message + '\n')
      process.exitCode = error.exitCode ?? 1
    })
}
