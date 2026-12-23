#!/usr/bin/env node

import crypto from 'node:crypto'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

// Marker prefix for claim comments. The agent posts formatClaimComment(token)
// on the issue, waits a few seconds for racers' comments to land, re-reads all
// comments, and asks this script whether its token won.
export const CLAIM_MARKER = 'bs-implement-claim'
export const PLAN_CLAIM_MARKER = 'bs-plan-claim'

// Anchor the trailing boundary so a malformed/crafted comment body with extra
// hex (e.g. a 40-char string) can't have its first 32 chars captured as a token.
export const PLAN_CLAIM_STALE_AFTER_MS = 2 * 60 * 60 * 1000
// The oldest a claim may be and still be renewed. The five minutes below its expiry cover clock skew
// and read lag: a peer that saw the claim expire may not have seen a renewal yet.
export const PLAN_CLAIM_RENEWABLE_MS = PLAN_CLAIM_STALE_AFTER_MS - 5 * 60 * 1000

function claimScope(scope) {
  if (scope === 'build') return { marker: CLAIM_MARKER, runner: 'bs-implement' }
  if (scope === 'plan') return { marker: PLAN_CLAIM_MARKER, runner: 'boss-plan' }
  throw new Error(`invalid claim scope: ${scope} (expected build or plan)`)
}
const SESSION_ID_RE = /^[A-Za-z0-9._:-]+$/

export function generateRunToken() {
  return crypto.randomBytes(16).toString('hex')
}

export function formatClaimComment(token, sessionId = null, { scope = 'build' } = {}) {
  const { marker, runner } = claimScope(scope)
  let ownerSuffix = ''
  if (typeof sessionId === 'string' && sessionId.trim() !== '') {
    const normalized = sessionId.trim()
    if (!SESSION_ID_RE.test(normalized)) {
      throw new Error(`invalid claim session id: ${sessionId}`)
    }
    ownerSuffix = ` owner:${normalized}`
  }
  return `🔒 ${marker}:${token} (${runner} run claiming this ticket)${ownerSuffix}`
}

/**
 * The two shapes a caller actually holds, normalized to the comment array.
 *
 * The tracker's `list_comments` returns `{comments:[…]}`, and handing that envelope straight in used
 * to reach `for (const c of comments)` and throw `comments is not iterable` — surfaced by the CLI as
 * `claim arbitration failed`, which reads as malformed EVIDENCE rather than a wrong argument shape.
 * That is the R2 misattribution: the diagnostic named a fault nobody had. Both shapes are now simply
 * accepted, and anything else raises naming the two it accepts.
 *
 * Nullish stays legal and means "no comments": the CLI boundaries above this refuse an absent
 * `--comments` flag by name, and an empty claim set is a real answer (`NO_WINNER`), not a fault.
 */
export function normalizeClaimComments(comments) {
  if (comments === undefined || comments === null) return []
  if (Array.isArray(comments)) return comments
  if (typeof comments === 'object' && Array.isArray(comments.comments)) return comments.comments
  throw new Error(
    `linear-claim: parseClaimComments(comments) — expected a comment ARRAY or a {comments:[…]} envelope, got ${
      typeof comments === 'object'
        ? `an object with keys ${Object.keys(comments).join(', ')}`
        : `a ${typeof comments}`
    }`,
  )
}

/** Resolve a comments file or inline JSON to the shared comment-array shape.
 * @param {string} value
 */
