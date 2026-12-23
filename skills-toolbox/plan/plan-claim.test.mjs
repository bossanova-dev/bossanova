import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { readFileSync, writeFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { createLinearAdapter } from '../tracker/linear.mjs'
import { main } from './plan-claim.mjs'

const helper = fileURLToPath(new URL('./plan-claim.mjs', import.meta.url))
function fixture(t) {
  const dir = tempDir('plan-claim-')
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  const receipt = '.linear-plans/run-test/ABC-1.claim-receipt.json'
  const run = (...args) =>
    spawnSync(process.execPath, [helper, ...args], { cwd: dir, encoding: 'utf8' })
  const read = () => JSON.parse(readFileSync(join(dir, receipt), 'utf8'))
  return { dir, receipt, run, read }
}
test('receipt persists ownership across separate processes and arbitrates all outcomes', (t) => {
  const { dir, receipt, run, read } = fixture(t)
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 0)
  const token = read().token
  assert.match(token, /^[a-f0-9]{32}$/)
  const comment = run('comment', '--receipt', receipt, '--session-id', 'ours')
  assert.equal(comment.status, 0, comment.stderr)
  assert.equal(
    comment.stdout.trim(),
    createLinearAdapter({}).formatClaimComment(token, 'ours', { scope: 'plan' }),
  )
  assert.equal(run('record-comment', '--receipt', receipt, '--id', 'comment-1').status, 0)
  assert.equal(run('record-comment', '--receipt', receipt, '--id', 'comment-1').status, 0)
  assert.deepEqual(read().commentIds, ['comment-1'])
  for (const [claimToken, status] of [
    [token, 0],
    ['b'.repeat(32), 3],
    [null, 4],
  ]) {
    const comments = claimToken
      ? [
          {
            body: createLinearAdapter({}).formatClaimComment(claimToken, null, { scope: 'plan' }),
            createdAt: new Date().toISOString(),
          },
        ]
      : []
    writeFileSync(join(dir, 'comments.json'), JSON.stringify({ comments }))
    const result = run('verdict', '--receipt', receipt, '--comments', 'comments.json')
    assert.equal(result.status, status, result.stderr)
    if (status === 4) assert.equal(result.stdout.trim(), 'NO_WINNER')
  }
})
test('start validates declared paths and issue identity and requires release before reminting', (t) => {
  const { receipt, run, read } = fixture(t)
  assert.equal(run('start', '--receipt', 'invented.json', '--issue', 'ABC-1').status, 2)
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-2').status, 2)
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 0)
  const token = read().token
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 2)
  assert.equal(run('release', '--receipt', receipt).status, 0)
  assert.equal(read().released, true)
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 0)
  assert.notEqual(read().token, token)
})
test('lease operations consume receipt ownership and release prints the recorded comment ids', (t) => {
  const { dir, receipt, run, read } = fixture(t)
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 0)
  const absolute = join(dir, receipt)
  let output = '',
    sent
  const deps = {
    loadConfig: () => ({ adapters: { tracker: 'linear' } }),
    resolveBinary: () => ({ ok: true, path: '/boss' }),
    run: (_binary, args) => {
      sent = args
      return {
        status: 0,
        stdout: JSON.stringify({ is_acquired: true, scope: 'daemon', expires_at: 'later' }),
      }
    },
    write: (s) => {
      output += s
    },
    errWrite: () => {},
  }
  assert.equal(main(['acquire', '--receipt', absolute], deps), 0)
  assert.ok(sent.includes('linear:ABC-1'))
  assert.ok(sent.includes(read().token))
  assert.ok(sent.includes('plan'))
  for (const [response, status] of [
    [{ status: 3, stdout: '{"expires_at":"later"}' }, 3],
    [{ status: 1, stderr: 'offline' }, 4],
  ]) {
    output = ''
    assert.equal(main(['acquire', '--receipt', absolute], { ...deps, run: () => response }), status)
    assert.equal(JSON.parse(output).verdict, status === 3 ? 'held' : 'unavailable')
  }
  for (const id of ['ours', 'renewal'])
    assert.equal(run('record-comment', '--receipt', receipt, '--id', id).status, 0)
  output = ''
  assert.equal(
    main(['release', '--receipt', absolute], {
      ...deps,
      resolveBinary: () => ({ ok: false, reason: 'offline' }),
    }),
    0,
  )
  assert.deepEqual(JSON.parse(output).commentIds, ['ours', 'renewal'])
  assert.equal(read().released, true)
  output = ''
  assert.equal(
    main(
      ['release', '--receipt', join(dir, '.linear-plans/run-other/ABC-1.claim-receipt.json')],
      deps,
    ),
    0,
  )
  assert.deepEqual(JSON.parse(output), { lease: 'none', commentIds: [] })
  output = ''
  assert.equal(
    main(['comment', '--receipt', absolute], {
      ...deps,
      resolveAdapter: () => ({ claimScopes: ['build'] }),
    }),
    2,
  )
  assert.equal(output, '')
})

