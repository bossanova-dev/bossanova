import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

import {
  EPIC_BATCH_CAP,
  fanoutSummary,
  initFanoutLedger,
  parentFlipDecision,
  parsePlanArgs,
  recordChildOutcome,
  routeSelectedIssue,
  runCli,
  writeLedgerFile,
} from './plan-child-fanout.mjs'
import { formatClaimComment } from '../linear-claim.mjs'
import { requiredPlanSections, withTrackerDefaults, DEFAULT_CONFIG } from '../skill-config.mjs'

// The CLI never records a gate outcome, but it imports a module that can; pin the destination so
// a spawned child under a live session never appends to the real firing-rate file.
process.env.BOSS_GATE_OUTCOME_FILE = join(tempDir('gate-outcome-fanout-'), 'outcomes.tsv')

const CLI = fileURLToPath(new URL('./plan-child-fanout.mjs', import.meta.url))

const CONFIG = withTrackerDefaults({ ...DEFAULT_CONFIG, trackerConfig: { linear: {} } })
// Default role names: agent-plan, epic, needs-human, agent-build; states Backlog → Todo.

const plannedDescription = (id) =>
  `${requiredPlanSections(DEFAULT_CONFIG)
    .map((heading) => `${heading}\n\nBody for ${heading}.`)
    .join('\n\n')
    .replace('## Planning\n\nBody for ## Planning.', `## Planning\n\n- Contract: v1`)
    .replace(
      '## Key changes\n\nBody for ## Key changes.',
      `## Key changes\n\n- \`skills-toolbox/plan/plan-child-fanout.mjs\`: ${id}.`,
    )}\n`

const issue = (id, overrides = {}) => ({
  id,
  uuid: `uuid-${id}`,
  title: `Title ${id}`,
  status: 'Backlog',
  statusType: 'unstarted',
  labels: [],
  priority: { value: 3, name: 'Medium' },
  createdAt: '2026-01-01T00:00:00Z',
  description: `notes for ${id}`,
  attachments: [],
  relations: { blockedBy: [] },
  ...overrides,
})

const planned = (id, overrides = {}) =>
  issue(id, {
    status: 'Todo',
    description: plannedDescription(id),
    attachments: [{ id: `att-${id}`, title: `Implementation plan (${id})` }],
    ...overrides,
  })

const PARENT = issue('ABC-1', { labels: [{ name: 'agent-plan' }] })

// --- parsePlanArgs ------------------------------------------------------------------------------

test('parsePlanArgs: no args is the sweep', () => {
  assert.deepEqual(parsePlanArgs([]), { mode: 'sweep', ticketId: null })
})

test('parsePlanArgs: a pasted Linear URL resolves to its id', () => {
  const parsed = parsePlanArgs(['https://linear.app/acme/issue/ABC-42/some-slug'])
  assert.equal(parsed.ticketId, 'ABC-42')
  assert.equal(parsed.mode, 'named')
})

test('parsePlanArgs: --team and selection flags pass through rather than being rejected', () => {
  const parsed = parsePlanArgs(['--team', 'Core', '--label', 'infra'])
  assert.equal(parsed.team, 'Core')
  assert.equal(parsed.mode, 'sweep')
  assert.ok(parsed.selectionFlags, 'selection flags are returned for resolve-selection')
})

test('parsePlanArgs: an unknown flag, a stray word or two tickets throw', () => {
  assert.throws(() => parsePlanArgs(['--parallel', '3']), /unknown flag --parallel/)
  assert.throws(() => parsePlanArgs(['not-a-ticket']), /not a ticket id or Linear URL/)
  assert.throws(() => parsePlanArgs(['ABC-1', 'ABC-2']), /at most one ticket/)
})

// --- routeSelectedIssue -------------------------------------------------------------------------

test('routeSelectedIssue: a spec-attachment parent resumes even when children carry agent-plan', () => {
  const parent = issue('ABC-1', {
    attachments: [{ id: 'spec-1', title: 'Epic spec (ABC-1)' }],
  })
  const children = [issue('ABC-2', { labels: [{ name: 'agent-plan' }] })]
  const route = routeSelectedIssue({ parent, children, config: CONFIG })
  assert.equal(route.verdict, 'epic-resume')
})

test('routeSelectedIssue: a planned spec parent plans the children queued under it since', () => {
  const parent = issue('ABC-1', {
    status: 'Todo',
    attachments: [{ id: 'spec-1', title: 'Epic spec (ABC-1)' }],
  })
  const verdict = (children) => routeSelectedIssue({ parent, children, config: CONFIG }).verdict
  assert.equal(
    verdict([planned('ABC-2'), issue('ABC-3', { labels: ['agent-plan'] })]),
    'epic-batch',
  )
  assert.equal(verdict([planned('ABC-2')]), 'epic-resume')
})

test('routeSelectedIssue: a queued parent whose children are all planned is planned only when named', () => {
  const children = [planned('ABC-2')]
  const bundle = { parent: PARENT, children, config: CONFIG }
  assert.equal(routeSelectedIssue({ ...bundle, named: true }).verdict, 'single')
  assert.equal(routeSelectedIssue(bundle).verdict, 'epic-batch')
  // A hand-filed buildable child shows no batch ran, so the parent's own work is still planned.
  const handFiled = [issue('ABC-3', { status: 'Todo', labels: ['agent-build'] })]
  assert.equal(routeSelectedIssue({ ...bundle, children: handFiled }).verdict, 'single')
  const epic = { ...PARENT, labels: [...PARENT.labels, 'epic'] }
  assert.equal(
    routeSelectedIssue({ ...bundle, parent: epic, children: handFiled }).verdict,
    'epic-batch',
  )
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG })
  assert.deepEqual(ledger.order, [])
  assert.equal(parentFlipDecision({ ledger, parent: PARENT, config: CONFIG }).flip, true)
})

test('an epic batch that stopped after its first child is finished, never planned as a ticket', () => {
  const start = parentFlipDecision({
    ledger: ledgerOf(1),
    parent: PARENT,
    config: CONFIG,
    start: true,
  })
  assert.deepEqual(
    { write: start.write, labels: start.labels, state: start.state },
    { write: true, labels: ['agent-plan', 'epic'], state: null },
  )
  const parent = { ...PARENT, labels: start.labels }
  const direct = { labels: ['agent-build'] }
  for (const child of [
    issue('ABC-2', { ...direct, status: 'Todo' }),
    issue('ABC-2', { ...direct, status: 'In Progress', statusType: 'started' }),
    issue('ABC-2', { ...direct, status: 'Done', statusType: 'completed' }),
  ]) {
    const bundle = { parent, children: [child], config: CONFIG }
    assert.equal(routeSelectedIssue(bundle).verdict, 'epic-batch', child.status)
    const end = parentFlipDecision({ ledger: initFanoutLedger(bundle), parent, config: CONFIG })
    assert.deepEqual([end.flip, end.labels, end.state], [true, ['epic'], 'Todo'], child.status)
  }
  const unplanned = { parent, children: [issue('ABC-2')], config: CONFIG }
  assert.equal(routeSelectedIssue(unplanned).verdict, 'epic-noop')
})

test('routeSelectedIssue: two spec attachments abort', () => {
  const parent = issue('ABC-1', {
    attachments: [
      { id: 'spec-1', title: 'Epic spec (ABC-1)' },
      { id: 'spec-2', title: 'Epic spec (ABC-1)' },
    ],
  })
  assert.equal(routeSelectedIssue({ parent, children: [], config: CONFIG }).verdict, 'abort')
})

test('routeSelectedIssue: one Agent-Plan-spelled child makes an epic batch', () => {
  const children = [issue('ABC-2', { labels: ['Agent-Plan'] }), issue('ABC-3')]
  const route = routeSelectedIssue({ parent: PARENT, children, config: CONFIG })
  assert.equal(route.verdict, 'epic-batch')
  assert.equal(route.labelledCount, 1)
  assert.equal(route.childCount, 2)
})

test('routeSelectedIssue: an archived labelled child does not make an epic batch', () => {
  const children = [issue('ABC-2', { labels: ['agent-plan'], archivedAt: '2026-01-02T00:00:00Z' })]
  assert.equal(routeSelectedIssue({ parent: PARENT, children, config: CONFIG }).verdict, 'single')
})

test('routeSelectedIssue: an epic-labelled parent with only unlabelled children is a noop', () => {
  const parent = issue('ABC-1', { labels: [{ name: 'Epic' }] })
  const route = routeSelectedIssue({ parent, children: [issue('ABC-2')], config: CONFIG })
  assert.equal(route.verdict, 'epic-noop')
  assert.match(route.reasons[0], /nothing to plan; label children "agent-plan"/)
})

test('routeSelectedIssue: no children is single', () => {
  assert.equal(
    routeSelectedIssue({ parent: PARENT, children: [], config: CONFIG }).verdict,
    'single',
  )
})

test('routeSelectedIssue: unlabelled children and no epic label is single', () => {
  const route = routeSelectedIssue({ parent: PARENT, children: [issue('ABC-2')], config: CONFIG })
  assert.equal(route.verdict, 'single')
})

test('routeSelectedIssue: a config that renames agentPlan is honoured', () => {
  const renamed = withTrackerDefaults({
    ...DEFAULT_CONFIG,
    trackerConfig: { linear: { labels: { agentPlan: 'needs-plan' } } },
  })
  const children = [issue('ABC-2', { labels: ['agent-plan'] })]
  assert.equal(routeSelectedIssue({ parent: PARENT, children, config: renamed }).verdict, 'single')
  const relabelled = [issue('ABC-2', { labels: ['Needs Plan'] })]
  assert.equal(
    routeSelectedIssue({ parent: PARENT, children: relabelled, config: renamed }).verdict,
    'epic-batch',
  )
})

test('routeSelectedIssue: a malformed bundle throws instead of guessing', () => {
  assert.throws(
    () => routeSelectedIssue({ parent: PARENT, config: CONFIG }),
    /children must be an array/,
  )
  assert.throws(
    () => routeSelectedIssue({ parent: null, children: [], config: CONFIG }),
    /no parent issue object/,
  )
})

// --- initFanoutLedger ---------------------------------------------------------------------------

const label = ['agent-plan']

test('initFanoutLedger: unlabelled, closed and already-planned children are skipped with reasons', () => {
  const children = [
    issue('ABC-2', { labels: label }),
    issue('ABC-3'),
    issue('ABC-4', { labels: label, status: 'Done', statusType: 'completed' }),
    issue('ABC-5', { labels: label, status: 'Canceled', statusType: 'canceled' }),
    planned('ABC-6', { labels: label }),
    issue('ABC-7', { labels: ['agent-plan', 'needs-human'] }),
    issue('ABC-8', { labels: label, status: 'In Progress', statusType: 'started' }),
  ]
  const ledger = initFanoutLedger({
    parent: PARENT,
    children,
    config: CONFIG,
    runScratch: '.linear-plans/run-1',
  })
  assert.deepEqual(ledger.order, ['ABC-2'])
  assert.equal(ledger.children['ABC-2'].planPath, '.linear-plans/run-1/ABC-2-title-abc-2.md')
  assert.deepEqual(
    ledger.skipped.map(({ id, reason }) => [id, reason]),
    [
      ['ABC-3', 'no-agent-plan-label'],
      ['ABC-4', 'done'],
      ['ABC-5', 'done'],
      ['ABC-6', 'already-planned'],
      ['ABC-7', 'needs-human'],
      ['ABC-8', 'not-unplanned'],
    ],
  )
  assert.equal(ledger.children['ABC-2'].uuid, 'uuid-ABC-2')
  assert.equal(ledger.children['ABC-2'].status, 'queued')
  assert.deepEqual(ledger.siblingIds, [
    'ABC-2',
    'ABC-3',
    'ABC-4',
    'ABC-5',
    'ABC-6',
    'ABC-7',
    'ABC-8',
  ])
})

test('initFanoutLedger: a blocker is ordered before its dependent even at lower priority', () => {
  const children = [
    issue('ABC-2', {
      labels: label,
      priority: { value: 1, name: 'Urgent' },
      relations: { blockedBy: [{ id: 'uuid-ABC-3', identifier: 'ABC-3' }] },
    }),
    issue('ABC-3', { labels: label, priority: { value: 4, name: 'Low' } }),
  ]
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG })
  assert.deepEqual(ledger.order, ['ABC-3', 'ABC-2'])
  assert.deepEqual(ledger.warnings, [])
})

test('initFanoutLedger: priority, then oldest, then id; None sorts last', () => {
  const children = [
    issue('ABC-2', { labels: label, priority: { value: 0, name: 'No priority' } }),
    issue('ABC-3', { labels: label, priority: { value: 4, name: 'Low' } }),
    issue('ABC-4', { labels: label, priority: { value: 1, name: 'Urgent' } }),
    issue('ABC-5', { labels: label, priority: 3, createdAt: '2025-06-01T00:00:00Z' }),
    issue('ABC-6', { labels: label, priority: 3 }),
    issue('ABC-7', { labels: label, priority: 3 }),
  ]
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG })
  assert.deepEqual(ledger.order, ['ABC-4', 'ABC-5', 'ABC-6', 'ABC-7', 'ABC-3', 'ABC-2'])
})

test('initFanoutLedger: the cap keeps the first six and leaves the rest and the parent queued', () => {
  const children = Array.from({ length: EPIC_BATCH_CAP + 2 }, (_, i) =>
    issue(`ABC-${i + 2}`, { labels: label }),
  )
  const claimed = new Set(['ABC-2'])
  let ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG, claimed })
  assert.deepEqual(ledger.order, ['ABC-3', 'ABC-4', 'ABC-5', 'ABC-6', 'ABC-7', 'ABC-8'])
  assert.deepEqual(
    ledger.skipped.map(({ id, reason }) => [id, reason]),
    [
      ['ABC-2', 'claimed'],
      ['ABC-9', 'batch-full'],
    ],
  )
  for (const id of ledger.order) ledger = recordChildOutcome(ledger, id, 'planned').ledger
  const decision = parentFlipDecision({ ledger, parent: PARENT, config: CONFIG })
  assert.equal(decision.flip, false)
  assert.match(decision.reasons[0], /2 child\(ren\) still queued/)
})

test('initFanoutLedger: a sweep plans only the children it selected', () => {
  const children = ['ABC-2', 'ABC-3'].map((id) => issue(id, { labels: label }))
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG, only: ['ABC-3'] })
  assert.deepEqual(ledger.order, ['ABC-3'])
  assert.equal(ledger.skipped[0].reason, 'not-selected')
})

test('initFanoutLedger: a blocker outside the eligible set never stalls the order', () => {
  const children = [
    issue('ABC-2', { labels: label, relations: { blockedBy: ['ABC-3', 'XYZ-9'] } }),
    issue('ABC-3', { status: 'Done', statusType: 'completed' }),
  ]
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG })
  assert.deepEqual(ledger.order, ['ABC-2'])
})

test('initFanoutLedger: an existing cycle yields priority order plus a warning, not a throw', () => {
  const children = [
    issue('ABC-2', { labels: label, priority: 4, relations: { blockedBy: ['ABC-3'] } }),
    issue('ABC-3', { labels: label, priority: 2, relations: { blockedBy: ['ABC-2'] } }),
    issue('ABC-4', { labels: label, priority: 1 }),
  ]
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG })
  assert.deepEqual(ledger.order, ['ABC-4', 'ABC-3', 'ABC-2'])
  assert.equal(ledger.warnings.length, 1)
  assert.match(ledger.warnings[0], /cycle .*ABC-2, ABC-3.*priority order/)
})

const ledgerOf = (count) =>
  initFanoutLedger({
    parent: PARENT,
    children: Array.from({ length: count }, (_, i) => issue(`ABC-${i + 2}`, { labels: label })),
    config: CONFIG,
  })

// --- recordChildOutcome -------------------------------------------------------------------------

test('recordChildOutcome: a recorded, unknown or skipped child and a bad outcome throw', () => {
  const ledger = recordChildOutcome(ledgerOf(2), 'ABC-2', 'planned').ledger
  assert.throws(() => recordChildOutcome(ledger, 'ABC-2', 'failed'), /planned → failed/)
  assert.throws(() => recordChildOutcome(ledger, 'ABC-9', 'planned'), /not in this ledger/)
  assert.throws(() => recordChildOutcome(ledger, 'ABC-3', 'bogus'), /unknown outcome/)
  const none = initFanoutLedger({ parent: PARENT, children: [issue('ABC-2')], config: CONFIG })
  assert.throws(
    () => recordChildOutcome(none, 'ABC-2', 'planned'),
    /was skipped \(no-agent-plan-label\)/,
  )
})

test('writeLedgerFile: a thrown serialisation leaves the existing file untouched and no temp', () => {
  const dir = tempDir('fanout-atomic-')
  const file = join(dir, 'ABC-1.fanout-ledger.json')
  writeLedgerFile(file, ledgerOf(1))
  const before = readFileSync(file, 'utf8')
  const circular = ledgerOf(1)
  circular.self = circular
  assert.throws(() => writeLedgerFile(file, circular), /circular/i)
  assert.throws(() => writeLedgerFile(file, { ...ledgerOf(1), big: 1n }), /BigInt/)
  assert.equal(readFileSync(file, 'utf8'), before)
  assert.deepEqual(readdirSync(dir), ['ABC-1.fanout-ledger.json'])
})

// --- summary / parent flip ----------------------------------------------------------------------

test('fanoutSummary: rows cover planned, failed and skipped children', () => {
  let ledger = initFanoutLedger({
    parent: PARENT,
    children: [
      issue('ABC-2', { labels: label }),
      issue('ABC-3', { labels: label }),
      issue('ABC-4'),
    ],
    config: CONFIG,
  })
  ledger = recordChildOutcome(ledger, 'ABC-2', 'planned').ledger
  ledger = recordChildOutcome(ledger, 'ABC-3', 'failed', { reason: 'description-invalid' }).ledger
  const summary = fanoutSummary(ledger)
  assert.equal(summary.complete, true)
  assert.equal(summary.ok, false)
  assert.deepEqual(
    summary.rows.map(({ id, outcome }) => [id, outcome]),
    [
      ['ABC-2', 'planned'],
      ['ABC-3', 'failed: description-invalid'],
      ['ABC-4', 'skipped: no-agent-plan-label'],
    ],
  )
})

const finishedLedger = (outcomes) => {
  let ledger = ledgerOf(outcomes.length)
  ledger.order.forEach((id, index) => {
    ledger = recordChildOutcome(ledger, id, outcomes[index], { reason: 'x' }).ledger
  })
  return ledger
}

test('parentFlipDecision: any failed child means no parent write', () => {
  const decision = parentFlipDecision({
    ledger: finishedLedger(['planned', 'failed']),
    parent: PARENT,
    config: CONFIG,
  })
  assert.equal(decision.flip, false)
  assert.match(decision.reasons[0], /1 child\(ren\) failed \(ABC-3\)/)
})

test('parentFlipDecision: an unfinished batch means no parent write', () => {
  const decision = parentFlipDecision({ ledger: ledgerOf(2), parent: PARENT, config: CONFIG })
  assert.equal(decision.flip, false)
  assert.match(decision.reasons[0], /2 child\(ren\) still queued/)
})

test('parentFlipDecision: all planned adds epic, strips queue labels and moves unplanned → planned', () => {
  const parent = issue('ABC-1', {
    labels: [
      { name: 'feature' },
      { name: 'Agent-Plan' },
      { name: 'agent-friendly' },
      { name: 'needs-human' },
      { name: 'agent-build' },
    ],
  })
  const decision = parentFlipDecision({
    ledger: finishedLedger(['planned', 'planned']),
    parent,
    config: CONFIG,
  })
  assert.equal(decision.flip, true)
  assert.equal(decision.write, true)
  assert.equal(decision.id, 'ABC-1')
  assert.deepEqual(decision.labels, ['feature', 'epic'])
  assert.deepEqual(decision.added, ['epic'])
  assert.deepEqual(decision.removed, ['Agent-Plan', 'agent-friendly', 'needs-human', 'agent-build'])
  assert.equal(decision.state, 'Todo')
})

test('parentFlipDecision: label and state names come from config', () => {
  const renamed = withTrackerDefaults({
    ...DEFAULT_CONFIG,
    trackerConfig: {
      linear: {
        labels: { epic: 'Initiative', agentPlan: 'needs-plan' },
        states: { unplanned: 'Inbox', planned: 'Ready' },
      },
    },
  })
  const parent = issue('ABC-1', { status: 'Inbox', labels: ['needs-plan', 'agent-plan'] })
  const decision = parentFlipDecision({
    ledger: finishedLedger(['planned']),
    parent,
    config: renamed,
  })
  assert.deepEqual(decision.labels, ['agent-plan', 'Initiative'])
  assert.equal(decision.state, 'Ready')
})

test('parentFlipDecision: a parent already in another state keeps it', () => {
  const parent = issue('ABC-1', { status: 'In Progress', labels: ['epic', 'agent-plan'] })
  const decision = parentFlipDecision({
    ledger: finishedLedger(['planned']),
    parent,
    config: CONFIG,
  })
  assert.equal(decision.flip, true)
  assert.equal(decision.state, null)
  assert.deepEqual(decision.labels, ['epic'])
})

test('parentFlipDecision: a parent that is not queued itself is never written', () => {
  const decision = parentFlipDecision({
    ledger: finishedLedger(['planned']),
    parent: issue('ABC-1', { labels: ['feature'] }),
    config: CONFIG,
  })
  assert.equal(decision.flip, false)
  assert.equal(decision.write, undefined)
})

test('parentFlipDecision: a payload for a different issue throws', () => {
  assert.throws(
    () =>
      parentFlipDecision({
        ledger: finishedLedger(['planned']),
        parent: issue('ABC-99'),
        config: CONFIG,
      }),
    /not the ledger parent ABC-1/,
  )
})

// --- CLI ----------------------------------------------------------------------------------------

const runCliIn = (cwd, args) => JSON.parse(execFileSync(process.execPath, [CLI, ...args], { cwd }))

// `claims` maps an issue id to its planning-claim comments.
const runWithClaims = async (t, cwd, args, claims) => {
  const read = []
  const out = []
  t.mock.method(process.stdout, 'write', (text) => out.push(text) > 0)
  const code = await runCli(args, {
    cwd,
    now: Date.parse('2026-01-01T01:00:00Z'),
    resolveAdapter: () => ({
      readClaimComments: async (id) => {
        read.push(id)
        return { id, identifier: id, comments: claims[id] ?? [] }
      },
    }),
  })
  t.mock.restoreAll()
  return { code, read, result: JSON.parse(out.join('')) }
}
const claim = (createdAt) => [
  {
    id: 'c1',
    body: formatClaimComment('a'.repeat(32), 'other-session', { scope: 'plan' }),
    createdAt,
  },
]
const LIVE = '2026-01-01T00:30:00Z'
const EXPIRED = '2025-12-31T22:59:00Z'

test('CLI: route stops a child whose parent another run has claimed, until the claim expires', async (t) => {
  const dir = tempDir('fanout-cli-')
  const bundle = join(dir, 'ABC-2.fanout-route.json')
  const child = { ...issue('ABC-2', { labels: label }), parentId: 'ABC-1' }
  writeFileSync(bundle, JSON.stringify({ parent: child, children: [] }))
  const route = async (createdAt) =>
    (await runWithClaims(t, dir, ['route', bundle], { 'ABC-1': claim(createdAt) })).result
  assert.equal((await route(LIVE)).verdict, 'epic-claimed')
  assert.equal((await route(EXPIRED)).verdict, 'single')
  const queued = [issue('ABC-3', { labels: label })]
  writeFileSync(bundle, JSON.stringify({ parent: child, children: queued }))
  assert.equal((await route(LIVE)).verdict, 'epic-batch', "the grandparent's run leaves this out")
})

test('CLI: an epic batch leaves out a child another run holds, then records and flips', async (t) => {
  const dir = tempDir('fanout-cli-')
  const bundle = join(dir, 'ABC-1.fanout-route.json')
  const ledger = join(dir, 'ABC-1.fanout-ledger.json')
  const parentFile = join(dir, 'parent.json')
  const children = Array.from({ length: 10 }, (_, i) => issue(`ABC-${i + 2}`, { labels: label }))
  writeFileSync(bundle, JSON.stringify({ parent: PARENT, children }))
  writeFileSync(parentFile, JSON.stringify(PARENT))
  assert.equal(runCliIn(dir, ['route', bundle]).verdict, 'epic-batch')

  const args = ['init', bundle, ledger, '--children', 'ABC-2,ABC-3']
  const { read, result } = await runWithClaims(t, dir, args, {
    'ABC-2': claim(LIVE),
    'ABC-3': claim(EXPIRED),
  })
  assert.deepEqual(result.order, ['ABC-3'])
  assert.equal(result.skipped.find((row) => row.id === 'ABC-2').reason, 'claimed')
  assert.deepEqual(read, ['ABC-2', 'ABC-3'], 'children outside the batch cost no claim read')

  assert.equal(runCliIn(dir, ['record', ledger, 'ABC-3', 'planned']).status, 'planned')
  assert.equal(runCliIn(dir, ['summary', ledger]).ok, true)
  assert.equal(runCliIn(dir, ['parent-flip', ledger, parentFile]).flip, false)
})

test('parentFlipDecision: a sweep never writes a parent a person marked needs-human', () => {
  const ledger = initFanoutLedger({
    parent: PARENT,
    children: [planned('ABC-2')],
    config: CONFIG,
    only: [],
  })
  const parent = issue('ABC-1', { labels: ['agent-plan', 'needs-human'] })
  assert.equal(parentFlipDecision({ ledger, parent: PARENT, config: CONFIG }).flip, true)
  assert.equal(parentFlipDecision({ ledger, parent, config: CONFIG }).flip, false)
})

test('CLI: an unreadable claim fails closed', async (t) => {
  const dir = tempDir('fanout-cli-')
  const bundle = join(dir, 'ABC-2.fanout-route.json')
  writeFileSync(bundle, JSON.stringify({ parent: { ...PARENT, parentId: 'ABC-9' }, children: [] }))
  t.mock.method(process.stderr, 'write', () => true)
  const resolveAdapter = () => ({
    readClaimComments: async () => {
      throw new Error('tracker down')
    },
  })
  assert.equal(await runCli(['route', bundle], { cwd: dir, resolveAdapter }), 1)
})

test('CLI: bad input exits 1; a bad verb exits 2', () => {
  const dir = tempDir('fanout-cli-bad-')
  const run = (args) => spawnSync(process.execPath, [CLI, ...args], { cwd: dir }).status
  assert.equal(run(['route', join(dir, 'missing.json')]), 1)
  assert.equal(run(['frobnicate']), 2)
})

test('parentFlipDecision: nothing planned now or earlier leaves the parent untouched', () => {
  const children = [issue('ABC-2', { labels: ['agent-plan', 'needs-human'] })]
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG })
  assert.deepEqual(ledger.order, [])
  const decision = parentFlipDecision({ ledger, parent: PARENT, config: CONFIG })
  assert.equal(decision.flip, false)
  assert.match(decision.reasons[0], /no child was planned/)
})

test('parentFlipDecision: a resume whose children were all planned earlier still flips', () => {
  const children = [planned('ABC-2', { labels: label })]
  const ledger = initFanoutLedger({ parent: PARENT, children, config: CONFIG })
  assert.deepEqual(ledger.order, [])
  assert.equal(parentFlipDecision({ ledger, parent: PARENT, config: CONFIG }).flip, true)
})

const withoutLabels = (base) => {
  const copy = { ...base }
  delete copy.labels
  return copy
}

test('routeSelectedIssue and initFanoutLedger: refuse a parent with no labels array, accept empty arrays and unlabelled children', () => {
  const badParents = [
    withoutLabels(issue('ABC-1')),
    issue('ABC-1', { labels: undefined }),
    issue('ABC-1', { labels: null }),
    issue('ABC-1', { labels: {} }),
    issue('ABC-1', { labels: 'epic' }),
  ]
  for (const bad of badParents) {
    assert.throws(
      () => routeSelectedIssue({ parent: bad, children: [], config: CONFIG }),
      /labels/i,
      `routeSelectedIssue must reject parent labels=${JSON.stringify(bad.labels)}`,
    )
    assert.throws(
      () => initFanoutLedger({ parent: bad, children: [], config: CONFIG }),
      /labels/i,
      `initFanoutLedger must reject parent labels=${JSON.stringify(bad.labels)}`,
    )
  }

  for (const empty of [issue('ABC-1', { labels: [] }), issue('ABC-1', { labels: { nodes: [] } })]) {
    assert.equal(
      routeSelectedIssue({ parent: empty, children: [], config: CONFIG }).verdict,
      'single',
    )
    assert.deepEqual(initFanoutLedger({ parent: empty, children: [], config: CONFIG }).order, [])
  }

  const childWithoutLabels = withoutLabels(issue('ABC-2'))
  assert.equal(
    routeSelectedIssue({
      parent: issue('ABC-1', { labels: [] }),
      children: [childWithoutLabels],
      config: CONFIG,
    }).verdict,
    'single',
  )
  const ledger = initFanoutLedger({
    parent: issue('ABC-1', { labels: [] }),
    children: [childWithoutLabels],
    config: CONFIG,
  })
  assert.deepEqual(ledger.order, [])
  assert.deepEqual(
    ledger.skipped.map(({ id, reason }) => [id, reason]),
    [['ABC-2', 'no-agent-plan-label']],
  )
})

test('parentFlipDecision: refuses a parent with no labels array and accepts both label shapes', () => {
  const ledger = finishedLedger(['planned'])
  const badParents = [
    withoutLabels(issue('ABC-1')),
    issue('ABC-1', { labels: undefined }),
    issue('ABC-1', { labels: null }),
    issue('ABC-1', { labels: {} }),
  ]
  for (const bad of badParents) {
    assert.throws(
      () => parentFlipDecision({ ledger, parent: bad, config: CONFIG }),
      /labels/i,
      `parentFlipDecision must reject parent labels=${JSON.stringify(bad.labels)}`,
    )
  }

  for (const queued of [
    issue('ABC-1', { labels: ['agent-plan'] }),
    issue('ABC-1', { labels: { nodes: [{ name: 'agent-plan' }] } }),
  ]) {
    const decision = parentFlipDecision({ ledger, parent: queued, config: CONFIG })
    assert.equal(decision.flip, true)
    assert.equal(decision.write, true)
    assert.deepEqual(decision.labels, ['epic'])
    assert.deepEqual(decision.added, ['epic'])
    assert.deepEqual(decision.removed, ['agent-plan'])
  }
})

test('CLI: route and parent-flip exit 1 naming missing labels when parent has no labels array', () => {
  const dir = tempDir('fanout-cli-missing-labels-')
  const bundle = join(dir, 'ABC-1.fanout-route.json')
  const ledger = join(dir, 'ABC-1.fanout-ledger.json')
  const parentFile = join(dir, 'parent.json')
  const noLabelsParent = withoutLabels(issue('ABC-1'))
  writeFileSync(bundle, JSON.stringify({ parent: noLabelsParent, children: [] }))
  writeFileSync(ledger, JSON.stringify(finishedLedger(['planned'])))
  writeFileSync(parentFile, JSON.stringify(noLabelsParent))

  const run = (args) => {
    try {
      execFileSync(process.execPath, [CLI, ...args], { cwd: dir, encoding: 'utf8', stdio: 'pipe' })
      return { status: 0, stderr: '' }
    } catch (error) {
      return { status: error.status, stderr: String(error.stderr) }
    }
  }

  const routeResult = run(['route', bundle])
  assert.equal(routeResult.status, 1)
  assert.match(routeResult.stderr, /labels/i)

  const flipResult = run(['parent-flip', ledger, parentFile])
  assert.equal(flipResult.status, 1)
  assert.match(flipResult.stderr, /labels/i)
})

test('read-issue-shaped and MCP-shaped parents produce identical route verdicts and flip decisions', () => {
  const readIssueParent = (
    id,
    { status = 'Backlog', stateType = 'unstarted', labels = [], attachments = [] } = {},
  ) => ({
    id,
    identifier: id,
    uuid: `uuid-${id}`,
    title: `Title ${id}`,
    description: `notes for ${id}`,
    status,
    state: { name: status, type: stateType },
    team: 'Core',
    labels,
    attachments,
  })
  const mcpParent = (
    id,
    { status = 'Backlog', statusType = 'unstarted', labels = [], attachments = [] } = {},
  ) => ({
    id,
    uuid: `uuid-${id}`,
    title: `Title ${id}`,
    description: `notes for ${id}`,
    status,
    statusType,
    labels: labels.map((name) => ({ name })),
    attachments,
  })

  const specAttachment = [
    {
      id: 'spec-1',
      title: 'Epic spec (ABC-1)',
      subtitle: null,
      url: 'https://example.test/spec-1',
      createdAt: '2026-01-01T00:00:00Z',
    },
  ]
  const routeCases = [
    {
      name: 'epic-resume',
      expectedVerdict: 'epic-resume',
      parentOpts: { labels: ['agent-plan'], attachments: specAttachment },
      children: [issue('ABC-2', { labels: ['agent-plan'] })],
    },
    {
      name: 'epic-noop',
      expectedVerdict: 'epic-noop',
      parentOpts: { labels: ['epic'] },
      children: [issue('ABC-2')],
    },
    {
      name: 'epic-batch',
      expectedVerdict: 'epic-batch',
      parentOpts: { labels: ['agent-plan'] },
      children: [issue('ABC-2', { labels: ['agent-plan'] }), issue('ABC-3')],
    },
    {
      name: 'single',
      expectedVerdict: 'single',
      parentOpts: { labels: ['agent-plan'] },
      children: [],
    },
  ]

  for (const { name, expectedVerdict, parentOpts, children } of routeCases) {
    const fromReadIssue = routeSelectedIssue({
      parent: readIssueParent('ABC-1', parentOpts),
      children,
      config: CONFIG,
    })
    const fromMcp = routeSelectedIssue({
      parent: mcpParent('ABC-1', parentOpts),
      children,
      config: CONFIG,
    })
    assert.equal(fromReadIssue.verdict, expectedVerdict, name)
    assert.deepEqual(fromReadIssue, fromMcp, `${name} verdict must match`)
  }

  const flipCases = [
    {
      name: 'unplanned parent with queue labels',
      ledger: finishedLedger(['planned', 'planned']),
      parentOpts: {
        status: 'Backlog',
        stateType: 'unstarted',
        statusType: 'unstarted',
        labels: ['feature', 'Agent-Plan', 'agent-friendly', 'needs-human', 'agent-build'],
      },
    },
    {
      name: 'in-progress parent that is not queued',
      ledger: finishedLedger(['planned']),
      parentOpts: {
        status: 'In Progress',
        stateType: 'started',
        statusType: 'started',
        labels: ['epic'],
      },
    },
  ]

  for (const { name, ledger, parentOpts } of flipCases) {
    const fromReadIssue = parentFlipDecision({
      ledger,
      parent: readIssueParent('ABC-1', parentOpts),
      config: CONFIG,
    })
    const fromMcp = parentFlipDecision({
      ledger,
      parent: mcpParent('ABC-1', parentOpts),
      config: CONFIG,
    })
    assert.deepEqual(fromReadIssue, fromMcp, `${name} flip decision must match`)
  }
})
