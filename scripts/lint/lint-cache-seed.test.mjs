// A PR run can restore only caches written on its own ref, its base or main, and go-lint never
// runs on main. seed-ci-caches.yml is what writes them there. actions/cache matches an entry on
// its key and its path list, so a change to either on one side only leaves every PR cold with no
// failing check anywhere. This compares the two workflows' cache steps.

import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const read = (name) => fs.readFileSync(path.join(repoRoot, '.github/workflows', name), 'utf8')
const bazel = read('bazel.yml')
const seed = read('seed-ci-caches.yml')

// One job's lines, without blank and comment lines.
function jobLines(text, id) {
  const lines = text.split('\n').filter((line) => !/^\s*(#|$)/.test(line))
  const start = lines.indexOf(`  ${id}:`)
  assert.notEqual(start, -1, `job ${id} missing`)
  const end = lines.findIndex((line, i) => i > start && /^ {0,2}\S/.test(line))
  return lines.slice(start + 1, end === -1 ? undefined : end)
}

// Each actions/cache step of a job, reduced to what decides which entry it matches: the action
// pin and the `with:` block, block-scalar path lists included.
function cacheSteps(text, id) {
  const steps = []
  for (const line of jobLines(text, id)) {
    if (line.startsWith('      - ')) steps.push([line])
    else steps.at(-1)?.push(line)
  }
  return steps.flatMap((step) => {
    const uses = step
      .map((line) => line.match(/^\s*(?:- )?uses: (actions\/cache@\S+)/)?.[1])
      .find(Boolean)
    if (!uses) return []
    const from = step.indexOf('        with:')
    assert.notEqual(from, -1, `${id}: a cache step has no with: block`)
    const inputs = []
    for (const line of step.slice(from + 1)) {
      if (!line.startsWith('          ')) break
      inputs.push(line.trim())
    }
    return [[uses, ...inputs].join('\n')]
  })
}

function assertSeedsGoLint(bazelText, seedText) {
  const wanted = cacheSteps(bazelText, 'go-lint')
  assert.equal(wanted.length, 3, 'go-lint cache steps changed: update the seeder and this count')
  assert.deepEqual(
    cacheSteps(seedText, 'go-lint-caches'),
    wanted,
    'seed-ci-caches.yml must restore and save exactly the entries go-lint restores',
  )
}

test('the seeder writes exactly the cache entries go-lint restores', () => {
  assertSeedsGoLint(bazel, seed)
})

test('a key or path changed on one side only is reported', () => {
  for (const [from, to] of [
    ['key: lint-${{ runner.os }}-${{ github.sha }}', 'key: lint2-${{ github.sha }}'],
    ['            ~/.cache/golangci-lint\n', ''],
  ]) {
    assert.ok(seed.includes(from), `seed anchor moved: ${from}`)
    assert.throws(() => assertSeedsGoLint(bazel, seed.replace(from, to)), /exactly the entries/)
  }
})

test('the seeder runs on pushes to main', () => {
  assert.match(
    seed,
    /^ {2}push:\n {4}branches: \[main\]$/m,
    'only a main run writes the main scope',
  )
})
