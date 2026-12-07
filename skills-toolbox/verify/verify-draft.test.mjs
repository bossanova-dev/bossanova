import assert from 'node:assert/strict'
import { test } from 'node:test'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import {
  main,
  runCli,
  draftMarker,
  hasDraftMarker,
  withDraftMarker,
  fileRecovery,
  openHoldBlockers,
  readyExitCode,
} from './verify-draft.mjs'
import { buildBlockers, encodeBlockerTrailer, encodeOutcomesTrailer } from './verify-blockers.mjs'

const head = 'a'.repeat(40)
const marker = `boss-verify draft ${head}`
const headMarker = `boss-verify head ${head}`
function world(overrides = {}) {
  const values = {
    pr: { state: 'OPEN', isDraft: true, headRefOid: 'b'.repeat(40) },
    statuses: [{ context: 'boss/verify', state: 'failure', description: 'defect: 1 finding(s)' }],
    comments: [
      [
        {
          body: `${marker}\n${headMarker}`,
          user: { login: 'writer' },
          created_at: '2026-10-02T00:00:00Z',
        },
      ],
    ],
    permission: { permission: 'write' },
    ...overrides,
  }
  const calls = []
  const read = (command, args) => {
    calls.push(args)
    if (command === 'git')
      return {
        ok: args[0] !== 'merge-base' || values.ancestor !== false,
        output: values.localHead ?? 'b'.repeat(40),
      }
    let payload
    if (args[0] === 'pr' && args[1] === 'ready') return { ok: values.ready !== false }
    if (args[0] === 'pr') payload = values.pr
    else if (args[1] === 'graphql') payload = values.timeline
    else if (args[1].includes('/statuses'))
      payload = values.statusBySha?.[args[1].match(/commits\/([a-f0-9]{40})/)[1]] ?? values.statuses
    else if (args[1].includes('/comments?')) payload = values.comments
    else if (args[1].includes('/permission'))
      payload =
        values.permissionByLogin?.[decodeURIComponent(args[1].split('/').at(-2))] ??
        values.permission
    else throw new Error(`Unexpected ${command}: ${args}`)
    return payload === null
      ? { ok: false, output: '' }
      : { ok: true, payload, output: JSON.stringify(payload) }
  }
  let saved = null
  const recovery = {
    load: () => saved,
    save: (value) => {
      saved = value
    },
    clear: () => {
      saved = null
    },
  }
  return { read, calls, values, recovery, pause: async () => {} }
}
const args = ['ready', '--pr', '7', '--repo', 'o/r', '--start-sha', head]

test('draft markers are whole trimmed lines and preserve the head and blocker trailer', () => {
  assert.equal(draftMarker(head.toUpperCase()), marker)
  const body = `Findings\n${headMarker}\n<!-- blockers -->`
  assert.equal(withDraftMarker(body, head), `Findings\n${marker}\n${headMarker}\n<!-- blockers -->`)
  assert.equal(hasDraftMarker(` \t${marker} \n`, head), true)
  assert.equal(hasDraftMarker(`prefix ${marker}`, head), false)
  assert.equal(hasDraftMarker(`${marker} extra`, head), false)
})

test('ready accepts only a writer marker and newest unparked send-back for the start head', async () => {
  for (const description of ['defect: 1 finding(s)', 'blocked: 1 P1']) {
    const w = world({
      statuses: [
        {
          context: 'boss/verify',
          state: 'success',
          description: 'verified',
          updated_at: '2026-10-01T00:00:00Z',
        },
        {
          context: 'boss/verify',
          state: 'failure',
          description,
          updated_at: '2026-10-02T00:00:00Z',
        },
      ],
    })
    assert.deepEqual(await runCli(args, w), {
      exitCode: 0,
      line: JSON.stringify({ outcome: 'readied' }) + '\n',
    })
    assert.deepEqual(w.calls.at(-1), ['pr', 'ready', '7', '--repo', 'o/r'])
  }
})

