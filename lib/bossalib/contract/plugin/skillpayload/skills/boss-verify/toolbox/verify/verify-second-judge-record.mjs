import { SECOND_MODEL_AGENTS } from '../second-model-order.mjs'
import { canonicalAreaId } from './verify-areas.mjs'

/**
 * @typedef {import('../second-model-order.mjs').SecondModelAgent} SecondJudgeAgent
 * @typedef {'pass' | 'park'} SecondJudgeVerdict
 * @typedef {'high' | 'moderate' | 'low'} SecondJudgeConfidence
 * @typedef {{asks: string[], dropped: string[]}} SecondJudgePolicy
 * @typedef {{area: string, label?: string, paths?: readonly string[], source?: string, cap?: {key?: string} | null}} ConfidenceAskLike
 * @typedef {{area: string, label: string, paths: string[]}} EnvelopeAsk
 * @typedef {{version: 1, headSha: string, baseSha: string, asks: EnvelopeAsk[], diff: string, pr: {title: string, body: string}}} SecondJudgeEnvelope
 * @typedef {{area: string, verdict: SecondJudgeVerdict, confidence: SecondJudgeConfidence, reason: string}} SecondJudgeAskResult
 * @typedef {{ok: true, head: string, agent: SecondJudgeAgent, asks: SecondJudgeAskResult[], health: string[]} | {ok: false, error: string}} SecondJudgeValidation
 * @typedef {{head: string, agent: SecondJudgeAgent, asks: string[]}} SecondJudgeMarkerData
 * @typedef {{version: 1, ran: true, head: string, agent: SecondJudgeAgent, asks: SecondJudgeAskResult[], health?: string[]} | {version: 1, ran: false, reason: string}} SecondJudgeRunResult
 */

export const NEVER_SECOND_JUDGED = Object.freeze([
  'verify-policy',
  'unproven-behavior',
  'extension:*',
  'capped:*',
])

/** @type {Set<string>} */
const AGENTS = new Set(SECOND_MODEL_AGENTS)
/** @param {unknown} value @returns {value is SecondJudgeAgent} */
export const isSecondJudgeAgent = (value) => typeof value === 'string' && AGENTS.has(value)
const VERDICTS = new Set(['pass', 'park'])
const CONFIDENCES = new Set(['high', 'moderate', 'low'])
const SHA_RE = /^[0-9a-f]{40}$/i
const MAX_REASON_LENGTH = 300
const TOP_LEVEL_KEYS = new Set(['version', 'head', 'agent', 'asks'])
const ASK_ENTRY_KEYS = new Set(['area', 'verdict', 'confidence', 'reason'])
const MARKER_EXACT_RE = new RegExp(
  `^<!-- boss-second-judge head=([0-9a-fA-F]{40}) agent=(${SECOND_MODEL_AGENTS.join('|')}) asks=([^\\s<>]+) -->$`,
)
const MARKER_ASK_RE = /^[A-Za-z0-9:._-]+$/
/** @param {unknown} value @returns {value is Record<string, unknown>} */
const isObject = (value) => value !== null && typeof value === 'object' && !Array.isArray(value)

/** @param {unknown} value @returns {value is string} */
const isSingleLineText = (value) =>
  typeof value === 'string' && !/[\r\n]/.test(value) && value.trim() !== ''

/** @param {string} id @returns {boolean} */
const isValidMarkerAskId = (id) =>
  typeof id === 'string' && id !== '' && MARKER_ASK_RE.test(id) && !/--/.test(id)

/** @param {unknown} areaId @returns {boolean} */
export function isNeverSecondJudged(areaId) {
  if (typeof areaId !== 'string') return false
  const id = canonicalAreaId(areaId.trim())
  return (
    id === 'verify-policy' ||
    id === 'unproven-behavior' ||
    id.startsWith('extension:') ||
    id.startsWith('capped:')
  )
}

