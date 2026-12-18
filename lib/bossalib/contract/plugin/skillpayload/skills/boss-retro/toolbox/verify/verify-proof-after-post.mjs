// The proof after a verdict: once the verdict a `post` carries has landed, record the head's proof
// (verify-proof-publish.mjs) in process or in a detached `verify-gate.mjs proof` process, then
// report a lost proof through a `proof-missing` comment and boss note, or resolve a standing one.
// The `proof` verb runs the same path for a saved judge output; in the detached process, a page
// with no proof-author spec gets one authored headless first. Nothing here changes a verdict.
import { spawn as nodeSpawn } from 'node:child_process'
import { closeSync, mkdtempSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import {
  proofMissingBossNote,
  proofMissingNote,
  proofProblems,
  proofResolvedNote,
} from './verify-proof-missing.mjs'
import {
  PROOF_AUTHOR_ENV,
  policyAllows,
  readProofPolicies,
  runProofAuthor,
} from './verify-proof-author.mjs'
import { proofBundleVerb } from './verify-proof-bundle.mjs'
import { parseProofOptions, recordHeadProof } from './verify-proof-publish.mjs'
import { PROOF_VERDICTS } from './verify-proof-build.mjs'
import { ensureCommit } from './verify-range.mjs'

const GATE = fileURLToPath(new URL('./verify-gate.mjs', import.meta.url))

/**
 * Start `verify-gate.mjs proof` for the head in its own process group, its JSON line appended to
 * `boss-verify-proof-<pr>-<head>.log` under `logDir`: `{detached: true, log}`, or a skipped
 * proof when it cannot start. The proof is the head's own idempotent note, so nothing waits on it.
 */
export function spawnProof({
  pr,
  headSha,
  repo,
  files,
  handoff,
  cwd,
  env,
  spawn = nodeSpawn,
  logDir = tmpdir(),
}) {
  try {
    const log = join(logDir, `boss-verify-proof-${pr}-${headSha}.log`)
    const fd = openSync(log, 'a')
    try {
      const args = ['proof', '--pr', String(pr), '--head', headSha, '--judge', String(files.judge)]
      if (files.intent) args.push('--intent', String(files.intent))
      if (files.spec) args.push('--proof-spec', String(files.spec))
      if (files.media) args.push('--proof-media', String(files.media))
      if (repo) args.push('--repo', repo)
      if (handoff) args.push('--verdict', handoff)
      const child = spawn(process.execPath, [GATE, ...args], {
        cwd,
        env: { ...(env ?? process.env), [PROOF_AUTHOR_ENV]: '1' },
        detached: true,
        stdio: ['ignore', fd, fd],
      })
      child.unref()
      return { detached: true, log }
    } finally {
      closeSync(fd)
    }
  } catch {
    return { recorded: false, reason: 'spawn-failed' }
  }
}

/**
 * Report non-benign proof losses via a PR comment and boss note, or resolve a standing
 * `proof-missing` comment in place once the head's proof has no problems. Never throws.
 * @param {{read?: any, repo?: string, pr?: number | string, headSha: string, dryRun?: boolean, writes?: any[]}} ctx
 * @param {import('./verify-proof-missing.mjs').ProofOutcome & {page?: {published?: boolean, url?: string, reason?: unknown} | null}} outcome
 * @param {{readOperatorMarkers?: Function, recordHeadNote?: Function, recordNote?: Function}} actions
 * @returns {{problems: import('./verify-proof-missing.mjs').ProofProblem[], comment: string, note: boolean} | null}
 */
function reportProofProblems(ctx, outcome, actions) {
  try {
    const problems = proofProblems(outcome)
    let markers = { readable: false }
    try {
      if (typeof actions?.readOperatorMarkers === 'function')
        markers = actions.readOperatorMarkers(ctx.read, ctx.repo, ctx.pr) ?? { readable: false }
    } catch {
      markers = { readable: false }
    }
    const baseNote = {
      kind: 'proof-missing',
      repo: ctx.repo,
      pr: ctx.pr,
      headSha: ctx.headSha,
      markers,
      dryRun: ctx.dryRun === true,
      writes: ctx.writes ?? [],
    }
    if (problems.length > 0) {
      let comment = 'unknown'
      try {
        const note = proofMissingNote({
          headSha: ctx.headSha,
          pr: ctx.pr ?? '',
          repo: ctx.repo,
          problems,
        })
        const noted = actions?.recordHeadNote?.(ctx.read, { ...baseNote, note })
        if (typeof noted?.outcome === 'string' && noted.outcome) comment = noted.outcome
      } catch {
        comment = 'unknown'
      }
      let note = false
      if (ctx.dryRun !== true && typeof actions?.recordNote === 'function') {
        try {
          const body = proofMissingBossNote({ pr: ctx.pr ?? '', headSha: ctx.headSha, problems })
          note =
            actions.recordNote(
              { trigger: 'proof-missing', body, pr: ctx.pr, headSha: ctx.headSha },
              { read: ctx.read },
            )?.recorded === true
        } catch {
          note = false
        }
      }
      return { problems, comment, note }
    }
    const head = String(ctx.headSha ?? '').toLowerCase()
    const standing =
      markers?.readable && Array.isArray(markers.markers)
        ? markers.markers
            .filter((m) => m.kind === 'proof-missing' && m.head === head)
            .sort((a, b) => (b.at ?? 0) - (a.at ?? 0) || (b.id ?? 0) - (a.id ?? 0))[0]
        : null
    if (standing && !standing.resolved && typeof actions?.recordHeadNote === 'function') {
      try {
        const pageUrl = outcome?.page?.published ? (outcome.page.url ?? null) : null
        actions.recordHeadNote(ctx.read, {
          ...baseNote,
          note: proofResolvedNote({ headSha: ctx.headSha, pageUrl }),
        })
      } catch {
        /* Best-effort resolution: never disturb the landed proof outcome. */
      }
    }
    return null
  } catch {
    return null
  }
}

/** The headless author cannot run git, so it reads the merge-base diff from this file. */
export const AUTHOR_DIFF_CHARS = 1_500_000

/** Write the merge-base diff of `headSha` to `file`, cut at AUTHOR_DIFF_CHARS; the path or null. @param {any} read @param {string} baseSha @param {string} headSha @param {string} file */
function writeHeadDiff(read, baseSha, headSha, file) {
  try {
    const mb = read('git', ['merge-base', baseSha, headSha])
    if (!mb?.ok) return null
    const diff = read(
      'git',
      ['diff', '--no-ext-diff', '--no-color', String(mb.output).trim(), headSha],
      { raw: true },
    )
    if (!diff?.ok) return null
    const text = String(diff.output)
    writeFileSync(
      file,
      text.length > AUTHOR_DIFF_CHARS
        ? `${text.slice(0, AUTHOR_DIFF_CHARS)}\n[diff cut at ${AUTHOR_DIFF_CHARS} characters]\n`
        : text,
    )
    return file
  } catch {
    return null
  }
}

/** A detached checkout of `headSha` at `dir`, or null. @param {any} read @param {string} headSha @param {string} dir */
function headCheckout(read, headSha, dir) {
  try {
    const added = read('git', [
      '-c',
      'core.hooksPath=/dev/null',
      'worktree',
      'add',
      '--detach',
      '--quiet',
      dir,
      headSha,
    ])
    return added?.ok ? dir : null
  } catch {
    return null
  }
}

/**
 * Whether the base tree's page and author policies cover `verdict` for the head `judged` (a judge
 * output) names, so a person is to read its page. An unreadable judge output is covered: the
 * caller reports that itself.
 * @param {any} judged @param {unknown} verdict @param {any} read @param {any} actions
 */
function authorCovers(judged, verdict, read, actions) {
  if (judged === null || typeof judged !== 'object') return true
  const policies = readProofPolicies({
    baseSha: String(judged.baseSha ?? judged.facts?.base?.sha ?? '').toLowerCase(),
    cwd: actions.cwd,
    read,
    trustedTree: actions.trustedTree,
    ...(actions.loadConfig ? { loadConfig: actions.loadConfig } : {}),
  })
  return policyAllows(policies.pages, verdict) && policyAllows(policies.author, verdict)
}

/**
 * The `proof-bundle` verb a skill runs before dispatching the proof author: the bundle, or
 * `{written: false, reason: 'author-policy'}` when the base tree's policies write no page for the
 * verdict, so nothing dispatches an author for a head verify merges itself. `--verdict` names the
 * verdict as it will be posted, else the judge output's own.
 */
export async function proofBundleForAuthor(options, deps, actions) {
  const read = actions.writeAwareReader(deps.read ?? actions.commandReader(deps))
  let judged = null
  try {
    judged = options.judge === undefined ? null : JSON.parse(readFileSync(options.judge, 'utf8'))
  } catch {
    judged = null
  }
  if (!authorCovers(judged, options.verdict ?? judged?.verdict, read, actions))
    return { written: false, reason: 'author-policy' }
  return proofBundleVerb(options, deps, actions)
}

/**
 * `proof` with a headless proof-author spec and the bundle's media, in the detached proof process
 * only, when no spec was given, the head has no repo proof or standing page, and the base tree's
 * page and author policies both cover the verdict. `author` (absent when it never ran) is
 * `{authored: true}` or `{skipped: reason}`; any failure leaves the deterministic page. `dir` is
 * the run-temp directory the caller removes after recording.
 * @returns {Promise<{proof: any, dir?: string, author?: {authored: true} | {skipped: string}}>}
 */
async function authoredProof(ctx, proof, actions) {
  const { judged } = proof
  const handoff = proof.handoff ?? judged.verdict
  if (proof.spec !== undefined || ctx.dryRun || actions.env?.[PROOF_AUTHOR_ENV] !== '1')
    return { proof }
  let markers
  try {
    markers = actions.readOperatorMarkers?.(ctx.read, ctx.repo, ctx.pr)
  } catch {
    markers = null
  }
  if (
    !markers?.readable ||
    markers.markers.some(
      (m) =>
        m.head === ctx.headSha && (m.kind === 'repo-proof' || (m.kind === 'proof-note' && m.page)),
    )
  )
    return { proof }
  const baseSha = String(judged.baseSha ?? judged.facts?.base?.sha ?? '').toLowerCase()
  if (!authorCovers(judged, handoff, ctx.read, actions)) return { proof }
  const dir = mkdtempSync(join(tmpdir(), 'boss-verify-author-'))
  let checkout = null
  try {
    for (const sha of [baseSha, ctx.headSha]) if (sha) ensureCommit(ctx.read, sha)
    const bundle = await (actions.buildProofBundle ?? proofBundleVerb)(
      { pr: ctx.pr, head: ctx.headSha, judge: proof.files?.judge, out: dir, repo: ctx.repo },
      { read: ctx.read },
      actions,
    )
    if (!bundle?.written)
      return { proof, dir, author: { skipped: `bundle-${bundle?.reason ?? 'failed'}` } }
    checkout = headCheckout(ctx.read, ctx.headSha, join(dir, 'head'))
    // A stacked PR's author reads only what it adds, from the bundle's own start.
    const diffBase = bundle.pageBase ?? baseSha
    const diff = diffBase
      ? writeHeadDiff(ctx.read, diffBase, ctx.headSha, join(dir, 'diff.patch'))
      : null
    const authored = await (actions.runProofAuthor ?? runProofAuthor)({
      bundle: bundle.bundle,
      media: bundle.media,
      diff,
      specPath: bundle.spec,
      headSha: ctx.headSha,
      cwd: checkout ?? actions.cwd,
      env: actions.env,
    })
    const withMedia = { ...proof, mediaDir: bundle.proofMedia }
    return 'specPath' in authored
      ? { proof: { ...withMedia, spec: authored.specPath }, dir, author: { authored: true } }
      : { proof: withMedia, dir, author: { skipped: authored.skipped } }
  } catch {
    return { proof, dir, author: { skipped: 'author-failed' } }
  } finally {
    if (checkout) {
      try {
        ctx.read('git', ['worktree', 'remove', '--force', checkout])
      } catch {
        /* rmSync below removes the files; git prunes the entry later. */
      }
    }
  }
}

/**
 * `result` with the head's `proof` outcome once the verdict it carries has landed (posted, or
 * already standing). The proof runs after every verdict write, so it can only add to the result.
 */
export async function proofAfterPost(ctx, proof, result, actions) {
  if (!proof || !(result.posted || result.skipped === 'already-posted')) return result
  // The verdict as posted decides who reads the page: `human` for a park and for a send-back that
  // exhausted repair, whatever verdict the judge output carried. A `proof` run after the fact has
  // no post result, so it takes the verdict its caller names.
  if (PROOF_VERDICTS.includes(result.verdict)) proof = { ...proof, handoff: result.verdict }
  /** @type {any} */
  let cachedMarkers = null
  const scoped =
    typeof actions?.readOperatorMarkers === 'function'
      ? {
          ...actions,
          readOperatorMarkers: (...a) =>
            (cachedMarkers ??= actions.readOperatorMarkers(...a) ?? { readable: false }),
        }
      : actions
  const record = async () => {
    const authoring = await authoredProof(ctx, proof, actions)
    try {
      const recorded = await (scoped.recordHeadProof ?? recordHeadProof)(
        { cwd: scoped.cwd, env: scoped.env, ...ctx, ...authoring.proof },
        scoped,
      )
      return authoring.author ? { ...recorded, author: authoring.author } : recorded
    } finally {
      if (authoring.dir) rmSync(authoring.dir, { recursive: true, force: true })
    }
  }
  const outcome =
    proof.detach && !ctx.dryRun && proof.judged
      ? (scoped.spawnProof ?? spawnProof)({ cwd: scoped.cwd, env: scoped.env, ...ctx, ...proof })
      : proof.judged
        ? await record()
        : { recorded: false, reason: 'judge-unreadable' }
  if (outcome?.detached === true) return { ...result, proof: outcome }
  const proofMissing = reportProofProblems(ctx, outcome, scoped)
  return { ...result, proof: outcome, ...(proofMissing ? { proofMissing } : {}) }
}

/**
 * The `proof` verb: record the proof for `--head` from a saved judge output after its verdict was
 * posted elsewhere (the sweep runs it detached, off its post budget). Never writes a status.
 */
export async function proofVerb(options, deps, actions) {
  const { UsageError, writeAwareReader, commandReader, repoFor, readPr } = actions
  const headSha = String(options.head ?? '').toLowerCase()
  if (!/^[0-9a-f]{40}$/.test(headSha) || options.judge === undefined)
    throw new UsageError('verify-gate: proof needs --head <40-hex sha> and --judge <file>')
  if (options.verdict !== undefined && !PROOF_VERDICTS.includes(options.verdict))
    throw new UsageError(`verify-gate: proof --verdict takes ${PROOF_VERDICTS.join('|')}`)
  const read = writeAwareReader(deps.read ?? commandReader(deps))
  const repo = repoFor(read, options.repo)
  const view = readPr(read, options.pr, repo)
  if (!view.ok) return { recorded: false, reason: 'pr-unreadable' }
  if (String(view.payload?.headRefOid ?? '').toLowerCase() !== headSha)
    return { recorded: false, reason: 'head-moved' }
  const writes = []
  const result = await proofAfterPost(
    {
      read,
      repo,
      pr: options.pr,
      headSha,
      dryRun: options['dry-run'] === true,
      writes,
      prView: view.payload ?? {},
    },
    {
      ...parseProofOptions(
        { ...options, proofSpec: options['proof-spec'], proofMedia: options['proof-media'] },
        'pass',
        UsageError,
      ).proof,
      ...(options.verdict === undefined ? {} : { handoff: options.verdict }),
    },
    { skipped: 'already-posted' },
    actions,
  )
  return {
    ...result.proof,
    ...(result.proofMissing ? { proofMissing: result.proofMissing } : {}),
    ...(options['dry-run'] === true ? { dryRun: true, writes } : {}),
  }
}
