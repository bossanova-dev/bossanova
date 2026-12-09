// plan-scratch-paths.mjs
//
// The canonical declaration of the plan-scratch contract: where a planning run's
// scratch lives, and what every artifact in it is called.
//
// Two properties make this file the single source of truth rather than a fifth
// hand-maintained copy of a filename list:
//
//   1. **Every artifact is addressable.** A step that tells an agent to write
//      scratch to a path it has to invent produces a name no cleanup can match.
//      Each family below is a declared name, including the four that used to be
//      written through a placeholder: the guard safe source, the composed
//      description, the dependency-scan input, and the epic parent overview.
//   2. **Scratch is addressed by run, not by issue.** Two runs can plan the same
//      ticket at the same time, so an issue-id prefix does not separate this
//      run's scratch from a concurrent peer's — only the run id does. Everything
//      scratch artifact lives under `runScratchDir(runId)`, which makes cleanup one
//      recursive removal of a directory no peer can be inside. Its skill pin is a
//      run-scoped sibling so it survives scratch cleanup.
//
// The published skill markdown cites these names as templates (`<ISSUE-ID>`,
// `<slug>`, …). `planScratchToken` reads a token in either form — templated as
// written in the payload, or concrete as written on disk — which is what lets a
// ratchet test assert that every `.linear-plans/…` token in the payload resolves
// to a declared family.

import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { issueSlug } from './plan-slug.mjs'
import { isMainModule } from '../main-module.mjs'

/** The self-ignoring scratch root, relative to the repository root. */
export const PLAN_SCRATCH_ROOT = '.linear-plans'
export const PLAN_SCRATCH_IGNORE_FILE = '.gitignore'
export const PLAN_SCRATCH_IGNORE_CONTENT = '# Written by boss-plan for plan scratch.\n*\n'

/** Ensure scratch ignores itself without replacing operator-owned rules. */
export function ensurePlanScratchRoot(root = PLAN_SCRATCH_ROOT) {
  mkdirSync(root, { recursive: true })
  try {
    writeFileSync(join(root, PLAN_SCRATCH_IGNORE_FILE), PLAN_SCRATCH_IGNORE_CONTENT, { flag: 'wx' })
    return { root, created: true }
  } catch (err) {
    if (err.code !== 'EEXIST') throw err
    return { root, created: false }
  }
}

/** Every run scratch directory is this prefix followed by the run id. */
export const RUN_SCRATCH_DIR_PREFIX = 'run-'
export const PLAN_PIN_DIR_PREFIX = 'pin-'

/**
 * @typedef {object} PlanScratchFamily
 * @property {string} family    stable key callers pass to `planScratchPath`
 * @property {string} template  the basename as the published payload cites it
 * @property {string} purpose   what the artifact is, for the reader of a diff
 * @property {(parts: Record<string, string>) => string} basename concrete builder
 * @property {RegExp} pattern   matches a normalized templated or concrete basename
 */

// A single path segment: either a normalized `<placeholder>` or a literal run of
// name characters. It deliberately excludes `.` so that a suffix such as
// `.image-guard-orig.md` can never be swallowed into the segment before it.
const SEG = '(?:§|[A-Za-z0-9][A-Za-z0-9_-]*)'

const seg = (s) => s.replace(/SEG/g, SEG)

/** Collapse every `<placeholder>` to one sentinel character. */
function normalizeToken(token) {
  let out = String(token)
  for (let i = 0; i < 8; i += 1) {
    const next = out.replace(/<[^<>]*>/g, '§')
    if (next === out) break
    out = next
  }
  return out
}

function fam(family, template, purpose, basename, pattern) {
  return { family, template, purpose, basename, pattern: new RegExp(seg(pattern)) }
}

/**
 * Every scratch artifact a planning run may write, most specific first —
 * `planScratchToken` returns the first family whose pattern matches, so a child
 * variant must be declared before the parent form it shares a suffix with.
 * @type {PlanScratchFamily[]}
 */
