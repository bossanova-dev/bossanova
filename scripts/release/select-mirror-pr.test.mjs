import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

import { selectMirrorPullRequest } from './select-mirror-pr.mjs'

const headSha = 'a'.repeat(40)
const owner = 'mirror-owner'
const options = { owner, headSha }
const script = fileURLToPath(new URL('./select-mirror-pr.mjs', import.meta.url))
const pull = (overrides = {}) => ({
  number: 42,
  headRefName: 'public-mirror',
  headRefOid: headSha,
  isCrossRepository: false,
  headRepositoryOwner: { login: owner },
  ...overrides,
})

test('selects only the same-repository owner and pushed head', () => {
  assert.deepEqual(
    selectMirrorPullRequest(
      [
        pull({ number: 1, isCrossRepository: true }),
        pull({ number: 2, headRepositoryOwner: { login: 'outsider' } }),
        pull({ headRepositoryOwner: { login: owner.toUpperCase() } }),
      ],
      options,
    ),
    { outcome: 'selected', number: 42 },
  )
})

test('ignores a fork named public-mirror even when its head matches', () => {
  assert.deepEqual(
    selectMirrorPullRequest(
      [pull({ isCrossRepository: true, headRepositoryOwner: { login: 'outsider' } })],
      options,
    ),
    { outcome: 'none' },
  )
  assert.deepEqual(selectMirrorPullRequest([], options), { outcome: 'none' })
})

test('reports a stale same-repository head without selecting it', () => {
  const staleSha = 'b'.repeat(40)
  assert.deepEqual(selectMirrorPullRequest([pull({ headRefOid: staleSha })], options), {
    outcome: 'stale',
    number: 42,
    headRefOid: staleSha,
  })
})

test('refuses ambiguous same-repository candidates including stale ones', () => {
  assert.deepEqual(
    selectMirrorPullRequest([pull(), pull({ number: 43, headRefOid: 'b'.repeat(40) })], options),
    { outcome: 'ambiguous', numbers: [42, 43] },
  )
})

test('CLI prints the selected number and maps selection outcomes to exit codes', () => {
  for (const [pulls, status, stdout] of [
    [[pull()], 0, '42\n'],
    [[], 3, ''],
    [[pull({ headRefOid: 'b'.repeat(40) })], 4, ''],
    [[pull(), pull({ number: 43 })], 5, ''],
  ]) {
    const result = spawnSync(process.execPath, [script, '--owner', owner, '--head-sha', headSha], {
      input: JSON.stringify(pulls),
      encoding: 'utf8',
    })
    assert.equal(result.status, status, result.stderr)
    assert.equal(result.stdout, stdout)
  }
})

test('CLI rejects bad usage, invalid heads and non-array JSON input', () => {
  for (const [args, input] of [
    [[], '[]'],
    [['--owner', owner, '--head-sha', 'invalid'], '[]'],
    [['--owner', owner, '--head-sha', headSha, '--unknown'], '[]'],
    [['--owner', owner, '--head-sha', headSha], '{}'],
    [['--owner', owner, '--head-sha', headSha], 'not JSON'],
  ]) {
    const result = spawnSync(process.execPath, [script, ...args], { input, encoding: 'utf8' })
    assert.equal(result.status, 1)
    assert.equal(result.stdout, '')
    assert.ok(result.stderr.trim())
  }
})
