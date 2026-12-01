// `verify-gate.mjs proof-bundle`: everything the proof-author agent reads for one parked head,
// gathered with zero tokens. It writes `bundle.json` (the PR, its ticket's description and the
// criteria review certified, the base tip's merge policy text, per-file line counts, the judge's
// areas, confidence and park reasons, review's findings and notes, CI checks, commits, whether the
// repo can auto-merge, the branch context, the sections the base tree's `proof-section` extensions
// declare with their instructions, and a summary of the media), runs the base tree's
// `proof-media` extension
// into `<out>/media` and writes the validated manifest as `<out>/media.json`.
// `post --proof-media <out>` reads it.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { classifyEntry, normalizeRollup } from '../pr-check-state.mjs'
import { readStack } from './verify-branch-context.mjs'
import {
  MEDIA_DIR,
  MEDIA_MANIFEST,
  collectProofMedia,
  mediaSummary,
  writeMediaManifest,
} from './verify-media-hook.mjs'
import { parseTicketLine, ticketDescription } from './verify-admission.mjs'
import { readSessionChatTranscript } from './verify-chat-transcript.mjs'
import { readMergePolicy } from './verify-merge-prose.mjs'
import { discoverExtensions } from '../skill-extensions.mjs'
import { baseProofSections } from './verify-proof-sections.mjs'
import { buildProofRecord, readProofEvidence, reviewSidecar } from './verify-proof-build.mjs'
import { gitChangedFiles } from './verify-proof-snippet.mjs'

export const BUNDLE_SCHEMA = 'proof-bundle/1'
export const BUNDLE_FILE = 'bundle.json'
export const MAX_BUNDLE_COMMITS = 50
export const MAX_BUNDLE_CHECKS = 50
// How long the skill waits for the proof-author agent before posting the deterministic page.
export const PROOF_AUTHOR_HANG_GUARD_MS = 10 * 60 * 1000

/** @param {unknown} value @returns {value is Record<string, any>} */
const isObject = (value) => value !== null && typeof value === 'object' && !Array.isArray(value)
/** @param {unknown} list */
const objects = (list) => (Array.isArray(list) ? list.filter(isObject) : [])

/**
 * The bundle for a parked head. `areas` are the proof record's (their `id` is the name a spec
 * cites), each with the judge area's describer facts. `ticket` is the PR's ticket with its
 * description, or why it was not read, and the acceptance rows review certified; `findings` are
 * review's, whose ids a spec cites as evidence. `mergePolicy` is the base tip's policy text, which
 * says what the repository intends, and `sections` (absent when none) are the base tip's declared
 * proof-page sections, each with its extension's instructions, which say what the repository wants
 * in them. Pure: every read happens in the caller.
 * @param {{judged: Record<string, any>, record: {proof: any, areas: any[]}, pr: Record<string, any>,
 *   repo: string, files: unknown[] | null, commits: {at: string, subject: string}[],
 *   canAutoMerge: boolean | null, media: ReturnType<typeof mediaSummary>,
 *   branch?: import('./verify-proof-page.mjs').BranchContext | null, ownBase?: string | null,
 *   ticket?: {id: string, url: string, description: {read: boolean, text?: string, why?: string}} | null,
 *   chatTranscript?: {read: boolean, sessionId?: string, chats?: unknown[], text?: string, truncated?: boolean} | null,
 *   mergePolicy?: import('./verify-merge-prose.mjs').MergePolicy,
 *   sections?: import('./verify-proof-sections.mjs').DeclaredSection[]}} input
 */