export const PLAN_SCRATCH_FAMILIES = [
  fam(
    'plan-readback',
    '<ISSUE-ID>.plan-readback.md',
    "the plan bytes read back from the tracker's plan record, which the plan contract checks re-read",
    ({ issueId }) => `${issueId}.plan-readback.md`,
    '^SEG\\.plan-readback\\.md$',
  ),
  ...[
    ['draft-tier', 'the drafting tier the drafter selected and its re-triage history'],
    ['blocker-graph', 'the bounded downstream graph used to screen blocking writes'],
    ['sibling-edges', 'the sibling split edge proposals screened before writing'],
    ['recheck', 'the fresh issue payload at a planning write boundary'],
    ['claim-comments', 'the fresh comments used for planning claim arbitration'],
    ['claim-liveness', 'the fresh terminal-owner evidence used for planning claim arbitration'],
    [
      'claim-receipt',
      "the planning claim's token, issue id and posted comment id, read by every later claim step",
    ],
  ].map(([family, purpose]) =>
    fam(
      family,
      `<ISSUE-ID>.${family}.json`,
      purpose,
      ({ issueId }) => `${issueId}.${family}.json`,
      `^SEG\\.${family}\\.json$`,
    ),
  ),
  fam(
    'precheck',
    '<ISSUE-ID>.precheck.json',
    'the selected issue payload the idempotence precheck reads',
    ({ issueId }) => `${issueId}.precheck.json`,
    '^SEG\\.precheck\\.json$',
  ),
  fam(
    'draft-returned',
    '<ISSUE-ID>.draft-returned.json',
    "the drafting dispatch's returned metadata object, written verbatim by the orchestrator's file tool",
    ({ issueId }) => `${issueId}.draft-returned.json`,
    '^SEG\\.draft-returned\\.json$',
  ),
  fam(
    'draft-metadata',
    '<ISSUE-ID>.draft-metadata.json',
    'the bounded metadata a drafting dispatch returns',
    ({ issueId }) => `${issueId}.draft-metadata.json`,
    '^SEG\\.draft-metadata\\.json$',
  ),
  fam(
    'current-labels',
    '<ISSUE-ID>.current-labels.json',
    "the issue's current labels read at a Phase 4 label write",
    ({ issueId }) => `${issueId}.current-labels.json`,
    '^SEG\\.current-labels\\.json$',
  ),
  fam(
    // The LIVENESS artifact of an awaited dispatch: the worker (or a gate wrapper around one long
    // command it is blocked inside) touches this while it is still working, and the await side
    // reads it to tell a live dispatch from a dead one. It is declared here rather than invented at
    // the dispatch site for the same reason every other family is — a name outside this registry is
    // one no cleanup and no TTL reap can match. It is deliberately NOT the run-file sentinel: the
    // sentinel records a TERMINAL decision exactly once, so its mtime is the seed's and never moves
    // while the dispatch works.
    'dispatch-heartbeat',
    '<ISSUE-ID>.dispatch-heartbeat.json',
    'the liveness artifact an awaited dispatch touches while it is still working',
    ({ issueId }) => `${issueId}.dispatch-heartbeat.json`,
    '^SEG\\.dispatch-heartbeat\\.json$',
  ),
  fam(
    'premises',
    '<ISSUE-ID>.premises.json',
    'the premise list the plan depends on',
    ({ issueId }) => `${issueId}.premises.json`,
    '^SEG\\.premises\\.json$',
  ),
  fam(
    'premise-report',
    '<ISSUE-ID>.premise-report.json',
    "the premise re-check's exit status and report, which write-back verification honours",
    ({ issueId }) => `${issueId}.premise-report.json`,
    '^SEG\\.premise-report\\.json$',
  ),
  fam(
    'premise-states',
    '<ISSUE-ID>.premise-states.json',
    'the live states those premises were re-read at',
    ({ issueId }) => `${issueId}.premise-states.json`,
    '^SEG\\.premise-states\\.json$',
  ),
  fam(
    'deps-input',
    '<ISSUE-ID>.deps-in.json',
    'the dependency-scan input (candidates + subject areas)',
    ({ issueId }) => `${issueId}.deps-in.json`,
    '^SEG\\.deps-in\\.json$',
  ),
  fam(
    'candidates',
    '<ISSUE-ID>.candidates.json',
    'the fetched dependency candidates, each with the full description the list op truncates',
    ({ issueId }) => `${issueId}.candidates.json`,
    '^SEG\\.candidates\\.json$',
  ),
  fam(
    'open-prs',
    '<ISSUE-ID>.open-prs.json',
    'the open-PR snapshot with changed files that recon and the dependency scan compare against',
    ({ issueId }) => `${issueId}.open-prs.json`,
    '^SEG\\.open-prs\\.json$',
  ),
  fam(
    'write-description-descriptor',
    '<ISSUE-ID>.write-description.json',
    'the descriptor the tracker write-description verb emits, read for its explicit outcome',
    ({ issueId }) => `${issueId}.write-description.json`,
    '^SEG\\.write-description\\.json$',
  ),
  fam(
    'siblings-in',
    '<ISSUE-ID>.siblings-in.json',
    "the sibling-split input: source, parent, siblings and the parent's children",
    ({ issueId }) => `${issueId}.siblings-in.json`,
    '^SEG\\.siblings-in\\.json$',
  ),
  fam(
    'siblings-created',
    '<ISSUE-ID>.siblings-created.json',
    'each sibling key mapped to the issue id created or reused for it',
    ({ issueId }) => `${issueId}.siblings-created.json`,
    '^SEG\\.siblings-created\\.json$',
  ),
  fam(
    'siblings-readback',
    '<ISSUE-ID>.siblings-readback.json',
    'each sibling key mapped to the issue read back after filing',
    ({ issueId }) => `${issueId}.siblings-readback.json`,
    '^SEG\\.siblings-readback\\.json$',
  ),
  fam(
    'sibling-body',
    '<ISSUE-ID>.sibling-<key>.md',
    'one sibling shell body plan-sibling-split.mjs renders for create-issue',
    ({ issueId, key }) => `${issueId}.sibling-${key}.md`,
    '^SEG\\.sibling-SEG\\.md$',
  ),
  fam(
    'epic-spec',
    '<ISSUE-ID>.epic-spec.json',
    'the serialized epic decomposition spec',
    ({ issueId }) => `${issueId}.epic-spec.json`,
    '^SEG\\.epic-spec\\.json$',
  ),
  fam(
    'epic-reverify-payload',
    '<ISSUE-ID>.epic-reverify-payload-<PART>.json',
    'a saved tracker issue payload the epic-reverify-bundle verb reads',
    (parts) =>
      'childId' in parts
        ? `${parts.issueId}.epic-reverify-payload-child-${parts.childId}.json`
        : `${parts.issueId}.epic-reverify-payload-${parts.part}.json`,
    '^SEG\\.epic-reverify-payload-(?:parent|children|child-SEG|§)\\.json$',
  ),
  fam(
    'epic-reverify',
    '<ISSUE-ID>.epic-reverify.json',
    'the hydrated tracker bundle the epic reverify reads',
    ({ issueId }) => `${issueId}.epic-reverify.json`,
    '^SEG\\.epic-reverify\\.json$',
  ),
  fam(
    // The child fan-out route (plan-child-fanout.mjs): the selected issue plus every child, each
    // hydrated with get_issue, that `route` and `init` read.
    'fanout-route',
    '<ISSUE-ID>.fanout-route.json',
    'the hydrated parent + children bundle the child fan-out route and init read',
    ({ issueId }) => `${issueId}.fanout-route.json`,
    '^SEG\\.fanout-route\\.json$',
  ),
  fam(
    'fanout-ledger',
    '<ISSUE-ID>.fanout-ledger.json',
    "the child fan-out's only state: per-child status, order and scratch",
    ({ issueId }) => `${issueId}.fanout-ledger.json`,
    '^SEG\\.fanout-ledger\\.json$',
  ),
  fam(
    'attachment-headers',
    '<ISSUE-ID>.attachment-headers-<n>.json',
    'signed upload headers for one plan attachment PUT',
    ({ issueId, n }) => `${issueId}.attachment-headers-${n}.json`,
    '^SEG\\.attachment-headers-SEG\\.json$',
  ),
  fam(
    'attachment-list',
    '<ISSUE-ID>.attachment-list-<n>.json',
    'the fresh attachment list one plan-attachment supersede selection reads',
    ({ issueId, n }) => `${issueId}.attachment-list-${n}.json`,
    '^SEG\\.attachment-list-SEG\\.json$',
  ),
  ...['description', 'plan'].map((kind) =>
    fam(
      `child-${kind}-draft`,
      `<ISSUE-ID>.child-key-<key>.${kind}.md`,
      `an epic child's composed ${kind} before the child has an id`,
      ({ issueId, key }) => `${issueId}.child-key-${key}.${kind}.md`,
      `^SEG\\.child-key-SEG\\.${kind}\\.md$`,
    ),
  ),
  fam(
    'child-precheck',
    '<ISSUE-ID>.child-<CHILD-ID>.precheck.json',
    "a fanned-out child's post-settle payload the idempotence check reads",
    ({ issueId, childId }) => `${issueId}.child-${childId}.precheck.json`,
    '^SEG\\.child-SEG\\.precheck\\.json$',
  ),
  fam(
    'child-image-guard-orig',
    '<ISSUE-ID>.child-<CHILD-ID>.image-guard-orig.md',
    "a child's raw-description snapshot for the image-parity guard",
    ({ issueId, childId }) => `${issueId}.child-${childId}.image-guard-orig.md`,
    '^SEG\\.child-SEG\\.image-guard-orig\\.md$',
  ),
  fam(
    'child-image-guard-new',
    '<ISSUE-ID>.child-<CHILD-ID>.image-guard-new.md',
    "a child's composed description, as the image-parity guard reads it",
    ({ issueId, childId }) => `${issueId}.child-${childId}.image-guard-new.md`,
    '^SEG\\.child-SEG\\.image-guard-new\\.md$',
  ),
  fam(
    'child-image-guard-stored',
    '<ISSUE-ID>.child-<CHILD-ID>.image-guard-stored.md',
    "a child's description read back from the tracker for the epic reverify",
    ({ issueId, childId }) => `${issueId}.child-${childId}.image-guard-stored.md`,
    '^SEG\\.child-SEG\\.image-guard-stored\\.md$',
  ),
  fam(
    'child-attachment-guard-orig',
    '<ISSUE-ID>.child-<CHILD-ID>.attachment-guard-orig.md',
    "a child's redacted safe source for the verbatim check",
    ({ issueId, childId }) => `${issueId}.child-${childId}.attachment-guard-orig.md`,
    '^SEG\\.child-SEG\\.attachment-guard-orig\\.md$',
  ),
  fam(
    'snapshot-source',
    '<ISSUE-ID>.snapshot-source.md',
    'the raw stored description, which is also the first-save base and the stale input',
    ({ issueId }) => `${issueId}.snapshot-source.md`,
    '^SEG\\.snapshot-source\\.md$',
  ),
  fam(
    'snapshot-receipt',
    '<ISSUE-ID>.snapshot-receipt.json',
    'the snapshot extract receipt recording carried and dropped sections',
    ({ issueId }) => `${issueId}.snapshot-receipt.json`,
    '^SEG\\.snapshot-receipt\\.json$',
  ),
  fam(
    'image-guard-orig',
    '<ISSUE-ID>.image-guard-orig.md',
    'the reporter-content snapshot the drafter copies under Original notes',
    ({ issueId }) => `${issueId}.image-guard-orig.md`,
    '^SEG\\.image-guard-orig\\.md$',
  ),
  fam(
    'image-guard-new',
    '<ISSUE-ID>.image-guard-new.md',
    'the composed description, as the orchestrator hands it to the guard',
    ({ issueId }) => `${issueId}.image-guard-new.md`,
    '^SEG\\.image-guard-new\\.md$',
  ),
  fam(
    'image-guard-base',
    '<ISSUE-ID>.image-guard-base.md',
    'the stored description read before editing the second save, the write-description --base-file',
    ({ issueId }) => `${issueId}.image-guard-base.md`,
    '^SEG\\.image-guard-base\\.md$',
  ),
  fam(
    'read-receipt',
    '<ISSUE-ID>.read-receipt.json',
    'the receipt of the latest settle-aware description read',
    ({ issueId }) => `${issueId}.read-receipt.json`,
    '^SEG\\.read-receipt\\.json$',
  ),
  fam(
    'image-guard-final',
    '<ISSUE-ID>.image-guard-final.md',
    "the exact bytes of the run's final description save, the write-back check's intended input",
    ({ issueId }) => `${issueId}.image-guard-final.md`,
    '^SEG\\.image-guard-final\\.md$',
  ),
  fam(
    'image-guard-stored',
    '<ISSUE-ID>.image-guard-stored.md',
    "the description read back from the tracker, the write-back check's stored input",
    ({ issueId }) => `${issueId}.image-guard-stored.md`,
    '^SEG\\.image-guard-stored\\.md$',
  ),
  fam(
    'attachment-guard-orig',
    '<ISSUE-ID>.attachment-guard-orig.md',
    'the redacted safe source the verbatim check is anchored against',
    ({ issueId }) => `${issueId}.attachment-guard-orig.md`,
    '^SEG\\.attachment-guard-orig\\.md$',
  ),
  fam(
    'description',
    '<ISSUE-ID>.description.md',
    'the description body a drafting dispatch composes, assembled as bytes',
    ({ issueId }) => `${issueId}.description.md`,
    '^SEG\\.description\\.md$',
  ),
  fam(
    'epic-overview',
    '<ISSUE-ID>.epic-overview.md',
    'the epic parent overview composed before the parent is repurposed',
    ({ issueId }) => `${issueId}.epic-overview.md`,
    '^SEG\\.epic-overview\\.md$',
  ),
  fam(
    'child-plan-rejected',
    '<PARENT>-child-<key>.md.rejected',
    'a rejected child plan retained as a structure artifact',
    ({ parentId, key }) => `${parentId}-child-${key}.md.rejected`,
    '^SEG-child-SEG\\.md\\.rejected$',
  ),
  fam(
    'child-plan',
    '<PARENT>-child-<key>.md',
    "one epic child's full plan text; the epic spec key appears once",
    ({ parentId, key }) => `${parentId}-child-${key}.md`,
    '^SEG-child-SEG\\.md$',
  ),
  // Extension envelopes use declared names so run cleanup and TTL reap cover them.
  // role is the extension's marker role; name is its descriptor name.
  fam(
    'extension-heartbeat',
    '<ISSUE-ID>.ext-<role>-<name>.heartbeat.json',
    'the liveness artifact one dispatched extension touches while working',
    ({ issueId, role, name }) => `${issueId}.ext-${role}-${name}.heartbeat.json`,
    '^SEG\\.ext-SEG-SEG\\.heartbeat\\.json$',
  ),
  fam(
    'extension-out',
    '<ISSUE-ID>.ext-<role>-<name>.json',
    'the result envelope one dispatched extension writes',
    ({ issueId, role, name }) => `${issueId}.ext-${role}-${name}.json`,
    '^SEG\\.ext-SEG-SEG\\.json$',
  ),
  fam(
    'extension-tmp',
    '<ISSUE-ID>.ext-<role>-<name>.tmp',
    'the scratch directory one dispatched extension writes inside',
    ({ issueId, role, name }) => `${issueId}.ext-${role}-${name}.tmp`,
    '^SEG\\.ext-SEG-SEG\\.tmp$',
  ),
  fam(
    'plan-rejected',
    '<ISSUE-ID>-<title-slug>.md.rejected',
    'a rejected single-ticket plan retained as a structure artifact',
    ({ issueId, title }) => `${issueSlug(issueId, title)}.md.rejected`,
    '^SEG-SEG\\.md\\.rejected$',
  ),
  fam(
    'plan',
    '<ISSUE-ID>-<title-slug>.md',
    'the single-ticket plan text',
    ({ issueId, title }) => `${issueSlug(issueId, title)}.md`,
    '^SEG-SEG\\.md$',
  ),
]

