#!/usr/bin/env node
// review-verdict.mjs — the one contract between a review and everything that consumes it.
//
// A review (boss-review, or a repo skill that replaces it) writes `<outDir>/review-verdict.json`.
// boss-build, the ready gate's verdict note, PR publishing and follow-up routing read ONLY this
// file, through the verbs below. The stated `status` is never trusted: it is recomputed from the
// findings, and a contradiction is corrected and warned about. Optional coverage.gaps names
// unavailable workers without changing status; merge/pool preserve their union.
//
//   attach-acceptance <verdict> <acceptance.json> validates and attaches criterion evidence
//   validate  <file>                         exit 0 valid, 2 invalid (errors on stderr)
//   status    <file>                         prints pass|blocked|error; exit 2 when unreadable
//   render    <file> [--pr-section|--report] markdown; the report's first line is <!-- bs-review -->
//   resolvable <file>                       eligible prior findings for explicit resolution
//   followups <file>                         Serious pre-existing findings and one host candidate
//                                            for an unavailable second model (followup-route.mjs)
//   merge --out <file> <file>...             one verdict from a chain or a re-review; exit 2 on error
//
//   pool --root <dir> --out <file> --note <file> pooled verdict and readiness note; exit 2 on write/usage error
//
// Pure apart from the CLI wrapper. Node builtins only.
import defaultFs from 'node:fs'
import path from 'node:path'
import { parseArgs } from 'node:util'
import { isBlockingFinding, isNoteFinding } from './verify/verify-blockers.mjs'
import { isMainModule } from './main-module.mjs'
import { SECOND_MODEL_AGENTS } from './second-model-order.mjs'

export { SECOND_MODEL_AGENTS }
export const VERDICT_FILENAME = 'review-verdict.json'
export const VERDICT_VERSION = 1
export const STATUSES = Object.freeze(['pass', 'blocked', 'error'])
export const SEVERITIES = Object.freeze(['P0', 'P1', 'P2', 'P3', 'style'])
export const REPORT_MARKER = '<!-- bs-review -->'

const SHA = /^[0-9a-f]{7,40}$/i
// Picks pre-existing follow-up candidates only; never decides blocking.
const FOLLOW_UP_SEVERITIES = new Set(['P0', 'P1'])

/** @typedef {import('./second-model-order.mjs').SecondModelAgent} SecondModelAgent */
const isObject = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)
const text = (v) => typeof v === 'string' && v.trim() !== ''
const sha = (v) => typeof v === 'string' && SHA.test(v)
const isSecondModelAgent = (v) =>
  typeof v === 'string' && SECOND_MODEL_AGENTS.includes(/** @type {SecondModelAgent} */ (v))

/**
 * Check and normalise a verdict. Cosmetic problems (severity case, a numeric-string line, a missing
 * `fixed`/`introduced`) are repaired toward the blocking reading and warned about; a structural
 * problem that cannot be repaired safely is an error.
 * @returns {{ok: boolean, errors: string[], warnings: string[], verdict: object|null}}
 */
