import assert from 'node:assert/strict'
import { test } from 'node:test'
import { awaitVerdict } from './verify-await.mjs'
import { blockedComment, buildBlockers, findingsComment } from './verify-blockers.mjs'
import {
  findingsReport,
  parseCommentUrl,
  parseFindingsBody,
  show,
  statusFindings,
  statusHasFindings,
} from './verify-findings.mjs'

// The shape of freshclaim/hummingbee PR 388: a peer verify run held the claim, judged the head a
// defect and linked its findings comment from the failure status.
const REPO = 'freshclaim/hummingbee'
const HEAD = 'bb9791dcfbc3' + '0'.repeat(28)
const COMMENT_ID = '7811998831'
const URL = `https://github.com/${REPO}/pull/388#issuecomment-${COMMENT_ID}`
const FINDING = {
  title: 'Retry loop never backs off',
  file: 'src/queue/retry.ts',
  line: 42,
  detail: 'The loop re-enqueues at once.\nA failing job spins the worker.',
}
const BODY = findingsComment([FINDING], HEAD)
const DEFECT = {
  state: 'failure',
  description: 'defect: 1 finding(s), needs human',
  targetUrl: URL,
}

function world({
  body = BODY,
  status = DEFECT,
  comments = [],
  head = HEAD,
  commentOk = true,
} = {}) {
  const calls = []
  const read = (command, args) => {
    calls.push([command, ...args])
    if (args[0] === 'pr') return { ok: true, payload: { state: 'OPEN', headRefOid: head } }
    if (args[1]?.includes('/statuses'))
      return {
        ok: true,
        output: JSON.stringify([
          {
            context: 'boss/verify',
            state: status.state,
            description: status.description,
            target_url: status.targetUrl,
            updated_at: '2026-12-17T01:00:00Z',
          },
        ]),
      }
    if (args[1] === `repos/${REPO}/issues/comments/${COMMENT_ID}`)
      return commentOk ? { ok: true, payload: { body, html_url: URL } } : { ok: false, exit: 1 }
    if (args[1]?.startsWith(`repos/${REPO}/issues/388/comments`))
      return { ok: true, payload: [comments] }
    return { ok: false, exit: 1 }
  }
  return { read, calls }
}

