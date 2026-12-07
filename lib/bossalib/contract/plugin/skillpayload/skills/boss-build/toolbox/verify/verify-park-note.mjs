// verify-park-note.mjs — the operator-facing explanation a verify park leaves on its PR: each park
// code's issue in plain words and the evidence verify saw for it. Also the
// note a pass leaves listing the PR's `## After merge` items, which nothing gates on.
//
// Pure: no subprocess, no filesystem, no `process` reads. verify-gate.mjs `post` gathers the facts
// (the PR body, the derived park label, the extension results, whether the PR has a ticket) and
// upserts the rendered comment, one per head, by the digest its marker carries.

import { createHash } from 'node:crypto'
import { levelNoteLead } from './verify-level.mjs'

import { partialItems, sectionToken, sections } from '../epic/merge-eligibility.mjs'
import { classifyVerifyOutcome } from '../skill-extensions.mjs'

// The issue each park code names in plain words, the category a person reads it as, and whether it
// only asks a person to look. They are the `plain` words, the category and the sign-off flag of the
// same code in lib/bossalib/attention/templates.go (knownParkCodes), so the PR
// comment and the TUI describe a park the same way. Both sides are tested against
// lib/bossalib/attention/testdata/park_code_words.json, which the Go table generates.
export const PARK_CODE_WORDS = Object.freeze({
  'no-receipt': {
    plain:
      'the latest commit has not had an automated build and review, or changed after its review',
    category: 'latest commit not reviewed',
    signOff: true,
    decidingPriority: true,
  },
  'repair-exhausted': {
    plain: 'automatic repair gave up on this PR',
    category: 'repair exhausted',
    signOff: false,
    decidingPriority: false,
  },
  'always-human-path': {
    plain: "touches a path that always needs a person's sign-off",
    category: 'protected path',
    signOff: true,
    decidingPriority: true,
  },
  'partial-build': {
    plain: 'only part of the ticket was finished, so the PR is held',
    category: 'partial build',
    signOff: false,
    decidingPriority: true,
  },
  'partial-decision': {
    plain: 'an acceptance criterion was not met and waits on your decision',
    category: 'unmet criterion',
    signOff: true,
    decidingPriority: true,
  },
  // Retired with the PR checklist gate: verify no longer raises it, but parks recorded before then
  // still name it.
  'ledger-open': {
    plain:
      'the PR checklist has open items: unmet acceptance criteria, open follow-ups or questions, a do-not-merge marker, or an unreadable section',
    category: 'open checklist items',
    signOff: false,
    decidingPriority: true,
  },
  'extension-failed': {
    plain: 'a verify extension failed to run',
    category: 'verify extension failed',
    signOff: false,
    decidingPriority: false,
  },
  'cannot-assess': {
    plain: 'verify could not gather the evidence to judge the PR',
    category: 'cannot assess',
    signOff: false,
    decidingPriority: false,
  },
  'no-session': {
    plain: 'verify found no session behind this PR',
    category: 'no session',
    signOff: false,
    decidingPriority: false,
  },
  'worktree-diverged': {
    plain: 'the session worktree is off the PR head and holds work the PR lacks',
    category: 'worktree diverged',
    signOff: false,
    decidingPriority: false,
  },
  'worktree-unsynced': {
    plain: 'verify could not move the session worktree to the PR head',
    category: 'worktree unsynced',
    signOff: false,
    decidingPriority: false,
  },
  'approval-required': {
    plain: 'verify passed; the repository requires an approving review before this PR can merge',
    category: 'required approval',
    signOff: true,
    decidingPriority: true,
  },
  'human-merge': {
    plain: "verify passed; this PR's policy leaves the merge to a person",
    category: 'merge by a person',
    signOff: true,
    decidingPriority: true,
  },
  'verify-post-failed': {
    plain: 'verify could not record its verdict on this commit',
    category: 'verify could not post',
    signOff: false,
    decidingPriority: false,
  },
  'ci-absent': {
    plain:
      'no CI reported on the latest commit, so verify will not merge it; merge it yourself or give it CI',
    category: 'no CI',
    signOff: false,
    decidingPriority: false,
  },
  'trial-policy': {
    plain:
      "verify judged this commit with an operator's trial policy, so its result can never merge",
    category: 'trial policy',
    signOff: false,
    decidingPriority: true,
  },
  'human-review:database': {
    plain: 'a database migration for a person to review',
    category: 'database migration',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:security': {
    plain: 'a security-sensitive change for a person to review',
    category: 'security',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:ui': {
    plain: 'a UI change',
    category: 'UI change',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:policy': {
    plain: "the repo's merge policy holds this change for a person",
    category: 'merge policy',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:judge': {
    plain: 'the verify judge flagged a risk for a person to review',
    category: 'verify judge',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:api-contract': {
    plain: 'an API contract change for a person to review',
    category: 'API contract',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:infra': {
    plain: 'an infrastructure change for a person to review',
    category: 'infrastructure',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:asks': {
    plain: 'a change in an area verify asks a person to review',
    category: 'review area',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:size': {
    plain: 'the change is larger than most merged PRs here',
    category: 'change size',
    signOff: true,
    decidingPriority: true,
  },
  'human-review:unproven': {
    plain: 'some checks have no evidence that they pass',
    category: 'unproven checks',
    signOff: true,
    decidingPriority: true,
  },

  'ticket-needs-person': {
    plain:
      "the ticket is labelled for a person's answer, so verify will not take this PR until it is answered or labelled for build",
    category: 'ticket waits on a person',
    signOff: false,
    decidingPriority: false,
  },
  'ticket-not-selected': {
    plain:
      "the ticket falls outside verify's selection, so verify will not take this PR until it matches or the PR is merged by hand",
    category: 'ticket not selected',
    signOff: false,
    decidingPriority: false,
  },
})

