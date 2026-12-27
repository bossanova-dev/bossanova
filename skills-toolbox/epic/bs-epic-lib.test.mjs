// scripts/bs-epic-lib.test.mjs — node:test, mirroring linear-deps-lib.test.mjs style.
// Unit tests for the /bs-epic pure scheduling library. node builtins only.

import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  normalizeTicket,
  classifyTickets,
  buildGraph,
  readyTickets,
  transitiveDependents,
  transitiveDependentCounts,
  nextToMerge,
  parseEpicArgs,
  parseTicketRef,
  buildCombinedRun,
  mergeBlockedExternalBlockers,
  classifyChildLiveness,
  classifyChildSettled,
  isReadyDisplayLabel,
  CHILD_LIVENESS_VERDICTS,
  CHILD_LIVENESS_ACTIONS,
  classifyRepairLease,
  resolveStateRole,
  resolvePlannedState,
  REPAIR_STALL_WINDOW_MS,
} from './bs-epic-lib.mjs'
// The REAL per-owner reporting subject. AC5's "reported for each owner" half is a
// claim about this function, so the test has to call it rather than re-derive the
// fan-out locally from parentsByChild (which production does not even read).
import { projectProgressByParent } from './progress-comment.mjs'

const t = (id, over = {}) => ({
  id,
  title: id,
  priority: 3,
  createdAt: '2026-01-01T00:00:00Z',
  stateName: 'Todo',
  stateType: 'unstarted',
  labels: ['agent-build'],
  planUrl: `https://proof.bossanova.dev/${id}`,
  planAttachment: { title: `Implementation plan (${id})`, url: `https://uploads.example/${id}.md` },
  blockedBy: [],
  ...over,
})

// --- normalizeTicket ------------------------------------------------------

test('normalizeTicket: raw GraphQL shape uses extractBlockers + state.{name,type}', () => {
  const issue = {
    id: 'issue-uuid-5',
    identifier: 'BOS-5',
    title: 'Do the thing',
    priority: 2,
    createdAt: '2026-01-01T00:00:00Z',
    state: { name: 'Todo', type: 'unstarted' },
    labels: ['agent-build'],
    attachments: [
      { title: 'Implementation plan (BOS-5)', url: 'https://uploads.linear.app/o/BOS-5' },
    ],
    inverseRelations: {
      nodes: [
        {
          type: 'blocks',
          issue: {
            id: 'blocker-uuid-1',
            identifier: 'BOS-1',
            state: { name: 'Todo', type: 'unstarted' },
          },
        },
      ],
    },
  }
  const ticket = normalizeTicket(issue)
  assert.equal(ticket.id, 'BOS-5')
  assert.equal(ticket.title, 'Do the thing')
  assert.equal(ticket.priority, 2)
  assert.equal(ticket.stateName, 'Todo')
  assert.equal(ticket.stateType, 'unstarted')
  assert.deepEqual(ticket.labels, ['agent-build'])
  assert.equal(ticket.planUrl, 'https://uploads.linear.app/o/BOS-5')
  assert.deepEqual(ticket.planAttachment, issue.attachments[0])
  assert.deepEqual(ticket.blockedBy, ['BOS-1'])
})

test('normalizeTicket: MCP get_issue includeRelations shape uses relations.blockedBy + status/statusType + priority.value', () => {
  const issue = {
    id: 'BOS-6',
    title: 'MCP ticket',
    priority: { value: 1, name: 'Urgent' },
    createdAt: '2026-02-01T00:00:00Z',
    status: 'Todo',
    statusType: 'unstarted',
    labels: ['agent-build'],
    attachments: [
      { title: 'Implementation plan (BOS-6)', url: 'https://uploads.linear.app/o/BOS-6' },
    ],
    relations: {
      blockedBy: [{ identifier: 'BOS-2' }, 'BOS-3'],
    },
  }
  const ticket = normalizeTicket(issue)
  assert.equal(ticket.id, 'BOS-6')
  assert.equal(ticket.priority, 1)
  assert.equal(ticket.stateName, 'Todo')
  assert.equal(ticket.stateType, 'unstarted')
  assert.equal(ticket.planUrl, 'https://uploads.linear.app/o/BOS-6')
  assert.deepEqual(ticket.planAttachment, issue.attachments[0])
  assert.deepEqual(ticket.blockedBy, ['BOS-2', 'BOS-3'])
})

test('normalizeTicket: falls back to an already-flat blockedBy array when no relation shape is present', () => {
  const ticket = normalizeTicket({
    id: 'BOS-7',
    title: 'Flat',
    priority: 3,
    createdAt: '2026-01-01T00:00:00Z',
    stateName: 'Todo',
    stateType: 'unstarted',
    labels: [],
    blockedBy: ['BOS-1', 'BOS-2'],
  })
  assert.deepEqual(ticket.blockedBy, ['BOS-1', 'BOS-2'])
  assert.equal(ticket.stateName, 'Todo')
  assert.equal(ticket.stateType, 'unstarted')
})

test('normalizeTicket: link-only plans retain display metadata but have no native attachment', () => {
  const ticket = normalizeTicket({
    id: 'BOS-8',
    title: 'Links fallback',
    priority: 3,
    createdAt: '2026-01-01T00:00:00Z',
    stateName: 'Todo',
    stateType: 'unstarted',
    labels: [],
    links: [{ title: 'Implementation plan (BOS-8)', url: 'https://proof.bossanova.dev/BOS-8' }],
    blockedBy: [],
  })
  assert.equal(ticket.planUrl, 'https://proof.bossanova.dev/BOS-8')
  assert.equal(ticket.planAttachment, null)
})

test('normalizeTicket: a canonical attachment takes precedence over a stale plan link', () => {
  const ticket = normalizeTicket({
    id: 'BOS-999',
    title: 'Attachment precedence',
    priority: 3,
    createdAt: '2026-01-01T00:00:00Z',
    stateName: 'Todo',
    stateType: 'unstarted',
    labels: [],
    links: [{ title: 'Implementation plan (BOS-999)', url: 'https://example.test/stale.md' }],
    attachments: [
      {
        id: 'attachment-id',
        title: 'Implementation plan (BOS-999)',
        url: 'https://uploads.linear.app/o/current',
        createdAt: '2026-02-01T00:00:00Z',
      },
    ],
    blockedBy: [],
  })
  assert.equal(ticket.planUrl, 'https://uploads.linear.app/o/current')
  assert.equal(ticket.planAttachment?.id, 'attachment-id')
})

test('normalizeTicket: does not accept an untitled attachment as a plan', () => {
  const ticket = normalizeTicket({
    id: 'BOS-999',
    title: 'Untitled attachment',
    priority: 3,
    createdAt: '2026-01-01T00:00:00Z',
    stateName: 'Todo',
    stateType: 'unstarted',
    labels: [],
    attachments: [{ id: 'attachment-id', url: 'https://uploads.example/current.md' }],
    blockedBy: [],
  })
  assert.equal(ticket.planUrl, null)
  assert.equal(ticket.planAttachment, null)
})

test('normalizeTicket: a pull-request link titled like a plan is not the plan', () => {
  const ticket = normalizeTicket({
    id: 'ACME-7',
    title: 'Add a pricing plan picker',
    status: 'Todo',
    labels: ['agent-build'],
    attachments: [
      {
        id: 'gh-1',
        title: '[ACME-7] Add a pricing plan picker',
        url: 'https://github.com/acme/app/pull/12',
      },
    ],
  })
  assert.equal(ticket.planAttachment, null)
})

test('normalizeTicket: reads attachments from a GraphQL connection payload', () => {
  const attachment = {
    id: 'a',
    title: 'Implementation plan (ACME-8)',
    url: 'https://uploads.linear.app/o/a',
  }
  assert.equal(
    normalizeTicket({ id: 'ACME-8', attachments: { nodes: [attachment] } }).planAttachment,
    attachment,
  )
})

test('normalizeTicket: carries the description, and null when the payload has none', () => {
  assert.equal(normalizeTicket({ id: 'BOS-1', description: 'Do it.' }).description, 'Do it.')
  assert.equal(normalizeTicket({ id: 'BOS-1' }).description, null)
})

test('normalizeTicket: planUrl is null when no matching attachment/link exists', () => {
  const ticket = normalizeTicket({
    id: 'BOS-9',
    title: 'No plan',
    priority: 3,
    createdAt: '2026-01-01T00:00:00Z',
    stateName: 'Todo',
    stateType: 'unstarted',
    labels: [],
    blockedBy: [],
  })
  assert.equal(ticket.planUrl, null)
  assert.equal(ticket.planAttachment, null)
})

// --- classifyTickets --------------------------------------------------------