export function validateVerdict(input) {
  const errors = []
  const warnings = []
  if (!isObject(input))
    return { ok: false, errors: ['verdict is not a JSON object'], warnings, verdict: null }
  const verdict = structuredClone(input)

  if (verdict.version !== VERDICT_VERSION) errors.push(`version must be ${VERDICT_VERSION}`)
  if (!STATUSES.includes(verdict.status)) errors.push(`status must be one of ${STATUSES.join('|')}`)
  if (verdict.status === 'error') {
    if (!text(verdict.error)) errors.push('an error verdict needs a non-empty error')
  } else {
    if (!sha(verdict.base)) errors.push('base must be a commit sha')
    if (!sha(verdict.head)) errors.push('head must be a commit sha')
  }

  if (verdict.coverage !== undefined) {
    const c = verdict.coverage
    if (!isObject(c) || !Array.isArray(c.gaps)) errors.push('coverage.gaps must be an array')
    else
      c.gaps.forEach((gap, index) => {
        if (!isObject(gap) || !text(gap.worker) || !text(gap.reason))
          errors.push(`coverage.gaps[${index}] needs non-empty worker and reason strings`)
      })
    if (isObject(c) && c.hasReviewerRun !== undefined && typeof c.hasReviewerRun !== 'boolean')
      errors.push('coverage.hasReviewerRun must be a boolean')
  }

  if (verdict.acceptance !== undefined) {
    const a = verdict.acceptance
    if (!isObject(a)) errors.push('acceptance must be an object')
    else {
      for (const key of ['head', 'tree'])
        if (!sha(a[key])) errors.push(`acceptance.${key} must be a sha`)
      if (!Array.isArray(a.criteria)) errors.push('acceptance.criteria must be an array')
      else
        a.criteria.forEach((criterion, index) => {
          const at = `acceptance.criteria[${index}]`
          if (!isObject(criterion)) errors.push(`${at} must be an object`)
          else {
            if (!text(criterion.id)) errors.push(`${at}.id must be a non-empty string`)
            if (!['met', 'unmet', 'unchecked'].includes(criterion.result))
              errors.push(`${at}.result must be met|unmet|unchecked`)
          }
        })
    }
  }

  if (verdict.findings === undefined && verdict.status === 'error') verdict.findings = []
  if (!Array.isArray(verdict.findings)) {
    errors.push('findings must be an array')
    verdict.findings = []
  }
  const ids = new Set()
  verdict.findings.forEach((finding, index) => {
    const at = `findings[${index}]`
    if (!isObject(finding)) {
      errors.push(`${at} is not an object`)
      return
    }
    if (!text(finding.id)) errors.push(`${at}.id must be a non-empty string`)
    else if (ids.has(finding.id)) errors.push(`${at}.id "${finding.id}" is not unique`)
    else ids.add(finding.id)
    if (typeof finding.severity === 'string' && finding.severity.trim().toLowerCase() === 'style') {
      finding.severity = 'style'
    } else if (
      typeof finding.severity === 'string' &&
      SEVERITIES.includes(finding.severity.trim().toUpperCase())
    ) {
      const normal = finding.severity.trim().toUpperCase()
      if (normal !== finding.severity)
        warnings.push(`${at}.severity "${finding.severity}" read as ${normal}`)
      finding.severity = normal
    } else errors.push(`${at}.severity must be one of ${SEVERITIES.join('|')}`)
    if (typeof finding.line === 'string' && /^\d+$/.test(finding.line.trim())) {
      warnings.push(`${at}.line "${finding.line}" read as a number`)
      finding.line = Number(finding.line.trim())
    }
    if (!Number.isInteger(finding.line) || finding.line < 1)
      errors.push(`${at}.line must be a positive integer`)
    for (const key of ['file', 'title', 'evidence'])
      if (!text(finding[key])) errors.push(`${at}.${key} must be a non-empty string`)
    // Provenance only: nothing decides on it, so a gap is labelled, never fatal.
    if (!text(finding.source)) {
      warnings.push(`${at}.source missing; read as "unknown"`)
      finding.source = 'unknown'
    }
    if (typeof finding.verified !== 'boolean') errors.push(`${at}.verified must be a boolean`)
    // Unknown means the blocking reading: introduced by this change, not yet fixed.
    if (typeof finding.introduced !== 'boolean') {
      warnings.push(`${at}.introduced missing; read as true`)
      finding.introduced = true
    }
    if (typeof finding.fixed !== 'boolean') {
      if (finding.fixed !== undefined) warnings.push(`${at}.fixed is not a boolean; read as false`)
      finding.fixed = false
    }
    if (finding.fixed && !sha(finding.fixCommit))
      warnings.push(`${at} is fixed but names no fixCommit`)
  })

  if (verdict.resolves === undefined) verdict.resolves = []
  if (!Array.isArray(verdict.resolves)) {
    warnings.push('resolves must be an array; read as []')
    verdict.resolves = []
  }
  verdict.resolves = [
    ...new Set(
      verdict.resolves.filter((ref) => {
        if (typeof ref === 'string' && /^\d+\.\d+:.+$/.test(ref)) return true
        warnings.push(
          `resolves entry ${JSON.stringify(ref)} is not a pass.member:id reference; dropped`,
        )
        return false
      }),
    ),
  ]

  if (verdict.fixPass === undefined) verdict.fixPass = { ran: false }
  if (!isObject(verdict.fixPass) || typeof verdict.fixPass.ran !== 'boolean')
    errors.push('fixPass.ran must be a boolean')
  else if (verdict.fixPass.ran && !sha(verdict.fixPass.deltaBase))
    warnings.push('fixPass ran but names no deltaBase')

  if (verdict.secondModel === undefined) {
    warnings.push('secondModel missing; read as not run')
    verdict.secondModel = { ran: false, reason: 'not recorded' }
  }
  if (!isObject(verdict.secondModel) || typeof verdict.secondModel.ran !== 'boolean')
    errors.push('secondModel.ran must be a boolean')
  else {
    if (verdict.secondModel.ran && !isSecondModelAgent(verdict.secondModel.agent))
      warnings.push(`secondModel.agent should be one of ${SECOND_MODEL_AGENTS.join('|')}`)
    else if (!verdict.secondModel.ran && !text(verdict.secondModel.reason))
      warnings.push('secondModel did not run and names no reason')
    if (verdict.secondModel.skipped !== undefined) {
      if (!Array.isArray(verdict.secondModel.skipped))
        warnings.push('secondModel.skipped should be an array')
      else
        verdict.secondModel.skipped.forEach((entry, index) => {
          const at = `secondModel.skipped[${index}]`
          if (!isObject(entry)) {
            warnings.push(`${at} should be an object`)
            return
          }
          if (!isSecondModelAgent(entry.agent))
            warnings.push(`${at}.agent should be one of ${SECOND_MODEL_AGENTS.join('|')}`)
          if (!text(entry.reason)) warnings.push(`${at}.reason should be a non-empty string`)
        })
    }
  }

  return { ok: errors.length === 0, errors, warnings, verdict: errors.length ? null : verdict }
}

