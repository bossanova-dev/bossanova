import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import {
  judge,
  post,
  decideVerdict,
  main,
  operatorMarkers,
  extensionRecordMarker,
} from './verify-gate.mjs'
import { pathParkFacts } from './verify-path-parks.mjs'
import { secondJudgeMarker } from './verify-second-judge.mjs'
import { verifyPolicyFromConfigText } from '../skill-config.mjs'

const HEAD = 'a'.repeat(40)
const BASE = 'b'.repeat(40)
const TRIAL = 'c'.repeat(40)
const PR_URL = 'https://github.com/o/r/pull/7'
const PATHS = ['judge/rules.mjs', 'AGENTS.md']
const ASKS = ['config:the-verify-judge-cannot-grade-itself', 'agent-rules']
const CONFIG = {
  verifyDefaults: {
    alwaysHumanPaths: [{ glob: 'judge/**', label: 'the verify judge (cannot grade itself)' }],
    secondJudge: { asks: ASKS },
    merge: { auto: [{ level: 'high' }] },
  },
}
const DIFF = PATHS.map(
  (p) => `diff --git a/${p} b/${p}\n--- a/${p}\n+++ b/${p}\n@@ -1 +1 @@\n-old\n+new\n`,
).join('')
const answer = (extra = {}) => ({
  version: 1,
  ran: true,
  head: HEAD,
  agent: 'claude',
  asks: ASKS.map((area) => ({
    area,
    verdict: 'pass',
    confidence: 'high',
    reason: 'Verified the changed behavior',
  })),
  ...extra,
})
const comment = (body, id = 2) => ({
  id,
  user: { login: 'judge-fixture' },
  author_association: 'MEMBER',
  created_at: '2026-10-01T01:00:00Z',
  body,
})
async function withFile(value, fn) {
  const dir = mkdtempSync(join(tmpdir(), 'verify-second-gate-'))
  try {
    const file = join(dir, 'record.json')
    writeFileSync(file, JSON.stringify(value))
    return await fn(file)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5 })
  }
}
function fixture({
  paths = PATHS,
  baseConfig = CONFIG,
  headConfig = {},
  trial = null,
  verify = null,
  comments = [],
  writer = true,
}) {
  const ok = (payload) => ({ ok: true, payload, output: JSON.stringify(payload), exit: 0 })
  const fail = () => ({ ok: false, exit: 1, output: '' })
  const trees = []
  const writes = []
  const config = (value) =>
    ok({
      type: 'file',
      encoding: 'base64',
      content: Buffer.from(JSON.stringify(value)).toString('base64'),
    })
  const read = (command, args) => {
    if (trial && command === 'boss' && args[0] === 'show')
      return trial.session === null
        ? fail()
        : ok({ session: trial.session ?? { is_verify_only: true, policy_ref: 'dev-config' } })
    if (trial && command === 'git' && args[0] === 'ls-remote')
      return trial.missing
        ? { ok: false, exit: 2, output: '' }
        : { ok: true, exit: 0, output: `${TRIAL}\trefs/heads/dev-config` }
    if (command === 'git' && args[0] === 'diff') return { ok: true, output: DIFF }
    if (command !== 'gh') return fail()
    if (args.includes('POST')) {
      writes.push(args)
      return ok({ id: 90, html_url: PR_URL + '#issuecomment-90' })
    }
    if (trial && args.includes(`repos/o/r/contents/.boss-skills.json?ref=${TRIAL}`))
      return config(trial.config ?? baseConfig)
    if (args[0] === 'pr')
      return ok({
        state: 'OPEN',
        number: 7,
        url: PR_URL,
        title: 'feat: a thing',
        body: 'Tracker issue: https://linear.app/acme/issue/ABC-1/thing',
        isDraft: false,
        additions: 10,
        deletions: 2,
        headRefOid: HEAD,
        baseRefName: 'main',
        mergeStateStatus: 'CLEAN',
        statusCheckRollup: [{ name: 'ci', status: 'COMPLETED', conclusion: 'SUCCESS' }],
      })
    const path = args.find((arg) => /^repos\/|^graphql$/.test(arg)) ?? args[1]
    if (path === 'graphql')
      return ok({
        data: {
          repository: { pullRequest: { reviews: { nodes: [] }, timelineItems: { nodes: [] } } },
        },
      })
    if (/\/pulls\/7\/files/.test(path)) return ok([paths.map((filename) => ({ filename }))])
    // The verify judge already ran on this head and raised nothing (`W10` is `[]`).
    if (path.includes('/comments?'))
      return ok([
        [
          {
            id: 1,
            user: { login: 'judge-fixture' },
            author_association: 'MEMBER',
            created_at: '2026-10-01T00:00:00Z',
            body: `<!-- boss-judge-record head=${HEAD} areas=W10 -->`,
          },
          ...comments,
        ],
      ])
    if (path === 'repos/o/r/commits/main') return ok({ sha: BASE })
    if (path.endsWith('/permission')) return ok({ permission: writer ? 'admin' : 'read' })
    if (path === `repos/o/r/contents/.boss-skills.json?ref=${BASE}`)
      return ok({
        type: 'file',
        encoding: 'base64',
        content: Buffer.from(JSON.stringify(baseConfig)).toString('base64'),
      })
    if (path.includes('/contents/')) return { ...fail(), payload: { status: '404' } }
    if (path.includes('/statuses'))
      return ok([
        [
          ...(verify
            ? [{ context: 'boss/verify', updated_at: '2026-10-01T12:00:00Z', ...verify }]
            : []),
          { context: 'boss/build', state: 'success', updated_at: '2026-10-01T00:00:00Z' },
        ],
      ])
    if (path.includes('actions/runs?'))
      return ok([
        {
          workflow_runs: path.includes(HEAD)
            ? [{ name: 'CI', status: 'completed', conclusion: 'success', head_sha: HEAD }]
            : [],
        },
      ])
    if (path.includes('/check-runs'))
      return ok([
        {
          total_count: 1,
          check_runs: [{ name: 'ci', status: 'completed', conclusion: 'success' }],
        },
      ])
    if (path.endsWith('/status')) return ok({ statuses: [] })
    return fail()
  }
  return {
    read,
    now: () => Date.parse('2026-10-02T00:00:00Z'),
    discover: () => ({ extensions: [], skipped: [] }),
    trustedTree: ({ baseSha }) => {
      trees.push(baseSha)
      return { ok: true, root: '/trusted' }
    },
    trees,
    writes,
    adapter: { applyIssueWrites: async () => ({ ok: true, outcome: 'ok', applied: [] }) },
    treeAreaFacts: pathParkFacts,
    loadConfig: () => headConfig,
    exists: () => false,
    ...(trial ? { sessionId: 'sess-trial', runDir: null } : {}),
  }
}

