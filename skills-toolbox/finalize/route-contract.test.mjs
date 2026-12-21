import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  OPTIONAL_ROUTE_TOKENS,
  TERMINAL_ROUTES,
  assertRouteSatisfied,
  stampObligation,
} from './route-contract.mjs'

const helper = fileURLToPath(new URL('./route-contract.mjs', import.meta.url))

function fixture() {
  const dir = tempDir('route-contract-')
  return { dir, receipt: path.join(dir, 'receipt.json'), runId: 'run-1' }
}

function cli(args) {
  return spawnSync(process.execPath, [helper, ...args], { encoding: 'utf8' })
}

test('terminal routes cover exactly the four published outcomes', () => {
  assert.deepEqual(Object.keys(TERMINAL_ROUTES), [
    'REVIEW_READY',
    'PARTIAL',
    'BLOCKED',
    'NO_CHANGE',
  ])
  assert.deepEqual(OPTIONAL_ROUTE_TOKENS, [
    'blocked-pr-left-draft',
    'entry-state-restored',
    'already-satisfied-closed',
    'no-change-breadcrumb-written',
    'no-change-parked',
    'pr-merged-by-completion',
    'blocked-run-finished',
  ])
  for (const [outcome, tokens] of Object.entries(TERMINAL_ROUTES)) {
    assert.ok(tokens.length > 0, `${outcome} must owe at least one token`)
  }
})

test('REVIEW_READY owes exactly its ten tokens and no GitHub review-label stamp', () => {
  // BOS-1379 dropped the review-request GitHub label from boss-build; pinning the whole list keeps
  // a label obligation from creeping back into the receipt.
  assert.deepEqual(TERMINAL_ROUTES.REVIEW_READY, [
    'verify-only-evidence-validated',
    'premise-discharged',
    'required-deferred-asserted',
    'review-gate-passed',
    'pr-ready',
    'claim-deleted',
    'notes-before-lock-release',
    'stop-hooks-removed',
    'completion-phase-done',
    'lock-released',
  ])
})

test('REVIEW_READY reports absent stamps, never downgrades to BLOCKED, and passes when fully stamped', () => {
  const { receipt, runId } = fixture()
  let result = cli(['assert', '--outcome', 'REVIEW_READY', '--receipt', receipt, '--run-id', runId])
  assert.equal(result.status, 1)
  assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')

  for (const token of TERMINAL_ROUTES.BLOCKED) {
    execFileSync(process.execPath, [
      helper,
      'stamp',
      '--receipt',
      receipt,
      '--token',
      token,
      '--run-id',
      runId,
    ])
  }
  // Only the cleanup stamps: the receipt is incomplete, which is bookkeeping. It must not rewrite a
  // finished REVIEW_READY run into BLOCKED.
  result = cli(['assert', '--outcome', 'REVIEW_READY', '--receipt', receipt, '--run-id', runId])
  assert.equal(result.status, 1)
  assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')

  fs.rmSync(receipt)

  for (const token of TERMINAL_ROUTES.REVIEW_READY) {
    execFileSync(process.execPath, [
      helper,
      'stamp',
      '--receipt',
      receipt,
      '--token',
      token,
      '--run-id',
      runId,
    ])
  }
  result = cli(['assert', '--outcome', 'REVIEW_READY', '--receipt', receipt, '--run-id', runId])
  assert.equal(result.status, 0)
  assert.equal(result.stdout.trim(), 'REVIEW_READY')
})

test('all outcomes fail closed on absent, empty, malformed and partial evidence', () => {
  for (const outcome of Object.keys(TERMINAL_ROUTES)) {
    const { receipt, runId } = fixture()
    let result = cli(['assert', '--outcome', outcome, '--receipt', receipt, '--run-id', runId])
    assert.equal(result.status, 1)
    assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')
    fs.writeFileSync(receipt, '')
    result = cli(['assert', '--outcome', outcome, '--receipt', receipt, '--run-id', runId])
    assert.equal(result.status, 1)
    assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')
    fs.writeFileSync(receipt, '{')
    result = cli(['assert', '--outcome', outcome, '--receipt', receipt, '--run-id', runId])
    assert.equal(result.status, 1)
    assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')
    fs.rmSync(receipt)
    stampObligation(receipt, TERMINAL_ROUTES[outcome][0], {
      runId,
      now: '2026-08-25T00:00:00.000Z',
    })
    if (TERMINAL_ROUTES[outcome].length > 1) {
      result = cli(['assert', '--outcome', outcome, '--receipt', receipt, '--run-id', runId])
      assert.equal(result.status, 1)
      assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')
    }
  }
})