test('classifyTickets: planned-state + agent-build + plan is eligible', () => {
  const { eligible } = classifyTickets([t('BOS-1')], 'Todo')
  assert.equal(eligible.length, 1)
})
test('classifyTickets: a child with no plan attachment is buildable from a free-form description', () => {
  const child = normalizeTicket({
    id: 'BOS-2',
    title: 'Free-form child',
    status: 'Todo',
    statusType: 'unstarted',
    labels: ['agent-build'],
    attachments: [],
    description: 'The retry button on the settings page does nothing; make it re-run the sync.',
  })
  const { eligible, skipped } = classifyTickets([child], 'Todo')
  assert.deepEqual(
    eligible.map((tk) => tk.id),
    ['BOS-2'],
  )
  assert.deepEqual(skipped, [])
})
test('classifyTickets: a terse, title-only or non-Latin child is buildable', () => {
  const { eligible, skipped } = classifyTickets(
    [
      t('BOS-5', { title: 'Bump goose', planAttachment: null, description: null }),
      t('BOS-6', { title: 'Fix typo', planAttachment: null, description: '' }),
      t('BOS-7', { title: '', planAttachment: null, description: 'ログイン画面の誤字を修正する' }),
    ],
    'Todo',
  )
  assert.deepEqual(
    eligible.map((tk) => tk.id),
    ['BOS-5', 'BOS-6', 'BOS-7'],
  )
  assert.deepEqual(skipped, [])
})
test('classifyTickets: a child with no plan attachment and no title or description text is skipped', () => {
  const { eligible, skipped } = classifyTickets(
    [
      t('BOS-2', { title: '', planAttachment: null, description: '' }),
      t('BOS-3', { title: ' ', planAttachment: null, description: '<!-- template -->' }),
      t('BOS-4', { title: '--', planAttachment: null }),
    ],
    'Todo',
  )
  assert.equal(eligible.length, 0)
  assert.deepEqual(
    skipped.map((s) => s.ticket.id),
    ['BOS-2', 'BOS-3', 'BOS-4'],
  )
  for (const s of skipped) assert.match(s.reason, /nothing to build from/)
})
test('classifyTickets: needs-human, missing plan, not-planned, In Progress all skip with reasons', () => {
  const { skipped } = classifyTickets(
    [
      t('BOS-1', { labels: ['needs-human'] }),
      t('BOS-2', { title: '', planAttachment: null }),
      t('BOS-3', { stateName: 'Unplanned' }),
      t('BOS-4', { stateName: 'In Progress' }),
    ],
    'Todo',
  )
  assert.equal(skipped.length, 4)
  for (const s of skipped) assert.ok(s.reason.length > 0)
})
test('classifyTickets: labels and state match regardless of case and separators, and honour config names', () => {
  const { eligible, skipped } = classifyTickets(
    [
      t('BOS-1', { labels: ['Agent-Build'], stateName: 'todo' }),
      t('BOS-2', { labels: ['agent_build', 'Needs Human'] }),
      t('BOS-3', { labels: ['ready-for-agents'] }),
    ],
    'Todo',
    { agentBuildLabel: 'ready-for-agents' },
  )
  assert.deepEqual(
    eligible.map((tk) => tk.id),
    ['BOS-3'],
  )
  const defaults = classifyTickets([t('BOS-1', { labels: ['Agent-Build'] })], 'Todo')
  assert.equal(defaults.eligible.length, 1)
  assert.match(skipped.find((entry) => entry.ticket.id === 'BOS-2').reason, /needs-human/)
})
test('classifyTickets: Done child counts as done, not skipped', () => {
  const { done } = classifyTickets(
    [t('BOS-1', { stateName: 'Done', stateType: 'completed' })],
    'Todo',
  )
  assert.equal(done.length, 1)
})
test('classifyTickets: planned state is config-driven, not hard-coded', () => {
  // A repo whose configured planned state is a different word: the ticket in that
  // state is eligible, and one named "Todo" is skipped as not-yet-planned. Proves
  // the eligibility gate reads the passed planned-state name, never a baked literal.
  const tickets = [t('BOS-1', { stateName: 'Ready' }), t('BOS-2', { stateName: 'Todo' })]
  const { eligible, skipped } = classifyTickets(tickets, 'Ready')
  assert.deepEqual(
    eligible.map((tk) => tk.id),
    ['BOS-1'],
  )
  assert.deepEqual(
    skipped.map((s) => s.ticket.id),
    ['BOS-2'],
  )
  assert.match(skipped[0].reason, /expected Ready/)
})
test('classifyTickets: a missing planned-state name fails closed', () => {
  // Rather than silently marking every ticket eligible (or none), an unresolved
  // planned-state config surfaces loudly so a mis-configured repo cannot spawn
  // sessions for unplanned work.
  for (const bad of [undefined, null, '']) {
    assert.throws(() => classifyTickets([t('BOS-1')], bad), /plannedState/)
  }
})

// --- readyTickets / buildGraph / transitiveDependents -----------------------

test('readyTickets: blocked ticket not ready until blocker merged', () => {
  const g = buildGraph([t('BOS-1'), t('BOS-2', { blockedBy: ['BOS-1'] })])
  assert.deepEqual(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).map((x) => x.id),
    ['BOS-1'],
  )
  assert.deepEqual(
    readyTickets(g, {
      merged: new Set(['BOS-1']),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).map((x) => x.id),
    ['BOS-2'],
  )
})
test('readyTickets: in-flight tickets are excluded, and a green-but-unmerged blocker still gates', () => {
  // Loop-termination invariant: greens stay in inFlight until merged, so
  // readyTickets must never re-list an in-flight ticket (double-spawn guard),
  // and a dependent stays blocked until the blocker is actually in `merged`.
  const g = buildGraph([t('BOS-1'), t('BOS-2', { blockedBy: ['BOS-1'] })])
  assert.deepEqual(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(['BOS-1']), // BOS-1 launched (possibly green, unmerged)
      externallyCleared: new Set(),
    }).map((x) => x.id),
    [], // BOS-1 not re-listed; BOS-2 still gated on the unmerged blocker
  )
})

test('readyTickets: a blocker outside the node set is gated by externallyCleared, never by merged', () => {
  // The wiring contract the skill prose describes: a done sibling is not a
  // graph node, so its edge is external — putting its id in `merged` must NOT
  // unblock the dependent; only `externallyCleared` does.
  const g = buildGraph([t('BOS-2', { blockedBy: ['BOS-1'] })]) // BOS-1 not a node
  assert.equal(
    readyTickets(g, {
      merged: new Set(['BOS-1']),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).length,
    0,
  )
  assert.equal(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(['BOS-1']),
    }).length,
    1,
  )
})

test('readyTickets: external blocker gates until externallyCleared', () => {
  const g = buildGraph([t('BOS-2', { blockedBy: ['BOS-999'] })])
  assert.equal(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).length,
    0,
  )
  assert.equal(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(['BOS-999']),
    }).length,
    1,
  )
})
test('readyTickets: priority order then oldest createdAt', () => {
  const g = buildGraph([
    t('BOS-1', { priority: 3 }),
    t('BOS-2', { priority: 1 }),
    t('BOS-3', { priority: 1, createdAt: '2025-01-01T00:00:00Z' }),
  ])
  assert.deepEqual(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).map((x) => x.id),
    ['BOS-3', 'BOS-2', 'BOS-1'],
  )
})
test('transitiveDependents: failure cascades through chain', () => {
  const g = buildGraph([
    t('BOS-1'),
    t('BOS-2', { blockedBy: ['BOS-1'] }),
    t('BOS-3', { blockedBy: ['BOS-2'] }),
  ])
  assert.deepEqual([...transitiveDependents(g, new Set(['BOS-1']))].sort(), ['BOS-2', 'BOS-3'])
})
test('readyTickets: failed ticket cascade-skips its dependents (single authority)', () => {
  const g = buildGraph([
    t('BOS-1'),
    t('BOS-2', { blockedBy: ['BOS-1'] }),
    t('BOS-3', { blockedBy: ['BOS-2'] }),
  ])
  const ready = readyTickets(g, {
    merged: new Set(),
    failed: new Set(['BOS-1']),
    inFlight: new Set(),
    externallyCleared: new Set(),
  })
  assert.deepEqual(
    ready.map((x) => x.id),
    [],
  )
})
test('readyTickets: cycle does not run forever — cyclic tickets are never ready', () => {
  const g = buildGraph([t('BOS-1', { blockedBy: ['BOS-2'] }), t('BOS-2', { blockedBy: ['BOS-1'] })])
  assert.equal(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).length,
    0,
  )
})

// --- nextToMerge --------------------------------------------------------------

test('nextToMerge: prefers green whose blockers are all merged', () => {
  const g = buildGraph([t('BOS-1'), t('BOS-2', { blockedBy: ['BOS-1'] })])
  assert.equal(nextToMerge([{ id: 'BOS-2' }, { id: 'BOS-1' }], g, new Set()), 'BOS-1')
})
test('nextToMerge: returns null when no green is mergeable', () => {
  const g = buildGraph([t('BOS-0'), t('BOS-1', { blockedBy: ['BOS-0'] })])
  assert.equal(nextToMerge([{ id: 'BOS-1' }], g, new Set()), null)
})
test('nextToMerge: ties break on priority then oldest createdAt', () => {
  const g = buildGraph([
    t('BOS-1', { priority: 3 }),
    t('BOS-2', { priority: 1, createdAt: '2026-02-01T00:00:00Z' }),
    t('BOS-3', { priority: 1, createdAt: '2025-01-01T00:00:00Z' }),
  ])
  assert.equal(
    nextToMerge([{ id: 'BOS-1' }, { id: 'BOS-2' }, { id: 'BOS-3' }], g, new Set()),
    'BOS-3',
  )
})

// --- parseEpicArgs --------------------------------------------------------------

test('parseEpicArgs: parent, list, parallel override, agent override, bounds', () => {
  assert.deepEqual(parseEpicArgs(['BOS-100']), {
    mode: 'parent',
    parentId: 'BOS-100',
    parentIds: ['BOS-100'],
    ids: [],
    parallel: 4,
    agent: 'claude',
    assumeCleared: [],
    assumeClearedAndMerge: [],
  })
  assert.deepEqual(parseEpicArgs(['BOS-1', 'BOS-2']).ids, ['BOS-1', 'BOS-2'])
  assert.equal(parseEpicArgs(['BOS-1', 'BOS-2']).parentId, null)
  assert.equal(parseEpicArgs(['BOS-100', '--parallel', '2']).parallel, 2)
  assert.equal(parseEpicArgs(['BOS-100', '--agent', 'codex']).agent, 'codex')
  assert.throws(() => parseEpicArgs(['--parallel', '9', 'BOS-1']))
  assert.throws(() => parseEpicArgs([]))
})
test('parseEpicArgs: --team is a tracker team, never a ticket ref (BOS-1393)', () => {
  assert.equal(parseEpicArgs(['BOS-100', '--team', ' Platform ']).team, 'Platform')
  assert.deepEqual(parseEpicArgs(['--team', 'Platform', 'BOS-1', 'BOS-2']).ids, ['BOS-1', 'BOS-2'])
  assert.equal('team' in parseEpicArgs(['BOS-100']), false, 'absent unless given')
  for (const argv of [
    ['BOS-1', '--team'],
    ['BOS-1', '--team', ''],
    ['BOS-1', '--team', '--parallel', '2'],
    ['BOS-1', '--team', 'A', '--team', 'B'],
  ]) {
    assert.throws(() => parseEpicArgs(argv), /--team requires/, JSON.stringify(argv))
  }
})
test('parseEpicArgs: rejects out-of-bounds and non-integer --parallel', () => {
  assert.throws(() => parseEpicArgs(['BOS-1', '--parallel', '0']))
  assert.throws(() => parseEpicArgs(['BOS-1', '--parallel', '2.5']))
  assert.throws(() => parseEpicArgs(['BOS-1', '--parallel', 'abc']))
})
test('parseEpicArgs: rejects a positional that does not look like a ticket id (typo guard)', () => {
  assert.throws(() => parseEpicArgs(['BOS-1', 'prallel']))
})
test('parseEpicArgs: rejects --agent with a missing or flag-like value', () => {
  assert.throws(() => parseEpicArgs(['BOS-1', '--agent']))
  assert.throws(() => parseEpicArgs(['BOS-1', '--agent', '--parallel']))
})