test('ready preserves human drafts, stale or untrusted markers, parks and non-drafts', async () => {
  for (const [overrides, outcome, reason] of [
    [{ pr: { state: 'OPEN', isDraft: false } }, 'not-draft'],
    [{ pr: { state: 'CLOSED', isDraft: true } }, 'not-verify-drafted', 'no-send-back'],
    [{ statuses: [] }, 'not-verify-drafted', 'no-send-back'],
    [
      { statuses: [{ context: 'boss/verify', state: 'success', description: 'defect: 1' }] },
      'not-verify-drafted',
      'no-send-back',
    ],
    [
      {
        statuses: [
          { context: 'boss/verify', state: 'failure', description: 'blocked: 1 P1, needs human' },
        ],
      },
      'not-verify-drafted',
      'parked',
    ],
    [
      { comments: [[{ body: headMarker, user: { login: 'writer' } }]] },
      'not-verify-drafted',
      'no-marker',
    ],
    [
      {
        comments: [
          [
            {
              body: `${marker}\n${`boss-verify head ${'b'.repeat(40)}`}`,
              user: { login: 'writer' },
            },
          ],
        ],
      },
      'not-verify-drafted',
      'no-marker',
    ],
    [{ permission: { permission: 'read' } }, 'not-verify-drafted', 'no-marker'],
  ]) {
    const w = world(overrides)
    assert.deepEqual(await runCli(args, w), {
      exitCode: outcome === 'not-draft' ? 0 : 3,
      line: JSON.stringify({ outcome, ...(reason ? { reason } : {}) }) + '\n',
    })
    assert.equal(
      w.calls.some((c) => c[1] === 'ready'),
      false,
    )
  }
})

// The #4093 shape: verify sent back `sendBack` and drafted the PR; a repair pushed `repaired`
// without readying it and posted outcomes; a later repair starts from `repaired`, which has no
// verify status, and pushes `pushed`.
const sendBack = head
const repaired = 'c'.repeat(40)
const pushed = 'd'.repeat(40)
const outcomes = (from, to, login = 'writer') => ({
  body: `### Repair blocker outcomes\n\n${encodeOutcomesTrailer({
    version: 1,
    blockersHead: from,
    pushedHead: to,
    outcomes: [{ id: 'B1', outcome: 'fixed', commit: to }],
  })}`,
  user: { login },
  created_at: '2026-11-06T11:36:19Z',
})
const event = (__typename, createdAt) => ({ __typename, createdAt })
const timeline = (...nodes) => ({
  data: { repository: { pullRequest: { timelineItems: { nodes } } } },
})
function chainWorld(overrides = {}) {
  return world({
    pr: { state: 'OPEN', isDraft: true, headRefOid: pushed },
    localHead: pushed,
    statusBySha: {
      [repaired]: [],
      [sendBack]: [{ context: 'boss/verify', state: 'failure', description: 'blocked: 4 P2' }],
    },
    comments: [
      [
        {
          body: `### Verification found 4 blocker(s)\n${marker}\n${headMarker}`,
          user: { login: 'writer' },
          created_at: '2026-11-06T09:25:43Z',
        },
        outcomes(sendBack, repaired),
      ],
    ],
    timeline: timeline(
      event('ReadyForReviewEvent', '2026-11-06T08:42:43Z'),
      event('ConvertToDraftEvent', '2026-11-06T09:25:45Z'),
    ),
    ...overrides,
  })
}
const chainArgs = [...args.slice(0, -1), repaired]

test('ready falls back for repository, PR and timeline, preserving a human redraft', async () => {
  for (const redrafted of [false, true]) {
    const w = chainWorld()
    const original = w.read
    w.read = (command, args) => {
      if (command !== 'gh') return original(command, args)
      if (args[0] === 'repo' || (args[0] === 'pr' && args[1] === 'view') || args[1] === 'graphql')
        return { ok: false, stderr: 'API rate limit exceeded' }
      let payload
      if (args[1] === 'repos/{owner}/{repo}') payload = { full_name: 'o/r' }
      else if (args[1] === 'repos/o/r/pulls/7')
        payload = { state: 'open', draft: true, head: { sha: pushed } }
      else if (args[1]?.includes('/timeline?'))
        payload = [
          [
            {
              event: 'ready_for_review',
              created_at: redrafted ? '2026-11-06T12:00:00Z' : '2026-11-06T08:42:43Z',
            },
            {
              event: 'convert_to_draft',
              created_at: redrafted ? '2026-11-06T12:05:00Z' : '2026-11-06T09:25:45Z',
            },
          ],
        ]
      else return original(command, args)
      return { ok: true, payload, output: JSON.stringify(payload) }
    }
    const withoutRepo = chainArgs.filter(
      (value, index) => value !== '--repo' && chainArgs[index - 1] !== '--repo',
    )
    const result = await main(withoutRepo, w)
    assert.equal(result.outcome, redrafted ? 'not-verify-drafted' : 'readied')
    if (redrafted) assert.equal(result.reason, 'redrafted')
    assert.deepEqual(
      result.degraded.map((entry) => entry.read),
      ['repo-name', 'pull-request', 'draft-history'],
    )
  }
})