export const isBlocking = isBlockingFinding

/** Serious, verified, unfixed, but not this change's doing: a follow-up, never a blocker. */
export const isSeriousPreexisting = (f) =>
  f.verified === true &&
  f.introduced === false &&
  FOLLOW_UP_SEVERITIES.has(f.severity) &&
  f.fixed !== true

/** Verified, unfixed notes and other non-blocking, non-follow-up findings never block. */
export const isReviewNote = (f) =>
  f.verified === true &&
  f.fixed !== true &&
  (isNoteFinding(f) || (!isBlocking(f) && !isSeriousPreexisting(f)))

/**
 * The status the findings support. An `error` verdict stays an error; anything else is recomputed,
 * and a stated status that disagrees is corrected with a warning.
 * @returns {{status: 'pass'|'blocked'|'error', warnings: string[], errors: string[], verdict: object|null}}
 */
export function verdictStatus(input) {
  const checked = validateVerdict(input)
  if (!checked.ok)
    return { status: 'error', warnings: checked.warnings, errors: checked.errors, verdict: null }
  const { verdict } = checked
  if (verdict.status === 'error')
    return { status: 'error', warnings: checked.warnings, errors: [], verdict }
  const status = verdict.findings.some(isBlocking) ? 'blocked' : 'pass'
  const warnings = [...checked.warnings]
  if (status !== verdict.status)
    warnings.push(`stated status "${verdict.status}" contradicts the findings; using "${status}"`)
  return { status, warnings, errors: [], verdict: { ...verdict, status } }
}

const oneLine = (value) =>
  String(value ?? '')
    .replace(/\s+/g, ' ')
    .trim()
const where = (f) => `\`${f.file}:${f.line}\``
const capChars = (value, limit) => (value.length > limit ? value.slice(0, limit - 1) + '…' : value)
const short = (s) => (typeof s === 'string' ? s.slice(0, 12) : '?')
const item = (f) => `**${f.severity}** ${where(f)} — ${oneLine(f.title)}`

function foldedNotes(notes) {
  return [
    `${notes.length} ${notes.length === 1 ? 'note' : 'notes'} — notes never block`,
    '',
    '<details><summary>Notes</summary>',
    '',
    ...notes.map(
      (f) =>
        `- ${item(f)}${f.introduced === false ? ' (pre-existing)' : ''}: ${oneLine(f.evidence)}`,
    ),
    '',
    '</details>',
    '',
  ]
}

function secondModelLine(second) {
  if (second?.ran) {
    const note = oneLine(second.reason)
    return note
      ? `ran (${second.agent ?? 'unknown agent'}); ${note}`
      : `ran (${second.agent ?? 'unknown agent'})`
  }
  return `skipped: ${oneLine(second?.reason) || 'not recorded'}`
}

function hasReviewerRun(verdict) {
  const missing = new Set(
    (verdict.coverage?.gaps ?? []).map((g) => g.worker.replace(/^(?:\d+\.\d+:)+/, '')),
  )
  return (
    verdict.secondModel?.ran === true ||
    verdict.coverage?.hasReviewerRun === true ||
    !['correctness', 'guidelines', 'security'].every((worker) => missing.has(worker))
  )
}

