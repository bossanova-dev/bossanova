import assert from 'node:assert/strict'
import test from 'node:test'

import { originRepo, stackParent } from './stack-parent.mjs'

const url = (n, repo = 'acme/shop') => `https://github.com/${repo}/pull/${n}`
const blocker = (id, pr, name = 'In Review') => ({
  id,
  state: { name, type: 'started' },
  attachments: { nodes: [{ url: pr }] },
})

/** Open PRs as `{ number: base number or null for main }`; every head is `b<number>`. */
function choose(blockers, bases, facts = {}) {
  const part = (n) => ({
    number: n,
    headRefName: `b${n}`,
    baseRefName: bases[n] ? `b${bases[n]}` : 'main',
  })
  const prFacts = new Map(
    Object.keys(bases).map((n) => [
      url(n),
      { state: 'OPEN', isDraft: false, green: true, mergedAt: null, ...part(Number(n)), ...facts },
    ]),
  )
  return stackParent({
    blockers,
    prFacts,
    inReviewState: 'In Review',
    repo: 'Acme/shop',
    prByHead: (_repo, branch) => (branch === 'main' ? null : part(Number(branch.slice(1)))),
  })
}

test('one open blocker is what the work starts on', () => {
  assert.deepEqual(choose([blocker('A-1', url(1))], { 1: null }), {
    id: 'A-1',
    pr: url(1),
    number: 1,
    also: [],
  })
})

test('of several in one line, the top one, in whatever order they are listed @boss-skills.AC559301', () => {
  const chosen = choose([blocker('A-1', url(1)), blocker('A-3', url(3))], { 1: null, 2: 1, 3: 2 })
  assert.equal(chosen.number, 3)
  assert.deepEqual(chosen.also, ['A-1'])
})

test('nothing to start on @boss-skills.AC559302', () => {
  const one = [blocker('A-1', url(1))]
  for (const [why, chosen] of [
    ['two blockers side by side', choose([...one, blocker('A-2', url(2))], { 1: null, 2: null })],
    ['a draft', choose(one, { 1: null }, { isDraft: true })],
    ['a red one', choose(one, { 1: null }, { green: false })],
    ['one still being built', choose([blocker('A-1', url(1), 'In Progress')], { 1: null })],
    ['another repository', choose([blocker('A-1', url(1, 'acme/api'))], { 1: null })],
    ['a line that is long enough', choose([blocker('A-4', url(4))], { 1: null, 2: 1, 3: 2, 4: 3 })],
  ])
    assert.equal(chosen, null, why)
})

test('the origin of a checkout names its repository', () => {
  for (const [remote, repo] of [
    ['git@github.com:acme/shop.git', 'acme/shop'],
    ['https://github.com/acme/shop', 'acme/shop'],
    ['https://example.test/acme/shop', null],
  ])
    assert.equal(originRepo({ run: () => ({ status: 0, stdout: `${remote}\n` }) }), repo)
})
