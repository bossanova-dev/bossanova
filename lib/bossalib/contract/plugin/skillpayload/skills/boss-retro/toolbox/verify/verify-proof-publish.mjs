// The core's proof page: after a terminal verdict, build the head's boss-proof/1 record from the
// judge output and leave one proof note per head carrying the proof line the daemon reads. A page
// exists for a head verify hands to a person (the posted verdict is `human`): the default base
// `proofDefaults.pages: "parked"` policy. A head verify merges itself, or sends back for repair,
// has no reader to act on a page, so its note carries a null page. `"all"` pages every terminal
// verdict, and `"none"` disables pages. Rendered pages use the proof-author's spec and the repo's media when they exist,
// and upload with their media and player under `<owner>/<repo>/<pr>/<head>/`.
//
// The publisher is chosen from the trusted base tree only (verify-proof-publisher.mjs): its hook,
// its `publishConfig.proof` (`false` opts out), else the daemon's hosted proof host. When the repo's
// own publisher fails, the hosted proof host takes the page unless the page itself was refused or
// `publishConfig.proof.hostedFallback` is false, and the note names what failed.
//
// A repo's own proof wins. When any PR comment other than a proof note already carries a valid
// boss-proof line for the head from an author with write access (a repo evidence extension's
// comment), the core records nothing for that head: its note would be the newer comment and
// replace the richer record as the line the daemon reads. An unreadable comment list also records
// nothing. Nothing here throws, changes a verdict or keeps a hook's output.
import { createHash } from 'node:crypto'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, rmdirSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { classifyEntry, normalizeRollup } from '../pr-check-state.mjs'
import { scanText } from '../plan/plan-secret-scan.mjs'
import { failureDetail } from './verify-failure-detail.mjs'
import { assertStageBlockReadable, loadSkillConfig } from '../skill-config.mjs'
import { discoverExtensions } from '../skill-extensions.mjs'
import { daemonSocket, daemonUnary } from './verify-daemon-rpc.mjs'
import { refineDescribed } from './verify-describe-blocks.mjs'
import {
  collectProofMedia,
  containedSize,
  pageAssets,
  readMediaDir,
  stageAssets,
} from './verify-media-hook.mjs'
import { readBranchContext, reviewAppUrl } from './verify-branch-context.mjs'
import { baseProofSections } from './verify-proof-sections.mjs'
import { afterMergeItems } from './verify-park-note.mjs'
import {
  PROOF_VERDICTS,
  buildProofRecord,
  evidenceClaimContext,
  readProofEvidence,
  reviewSidecar,
} from './verify-proof-build.mjs'
import { PROOF_MISSING_MARKER } from './verify-proof-missing.mjs'
import {
  MAX_AFTER_MERGE,
  MAX_PR_BODY_CHARS,
  MAX_TIMELINE,
  proofPlayerScript,
  renderProofComment,
  renderProofHtml,
  validatePageInput,
} from './verify-proof-page.mjs'
import {
  MAX_TEXT_CHARS,
  capText,
  isProofUrl,
  parseProofLine,
  proofLine,
  validateProof,
  withDigest,
} from './verify-proof.mjs'
import {
  contextResolver,
  gitChangedFiles,
  gitFileDiffs,
  gitMergeBase,
  lineChecker,
  snippetResolver,
} from './verify-proof-snippet.mjs'
import { ensureCommit } from './verify-range.mjs'
import { parseTrialPolicy, trialNoteLine } from './verify-policy-ref.mjs'
import { fittedExtras, fixedSize, publishWithinLimits } from './verify-proof-fit.mjs'
import { putObjects, resolveAccessCredentials } from './verify-access-put.mjs'
import {
  callTimeoutMs,
  discoverProofPublisher,
  fallbackNotice,
  hostedPageLimits,
  isDaemonPublisher,
  planUploadCalls,
  publisherFailure,
  sendDaemonCall,
} from './verify-proof-publisher.mjs'
import {
  PAGE_OBJECT,
  publishContentType,
  publishPrefix,
  runProofPublish,
} from './verify-publish-hook.mjs'

export { discoverProofPublisher }

// One small page, not a recording: the hook gets far less than the media budget.
export const PROOF_HOOK_TIMEOUT_MS = 2 * 60 * 1000
export const PROOF_NOTE_MARKER =
  /^<!-- boss-proof-note head=([0-9a-fA-F]{40}) digest=([0-9a-f]{16}) -->$/
/** @param {string} headSha @param {string} digest */
export const proofNoteMarker = (headSha, digest) =>
  `<!-- boss-proof-note head=${headSha} digest=${digest} -->`