export const UNKNOWN_CODE_WORDS = Object.freeze({
  plain: 'an issue this version of boss does not recognise',
  category: 'an issue this version of boss does not recognise',
  signOff: false,
  decidingPriority: false,
})

// Admission-only legacy codes are known words, but follow reported codes in first-seen order.
const reportOrder = Object.keys(PARK_CODE_WORDS).filter((code) => !code.startsWith('ticket-'))
const wordsOf = (code) =>
  Object.hasOwn(PARK_CODE_WORDS, code) ? PARK_CODE_WORDS[code] : UNKNOWN_CODE_WORDS
function normalizeCodes(raw) {
  const seen = [
    ...new Set(
      raw
        .flatMap((entry) => entry.split(','))
        .map((code) => code.trim())
        .filter(Boolean),
    ),
  ]
  return [
    ...reportOrder.filter((code) => seen.includes(code)),
    ...seen.filter((code) => !reportOrder.includes(code)),
  ]
}
function decidingCode(codes) {
  const failures = codes.filter((code) => !wordsOf(code).signOff)
  const candidates = failures.length ? failures : codes
  if (!failures.length && codes.includes('partial-decision')) return 'partial-decision'
  return (
    candidates.find((code) => wordsOf(code).decidingPriority && code.startsWith('human-review:')) ??
    candidates.find((code) => wordsOf(code).decidingPriority) ??
    candidates[0]
  )
}

/**
 * The verdict attention.ParkVerdict derives, or null for no code. Inputs are operator park codes:
 * parseHumanReasonList already excludes waiting codes; this port does not model waiting labels.
 * @param {string[]} codes
 * @param {{label?: string, evidence?: {url?: string, videoSeconds?: number}|null, openItems?: number}} [options]
 */