// The #4919/#4925 shape: verify sent back `held` for a conflict and drafted the PR; a push made
// outside repair rebased it to `rebased`, which carries only verify's `waiting: pr-draft` status
// and no repair outcomes. A repair pass that starts from `rebased` owns the hold through verify's
// own comment.
const held = 'f'.repeat(40)
const rebased = '9'.repeat(40)
const green = (name) => ({
  __typename: 'CheckRun',
  name,
  status: 'COMPLETED',
  conclusion: 'SUCCESS',
})
const red = (name) => ({ __typename: 'CheckRun', name, status: 'COMPLETED', conclusion: 'FAILURE' })
const holdComment = (blockers, login = 'writer') => ({
  body: [
    `### Verification found ${blockers.length} blocker(s) on \`${held.slice(0, 12)}\``,
    `boss-verify draft ${held}`,
    `boss-verify head ${held}`,
    encodeBlockerTrailer({ version: 1, pr: 7, head: held, blockers }),
  ].join('\n'),
  user: { login },
  created_at: '2026-12-04T16:43:39Z',
})
function holdWorld(overrides = {}, blockers = buildBlockers({ conflict: true })) {
  return world({
    pr: {
      state: 'OPEN',
      isDraft: true,
      headRefOid: rebased,
      title: '[BOS-1] Recovery key',
      body: 'Summary',
      mergeable: 'MERGEABLE',
      statusCheckRollup: [green('lint')],
    },
    localHead: rebased,
    statusBySha: {
      [rebased]: [{ context: 'boss/verify', state: 'pending', description: 'waiting: pr-draft' }],
      [held]: [{ context: 'boss/verify', state: 'failure', description: 'blocked: conflict' }],
    },
    comments: [[holdComment(blockers)]],
    timeline: timeline(
      event('ReadyForReviewEvent', '2026-12-04T15:28:25Z'),
      event('ConvertToDraftEvent', '2026-12-04T16:43:42Z'),
    ),
    ...overrides,
  })
}
const holdArgs = [...args.slice(0, -1), rebased]

test('ready readies a verify hold whose conflict a push outside repair cleared', async () => {
  const w = holdWorld()
  assert.deepEqual(await runCli(holdArgs, w), {
    exitCode: 0,
    line: JSON.stringify({ outcome: 'readied' }) + '\n',
  })
  assert.deepEqual(w.calls.at(-1), ['pr', 'ready', '7', '--repo', 'o/r'])
})

test('ready readies a verify hold whose conflict and failed checks are now cleared', async () => {
  const blockers = buildBlockers({ conflict: true, failedChecks: ['lint', 'test'] })
  const w = holdWorld(
    { pr: { ...holdWorld().values.pr, statusCheckRollup: [green('lint'), green('test')] } },
    blockers,
  )
  assert.deepEqual(await main(holdArgs, w), { outcome: 'readied' })
})