// An environment value shorter than this is too common to treat as a credential by exact match.
const MIN_SECRET_LENGTH = 8
const SECRET_NAME =
  /(TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|ACCESS_KEY|PRIVATE_KEY|CREDENTIAL|_JWT$|_DSN$)/i

/**
 * Credential hits in `texts`: token shapes, plus the exact value (8+ characters) of every
 * credential-named variable in `env`. `[{line, kind}]`; a value is never returned.
 * @param {string[]} texts @param {Record<string, string | undefined>} env
 */
export function findPageSecrets(texts, env = process.env) {
  const values = Object.entries(env ?? {}).filter(
    ([key, value]) =>
      SECRET_NAME.test(key) && typeof value === 'string' && value.length >= MIN_SECRET_LENGTH,
  )
  const hits = []
  for (const text of texts) {
    for (const hit of scanText(text)) hits.push({ line: hit.line, kind: hit.kind })
    for (const [key, value] of values) {
      const at = text.indexOf(value)
      if (at >= 0) hits.push({ line: text.slice(0, at).split('\n').length, kind: `env:${key}` })
    }
  }
  return hits
}

/**
 * The publication policy, refusing a deferred proofDefaults validation fault. Unset is `parked`:
 * a page only for a head handed to a person, none for a head verify merges itself.
 * @returns {'all' | 'parked' | 'none'}
 */
export function proofPagesFor(config) {
  assertStageBlockReadable(config, 'proofDefaults')
  const pages = config?.proofDefaults?.pages
  if (pages === 'all' || pages === 'none') return pages
  return 'parked'
}

/** Read only the trusted base tree's page policy; unavailable inputs take the default, parked. */
export function readProofPages(input) {
  return proofPagesFor(readBaseProofConfig(input))
}

function readBaseProofConfig({
  baseSha,
  cwd,
  read,
  trustedTree,
  loadConfig = (root) => loadSkillConfig({ cwd: root }),
}) {
  try {
    const trusted = trustedTree({ baseSha, cwd, read })
    if (!trusted?.ok) return {}
    const config = loadConfig(trusted.root)
    assertStageBlockReadable(config, 'proofDefaults')
    return config ?? {}
  } catch {
    return {}
  }
}

/** Mirror a recorded proof note to the daemon's neutral check run. Never changes the verdict. */
export async function postProofCheckRun({
  proof,
  lead,
  repo,
  headSha,
  config = /** @type {{proofDefaults?: {fallback?: string}}} */ ({}),
  env = process.env,
  callDaemon = daemonUnary,
  dryRun = false,
}) {
  try {
    if (config?.proofDefaults?.fallback === 'none')
      return { posted: false, reason: 'fallback-disabled' }
    if (dryRun) return { posted: false, reason: 'dry-run' }
    const result = await callDaemon(
      daemonSocket(env),
      'PostProofCheckRun',
      {
        repo,
        headSha,
        title: `Review page: ${proof.confidence.level}`,
        summary: lead,
        detailsUrl: proof.page ?? '',
      },
      { timeoutMs: 15_000 },
    )
    return { posted: true, url: result.htmlUrl, created: result.isCreated === true }
  } catch (error) {
    const failure = /** @type {{code?: string, reason?: string}} */ (error)
    return {
      posted: false,
      reason:
        failure?.reason ||
        (failure?.code === 'unimplemented' ? 'daemon-unsupported' : 'check-run-failed'),
    }
  }
}

/**
 * Upload the page through `publisher` (uploadThrough); when that fails (publisherFailure)
 * and `fallback` (the hosted publisher) is given, upload the same page through `fallback` and return
 * its result with `fallbackFrom: {kind, reason, detail?}`. Never throws.
 * @param {Parameters<typeof uploadThrough>[0] & {fallback?: {kind: string} | null}} input
 */
export async function uploadProofPage({ fallback = null, ...input }) {
  const uploaded = await uploadThrough(input)
  const from = fallback ? publisherFailure(input.publisher, uploaded) : null
  if (!from) return uploaded
  return { ...(await uploadThrough({ ...input, publisher: fallback })), fallbackFrom: from }
}

/**
 * Upload `html` as `index.html` for `target` (`{repo, pr, headSha}`) through `publisher`, after
 * `assets` (`[{name, from?, text?}]`, the page's media then its player), so a served page never
 * links a file that is not there yet: `{ok: true, url}` or `{ok: false, reason}`. The calls are
 * planUploadCalls's. Hooks and Access PUT get a private temporary directory; the daemon accepts
 * only `<workspace>/.verify-evidence/<run>`, removed afterwards.
 * Never throws.
 */