const FAMILY_BY_KEY = new Map(PLAN_SCRATCH_FAMILIES.map((f) => [f.family, f]))

/** @returns {PlanScratchFamily|null} */
export function planScratchFamily(family) {
  return FAMILY_BY_KEY.get(family) ?? null
}

/**
 * This run's scratch directory. Cleanup removes exactly this directory, which is
 * why no peer run's artifact can be reached by it.
 * @param {string} runId
 * @param {string} [root]
 * @returns {string}
 */
export function runScratchDir(runId, root = PLAN_SCRATCH_ROOT) {
  return join(root, `${RUN_SCRATCH_DIR_PREFIX}${scratchRunId(runId)}`)
}

/** @param {string} runId */
function scratchRunId(runId) {
  const id = String(runId ?? '').trim()
  if (!id) throw new Error('plan-scratch-paths: runScratchDir requires a run id')
  if (id.includes('/') || id === '.' || id === '..') {
    throw new Error(`plan-scratch-paths: invalid run id ${JSON.stringify(runId)}`)
  }
  return id
}

/** This run's skill pin, a sibling that survives run-scratch cleanup.
 * @param {string} runId
 * @param {string} [root]
 */
export function runPinDir(runId, root = PLAN_SCRATCH_ROOT) {
  return join(root, `${PLAN_PIN_DIR_PREFIX}${scratchRunId(runId)}`)
}