// --- parseTicketRef / Linear URL parsing ----------------------------------------

test('parseTicketRef: accepts a bare id or a pasted Linear issue URL', () => {
  assert.equal(parseTicketRef('BOS-179'), 'BOS-179')
  assert.equal(parseTicketRef('  BOS-179  '), 'BOS-179')
  assert.equal(
    parseTicketRef('https://linear.app/bossanova-dev/issue/BOS-179/make-bs-epic-work-headlessly'),
    'BOS-179',
  )
  assert.equal(parseTicketRef('https://linear.app/acme/issue/ACME-42'), 'ACME-42')
  assert.equal(parseTicketRef('https://linear.app/acme/issue/ACME-42?foo=bar'), 'ACME-42')
  assert.equal(parseTicketRef('not-a-ticket'), null)
  assert.equal(parseTicketRef('https://example.com/issue/BOS-1'), null)
  assert.equal(parseTicketRef(undefined), null)
})

test('parseTicketRef: accepts an issue URL on any tracker host', () => {
  assert.equal(parseTicketRef('https://issues.so/acme/issue/ACME-42/slug'), 'ACME-42')
  assert.equal(parseTicketRef('https://issues.so/issue/ACME-42'), null)
  assert.equal(parseTicketRef('see https://issues.so/acme/issue/ACME-42'), null)
})

test('parseEpicArgs: accepts a pasted Linear issue URL as the parent', () => {
  const parsed = parseEpicArgs(['https://linear.app/bossanova-dev/issue/BOS-157/some-epic-slug'])
  assert.equal(parsed.parentId, 'BOS-157')
  assert.equal(parsed.ids.length, 0)
})

test('parseEpicArgs: accepts Linear URLs mixed with ids in an explicit list', () => {
  const parsed = parseEpicArgs(['BOS-1', 'https://linear.app/bossanova-dev/issue/BOS-2/slug'])
  assert.deepEqual(parsed.ids, ['BOS-1', 'BOS-2'])
  assert.equal(parsed.parentId, null)
})

// --- --assume-cleared vs --assume-cleared-and-merge (split override) --------------

test('parseEpicArgs: --assume-cleared and --assume-cleared-and-merge are distinct, repeatable', () => {
  const parsed = parseEpicArgs([
    'BOS-100',
    '--assume-cleared',
    'BOS-9',
    '--assume-cleared-and-merge',
    'BOS-10',
    '--assume-cleared',
    'https://linear.app/bossanova-dev/issue/BOS-11/slug',
  ])
  assert.deepEqual(parsed.assumeCleared, ['BOS-9', 'BOS-11'])
  assert.deepEqual(parsed.assumeClearedAndMerge, ['BOS-10'])
})

test('parseEpicArgs: --assume-cleared* validate their value', () => {
  assert.throws(() => parseEpicArgs(['BOS-1', '--assume-cleared']))
  assert.throws(() => parseEpicArgs(['BOS-1', '--assume-cleared', '--parallel']))
  assert.throws(() => parseEpicArgs(['BOS-1', '--assume-cleared', 'notaticket']))
  assert.throws(() => parseEpicArgs(['BOS-1', '--assume-cleared-and-merge']))
  assert.throws(() => parseEpicArgs(['BOS-1', '--assume-cleared-and-merge', 'notaticket']))
})

test('transitiveDependentCounts: re-exported here and ranks ready launches (BOS-1272)', () => {
  const g = buildGraph([
    t('BOS-1', { priority: 4 }),
    t('BOS-2', { blockedBy: ['BOS-1'] }),
    t('BOS-3', { blockedBy: ['BOS-2'] }),
    t('BOS-9', { priority: 1 }),
  ])
  assert.equal(transitiveDependentCounts(g).get('BOS-1'), 2)
  assert.deepEqual(
    readyTickets(g, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).map((x) => x.id),
    ['BOS-1', 'BOS-9'],
  )
})

// --- --epic multi-root selector (BOS-1272) ---------------------------------------

test('parseEpicArgs: one positional stays parent mode with its legacy keys intact', () => {
  const parsed = parseEpicArgs(['BOS-100'])
  assert.equal(parsed.mode, 'parent')
  assert.equal(parsed.parentId, 'BOS-100')
  assert.deepEqual(parsed.ids, [])
  assert.deepEqual(parsed.parentIds, ['BOS-100'])
})

test('parseEpicArgs: two or more positionals stay list mode with its legacy keys intact', () => {
  const parsed = parseEpicArgs(['BOS-1', 'BOS-2', 'BOS-3'])
  assert.equal(parsed.mode, 'list')
  assert.equal(parsed.parentId, null)
  assert.deepEqual(parsed.ids, ['BOS-1', 'BOS-2', 'BOS-3'])
  assert.deepEqual(parsed.parentIds, [])
})

test('parseEpicArgs: a repeated positional is NOT deduplicated (count decides the mode)', () => {
  // Deduplicating here would collapse two positionals to one and silently flip
  // an explicit-list invocation into parent mode.
  const parsed = parseEpicArgs(['BOS-1', 'BOS-1'])
  assert.equal(parsed.mode, 'list')
  assert.deepEqual(parsed.ids, ['BOS-1', 'BOS-1'])
})

test('parseEpicArgs: a single --epic is parents mode, not parent mode', () => {
  const parsed = parseEpicArgs(['--epic', 'BOS-100'])
  assert.equal(parsed.mode, 'parents')
  assert.deepEqual(parsed.parentIds, ['BOS-100'])
  assert.deepEqual(parsed.ids, [])
  // parentId stays null so a legacy single-parent consumer cannot silently run
  // only the first of several requested roots.
  assert.equal(parsed.parentId, null)
})

test('parseEpicArgs: --epic is repeatable and accepts ids and Linear URLs', () => {
  const parsed = parseEpicArgs([
    '--epic',
    'BOS-100',
    '--epic',
    'https://linear.app/bossanova-dev/issue/BOS-200/some-epic-slug',
  ])
  assert.equal(parsed.mode, 'parents')
  assert.deepEqual(parsed.parentIds, ['BOS-100', 'BOS-200'])
})

test('parseEpicArgs: duplicate --epic roots deduplicate in first-seen order', () => {
  const parsed = parseEpicArgs([
    '--epic',
    'BOS-200',
    '--epic',
    'BOS-100',
    '--epic',
    'https://linear.app/acme/issue/BOS-200/slug',
    '--epic',
    'BOS-100',
  ])
  assert.deepEqual(parsed.parentIds, ['BOS-200', 'BOS-100'])
})

test('parseEpicArgs: --epic composes with the other flags in arbitrary order', () => {
  const parsed = parseEpicArgs([
    '--parallel',
    '2',
    '--epic',
    'BOS-100',
    '--assume-cleared',
    'BOS-9',
    '--agent',
    'codex',
    '--epic',
    'BOS-200',
    '--assume-cleared-and-merge',
    'BOS-10',
  ])
  assert.equal(parsed.mode, 'parents')
  assert.deepEqual(parsed.parentIds, ['BOS-100', 'BOS-200'])
  assert.equal(parsed.parallel, 2)
  assert.equal(parsed.agent, 'codex')
  assert.deepEqual(parsed.assumeCleared, ['BOS-9'])
  assert.deepEqual(parsed.assumeClearedAndMerge, ['BOS-10'])
})

test('parseEpicArgs: --epic mixed with a positional ticket ref is rejected', () => {
  assert.throws(() => parseEpicArgs(['BOS-1', '--epic', 'BOS-100']), /--epic/)
  assert.throws(() => parseEpicArgs(['--epic', 'BOS-100', 'BOS-1']), /--epic/)
  assert.throws(() => parseEpicArgs(['--epic', 'BOS-100', 'BOS-1', 'BOS-2']), /--epic/)
})

test('parseEpicArgs: --epic with a missing or malformed value is rejected', () => {
  assert.throws(() => parseEpicArgs(['--epic']), /--epic/)
  assert.throws(() => parseEpicArgs(['--epic', '--parallel', '2']), /--epic/)
  assert.throws(() => parseEpicArgs(['--epic', 'notaticket']), /--epic/)
  assert.throws(() => parseEpicArgs(['--epic', 'https://example.com/issue/BOS-1']), /--epic/)
})

test('parseEpicArgs: an unknown flag is still rejected alongside --epic', () => {
  assert.throws(() => parseEpicArgs(['--epic', 'BOS-100', '--epics', 'BOS-200']), /unknown flag/)
})

test('parseEpicArgs: neither a positional nor an --epic is still an error', () => {
  assert.throws(() => parseEpicArgs(['--parallel', '2']), /at least one/)
})

// --- buildCombinedRun (combined-run model) ---------------------------------------

test('buildCombinedRun: deduplicates the child universe while preserving membership', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-100', 'BOS-200'],
    childrenByParent: {
      'BOS-100': ['BOS-1', 'BOS-2'],
      'BOS-200': ['BOS-2', 'BOS-3'],
    },
  })
  assert.deepEqual(run.parentIds, ['BOS-100', 'BOS-200'])
  assert.deepEqual(run.childIds, ['BOS-1', 'BOS-2', 'BOS-3'])
  assert.deepEqual(run.childrenByParent, {
    'BOS-100': ['BOS-1', 'BOS-2'],
    'BOS-200': ['BOS-2', 'BOS-3'],
  })
  assert.deepEqual(run.parentsByChild, {
    'BOS-1': ['BOS-100'],
    'BOS-2': ['BOS-100', 'BOS-200'],
    'BOS-3': ['BOS-200'],
  })
})