test('ready keeps a draft whose hold is not only a cleared verify one', async () => {
  const base = holdWorld().values.pr
  const finding = {
    severity: 'P1',
    title: 'Bug',
    file: 'a.go',
    line: 3,
    verified: true,
    introduced: true,
  }
  for (const [name, overrides, blockers, expected] of [
    [
      'build re-drafted after repair readied',
      {
        timeline: timeline(
          event('ReadyForReviewEvent', '2026-12-04T17:00:00Z'),
          event('ConvertToDraftEvent', '2026-12-04T17:10:00Z'),
        ),
      },
      undefined,
      { outcome: 'not-verify-drafted', reason: 'redrafted' },
    ],
    [
      'born-draft build without a verify hold',
      { comments: [[]], timeline: timeline() },
      undefined,
      { outcome: 'not-verify-drafted', reason: 'no-send-back' },
    ],
    [
      'partial build',
      { pr: { ...base, title: '[BOS-1] Recovery key (partial 2/3)' } },
      undefined,
      { outcome: 'not-verify-drafted', reason: 'partial-build' },
    ],
    [
      'operator park on the held head',
      {
        statusBySha: {
          ...holdWorld().values.statusBySha,
          [held]: [
            {
              context: 'boss/verify',
              state: 'failure',
              description: 'blocked: conflict, needs human',
            },
          ],
        },
      },
      undefined,
      { outcome: 'not-verify-drafted', reason: 'parked' },
    ],
    [
      'conflict still standing',
      { pr: { ...base, mergeable: 'CONFLICTING' } },
      undefined,
      { outcome: 'verify-held', open: ['conflict'] },
    ],
    [
      'check still failing',
      { pr: { ...base, statusCheckRollup: [red('lint')] } },
      buildBlockers({ conflict: true, failedChecks: ['lint'] }),
      { outcome: 'verify-held', open: ['check:lint'] },
    ],
    [
      'review finding',
      {},
      buildBlockers({ conflict: true, reviewFindings: [finding] }),
      { outcome: 'verify-held', open: [buildBlockers({ reviewFindings: [finding] })[0].id] },
    ],
    [
      'findings send-back without a blocker list',
      {
        comments: [
          [
            {
              ...holdComment(buildBlockers({ conflict: true })),
              body: `findings\nboss-verify draft ${held}\nboss-verify head ${held}`,
            },
          ],
        ],
      },
      undefined,
      { outcome: 'verify-held', open: ['findings'] },
    ],
    [
      'hold comment by a non-writer',
      { permission: { permission: 'read' } },
      undefined,
      { outcome: 'not-verify-drafted', reason: 'no-send-back' },
    ],
  ]) {
    const w = holdWorld(overrides, blockers)
    assert.deepEqual(
      await runCli(holdArgs, w),
      {
        exitCode: 3,
        line: JSON.stringify(expected) + '\n',
      },
      name,
    )
    assert.equal(
      w.calls.some((c) => c[1] === 'ready'),
      false,
      name,
    )
  }
})

test('ready keeps a hold whose failed check was skipped on the draft head', async () => {
  // Gating jobs skip on a draft PR, so a skipped run never exercised the fix.
  const skipped = { ...green('lint'), conclusion: 'SKIPPED' }
  const w = holdWorld(
    { pr: { ...holdWorld().values.pr, statusCheckRollup: [skipped] } },
    buildBlockers({ conflict: true, failedChecks: ['lint'] }),
  )
  assert.deepEqual(await runCli(holdArgs, w), {
    exitCode: 3,
    line: JSON.stringify({ outcome: 'verify-held', open: ['check:lint'] }) + '\n',
  })
  assert.equal(
    w.calls.some((c) => c[1] === 'ready'),
    false,
  )
})

test('a pass that pushed nothing arms re-verification only for a draft it readied', async () => {
  const noPush = [...holdArgs, '--no-push']
  const cleared = holdWorld()
  assert.deepEqual(await runCli(noPush, cleared), {
    exitCode: 0,
    line: JSON.stringify({ outcome: 'readied' }) + '\n',
  })
  const ready = holdWorld({ pr: { ...holdWorld().values.pr, isDraft: false } })
  assert.deepEqual(await runCli(noPush, ready), {
    exitCode: 3,
    line: JSON.stringify({ outcome: 'not-draft' }) + '\n',
  })
  assert.equal((await runCli(holdArgs, holdWorld({ pr: ready.values.pr }))).exitCode, 0)
  // Verify sent this very head back for findings. A push would earn a re-judge; with nothing
  // pushed, the findings still hold the draft.
  const judged = () =>
    holdWorld({
      statusBySha: {
        [rebased]: [
          { context: 'boss/verify', state: 'failure', description: 'defect: 1 finding(s)' },
        ],
      },
      comments: [
        [
          {
            ...holdComment(buildBlockers({ conflict: true })),
            body: `findings\nboss-verify draft ${rebased}\nboss-verify head ${rebased}`,
          },
        ],
      ],
    })
  const unpushed = judged()
  assert.deepEqual(await runCli(noPush, unpushed), {
    exitCode: 3,
    line: JSON.stringify({ outcome: 'verify-held', open: ['findings'] }) + '\n',
  })
  assert.equal(
    unpushed.calls.some((c) => c[1] === 'ready'),
    false,
  )
  assert.deepEqual(await main(holdArgs, judged()), { outcome: 'readied' })
  for (const [outcome, code] of [
    ['readied', 0],
    ['planned', 0],
    ['not-draft', 3],
    ['not-verify-drafted', 3],
    ['verify-held', 3],
    ['unreadable', 1],
    ['failed', 1],
  ])
    assert.equal(readyExitCode({ outcome }, { noPush: true }), code, outcome)
})

