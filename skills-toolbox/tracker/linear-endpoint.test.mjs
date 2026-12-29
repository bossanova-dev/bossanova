import assert from 'node:assert/strict'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'

import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { linearRequest } from '../linear-gate-lib.mjs'
import { defaultLinearEndpoint, linearEndpoint } from './linear-endpoint.mjs'

const LINEAR = 'https://api.linear.app/graphql'
const OTHER = 'https://tracker.example.invalid/graphql'

function repoWith(t, text) {
  const cwd = tempDir('linear-endpoint-', t)
  if (text !== undefined) writeFileSync(join(cwd, '.boss-skills.json'), text)
  return cwd
}

const declaring = (linear) => JSON.stringify({ trackerConfig: { linear } })

test('without a declared apiUrl or LINEAR_API_ENDPOINT the default is Linear', (t) => {
  for (const text of [
    declaring({ team: 'Team' }),
    declaring(null),
    '{}',
    'null',
    // The full loader rejects these two; a request that never read the config is not stopped by them.
    '{"trackerConfig": ',
    JSON.stringify({ commands: 42 }),
  ])
    for (const env of [{}, { LINEAR_API_ENDPOINT: '' }])
      assert.equal(defaultLinearEndpoint({ env, cwd: repoWith(t, text) }), LINEAR, text)
})

test('the endpoint of a loaded config does not depend on the folder the process runs in', () => {
  const at = (linear, env = {}) => linearEndpoint({ env, config: { trackerConfig: { linear } } })
  assert.equal(at({ team: 'Team' }), LINEAR)
  assert.equal(at({ apiUrl: LINEAR }, { LINEAR_API_ENDPOINT: OTHER }), OTHER)
  assert.throws(() => at({ apiUrl: OTHER }), /apiUrl is declared/)
})

test('LINEAR_API_ENDPOINT wins, whatever the config declares', (t) => {
  const env = { LINEAR_API_ENDPOINT: OTHER }
  for (const text of ['{}', declaring({ apiUrl: 'https://declared.example.invalid/graphql' })])
    assert.equal(defaultLinearEndpoint({ env, cwd: repoWith(t, text) }), OTHER)
})

test('a declared apiUrl without LINEAR_API_ENDPOINT is refused, also from a subdirectory', (t) => {
  for (const apiUrl of [OTHER, '', null]) {
    const cwd = repoWith(t, declaring({ apiUrl }))
    const nested = join(cwd, 'a', 'b')
    mkdirSync(nested, { recursive: true })
    for (const dir of [cwd, nested])
      assert.throws(
        () => defaultLinearEndpoint({ env: {}, cwd: dir }),
        /trackerConfig\.linear\.apiUrl is declared but LINEAR_API_ENDPOINT is empty/,
      )
  }
})

test('an endpoint the caller names is used where the default would be refused', async (t) => {
  const before = { cwd: process.cwd(), endpoint: process.env.LINEAR_API_ENDPOINT }
  t.after(() => {
    process.chdir(before.cwd)
    if (before.endpoint !== undefined) process.env.LINEAR_API_ENDPOINT = before.endpoint
  })
  process.chdir(repoWith(t, declaring({ apiUrl: 'https://declared.example.invalid/graphql' })))
  delete process.env.LINEAR_API_ENDPOINT
  assert.throws(() => defaultLinearEndpoint(), /apiUrl is declared/)
  const urls = []
  const fetchImpl = /** @type {any} */ (
    async (url) => {
      urls.push(url)
      return { ok: true, json: async () => ({ data: {} }) }
    }
  )
  await linearRequest({ apiKey: 'k', query: '{ viewer { id } }', endpoint: OTHER, fetchImpl })
  assert.deepEqual(urls, [OTHER])
})