test('judge asks for the other model only after the ordinary judge is settled', async () => {
  const r = await judge({ pr: 7, repo: 'o/r' }, fixture({}))
  assert.equal(r.verdict, 'second-judge-required')
  assert.deepEqual(
    r.secondJudgeEnvelope.asks.map((a) => a.area),
    ASKS,
  )
  assert.equal(r.secondJudgeEnvelope.headSha, HEAD)
  assert.match(r.secondJudgeEnvelope.diff, /\+new/)
  const deps = fixture({})
  const read = deps.read
  deps.read = (cmd, args, opts) =>
    args.some((a) => String(a).includes('/comments?'))
      ? { ok: true, payload: [[]], output: '[[]]' }
      : read(cmd, args, opts)
  assert.equal((await judge({ pr: 7, repo: 'o/r' }, deps)).verdict, 'judge-required')
})

test('high passes cover protected and agent asks, and the CLI accepts the same file', async () => {
  await withFile(answer(), async (file) => {
    const r = await main(
      ['judge', '--pr', '7', '--repo', 'o/r', '--second-judge', file],
      fixture({}),
    )
    assert.equal(r.verdict, 'pass')
    assert.ok(r.confidence.merge.decisions.every((a) => a.covered))
    assert.deepEqual(
      r.confidence.merge.decisions.map((a) => a.secondJudge),
      [{ agent: 'claude' }, { agent: 'claude' }],
    )
  })
})