export function proofBundle({
  judged,
  record,
  pr,
  repo,
  files,
  commits,
  canAutoMerge,
  media,
  branch,
  ownBase = null,
  ticket = null,
  chatTranscript = null,
  mergePolicy = { state: 'none' },
  sections = [],
}) {
  // On a stacked PR the page keeps the areas its own files touch; an area naming no paths stays.
  const own = ownBase
    ? new Set((files ?? []).map((file) => String(/** @type {any} */ (file)?.path ?? file)))
    : null
  const shown = record.areas.filter(
    (entry) => !own || entry.paths.length === 0 || entry.paths.some((p) => own.has(p)),
  )
  const judgeAreas = new Map(objects(judged.facts?.areas).map((area) => [area.area, area]))
  const { proof } = record
  const review = reviewSidecar(judged)
  return {
    schema: BUNDLE_SCHEMA,
    repo,
    pr: {
      number: proof.pr,
      title: String(pr.title ?? ''),
      body: String(pr.body ?? ''),
      url: String(pr.url ?? ''),
      baseRef: String(pr.baseRefName ?? ''),
      base: proof.base,
      head: proof.head,
      ...(ownBase ? { ownBase } : {}),
    },
    ticket: ticket && {
      id: ticket.id,
      url: ticket.url,
      ...(ticket.description.read
        ? { description: ticket.description.text }
        : { descriptionUnread: ticket.description.why }),
      acceptance: review.acceptance,
    },
    ...(chatTranscript?.read
      ? {
          chatTranscript: {
            sessionId: chatTranscript.sessionId,
            chats: chatTranscript.chats,
            text: chatTranscript.text,
            ...(chatTranscript.truncated ? { truncated: true } : {}),
          },
        }
      : {}),
    ...(mergePolicy.state === 'ok'
      ? { mergePolicy: { path: mergePolicy.path, text: mergePolicy.text } }
      : {}),
    ...(sections.length
      ? { sections: sections.map(({ id, title, instructions }) => ({ id, title, instructions })) }
      : {}),
    verdict: judged.verdict,
    reasons: Array.isArray(judged.reasons) ? judged.reasons : [],
    ...(typeof judged.label === 'string' ? { label: judged.label } : {}),
    confidence: proof.confidence,
    files: files ?? [],
    areas: shown.map((entry) => {
      const area = judgeAreas.get(entry.id) ?? {}
      const recorded = proof.areas.find((a) => a.name === entry.name) ?? {}
      return {
        id: entry.name,
        label: recorded.label ?? entry.name,
        ask: entry.ask,
        paths: entry.paths,
        ...(area.defaultAsk ? { defaultAsk: area.defaultAsk } : {}),
        items: recorded.items ?? [],
        ...(recorded.change ? { change: recorded.change } : {}),
        ...(recorded.changeReasons ? { changeReasons: recorded.changeReasons } : {}),
      }
    }),
    findings: review.findings,
    blockers: proof.review.blockers,
    notes: proof.review.notes,
    ci: normalizeRollup(pr.statusCheckRollup)
      .slice(0, MAX_BUNDLE_CHECKS)
      .map((check) => ({ name: check.name, state: classifyEntry(check) })),
    commits,
    repoSettings: { canAutoMerge },
    ...(branch === undefined ? {} : { branch }),
    media,
  }
}

/** @param {string} file */
function readJson(file) {
  try {
    return JSON.parse(readFileSync(file, 'utf8'))
  } catch {
    return null
  }
}

/**
 * The `proof-bundle` verb: `--pr <n> --head <sha> --judge <file> --out <dir> [--repo o/r]`. Writes
 * `<out>/bundle.json`, `<out>/media/` and, when the extension returned valid media,
 * `<out>/media.json`, and returns their paths: `{written: true, bundle, media, proofMedia, spec, hangGuardMs}`:
 * `proofMedia` is the directory `post --proof-media` takes and `spec` where the agent writes its
 * `proof-spec/1`. `{written: false, reason}` when the
 * judge output is unreadable or for another head, or the PR moved. Never writes to the forge.
 */
