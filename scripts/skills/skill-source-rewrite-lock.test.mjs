import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

import {
  SKILL_SOURCE_REWRITE_GENERATION,
  SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX,
} from './skill-source-rewrite-lock.mjs'
import { vendorToolboxMain } from './vendor-toolbox.mjs'

const LOCK_SCRIPT = join(dirname(fileURLToPath(import.meta.url)), 'skill-source-rewrite-lock.mjs')
const LOCK_MODULE_URL = pathToFileURL(LOCK_SCRIPT).href
// A deadlocked child never exits on its own; this bounds how long the test waits
// before killing it and failing, rather than hanging the suite.
const LOAD_TOLERANT_WAIT_MS = 30_000
const DIRTY = new RegExp(`^${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}`)

function dirtyRepo(t) {
  const root = mkdtempSync(join(tmpdir(), 'ssrl-'))
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 3 }))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const generationPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', SKILL_SOURCE_REWRITE_GENERATION], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  writeFileSync(generationPath, `${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}1700000000000\n`)
  return { root, generationPath }
}

/** Runs the lock CLI and resolves its exit code, or null if it had to be killed. */
async function runBounded(args) {
  // Its own process group, so a deadlock kills the waiting grandchild too.
  const child = spawn(process.execPath, args, { stdio: 'ignore', detached: true })
  const timer = setTimeout(() => process.kill(-child.pid, 'SIGKILL'), LOAD_TOLERANT_WAIT_MS)
  const [code] = await once(child, 'exit')
  clearTimeout(timer)
  return code
}

// The 2026-12 recovery that hung: a whole-payload repair wrapping a writer that
// takes the same lock itself (vendor-toolbox.mjs) waited forever on its parent.
test('a writer nested under the lock CLI runs instead of waiting on its parent', async (t) => {
  const { root, generationPath } = dirtyRepo(t)
  const nested = `import(${JSON.stringify(LOCK_MODULE_URL)}).then((m) => m.withSkillSourceRewriteLock(${JSON.stringify(root)}, () => {}))`

  const code = await runBounded([
    LOCK_SCRIPT,
    '--repo-root',
    root,
    '--repairs-payload',
    '--',
    process.execPath,
    '-e',
    nested,
  ])

  assert.equal(code, 0, 'the wrapped writer must complete, not deadlock on the held lock')
  assert.doesNotMatch(
    readFileSync(generationPath, 'utf8'),
    DIRTY,
    'the completed whole-payload repair must clear the dirty marker',
  )
})

test('a nested writer that fails leaves the payload dirty', async (t) => {
  const { root, generationPath } = dirtyRepo(t)
  const nested = `import(${JSON.stringify(LOCK_MODULE_URL)}).then((m) => m.withSkillSourceRewriteLock(${JSON.stringify(root)}, () => { throw new Error('partial') }))`

  const code = await runBounded([
    LOCK_SCRIPT,
    '--repo-root',
    root,
    '--repairs-payload',
    '--',
    process.execPath,
    '-e',
    nested,
  ])

  assert.notEqual(code, 0)
  assert.notEqual(code, null, 'the failing writer must not deadlock either')
  assert.match(readFileSync(generationPath, 'utf8'), DIRTY)
})

test('vendor-toolbox --repairs-payload clears the dirty marker; a plain run keeps it', (t) => {
  const { root, generationPath } = dirtyRepo(t)
  const vendor = () => ({ changed: false, differences: [] })
  const out = { write() {} }

  assert.equal(vendorToolboxMain([], { repoRoot: root, vendor, stdout: out, stderr: out }), 0)
  assert.match(
    readFileSync(generationPath, 'utf8'),
    DIRTY,
    'a plain vendor run cannot prove the whole payload coherent',
  )

  assert.equal(
    vendorToolboxMain(['--repairs-payload'], { repoRoot: root, vendor, stdout: out, stderr: out }),
    0,
  )
  assert.doesNotMatch(readFileSync(generationPath, 'utf8'), DIRTY)
})

test('vendor-toolbox rejects --repairs-payload with --check and unknown flags', (t) => {
  const { root } = dirtyRepo(t)
  const vendor = () => assert.fail('a usage error must not vendor')
  const out = { write() {} }
  for (const argv of [['--check', '--repairs-payload'], ['--bogus']]) {
    assert.equal(vendorToolboxMain(argv, { repoRoot: root, vendor, stdout: out, stderr: out }), 2)
  }
})