export function loadClaimComments(value) {
  try {
    if (typeof value !== 'string' || !value.trim()) throw new Error('empty value')
    const text = /^[\[{]/.test(value.trim()) ? value : readFileSync(value, 'utf8')
    const comments = JSON.parse(text)
    if (comments === null) throw new Error('null is not a comment list')
    return normalizeClaimComments(comments)
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error)
    throw new Error(
      `--comments (a file path or inline JSON comment ARRAY or {"comments":[…]} envelope): ${detail}`,
    )
  }
}

/** Resolve owner-liveness evidence from inline JSON or a file. */
export function loadClaimLiveness(value) {
  try {
    if (typeof value !== 'string' || !value.trim()) throw new Error('empty value')
    const text = /^(?:[\[{"0-9-]|true\b|false\b|null\b)/.test(value.trim())
      ? value
      : readFileSync(value, 'utf8')
    const evidence = JSON.parse(text)
    if (!evidence || typeof evidence !== 'object' || Array.isArray(evidence))
      throw new Error('claim liveness options must be an object')
    return evidence
  } catch (error) {
    throw new Error(`--liveness (a file path or inline JSON object): ${error.message}`)
  }
}

// Extract { token, createdAt, sessionId } from claim comments; ignore everything else. Accepts either
// the bare array or the tracker's `{comments:[…]}` envelope — see `normalizeClaimComments`.
export function parseClaimComments(comments, { scope = 'build' } = {}) {
  const { marker, runner } = claimScope(scope)
  const claimRe = new RegExp(`${marker}:([0-9a-f]{32})(?![0-9a-f])`)
  const commentSuffix = ` (${runner} run claiming this ticket)`
  const claims = []
  for (const c of normalizeClaimComments(comments)) {
    const body = typeof c?.body === 'string' ? c.body : ''
    const match = body.match(claimRe)
    if (!match) continue
    const lineTail = body.slice((match.index ?? 0) + match[0].length).split('\n', 1)[0]
    let sessionId = null
    const ownerEligible = body.startsWith(`🔒 ${marker}:${match[1]}`)
    if (ownerEligible && lineTail.startsWith(commentSuffix)) {
      const suffixTail = lineTail.slice(commentSuffix.length)
      if (suffixTail.trim() !== '') {
        const ownerMatch = suffixTail.match(/^ owner:([A-Za-z0-9._:-]+)\s*$/)
        if (!ownerMatch) {
          claims.push({
            token: match[1],
            createdAt: String(c.createdAt),
            commentId: c.id ?? null,
            sessionId: null,
          })
          continue
        }
        sessionId = ownerMatch[1]
      }
    }
    claims.push({
      token: match[1],
      createdAt: String(c.createdAt),
      commentId: c.id ?? null,
      sessionId,
    })
  }
  return claims
}

function parseInstant(value, label) {
  const ms = Date.parse(value)
  if (Number.isNaN(ms)) throw new Error(`invalid ${label}: ${value}`)
  return ms
}

function positiveWindow(value, label) {
  if (value === undefined || value === null) return null
  if (!Number.isFinite(value) || value <= 0) {
    throw new Error(`${label} must be a positive number of milliseconds`)
  }
  return value
}

function sessionLastActivityMs(session) {
  if (!session || typeof session !== 'object') return null
  const value =
    session.lastActivityAt ?? session.lastAgentActivityAt ?? session.last_agent_activity_at
  if (value === undefined || value === null || value === '') return null
  return parseInstant(value, 'session last activity')
}

function isForfeited(claim, createdAtMs, options) {
  if (!options) return false
  if (typeof options !== 'object') throw new Error('claim liveness options must be an object')
  const inactiveAfterMs = positiveWindow(options.inactiveAfterMs, 'inactiveAfterMs')
  const commentAgeAfterMs = positiveWindow(options.commentAgeAfterMs, 'commentAgeAfterMs')
  if (options.forfeitByCommentAge === true && commentAgeAfterMs === null) {
    throw new Error('commentAgeAfterMs must be supplied when forfeitByCommentAge is true')
  }
  const sessions =
    options.sessions && typeof options.sessions === 'object' ? options.sessions : null
  if (claim.sessionId && sessions && Object.hasOwn(sessions, claim.sessionId)) {
    const session = sessions[claim.sessionId]
    const hasTerminal = session && typeof session === 'object' && Object.hasOwn(session, 'terminal')
    if (hasTerminal && typeof session.terminal !== 'boolean')
      throw new Error(`session terminal must be a boolean: ${claim.sessionId}`)
    if (session?.terminal === true) return true
    const lastActivityMs = sessionLastActivityMs(session)
    if (session && typeof session === 'object' && lastActivityMs === null && !hasTerminal) {
      throw new Error(`session last activity is required for known claim owner: ${claim.sessionId}`)
    }
    if (inactiveAfterMs !== null && lastActivityMs !== null) {
      const nowMs = parseInstant(options.now, 'claim liveness now')
      return nowMs - lastActivityMs > inactiveAfterMs
    }
    if (lastActivityMs !== null) return false
  }
  if (
    inactiveAfterMs === null &&
    !(options.forfeitByCommentAge === true && commentAgeAfterMs !== null)
  ) {
    return false
  }
  if (options.forfeitByCommentAge === true && commentAgeAfterMs !== null) {
    const nowMs = parseInstant(options.now, 'claim liveness now')
    return nowMs - createdAtMs > commentAgeAfterMs
  }
  return false
}

// Pure first-writer-wins over claims that survived caller-supplied liveness checks:
// provably inactive owners forfeit first, optional comment-age forfeiture second,
// then the adapter-selected creation order wins, with the original token tie-break.
function claimCommentId(value) {
  if (
    (typeof value === 'string' && /^[1-9][0-9]*$/.test(value)) ||
    (typeof value === 'number' && Number.isSafeInteger(value) && value > 0)
  )
    return BigInt(value)
  throw new Error(`claim comment id must be a positive decimal integer: ${value}`)
}

export function claimWinner(claims, options = null, { orderBy = 'createdAt' } = {}) {
  if (!['createdAt', 'commentId'].includes(orderBy))
    throw new Error(`invalid claim orderBy: ${orderBy}`)
  if (!claims || claims.length === 0) return null
  const sorted = claims
    .map((claim) => {
      const createdAtMs = parseInstant(claim.createdAt, 'claim createdAt')
      return { ...claim, createdAtMs }
    })
    .filter(
      (claim) =>
        !isForfeited(
          claim,
          parseInstant(claim.renewedAt ?? claim.createdAt, 'claim renewedAt'),
          options,
        ),
    )
  if (sorted.length === 0) return null
  const ids =
    orderBy === 'commentId'
      ? new Map(sorted.map((claim) => [claim, claimCommentId(claim.commentId)]))
      : null
  sorted.sort((a, b) => {
    if (ids) {
      const aId = ids.get(a),
        bId = ids.get(b)
      if (aId !== bId) return aId < bId ? -1 : 1
    } else if (a.createdAtMs !== b.createdAtMs) return a.createdAtMs - b.createdAtMs
    if (a.token === b.token) return 0
    return a.token < b.token ? -1 : 1
  })
  return sorted[0].token
}

/**
 * A holder renews a plan claim by posting another comment under the same token. Comments close
 * enough together are one claim, which keeps the first one's place in the order and ages from the
 * last. After a longer gap a peer may have taken over, so the claim is `lapsed` for good: no later
 * comment under that token counts, and the holder can only claim again under a new one.
 */
export function foldRenewals(claims) {
  const instant = (value) => parseInstant(value, 'claim createdAt')
  const byToken = new Map()
  for (const claim of [...claims].sort((a, b) => instant(a.createdAt) - instant(b.createdAt))) {
    const held = byToken.get(claim.token)
    if (!held) byToken.set(claim.token, { ...claim, renewedAt: claim.createdAt, lapsed: false })
    else if (instant(claim.createdAt) - instant(held.renewedAt) > PLAN_CLAIM_RENEWABLE_MS)
      held.lapsed = true
    else if (!held.lapsed) held.renewedAt = claim.createdAt
  }
  return [...byToken.values()]
}

export function liveClaimWinner(comments, options = null, { orderBy = 'createdAt' } = {}) {
  const scope = options?.scope ?? 'build'
  const liveness =
    scope === 'plan'
      ? {
          forfeitByCommentAge: true,
          commentAgeAfterMs: PLAN_CLAIM_STALE_AFTER_MS,
          now: new Date().toISOString(),
          ...options,
        }
      : options
  const claims = parseClaimComments(comments, { scope })
  return claimWinner(scope === 'plan' ? foldRenewals(claims) : claims, liveness, { orderBy })
}

export function resolveClaimVerdict(comments, myToken, options = null, order = {}) {
  const winner = liveClaimWinner(comments, options, order)
  return winner === null ? null : winner === myToken
}

export function hasLivePlanClaim(comments, { now = new Date().toISOString() } = {}) {
  return liveClaimWinner(comments, { scope: 'plan', now }) !== null
}

export function isClaimWon(claims, myToken, options = null) {
  const winner = claimWinner(claims, options)
  if (winner === null) return null
  return winner === myToken
}

// CLI:
//   node linear-claim.mjs token
//     -> prints a fresh run token (stdout)
//   node linear-claim.mjs verdict --me <token> --comments <file|json>
//     -> exit 0 if won, exit 3 if lost; accepts a comments file or inline JSON.
function main(argv) {
  const [cmd, ...rest] = argv
  if (cmd === 'token') {
    process.stdout.write(`${generateRunToken()}\n`)
    return
  }
  if (cmd === 'verdict') {
    let me = null
    let commentsJson = null
    for (let i = 0; i < rest.length; i += 1) {
      if (rest[i] === '--me') me = rest[(i += 1)]
      else if (rest[i] === '--comments') commentsJson = rest[(i += 1)]
    }
    if (!me) throw new Error('--me <token> is required')
    if (!commentsJson) throw new Error('--comments <file|json> is required')
    const claims = parseClaimComments(loadClaimComments(commentsJson))
    const won = isClaimWon(claims, me)
    if (won === true) {
      console.log('WON')
      process.exitCode = 0
    } else if (won === null) {
      console.log('NO_WINNER')
      process.exitCode = 4
    } else {
      console.log(`LOST (winner: ${claimWinner(claims) ?? 'none'})`)
      process.exitCode = 3
    }
    return
  }
  throw new Error(`unknown command: ${cmd ?? '(none)'} (expected "token" or "verdict")`)
}

import { isMainModule } from './main-module.mjs'

const invokedDirectly = isMainModule(import.meta.url)

if (invokedDirectly) {
  try {
    main(process.argv.slice(2))
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error))
    process.exitCode = 1
  }
}
