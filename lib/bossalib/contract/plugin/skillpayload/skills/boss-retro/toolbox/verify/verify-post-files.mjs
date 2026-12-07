// Materializes the judge's verdict inputs. Blockers are required; notes are cosmetic.
import { join } from 'node:path'
import { reviewerArgs } from './verify-review-request.mjs'
import {
  POST_FAILURE_PARK_AFTER,
  notePostFailure,
  clearPostFailure,
  readSweepEntries,
  writeSweepEntries,
} from './verify-post-failures.mjs'
import { validateBlockerFile } from './verify-blockers.mjs'
import { writeAtomicJson } from './verify-admission.mjs'
import { validNotApplicable } from './verify-not-applicable.mjs'
import { PROOF_VERDICTS } from './verify-proof-build.mjs'

// The verdicts whose post records the not-applicable comment; `post` refuses the flag on others.
const NOTE_VERDICTS = ['pass', 'blocked', 'defect', 'human']

/**
 * The file flags `post` needs for the judge output `judged`, written under `logDir`, or null when
 * a required file (confidence, blockers) could not be written. Cosmetic files (notes, not-applicable
 * notes) that fail to write only drop their flag.
 *
 * @param {{fs: object, logDir: string, pr: number, head: string, judged: Record<string, any>}} input
 * @returns {string[] | null}
 */
export function verdictFileArgs({ fs, logDir, pr, head, judged }) {
  const args = []
  if (judged.verdict === 'human' && judged.confidence) {
    const file = join(logDir, `boss-verify-confidence-${pr}-${head}.json`)
    if (!writeAtomicJson(fs, file, judged.confidence)) return null
    args.push('--confidence', file)
  }
  if (['pass', 'human'].includes(judged.verdict) && judged.secondJudge) {
    const file = join(logDir, `boss-verify-second-judge-${pr}-${head}.json`)
    if (!writeAtomicJson(fs, file, judged.secondJudge)) return null
    args.push('--second-judge', file)
  }
  if (judged.verdict === 'blocked') {
    const file = join(logDir, `boss-verify-blockers-${pr}-${head}.json`)
    const payload = { version: 1, pr: judged.pr ?? pr, head, blockers: judged.blockers }
    if (!validateBlockerFile(payload).ok || !writeAtomicJson(fs, file, payload)) return null
    args.push('--blockers', file)
  }
  if (Array.isArray(judged.findingNotes) && judged.findingNotes.length) {
    const file = join(logDir, `boss-verify-notes-${pr}-${head}.json`)
    if (writeAtomicJson(fs, file, judged.findingNotes)) args.push('--notes', file)
  }
  const skipped = judged.notApplicableNotes
  if (NOTE_VERDICTS.includes(judged.verdict) && skipped?.length && validNotApplicable(skipped)) {
    const file = join(logDir, `boss-verify-not-applicable-${pr}-${head}.json`)
    if (writeAtomicJson(fs, file, skipped)) args.push('--not-applicable', file)
  }
  // The judge output a head's proof is built from; the post hands it to a detached proof run, so the
  // page upload never spends the sweep's post budget. Cosmetic like the notes.
  if (PROOF_VERDICTS.includes(judged.verdict) && judged.headSha === head) {
    const file = join(logDir, `boss-verify-judge-${pr}-${head}.json`)
    if (writeAtomicJson(fs, file, judged)) args.push('--judge', file, '--proof-detach')
  }
  return args
}

export function postArgv({
  pr,
  head,
  judged,
  fileArgs = [],
  repoArgs = [],
  dry = [],
  verdict = judged.verdict,
  reason = judged.reason,
  token = '',
}) {
  return [
    'post',
    '--pr',
    String(pr),
    '--head',
    head,
    '--verdict',
    verdict,
    ...fileArgs,
    ...(reason ? ['--reason', reason] : []),
    ...(verdict === 'human' && judged.policyFingerprint
      ? ['--policy', judged.policyFingerprint]
      : []),
    ...(['human', 'blocked'].includes(verdict) ? reviewerArgs(judged.reviewers) : []),
    ...(token ? ['--token', token] : []),
    ...repoArgs,
    ...dry,
  ]
}

const cappedStderr = (value) => {
  const line =
    String(value ?? '')
      .split('\n')
      .filter((s) => s.trim())
      .pop() ?? ''
  const runes = Array.from(line)
  // gate-region-ok: a rune cap on one stderr line, not a section window.
  return runes.length > 200 ? `${runes.slice(0, 199).join('')}…` : line
}
const postWhy = (result) => {
  const why =
    result?.payload?.reason ?? result?.payload?.trackerWrites ?? result?.error ?? 'unknown'
  const stderr = cappedStderr(result?.stderr)
  return stderr ? `${why}: ${stderr}` : why
}

// A successful park uses the existing approval/policy retry machinery; failed parks keep counting.
export function failedPostRecord(context, failure) {
  const { fs, stateFile, pr, head, judged, repo, repoArgs, dry, gate, now, logDir } = context
  const entries = stateFile ? readSweepEntries(fs, stateFile) : {}
  if (!failure) {
    clearPostFailure(entries, repo, pr)
    if (stateFile) writeSweepEntries(fs, stateFile, entries)
    return null
  }
  const stderr = cappedStderr(failure.stderr)
  let line = `skipped: post failed (${postWhy(failure)})`
  const failed = notePostFailure(
    entries,
    repo,
    pr,
    head,
    postWhy(failure),
    new Date(now()).toISOString(),
  )
  if (stateFile) writeSweepEntries(fs, stateFile, entries)
  if (!stateFile || failed.count < POST_FAILURE_PARK_AFTER)
    return { outcome: 'skipped', line, stderr }
  const notes = join(logDir, `boss-verify-post-failure-${pr}-${head}.json`)
  const message = `${judged.verdict} post failed ${failed.count} times: ${failed.why}`
  const written = writeAtomicJson(fs, notes, [
    { title: 'Verify could not post', severity: 'style', detail: message },
  ])
  const posted = written
    ? gate(
        postArgv({
          pr,
          head,
          judged,
          verdict: 'human',
          reason: 'verify-post-failed',
          fileArgs: ['--notes', notes],
          repoArgs,
          dry,
        }),
      )
    : null
  if (posted?.ok && (posted.payload?.posted || posted.payload?.skipped)) {
    clearPostFailure(entries, repo, pr)
    writeSweepEntries(fs, stateFile, entries)
    return { outcome: 'parked', line: `parked: needs human (verify-post-failed) · ${line}`, stderr }
  }
  line += ` · escalation failed (${posted ? postWhy(posted) : 'notes unwritable'})`
  return { outcome: 'skipped', line, stderr }
}
