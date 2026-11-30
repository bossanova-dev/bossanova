import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const SCRIPT = fileURLToPath(new URL('./bossalib-contract-subgroups.mjs', import.meta.url))

/**
 * @param {import('node:test').TestContext} t
 * @param {Record<string, string>} files
 */
function makeFixture(t, files) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'bossalib-contract-subgroups-'))
  t.after(() => fs.rmSync(root, { recursive: true, force: true, maxRetries: 3 }))
  for (const [rel, content] of Object.entries(files)) {
    const abs = path.join(root, rel)
    fs.mkdirSync(path.dirname(abs), { recursive: true })
    fs.writeFileSync(abs, content)
  }
  execFileSync('git', ['init', '-q'], { cwd: root })
  execFileSync('git', ['config', 'core.excludesFile', '/dev/null'], { cwd: root })
  execFileSync('git', ['add', '.'], { cwd: root })
  return root
}

/** @param {string} root */
function runGuard(root) {
  return spawnSync(process.execPath, [SCRIPT, '--root', root], { encoding: 'utf8' })
}

test('bossalib-contract-subgroups rejects packages outside cloud, daemon, or plugin', (t) => {
  const root = makeFixture(t, {
    'lib/bossalib/contract/cloud/deviceroster/entry.go': 'package deviceroster\n',
    'lib/bossalib/contract/orgroster/orgroster.go': 'package orgroster\n',
    'lib/bossalib/contract/orgroster/orgroster_test.go': 'package orgroster\n',
    'lib/bossalib/contract/top.go': 'package contract\n',
  })

  const result = runGuard(root)
  assert.equal(result.status, 1, `expected failure, got stdout=${result.stdout}`)
  assert.match(result.stderr, /^lib\/bossalib\/contract: Go package under/m)
  assert.match(result.stderr, /^lib\/bossalib\/contract\/orgroster: Go package under/m)
  assert.doesNotMatch(result.stderr, /deviceroster/)
})

test('bossalib-contract-subgroups accepts packages under cloud, daemon, and plugin', (t) => {
  const root = makeFixture(t, {
    'lib/bossalib/contract/cloud/deviceroster/entry.go': 'package deviceroster\n',
    'lib/bossalib/contract/cloud/orgroster/orgroster.go': 'package orgroster\n',
    'lib/bossalib/contract/daemon/socketauth/socketauth.go': 'package socketauth\n',
    'lib/bossalib/contract/plugin/plugin/agentrunnertest/test.go': 'package agentrunnertest\n',
  })

  const result = runGuard(root)
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stdout, /Bossalib contract subgroups OK \(4 files scanned\)/)
})