export async function proofBundleVerb(options, deps, actions) {
  const { UsageError, writeAwareReader, commandReader, repoFor, readPr } = actions
  const headSha = String(options.head ?? '').toLowerCase()
  if (!/^[0-9a-f]{40}$/.test(headSha) || options.judge === undefined || options.out === undefined)
    throw new UsageError(
      'verify-gate: proof-bundle needs --pr <n> --head <40-hex sha> --judge <file> --out <dir>',
    )
  const judged = readJson(options.judge)
  if (!isObject(judged)) return { written: false, reason: 'judge-unreadable' }
  if (String(judged.headSha ?? '').toLowerCase() !== headSha)
    return { written: false, reason: 'judge-other-head' }
  const read = writeAwareReader(deps.read ?? commandReader(deps))
  const repo = repoFor(read, options.repo)
  const view = readPr(read, options.pr, repo)
  if (!view.ok) return { written: false, reason: 'pr-unreadable' }
  const pr = view.payload ?? {}
  if (String(pr.headRefOid ?? '').toLowerCase() !== headSha)
    return { written: false, reason: 'head-moved' }
  /** @param {string[]} args */
  const git = (args) => {
    const out = read('git', args, { raw: true })
    return out?.ok ? String(out.output ?? '') : null
  }
  const workspaceRoot = git(['rev-parse', '--show-toplevel'])?.trim() || null
  const evidence = readProofEvidence({ workspaceRoot, headSha })
  const readHeadFile = (/** @type {string} */ file) => git(['show', `${headSha}:${file}`])
  const needsTestDiff =
    evidence !== null &&
    Array.isArray(evidence.claims) &&
    evidence.claims.some((claim) => claim?.proof === 'test')
  const baseForDiff = String(judged.baseSha ?? judged.facts?.base?.sha ?? '').toLowerCase()
  const diffList =
    needsTestDiff && baseForDiff
      ? git(['diff', '--name-only', `${baseForDiff}...${headSha}`])
      : null
  const changedPaths = diffList
    ? diffList
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean)
    : null
  let record = buildProofRecord({
    judged,
    evidence,
    repo,
    pr: Number(options.pr),
    readHeadFile,
    changedPaths,
  })
  if (!record.ok) return { written: false, reason: record.reason }
  const { base, head } = record.proof
  // A stacked PR's page covers what it adds: its commits and files from the newest parent commit
  // it carries, and the areas those files touch. The merge gate judged the whole merge.
  const stack = actions.readBranchContext
    ? { branch: actions.readBranchContext({ read, repo, pr: Number(options.pr) }), ownBase: null }
    : (actions.readStack ?? readStack)({ read, repo, pr: Number(options.pr) })
  const pageBase = stack?.ownBase ?? base
  const files = gitChangedFiles({
    base: pageBase,
    head,
    run: (args) => git(['--literal-pathspecs', ...args]),
  })
  const log = git([
    'log',
    `--max-count=${MAX_BUNDLE_COMMITS}`,
    '--format=%cI%x09%s',
    `${pageBase}..${head}`,
  ])
  const commits = (log ?? '')
    .split('\n')
    .filter((line) => line.includes('\t'))
    .map((line) => {
      const [at, ...subject] = line.split('\t')
      return { at, subject: subject.join('\t') }
    })
  const policy = actions.readBasePolicy?.(read, repo, base)
  // The policy text the judge read, from the same base snapshot.
  const tree = actions.trustedTree?.({ baseSha: base, cwd: actions.cwd, read })
  const mergePolicy = readMergePolicy(
    policy?.state === 'ok' ? policy.block : null,
    tree?.ok ? tree.root : null,
  )
  // A merge rule on the base is what lets verify merge a head with no person; unknown is null.
  const canAutoMerge =
    policy?.state === 'ok'
      ? Boolean(policy.block?.merge)
      : policy?.state === 'absent'
        ? false
        : null
  const out = path.resolve(options.out)
  const mediaDir = path.join(out, MEDIA_DIR)
  mkdirSync(mediaDir, { recursive: true })
  const outcome = (actions.collectMedia ?? collectProofMedia)({
    repo,
    pr: Number(options.pr),
    headSha,
    baseSha: base,
    dir: mediaDir,
    cwd: actions.cwd,
    read,
    env: actions.env,
    trustedTree: actions.trustedTree,
    ...(actions.discover ? { discover: actions.discover } : {}),
  })
  const hasHeadClip = Boolean(outcome?.media?.clips?.some((clip) => clip?.side === 'head'))
  if (
    hasHeadClip &&
    Array.isArray(evidence?.claims) &&
    evidence.claims.some((c) => c?.proof === 'clip')
  ) {
    const rebuilt = buildProofRecord({
      judged,
      evidence,
      repo,
      pr: Number(options.pr),
      readHeadFile,
      changedPaths,
      hasHeadClip,
    })
    if (rebuilt.ok) record = rebuilt
  }
  const manifest = writeMediaManifest(outcome, out)
  const ref = parseTicketLine(pr.body)
  const ticket = ref && {
    ...ref,
    description: await ticketDescription(actions.adapter?.() ?? null, ref, pr.createdAt),
  }
  const chatTranscript =
    !ticket || !ticket.description.read
      ? await (actions.readChatTranscript ?? readSessionChatTranscript)({
          prUrl: pr.url,
          read,
          env: actions.env,
        })
      : null
  const bundle = proofBundle({
    judged,
    record: /** @type {{proof: any, areas: any[]}} */ (record),
    pr,
    repo,
    files,
    ownBase: stack?.ownBase ?? null,
    commits,
    canAutoMerge,
    media: mediaSummary(outcome),
    branch: stack?.branch,
    ticket,
    chatTranscript,
    mergePolicy,
    sections: actions.trustedTree
      ? baseProofSections({
          baseSha: base,
          cwd: actions.cwd,
          read,
          trustedTree: actions.trustedTree,
          discover: actions.discover ?? discoverExtensions,
        }).sections
      : [],
  })
  const bundlePath = path.join(out, BUNDLE_FILE)
  writeFileSync(bundlePath, `${JSON.stringify(bundle, null, 2)}\n`)
  return {
    written: true,
    bundle: bundlePath,
    media: manifest ? path.join(out, MEDIA_MANIFEST) : null,
    proofMedia: out,
    spec: path.join(out, 'spec.json'),
    hangGuardMs: PROOF_AUTHOR_HANG_GUARD_MS,
    pageBase,
    ...(outcome.reason ? { mediaReason: outcome.reason } : {}),
  }
}
