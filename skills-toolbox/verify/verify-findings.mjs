#!/usr/bin/env node
// The findings behind a `boss/verify` verdict. The status carries only a count ("defect: 1
// finding(s)"); verify records the finding text in a PR comment and links it as the status's
// target URL. A run that did not judge the head (one that deferred to a peer's claim, or a repair
// pass woken by the send-back) reads that comment here, so the session that must fix the PR gets
// the text without a person pasting it.
import { writeFileSync } from 'node:fs'
import { spawnSync } from 'node:child_process'
import { parseArgs } from 'node:util'
import { isMainModule } from '../main-module.mjs'
import { parseBlockerTrailer } from './verify-blockers.mjs'
import {
  commandReader,
  commentsReadCall,
  readPr,
  readStatus,
  parkOfStatus,
} from './verify-gate.mjs'
import { VERIFY_CONTEXT, isSendBack } from './verify-vocabulary.mjs'

const text = (value) => typeof value === 'string' && value.trim() !== ''
const SHA = /^[a-f0-9]{40}$/i
// A comment verify wrote is by a writer; anyone may comment, so the unlinked search is narrowed.
const WRITER_ASSOCIATIONS = new Set(['OWNER', 'MEMBER', 'COLLABORATOR'])
const FINDINGS_HEADING = /^### Verification found \d+ (?:finding|blocker)\(s\) on /m

/**
 * `https://host/owner/repo/pull/12#issuecomment-345` → its parts, or null for any other URL.
 * @param {string} url
 */
export function parseCommentUrl(url) {
  const m =
    /^https:\/\/([^/\s]+)\/([^/\s]+)\/([^/\s]+)\/(?:pull|issues)\/(\d+)#issuecomment-(\d+)$/.exec(
      String(url ?? ''),
    )
  return m ? { host: m[1], repo: `${m[2]}/${m[3]}`, pr: Number(m[4]), id: m[5] } : null
}

/**
 * The bullets of a findings comment (`- **title** (file:line) — detail`, the detail may run on
 * across lines) as `{title, file, line, detail}`. Text outside that shape yields no entry; the
 * caller keeps the verbatim body beside this list.
 * @param {string} body
 */
export function parseFindingsBody(body) {
  const findings = []
  for (const raw of String(body ?? '').split('\n')) {
    const bullet = /^- \*\*(.+?)\*\*(?: \((.+?)(?::(\d+))?\))?(?: — (.*))?$/.exec(raw)
    if (bullet) {
      findings.push({
        title: bullet[1],
        file: bullet[2] ?? null,
        line: bullet[3] === undefined ? null : Number(bullet[3]),
        detail: bullet[4] ?? '',
      })
    } else if (findings.length && raw.trim() !== '' && !/^(boss-verify |<!--)/.test(raw.trim())) {
      const last = findings[findings.length - 1]
      last.detail = last.detail ? `${last.detail}\n${raw}` : raw
    }
  }
  return findings
}

/** A blocked comment's findings, from its own trailer, in the same shape. */
function blockersOf(body) {
  const file = parseBlockerTrailer(body)
  if (!file) return null
  return file.blockers.map((b) => ({
    id: b.id,
    kind: b.kind,
    severity: b.severity ?? null,
    title: b.summary,
    file: b.file ?? null,
    line: b.line ?? null,
    detail: b.text,
  }))
}

function carriesHead(body, head) {
  const lower = String(body).toLowerCase()
  return lower.includes(head.toLowerCase()) || lower.includes(head.slice(0, 12).toLowerCase())
}

function shape(body, head) {
  const blockers = blockersOf(body)
  if (blockers) return { kind: 'blockers', findings: blockers }
  if (FINDINGS_HEADING.test(body)) return { kind: 'findings', findings: parseFindingsBody(body) }
  return { kind: 'note', findings: [] }
}

function readLinked({ read, link, head }) {
  const host = link.host === 'github.com' ? [] : ['--hostname', link.host]
  const r = read('gh', ['api', ...host, `repos/${link.repo}/issues/comments/${link.id}`], {
    json: true,
  })
  if (!r.ok || typeof r.payload?.body !== 'string') return { why: 'comment-unreadable' }
  if (!carriesHead(r.payload.body, head)) return { why: 'comment-for-another-head' }
  return { body: r.payload.body, url: r.payload.html_url ?? '' }
}

// A send-back whose comment failed to link: the newest findings comment on this head by a writer.
function searchComments({ read, repo, pr, head }) {
  const r = read(...commentsReadCall(repo, pr))
  if (!r.ok || !Array.isArray(r.payload)) return { why: 'comments-unreadable' }
  const marker = `boss-verify head ${head.toLowerCase()}`
  const hits = r.payload
    .flat()
    .filter(
      (c) =>
        typeof c?.body === 'string' &&
        FINDINGS_HEADING.test(c.body) &&
        c.body
          .toLowerCase()
          .split('\n')
          .some((l) => l.trim() === marker) &&
        WRITER_ASSOCIATIONS.has(c.author_association),
    )
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))
  return hits.length
    ? { body: hits[0].body, url: hits[0].html_url ?? '' }
    : { why: 'no-findings-comment' }
}