/** @param {unknown} verifyDefaults @returns {SecondJudgePolicy} */
export function secondJudgePolicy(verifyDefaults) {
  if (!isObject(verifyDefaults) || !isObject(verifyDefaults.secondJudge)) {
    return { asks: [], dropped: [] }
  }
  const rawAsks = verifyDefaults.secondJudge.asks
  if (!Array.isArray(rawAsks) || rawAsks.length === 0) return { asks: [], dropped: [] }
  /** @type {string[]} */
  const asks = []
  /** @type {string[]} */
  const dropped = []
  const seenAsks = new Set()
  const seenDropped = new Set()
  for (const entry of rawAsks) {
    if (!isSingleLineText(entry)) continue
    const id = canonicalAreaId(entry.trim())
    const [list, seen] = isNeverSecondJudged(id) ? [dropped, seenDropped] : [asks, seenAsks]
    if (!seen.has(id)) {
      seen.add(id)
      list.push(id)
    }
  }
  return { asks, dropped }
}

/**
 * Selects asks from `confidence.asks` permitted by `policy`, preserving order and excluding
 * never-second-judged or capped asks (including areas matching an active cap's key).
 * @param {{asks?: readonly ConfidenceAskLike[]} | null | undefined} confidence
 * @param {{asks?: readonly string[]} | null | undefined} policy
 * @returns {ConfidenceAskLike[]}
 */
export function eligibleAsks(confidence, policy) {
  if (!Array.isArray(confidence?.asks) || !Array.isArray(policy?.asks) || !policy.asks.length) {
    return []
  }
  const allowed = new Set(
    policy.asks
      .filter(isSingleLineText)
      .map((raw) => canonicalAreaId(raw.trim()))
      .filter((id) => !isNeverSecondJudged(id)),
  )
  if (allowed.size === 0) return []

  const cappedKeys = new Set()
  for (const ask of confidence.asks) {
    if (!isObject(ask) || typeof ask.area !== 'string') continue
    const id = canonicalAreaId(ask.area.trim())
    if (id.startsWith('capped:')) {
      const underlying = id.slice('capped:'.length).trim()
      if (underlying !== '') cappedKeys.add(canonicalAreaId(underlying))
    }
    if (ask.source === 'cap' || ask.cap != null) {
      cappedKeys.add(id)
      if (isObject(ask.cap) && typeof ask.cap.key === 'string' && ask.cap.key.trim() !== '') {
        cappedKeys.add(canonicalAreaId(ask.cap.key.trim()))
      }
    }
  }

  return confidence.asks.filter((ask) => {
    if (!isObject(ask) || typeof ask.area !== 'string') return false
    const id = canonicalAreaId(ask.area.trim())
    return (
      !isNeverSecondJudged(id) &&
      ask.source !== 'cap' &&
      ask.cap == null &&
      !cappedKeys.has(id) &&
      allowed.has(id)
    )
  })
}

const GIT_PATH_ESCAPES = Object.freeze(
  /** @type {Record<string, number>} */ ({ a: 7, b: 8, t: 9, n: 10, v: 11, f: 12, r: 13 }),
)

/** @param {string} raw @param {boolean} [stripPrefix] @returns {string} */
function unquoteDiffPath(raw, stripPrefix = true) {
  let token = raw.replace(/\t$/, '').trim()
  if (token.startsWith('"') && token.endsWith('"') && token.length >= 2) {
    /** @type {number[]} */
    const bytes = []
    const body = token.slice(1, -1)
    for (let i = 0; i < body.length; i += 1) {
      if (body[i] !== '\\') {
        const cp = body.codePointAt(i)
        const ch = cp !== undefined && cp > 0xffff ? String.fromCodePoint(cp) : body[i]
        if (ch.length === 2) i += 1
        bytes.push(...Buffer.from(ch, 'utf8'))
        continue
      }
      const octal = /^[0-7]{3}/.exec(body.slice(i + 1))
      if (octal) {
        bytes.push(Number.parseInt(octal[0], 8))
        i += 3
      } else {
        const next = body[(i += 1)] ?? ''
        bytes.push(
          ...(GIT_PATH_ESCAPES[next] === undefined
            ? Buffer.from(next, 'utf8')
            : [GIT_PATH_ESCAPES[next]]),
        )
      }
    }
    token = Buffer.from(bytes).toString('utf8')
  }
  return stripPrefix && (token.startsWith('a/') || token.startsWith('b/')) ? token.slice(2) : token
}