test('plan verdict expires old claims and consumes terminal owner liveness', (t) => {
  const { receipt, run, read } = fixture(t)
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 0)
  const token = read().token
  const adapter = createLinearAdapter({})
  const claim = (value, date, owner) => ({
    body: adapter.formatClaimComment(value, owner, { scope: 'plan' }),
    createdAt: date,
  })
  const mine = claim(token, new Date().toISOString(), 'ours')
  const peer = claim('a'.repeat(32), new Date().toISOString(), 'peer')
  const buildClaim = {
    body: adapter.formatClaimComment('a'.repeat(32), 'builder', { scope: 'build' }),
    createdAt: new Date().toISOString(),
  }
  const verdict = (comments, extra = []) =>
    run('verdict', '--receipt', receipt, '--comments', JSON.stringify(comments), ...extra)
  assert.equal(verdict([claim('a'.repeat(32), '2000-01-01T00:00:00Z', 'old'), mine]).status, 0)
  assert.equal(
    verdict(
      [peer, mine],
      [
        '--liveness',
        JSON.stringify({ sessions: { peer: { terminal: true, reason: 'archived' } } }),
      ],
    ).status,
    0,
  )
  assert.equal(
    verdict([peer, mine], ['--liveness', '{"sessions":{"peer":{"terminal":"yes"}}}']).status,
    2,
  )
})

const ago = (minutes) => new Date(Date.now() - minutes * 60 * 1000).toISOString()

test('two runs competing for one epic get one winner, until the winner dies or expires', (t) => {
  const runs = [fixture(t), fixture(t)]
  const claims = runs.map(({ receipt, run, read }, index) => {
    assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 0)
    return {
      body: createLinearAdapter({}).formatClaimComment(read().token, `session-${index}`, {
        scope: 'plan',
      }),
      createdAt: new Date(Date.now() - 1000 + index).toISOString(),
    }
  })
  const verdicts = (comments, ...extra) =>
    runs.map(
      ({ receipt, run }) =>
        run('verdict', '--receipt', receipt, '--comments', JSON.stringify(comments), ...extra)
          .status,
    )
  const [WON, LOST] = [0, 3]
  assert.deepEqual(verdicts(claims), [WON, LOST])

  const crashed = { sessions: { 'session-0': { terminal: true, reason: 'archived' } } }
  assert.deepEqual(verdicts(claims, '--liveness', JSON.stringify(crashed)), [LOST, WON])

  const at = (index, minutesAgo) => ({ ...claims[index], createdAt: ago(minutesAgo) })
  assert.deepEqual(verdicts([at(0, 180), claims[1]]), [LOST, WON])

  const renewedOnTime = [at(0, 300), at(0, 200), at(0, 100)]
  assert.deepEqual(verdicts([...renewedOnTime, at(1, 250)]), [WON, LOST])
  const crashedAfterRenewal = [at(0, 300), at(0, 200), at(0, 121)]
  assert.deepEqual(verdicts([...crashedAfterRenewal, at(1, 1)]), [LOST, WON])
  const renewedTooLate = [at(0, 240), at(0, 60)]
  assert.deepEqual(verdicts([...renewedTooLate, at(1, 90)]), [LOST, WON])
  assert.deepEqual(verdicts([...renewedTooLate, at(1, 30)]), [LOST, WON])
})

test('renew asks for a comment when due, refuses once the claim lapsed, else ends the lease with it', (t) => {
  const { dir, receipt, run, read } = fixture(t)
  assert.equal(run('start', '--receipt', receipt, '--issue', 'ABC-1').status, 0)
  const body = createLinearAdapter({}).formatClaimComment(read().token, 'ours', { scope: 'plan' })
  const renew = (...minutesAgo) => {
    let output = ''
    let ttl = null
    const status = main(
      [
        ...['renew', '--receipt', join(dir, receipt), '--session-id', 'ours'],
        ...['--comments', JSON.stringify(minutesAgo.map((m) => ({ body, createdAt: ago(m) })))],
      ],
      {
        loadConfig: () => ({ adapters: { tracker: 'linear' } }),
        resolveBinary: () => ({ ok: true, path: '/boss' }),
        resolveAdapter: () => createLinearAdapter({}),
        run: (_binary, args) => {
          ttl = parseInt(args[args.indexOf('--ttl') + 1], 10)
          return { status: 0, stdout: '{"is_acquired":true,"scope":"daemon","expires_at":"later"}' }
        },
        write: (text) => (output += text),
        errWrite: () => {},
      },
    )
    return { status, output, ttl }
  }
  assert.deepEqual(renew(61), { status: 5, output: `${body}\n`, ttl: null })
  const current = renew(30)
  assert.deepEqual([current.status, current.output], [0, ''])
  assert.ok(Math.abs(current.ttl - 90 * 60) <= 5, `lease ttl ${current.ttl}`)

  const lapsed = { status: 3, output: '', ttl: null }
  assert.deepEqual(renew(116), lapsed)
  assert.deepEqual(renew(180, 0), lapsed, 'a comment posted after the claim lapsed revived it')
  assert.equal(renew().status, 5)
  assert.equal(run('record-comment', '--receipt', receipt, '--id', 'c1').status, 0)
  assert.deepEqual(renew(), lapsed, 'our recorded comment was deleted')
})