async function uploadThrough({
  publisher,
  html,
  assets = [],
  target,
  cwd,
  workspaceRoot,
  env = process.env,
  runHook = runProofPublish,
  callDaemon = daemonUnary,
  fetchImpl = fetch,
  readKeychain,
  platform = process.platform,
  hookTimeoutMs = PROOF_HOOK_TIMEOUT_MS,
}) {
  const prefix = publishPrefix(target)
  if (!prefix) return { ok: false, reason: 'no-prefix' }
  if (isDaemonPublisher(publisher) && !workspaceRoot) return { ok: false, reason: 'no-workspace' }
  const resolvedCredentials =
    publisher.kind === 'access-put'
      ? resolveAccessCredentials({
          env,
          keychainService: publisher.keychainService,
          readKeychain,
          platform,
        })
      : null
  // Only the missing variables' names, never a value.
  if (resolvedCredentials && 'reason' in resolvedCredentials)
    return {
      ok: false,
      reason: resolvedCredentials.reason,
      detail: resolvedCredentials.missing.join(', '),
    }
  const credentials =
    resolvedCredentials && 'clientId' in resolvedCredentials ? resolvedCredentials : null
  // Keychain values are not present in the environment scan that precedes publication.
  if (
    credentials &&
    findPageSecrets([html], { PROOF_ACCESS_CLIENT_SECRET: credentials.clientSecret }).length
  )
    return { ok: false, reason: 'page-contains-secret' }
  let dir = null
  /** @param {string[]} names @returns {Promise<{ok: true, base: string} | {ok: true, url: string} | {ok: false, reason: string}>} */
  const send = async (names) => {
    const timeoutMs = callTimeoutMs(names, hookTimeoutMs)
    if (publisher.kind === 'access-put' && credentials)
      return putObjects({
        baseUrl: publisher.baseUrl,
        prefix,
        dir,
        names,
        credentials,
        fetchImpl,
        timeoutMs,
      })
    if (publisher.kind === 'hook') {
      const objects = names.map((name) => ({
        name,
        path: name,
        contentType: publishContentType(name),
      }))
      const { repo, pr, headSha } = target
      const envelope = { repo, pr, headSha, prefix, evidenceDir: dir, objects }
      const outcome = runHook({ extension: publisher.extension, envelope, cwd, env, timeoutMs })
      if (!outcome.ok)
        return {
          ok: false,
          reason: `hook-failed:${/** @type {{reason: string}} */ (outcome).reason}`,
        }
      return { ok: true, base: outcome.baseUrl }
    }
    return sendDaemonCall({ publisher, names, dir, target, env, callDaemon, timeoutMs })
  }
  try {
    if (!isDaemonPublisher(publisher)) dir = mkdtempSync(join(tmpdir(), 'boss-verify-proof-'))
    else {
      dir = join(String(workspaceRoot), '.verify-evidence', `proof-${target.pr}-${target.headSha}`)
      mkdirSync(dir, { recursive: true })
    }
    stageAssets([...assets, { name: PAGE_OBJECT, text: html }], dir)
    let sent = null
    for (const names of planUploadCalls(
      publisher,
      assets.map((asset) => asset.name),
    )) {
      sent = await send(names)
      if (sent.ok === false) return sent
    }
    // A returned page URL is the page; otherwise it sits under the prefix at the returned base.
    if (sent && 'url' in sent) return { ok: true, url: sent.url }
    return { ok: true, url: `${sent && 'base' in sent ? sent.base : ''}/${prefix}${PAGE_OBJECT}` }
  } catch (error) {
    return { ok: false, reason: 'upload-failed', detail: failureDetail(error, env) }
  } finally {
    if (dir) {
      try {
        rmSync(dir, { recursive: true, force: true })
        if (isDaemonPublisher(publisher)) rmdirSync(join(String(workspaceRoot), '.verify-evidence'))
      } catch {
        /* A non-empty evidence directory belongs to another run. */
      }
    }
  }
}

/**
 * The page sidecar: diff excerpts for asking areas, each area's valid describer blocks, signals and
 * risks, the commit timeline, the PR body's after-merge items and the files link, plus the park
 * verdict for a human verdict and the `branch` context when one was read. A part git cannot read
 * is left out; a sidecar the renderer would refuse falls back to the bare record.
 */