test('a pass that pushed nothing resumes a ready an earlier push earned and keeps others', async () => {
  // A pushing pass from the send-back head `head` to `b` failed to ready and checkpointed.
  const pushedHead = 'b'.repeat(40)
  const findingsHold = {
    timeline: timeline(
      event('ReadyForReviewEvent', '2026-10-01T00:00:00Z'),
      event('ConvertToDraftEvent', '2026-10-02T00:00:01Z'),
    ),
  }
  const noPushFrom = (sha) => [...args.slice(0, -1), sha, '--no-push']
  const earned = world({ ...findingsHold, ready: false })
  assert.deepEqual(await main(args, earned), { outcome: 'failed' })
  const checkpoint = earned.recovery.load()
  assert.equal(checkpoint.startSha, head)
  earned.values.ready = true
  assert.deepEqual(await runCli(noPushFrom(pushedHead), earned), {
    exitCode: 0,
    line: JSON.stringify({ outcome: 'readied', resumed: true }) + '\n',
  })
  assert.deepEqual(earned.calls.at(-1), ['pr', 'ready', '7', '--repo', 'o/r'])
  assert.equal(earned.recovery.load(), null)

  // A checkpoint for another head is not this pass's to resume: the findings hold stays a draft
  // and the checkpoint survives for the pass that pushed it.
  const other = world({ ...findingsHold, ready: false })
  await main(args, other)
  const kept = { ...other.recovery.load(), headSha: 'c'.repeat(40) }
  other.recovery.save(kept)
  other.values.ready = true
  other.calls.length = 0
  assert.deepEqual(await runCli(noPushFrom(pushedHead), other), {
    exitCode: 3,
    line: JSON.stringify({ outcome: 'verify-held', open: ['findings'] }) + '\n',
  })
  assert.equal(
    other.calls.some((c) => c[1] === 'ready'),
    false,
  )
  assert.deepEqual(other.recovery.load(), kept)
})

test('ready leaves a hold unreadable while mergeability is unobserved', async () => {
  const w = holdWorld({ pr: { ...holdWorld().values.pr, mergeable: 'UNKNOWN' } })
  assert.deepEqual(await main(holdArgs, w), { outcome: 'unreadable' })
  assert.equal(
    w.calls.some((c) => c[1] === 'ready'),
    false,
  )
})

test('openHoldBlockers clears only an observed conflict and checks that re-ran green', () => {
  const file = { blockers: buildBlockers({ conflict: true, failedChecks: ['lint'] }) }
  assert.deepEqual(
    openHoldBlockers(file, { mergeable: 'MERGEABLE', statusCheckRollup: [green('lint')] }),
    { state: 'cleared', open: [] },
  )
  for (const conclusion of ['SKIPPED', 'NEUTRAL', 'STALE'])
    assert.deepEqual(
      openHoldBlockers(file, {
        mergeable: 'MERGEABLE',
        statusCheckRollup: [{ ...green('lint'), conclusion }],
      }),
      { state: 'open', open: ['check:lint'] },
      conclusion,
    )
  assert.deepEqual(openHoldBlockers(file, { mergeable: 'MERGEABLE', statusCheckRollup: [] }), {
    state: 'open',
    open: ['check:lint'],
  })
  assert.deepEqual(
    openHoldBlockers(file, {
      mergeable: 'MERGEABLE',
      statusCheckRollup: [{ ...green('lint'), status: 'IN_PROGRESS', conclusion: '' }],
    }),
    { state: 'open', open: ['check:lint'] },
  )
  assert.deepEqual(
    openHoldBlockers(file, { mergeable: null, statusCheckRollup: [green('lint')] }),
    {
      state: 'unknown',
      open: ['conflict'],
    },
  )
  assert.deepEqual(openHoldBlockers(null, { mergeable: 'MERGEABLE' }), {
    state: 'open',
    open: ['findings'],
  })
})