test('buildCombinedRun: is plain serializable data (no Map/Set survives JSON)', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-100'],
    childrenByParent: { 'BOS-100': ['BOS-1'] },
  })
  assert.deepEqual(JSON.parse(JSON.stringify(run)), run)
})

test('buildCombinedRun: accepts normalized ticket objects as children, not just ids', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-100'],
    childrenByParent: { 'BOS-100': [t('BOS-1'), { identifier: 'BOS-2' }, 'BOS-1'] },
  })
  assert.deepEqual(run.childIds, ['BOS-1', 'BOS-2'])
  assert.deepEqual(run.childrenByParent['BOS-100'], ['BOS-1', 'BOS-2'])
})

test('buildCombinedRun: duplicate roots collapse first-seen and membership follows', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-100', 'BOS-100'],
    childrenByParent: { 'BOS-100': ['BOS-1'] },
  })
  assert.deepEqual(run.parentIds, ['BOS-100'])
  assert.deepEqual(run.parentsByChild, { 'BOS-1': ['BOS-100'] })
})

test('buildCombinedRun: a parent with no enumerated children is an empty membership, not an error', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-100', 'BOS-200'],
    childrenByParent: { 'BOS-100': ['BOS-1'] },
  })
  assert.deepEqual(run.childrenByParent, { 'BOS-100': ['BOS-1'], 'BOS-200': [] })
  assert.deepEqual(run.childIds, ['BOS-1'])
})

test('buildCombinedRun: membership for an unrequested parent is a wiring error', () => {
  assert.throws(
    () =>
      buildCombinedRun({
        parentIds: ['BOS-100'],
        childrenByParent: { 'BOS-100': ['BOS-1'], 'BOS-999': ['BOS-2'] },
      }),
    /BOS-999/,
  )
})

test('buildCombinedRun: rejects a missing/blank parent id or child id', () => {
  assert.throws(() => buildCombinedRun({ parentIds: [], childrenByParent: {} }), /parentIds/)
  assert.throws(() => buildCombinedRun({ parentIds: ['  '], childrenByParent: {} }), /parentIds/)
  assert.throws(
    () => buildCombinedRun({ parentIds: ['BOS-100'], childrenByParent: { 'BOS-100': [null] } }),
    /child/,
  )
})

// --- mergeBlockedExternalBlockers (merge-time external re-check) ------------------

test('mergeBlockedExternalBlockers: an open external blocker gates the merge', () => {
  const g = buildGraph([t('BOS-2', { blockedBy: ['BOS-999'] })]) // BOS-999 is external
  // BOS-999 is still In Progress at merge time → merge is blocked.
  const open = mergeBlockedExternalBlockers(g.nodes.get('BOS-2'), g, {
    blockerStateTypes: new Map([['BOS-999', 'started']]),
  })
  assert.deepEqual(open, ['BOS-999'])
})

test('mergeBlockedExternalBlockers: a now-resolved external blocker no longer gates', () => {
  const g = buildGraph([t('BOS-2', { blockedBy: ['BOS-999'] })])
  const open = mergeBlockedExternalBlockers(g.nodes.get('BOS-2'), g, {
    blockerStateTypes: new Map([['BOS-999', 'completed']]),
  })
  assert.deepEqual(open, [])
})

test('mergeBlockedExternalBlockers: --assume-cleared-and-merge overrides an open gate', () => {
  const g = buildGraph([t('BOS-2', { blockedBy: ['BOS-999'] })])
  const open = mergeBlockedExternalBlockers(g.nodes.get('BOS-2'), g, {
    clearedForMerge: new Set(['BOS-999']),
    blockerStateTypes: new Map([['BOS-999', 'started']]), // still open, but cleared for merge
  })
  assert.deepEqual(open, [])
})

test('mergeBlockedExternalBlockers: an unknown-state blocker is fail-closed (still open)', () => {
  const g = buildGraph([t('BOS-2', { blockedBy: ['BOS-999'] })])
  const open = mergeBlockedExternalBlockers(g.nodes.get('BOS-2'), g, {
    blockerStateTypes: new Map(), // no fetched state
  })
  assert.deepEqual(open, ['BOS-999'])
})

test('mergeBlockedExternalBlockers: in-epic blockers are never treated as external gates', () => {
  const g = buildGraph([t('BOS-1'), t('BOS-2', { blockedBy: ['BOS-1'] })]) // BOS-1 is in-epic
  const open = mergeBlockedExternalBlockers(g.nodes.get('BOS-2'), g, {
    blockerStateTypes: new Map([['BOS-1', 'started']]),
  })
  assert.deepEqual(open, [])
})

// --- classifyChildLiveness (BOS-997: child liveness routing) ---------------
//
// Synthetic driver payloads. The driver reads the tracked chat status and
// classifies the last message; this pure helper only routes plain facts.
// Unmoved head SHA, stale transcript/activity, and agent-stalled attention are
// corroborating reasons only. Missing evidence fails to unknown/investigate.

const childParked = {
  headShaMoved: false,
  activityStale: true,
  attentionReasons: ['ATTENTION_REASON_AGENT_STALLED'],
}

const childLivenessCases = [
  {
    name: 'WAITING parked child is alive even with unmoved head and stale activity',
    input: { ...childParked, chatStatus: 'WAITING' },
    verdict: 'alive',
    action: 'hold',
    reasons: ['head-sha-unmoved', 'activity-stale', 'attention-agent-stalled'],
  },
  {
    name: 'proto CHAT_STATUS_WAITING parked child is alive',
    input: { ...childParked, chatStatus: 'CHAT_STATUS_WAITING' },
    verdict: 'alive',
    action: 'hold',
  },
  {
    name: 'numeric CHAT_STATUS_WAITING parked child is alive',
    input: { ...childParked, chatStatus: 6 },
    verdict: 'alive',
    action: 'hold',
  },
  {
    name: 'WORKING parked child is alive even with unmoved head and stale activity',
    input: { ...childParked, chatStatus: 'WORKING' },
    verdict: 'alive',
    action: 'hold',
  },
  {
    name: 'unmoved head plus stale activity alone is unknown',
    input: { headShaMoved: false, activityStale: true },
    verdict: 'unknown',
    action: 'investigate',
  },
  {
    name: 'LIMITED chat status is a usage-limit resume lane',
    input: { chatStatus: 'LIMITED' },
    verdict: 'environmental-death',
    action: 'resume',
  },
  {
    name: 'proto CHAT_STATUS_LIMITED is a usage-limit resume lane',
    input: { chatStatus: 'CHAT_STATUS_LIMITED' },
    verdict: 'environmental-death',
    action: 'resume',
  },
  {
    name: 'numeric CHAT_STATUS_LIMITED is a usage-limit resume lane',
    input: { chatStatus: 5 },
    verdict: 'environmental-death',
    action: 'resume',
  },
  {
    name: 'usage-cap last message is a usage-limit resume lane',
    input: { lastMessageKind: 'usage-limit' },
    verdict: 'environmental-death',
    action: 'resume',
  },
  {
    name: 'transient API last message resumes instead of repairing',
    input: { lastMessageKind: 'transient-api-error' },
    verdict: 'environmental-death',
    action: 'resume',
  },
  {
    name: 'BLOCKED with agent conclusion repairs',
    input: { sessionState: 'BLOCKED', lastMessageKind: 'agent-conclusion' },
    verdict: 'agent-blocked',
    action: 'repair',
  },
  {
    name: 'proto SESSION_STATE_BLOCKED with agent conclusion repairs',
    input: { sessionState: 'SESSION_STATE_BLOCKED', lastMessageKind: 'agent-conclusion' },
    verdict: 'agent-blocked',
    action: 'repair',
  },
  {
    name: 'numeric SESSION_STATE_BLOCKED with agent conclusion repairs',
    input: { sessionState: 10, lastMessageKind: 'agent-conclusion' },
    verdict: 'agent-blocked',
    action: 'repair',
  },
  {
    name: 'BLOCKED without agent conclusion is unknown',
    input: { sessionState: 'BLOCKED' },
    verdict: 'unknown',
    action: 'investigate',
  },
  {
    name: 'agent-stalled attention alone is unknown and never repair',
    input: { attentionReasons: ['agent-stalled'] },
    verdict: 'unknown',
    action: 'investigate',
    reasons: ['attention-agent-stalled'],
  },
  {
    name: 'unreadable chat status is unknown',
    input: { chatStatusReadable: false },
    verdict: 'unknown',
    action: 'investigate',
    reasons: ['chat-status-unreadable'],
  },
  {
    name: 'UNSPECIFIED chat status is unknown',
    input: { chatStatus: 'UNSPECIFIED' },
    verdict: 'unknown',
    action: 'investigate',
  },
  {
    name: 'proto CHAT_STATUS_UNSPECIFIED is unknown',
    input: { chatStatus: 'CHAT_STATUS_UNSPECIFIED' },
    verdict: 'unknown',
    action: 'investigate',
  },
  {
    name: 'numeric CHAT_STATUS_UNSPECIFIED is unknown',
    input: { chatStatus: 0 },
    verdict: 'unknown',
    action: 'investigate',
  },
  {
    name: 'wall-clock expiry fail-isolates and never repairs',
    input: { wallClockExceeded: true, chatStatus: 'IDLE' },
    verdict: 'wall-clock-expired',
    action: 'fail-isolate',
  },
]

for (const { name, input, verdict, action, reasons = [] } of childLivenessCases) {
  test(`classifyChildLiveness: ${name}`, () => {
    const result = classifyChildLiveness(input)
    assert.equal(result.verdict, verdict)
    assert.equal(result.action, action)
    assert.ok(CHILD_LIVENESS_VERDICTS.has(result.verdict), `unknown verdict: ${result.verdict}`)
    assert.ok(CHILD_LIVENESS_ACTIONS.has(result.action), `unknown action: ${result.action}`)
    for (const reason of reasons) {
      assert.ok(result.reasons.includes(reason), `missing reason: ${reason}`)
    }
  })
}