export function proofPageInput({
  proof,
  areas,
  judged,
  git,
  prBody,
  prTitle = '',
  repo,
  pr,
  branch,
}) {
  const run = (args) => {
    try {
      const out = git(args)
      return out?.ok ? String(out.output ?? out.stdout ?? '') : null
    } catch {
      return null
    }
  }
  /** @type {Record<string, {diff: string}>} */
  const asks = {}
  for (const area of areas) {
    if (!area.ask || !area.paths.length) continue
    const diff = run([
      'diff',
      '--no-color',
      '--no-ext-diff',
      `${proof.base}...${proof.head}`,
      '--',
      ...area.paths,
    ])
    if (diff) asks[area.name] = { diff }
  }
  const described = Object.fromEntries(
    areas
      .filter((area) => area.described && Object.keys(area.described).length)
      .filter((area) => refineDescribed(area.described).length === 0)
      .map((area) => [area.name, area.described]),
  )
  const log = run([
    'log',
    `--max-count=${MAX_TIMELINE}`,
    '--format=%cI%x09%s',
    `${proof.base}..${proof.head}`,
  ])
  const timeline = (log ?? '')
    .split('\n')
    .filter((line) => line.includes('\t'))
    .slice(0, MAX_TIMELINE)
    .map((line) => {
      const tab = line.indexOf('\t')
      return { at: line.slice(0, tab), text: capText(line.slice(tab + 1), MAX_TEXT_CHARS) || '-' }
    })
  const afterMerge = afterMergeItems(String(prBody ?? ''))
    .slice(0, MAX_AFTER_MERGE)
    .map((item) => capText(item.replaceAll('&lt;!--', '<!--'), MAX_TEXT_CHARS))
  const codes = Array.isArray(judged.reasons)
    ? judged.reasons.filter((c) => typeof c === 'string')
    : []
  const review = reviewSidecar(judged)
  const ticket = judged.ticket
  const trial = parseTrialPolicy(judged.trialPolicy)
  const input = {
    proof,
    ...(trial ? { trialPolicy: trial } : {}),
    ...(review.findings.length || review.acceptance.length ? { review } : {}),
    ...(typeof ticket?.id === 'string' && isProofUrl(ticket.url)
      ? { ticket: { id: capText(ticket.id, MAX_TEXT_CHARS), url: ticket.url } }
      : {}),
    ...(Object.keys(asks).length ? { asks } : {}),
    ...(Object.keys(described).length ? { described } : {}),
    ...(timeline.length ? { timeline } : {}),
    ...(afterMerge.length ? { afterMerge } : {}),
    ...(typeof prTitle === 'string' && prTitle.trim()
      ? {
          pullRequest: {
            title: capText(prTitle.trim(), MAX_TEXT_CHARS),
            ...(prBody ? { body: String(prBody).slice(0, MAX_PR_BODY_CHARS) } : {}),
          },
        }
      : {}),
    filesUrl: `https://github.com/${repo}/pull/${pr}/files`,
    ...(branch === undefined ? {} : { branch }),
    ...(judged.verdict === 'human' && codes.length
      ? {
          verdict: {
            codes,
            ...(typeof judged.label === 'string' && judged.label
              ? { label: capText(judged.label, MAX_TEXT_CHARS) }
              : {}),
          },
        }
      : {}),
  }
  return validatePageInput(input).ok ? input : { proof, ...(trial ? { trialPolicy: trial } : {}) }
}

/**
 * The proof note for `headSha`: the trial-policy line when a trial judged it, the comment block
 * (or one line when there is none), the proof line, the `notice` line (fallbackNotice) when given,
 * and the note marker. `{body, digest, lead}`; the digest covers the content but not the notice, so
 * a standing note is reused, and an unchanged note never rewritten, whichever publisher put the
 * page up.
 */
export function proofNote({ headSha, proof, block, notice = null, trial = null }) {
  const lead =
    block ??
    `Verify's review ${proof.page ? 'page' : 'note'} for \`${headSha.slice(0, 12)}\` is **${proof.confidence.level}**${proof.page ? `: ${proof.page}` : '.'}`
  const content = `${trial ? `${trialNoteLine(trial)}\n\n` : ''}${lead}\n\n${proofLine(proof)}`
  const digest = createHash('sha256').update(content).digest('hex').slice(0, 16)
  const body = `${content}\n\n${notice ? `${notice}\n\n` : ''}${proofNoteMarker(headSha, digest)}`
  return { body, digest, lead }
}

/**
 * The page's optional parts for a parked head: the proof-author's spec from `spec` (a file), the
 * media `proof-bundle` left in `mediaDir`, else what the base tree's `proof-media` extension
 * collects into a temporary directory, the git snippet resolver, the changed files, each area's
 * paths and the sections the base tree's `proof-section` extensions declare. `temp` is
 * that directory, for the caller to remove. Never throws; a part that fails is left out.
 */