test('non-high, parked, unavailable, malformed and moved-head records retain the parks with reasons', async () => {
  for (const value of [
    answer({
      asks: answer().asks.map((a, i) => ({
        ...a,
        confidence: i ? 'moderate' : 'high',
        reason: 'Needs more evidence',
      })),
    }),
    answer({
      asks: answer().asks.map((a) => ({ ...a, verdict: 'park', reason: 'Review the boundary' })),
    }),
    { version: 1, ran: false, reason: 'agent not authenticated' },
    answer({ head: 'd'.repeat(40) }),
    { bad: 'record' },
  ])
    await withFile(value, async (file) => {
      const r = await judge({ pr: 7, repo: 'o/r', secondJudge: file }, fixture({}))
      assert.equal(r.verdict, 'human')
      assert.ok(r.reasons.includes('human-review:asks') || r.reasons.includes('always-human-path'))
      const posted = await post(
        {
          pr: 7,
          repo: 'o/r',
          head: HEAD,
          verdict: 'human',
          reason: r.reason,
          secondJudge: file,
          confidence: undefined,
          dryRun: true,
        },
        fixture({}),
      )
      const body = posted.writes
        .filter((w) => w.body)
        .map((w) => w.body)
        .join('\n')
      assert.match(body, /second judge/i)
      if (value.ran === true && value.head === HEAD) {
        assert.match(body, /claude/)
        assert.match(body, /high|moderate/)
        assert.match(body, /Needs more evidence|Review the boundary/)
      } else assert.match(body, /unavailable/i)
    })
})

test('policy edits and never-eligible asks keep their floor after a second-judge pass', async () => {
  await withFile(answer(), async (file) => {
    const r = await judge(
      { pr: 7, repo: 'o/r', secondJudge: file },
      fixture({ paths: [...PATHS, '.boss-skills.json'] }),
    )
    assert.equal(r.verdict, 'human')
    assert.equal(
      r.confidence.merge.decisions.find((a) => a.area === 'verify-policy').covered,
      false,
    )
  })
  const mixed = await judge(
    { pr: 7, repo: 'o/r' },
    fixture({ paths: [...PATHS, '.boss-skills.json'] }),
  )
  assert.equal(mixed.verdict, 'human')
})

test('post records passed asks once, a trusted marker is reused and an untrusted one cannot pass', async () => {
  await withFile(answer(), async (file) => {
    const first = await main(
      [
        'post',
        '--pr',
        '7',
        '--repo',
        'o/r',
        '--head',
        HEAD,
        '--verdict',
        'pass',
        '--second-judge',
        file,
        '--dry-run',
      ],
      fixture({}),
    )
    const bodies = first.writes.map((w) => w.body).filter(Boolean)
    const body = bodies.find((b) => b.includes('boss-second-judge'))
    assert.ok(body)
    const recorded = comment(body)
    assert.equal(operatorMarkers([recorded]).find((m) => m.kind === 'second-judge').agent, 'claude')
    const reused = await judge({ pr: 7, repo: 'o/r' }, fixture({ comments: [recorded] }))
    assert.equal(reused.verdict, 'pass')
    const again = await post(
      { pr: 7, repo: 'o/r', head: HEAD, verdict: 'pass', secondJudge: file, dryRun: true },
      fixture({ comments: [recorded] }),
    )
    assert.equal(again.writes.filter((w) => w.body?.includes('boss-second-judge')).length, 0)
    const untrusted = await judge(
      { pr: 7, repo: 'o/r' },
      fixture({ comments: [recorded], writer: false }),
    )
    assert.notEqual(untrusted.verdict, 'pass')
    const moved = await judge(
      { pr: 7, repo: 'o/r' },
      fixture({ comments: [comment(secondJudgeMarker('d'.repeat(40), 'claude', ASKS))] }),
    )
    assert.equal(moved.verdict, 'second-judge-required')
  })
})

test('without the opt-in block the verdict remains human even with a file', async () => {
  const baseConfig = structuredClone(CONFIG)
  delete baseConfig.verifyDefaults.secondJudge
  await withFile(answer(), async (file) => {
    const r = await judge({ pr: 7, repo: 'o/r', secondJudge: file }, fixture({ baseConfig }))
    assert.equal(r.verdict, 'human')
  })
})