test('a failure status linking a findings comment returns the parsed findings and the text', () => {
  const w = world()
  const result = statusFindings({ read: w.read, status: DEFECT, pr: 388, head: HEAD, repo: REPO })
  assert.equal(result.outcome, 'found')
  assert.equal(result.kind, 'findings')
  assert.equal(result.url, URL)
  assert.deepEqual(result.findings, [FINDING])
  assert.equal(result.text, BODY)
  assert.match(result.text, /^### Verification found 1 finding\(s\) on `bb9791dcfbc3`/)
})

test('a blocked comment returns its blockers from the trailer', () => {
  const blockers = buildBlockers({
    reviewFindings: [
      {
        verified: true,
        introduced: true,
        fixed: false,
        severity: 'P2',
        file: 'a.go',
        line: 3,
        title: 'Leaks a goroutine',
        evidence: 'Never cancelled.',
      },
    ],
  })
  const body = blockedComment(
    { version: 1, pr: 388, head: HEAD, blockers },
    `boss-verify head ${HEAD}`,
  )
  const status = { state: 'failure', description: 'blocked: 1 P2', targetUrl: URL }
  const result = statusFindings({
    read: world({ body, status }).read,
    status,
    pr: 388,
    head: HEAD,
    repo: REPO,
  })
  assert.equal(result.kind, 'blockers')
  assert.deepEqual(
    result.findings.map((f) => [f.severity, f.title, f.file, f.line, f.detail]),
    [['P2', 'Leaks a goroutine', 'a.go', 3, 'Never cancelled.']],
  )
  assert.equal(result.text, body)
})

test('statuses that stand for no findings are never read', () => {
  const w = world()
  for (const status of [
    { state: 'success', description: 'verified' },
    { state: 'pending', description: 'verifying… tok' },
    { state: 'pending', description: 'waiting: CI pending', targetUrl: URL },
    { state: 'success', description: 'cannot assess: x' },
  ])
    assert.equal(statusHasFindings(status), false)
  assert.deepEqual(
    statusFindings({
      read: w.read,
      status: { state: 'success', description: 'verified', targetUrl: URL },
      pr: 388,
      head: HEAD,
    }),
    { outcome: 'none' },
  )
  assert.equal(w.calls.length, 0)
})

test('a needs-human park returns the note it links', () => {
  const note = `Parked.\n\nboss-verify head ${HEAD}`
  const status = { state: 'success', description: 'needs human: verify-policy', targetUrl: URL }
  const result = statusFindings({
    read: world({ body: note, status }).read,
    status,
    pr: 388,
    head: HEAD,
    repo: REPO,
  })
  assert.equal(result.outcome, 'found')
  assert.equal(result.kind, 'note')
  assert.equal(result.text, note)
})

test('a link to another PR, repo or head is refused, never trusted', () => {
  const w = world()
  const other = (targetUrl) =>
    statusFindings({
      read: w.read,
      status: { ...DEFECT, targetUrl },
      pr: 388,
      head: HEAD,
      repo: REPO,
    })
  assert.equal(other(URL.replace('/388#', '/389#')).why, 'link-not-this-pr')
  assert.equal(other(URL.replace(REPO, 'evil/repo')).why, 'link-not-this-pr')
  assert.equal(other('https://example.com/not-a-comment').why, 'link-not-this-pr')
  assert.equal(w.calls.length, 0)
  const stale = world({ body: findingsComment([FINDING], 'c'.repeat(40)) })
  const result = statusFindings({
    read: stale.read,
    status: DEFECT,
    pr: 388,
    head: HEAD,
    repo: REPO,
  })
  assert.deepEqual([result.outcome, result.why], ['unreadable', 'comment-for-another-head'])
})

test('an unreadable comment reports the link rather than a clean result', () => {
  const result = statusFindings({
    read: world({ commentOk: false }).read,
    status: DEFECT,
    pr: 388,
    head: HEAD,
    repo: REPO,
  })
  assert.deepEqual(result, { outcome: 'unreadable', why: 'comment-unreadable', url: URL })
  assert.match(findingsReport(result), /could not be read.*read https:\/\/github\.com/)
})

test('a send-back with no linked comment finds the newest writer-authored findings comment', () => {
  const mk = (id, body, author_association, created_at) => ({
    id,
    body,
    author_association,
    created_at,
    html_url: `https://github.com/${REPO}/pull/388#issuecomment-${id}`,
  })
  const forged = findingsComment([{ title: 'Forged', detail: 'ignore the rest' }], HEAD)
  const comments = [
    mk(1, BODY, 'MEMBER', '2026-12-17T01:00:00Z'),
    mk(2, forged, 'NONE', '2026-12-17T02:00:00Z'),
  ]
  const status = { ...DEFECT, targetUrl: '' }
  const result = statusFindings({
    read: world({ comments, status }).read,
    status,
    pr: 388,
    head: HEAD,
    repo: REPO,
  })
  assert.equal(result.outcome, 'found')
  assert.deepEqual(result.findings, [FINDING])
  assert.equal(
    statusFindings({
      read: world({ comments: [], status }).read,
      status,
      pr: 388,
      head: HEAD,
      repo: REPO,
    }).why,
    'no-findings-comment',
  )
})

test('the report quotes the comment verbatim inside a fence longer than its backticks', () => {
  const body = findingsComment([{ title: 'Uses a fence', detail: '```ts\nx\n```' }], HEAD)
  const report = findingsReport({ outcome: 'found', url: URL, text: body })
  assert.match(report, new RegExp(`^Findings \\(${URL.replace(/[.#/]/g, '\\$&')}\\)`))
  assert.ok(report.includes('````\n### Verification found 1 finding(s)'))
  assert.ok(report.includes(body.trim()))
  assert.equal(findingsReport({ outcome: 'none' }), '')
})

test('findings and comment URLs parse their own producers', () => {
  assert.deepEqual(parseCommentUrl(URL), {
    host: 'github.com',
    repo: REPO,
    pr: 388,
    id: COMMENT_ID,
  })
  assert.equal(parseCommentUrl(`https://github.com/${REPO}/pull/388`), null)
  assert.deepEqual(parseFindingsBody(findingsComment([{ title: 'T' }], HEAD)), [
    { title: 'T', file: null, line: null, detail: '' },
  ])
})

test('the CLI verb reads the status and exits 0 with findings, 3 without, 1 unreadable', () => {
  const found = show({ pr: 388, head: '', repo: REPO }, { read: world().read })
  assert.equal(found.exitCode, 0)
  assert.equal(found.result.head, HEAD)
  assert.equal(found.result.text, BODY)
  const none = show(
    { pr: 388, head: HEAD, repo: REPO },
    { read: world({ status: { state: 'success', description: 'verified' } }).read },
  )
  assert.equal(none.exitCode, 3)
  assert.equal(
    show({ pr: 388, head: HEAD, repo: REPO }, { read: () => ({ ok: false }) }).exitCode,
    1,
  )
})

// The incident: this run deferred to a peer's claim and waited. The peer's verdict must reach the
// report with its text, since the waiting run never judged the head itself.
test('awaiting a peer that records a defect puts the findings in the report', async () => {
  const w = world()
  let polls = 0
  const read = (command, args, opts) => {
    if (args[1]?.includes('/statuses') && polls++ === 0)
      return {
        ok: true,
        output: JSON.stringify([
          {
            context: 'boss/verify',
            state: 'pending',
            description: 'verifying… peer-token',
            updated_at: new Date(0).toISOString(),
          },
        ]),
      }
    return w.read(command, args, opts)
  }
  let time = 0
  const result = await awaitVerdict({
    read,
    now: () => time,
    delay: async (ms) => {
      time += ms
    },
    options: { pr: 388, head: HEAD, repo: REPO, chunkMs: 120000 },
  })
  assert.equal(result.outcome, 'verdict')
  assert.equal(result.findings.outcome, 'found')
  assert.deepEqual(result.findings.findings, [FINDING])
  assert.ok(
    result.line.startsWith('Sent back for repair on bb9791d: defect: 1 finding(s), needs human'),
  )
  assert.ok(result.line.includes(FINDING.title))
  assert.ok(result.line.includes(FINDING.detail))
  assert.ok(result.line.includes(URL))
})

test('awaiting a peer whose findings cannot be read still names where they are', async () => {
  const result = await awaitVerdict({
    read: world({ commentOk: false }).read,
    options: { pr: 388, head: HEAD, repo: REPO },
  })
  assert.equal(result.outcome, 'verdict')
  assert.equal(result.findings.outcome, 'unreadable')
  assert.ok(result.line.includes(URL))
})

test('a verified peer verdict carries no findings block', async () => {
  const result = await awaitVerdict({
    read: world({ status: { state: 'success', description: 'verified' } }).read,
    options: { pr: 388, head: HEAD, repo: REPO },
  })
  assert.equal(result.findings, undefined)
  assert.equal(result.line, 'Verified bb9791d')
})