test('classifyChildLiveness: unknown verdict never pairs with repair action', () => {
  for (const { name, input } of childLivenessCases) {
    const result = classifyChildLiveness(input)
    if (result.verdict === 'unknown') {
      assert.notEqual(result.action, 'repair', name)
    }
  }
  assert.notEqual(classifyChildLiveness().action, 'repair', 'missing evidence')
})

test('classifyChildLiveness: is pure and does not mutate the payload', () => {
  const payload = {
    chatStatus: 'WAITING',
    headShaMoved: false,
    activityStale: true,
    attentionReasons: ['agent-stalled'],
  }
  const snapshot = JSON.stringify(payload)
  assert.deepEqual(classifyChildLiveness(payload), classifyChildLiveness(payload))
  assert.equal(JSON.stringify(payload), snapshot, 'must not mutate its argument')
})

// --- Ready as a settled hand-off: liveness ------------------------------------
//
// A Ready session (the daemon's computed `✓ ready` display label) has its work
// on the head; it is never resumed or repaired, only held, and wall-clock expiry
// still wins.

const readyLivenessCases = [
  {
    name: 'Ready + WAITING holds with reason session-ready',
    input: { chatStatus: 'WAITING', displayLabel: '✓ ready' },
  },
  {
    name: 'Ready + usage-limit last message holds instead of resuming',
    input: { chatStatus: 'IDLE', lastMessageKind: 'usage-limit', displayLabel: 'ready' },
  },
  {
    name: 'Ready + transient API last message holds instead of resuming',
    input: { chatStatus: 'IDLE', lastMessageKind: 'transient-api-error', displayLabel: '✓ ready' },
  },
  {
    name: 'Ready + BLOCKED with agent conclusion holds instead of repairing',
    input: {
      chatStatus: 'STOPPED',
      sessionState: 'BLOCKED',
      lastMessageKind: 'agent-conclusion',
      displayLabel: '✓ ready',
    },
  },
]

// Ready + LIMITED/UNSPECIFIED can never settle (classifyChildSettled), so a hold
// would park the child until wall-clock expiry; it keeps its non-Ready lane.
test('classifyChildLiveness: Ready + LIMITED resumes, since it can never settle', () => {
  const result = classifyChildLiveness({ chatStatus: 'LIMITED', displayLabel: '✓ ready' })
  assert.equal(result.verdict, 'environmental-death')
  assert.equal(result.action, 'resume')
})

test('classifyChildLiveness: Ready + numeric UNSPECIFIED chat status investigates', () => {
  const result = classifyChildLiveness({ chatStatus: 0, displayLabel: '✓ ready' })
  assert.equal(result.verdict, 'unknown')
  assert.equal(result.action, 'investigate')
})

for (const { name, input } of readyLivenessCases) {
  test(`classifyChildLiveness: ${name}`, () => {
    const result = classifyChildLiveness(input)
    assert.equal(result.verdict, 'alive')
    assert.equal(result.action, 'hold')
    assert.ok(result.reasons.includes('session-ready'), 'missing reason: session-ready')
  })
}

test('classifyChildLiveness: wall-clock expiry still wins over a Ready session', () => {
  const result = classifyChildLiveness({
    chatStatus: 'WAITING',
    displayLabel: '✓ ready',
    wallClockExceeded: true,
  })
  assert.equal(result.verdict, 'wall-clock-expired')
  assert.equal(result.action, 'fail-isolate')
})

test('classifyChildLiveness: Ready with an unreadable chat status still investigates', () => {
  for (const input of [
    { chatStatusReadable: false, displayLabel: '✓ ready' },
    { chatStatusUnreadable: true, displayLabel: '✓ ready' },
    { displayLabel: '✓ ready' },
  ]) {
    const result = classifyChildLiveness(input)
    assert.equal(result.verdict, 'unknown', JSON.stringify(input))
    assert.equal(result.action, 'investigate', JSON.stringify(input))
  }
})

test('classifyChildLiveness: a non-Ready label leaves every existing case unchanged', () => {
  for (const { name, input, verdict, action } of childLivenessCases) {
    for (const displayLabel of [undefined, '✗ failing', 'conflict', 'verifying', 'needs human']) {
      const result = classifyChildLiveness({ ...input, displayLabel })
      assert.equal(result.verdict, verdict, `${name} / ${displayLabel}`)
      assert.equal(result.action, action, `${name} / ${displayLabel}`)
      assert.ok(!result.reasons.includes('session-ready'), `${name} / ${displayLabel}`)
    }
  }
})

// --- isReadyDisplayLabel / classifyChildSettled -------------------------------
//
// "Settled" is a two-poll verdict. IDLE/STOPPED settle on two agreeing polls as
// before; a Ready session also settles while its tracked chat is parked WAITING
// on its own pipeline watches. A spinner, a working chat, missing evidence, or a
// single poll never settles.

test('isReadyDisplayLabel: matches the word ready, not the glyph', () => {
  for (const label of ['✓ ready', 'ready', ' READY ', '\\u2713 ready', '✔ Ready']) {
    assert.equal(isReadyDisplayLabel(label), true, JSON.stringify(label))
  }
  for (const label of [
    'ready to merge',
    'not ready',
    '✓ passing',
    'waiting',
    '',
    null,
    undefined,
    42,
    '✗ failing',
    'conflict',
    'verifying',
    'needs human',
  ]) {
    assert.equal(isReadyDisplayLabel(label), false, JSON.stringify(label))
  }
})

const SETTLE_STATUS_SPELLINGS = {
  idle: ['IDLE', 'CHAT_STATUS_IDLE', 2, 'idle'],
  stopped: ['STOPPED', 'CHAT_STATUS_STOPPED', 3, 'stopped'],
  waiting: ['WAITING', 'CHAT_STATUS_WAITING', 6, 'waiting'],
  working: ['WORKING', 'CHAT_STATUS_WORKING', 1, 'working'],
  question: ['QUESTION', 'CHAT_STATUS_QUESTION', 4, 'question'],
  limited: ['LIMITED', 'CHAT_STATUS_LIMITED', 5, 'limited'],
  unspecified: ['UNSPECIFIED', 'CHAT_STATUS_UNSPECIFIED', 0, 'unspecified'],
}

// Expected settled reading on an agreeing second poll, per status and Ready.
const SETTLE_EXPECTED = {
  idle: { ready: 'settled-idle', plain: 'settled-idle' },
  stopped: { ready: 'settled-idle', plain: 'settled-idle' },
  waiting: { ready: 'settled-ready', plain: 'alive' },
  working: { ready: 'alive', plain: 'alive' },
  question: { ready: 'alive', plain: 'alive' },
  limited: { ready: 'limited', plain: 'limited' },
  unspecified: { ready: 'unknown', plain: 'unknown' },
}

for (const [canonical, spellings] of Object.entries(SETTLE_STATUS_SPELLINGS)) {
  for (const chatStatus of spellings) {
    for (const ready of [true, false]) {
      const displayLabel = ready ? '✓ ready' : '✓ passing'
      const expected = SETTLE_EXPECTED[canonical][ready ? 'ready' : 'plain']
      const settles = expected === 'settled-idle' || expected === 'settled-ready'
      test(`classifyChildSettled: ${JSON.stringify(chatStatus)} ready=${ready} → ${expected}`, () => {
        const first = classifyChildSettled({ chatStatus, displayLabel })
        assert.equal(first.settled, false, 'one poll is never enough')
        assert.equal(first.reading, settles ? 'pending' : expected)
        if (settles) assert.ok(first.reasons.includes('first-poll'))

        const second = classifyChildSettled({
          chatStatus,
          displayLabel,
          previous: first.observation,
        })
        assert.equal(second.reading, expected)
        assert.equal(second.settled, settles)
        if (ready) assert.ok(second.reasons.includes('session-ready'))

        const spun = classifyChildSettled({
          chatStatus,
          displayLabel,
          spinnerPresent: true,
          previous: first.observation,
        })
        assert.equal(spun.settled, false, 'a spinner blocks settling')
        assert.ok(spun.reasons.includes('spinner'))
        assert.deepEqual(spun.observation, { idleEligible: false, readyEligible: false })

        const disagreeing = classifyChildSettled({
          chatStatus,
          displayLabel,
          previous: { idleEligible: false, readyEligible: false },
        })
        assert.equal(disagreeing.settled, false, 'a disagreeing previous poll never settles')
        assert.equal(disagreeing.reading, settles ? 'pending' : expected)
      })
    }
  }
}

test('classifyChildSettled: Ready + WAITING is pending on the first poll and settled on the second', () => {
  const first = classifyChildSettled({ chatStatus: 'WAITING', displayLabel: '✓ ready' })
  assert.equal(first.reading, 'pending')
  assert.deepEqual(first.observation, { idleEligible: false, readyEligible: true })
  const second = classifyChildSettled({
    chatStatus: 'WAITING',
    displayLabel: '✓ ready',
    previous: first.observation,
  })
  assert.equal(second.settled, true)
  assert.equal(second.reading, 'settled-ready')
})

test('classifyChildSettled: a WAITING child that loses Ready between polls is not settled', () => {
  const first = classifyChildSettled({ chatStatus: 'WAITING', displayLabel: '✓ ready' })
  const second = classifyChildSettled({
    chatStatus: 'WAITING',
    displayLabel: '✗ failing',
    previous: first.observation,
  })
  assert.equal(second.settled, false)
  assert.equal(second.reading, 'alive')
})

test('classifyChildSettled: IDLE after a Ready+WAITING poll settles through the Ready path', () => {
  const first = classifyChildSettled({ chatStatus: 'WAITING', displayLabel: '✓ ready' })
  const second = classifyChildSettled({
    chatStatus: 'IDLE',
    displayLabel: '✓ ready',
    previous: first.observation,
  })
  assert.equal(second.settled, true)
  assert.equal(second.reading, 'settled-ready')
})

test('classifyChildSettled: failing, conflicting, verifying and needs-human children never settle while WAITING', () => {
  for (const displayLabel of ['✗ failing', 'conflict', 'verifying', 'needs human', null]) {
    const first = classifyChildSettled({ chatStatus: 'WAITING', displayLabel })
    const second = classifyChildSettled({
      chatStatus: 'WAITING',
      displayLabel,
      previous: first.observation,
    })
    assert.equal(second.settled, false, String(displayLabel))
    assert.equal(second.reading, 'alive', String(displayLabel))
  }
})