/**
 * Build and validate a declared artifact's basename.
 * @param {string} family
 * @param {Record<string, string>} [parts]
 * @returns {string}
 */
export function planScratchBasename(family, parts = {}) {
  const declared = planScratchFamily(family)
  if (!declared) {
    throw new Error(
      `plan-scratch-paths: undeclared scratch family ${JSON.stringify(family)} — ` +
        `declare it in PLAN_SCRATCH_FAMILIES rather than inventing a name`,
    )
  }
  if ('slug' in parts) {
    throw new Error(
      `plan-scratch-paths: family ${family} refuses slug parts; the registry computes slugs itself`,
    )
  }
  const basename = declared.basename(
    new Proxy(parts, {
      get(target, key) {
        const value = Reflect.get(target, key)
        if (value === undefined) {
          throw new Error(
            `plan-scratch-paths: family ${family} produced an unusable basename: missing ${String(key)}`,
          )
        }
        return value
      },
    }),
  )
  if (basename.includes('/')) {
    throw new Error(
      `plan-scratch-paths: family ${family} produced an unusable basename ${JSON.stringify(basename)}`,
    )
  }
  return basename
}

/**
 * Resolve one declared artifact inside this run's scratch directory.
 * @param {string} runId
 * @param {string} family
 * @param {Record<string, string>} [parts] template values (issueId, title, …)
 * @param {string} [root]
 * @returns {string}
 */