function pageExtras({
  proof,
  areas,
  read,
  repo,
  pr,
  spec,
  mediaDir,
  checks,
  dryRun,
  cwd,
  env,
  actions,
}) {
  /** @param {string[]} args */
  const git = (args) => {
    try {
      const out = read('git', ['--literal-pathspecs', ...args], { raw: true })
      return out?.ok ? String(out.output ?? '') : null
    } catch {
      return null
    }
  }
  const range = { base: proof.base, head: proof.head, run: git }
  let temp = null
  /** @type {import('./verify-media-hook.mjs').MediaOutcome | null} */
  let media = null
  try {
    if (mediaDir) media = readMediaDir(mediaDir, proof.head)
    else if (!dryRun) {
      temp = mkdtempSync(join(tmpdir(), 'boss-verify-media-'))
      media = (actions.collectMedia ?? collectProofMedia)({
        repo,
        pr,
        headSha: proof.head,
        baseSha: proof.base,
        dir: temp,
        cwd,
        read,
        env,
        trustedTree: actions.trustedTree,
        ...(actions.discover ? { discover: actions.discover } : {}),
      })
    }
  } catch {
    media = null
  }
  const diffs = gitFileDiffs(range)
  /** @type {import('./verify-proof-page-model.mjs').PageExtras} */
  const extras = {
    snippet: snippetResolver(diffs),
    context: contextResolver(diffs),
    hasLine: lineChecker(diffs),
    // Null when git fails, so the page says the changed-file list was missing.
    files: gitChangedFiles(range),
    areas: areas.map((area) => ({ name: area.name, paths: area.paths })),
    checks,
    generatedAt: new Date().toISOString(),
  }
  const mergeBase = gitMergeBase(range)
  if (mergeBase) extras.mergeBase = mergeBase
  if (actions.trustedTree) {
    const declared = baseProofSections({
      baseSha: proof.base,
      cwd,
      read,
      trustedTree: actions.trustedTree,
      discover: actions.discover ?? discoverExtensions,
    })
    if (declared.sections.length)
      extras.sections = declared.sections.map(({ instructions, ...section }) => section)
    if (declared.problems.length) extras.sectionProblems = declared.problems
  }
  // A spec that cannot be read is listed in the page's ?debug diagnostics, never fatal.
  if (spec !== undefined) extras.spec = readJson(spec)
  if (media?.media) {
    extras.media = media.media
    extras.mediaSize = containedSize(media.dir)
  }
  return { extras, media, temp }
}

/**
 * Build and record the proof for `headSha` from the judge output `judged`, and publish its page
 * when verify hands the head to a person (`handoff`, the verdict as posted, which is `human` for
 * a park and for a send-back that exhausted repair; it defaults to the judge's verdict), or for
 * every terminal verdict when the base tree sets proofDefaults.pages: "all". Otherwise its note
 * carries a null page. The page adds the agent spec
 * (`spec`), the media (`mediaDir`, else the base tree's `proof-media` extension) and git-quoted
 * snippets, and uploads its media and player before `index.html`. `prView` is the PR as the gate
 * read it: its title, its body's first paragraph and after-merge items, and the checks that passed
 * on the head reach the page.
 * `actions` carries the gate's comment helpers (`readOperatorMarkers`, `recordHeadNote`) and its
 * `trustedTree`; the rest are injectable for tests. Returns `{recorded, reason?, level?, note?, page?}` and never throws: no
 * outcome here changes the verdict it follows.
 */
