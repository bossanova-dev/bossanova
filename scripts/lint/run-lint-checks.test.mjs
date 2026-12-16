#!/usr/bin/env node

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test, { after } from 'node:test'
import { fileURLToPath } from 'node:url'
import { defaultJobs, parseManifest, runChecks } from './run-lint-checks.mjs'

const runnerPath = path.join(path.dirname(fileURLToPath(import.meta.url)), 'run-lint-checks.mjs')
const fixtureRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'run-lint-checks-'))

after(() => {
  fs.rmSync(fixtureRoot, { recursive: true, force: true, maxRetries: 5 })
})

function writeFixture(name, source) {
  fs.writeFileSync(path.join(fixtureRoot, name), source)
}

function runManifest(lines, args = [], env = {}) {
  const manifest = path.join(fixtureRoot, 'manifest.txt')
  fs.writeFileSync(manifest, lines.join('\n'))
  return spawnSync(process.execPath, [runnerPath, ...args, manifest], {
    encoding: 'utf8',
    env: { ...process.env, ...env },
  })
}

// Absolute fixture paths: manifests resolve `node` args relative to scripts/, but an absolute
// path passes through unchanged.
const fx = (name) => path.join(fixtureRoot, name)

test('parseManifest skips comments and honours the root prefix', () => {
  const checks = parseManifest('# c\n\nguards/a.mjs --check\nroot: scripts/b.mjs\n', {
    scriptsDir: '/s',
    rootDir: '/r',
  })
  assert.deepEqual(
    checks.map((c) => [c.argv, c.cwd]),
    [
      [['guards/a.mjs', '--check'], '/s'],
      [['scripts/b.mjs'], '/r'],
    ],
  )
})

test('runs every command and exits 0 when all pass', () => {
  writeFixture('ok1.mjs', "console.log('ok-one')")
  writeFixture('ok2.mjs', "console.log('ok-two')")
  const result = runManifest([fx('ok1.mjs'), fx('ok2.mjs')])
  assert.equal(result.status, 0)
  assert.match(result.stdout, /ok-one/)
  assert.match(result.stdout, /ok-two/)
})

test('a failing check yields non-zero exit, its output and a summary, and others still run', () => {
  writeFixture('bad.mjs', "console.error('boom-detail'); process.exit(3)")
  writeFixture('good.mjs', "console.log('still-ran')")
  const result = runManifest([fx('bad.mjs'), fx('good.mjs')])
  assert.notEqual(result.status, 0)
  assert.match(result.stdout, /boom-detail/)
  assert.match(result.stdout, /still-ran/)
  assert.match(result.stdout, /1 of 2 lint checks failed:[\s\S]*bad\.mjs[\s\S]*exit code 3/)
})

test('output blocks are contiguous, never interleaved', async () => {
  const checks = ['a', 'b', 'c', 'd'].map((name) => ({ label: name, argv: [name], cwd: '.' }))
  const writes = []
  const run = async (check) => {
    await new Promise((resolve) => setTimeout(resolve, 5))
    return { check, status: 0, signal: null, output: `${check.label}-1\n${check.label}-2\n`, ms: 1 }
  }
  await runChecks(checks, { jobs: 4, write: (text) => writes.push(text), run })
  assert.equal(writes.length, 4)
  for (const block of writes) {
    const name = block.match(/^==> (\w)/)[1]
    assert.equal(block, `==> ${name}\n${name}-1\n${name}-2\n`)
  }
})

test('real child output from concurrent checks stays in whole blocks', () => {
  const body = "for (let i = 0; i < 50; i++) console.log(process.argv[2] + '-line-' + i)"
  writeFixture('chatty.mjs', body)
  const names = ['p', 'q', 'r', 's']
  const result = runManifest(
    names.map((n) => `${fx('chatty.mjs')} ${n}`),
    ['--jobs', '4'],
  )
  assert.equal(result.status, 0)
  const lines = result.stdout.split('\n')
  for (const n of names) {
    const first = lines.findIndex((l) => l.includes(`chatty.mjs ${n}`))
    for (let i = 0; i < 50; i++) assert.equal(lines[first + 1 + i], `${n}-line-${i}`)
  }
})

test('the concurrency bound is honoured', async () => {
  const checks = Array.from({ length: 12 }, (_, i) => ({ label: `c${i}`, argv: [], cwd: '.' }))
  for (const jobs of [1, 3]) {
    let active = 0
    let peak = 0
    const run = async (check) => {
      active++
      peak = Math.max(peak, active)
      await new Promise((resolve) => setTimeout(resolve, 2))
      active--
      return { check, status: 0, signal: null, output: '', ms: 0 }
    }
    await runChecks(checks, { jobs, write: () => {}, run })
    assert.equal(peak, jobs)
  }
})

test('BOSS_LINT_JOBS overrides the default concurrency', () => {
  assert.equal(defaultJobs({ BOSS_LINT_JOBS: '7' }), 7)
  assert.ok(defaultJobs({}) >= 1)
})

test('an unknown flag is rejected', () => {
  const result = spawnSync(process.execPath, [runnerPath, '--nope', 'x'], { encoding: 'utf8' })
  assert.notEqual(result.status, 0)
})