/**
 * Whether a `boss/verify` status stands for findings: a send-back (`defect:` or `blocked:`), or a
 * `needs human:` park.
 * @param {{state?: string, description?: string} | null | undefined} status
 */
export const statusHasFindings = (status) =>
  !!status &&
  (isSendBack(status.description) ||
    parkOfStatus({ state: status.state, description: status.description }) !== null)

/**
 * The findings the head's verify status points at. `read` is verify-gate's reader; `status` is the
 * entry `readStatus` returns for `boss/verify` (`{state, description, targetUrl}`).
 *
 * - `none`: the status stands for no findings.
 * - `found`: `{url, kind, findings, text}`; `text` is the comment body verbatim, and `findings`
 *   its parsed entries (a comment of another shape parses to none; `text` still carries it).
 * - `unreadable`: `{why, url}`; a failed read is never a clean result, report the link.
 *
 * @param {{read: Function, status: any, pr: number, head: string, repo?: string}} input
 */
export function statusFindings({ read, status, pr, head, repo = '' }) {
  if (!statusHasFindings(status)) return { outcome: 'none' }
  const targetUrl = text(status.targetUrl) ? status.targetUrl : ''
  let source
  if (targetUrl) {
    const link = parseCommentUrl(targetUrl)
    if (!link || link.pr !== pr || (text(repo) && link.repo.toLowerCase() !== repo.toLowerCase()))
      return { outcome: 'unreadable', why: 'link-not-this-pr', url: targetUrl }
    source = readLinked({ read, link, head })
  } else if (isSendBack(status.description)) {
    source = searchComments({ read, repo, pr, head })
  } else {
    // A park's note is how a person reads it; without its link there is nothing to look for.
    return { outcome: 'none' }
  }
  if (!source.body) return { outcome: 'unreadable', why: source.why, url: targetUrl }
  return {
    outcome: 'found',
    url: source.url || targetUrl,
    ...shape(source.body, head),
    text: source.body,
  }
}

/**
 * The block a report carries: the link, then the comment verbatim as quoted data (its fence is
 * longer than any run of backticks inside it), or the reason it could not be read.
 * @param {{outcome: string, url?: string, text?: string, why?: string}} result
 */
export function findingsReport(result) {
  if (result.outcome === 'found') {
    const longest = Math.max(0, ...Array.from(result.text.matchAll(/`+/g), (m) => m[0].length))
    const fence = '`'.repeat(Math.max(3, longest + 1))
    return `Findings (${result.url}), quoted from verify's comment:\n${fence}\n${result.text.trim()}\n${fence}`
  }
  if (result.outcome === 'unreadable')
    return `Findings text could not be read (${result.why})${result.url ? `; read ${result.url}` : ''}`
  return ''
}

export function parseOptions(argv) {
  const [command, ...rest] = argv
  if (command !== 'show') throw new Error('expected show --pr <n> [--head <sha>] [--repo <r>]')
  const { values } = parseArgs({
    args: rest,
    strict: true,
    options: {
      pr: { type: 'string' },
      head: { type: 'string' },
      repo: { type: 'string' },
      out: { type: 'string' },
    },
  })
  const pr = Number(values.pr)
  if (!Number.isInteger(pr) || pr < 1) throw new Error('show needs --pr <positive integer>')
  if (values.head !== undefined && !SHA.test(values.head))
    throw new Error('show needs --head <40-character SHA>')
  return { pr, head: values.head ?? '', repo: values.repo ?? '', out: values.out ?? '' }
}

/**
 * Reads the head's `boss/verify` status and the findings it links. Exit code: 0 found, 3 the
 * status stands for no findings, 1 anything unreadable.
 */
export function show(options, { read = commandReader({ spawn: spawnSync }) } = {}) {
  let head = options.head
  if (!head) {
    const view = readPr(read, options.pr, options.repo)
    head = String(view.payload?.headRefOid ?? '')
    if (!view.ok || !SHA.test(head))
      return { exitCode: 1, result: { outcome: 'unreadable', why: 'pr-unreadable' } }
  }
  const reading = readStatus(read, head, options.repo, VERIFY_CONTEXT)
  if (reading.verdict === 'unknown')
    return { exitCode: 1, result: { outcome: 'unreadable', why: 'status-unreadable' } }
  const result = statusFindings({
    read,
    status: reading.contexts?.[VERIFY_CONTEXT],
    pr: options.pr,
    head,
    repo: options.repo,
  })
  return {
    exitCode: result.outcome === 'found' ? 0 : result.outcome === 'none' ? 3 : 1,
    result: { head, ...result },
  }
}

if (isMainModule(import.meta.url)) {
  try {
    const options = parseOptions(process.argv.slice(2))
    const { exitCode, result } = show(options)
    if (options.out && 'text' in result) writeFileSync(options.out, `${result.text}\n`)
    process.stdout.write(`${JSON.stringify(result)}\n`)
    process.exitCode = exitCode
  } catch (error) {
    process.stderr.write(`${error instanceof Error ? error.message : String(error)}\n`)
    process.exitCode = 2
  }
}