function coverageLine(verdict) {
  const gaps = verdict.coverage?.gaps ?? []
  if (!gaps.length) return 'full'
  const detail = gaps.map((g) => `${oneLine(g.worker)} (${oneLine(g.reason)})`).join('; ')
  return hasReviewerRun(verdict) ? `partial: ${detail}` : `none: no reviewer ran (${detail})`
}

function coverageUnion(verdicts) {
  const unique = new Map()
  for (const v of verdicts)
    for (const gap of v.coverage?.gaps ?? [])
      unique.set(JSON.stringify([gap.worker, gap.reason]), gap)
  return unique.size
    ? { coverage: { gaps: [...unique.values()], hasReviewerRun: verdicts.some(hasReviewerRun) } }
    : {}
}

/**
 * PR-body sections. `## Review findings` appears only when something blocks (verify-gate reads its
 * presence as "not clean"); notes and pre-existing P2 findings go to folded
 * `## Review notes`; `## Cross-model review` and
 * `## Review coverage` always carry the token the review earned. Serious pre-existing findings are not rendered here — `followups` routes them.
 */
export function renderPrSection(result) {
  const lines = []
  if (result.status === 'error') {
    const reason =
      oneLine(result.verdict?.error ?? result.errors.join('; ')) || 'unreadable verdict'
    lines.push('## Review findings', `- [ ] review did not produce a usable verdict: ${reason}`, '')
    lines.push('## Cross-model review', `error: ${reason}`, '')
    lines.push('## Review coverage', `none: review verdict unusable (${reason})`, '')
    return lines.join('\n')
  }
  const { findings, secondModel } = result.verdict
  const blocking = findings.filter(isBlocking)
  if (blocking.length) {
    lines.push('## Review findings')
    for (const f of blocking) lines.push(`- [ ] ${item(f)}: ${oneLine(f.evidence)}`)
    lines.push('')
  }
  const notes = findings.filter(isReviewNote)
  if (notes.length) lines.push('## Review notes', ...foldedNotes(notes))
  lines.push('## Cross-model review', secondModelLine(secondModel), '')
  lines.push('## Review coverage', coverageLine(result.verdict), '')
  return lines.join('\n')
}

/**
 * One verdict from several (a review chain, or a later re-review of new commits). Any unusable
 * input makes the whole an error; otherwise findings are pooled (ids prefixed by position), the
 * range runs from the first base to the last head, and the status is recomputed over the pool.
 */
export function mergeVerdicts(results) {
  const list = Array.isArray(results) ? results : []
  if (list.length === 0)
    return { version: VERDICT_VERSION, status: 'error', error: 'no verdicts to merge' }
  const broken = list.filter((r) => r.status === 'error')
  if (broken.length) {
    const why = broken.map((r) => r.verdict?.error ?? r.errors.join('; ')).join('; ')
    return { version: VERDICT_VERSION, status: 'error', error: oneLine(why) || 'unusable verdict' }
  }
  const verdicts = list.map((r) => r.verdict)
  const findings = verdicts.flatMap((v, i) =>
    v.findings.map((f) => (list.length > 1 ? { ...f, id: `${i + 1}:${f.id}` } : f)),
  )
  const fixPass = verdicts.find((v) => v.fixPass?.ran)?.fixPass ?? { ran: false }
  const secondModel =
    verdicts.find((v) => v.secondModel?.ran)?.secondModel ?? verdicts[0].secondModel
  const merged = {
    version: VERDICT_VERSION,
    status: 'pass',
    base: verdicts[0].base,
    head: verdicts.at(-1).head,
    findings,
    fixPass,
    secondModel,
    ...coverageUnion(verdicts),
    ...([...verdicts].reverse().find((v) => v.acceptance)?.acceptance
      ? { acceptance: [...verdicts].reverse().find((v) => v.acceptance).acceptance }
      : {}),
  }
  return { ...merged, status: merged.findings.some(isBlocking) ? 'blocked' : 'pass' }
}