export function planScratchPath(runId, family, parts = {}, root = PLAN_SCRATCH_ROOT) {
  return join(runScratchDir(runId, root), planScratchBasename(family, parts))
}

/** Expand one level of `{a,b}` alternation, as a shell would. */
function expandBraces(token) {
  const m = /\{([^{}]*)\}/.exec(token)
  if (!m) return [token]
  return m[1]
    .split(',')
    .flatMap((choice) =>
      expandBraces(token.slice(0, m.index) + choice + token.slice(m.index + m[0].length)),
    )
}

/**
 * Classify one `.linear-plans/…` path token exactly as the published payload
 * writes it. Brace alternations expand, so a token naming several artifacts is
 * accepted only when *every* branch resolves.
 * @param {string} token
 * @returns {{ok: true, kind: 'root'|'run-dir'|'artifact'|'pin', families: string[]}
 *          |{ok: false, reason: string}}
 */
export function planScratchToken(token) {
  const raw = String(token ?? '').trim()
  if (!raw) return { ok: false, reason: 'empty token' }
  const branches = expandBraces(raw)
  const families = []
  /** @type {'root'|'run-dir'|'artifact'|'pin'} */
  let kind = 'artifact'
  for (const branch of branches) {
    const normalized = normalizeToken(branch).replace(/\/+$/, '')
    if (normalized === PLAN_SCRATCH_ROOT) {
      kind = 'root'
      continue
    }
    if (!normalized.startsWith(`${PLAN_SCRATCH_ROOT}/`)) {
      return { ok: false, reason: `not a plan-scratch path: ${branch}` }
    }
    const rest = normalized.slice(PLAN_SCRATCH_ROOT.length + 1)
    const runDirPattern = new RegExp(seg(`^${RUN_SCRATCH_DIR_PREFIX}SEG$`))
    const slash = rest.indexOf('/')
    const head = slash === -1 ? rest : rest.slice(0, slash)
    const pinPattern = new RegExp(seg(`^${PLAN_PIN_DIR_PREFIX}SEG$`))
    if (pinPattern.test(head)) {
      const nested = slash === -1 ? '' : rest.slice(slash + 1)
      if (
        nested &&
        ((nested !== 'boss-plan' && !nested.startsWith('boss-plan/')) ||
          nested.split('/').some((part) => part === '..' || part === '.' || part.includes('\\')))
      ) {
        return { ok: false, reason: `${branch} nests outside the pinned skill` }
      }
      kind = 'pin'
      families.push('skill-pin')
      continue
    }
    if (!runDirPattern.test(head)) {
      return {
        ok: false,
        reason:
          `${branch} is not addressed under ${PLAN_SCRATCH_ROOT}/${RUN_SCRATCH_DIR_PREFIX}<RUN-ID>/ — ` +
          'per-run scratch must be run-scoped so cleanup cannot reach a concurrent run',
      }
    }
    if (slash === -1) {
      kind = 'run-dir'
      continue
    }
    const basename = rest.slice(slash + 1)
    if (basename.includes('/')) {
      return { ok: false, reason: `${branch} nests below the run scratch directory` }
    }
    const declared = PLAN_SCRATCH_FAMILIES.find((f) => f.pattern.test(basename))
    if (!declared) {
      return {
        ok: false,
        reason:
          `${branch} resolves to no declared scratch family — ` +
          'add it to PLAN_SCRATCH_FAMILIES rather than inventing a name',
      }
    }
    families.push(declared.family)
  }
  return { ok: true, kind, families }
}