test('an explicit failed file takes precedence over a passed marker for this head', async () => {
  const comments = [comment(secondJudgeMarker(HEAD, 'claude', ASKS))]
  await withFile({ version: 1, ran: false, reason: 'probe failed' }, async (file) => {
    assert.equal(
      (await judge({ pr: 7, repo: 'o/r', secondJudge: file }, fixture({ comments }))).verdict,
      'human',
    )
  })
})

test('extension results and review receipt settle before a second judge is requested', async () => {
  const deps = fixture({})
  const extension = {
    name: 'checks',
    role: 'verify',
    skillPath: '/trusted/SKILL.md',
    dir: '/trusted',
  }
  deps.discover = () => ({ extensions: [extension], skipped: [] })
  assert.equal((await judge({ pr: 7, repo: 'o/r' }, deps)).verdict, 'extensions-required')
  const raw = deps.read
  deps.discover = () => ({ extensions: [], skipped: [] })
  deps.read = (cmd, args, opts) =>
    args.some((a) => String(a).includes('/statuses'))
      ? { ok: true, payload: [[]], output: '[[]]' }
      : raw(cmd, args, opts)
  const withoutReceipt = await judge({ pr: 7, repo: 'o/r' }, deps)
  assert.notEqual(withoutReceipt.verdict, 'second-judge-required')
})

test('a capped ask is never covered or sent to the second judge', async () => {
  const deps = fixture({})
  deps.treeAreaFacts = (paths, policy) => {
    const f = pathParkFacts(paths, policy)
    f.areas.push({
      area: 'capped:agent-rules',
      label: 'Agent rules capped',
      source: 'cap',
      defaultAsk: 'always',
      paths: ['AGENTS.md'],
      cap: {
        key: 'capped:agent-rules',
        label: 'Agent rules',
        cappedAt: '2026-10-01T00:00:00Z',
        escapes: [],
      },
    })
    return f
  }
  const initial = await judge({ pr: 7, repo: 'o/r' }, deps)
  assert.equal(initial.verdict, 'human')
  await withFile(answer(), async (file) => {
    const r = await judge({ pr: 7, repo: 'o/r', secondJudge: file }, deps)
    assert.equal(r.verdict, 'human')
    assert.ok(r.confidence.merge.decisions.some((a) => a.source === 'cap' && !a.covered))
  })
})

test('a reused marker never invents high confidence for an ask it did not pass', async () => {
  const r = await judge(
    { pr: 7, repo: 'o/r' },
    fixture({ comments: [comment(secondJudgeMarker(HEAD, 'claude', [ASKS[0]]))] }),
  )
  assert.equal(r.verdict, 'human')
  const missing = r.secondJudge.asks.find((a) => a.area === ASKS[1])
  assert.equal(missing.verdict, 'park')
  assert.equal(missing.confidence, 'low')
  assert.match(missing.reason, /no recorded high-confidence pass/i)
})

test('a partial second-judge marker preserves the remaining standing park without rerunning extensions', async () => {
  const deps = fixture({
    verify: { state: 'success', description: 'needs human: human-review:asks' },
    comments: [
      comment(secondJudgeMarker(HEAD, 'claude', [ASKS[0]])),
      comment(extensionRecordMarker(HEAD, 'checks:pass'), 3),
    ],
  })
  deps.discover = () => ({
    extensions: [
      { name: 'checks', role: 'verify', skillPath: '/trusted/SKILL.md', dir: '/trusted' },
    ],
    skipped: [],
  })
  const held = await judge({ pr: 7, repo: 'o/r' }, deps)
  assert.equal(held.verdict, 'human')
  assert.equal(held.reason, 'human-review:asks')
  assert.equal(held.held, true)
  assert.equal(held.extensionEnvelope, undefined)
  assert.deepEqual(
    held.confidence.merge.decisions.map((ask) => [ask.area, ask.covered]),
    [
      [ASKS[0], true],
      [ASKS[1], false],
    ],
  )
  await withFile(answer(), async (file) => {
    const fresh = await judge({ pr: 7, repo: 'o/r', secondJudge: file }, deps)
    assert.equal(fresh.verdict, 'extensions-required')
    assert.equal(fresh.held, undefined)
  })
})