/** Pool numbered review passes, resolving only explicitly confirmed non-blocking findings. */
export function poolVerdicts(entries) {
  const warnings = entries.flatMap(({ result }) => result.warnings ?? [])
  const stamped = entries.map(({ pass, member, result }) => ({
    ...result,
    verdict: result.verdict && {
      ...result.verdict,
      ...(result.verdict.coverage
        ? {
            coverage: {
              ...result.verdict.coverage,
              gaps: result.verdict.coverage.gaps.map((gap) => ({
                ...gap,
                worker: `${pass}.${member}:${gap.worker}`,
              })),
            },
          }
        : {}),
      findings: result.verdict.findings.map((f) => ({ ...f, ref: `${pass}.${member}:${f.id}` })),
    },
  }))
  const verdict = mergeVerdicts(stamped)
  if (!('findings' in verdict)) return { verdict, warnings }
  const targets = new Map(verdict.findings.map((f) => [f.ref, f]))
  for (const { pass, member, result } of entries) {
    for (const ref of result.verdict.resolves) {
      const target = targets.get(ref)
      if (!target) warnings.push(`${ref}: unknown resolution reference; ignored`)
      else if (BigInt(ref.split('.')[0]) >= BigInt(pass))
        warnings.push(`${ref}: resolution must target an earlier pass; ignored`)
      else if (isBlocking(target))
        warnings.push(`${ref}: pooling never clears a blocking finding; ignored`)
      else if (!target.fixed) {
        target.fixed = true
        target.fixCommit = result.verdict.head
        target.resolvedBy = `${pass}.${member}`
      }
    }
  }
  verdict.status = verdict.findings.some(isBlocking) ? 'blocked' : 'pass'
  return { verdict, warnings }
}

/** Readiness-note value for a pooled verdict; unknown statuses never pass. */
export const noteVerdict = (status) =>
  status === 'pass' ? 'clean' : status === 'blocked' ? 'capped' : 'none'

/** Numeric pass/member ordering, independent of directory enumeration order. */
export function poolVerdictFiles(entries) {
  const digits = (value) => typeof value === 'string' && /^\d+$/.test(value)
  const compare = (a, b) =>
    BigInt(a) < BigInt(b) ? -1 : BigInt(a) > BigInt(b) ? 1 : a.localeCompare(b)
  return entries
    .filter(({ pass, member }) => digits(pass) && digits(member))
    .toSorted((a, b) => compare(a.pass, b.pass) || compare(a.member, b.member))
    .map(({ pass, member }) => path.join(pass, member, VERDICT_FILENAME))
}

function discoverVerdictFiles(fs, root) {
  const directories = (dir) =>
    fs
      .readdirSync(dir, { withFileTypes: true })
      .filter((entry) => entry.isDirectory() && /^\d+$/.test(entry.name))
  const entries = directories(root).flatMap((pass) =>
    directories(path.join(root, pass.name)).map((member) => ({
      pass: pass.name,
      member: member.name,
    })),
  )
  return poolVerdictFiles(entries).map((file) => {
    const [pass, member] = file.split(path.sep)
    return { pass, member, file: path.join(root, file) }
  })
}

const REPORT_HEADINGS = Object.freeze({
  pass: 'passed',
  blocked: 'blocking problems found',
  error: 'no usable verdict',
})

const TRAILER =
  /<!-- bs-review-findings v([12]) base=([a-f0-9]{40}) head=([a-f0-9]{40}) ([A-Za-z0-9_-]+) -->\s*$/
const FULL_SHA = /^[a-f0-9]{40}$/i
const ACCEPTANCE_RESULTS = new Set(['met', 'unmet', 'unchecked'])
// Criterion text and check commands are capped so the evidence budget below stays the only trim.
const ACCEPTANCE_TEXT_CHARS = 300
const located = (f) =>
  f &&
  ['id', 'severity', 'file', 'title', 'evidence'].every((k) => typeof f[k] === 'string') &&
  Number.isInteger(f.line) &&
  f.line >= 1
const openFinding = (f) =>
  located(f) &&
  typeof f.introduced === 'boolean' &&
  (f.assertionHead === undefined || FULL_SHA.test(f.assertionHead))
const fixedFinding = (f) => located(f) && (f.fixCommit === undefined || sha(f.fixCommit))
const acceptanceRow = (c) =>
  c &&
  ['id', 'text', 'check'].every((k) => typeof c[k] === 'string') &&
  ACCEPTANCE_RESULTS.has(c.result) &&
  FULL_SHA.test(c.head)

/**
 * The standing report's trailer: `{version, base, head, findings, fixed, acceptance}`, or null when
 * it is missing or malformed. `findings` are the verified, unfixed findings in both versions; v2
 * adds the findings fixed in review and the acceptance rows, which v1 reads as empty. One standing
 * report reader; the encoded payload keeps comment terminators inert.
 */