test('classifyChildSettled: an unreadable or missing chat status never settles, even when Ready', () => {
  const previous = { idleEligible: true, readyEligible: true }
  for (const input of [
    { chatStatus: 'IDLE', chatStatusReadable: false, displayLabel: '✓ ready', previous },
    { chatStatus: 'WAITING', chatStatusReadable: false, displayLabel: '✓ ready', previous },
    { displayLabel: '✓ ready', previous },
    { chatStatus: 'mystery', displayLabel: '✓ ready', previous },
  ]) {
    const result = classifyChildSettled(input)
    assert.equal(result.settled, false, JSON.stringify(input))
    assert.equal(result.reading, 'unknown', JSON.stringify(input))
  }
  assert.equal(classifyChildSettled().settled, false, 'missing evidence')
})

test('classifyChildSettled: a malformed previous observation is treated as absent', () => {
  for (const previous of [null, 'yes', 7, [], { idleEligible: 'true' }]) {
    const result = classifyChildSettled({ chatStatus: 'IDLE', previous })
    assert.equal(result.settled, false, JSON.stringify(previous))
    assert.equal(result.reading, 'pending', JSON.stringify(previous))
  }
})

test('classifyChildSettled: is pure, JSON-shaped, and does not mutate its input', () => {
  const payload = {
    chatStatus: 'WAITING',
    displayLabel: '✓ ready',
    previous: { idleEligible: false, readyEligible: true },
  }
  const snapshot = JSON.stringify(payload)
  const result = classifyChildSettled(payload)
  assert.deepEqual(result, classifyChildSettled(payload))
  assert.equal(JSON.stringify(payload), snapshot)
  assert.deepEqual(JSON.parse(JSON.stringify(result)), result)
})

// --- classifyRepairLease (BOS-520: frozen-repair-lease escape) -------------
//
// Synthetic `get_session` payloads. The driver reads `repair_active`,
// `repair_stalled_at`, `last_repair_head_sha` off the session and pairs them
// with its own previous-poll snapshot + the tracked repair chat's activity
// timestamp. `'stalled'` is what makes Phase 3c terminate, so every branch is
// pinned — especially the fail-toward-'active' cases, where a false 'stalled'
// would burn a repair round or fail-isolate a healthy ticket.

const NOW = 1_770_000_000_000
// A live lease making progress: head advanced since the last poll, chat is chatty.
const lease = (over = {}) => ({
  repairActive: true,
  lastRepairHeadSha: 'bbbb222',
  prevLastRepairHeadSha: 'aaaa111',
  repairChatLastOutputAtMs: NOW - 30_000,
  nowMs: NOW,
  ...over,
})

test('classifyRepairLease: no lease held and no daemon stall field → none', () => {
  assert.equal(classifyRepairLease(lease({ repairActive: false })), 'none')
  assert.equal(classifyRepairLease({}), 'none')
  assert.equal(classifyRepairLease(), 'none')
})

test('classifyRepairLease: active and progressing → active', () => {
  assert.equal(classifyRepairLease(lease()), 'active')
})

test('classifyRepairLease: head advanced but chat silent → active (still working)', () => {
  // Only one leg of the driver evidence: the repairer committed, so the lease
  // is alive even though the chat has not spoken for a while.
  assert.equal(
    classifyRepairLease(lease({ repairChatLastOutputAtMs: NOW - 60 * 60_000 })),
    'active',
  )
})

test('classifyRepairLease: chatting but head frozen → active (thinking, not dead)', () => {
  // The other single leg: no commit yet, but the chat is producing output.
  assert.equal(classifyRepairLease(lease({ prevLastRepairHeadSha: 'bbbb222' })), 'active')
})

test('classifyRepairLease: repair_stalled_at set → stalled (the daemon decided)', () => {
  // Takes precedence over every other signal, including a chatty, advancing lease.
  assert.equal(classifyRepairLease(lease({ repairStalledAt: '2026-07-25T12:00:00Z' })), 'stalled')
  // …and even once the daemon has already dropped repair_active.
  assert.equal(
    classifyRepairLease(lease({ repairActive: false, repairStalledAt: '2026-07-25T12:00:00Z' })),
    'stalled',
  )
})

test('classifyRepairLease: frozen head + stale chat → stalled from driver evidence alone', () => {
  // The MAD-652 shape on a daemon with no repair_stalled_at field at all.
  assert.equal(
    classifyRepairLease(
      lease({
        prevLastRepairHeadSha: 'bbbb222',
        repairChatLastOutputAtMs: NOW - 21 * 60_000,
      }),
    ),
    'stalled',
  )
})

test('classifyRepairLease: stall window boundary is inclusive', () => {
  const frozen = { prevLastRepairHeadSha: 'bbbb222' }
  // Exactly at the window → stalled.
  assert.equal(
    classifyRepairLease(
      lease({ ...frozen, repairChatLastOutputAtMs: NOW - REPAIR_STALL_WINDOW_MS }),
    ),
    'stalled',
  )
  // One millisecond short → still active.
  assert.equal(
    classifyRepairLease(
      lease({ ...frozen, repairChatLastOutputAtMs: NOW - REPAIR_STALL_WINDOW_MS + 1 }),
    ),
    'active',
  )
  // An explicit window overrides the default in both directions.
  assert.equal(
    classifyRepairLease(
      lease({ ...frozen, repairChatLastOutputAtMs: NOW - 60_000, stallWindowMs: 30_000 }),
    ),
    'stalled',
  )
})

test('classifyRepairLease: missing evidence fails toward active, never stalled', () => {
  const frozenAndSilent = {
    prevLastRepairHeadSha: 'bbbb222',
    repairChatLastOutputAtMs: NOW - 21 * 60_000,
  }
  for (const missing of [
    { lastRepairHeadSha: undefined, prevLastRepairHeadSha: undefined },
    { lastRepairHeadSha: '', prevLastRepairHeadSha: '' }, // no SHA reported yet
    { repairChatLastOutputAtMs: undefined }, // chat never tracked / no timestamp
    { repairChatLastOutputAtMs: null },
    { nowMs: undefined }, // caller forgot the clock
  ]) {
    assert.equal(
      classifyRepairLease(lease({ ...frozenAndSilent, ...missing })),
      'active',
      `absent evidence must not read as a dead lease: ${JSON.stringify(missing)}`,
    )
  }
})

test('classifyRepairLease: is pure — the same payload classifies identically twice', () => {
  const payload = lease({
    prevLastRepairHeadSha: 'bbbb222',
    repairChatLastOutputAtMs: NOW - 21 * 60_000,
  })
  const snapshot = JSON.stringify(payload)
  assert.equal(classifyRepairLease(payload), classifyRepairLease(payload))
  assert.equal(JSON.stringify(payload), snapshot, 'must not mutate its argument')
})

// --- resolveStateRole / resolvePlannedState (BOS-524) ----------------------
// A repo can be fully functional through a vendored tracker adapter that already
// knows its own state names and carries no trackerConfig.<tracker>.states block;
// resolving from configuration alone self-BLOCKs such a repo for a value the adapter
// was holding. Pin the adapter-first order, the config fallback, and the fail-closed
// null that makes the caller BLOCK naming both probed sources.

test('resolveStateRole: the adapter alone resolves the role (no trackerConfig states needed)', () => {
  assert.equal(
    resolveStateRole({ role: 'planned', adapterStates: { planned: 'Scheduled' } }),
    'Scheduled',
  )
  // Explicitly absent config, not merely omitted — the no-trackerConfig repo.
  assert.equal(
    resolveStateRole({
      role: 'inReview',
      adapterStates: { inReview: 'Under Review' },
      trackerConfigStates: null,
    }),
    'Under Review',
  )
})

test('resolveStateRole: falls back to trackerConfig when the adapter has no states', () => {
  for (const adapterStates of [undefined, null, {}]) {
    assert.equal(
      resolveStateRole({
        role: 'planned',
        adapterStates,
        trackerConfigStates: { planned: 'Ready' },
      }),
      'Ready',
      `config must answer when adapterStates = ${JSON.stringify(adapterStates)}`,
    )
  }
})

test('resolveStateRole: the adapter WINS when both sources carry the role', () => {
  assert.equal(
    resolveStateRole({
      role: 'inProgress',
      adapterStates: { inProgress: 'From Adapter' },
      trackerConfigStates: { inProgress: 'From Config' },
    }),
    'From Adapter',
  )
})

test('resolveStateRole: neither source ⇒ the stock state name, or null for a role with no default', () => {
  assert.equal(resolveStateRole({ role: 'planned' }), 'Todo')
  assert.equal(
    resolveStateRole({ role: 'planned', adapterStates: {}, trackerConfigStates: {} }),
    'Todo',
  )
  // A role the adapter answers null for falls through to the stock name too.
  assert.equal(
    resolveStateRole({
      role: 'planned',
      adapterStates: { planned: null },
      trackerConfigStates: {},
    }),
    'Todo',
  )
  assert.equal(resolveStateRole({ role: 'nonsense' }), null, 'a role with no default is null')
  assert.equal(resolveStateRole(), null, 'a bare call must not throw')
})

test('resolveStateRole: a blank adapter value falls THROUGH to config, never wins', () => {
  for (const blank of ['', '   ', '\n', '\t ']) {
    assert.equal(
      resolveStateRole({
        role: 'planned',
        adapterStates: { planned: blank },
        trackerConfigStates: { planned: 'Ready' },
      }),
      'Ready',
      `adapter value ${JSON.stringify(blank)} must fall through`,
    )
    assert.equal(
      resolveStateRole({ role: 'planned', adapterStates: { planned: blank } }),
      'Todo',
      `adapter value ${JSON.stringify(blank)} must fall through to the stock name, not itself`,
    )
  }
})

