import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  PROOF_QUOTE_SCRIPT as PROOF_HOST_SCRIPT,
  PROOF_QUOTE_VERSION as PROOF_HOST_VERSION,
} from '../../infra/modules/cf-proof-host/worker.mjs'
import {
  PROOF_QUOTE_SCRIPT as USER_UPLOADS_SCRIPT,
  PROOF_QUOTE_VERSION as USER_UPLOADS_VERSION,
} from '../../infra/modules/cf-user-uploads/worker.mjs'
import { proofQuote } from '../../skills-toolbox/verify/verify-proof-quote.mjs'

import { renderSwift, SWIFT_TARGET } from './embed-proof-quote.mjs'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const GENERATOR = path.join(HERE, 'embed-proof-quote.mjs')

const BEGIN_MARKER =
  '// BEGIN generated proof-quote: node scripts/release/embed-proof-quote.mjs (source: skills-toolbox/verify/verify-proof-quote.mjs)'
const END_MARKER = '// END generated proof-quote'

function expectedProofQuote() {
  const script = `;(${proofQuote.toString()})(document)\n`
  const version = createHash('sha256').update(script).digest('hex').slice(0, 12)
  return { script, version }
}

function runGenerator(args) {
  return spawnSync(process.execPath, [GENERATOR, ...args], {
    encoding: 'utf8',
    timeout: 60_000,
  })
}

test('cf-user-uploads worker embeds the current proofQuote script and version', () => {
  const { script, version } = expectedProofQuote()
  assert.equal(USER_UPLOADS_VERSION, version)
  assert.equal(USER_UPLOADS_SCRIPT, script)
})

test('cf-proof-host worker embeds the current proofQuote script and version', () => {
  const { script, version } = expectedProofQuote()
  assert.equal(PROOF_HOST_VERSION, version)
  assert.equal(PROOF_HOST_SCRIPT, script)
})

test('generator --check flags a stale fixture without modifying it, and write mode fixes it', async () => {
  const dir = await mkdtemp(path.join(os.tmpdir(), 'embed-proof-quote-'))
  try {
    const fixture = path.join(dir, 'worker.mjs')
    const before = '// header before region\nexport const OTHER = 1\n\n'
    const staleRegion = [
      BEGIN_MARKER,
      "export const PROOF_QUOTE_VERSION = '000000000000'",
      'export const PROOF_QUOTE_SCRIPT = "stale"',
      END_MARKER,
    ].join('\n')
    const after = '\n\nexport const TRAILER = 2\n'
    const initial = before + staleRegion + after
    await writeFile(fixture, initial, 'utf8')

    const checkStale = runGenerator(['--check', '--file', fixture])
    assert.equal(checkStale.status, 1, `expected exit 1, got ${checkStale.status}`)
    const combinedOutput = `${checkStale.stdout}\n${checkStale.stderr}`
    assert.ok(
      combinedOutput.includes(fixture),
      `expected stale check output to name ${fixture}, got:\n${combinedOutput}`,
    )
    assert.equal(await readFile(fixture, 'utf8'), initial, '--check must not write to disk')

    const writeRun = runGenerator(['--file', fixture])
    assert.equal(
      writeRun.status,
      0,
      `expected write mode exit 0, got ${writeRun.status}\n${writeRun.stderr}`,
    )

    const { script, version } = expectedProofQuote()
    const expectedRegion = [
      BEGIN_MARKER,
      `export const PROOF_QUOTE_VERSION = '${version}'`,
      `export const PROOF_QUOTE_SCRIPT =\n  ${JSON.stringify(script)}`,
      END_MARKER,
    ].join('\n')
    const updated = await readFile(fixture, 'utf8')
    assert.equal(updated, before + expectedRegion + after)

    const checkFresh = runGenerator(['--check', '--file', fixture])
    assert.equal(
      checkFresh.status,
      0,
      `expected --check exit 0 after write, got ${checkFresh.status}\n${checkFresh.stderr}`,
    )
  } finally {
    await rm(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('generator fails closed when region markers are absent', async () => {
  const dir = await mkdtemp(path.join(os.tmpdir(), 'embed-proof-quote-missing-'))
  try {
    const fixture = path.join(dir, 'worker.mjs')
    await writeFile(fixture, 'export const NO_MARKERS = true\n', 'utf8')

    const result = runGenerator(['--check', '--file', fixture])
    assert.notEqual(result.status, 0, 'expected non-zero exit when markers are missing')
    assert.ok(
      `${result.stdout}\n${result.stderr}`.includes(fixture),
      `expected error output to name ${fixture}`,
    )
  } finally {
    await rm(dir, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('the Mac app carries the current proofQuote source', async () => {
  const swift = await readFile(path.join(HERE, '../..', SWIFT_TARGET), 'utf8')
  assert.equal(swift, renderSwift())
  assert.ok(swift.includes(proofQuote.toString()))
})