export function parseReportFindings(body) {
  if (typeof body !== 'string') return null
  const match = body.match(TRAILER)
  if (!match) return null
  try {
    const payload = JSON.parse(Buffer.from(match[4], 'base64url').toString('utf8'))
    const v2 = match[1] === '2'
    const {
      findings,
      fixed = [],
      acceptance = [],
    } = v2 ? (isObject(payload) ? payload : {}) : { findings: payload }
    if (
      !Array.isArray(findings) ||
      !Array.isArray(fixed) ||
      !Array.isArray(acceptance) ||
      !findings.every(openFinding) ||
      !fixed.every(fixedFinding) ||
      !acceptance.every(acceptanceRow)
    )
      return null
    return { version: v2 ? 2 : 1, base: match[2], head: match[3], findings, fixed, acceptance }
  } catch {
    return null
  }
}
/** The judge facts a standing report gives: its findings, verified and unfixed, then what review fixed and certified. */
export const reportFacts = (report) => ({
  reviewFindings: (report?.findings ?? []).map((f) => ({ ...f, verified: true, fixed: false })),
  reviewFixed: report?.fixed ?? [],
  reviewAcceptance: report?.acceptance ?? [],
})
/** The non-empty report facts a judge output carries for the proof page alone. */
export const reportForPage = (facts) =>
  Object.fromEntries(
    [
      ['reviewUnfixed', facts.reviewFindings],
      ['reviewFixed', facts.reviewFixed],
      ['reviewAcceptance', facts.reviewAcceptance],
    ].filter(([, list]) => list?.length),
  )
function reportTrailer(v) {
  const fields = ['id', 'severity', 'file', 'line', 'title', 'evidence']
  const pick = (f) => Object.fromEntries(fields.map((k) => [k, f[k]]))
  const findings = v.findings
    .filter((f) => f.verified && !f.fixed)
    .map((f) => ({
      ...pick(f),
      introduced: f.introduced,
      severity: isNoteFinding(f) && f.severity !== 'P3' ? 'style' : f.severity,
      // Preserve the original assertion across carried republications; fresh reviews start anew.
      assertionHead: f.source === 'carried' ? (f.assertionHead ?? v.head) : v.head,
    }))
  const fixed = v.findings
    .filter((f) => f.verified && f.fixed)
    .map((f) => ({ ...pick(f), ...(sha(f.fixCommit) ? { fixCommit: f.fixCommit } : {}) }))
  const capped = (value) => capChars(oneLine(value), ACCEPTANCE_TEXT_CHARS)
  const acceptance = (v.acceptance?.criteria ?? []).map((c) => ({
    id: capped(c.id),
    text: capped(c.text),
    result: c.result,
    check: capped(c.check),
    head: v.acceptance.head,
  }))
  const trim = (list, limit) =>
    list.map((f) => ({
      ...f,
      evidence: f.evidence.length > limit ? f.evidence.slice(0, limit) + '…' : f.evidence,
    }))
  const encode = (limit) =>
    Buffer.from(
      JSON.stringify({ findings: trim(findings, limit), fixed: trim(fixed, limit), acceptance }),
    ).toString('base64url')
  let low = 0,
    high = Math.max(0, ...[...findings, ...fixed].map((f) => f.evidence.length))
  while (low < high) {
    const mid = Math.ceil((low + high) / 2)
    if (encode(mid).length <= 48000) low = mid
    else high = mid - 1
  }
  return `<!-- bs-review-findings v2 base=${v.base} head=${v.head} ${encode(low)} -->`
}