test('resolveStateRole: malformed sources fall back instead of throwing', () => {
  for (const bad of ['nope', 42, [], true, () => {}]) {
    assert.equal(
      resolveStateRole({ role: 'planned', adapterStates: bad, trackerConfigStates: bad }),
      'Todo',
      `malformed source ${JSON.stringify(bad)} must fall back to the stock name`,
    )
    assert.equal(
      resolveStateRole({
        role: 'planned',
        adapterStates: bad,
        trackerConfigStates: { planned: 'Ready' },
      }),
      'Ready',
    )
  }
  // A non-string state value is not a name.
  assert.equal(resolveStateRole({ role: 'planned', adapterStates: { planned: 7 } }), 'Todo')
})

test('resolvePlannedState delegates to resolveStateRole for the planned role', () => {
  const adapterStates = { planned: 'Scheduled', inReview: 'Under Review' }
  const trackerConfigStates = { planned: 'Ready', inReview: 'Reviewing' }
  assert.equal(resolvePlannedState({ adapterStates }), 'Scheduled')
  assert.equal(resolvePlannedState({ trackerConfigStates }), 'Ready')
  assert.equal(resolvePlannedState({ adapterStates, trackerConfigStates }), 'Scheduled')
  assert.equal(resolvePlannedState({}), 'Todo')
  assert.equal(resolvePlannedState(), 'Todo')
  // It must read the `planned` role specifically, not the first/any entry.
  assert.equal(resolvePlannedState({ adapterStates: { inReview: 'Under Review' } }), 'Todo')
  assert.equal(
    resolvePlannedState({
      adapterStates,
      trackerConfigStates,
    }),
    resolveStateRole({ role: 'planned', adapterStates, trackerConfigStates }),
  )
})

test('a resolved planned state feeds classifyTickets, whose empty-state throw stays the backstop', () => {
  // The helper is the resolution; classifyTickets keeps its own throw as the library
  // backstop, so a caller that skips the BLOCK still cannot schedule unplanned work.
  const planned = resolvePlannedState({ adapterStates: { planned: 'Todo' } })
  assert.equal(classifyTickets([t('BOS-1')], planned).eligible.length, 1)
  assert.throws(() => classifyTickets([t('BOS-1')], ''), /plannedState .* is required/)
})

// --- combined-run keying agreement ----------------------------------------

test('buildCombinedRun: a raw payload carrying BOTH id and identifier keys by identifier', () => {
  // A raw tracker payload carries both: `id` a UUID, `identifier` the human ref.
  // The driver feeds those raw per-root lists to buildCombinedRun BEFORE
  // normalizeTicket runs, so childIdOf must resolve to the same field
  // normalizeTicket does — otherwise the child universe is UUID-keyed while
  // every normalized row and graph node is identifier-keyed.
  const raw = {
    id: '6f0f2b4a-0000-4000-8000-000000000001',
    identifier: 'BOS-11',
    title: 'raw payload',
  }
  const run = buildCombinedRun({ parentIds: ['BOS-1'], childrenByParent: { 'BOS-1': [raw] } })
  assert.deepEqual(run.childIds, ['BOS-11'])
  assert.deepEqual(run.childrenByParent['BOS-1'], ['BOS-11'])
  assert.deepEqual(run.parentsByChild, { 'BOS-11': ['BOS-1'] })
  // The exact agreement that matters: the two resolvers pick the same key.
  assert.equal(run.childIds[0], normalizeTicket(raw).id)
})

test('buildCombinedRun: both-fields payloads dedupe against their normalized twins', () => {
  // Same child reported raw under one root and normalized under another. If the
  // resolvers disagreed this would yield two entries in the child universe and
  // the child would be hydrated, launched and merged twice.
  const raw = { id: '6f0f2b4a-0000-4000-8000-000000000002', identifier: 'BOS-12' }
  const run = buildCombinedRun({
    parentIds: ['BOS-1', 'BOS-2'],
    childrenByParent: { 'BOS-1': [raw], 'BOS-2': [t('BOS-12')] },
  })
  assert.deepEqual(run.childIds, ['BOS-12'])
  assert.deepEqual(run.parentsByChild, { 'BOS-12': ['BOS-1', 'BOS-2'] })
})

test('buildCombinedRun: an entry with only id (already-normalized) still resolves', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-1'],
    childrenByParent: { 'BOS-1': [{ id: 'BOS-13' }, { identifier: 'BOS-14' }] },
  })
  assert.deepEqual(run.childIds, ['BOS-13', 'BOS-14'])
})

// --- AC4/AC5 multi-root fixtures ------------------------------------------

test('AC4: a cross-epic blocker is EXTERNAL under one root and IN-SET once both are selected', () => {
  // BOS-21 (under root BOS-1) is blocked by BOS-31 (under root BOS-2).
  const a1 = t('BOS-21', { blockedBy: ['BOS-31'] })
  const b1 = t('BOS-31')

  // Single-root run: only root BOS-1 selected, so BOS-31 is not in the node set.
  const soloRun = buildCombinedRun({
    parentIds: ['BOS-1'],
    childrenByParent: { 'BOS-1': ['BOS-21'] },
  })
  const soloGraph = buildGraph(soloRun.childIds.map((id) => ({ ...a1, id })))
  assert.deepEqual(soloGraph.externalBlockers.get('BOS-21'), ['BOS-31'])
  assert.deepEqual(soloGraph.inEpicBlockers.get('BOS-21'), [])
  // ... and it parks the work: uncleared external blocker → not ready.
  assert.deepEqual(
    readyTickets(soloGraph, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).map((node) => node.id),
    [],
  )

  // Combined run: both roots selected, so the same relation is an in-set edge.
  const combined = buildCombinedRun({
    parentIds: ['BOS-1', 'BOS-2'],
    childrenByParent: { 'BOS-1': ['BOS-21'], 'BOS-2': ['BOS-31'] },
  })
  assert.deepEqual(combined.childIds, ['BOS-21', 'BOS-31'])
  const byId = new Map([
    ['BOS-21', a1],
    ['BOS-31', b1],
  ])
  const graph = buildGraph(combined.childIds.map((id) => byId.get(id)))
  assert.deepEqual(graph.inEpicBlockers.get('BOS-21'), ['BOS-31'])
  assert.deepEqual(graph.externalBlockers.get('BOS-21'), [])

  // The constraint is now scheduled, not parked: BOS-31 launches first with no
  // external clearance at all, and BOS-21 becomes ready only once it merges.
  const empty = {
    merged: new Set(),
    failed: new Set(),
    inFlight: new Set(),
    externallyCleared: new Set(),
  }
  assert.deepEqual(
    readyTickets(graph, empty).map((node) => node.id),
    ['BOS-31'],
  )
  assert.deepEqual(
    readyTickets(graph, { ...empty, merged: new Set(['BOS-31']) }).map((node) => node.id),
    ['BOS-21'],
  )
})

test('AC4: the cross-epic edge is re-evaluated at MERGE time, not only at launch', () => {
  // Launch-time clearance must not leak into the merge gate: an external blocker
  // cleared for launch is still open for merge unless cleared FOR MERGE.
  const solo = buildGraph([t('BOS-21', { blockedBy: ['BOS-31'] })])
  assert.deepEqual(
    mergeBlockedExternalBlockers(solo.nodes.get('BOS-21'), solo, { clearedBlockers: new Set() }),
    ['BOS-31'],
  )
  assert.deepEqual(
    mergeBlockedExternalBlockers(solo.nodes.get('BOS-21'), solo, {
      clearedForMerge: new Set(['BOS-31']),
      clearedBlockers: new Set(),
    }),
    [],
  )
  // Once both roots are selected the same relation is in-set, so it is no
  // longer an external merge gate at all — nextToMerge serializes it instead.
  const combined = buildGraph([t('BOS-21', { blockedBy: ['BOS-31'] }), t('BOS-31')])
  assert.deepEqual(
    mergeBlockedExternalBlockers(combined.nodes.get('BOS-21'), combined, {
      clearedBlockers: new Set(),
    }),
    [],
  )
})

test('AC5: a needs-human child under TWO roots is excluded once, reported for each owner', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-1', 'BOS-2'],
    childrenByParent: { 'BOS-1': ['BOS-41', 'BOS-42'], 'BOS-2': ['BOS-42'] },
  })
  // Deduplicated child universe: BOS-42 is classified ONCE, not once per root.
  assert.deepEqual(run.childIds, ['BOS-41', 'BOS-42'])
  const tickets = [t('BOS-41'), t('BOS-42', { labels: ['agent-build', 'needs-human'] })]
  const { eligible, skipped } = classifyTickets(tickets, 'Todo')
  assert.deepEqual(
    eligible.map((ticket) => ticket.id),
    ['BOS-41'],
  )
  assert.equal(skipped.length, 1)
  assert.equal(skipped[0].ticket.id, 'BOS-42')
  assert.match(skipped[0].reason, /needs-human/)

  // The one exclusion is reported to EVERY owning root. Asserted over the REAL
  // reporting path: projectProgressByParent is what actually writes a row onto each
  // owner's comment. A `.map` over run.parentsByChild re-derives the fan-out inside
  // the test, so it stays green even if the projection drops the excluded child from
  // every comment — which is precisely the half this AC owns.
  assert.deepEqual(run.parentsByChild['BOS-42'], ['BOS-1', 'BOS-2'])
  const projections = projectProgressByParent({
    state: {
      epicId: 'combined',
      marker: 'boss-epic:progress:combined',
      updatedAt: '2026-01-01T00:00:00Z',
      tickets: [
        { id: 'BOS-41', title: 'BOS-41', status: 'pending' },
        { id: 'BOS-42', title: 'BOS-42', status: 'skipped', note: skipped[0].reason },
      ],
    },
    parentIds: run.parentIds,
    childrenByParent: run.childrenByParent,
  })
  assert.deepEqual(
    projections.map((projection) => projection.parentId),
    ['BOS-1', 'BOS-2'],
  )
  for (const projection of projections) {
    const row = projection.state.tickets.find((entry) => entry.id === 'BOS-42')
    assert.ok(row, `BOS-42 is absent from the ${projection.parentId} projection`)
    assert.equal(row.status, 'skipped')
    assert.match(row.note, /needs-human/)
  }

  // And it never receives an implementation session, on any root: it is absent
  // from the scheduled graph because only eligible tickets are graphed.
  const graph = buildGraph(eligible)
  assert.equal(graph.nodes.has('BOS-42'), false)
  assert.deepEqual(
    readyTickets(graph, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).map((node) => node.id),
    ['BOS-41'],
  )
})

