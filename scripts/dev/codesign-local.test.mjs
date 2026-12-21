import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

const root = fileURLToPath(new URL('../..', import.meta.url))
const helper = path.join(root, 'scripts/dev/codesign-local.sh')

const APPLE = (n, hash, name = 'Apple Development: Jo Dev (TEAM123)') => `  ${n}) ${hash} "${name}"`
const DEVID = (n, hash) => `  ${n}) ${hash} "Developer ID Application: Acme Pty Ltd (TEAM456)"`

function writeExecutable(file, body) {
  fs.writeFileSync(file, `#!/bin/sh\n${body}\n`, { mode: 0o755 })
}

// Runs the helper with stub uname, security and codesign first on PATH.
function run(t, { identities = [], env = {}, os: kernel = 'Darwin', codesignFails = false } = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'codesign-local-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  const bin = path.join(dir, 'bin')
  fs.mkdirSync(bin)
  const log = path.join(dir, 'codesign.log')
  writeExecutable(path.join(bin, 'uname'), `echo ${kernel}`)
  const listing = [...identities, `     ${identities.length} valid identities found`].join('\n')
  writeExecutable(path.join(bin, 'security'), `cat <<'LIST'\n${listing}\nLIST`)
  writeExecutable(
    path.join(bin, 'codesign'),
    `echo "$*" >> "${log}"\n${codesignFails ? 'exit 1' : 'exit 0'}`,
  )
  const binary = path.join(dir, 'bossd')
  fs.writeFileSync(binary, 'x')
  const result = spawnSync('/bin/sh', [helper, binary, 'com.bossanova.bossd'], {
    encoding: 'utf8',
    env: { PATH: `${bin}:/usr/bin:/bin`, ...env },
  })
  const calls = fs.existsSync(log) ? fs.readFileSync(log, 'utf8').trim().split('\n') : []
  return { ...result, calls, binary }
}

function signedWith(r, identity) {
  assert.equal(r.status, 0, r.stderr)
  assert.deepEqual(r.calls, [`-s ${identity} --identifier com.bossanova.bossd --force ${r.binary}`])
}

test('an explicit CODESIGN_IDENTITY wins over anything in the keychain', (t) => {
  const r = run(t, { identities: [APPLE(1, 'AAAA')], env: { CODESIGN_IDENTITY: 'bossanova.dev' } })
  signedWith(r, 'bossanova.dev')
  assert.equal(r.stderr, '')
})

test('an explicit ad-hoc identity signs ad-hoc without a notice', (t) => {
  const r = run(t, { identities: [APPLE(1, 'AAAA')], env: { CODESIGN_IDENTITY: '-' } })
  signedWith(r, '-')
  assert.equal(r.stderr, '')
})

test('the one Apple Development identity is picked when none is set', (t) => {
  const r = run(t, { identities: [APPLE(1, 'AAAA')] })
  signedWith(r, 'AAAA')
  assert.equal(r.stderr, '')
})

test('Apple Development beats Developer ID when both exist', (t) => {
  signedWith(run(t, { identities: [APPLE(1, 'AAAA'), DEVID(2, 'BBBB')] }), 'AAAA')
})

test('Developer ID is used when it is the only stable identity', (t) => {
  signedWith(run(t, { identities: [DEVID(1, 'BBBB')] }), 'BBBB')
})

test('copies of one Apple Development name count as one identity', (t) => {
  signedWith(run(t, { identities: [APPLE(1, 'AAAA'), APPLE(2, 'CCCC')] }), 'AAAA')
})

test('two different Apple Development identities are ambiguous and fall back ad-hoc', (t) => {
  const r = run(t, {
    identities: [APPLE(1, 'AAAA'), APPLE(2, 'CCCC', 'Apple Development: Other (TEAM999)')],
  })
  signedWith(r, '-')
  assert.match(r.stderr, /CODESIGN_IDENTITY/)
  assert.equal(r.stderr.trim().split('\n').length, 1)
})

test('no identity at all falls back ad-hoc with a one-line notice', (t) => {
  const r = run(t, { identities: [] })
  signedWith(r, '-')
  assert.match(r.stderr, /CODESIGN_IDENTITY/)
  assert.equal(r.stderr.trim().split('\n').length, 1)
})

test('a signing failure warns and does not fail the build', (t) => {
  const r = run(t, { identities: [APPLE(1, 'AAAA')], codesignFails: true })
  assert.equal(r.status, 0)
  assert.match(r.stderr, /keeping the unsigned binary/)
})

test('off macOS it neither signs nor complains', (t) => {
  const r = run(t, { identities: [APPLE(1, 'AAAA')], os: 'Linux' })
  assert.equal(r.status, 0)
  assert.deepEqual(r.calls, [])
  assert.equal(r.stderr, '')
})