test('generic BLOCKED and NO_CHANGE accept only universal cleanup obligations', () => {
  for (const outcome of ['BLOCKED', 'NO_CHANGE']) {
    const { receipt, runId } = fixture()
    for (const token of TERMINAL_ROUTES[outcome]) {
      stampObligation(receipt, token, { runId, now: '2026-08-25T00:00:00.000Z' })
    }
    const result = cli(['assert', '--outcome', outcome, '--receipt', receipt, '--run-id', runId])
    assert.equal(result.status, 0)
    assert.equal(result.stdout.trim(), outcome)
  }
})

test('route obligations must be stamped in order', () => {
  const { receipt, runId } = fixture()
  for (const token of [...TERMINAL_ROUTES.REVIEW_READY].reverse()) {
    stampObligation(receipt, token, { runId, now: '2026-08-25T00:00:00.000Z' })
  }
  const result = cli([
    'assert',
    '--outcome',
    'REVIEW_READY',
    '--receipt',
    receipt,
    '--run-id',
    runId,
  ])
  assert.equal(result.status, 1)
  assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')
  assert.match(result.stderr, /out of order/)
})

test('unknown tokens are reported rather than ignored', () => {
  const { receipt, runId } = fixture()
  fs.writeFileSync(
    receipt,
    JSON.stringify({
      runId,
      stamps: TERMINAL_ROUTES.BLOCKED.map((token) => ({ token })).concat({ token: 'surprise' }),
    }),
  )
  const result = cli(['assert', '--outcome', 'BLOCKED', '--receipt', receipt, '--run-id', runId])
  assert.equal(result.status, 1)
  assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')
  assert.match(result.stderr, /surprise/)
})

test('a receipt written under another run id reads as absent', () => {
  const { receipt, runId } = fixture()
  fs.writeFileSync(
    receipt,
    JSON.stringify({
      runId: 'other-run',
      stamps: TERMINAL_ROUTES.NO_CHANGE.map((token) => ({ token })),
    }),
  )
  const result = cli(['assert', '--outcome', 'NO_CHANGE', '--receipt', receipt, '--run-id', runId])
  assert.equal(result.status, 1)
  assert.equal(result.stdout.trim(), 'ROUTE_UNSATISFIED')
  assert.match(result.stderr, /absent/)
})

test('assertRouteSatisfied can classify in-memory stamps', () => {
  assert.equal(
    assertRouteSatisfied(
      'PARTIAL',
      TERMINAL_ROUTES.PARTIAL.map((token) => ({ token })),
    ).honestOutcome,
    'PARTIAL',
  )
})

test('merged REVIEW_READY retains its outcome with completion stamped before release', () => {
  const stamps = TERMINAL_ROUTES.REVIEW_READY.map((token) => ({ token }))
  stamps.splice(
    stamps.findIndex(({ token }) => token === 'lock-released'),
    0,
    { token: 'pr-merged-by-completion' },
  )
  assert.equal(assertRouteSatisfied('REVIEW_READY', stamps).ok, true)
  for (const outcome of Object.keys(TERMINAL_ROUTES)) {
    const tokens = TERMINAL_ROUTES[outcome]
    assert.ok(tokens.indexOf('stop-hooks-removed') < tokens.indexOf('completion-phase-done'))
    assert.ok(tokens.indexOf('completion-phase-done') < tokens.indexOf('lock-released'))
    assert.equal(
      assertRouteSatisfied(
        outcome,
        tokens.filter((t) => t !== 'completion-phase-done').map((token) => ({ token })),
      ).ok,
      false,
    )
  }
})

test('REVIEW_READY without review-gate-passed, or with it after pr-ready, is unsatisfied', () => {
  const owed = TERMINAL_ROUTES.REVIEW_READY
  const without = owed.filter((token) => token !== 'review-gate-passed').map((token) => ({ token }))
  const missing = assertRouteSatisfied('REVIEW_READY', without)
  assert.equal(missing.ok, false)
  assert.deepEqual(missing.missing, ['review-gate-passed'])
  const gate = owed.indexOf('review-gate-passed')
  assert.equal(owed[gate + 1], 'pr-ready', 'the gate is stamped immediately before readying')
  const late = owed.map((token) => ({ token }))
  ;[late[gate], late[gate + 1]] = [late[gate + 1], late[gate]]
  const outOfOrder = assertRouteSatisfied('REVIEW_READY', late)
  assert.equal(outOfOrder.ok, false)
  assert.equal(outOfOrder.error, 'obligations out of order')
})