// --- AC3 dedup: launch/reconcile/merge once over the combined child set ----

test('AC3: a child under two roots is scheduled, launched and merged exactly once', () => {
  const run = buildCombinedRun({
    parentIds: ['BOS-1', 'BOS-2'],
    childrenByParent: { 'BOS-1': ['BOS-51', 'BOS-52'], 'BOS-2': ['BOS-52', 'BOS-53'] },
  })
  assert.deepEqual(run.childIds, ['BOS-51', 'BOS-52', 'BOS-53'])

  const graph = buildGraph(run.childIds.map((id) => t(id)))
  const launched = readyTickets(graph, {
    merged: new Set(),
    failed: new Set(),
    inFlight: new Set(),
    externallyCleared: new Set(),
  }).map((node) => node.id)
  // One launch slot per unique child — the shared BOS-52 appears once.
  assert.deepEqual(launched, ['BOS-51', 'BOS-52', 'BOS-53'])
  assert.equal(new Set(launched).size, launched.length)

  // Reconciliation is child-keyed, so an in-flight shared child is not
  // re-launched on behalf of its second root.
  assert.deepEqual(
    readyTickets(graph, {
      merged: new Set(),
      failed: new Set(),
      inFlight: new Set(['BOS-52']),
      externallyCleared: new Set(),
    }).map((node) => node.id),
    ['BOS-51', 'BOS-53'],
  )
  // Already merged for one root is already merged for both.
  assert.deepEqual(
    readyTickets(graph, {
      merged: new Set(['BOS-52']),
      failed: new Set(),
      inFlight: new Set(),
      externallyCleared: new Set(),
    }).map((node) => node.id),
    ['BOS-51', 'BOS-53'],
  )

  // ... and it still appears in BOTH roots' progress projections.
  assert.deepEqual(run.parentsByChild['BOS-52'], ['BOS-1', 'BOS-2'])
})

test('AC3/AC7: merges serialize to ONE child at a time across the combined set', () => {
  // Greens drawn from two different roots: nextToMerge names exactly one, and
  // the shared child cannot be named twice because the universe is unique.
  const run = buildCombinedRun({
    parentIds: ['BOS-1', 'BOS-2'],
    childrenByParent: { 'BOS-1': ['BOS-61', 'BOS-62'], 'BOS-2': ['BOS-62', 'BOS-63'] },
  })
  const graph = buildGraph([
    t('BOS-61', { priority: 3 }),
    t('BOS-62', { priority: 1 }),
    t('BOS-63', { priority: 2 }),
  ])
  const greens = run.childIds.map((id) => ({ id }))

  const first = nextToMerge(greens, graph, new Set())
  assert.equal(first, 'BOS-62') // highest tracker priority wins the single slot
  const merged = new Set([first])
  const second = nextToMerge(
    greens.filter((green) => !merged.has(green.id)),
    graph,
    merged,
  )
  assert.equal(second, 'BOS-63')
  merged.add(second)
  const third = nextToMerge(
    greens.filter((green) => !merged.has(green.id)),
    graph,
    merged,
  )
  assert.equal(third, 'BOS-61')
  merged.add(third)
  // Drained: no fourth merge, so the shared child merged once, not once per root.
  assert.equal(
    nextToMerge(
      greens.filter((green) => !merged.has(green.id)),
      graph,
      merged,
    ),
    null,
  )
  assert.deepEqual([...merged].sort(), ['BOS-61', 'BOS-62', 'BOS-63'])
})

test('AC7 restart: adopting in-flight work re-derives the same unique child set', () => {
  // A restart rebuilds the combined run from the same requested roots. The model
  // is plain data, so the adopted set is byte-identical through JSON — no
  // duplicate child can appear on the second derivation.
  const args = {
    parentIds: ['BOS-1', 'BOS-2'],
    childrenByParent: { 'BOS-1': ['BOS-71', 'BOS-72'], 'BOS-2': ['BOS-72'] },
  }
  const before = buildCombinedRun(args)
  const after = buildCombinedRun(JSON.parse(JSON.stringify(args)))
  assert.deepEqual(after, before)
  assert.deepEqual(JSON.parse(JSON.stringify(before)), before)

  // Work already in flight before the restart is adopted, not relaunched.
  const graph = buildGraph(after.childIds.map((id) => t(id)))
  assert.deepEqual(
    readyTickets(graph, {
      merged: new Set(['BOS-71']),
      failed: new Set(),
      inFlight: new Set(['BOS-72']),
      externallyCleared: new Set(),
    }).map((node) => node.id),
    [],
  )
})

// --- selection (BOS-1378) --------------------------------------------------------------------

const planned = (id, extra = {}) => ({
  id,
  stateName: 'Todo',
  stateType: 'unstarted',
  labels: ['agent-build'],
  planAttachment: { id: `att-${id}`, title: `Implementation plan (${id})` },
  blockedBy: [],
  assigneeId: null,
  creatorId: 'usr_human',
  projectId: null,
  ...extra,
})

const resolvedSelection = (slots) => ({
  labels: { include: [], exclude: [] },
  assignees: { include: [], exclude: [] },
  creators: { include: [], exclude: [] },
  projects: { include: [], exclude: [] },
  ...slots,
})

test('classifyTickets with a resolved selection skips non-matching tickets with an excluded-by-selection reason', () => {
  const tickets = [
    planned('APP-1'),
    planned('APP-2', { labels: ['agent-build', 'infra'] }),
    planned('APP-3', { creatorId: 'usr_bot' }),
    planned('APP-4', { stateType: 'completed', stateName: 'Done', creatorId: 'usr_bot' }),
  ]
  const selection = resolvedSelection({
    labels: { include: [], exclude: ['infra'] },
    creators: { include: [], exclude: ['usr_bot'] },
  })
  const { eligible, done, skipped } = classifyTickets(tickets, 'Todo', { selection })
  assert.deepEqual(
    eligible.map((t) => t.id),
    ['APP-1'],
  )
  // A merged sibling still clears its dependents, even when the selection would exclude it.
  assert.deepEqual(
    done.map((t) => t.id),
    ['APP-4'],
  )
  assert.deepEqual(
    skipped.map((s) => s.reason),
    [
      'APP-2: excluded by selection: labels.exclude: carries "infra"',
      'APP-3: excluded by selection: creators.exclude: creator usr_bot is excluded',
    ],
  )
  // Without a selection the classifier is unchanged.
  assert.equal(classifyTickets(tickets, 'Todo').eligible.length, 3)
})

test('classifyTickets never admits a ticket whose fetched payload lacks a field the selection needs', () => {
  const ticket = planned('APP-5')
  delete ticket.projectId
  const { eligible, skipped } = classifyTickets([ticket], 'Todo', {
    selection: resolvedSelection({ projects: { include: [], exclude: ['prj_1'] } }),
  })
  assert.equal(eligible.length, 0)
  assert.equal(
    skipped[0].reason,
    'APP-5: excluded by selection: projects: field absent on the fetched issue',
  )
})

test('parseEpicArgs accepts the selection flags as filters, never as ticket refs', () => {
  const parsed = parseEpicArgs([
    'APP-1',
    '--exclude-label',
    'infra',
    '--creator=me',
    '--parallel',
    '2',
  ])
  assert.equal(parsed.mode, 'parent')
  assert.equal(parsed.parentId, 'APP-1')
  assert.equal(parsed.parallel, 2)
  assert.deepEqual(parsed.selectionFlags, {
    labels: { exclude: ['infra'] },
    creators: { include: ['me'] },
  })
  assert.equal(
    'selectionFlags' in parseEpicArgs(['APP-1']),
    false,
    'absent when none given, like team',
  )
  assert.throws(
    () => parseEpicArgs(['APP-1', '--exclude-label']),
    /--exclude-label requires a non-empty value/,
  )
  assert.throws(() => parseEpicArgs(['APP-1', '--bogus']), /unknown flag --bogus/)
})

test('normalizeTicket carries assignee, creator and project ids from every issue shape', () => {
  const graphql = normalizeTicket({
    identifier: 'APP-1',
    assignee: { id: 'usr_a' },
    creator: { id: 'usr_c' },
    project: null,
  })
  assert.deepEqual(
    [graphql.assigneeId, graphql.creatorId, graphql.projectId],
    ['usr_a', 'usr_c', null],
  )
  const mcp = normalizeTicket({
    id: 'APP-2',
    assignee: 'Display Name',
    assigneeId: 'usr_a',
    createdById: 'usr_c',
    projectId: 'prj_1',
  })
  assert.deepEqual([mcp.assigneeId, mcp.creatorId, mcp.projectId], ['usr_a', 'usr_c', 'prj_1'])
  const flat = normalizeTicket({
    id: 'APP-3',
    assigneeId: null,
    creatorId: 'usr_c',
    projectId: 'prj_2',
  })
  assert.deepEqual([flat.assigneeId, flat.creatorId, flat.projectId], [null, 'usr_c', 'prj_2'])
  // A payload that never fetched the relation keeps it ABSENT, not null ("unassigned").
  const bare = normalizeTicket({ id: 'APP-4', assignee: 'Display Name' })
  assert.deepEqual(
    [bare.assigneeId, bare.creatorId, bare.projectId],
    [undefined, undefined, undefined],
  )
})

test('parseEpicArgs carries one base branch through every input mode', () => {
  for (const refs of [['APP-1'], ['APP-1', 'APP-2'], ['--epic', 'APP-1', '--epic', 'APP-2']]) {
    assert.equal(parseEpicArgs([...refs, '--base-branch', 'integration']).baseBranch, 'integration')
    assert.equal(Object.hasOwn(parseEpicArgs(refs), 'baseBranch'), false)
  }
})

test('parseEpicArgs rejects missing, malformed and repeated base branch values', () => {
  for (const args of [
    [],
    ['--agent'],
    [''],
    [' '],
    ['feature branch'],
    ['integration', '--base-branch', 'other'],
  ]) {
    assert.throws(() => parseEpicArgs(['APP-1', '--base-branch', ...args]), /--base-branch/)
  }
})
