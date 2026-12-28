import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

import { region } from '../test-infra/gate-region-lib.mjs'

const guide = readFileSync(
  new URL('../../services/docs/docs/guides/github-callbacks.md', import.meta.url),
  'utf8',
)
const prose = guide.replace(/\s+/g, ' ')

test('GitHub callbacks guide says delivered means sent, not read', () => {
  assert.match(prose, /`delivered`\s+\|\s+It was sent\. This doesn't prove that the agent read it/)
  assert.match(prose, /the same message comes twice/)
})

test('GitHub callbacks guide says which triggers are safe to group', () => {
  assert.match(prose, /Only group triggers that can't both happen/)
})

test('GitHub callbacks guide documents boss callback list JSON keys', () => {
  const listSection = region(guide, '## Use the list in a script {#json}', null, 'callback JSON')
  for (const key of [
    'id',
    'group_id',
    'target_chat_id',
    'repo_owner',
    'repo_name',
    'pr_number',
    'trigger',
    'state',
    'attempt_count',
    'last_event',
    'last_error',
    'triggered_at',
    'delivered_at',
    'expires_at',
    'created_at',
    'updated_at',
  ]) {
    assert.match(listSection, new RegExp(`\\\`${key}\\\``), `missing JSON key ${key}`)
  }
  assert.match(guide, /text of your message isn't shown in any list/)
  assert.match(listSection, /field names don't change/)
})