export function renderReport(result) {
  const lines = [REPORT_MARKER, `## Code review: ${REPORT_HEADINGS[result.status]}`, '']
  if (result.status === 'error') {
    const reason =
      oneLine(result.verdict?.error ?? result.errors.join('; ')) || 'unreadable verdict'
    lines.push(`The review did not produce a usable verdict: ${reason}`, '')
    return lines.join('\n')
  }
  const v = result.verdict
  const blocking = v.findings.filter(isBlocking)
  const fixed = v.findings.filter((f) => f.verified && f.fixed)
  const preexisting = v.findings.filter(isSeriousPreexisting)
  const notes = v.findings.filter(isReviewNote)
  lines.push(
    `Reviewed \`${short(v.base)}...${short(v.head)}\`: ${blocking.length} blocking, ${fixed.length} fixed, ` +
      `${preexisting.length} pre-existing, ${notes.length} notes.`,
    `Second model: ${secondModelLine(v.secondModel)}.`,
    `Fix pass: ${v.fixPass?.ran ? `ran; delta re-reviewed from \`${short(v.fixPass.deltaBase)}\`` : 'not run'}.`,
    `Coverage: ${coverageLine(v)}`,
    '',
  )
  if (v.acceptance) {
    const a = v.acceptance
    lines.push(
      '### Acceptance certification',
      '',
      `Head: \`${short(a.head)}\`${a.reused ? ' (reused)' : ''}.`,
      '',
      '| Criterion | Result | Check | Head |',
      '| --- | --- | --- | --- |',
      ...a.criteria.map(
        (c) =>
          `| ${oneLine(c.id)} | ${c.result} | ${oneLine(c.check || (c.derivedCheck ? `${c.derivedCheck} (derived)` : 'no check')).replace(/\|/g, '\\|')} | ${short(a.head)} |`,
      ),
      '',
    )
  }
  const section = (heading, list, render) => {
    if (!list.length) return
    lines.push(`### ${heading}`, ...list.map(render), '')
  }
  section('Blocking', blocking, (f) => `- ${item(f)}\n  - ${oneLine(f.evidence)}`)
  section(
    'Fixed in review',
    fixed,
    (f) => `- ${item(f)}${sha(f.fixCommit) ? ` (fixed in \`${short(f.fixCommit)}\`)` : ''}`,
  )
  section(
    'Pre-existing (not introduced by this change)',
    preexisting,
    (f) => `- ${item(f)}\n  - ${oneLine(f.evidence)}`,
  )
  if (notes.length) lines.push('### Notes (never block)', ...foldedNotes(notes))
  return lines.join('\n').slice(0, 16000) + '\n' + reportTrailer(v)
}

/** Serious pre-existing findings and one host candidate for an unavailable second model. */
export function followUpCandidates(result) {
  if (result.status === 'error') return []
  const candidates = result.verdict.findings.filter(isSeriousPreexisting).map((f) => ({
    text: `${f.severity} ${f.file}:${f.line} — ${oneLine(f.title)}: ${oneLine(f.evidence)}`,
    source: 'review-finding',
    where: `${f.file}:${f.line}`,
  }))
  const second = result.verdict.secondModel
  const reason = oneLine(second?.reason)
  const condition = reason.match(
    /(?:\b(claude|codex|antigravity)-review:\s*)?\b(not_authed|not_installed)\b/,
  )
  if (second?.ran === false && condition) {
    const agent = condition[1] || second.agent || 'second-model'
    candidates.push({
      source: 'host',
      where: `cross-model review: ${agent} ${condition[2]}`,
      text: reason,
    })
  }
  return candidates
}

export const USAGE =
  'usage: review-verdict.mjs attach-acceptance <verdict> <acceptance.json> | validate|status|followups|resolvable <file> | render <file> [--pr-section|--report] | merge --out <file> <file>... | pool --root <dir> --out <file> --note <file>'

function readVerdict(fs, file) {
  try {
    return { input: JSON.parse(fs.readFileSync(file, 'utf8')) }
  } catch (error) {
    return { readError: `cannot read ${file}: ${error.message}` }
  }
}

/**
 * @param {string[]} argv
 * @param {{fs?: typeof defaultFs, stdout?: (s: string) => void, stderr?: (s: string) => void}} [deps]
 * @returns {number} exit code: 0, or 2 for a usage error or an unusable verdict
 */
export function main(argv, deps = {}) {
  const fs = deps.fs ?? defaultFs
  const stdout = deps.stdout ?? ((s) => process.stdout.write(s))
  const stderr = deps.stderr ?? ((s) => process.stderr.write(s))
  let parsed
  try {
    parsed = parseArgs({
      args: argv,
      options: {
        'pr-section': { type: 'boolean' },
        report: { type: 'boolean' },
        out: { type: 'string' },
        root: { type: 'string' },
        note: { type: 'string' },
      },
      allowPositionals: true,
    })
  } catch (error) {
    stderr(`review-verdict: ${error.message}\n${USAGE}\n`)
    return 2
  }
  const [command, file, ...extra] = parsed.positionals
  const load = (path) => {
    const { input, readError } = readVerdict(fs, path)
    return readError
      ? { status: 'error', warnings: [], errors: [readError], verdict: null }
      : verdictStatus(input)
  }
  if (command === 'attach-acceptance') {
    if (!file || extra.length !== 1 || Object.keys(parsed.values).length) return 2
    const result = load(file)
    const acceptance = readVerdict(fs, extra[0])
    if (result.status === 'error' || acceptance.readError) {
      stderr(`review-verdict: ${acceptance.readError || 'cannot attach to an error verdict'}\n`)
      return 2
    }
    const checked = validateVerdict({ ...result.verdict, acceptance: acceptance.input })
    if (!checked.ok) {
      stderr(`review-verdict: ${checked.errors.join('; ')}\n`)
      return 2
    }
    try {
      fs.writeFileSync(file, `${JSON.stringify(checked.verdict, null, 2)}\n`)
    } catch (error) {
      stderr(`review-verdict: ${error.message}\n`)
      return 2
    }
    return 0
  }
  if (command === 'pool') {
    const { root, out, note } = parsed.values
    if (!root || !out || !note || file || parsed.values['pr-section'] || parsed.values.report) {
      stderr(`review-verdict: bad arguments\n${USAGE}\n`)
      return 2
    }
    let merged
    try {
      const pooled = poolVerdicts(
        discoverVerdictFiles(fs, root).map(({ pass, member, file }) => ({
          pass,
          member,
          result: load(file),
        })),
      )
      merged = pooled.verdict
      for (const warning of pooled.warnings) stderr(`review-verdict: warning: ${warning}\n`)
    } catch (error) {
      merged = {
        version: VERDICT_VERSION,
        status: 'error',
        error: `cannot discover verdicts: ${error.message}`,
      }
    }
    const value = noteVerdict(merged.status)
    try {
      fs.writeFileSync(out, `${JSON.stringify(merged, null, 2)}\n`)
      fs.writeFileSync(note, `REVIEW_VERDICT=${value}\n`)
    } catch (error) {
      stderr(`review-verdict: cannot write pool output: ${error.message}\n`)
      return 2
    }
    stdout(`${value}\n`)
    return 0
  }
  if (command === 'merge') {
    if (
      !parsed.values.out ||
      !file ||
      parsed.values.root !== undefined ||
      parsed.values.note !== undefined ||
      parsed.values['pr-section'] ||
      parsed.values.report
    ) {
      stderr(`review-verdict: bad arguments\n${USAGE}\n`)
      return 2
    }
    const merged = mergeVerdicts([file, ...extra].map(load))
    try {
      fs.writeFileSync(parsed.values.out, `${JSON.stringify(merged, null, 2)}\n`)
    } catch (error) {
      stderr(`review-verdict: cannot write --out: ${error.message}\n`)
      return 2
    }
    stdout(`${merged.status}\n`)
    return merged.status === 'error' ? 2 : 0
  }
  const known = ['validate', 'status', 'render', 'followups', 'resolvable']
  const renderFlags = parsed.values['pr-section'] || parsed.values.report
  if (
    !known.includes(command) ||
    !file ||
    extra.length ||
    parsed.values.out !== undefined ||
    parsed.values.root !== undefined ||
    parsed.values.note !== undefined ||
    (renderFlags && command !== 'render') ||
    (parsed.values['pr-section'] && parsed.values.report)
  ) {
    stderr(`review-verdict: bad arguments\n${USAGE}\n`)
    return 2
  }

  const result = load(file)
  for (const warning of result.warnings) stderr(`review-verdict: warning: ${warning}\n`)
  for (const error of result.errors) stderr(`review-verdict: ${error}\n`)
  const usable = result.errors.length === 0
  const code = usable ? 0 : 2

  if (command === 'validate') {
    if (usable) stdout('valid\n')
    return code
  }
  if (command === 'status') {
    stdout(`${result.status}\n`)
    return code
  }
  if (command === 'render') {
    stdout(`${parsed.values['pr-section'] ? renderPrSection(result) : renderReport(result)}\n`)
    return code
  }
  if (command === 'resolvable') {
    if (!usable || result.status === 'error') return 2
    const candidates = result.verdict.findings
      .filter((f) => f.verified && !f.fixed && !isBlocking(f) && text(f.ref))
      .map(({ ref, severity, introduced, file, line, title }) => ({
        ref,
        severity,
        introduced,
        file,
        line,
        title,
      }))
    stdout(`${JSON.stringify(candidates)}\n`)
    return 0
  }
  if (command === 'followups' && usable) stdout(`${JSON.stringify(followUpCandidates(result))}\n`)
  return code
}

if (isMainModule(import.meta.url)) process.exitCode = main(process.argv.slice(2))