export function parkVerdict(codes, { label = '', evidence = null, openItems = 0 } = {}) {
  const code = decidingCode(normalizeCodes(codes))
  if (!code) return null
  const words = wordsOf(code)
  const state = ['human-merge', 'approval-required'].includes(code) ? 'Verified' : 'Not verified'
  const wait = words.signOff ? 'waiting for you' : 'blocked'
  const reason =
    label && labelled(code)
      ? `this PR changes ${label}`
      : code === 'ledger-open'
        ? `the PR checklist has ${openItems === 0 ? 'open items' : `${openItems} open item${openItems === 1 ? '' : 's'}`}`
        : words.plain
  const seconds = Math.round(evidence?.videoSeconds ?? 0)
  const shownEvidence = evidence?.url
    ? `evidence video${(evidence.videoSeconds ?? 0) > 0 ? ` (${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')})` : ''}`
    : ''
  return {
    state,
    wait,
    reason,
    evidence: shownEvidence,
    sentence: [state, wait, reason, shownEvidence].filter(Boolean).join(' · '),
  }
}

/** The categories `codes` fall in, deduped in code order, as a person reads them. */
export function parkCategories(codes) {
  return [...new Set(codes.map((code) => (PARK_CODE_WORDS[code] ?? UNKNOWN_CODE_WORDS).category))]
}

// The words of a phrase that carry meaning: lower-cased, articles dropped.
const meaningOf = (phrase) =>
  phrase
    .toLowerCase()
    .split(/\s+/)
    .filter((word) => word && !['a', 'an', 'the'].includes(word))
    .join(' ')

/**
 * Whether a code's plain words only repeat its category, ignoring case and articles, so a line
 * naming the category already says them. lib/bossalib/attention ParkCodeRestatesCategory is the same
 * rule; both are tested against park_code_words.json.
 */
export const restatesCategory = ({ plain, category }) => meaningOf(plain) === meaningOf(category)

const text = (value) => typeof value === 'string' && value.trim() !== ''
const capitalize = (value) => value.charAt(0).toUpperCase() + value.slice(1)
const LINE_CAP = 300

// One line of quoted PR or extension text: whitespace collapsed, capped, and unable to end the
// comment with a forged marker or to mention anyone.
function quote(value) {
  const flat = String(value ?? '')
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/<!--/g, '&lt;!--')
    .replace(/@/g, '@​')
  return flat.length > LINE_CAP ? `${flat.slice(0, LINE_CAP - 1).trimEnd()}…` : flat
}

const AFTER_MERGE_SHOWN = 20

/**
 * The unchecked `## After merge` items, quoted. Verify never gates on them; it lists them in its
 * notes so a person sees them, and so a pre-merge task filed there by mistake shows before merge.
 */
export function afterMergeItems(body = '') {
  const lines = sections(body).get('after merge')
  if (!Array.isArray(lines)) return []
  return lines.flatMap((line) => {
    const item = line.trim().match(/^- \[ \]\s+(\S.*)$/)
    return item ? [quote(item[1])] : []
  })
}

function afterMergeLines(body) {
  const items = afterMergeItems(body)
  if (!items.length) return []
  const more = items.length - AFTER_MERGE_SHOWN
  return [
    '**After merge, check:**',
    ...items.slice(0, AFTER_MERGE_SHOWN).map((item) => `- ${item}`),
    ...(more > 0 ? [`- …and ${more} more in the PR description.`] : []),
    '',
  ]
}

const FAILURE_WORDS = Object.freeze({
  'timed-out': 'timed out',
  crashed: 'crashed or returned nothing',
  'reported-failure': 'reported a failure',
  'extension-deps-missing':
    'could not load its packages (the trusted base tree has no dependency install)',
  'pass-without-evidence': 'passed without citing any evidence',
  'malformed-result': 'returned a result verify cannot read',
  'extension-dirtied-worktree':
    'changed the worktree (tracked or unignored files, or ignored files it did not declare)',
})

/**
 * The malfunctioning extensions in an `--extension-results` array, one line each: its name, how it
 * failed, and the error text it reported, if any. Null when the results are not an array.
 */
export function extensionFailures(results, { depsMissing = false } = {}) {
  if (!Array.isArray(results)) return null
  const out = []
  for (const entry of results) {
    if (!entry || typeof entry !== 'object') continue
    const outcome = classifyVerifyOutcome({
      depsMissing,
      result: entry.result,
      timedOut: entry.timedOut === true,
      crashed: entry.crashed === true,
      optional: entry.optional === true,
      dirtied: entry.dirtied === true,
    })
    if (outcome.outcome !== 'failed') continue
    const name = text(entry.extension) ? entry.extension : '(unnamed)'
    const changed = Array.isArray(entry.changed) ? entry.changed.filter(text).slice(0, 5) : []
    const error =
      outcome.reason === 'extension-dirtied-worktree' && changed.length > 0
        ? `: ${quote(changed.join(', '))}`
        : text(entry.result?.error)
          ? `: ${quote(entry.result.error)}`
          : ''
    out.push(`\`${quote(name)}\` ${FAILURE_WORDS[outcome.reason] ?? quote(outcome.reason)}${error}`)
  }
  return out
}

/** A bounded, cause-first note for grouping extension malfunctions across PRs. */
export function extensionFailedNoteBody(pr, results) {
  const failures = extensionFailures(results)
  let cause
  if (failures === null) {
    cause = 'The failing extension was not identified because verify had no extension results'
  } else if (failures.length === 0) {
    cause =
      'The failing extension was not identified: no entry in the results failed; an installed extension that left no result, or an unusable verify review, still counts as a failure'
  } else {
    cause = failures.slice(0, 3).join('; ')
    if (failures.length > 3) cause += `; …and ${failures.length - 3} more`
  }
  return `${cause} — verify extension malfunction on PR #${pr}`
}

const UNREADABLE_POLICY_WORDS = Object.freeze({
  missing: 'it does not exist',
  empty: 'it is empty',
  'too-large': 'it is over the size limit',
  'not-utf8': 'it is not UTF-8 text',
  'unsafe-path': 'its path leaves the repository',
  'outside-tree': 'its path leaves the repository',
  'not-a-file': 'it is not a file',
  'no-trusted-tree': 'the base branch could not be read',
})

// Confidence files are agent-written: malformed hold evidence must not break a park post.
function noteHolds(confidence) {
  const holds = confidence?.holds
  const policy = (Array.isArray(holds?.policy) ? holds.policy.slice(0, 16) : []).flatMap(
    (entry) => {
      if (!entry || !text(entry.path)) return []
      const path = quote(entry.path)
      if (entry.kind === 'unreadable' && text(entry.why)) {
        const why = Object.hasOwn(UNREADABLE_POLICY_WORDS, entry.why)
          ? UNREADABLE_POLICY_WORDS[entry.why]
          : quote(entry.why)
        return [
          `The merge policy \`${path}\` on the base branch could not be read (${why}), so this PR waits for a person.`,
        ]
      }
      if (
        entry.kind !== 'rule' ||
        !text(entry.rule) ||
        !text(entry.reason) ||
        typeof entry.verified !== 'boolean' ||
        (entry.ask !== undefined && !text(entry.ask))
      )
        return []
      const rule = quote(entry.rule)
      const reason = quote(entry.reason)
      return [
        entry.verified
          ? `Policy rule “${rule}”: ${reason} (\`${path}\`).`
          : `The judge quoted “${rule}”, which the base branch's merge policy does not contain, so it counts as a hold: ${reason} (\`${path}\`).`,
      ]
    },
  )
  const describers = (Array.isArray(holds?.describers) ? holds.describers.slice(0, 8) : []).flatMap(
    (entry) => {
      if (
        !entry ||
        !text(entry.area) ||
        !text(entry.label) ||
        !text(entry.extension) ||
        (entry.code !== undefined && !text(entry.code)) ||
        (entry.items !== undefined && (!Array.isArray(entry.items) || !entry.items.every(text))) ||
        (entry.more !== undefined && (!Number.isSafeInteger(entry.more) || entry.more < 0)) ||
        (entry.reason !== undefined && !text(entry.reason))
      )
        return []
      const extension = quote(entry.extension)
      const label = quote(entry.label)
      let line
      if (entry.outcome === 'failed' && text(entry.reason)) {
        line = `\`${extension}\` failed on ${label} (${quote(entry.reason)}), so the change counts as breaking.`
      } else if (entry.outcome === 'breaking') {
        const items = entry.items ?? []
        const more = Math.min(
          Number.MAX_SAFE_INTEGER,
          (entry.more ?? 0) + Math.max(0, items.length - 3),
        )
        line = items.length
          ? `\`${extension}\` marked the ${label} change breaking: ${[...items.slice(0, 3).map(quote), ...(more ? [`…and ${more} more`] : [])].join('; ')}.`
          : `\`${extension}\` marked the ${label} change breaking without naming an item.`
      } else return []
      return [{ code: entry.code === undefined ? undefined : quote(entry.code), line }]
    },
  )
  return { policy, describers }
}

/** Decisions shared by the park note and proof page. */
export function partialDecisionTicks(body) {
  const partial = partialItems(body)
  if (partial.kind !== 'decision') return []
  return partial.items.map((item) => ({
    text: item.criterion,
    why: item.reason,
    suggestion:
      'Accept and merge: approve this head with the criterion not done; or send back / reopen the ticket with what is needed. The confidence grade covers the shipped code, not whether the ticket is complete.',
    done: false,
  }))
}

/** The evidence lines for one park code. */
function evidenceFor(code, facts, holds) {
  if (code === 'human-review:policy') return holds.policy
  if (code === 'verify-post-failed')
    return (facts.postFailureNotes ?? []).map((note) =>
      quote(note.detail ?? note.evidence ?? note.title),
    )
  if (code === 'repair-exhausted' && facts.repairRounds) {
    const describe = (blocker) => {
      const severity = text(blocker.severity) ? `${quote(blocker.severity)} ` : ''
      const location = text(blocker.file)
        ? `${quote(blocker.file)}${blocker.line == null ? '' : `:${quote(blocker.line)}`} `
        : ''
      return `${severity}${location}${quote(blocker.summary ?? blocker.id)}`
    }
    return [
      ...(facts.repairRounds.repeatNotFixable ?? []).map(
        (blocker) => `${describe(blocker)} — not fixable twice: ${quote(blocker.reason)}.`,
      ),
      ...(facts.repairRounds.notFixable ?? []).map(
        (blocker) =>
          `${describe(blocker)} — not fixable: ${quote(blocker.reason)} (round ${quote(blocker.round)}).`,
      ),
      ...(facts.blockers?.blockers ?? []).map((blocker) => `Still blocking: ${describe(blocker)}.`),
    ]
  }
  if (code === 'partial-decision')
    return partialDecisionTicks(facts.body).flatMap((item) => [
      `${quote(item.text)} — reason: ${quote(item.why)}`,
      item.suggestion,
    ])
  if (code === 'partial-build') {
    const line = sectionToken(facts.body, 'partial')
    return [
      line ? `\`## Partial\` reads: ${quote(line)}` : `The title reads: ${quote(facts.title)}`,
    ]
  }
  if (code === 'no-receipt') return ['No automated build and review has passed on this commit.']
  if (code === 'extension-failed') {
    const failures = extensionFailures(facts.extensionResults, {
      depsMissing: facts.trustedDepsMissing,
    })
    if (failures === null)
      return ["The extensions' results were not available when this comment was written."]
    return failures.length > 0
      ? failures
      : ['No extension in the results failed; one that ran but left no result counts as failed.']
  }
  return []
}

// Whether a code's evidence is the park label: the operator's words for the paths it matched.
const labelled = (code) => code === 'always-human-path' || code.startsWith('human-review:')

/**
 * The park label as one top-level line, or none. Every labelled code shares the one label, so it
 * is said once, before the codes, and never under a code whose own line was dropped.
 */
function labelBlocks(codes, facts) {
  if (!text(facts.label) || !codes.some(labelled)) return []
  return [{ line: null, evidence: [`The change touches ${quote(facts.label)}.`] }]
}

// GitHub refuses a comment over 65,536 characters; the note stays under NOTE_CHAR_LIMIT, with room
// left for the marker line.
export const NOTE_CHAR_LIMIT = 60_000
const MARKER_RESERVE = 160
const MORE_RESERVE = 32
const blockReserve = (blocks) =>
  blocks.reduce((sum, block) => sum + (block.line?.length ?? 0) + 1 + MORE_RESERVE, 0)

// Keep the level and reasons first, then as many Low asks as the rest of the note leaves room for.
function fitConfidenceLead(confidence, room) {
  const lines = levelNoteLead(confidence).map(quote)
  const askCount = confidence.level === 'low' ? confidence.asks.length : 0
  const out = lines.slice(0, lines.length - askCount)
  room -= out.reduce((sum, line) => sum + line.length + 1, 0)
  const asks = lines.slice(lines.length - askCount)
  for (const [index, line] of asks.entries()) {
    const remaining = asks.length - index - 1
    const more = remaining ? `- …and ${remaining} more review asks.` : ''
    if (line.length + 1 + (more ? more.length + 1 : 0) > room) {
      out.push(`- …and ${asks.length - index} more review asks.`)
      break
    }
    out.push(line)
    room -= line.length + 1
  }
  return out
}

// The code lines and as much evidence as fits in what `used` leaves of NOTE_CHAR_LIMIT, in order;
// each code whose evidence was cut ends with how many lines it lost. A code with no line of its own
// lists its evidence at the top level.
function fitEvidence(blocks, used) {
  let room = NOTE_CHAR_LIMIT - used - blockReserve(blocks)
  const out = []
  for (const { line, evidence } of blocks) {
    const indent = line ? '  - ' : '- '
    if (line) out.push(line)
    let kept = 0
    for (const entry of evidence) {
      if (indent.length + entry.length + 1 > room) break
      room -= indent.length + entry.length + 1
      out.push(`${indent}${entry}`)
      kept++
    }
    if (kept < evidence.length) {
      room = 0
      out.push(`${indent}…and ${evidence.length - kept} more.`)
    }
  }
  return out
}

/**
 * The machine-readable line naming the park's codes exactly, for readers of the comment that need
 * them; the note itself names each code by its category. `<` and `>` are escaped so no code can
 * close the comment early.
 */
export function parkCodesLine(codes) {
  const json = JSON.stringify(codes).replace(/</g, '\\u003c').replace(/>/g, '\\u003e')
  return `<!-- boss-park-codes: ${json} -->`
}

/** Full ordered ask names for this head; escape labels so they cannot close the comment. */
export function parkAsksLine(headSha, asks) {
  const json = JSON.stringify({ head: headSha, asks })
    .replace(/</g, '\\u003c')
    .replace(/>/g, '\\u003e')
    .replace(/@/g, '\\u0040')
  return `<!-- boss-park-asks: ${json} -->`
}

export const PARK_CODES_LINE = /^<!-- boss-park-codes: (\[.*\]) -->$/

export function parkNoteMarker(headSha, digest) {
  return `<!-- boss-park-note head=${headSha} digest=${digest} -->`
}

// A note written while the PR checklist gate existed may carry a `ledger=` fingerprint; it still
// reads as that head's note.
export const PARK_NOTE_MARKER =
  /^<!-- boss-park-note head=([0-9a-fA-F]{40}) digest=([0-9a-f]{16})(?: ledger=[0-9a-f]{16})? -->$/

/**
 * The park note for `codes` on `headSha`: `{body, digest}`. `facts` carries `title`, `body` (the
 * PR's), `label` (the derived park label), `extensionResults` (the parsed results array, or
 * undefined when the post was not given one), `ticketless` (no tracker ticket behind the PR),
 * `repairRounds` (counted rounds and not-fixable outcomes) and `blockers` (the validated blocker
 * file for the parked head). `facts.confidence.holds` carries quoted policy and describer evidence.
 * The digest covers the note, so an unchanged note is never rewritten.
 */
export function parkNote({ codes, headSha, facts = {} }) {
  codes = normalizeCodes(codes)
  const verdict = parkVerdict(codes, { label: facts.label })
  const deciding = decidingCode(codes)
  const holds = noteHolds(facts.confidence)
  const head = [`**${quote(verdict?.sentence)}** on \`${headSha.slice(0, 12)}\`.`, '']
  const blocks = (
    verdict?.reason === `this PR changes ${facts.label}` ? [] : labelBlocks(codes, facts)
  ).concat(
    codes.map((code) => {
      const words = wordsOf(code)
      return {
        line:
          code === deciding && verdict?.reason === words.plain
            ? null
            : `- ${capitalize(words.plain)}.`,
        evidence: [
          ...evidenceFor(code, facts, holds),
          ...holds.describers.filter((entry) => entry.code === code).map((entry) => entry.line),
        ],
      }
    }),
  )
  const unmatched = holds.describers.filter((entry) => !codes.includes(entry.code))
  if (unmatched.length) blocks.push({ line: null, evidence: unmatched.map((entry) => entry.line) })
  if (facts.secondJudgeLines?.length)
    blocks.push({ line: null, evidence: facts.secondJudgeLines.map(quote) })
  const tail = ['', ...afterMergeLines(facts.body)]
  if (facts.ticketless === true)
    tail.push('This PR has no tracker ticket, so no ticket was updated.', '')
  tail.push(
    'An approval waives exactly what is listed above, on this commit only. A new push is judged afresh.',
  )
  tail.push('', parkCodesLine(codes))
  if (facts.confidence) {
    const room =
      NOTE_CHAR_LIMIT -
      [...head, ...tail].join('\n').length -
      MARKER_RESERVE -
      blockReserve(blocks) -
      1
    head.unshift(...fitConfidenceLead(facts.confidence, room), '')
  }
  if (facts.confidence?.asks?.length) {
    const line = parkAsksLine(
      headSha,
      facts.confidence.asks.map((ask) => ask.label),
    )
    // Keep the visible checklist's space. Never publish a partial machine ask list: readers
    // retain the bounded status label when this additional line cannot fit.
    if (
      [...head, ...tail, line].join('\n').length + MARKER_RESERVE + blockReserve(blocks) <
      NOTE_CHAR_LIMIT
    )
      tail.push(line)
  }
  const content = [
    ...head,
    ...fitEvidence(blocks, [...head, ...tail].join('\n').length + MARKER_RESERVE),
    ...tail,
  ].join('\n')
  const digest = createHash('sha256').update(content).digest('hex').slice(0, 16)
  return { body: `${content}\n\n${parkNoteMarker(headSha, digest)}`, digest }
}

function afterMergeMarker(headSha, digest) {
  return `<!-- boss-after-merge head=${headSha} digest=${digest} -->`
}

export const AFTER_MERGE_MARKER =
  /^<!-- boss-after-merge head=([0-9a-fA-F]{40}) digest=([0-9a-f]{16}) -->$/

/**
 * The note a pass on `headSha` leaves when the PR body lists `## After merge` items: `{body,
 * digest}`, or null when it lists none. The digest covers the note, so an unchanged one is never
 * rewritten.
 */
export function afterMergeNote({ headSha, body = '' }) {
  const lines = afterMergeLines(body)
  if (!lines.length) return null
  const content = [
    `**This PR passed verification** on \`${headSha.slice(0, 12)}\`. Nothing below holds the merge.`,
    '',
    ...lines,
  ]
    .join('\n')
    .trimEnd()
  const digest = createHash('sha256').update(content).digest('hex').slice(0, 16)
  return { body: `${content}\n\n${afterMergeMarker(headSha, digest)}`, digest }
}