export async function recordHeadProof(
  {
    read,
    repo,
    pr,
    headSha,
    dryRun = false,
    writes = [],
    judged,
    handoff = undefined,
    intent = null,
    prView = /** @type {{title?: string, body?: string, statusCheckRollup?: unknown}} */ ({}),
    spec,
    mediaDir,
    cwd,
    env = process.env,
  },
  actions,
) {
  let temp = null
  try {
    if (judged === null || typeof judged !== 'object')
      return { recorded: false, reason: 'judge-unreadable' }
    if (String(judged.headSha ?? '').toLowerCase() !== headSha)
      return { recorded: false, reason: 'judge-other-head' }
    // The session, not the judge file, says whether a trial policy judged this head.
    const trial = parseTrialPolicy(actions.trialPolicy)
    judged = { ...judged, trialPolicy: trial ?? undefined }
    let workspaceRoot = null
    try {
      const top = typeof read === 'function' ? read('git', ['rev-parse', '--show-toplevel']) : null
      workspaceRoot = top?.ok ? String(top.output ?? '').trim() : null
    } catch {
      workspaceRoot = null
    }
    const evidence = readProofEvidence({ workspaceRoot, headSha })
    const { readHeadFile, changedPaths } = evidenceClaimContext({
      read,
      judged,
      headSha,
      evidence,
      ensureCommit,
    })
    const built = buildProofRecord({
      judged,
      intent,
      evidence,
      repo,
      pr,
      readHeadFile,
      changedPaths,
      hasHeadClip: false,
    })
    if (!built.ok) return { recorded: false, reason: built.reason }
    const markers = actions.readOperatorMarkers(read, repo, pr)
    if (!markers.readable) return { recorded: false, reason: 'comments-unreadable' }
    if (markers.markers.some((m) => m.kind === 'repo-proof' && m.head === headSha))
      return { recorded: false, reason: 'repo-proof-present' }
    const baseRecord = /** @type {{proof: any, areas: any[]}} */ (built).proof
    const baseAreas = /** @type {{proof: any, areas: any[]}} */ (built).areas
    let record = baseRecord
    let areas = baseAreas
    const config = readBaseProofConfig({
      baseSha: record.base,
      cwd,
      read,
      trustedTree: actions.trustedTree,
      ...(actions.loadConfig ? { loadConfig: actions.loadConfig } : {}),
    })
    /** @param {any} proof @param {ReturnType<typeof proofNote>} note @param {string} outcome @param {Record<string, unknown>} page */
    const noteResult = async (proof, note, outcome, page) => ({
      recorded: ['posted', 'updated', 'current', 'planned'].includes(outcome),
      level: proof.confidence.level,
      note: outcome,
      page,
      ...(['posted', 'updated', 'current'].includes(outcome) || (dryRun && outcome === 'planned')
        ? {
            checkRun: await postProofCheckRun({
              proof,
              lead: note.lead,
              repo,
              headSha,
              config,
              env,
              dryRun,
              ...(actions.callDaemon ? { callDaemon: actions.callDaemon } : {}),
            }),
          }
        : {}),
    })
    /** @param {any} proof @param {string | null} block @param {Record<string, unknown>} page */
    const recordNote = (proof, block, page) => {
      const notice = fallbackNotice(/** @type {any} */ (page.fallbackFrom), page)
      const note = proofNote({ headSha, proof, block, notice, trial })
      const noted = actions.recordHeadNote(read, {
        kind: 'proof-note',
        repo,
        pr,
        headSha,
        note,
        markers,
        dryRun,
        writes,
      })
      return noteResult(proof, note, noted.outcome, page)
    }
    const pagePolicy = proofPagesFor(config)
    if (pagePolicy === 'none')
      return recordNote(record, null, { published: false, reason: 'disabled' })
    if (pagePolicy !== 'all' && (handoff ?? judged.verdict) !== 'human')
      return recordNote(record, null, { published: false, reason: 'not-parked' })
    // A verify checkout can lack the base or head commit; every diff below needs both.
    for (const sha of [record.base, record.head]) ensureCommit(read, sha)
    const git = (args) => read('git', args, { raw: true })
    const branch = (actions.readBranchContext ?? readBranchContext)({
      read,
      repo,
      pr: Number(pr),
      appUrl: reviewAppUrl(env),
    })
    const prBody = String(prView.body ?? '')
    const prTitle = String(prView.title ?? '')
    const parts = pageExtras({
      proof: record,
      areas,
      read,
      repo,
      pr,
      spec,
      mediaDir,
      checks: passedChecks(prView.statusCheckRollup),
      dryRun,
      cwd,
      env,
      actions,
    })
    temp = parts.temp
    const hasHeadClip = Boolean(parts.media?.media?.clips?.some((clip) => clip?.side === 'head'))
    if (
      hasHeadClip &&
      Array.isArray(evidence?.claims) &&
      evidence.claims.some((claim) => claim?.proof === 'clip')
    ) {
      const rebuilt = buildProofRecord({
        judged,
        intent,
        evidence,
        repo,
        pr,
        readHeadFile,
        changedPaths,
        hasHeadClip: true,
      })
      if (rebuilt.ok) {
        record = rebuilt.proof
        areas = rebuilt.areas
      }
    }
    let headClipPublished = hasHeadClip
    const input = proofPageInput({
      proof: record,
      areas,
      judged,
      git,
      prBody,
      prTitle,
      repo,
      pr,
      branch,
    })
    let html = null
    /** @type {{published: boolean, reason?: string, detail?: string, url?: string, publisher?: string, fallbackFrom?: {kind: string, reason: string, detail?: string}, omittedMedia?: number}} */
    let page = { published: false, reason: 'render-failed' }
    try {
      html = renderProofHtml(input, parts.extras)
    } catch {
      /* The note still records the level. */
    }
    let block = null
    try {
      block = renderProofComment(input)
    } catch {
      /* Over the comment budget: the note carries one line. */
    }
    const secret = findPageSecrets([html ?? '', block ?? ''], env).length > 0
    if (secret) {
      html = block = null
      page = { published: false, reason: 'page-contains-secret' }
    }
    let proof = record
    // A standing note that already says exactly this, page included, needs no second upload.
    const standing = markers.markers
      .filter((m) => m.kind === 'proof-note' && m.head === headSha && m.page)
      .sort((a, b) => b.at - a.at || b.id - a.id)[0]
    if (html !== null && standing) {
      const again = withDigest({ ...record, page: standing.page })
      let againBlock = null
      try {
        againBlock = renderProofComment({ ...input, proof: again })
      } catch {
        /* Compared as the one-line note. */
      }
      if (
        validateProof(again).ok &&
        proofNote({ headSha, proof: again, block: againBlock, trial }).digest === standing.digest
      )
        return noteResult(
          again,
          proofNote({ headSha, proof: again, block: againBlock, trial }),
          'current',
          {
            published: true,
            url: standing.page,
            reused: true,
          },
        )
    }
    if (html !== null) {
      if (dryRun) page = { published: false, reason: 'dry-run' }
      else {
        const found = (actions.discoverPublisher ?? discoverProofPublisher)({
          baseSha: proof.base,
          cwd,
          read,
          trustedTree: actions.publisherTree ?? actions.trustedTree,
          ...(actions.discover ? { discover: actions.discover } : {}),
          ...(actions.loadConfig ? { loadConfig: actions.loadConfig } : {}),
        })
        if (!found.publisher) page = { published: false, reason: found.reason }
        else {
          const top = read('git', ['rev-parse', '--show-toplevel'])
          const dir = parts.media?.dir ?? ''
          const player = proofPlayerScript()
          let publisher = found.publisher
          /** @type {{kind: string, reason: string, detail?: string} | null} */
          let fallbackFrom = found.fallbackFrom ?? null
          /** @param {string} page @param {import('./verify-proof-media.mjs').ProofMedia | null} media */
          const upload = async (page, media) => {
            const uploaded = await (actions.uploadPage ?? uploadProofPage)({
              publisher,
              fallback: found.fallback ?? null,
              html: page,
              assets: pageAssets(media, dir, player),
              target: { repo, pr, headSha },
              cwd,
              workspaceRoot: top?.ok ? top.output : null,
              env,
              ...(actions.runHook ? { runHook: actions.runHook } : {}),
              ...(actions.callDaemon ? { callDaemon: actions.callDaemon } : {}),
              ...(actions.fetchImpl ? { fetchImpl: actions.fetchImpl } : {}),
              ...(actions.readKeychain ? { readKeychain: actions.readKeychain } : {}),
            })
            // After a fallback, every fitted retry goes straight to the hosted host.
            if (uploaded.fallbackFrom && !fallbackFrom) {
              const { detail, ...from } = uploaded.fallbackFrom
              fallbackFrom =
                detail && !findPageSecrets([detail], env).length ? { ...from, detail } : from
              publisher = found.fallback
            }
            return uploaded
          }
          // A page the host refuses as over its limits is fitted and uploaded again.
          const media = parts.media?.media
          const known =
            media && found.publisher.kind === 'hosted' && top?.ok
              ? await hostedPageLimits({
                  workspacePath: top.output,
                  env,
                  callDaemon: actions.callDaemon ?? daemonUnary,
                })
              : []
          const fitted = media
            ? await publishWithinLimits({
                upload,
                known,
                html,
                media,
                head: proof.head,
                sizeOf: containedSize(dir),
                render: (kept, omitted) => {
                  headClipPublished = Boolean(kept?.clips?.some((clip) => clip?.side === 'head'))
                  const renderInput =
                    !headClipPublished && record !== baseRecord
                      ? proofPageInput({
                          proof: baseRecord,
                          areas: baseAreas,
                          judged,
                          git,
                          prBody,
                          prTitle,
                          repo,
                          pr,
                          branch,
                        })
                      : input
                  return renderProofHtml(renderInput, fittedExtras(parts.extras, kept, omitted))
                },
                scan: (text) => findPageSecrets([text], env).length > 0,
                fixedFor: (text) => fixedSize(text, pageAssets(null, dir, player)),
              })
            : { uploaded: await upload(html, null), html, omitted: 0 }
          const { uploaded, omitted } = fitted
          html = fitted.html
          const candidate = uploaded.ok ? withDigest({ ...proof, page: uploaded.url }) : null
          const fell = fallbackFrom ? { fallbackFrom } : {}
          if (candidate && validateProof(candidate).ok) {
            proof = candidate
            page = {
              published: true,
              url: uploaded.url,
              publisher: publisher.kind,
              ...fell,
              ...(omitted > 0 ? { omittedMedia: omitted } : {}),
            }
            try {
              block = renderProofComment({ ...input, proof })
            } catch {
              block = null
            }
          } else {
            // A detail that carries a credential-named environment value is dropped, not shown.
            const detail = uploaded.ok ? '' : (uploaded.detail ?? '')
            page = {
              published: false,
              reason: uploaded.ok ? 'invalid-page-url' : uploaded.reason,
              ...(detail && !findPageSecrets([detail], env).length ? { detail } : {}),
              ...fell,
            }
            // Publisher credentials can come from outside the environment scan above, and a hook has
            // its own rules for what a page may hold; its refusal arrives prefixed.
            if (!uploaded.ok && /^(hook-failed:)?page-contains-secret$/.test(uploaded.reason))
              html = block = null
          }
        }
      }
    }
    if ((!page.published || !headClipPublished) && record !== baseRecord) {
      const fallback =
        page.published && page.url ? withDigest({ ...baseRecord, page: page.url }) : baseRecord
      proof = validateProof(fallback).ok ? fallback : baseRecord
      if (block !== null) {
        try {
          const baseInput = proofPageInput({
            proof,
            areas: baseAreas,
            judged,
            git,
            prBody,
            prTitle,
            repo,
            pr,
            branch,
          })
          block = renderProofComment(baseInput)
        } catch {
          block = null
        }
      }
    }
    const media = parts.media
    return {
      ...(await recordNote(proof, block, page)),
      ...(media
        ? {
            media: media.media
              ? { extension: media.extension, clips: media.media.clips.length }
              : { reason: media.reason },
          }
        : {}),
    }
  } catch {
    return { recorded: false, reason: 'proof-failed' }
  } finally {
    if (temp) rmSync(temp, { recursive: true, force: true })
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
 * The `post` flags that ask for a proof, as `{proof}`: `--judge <file>` (the judge output the
 * verdict came from), `--intent <file>` (a verify-intent record), `--proof-spec <file>` (the
 * proof-author's `proof-spec/1`), `--proof-media <dir>` (a `proof-bundle` output directory) and
 * `--proof-detach`. `{}` when neither judge nor intent is given; a usage error on a claim or wait,
 * or for a spec or media without a judge. An unreadable file is no usage error: the proof is then
 * skipped, or the page built without that part, never the post.
 * @param {{judge?: string, intent?: string, proofSpec?: string, proofMedia?: string, proofDetach?: boolean}} options
 * @param {string} verdict @param {new (message: string) => Error} UsageError
 */
export function parseProofOptions(options, verdict, UsageError) {
  const { proofSpec, proofMedia } = options
  if (options.judge === undefined && (proofSpec !== undefined || proofMedia !== undefined))
    throw new UsageError('verify-gate: --proof-spec and --proof-media take --judge <file>')
  if (options.judge === undefined && options.intent === undefined) return {}
  if (!PROOF_VERDICTS.includes(verdict) || options.judge === undefined)
    throw new UsageError('verify-gate: --judge [--intent] take a pass|blocked|defect|human post')
  const proof = {
    judged: readJson(options.judge),
    intent: options.intent === undefined ? null : readJson(options.intent),
    ...(proofSpec === undefined ? {} : { spec: proofSpec }),
    ...(proofMedia === undefined ? {} : { mediaDir: proofMedia }),
    detach: options.proofDetach === true,
    files: { judge: options.judge, intent: options.intent, spec: proofSpec, media: proofMedia },
  }
  return { proof }
}

/** The names of the checks that passed, from a PR view's `statusCheckRollup`, which is the head's.
 * @param {unknown} rollup @returns {string[]} */
export const passedChecks = (rollup) =>
  normalizeRollup(rollup)
    .filter((check) => classifyEntry(check) === 'passed')
    .map((check) => check.name)

/**
 * The proof marker a PR comment carries, for operatorMarkers: `proof-note` (the core's own note,
 * with its digest), `proof-missing` (the core's own missing/resolved note, with its digest), or
 * `repo-proof` (a valid boss-proof line in any other comment), else null.
 * @param {string} body @param {string} last the comment's last non-empty line
 */
export function proofCommentMarker(body, last) {
  const note = last.match(PROOF_NOTE_MARKER)
  if (note)
    return {
      kind: 'proof-note',
      head: note[1],
      fields: { digest: note[2], page: parseProofLine(body)?.page ?? null },
    }
  const missing = last.match(PROOF_MISSING_MARKER)
  if (missing)
    return {
      kind: 'proof-missing',
      head: missing[1],
      fields: { digest: missing[2], resolved: missing[3] === 'resolved' },
    }
  const line = parseProofLine(body)
  return line ? { kind: 'repo-proof', head: line.head, fields: { page: line.page } } : null
}