if (isMainModule(import.meta.url)) {
  const [cmd, ...rest] = process.argv.slice(2)
  if (cmd === 'families' || !cmd) {
    process.stdout.write(
      'skill-pin\tpin-<RUN-SCRATCH-ID>/\tthe run-scoped installed skill copy, unattended pins reaped after six idle hours\n',
    )
    for (const f of PLAN_SCRATCH_FAMILIES) {
      process.stdout.write(`${f.family}\t${f.template}\t${f.purpose}\n`)
    }
  } else if (cmd === 'ensure-root') {
    process.stdout.write(`${ensurePlanScratchRoot().root}\n`)
  } else if (cmd === 'pin-dir') {
    process.stdout.write(`${runPinDir(rest[0])}\n`)
  } else if (cmd === 'run-dir') {
    process.stdout.write(`${runScratchDir(rest[0])}\n`)
  } else if (cmd === 'path') {
    const [runId, family, ...pairs] = rest
    const parts = Object.fromEntries(
      pairs.map((p) => {
        const i = p.indexOf('=')
        return i === -1 ? [p, ''] : [p.slice(0, i), p.slice(i + 1)]
      }),
    )
    process.stdout.write(`${planScratchPath(runId, family, parts)}\n`)
  } else if (cmd === 'check') {
    let bad = 0
    for (const token of rest) {
      const r = planScratchToken(token)
      if (!r.ok) {
        // strictNullChecks is off, so `!r.ok` does not narrow the union.
        process.stderr.write(`${/** @type {{reason: string}} */ (r).reason}\n`)
        bad = 1
      }
    }
    process.exit(bad)
  } else {
    process.stderr.write(
      'usage: plan-scratch-paths.mjs [families | ensure-root | run-dir <runId> | pin-dir <runId> | path <runId> <family> [k=v…] | check <token…>]\n',
    )
    process.exit(2)
  }
}