test('ready keeps a double-refused PR view unreadable', async () => {
  const w = world()
  const original = w.read
  w.read = (command, argv) =>
    command === 'gh' && (argv[0] === 'pr' || argv[1]?.includes('/pulls/'))
      ? { ok: false, stderr: 'API rate limit exceeded' }
      : original(command, argv)
  assert.equal((await main(args, w)).outcome, 'unreadable')
})

test('ready owns verify draft through writer repair outcomes from a send-back head', async () => {
  const w = chainWorld()
  assert.deepEqual(await main(chainArgs, w), { outcome: 'readied' })
  assert.deepEqual(w.calls.at(-1), ['pr', 'ready', '7', '--repo', 'o/r'])

  const hop = 'e'.repeat(40)
  const twoHops = chainWorld({
    statusBySha: { ...w.values.statusBySha, [hop]: [] },
    comments: [[...w.values.comments[0], outcomes(repaired, hop)]],
  })
  assert.deepEqual(await main([...args.slice(0, -1), hop], twoHops), { outcome: 'readied' })
})

test('ready keeps a chained draft a person re-drafted or an untrusted hop links', async () => {
  for (const [overrides, expected] of [
    [
      {
        timeline: timeline(
          event('ReadyForReviewEvent', '2026-11-06T12:00:00Z'),
          event('ConvertToDraftEvent', '2026-11-06T12:05:00Z'),
        ),
      },
      { outcome: 'not-verify-drafted', reason: 'redrafted' },
    ],
    [
      { permissionByLogin: { outsider: { permission: 'read' } } },
      { outcome: 'verify-held', open: ['findings'] },
    ],
    [{ timeline: null }, { outcome: 'unreadable' }],
  ]) {
    const w = chainWorld(overrides)
    if (overrides.permissionByLogin)
      w.values.comments = [[w.values.comments[0][0], outcomes(sendBack, repaired, 'outsider')]]
    assert.deepEqual(await runCli(chainArgs, w), {
      exitCode: expected.outcome === 'unreadable' ? 1 : 3,
      line: JSON.stringify(expected) + '\n',
    })
    assert.equal(
      w.calls.some((c) => c[1] === 'ready'),
      false,
    )
  }
})

test('ready fails closed for every unreadable input and a failed mutation', async () => {
  for (const overrides of [
    { pr: null },
    { pr: {} },
    { statuses: null },
    { comments: null },
    { comments: {} },
    { permission: null },
  ]) {
    const w = world(overrides)
    assert.deepEqual(await runCli(args, w), {
      exitCode: 1,
      line: JSON.stringify({ outcome: 'unreadable' }) + '\n',
    })
    assert.equal(
      w.calls.some((c) => c[1] === 'ready'),
      false,
    )
  }
  assert.deepEqual(await runCli(args, world({ ready: false })), {
    exitCode: 1,
    line: JSON.stringify({ outcome: 'failed' }) + '\n',
  })
})

test('ready dry-run reads all evidence and plans without a write', async () => {
  const w = world()
  assert.deepEqual(await runCli([...args, '--dry-run'], w), {
    exitCode: 0,
    line: JSON.stringify({ outcome: 'planned' }) + '\n',
  })
  assert.equal(
    w.calls.some((c) => c[1] === 'ready'),
    false,
  )
  assert.equal(w.recovery.load(), null)
})

test('recovery checkpoints survive new readers, clear after success and reject damaged data', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'verify-draft-recovery-'))
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  const path = join(dir, 'nested', 'recovery.json')
  assert.equal(fileRecovery(path).load(), null)
  const record = { repo: 'o/r', pr: 7, startSha: head, headSha: 'b'.repeat(40) }
  fileRecovery(path).save(record)
  assert.deepEqual(fileRecovery(path).load(), record)
  fileRecovery(path).clear()
  assert.equal(fileRecovery(path).load(), null)
  fileRecovery(path).clear()
  writeFileSync(path, '{')
  assert.throws(() => fileRecovery(path).load())
})