/** @param {string} section @returns {string[]} */
function diffSectionPaths(section) {
  const lines = section.split('\n')
  /** @type {Set<string>} */
  const paths = new Set()
  const first = lines[0] ?? ''
  if (first.startsWith('diff --git ')) {
    const rest = first.slice('diff --git '.length).trim()
    const quoted = [...rest.matchAll(/"((?:[^"\\]|\\.)*)"/g)]
    if (quoted.length === 2) {
      paths.add(unquoteDiffPath(quoted[0][0]))
      paths.add(unquoteDiffPath(quoted[1][0]))
    } else {
      if (quoted.length === 1) paths.add(unquoteDiffPath(quoted[0][0]))
      const split = /^a\/(.+?)\s+b\/(.+)$/.exec(rest)
      if (split) {
        paths.add(split[1])
        paths.add(split[2])
      }
    }
  }
  for (let i = 1; i < lines.length; i += 1) {
    const line = lines[i]
    if (line.startsWith('@@')) break
    if ((line.startsWith('--- ') || line.startsWith('+++ ')) && !line.endsWith(' /dev/null')) {
      paths.add(unquoteDiffPath(line.slice(4)))
    } else if (line.startsWith('rename from ')) {
      paths.add(unquoteDiffPath(line.slice('rename from '.length), false))
    } else if (line.startsWith('rename to ')) {
      paths.add(unquoteDiffPath(line.slice('rename to '.length), false))
    }
  }
  return [...paths]
}

/** @param {string | Record<string, string> | null | undefined} diff @param {Set<string>} eligiblePaths @returns {string} */
function filterDiffForPaths(diff, eligiblePaths) {
  if (eligiblePaths.size === 0 || diff == null) return ''
  if (typeof diff === 'string') {
    if (diff === '' || !(diff.startsWith('diff --git ') || diff.includes('\ndiff --git '))) {
      return diff
    }
    return diff
      .split(/(?<=\n)(?=diff --git )/)
      .filter(
        (section) =>
          section.startsWith('diff --git ') &&
          diffSectionPaths(section).some((p) => eligiblePaths.has(p)),
      )
      .join('')
  }
  if (!isObject(diff)) return ''
  /** @type {string[]} */
  const chunks = []
  for (const [filePath, patch] of Object.entries(diff)) {
    if (!eligiblePaths.has(filePath) || typeof patch !== 'string' || patch === '') continue
    chunks.push(
      patch.startsWith('diff --git ') ? patch : `diff --git a/${filePath} b/${filePath}\n${patch}`,
    )
  }
  return chunks.join('\n')
}

/**
 * Closed data envelope for the second-model judge: no build notes, review output or extra keys.
 * @param {{judgeOutput?: {headSha?: string, baseSha?: string, areas?: readonly {area?: string, label?: string, paths?: readonly string[]}[], facts?: {areas?: readonly {area?: string, label?: string, paths?: readonly string[]}[], base?: {sha?: string}}, judgeEnvelope?: {headSha?: string, baseSha?: string, areas?: readonly {area?: string, label?: string, paths?: readonly string[]}[], pr?: {title?: string, body?: string}}, extensionEnvelope?: {pr?: {title?: string, body?: string}}, pr?: number | {title?: string, body?: string}}, asks?: readonly ConfidenceAskLike[], diff?: string | Record<string, string>, pr?: {title?: string, body?: string}}} [input]
 * @returns {SecondJudgeEnvelope}
 */