test('already-satisfied close is exclusive with restoring and belongs only to NO_CHANGE', () => {
  const stamps = TERMINAL_ROUTES.NO_CHANGE.map((token) => ({ token }))
  stamps.push({ token: 'already-satisfied-closed' })
  assert.equal(assertRouteSatisfied('NO_CHANGE', stamps).ok, true)
  const conflict = assertRouteSatisfied('NO_CHANGE', [...stamps, { token: 'entry-state-restored' }])
  assert.equal(conflict.honestOutcome, 'ROUTE_UNSATISFIED')
  assert.equal(conflict.error, 'conflicting no-change dispositions')
  for (const outcome of ['REVIEW_READY', 'PARTIAL', 'BLOCKED']) {
    const result = assertRouteSatisfied(outcome, [
      ...TERMINAL_ROUTES[outcome].map((token) => ({ token })),
      { token: 'already-satisfied-closed' },
    ])
    assert.equal(result.honestOutcome, 'ROUTE_UNSATISFIED')
    assert.equal(result.error, 'already-satisfied-closed outside NO_CHANGE')
  }
})

test('NO_CHANGE accepts no-change-parked and rejects it alongside already-satisfied-closed', () => {
  const { receipt, runId } = fixture()
  stampObligation(receipt, 'entry-state-restored', { runId, now: '2026-08-25T00:00:00.000Z' })
  stampObligation(receipt, 'no-change-parked', { runId, now: '2026-08-25T00:00:00.000Z' })
  for (const token of TERMINAL_ROUTES.NO_CHANGE) {
    stampObligation(receipt, token, { runId, now: '2026-08-25T00:00:00.000Z' })
  }
  const parsed = JSON.parse(fs.readFileSync(receipt, 'utf8'))
  const accepted = assertRouteSatisfied('NO_CHANGE', parsed)
  assert.equal(accepted.ok, true)
  assert.equal(accepted.honestOutcome, 'NO_CHANGE')

  const parkedOnly = TERMINAL_ROUTES.NO_CHANGE.map((token) => ({ token })).concat({
    token: 'no-change-parked',
  })
  assert.equal(assertRouteSatisfied('NO_CHANGE', parkedOnly).ok, true)

  const conflict = assertRouteSatisfied('NO_CHANGE', [
    ...parkedOnly,
    { token: 'already-satisfied-closed' },
  ])
  assert.equal(conflict.ok, false)
  assert.equal(conflict.honestOutcome, 'ROUTE_UNSATISFIED')
  assert.equal(conflict.error, 'conflicting no-change dispositions')
})

test('blocked-run-finished belongs to REVIEW_READY or PARTIAL, after stop-hooks-removed', () => {
  const finishedAfterHooks = (outcome) => {
    const stamps = TERMINAL_ROUTES[outcome].map((token) => ({ token }))
    stamps.splice(stamps.findIndex(({ token }) => token === 'stop-hooks-removed') + 1, 0, {
      token: 'blocked-run-finished',
    })
    return stamps
  }
  for (const outcome of ['REVIEW_READY', 'PARTIAL']) {
    const result = assertRouteSatisfied(outcome, finishedAfterHooks(outcome))
    assert.equal(result.ok, true, outcome)
    assert.equal(result.honestOutcome, outcome)

    const early = TERMINAL_ROUTES[outcome].map((token) => ({ token }))
    early.splice(
      early.findIndex(({ token }) => token === 'stop-hooks-removed'),
      0,
      { token: 'blocked-run-finished' },
    )
    const before = assertRouteSatisfied(outcome, early)
    assert.equal(before.honestOutcome, 'ROUTE_UNSATISFIED')
    assert.equal(before.error, 'blocked-run-finished before stop-hooks-removed')
  }
  for (const outcome of ['BLOCKED', 'NO_CHANGE']) {
    const result = assertRouteSatisfied(outcome, finishedAfterHooks(outcome))
    assert.equal(result.honestOutcome, 'ROUTE_UNSATISFIED')
    assert.equal(result.error, 'blocked-run-finished outside REVIEW_READY or PARTIAL')
  }
})