test('ready retries transient mutations with the original ownership head', async () => {
  const w = world({ ready: false })
  w.pause = async () => {
    w.values.ready = true
  }
  assert.deepEqual(await main(args, w), { outcome: 'readied' })
  assert.equal(w.calls.filter((c) => c[1] === 'ready').length, 2)
  assert.equal(w.recovery.load(), null)
})

test('later repair recovers the original draft ownership after failed ready attempts', async () => {
  const w = world({ ready: false })
  assert.deepEqual(await main(args, w), { outcome: 'failed' })
  assert.equal(w.recovery.load().startSha, head)
  w.values.ready = true
  w.calls.length = 0
  assert.deepEqual(await main([...args.slice(0, -1), 'b'.repeat(40)], w), { outcome: 'readied' })
  assert.ok(w.calls.some((c) => c[1]?.includes(`/commits/${head}/statuses`)))
  assert.equal(w.recovery.load(), null)
})

test('recovery still rejects revoked writer permission and leaves personal drafts untouched', async () => {
  const w = world({ ready: false })
  await main(args, w)
  w.values.permission = { permission: 'read' }
  w.values.ready = true
  w.calls.length = 0
  assert.deepEqual(await main([...args.slice(0, -1), 'b'.repeat(40)], w), {
    outcome: 'not-verify-drafted',
    reason: 'no-marker',
  })
  assert.equal(
    w.calls.some((c) => c[1] === 'ready'),
    false,
  )
  assert.equal(w.recovery.load(), null)
})

test('recovery survives unreadable PR reads and a later repair push', async () => {
  const w = world({ pr: null })
  assert.deepEqual(await main(args, w), { outcome: 'unreadable' })
  w.values.localHead = 'c'.repeat(40)
  w.values.pr = { state: 'OPEN', isDraft: true, headRefOid: w.values.localHead }
  w.calls.length = 0
  assert.deepEqual(await main([...args.slice(0, -1), 'b'.repeat(40)], w), { outcome: 'readied' })
  assert.ok(w.calls.some((c) => c[1]?.includes(`/commits/${head}/statuses`)))
})

test('another failed repair push retains ownership across its own retries', async () => {
  const w = world({ ready: false })
  await main(args, w)
  w.values.localHead = 'c'.repeat(40)
  w.values.pr.headRefOid = w.values.localHead
  assert.deepEqual(await main([...args.slice(0, -1), 'b'.repeat(40)], w), { outcome: 'failed' })
  assert.equal(w.recovery.load().startSha, head)
  w.values.ready = true
  assert.deepEqual(await main([...args.slice(0, -1), 'c'.repeat(40)], w), { outcome: 'readied' })
})

test('recovery follows a captured repair head across rebase and refuses a moved PR head', async () => {
  const w = world({ ready: false })
  await main(args, w)
  w.values.localHead = 'c'.repeat(40)
  w.values.ancestor = false
  w.values.pr.headRefOid = w.values.localHead
  w.values.ready = true
  w.calls.length = 0
  assert.deepEqual(await main([...args.slice(0, -1), 'b'.repeat(40)], w), { outcome: 'readied' })
  assert.ok(w.calls.some((c) => c[1]?.includes(`/commits/${head}/statuses`)))
  const moved = world({ pr: { state: 'OPEN', isDraft: true, headRefOid: 'c'.repeat(40) } })
  assert.deepEqual(await main(args, moved), { outcome: 'unreadable' })
  assert.equal(
    moved.calls.some((c) => c[1] === 'ready'),
    false,
  )
})

test('ready rejects unknown flags, invalid SHAs and missing arguments as usage errors', async () => {
  for (const argv of [[...args, '--unknown'], [...args.slice(0, -1), 'nope'], ['ready']])
    await assert.rejects(main(argv, world()), (error) => error.exitCode === 2)
})

test('ready CLI exits 2 for usage errors before accessing GitHub', () => {
  for (const argv of [[...args, '--unknown'], [...args.slice(0, -1), 'nope'], ['ready']]) {
    const result = spawnSync(
      process.execPath,
      [fileURLToPath(new URL('./verify-draft.mjs', import.meta.url)), ...argv],
      { encoding: 'utf8' },
    )
    assert.equal(result.status, 2)
    assert.equal(result.stdout, '')
    assert.match(result.stderr, /verify-draft: ready needs/)
  }
})