export function secondJudgeEnvelope({ judgeOutput, asks = [], diff = '', pr } = {}) {
  const rawAreas = Array.isArray(judgeOutput?.areas)
    ? judgeOutput.areas
    : Array.isArray(judgeOutput?.facts?.areas)
      ? judgeOutput.facts.areas
      : Array.isArray(judgeOutput?.judgeEnvelope?.areas)
        ? judgeOutput.judgeEnvelope.areas
        : []
  /** @type {Map<string, {label?: string, paths?: readonly string[]}>} */
  const areaById = new Map()
  for (const entry of rawAreas) {
    if (!isObject(entry) || typeof entry.area !== 'string') continue
    const id = canonicalAreaId(entry.area.trim())
    if (!areaById.has(id)) areaById.set(id, entry)
  }

  /** @type {EnvelopeAsk[]} */
  const envelopeAsks = []
  /** @type {Set<string>} */
  const eligiblePaths = new Set()
  for (const ask of asks) {
    if (!isObject(ask) || typeof ask.area !== 'string') continue
    const area = canonicalAreaId(ask.area.trim())
    const matched = areaById.get(area)
    const label =
      typeof ask.label === 'string' && ask.label !== ''
        ? ask.label
        : typeof matched?.label === 'string' && matched.label !== ''
          ? matched.label
          : area
    const rawPaths = Array.isArray(ask.paths)
      ? ask.paths
      : Array.isArray(matched?.paths)
        ? matched.paths
        : []
    const paths = [...new Set(rawPaths.filter((p) => typeof p === 'string' && p !== ''))]
    for (const p of paths) eligiblePaths.add(p)
    envelopeAsks.push({ area, label, paths })
  }

  const prMeta = isObject(pr)
    ? pr
    : isObject(judgeOutput?.pr)
      ? judgeOutput.pr
      : isObject(judgeOutput?.judgeEnvelope?.pr)
        ? judgeOutput.judgeEnvelope.pr
        : isObject(judgeOutput?.extensionEnvelope?.pr)
          ? judgeOutput.extensionEnvelope.pr
          : null
  const headSha =
    typeof judgeOutput?.headSha === 'string' && judgeOutput.headSha !== ''
      ? judgeOutput.headSha
      : typeof judgeOutput?.judgeEnvelope?.headSha === 'string'
        ? judgeOutput.judgeEnvelope.headSha
        : ''
  const baseSha =
    typeof judgeOutput?.baseSha === 'string' && judgeOutput.baseSha !== ''
      ? judgeOutput.baseSha
      : typeof judgeOutput?.facts?.base?.sha === 'string' && judgeOutput.facts.base.sha !== ''
        ? judgeOutput.facts.base.sha
        : typeof judgeOutput?.judgeEnvelope?.baseSha === 'string'
          ? judgeOutput.judgeEnvelope.baseSha
          : ''

  return {
    version: 1,
    headSha,
    baseSha,
    asks: envelopeAsks,
    diff: filterDiffForPaths(diff, eligiblePaths),
    pr: {
      title: typeof prMeta?.title === 'string' ? prMeta.title : '',
      body: typeof prMeta?.body === 'string' ? prMeta.body : '',
    },
  }
}

/**
 * Validates the second-model judge's JSON answer against the judged head and eligible asks.
 * Unknown keys are ignored with a health note; omitted asks read as `park`.
 * @param {unknown} output
 * @param {{headSha: string, asks: readonly (string | {area: string})[], agent?: SecondJudgeAgent}} context
 * @returns {SecondJudgeValidation}
 */
export function validateSecondJudgeOutput(output, { headSha, asks, agent }) {
  if (!isObject(output)) return { ok: false, error: 'Second-judge output must be an object' }
  if (output.version !== 1) return { ok: false, error: 'Unsupported second-judge output version' }
  if (typeof headSha !== 'string' || headSha === '' || output.head !== headSha) {
    return { ok: false, error: 'Second-judge output head does not match' }
  }
  if (typeof output.agent !== 'string' || !AGENTS.has(output.agent)) {
    return { ok: false, error: 'Invalid second-judge agent' }
  }
  if (agent !== undefined && output.agent !== agent) {
    return { ok: false, error: 'Second-judge output agent does not match' }
  }
  if (!Array.isArray(output.asks)) {
    return { ok: false, error: 'Second-judge asks must be an array' }
  }

  const eligibleIds = [
    ...new Set(
      (asks ?? [])
        .map((ask) => (typeof ask === 'string' ? ask : ask?.area))
        .filter((raw) => typeof raw === 'string' && raw.trim() !== '')
        .map((raw) => canonicalAreaId(raw.trim())),
    ),
  ]
  const eligibleSet = new Set(eligibleIds)

  /** @type {Set<string>} */
  const health = new Set()
  if (Object.keys(output).some((key) => !TOP_LEVEL_KEYS.has(key))) {
    health.add('second-judge-keys-ignored')
  }

  /** @type {Map<string, SecondJudgeAskResult>} */
  const byArea = new Map()
  for (const entry of output.asks) {
    if (!isObject(entry)) return { ok: false, error: 'Second-judge ask entry must be an object' }
    if (Object.keys(entry).some((key) => !ASK_ENTRY_KEYS.has(key))) {
      health.add('second-judge-keys-ignored')
    }
    if (typeof entry.area !== 'string' || entry.area.trim() === '') {
      return { ok: false, error: 'Second-judge ask area must be a non-empty string' }
    }
    const area = canonicalAreaId(entry.area.trim())
    if (!eligibleSet.has(area))
      return { ok: false, error: `Unknown second-judge area: ${entry.area}` }
    if (byArea.has(area)) return { ok: false, error: `Duplicate second-judge area: ${area}` }
    if (typeof entry.verdict !== 'string' || !VERDICTS.has(entry.verdict)) {
      return { ok: false, error: `Invalid second-judge verdict for ${area}` }
    }
    if (typeof entry.confidence !== 'string' || !CONFIDENCES.has(entry.confidence)) {
      return { ok: false, error: `Invalid second-judge confidence for ${area}` }
    }
    if (!isSingleLineText(entry.reason)) {
      return { ok: false, error: `Invalid second-judge reason for ${area}` }
    }
    const reason = entry.reason.trim()
    if (reason.length > MAX_REASON_LENGTH) {
      return { ok: false, error: `Second-judge reason exceeds ${MAX_REASON_LENGTH} characters` }
    }
    byArea.set(area, {
      area,
      verdict: /** @type {SecondJudgeVerdict} */ (entry.verdict),
      confidence: /** @type {SecondJudgeConfidence} */ (entry.confidence),
      reason,
    })
  }

  return {
    ok: true,
    head: output.head,
    agent: /** @type {SecondJudgeAgent} */ (output.agent),
    asks: eligibleIds.map(
      (area) =>
        byArea.get(area) ?? {
          area,
          verdict: /** @type {const} */ ('park'),
          confidence: /** @type {const} */ ('low'),
          reason: 'Omitted by second judge',
        },
    ),
    health: [...health],
  }
}

/**
 * Formats the head-pinned PR comment marker recording asks passed by the second-model judge.
 * @param {string} headSha @param {SecondJudgeAgent} agent @param {readonly string[]} passedAsks @returns {string}
 */
export function secondJudgeMarker(headSha, agent, passedAsks) {
  if (typeof headSha !== 'string' || !SHA_RE.test(headSha)) {
    throw new Error('Invalid headSha for second-judge marker')
  }
  if (typeof agent !== 'string' || !AGENTS.has(agent)) {
    throw new Error('Invalid agent for second-judge marker')
  }
  if (!Array.isArray(passedAsks) || passedAsks.length === 0) {
    throw new Error('secondJudgeMarker requires at least one passed ask')
  }
  /** @type {string[]} */
  const normalized = []
  const seen = new Set()
  for (const raw of passedAsks) {
    if (!isSingleLineText(raw)) throw new Error('Invalid ask id for second-judge marker')
    const id = canonicalAreaId(raw.trim())
    if (!isValidMarkerAskId(id) || isNeverSecondJudged(id)) {
      throw new Error(`Invalid ask id for second-judge marker: ${raw}`)
    }
    if (!seen.has(id)) {
      seen.add(id)
      normalized.push(id)
    }
  }
  return `<!-- boss-second-judge head=${headSha} agent=${agent} asks=${normalized.join(',')} -->`
}

/**
 * Parses a head-pinned second-judge marker from a PR comment body.
 * @param {unknown} body @param {string | {headSha?: string} | null | undefined} [expected] @returns {SecondJudgeMarkerData | null}
 */
export function parseSecondJudgeMarker(body, expected) {
  if (typeof body !== 'string') return null
  const lines = body.replace(/\r\n?/g, '\n').split('\n')
  let last = ''
  let markerCount = 0
  for (const line of lines) {
    const trimmed = line.trim()
    if (trimmed === '') continue
    last = trimmed
    if (MARKER_EXACT_RE.test(trimmed)) markerCount += 1
  }
  if (markerCount !== 1) return null
  const match = MARKER_EXACT_RE.exec(last)
  if (!match) return null
  const [, head, rawAgent, rawAsks] = match
  /** @type {string[]} */
  const asks = []
  const seen = new Set()
  for (const segment of rawAsks.split(',')) {
    if (!isValidMarkerAskId(segment)) return null
    const id = canonicalAreaId(segment)
    if (isNeverSecondJudged(id)) return null
    if (!seen.has(id)) {
      seen.add(id)
      asks.push(id)
    }
  }
  if (asks.length === 0) return null
  const expectedHead =
    typeof expected === 'string'
      ? expected
      : isObject(expected) && typeof expected.headSha === 'string'
        ? expected.headSha
        : undefined
  if (expectedHead !== undefined && expectedHead.toLowerCase() !== head.toLowerCase()) return null
  return { head, agent: /** @type {SecondJudgeAgent} */ (rawAgent), asks }
}

/** @param {string} text @param {number} start @returns {number} */
function findBalancedObjectEnd(text, start) {
  let depth = 0
  let inString = false
  let escaped = false
  for (let i = start; i < text.length; i += 1) {
    const ch = text[i]
    if (inString) {
      if (escaped) escaped = false
      else if (ch === '\\') escaped = true
      else if (ch === '"') inString = false
      continue
    }
    if (ch === '"') inString = true
    else if (ch === '{') depth += 1
    else if (ch === '}' && --depth === 0) return i
  }
  return -1
}

/**
 * Extracts a trailing top-level JSON object at the end of output (optionally inside a final code fence).
 * Never falls back to an earlier object when the tail has refusal text, malformed JSON, or truncation.
 * @param {unknown} text @returns {Record<string, unknown> | null}
 */
export function extractLastJsonObject(text) {
  if (typeof text !== 'string') return null
  const trimmed = text.trimEnd()
  if (trimmed === '') return null

  const fenceClose = /(?:^|\n)```$/.exec(trimmed)
  if (fenceClose) {
    const beforeClose = trimmed.slice(0, fenceClose.index)
    const openMatches = [...beforeClose.matchAll(/(?:^|\n)```[^\n]*\n/g)]
    if (openMatches.length === 0) return null
    const lastOpen = openMatches[openMatches.length - 1]
    const body = beforeClose.slice((lastOpen.index ?? 0) + lastOpen[0].length).trim()
    try {
      const parsed = JSON.parse(body)
      return isObject(parsed) ? parsed : null
    } catch {
      return null
    }
  }

  if (!trimmed.endsWith('}')) return null
  const end = trimmed.length - 1
  for (let i = 0; i < trimmed.length; i += 1) {
    if (trimmed[i] !== '{') continue
    if (findBalancedObjectEnd(trimmed, i) !== end) continue
    const before = trimmed.slice(0, i).trimEnd()
    if (/["}\]]\s*:$|[,[{]$/.test(before)) continue
    try {
      const parsed = JSON.parse(trimmed.slice(i))
      if (isObject(parsed)) return parsed
    } catch {}
  }
  return null
}
