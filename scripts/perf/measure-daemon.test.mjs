import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { EventEmitter, once } from 'node:events'
import path from 'node:path'
import test from 'node:test'
import { pathToFileURL } from 'node:url'

import { closeOnInterrupt } from './measure-daemon.mjs'

const SCRIPT = pathToFileURL(path.join(import.meta.dirname, 'measure-daemon.mjs')).href

// A stand-in run: it listens, says so, and reports when its stack is closed.
const CHILD = `
  import { closeOnInterrupt } from ${JSON.stringify(SCRIPT)}
  const stack = { close: async () => { process.stdout.write('closed\\n') } }
  closeOnInterrupt(stack)
  setInterval(() => {}, 1000)
  process.stdout.write('ready\\n')
`

for (const signal of /** @type {const} */ (['SIGHUP', 'SIGINT', 'SIGTERM'])) {
  test(`${signal} closes the stack before the run exits`, { timeout: 60_000 }, async (t) => {
    const child = spawn(process.execPath, ['--input-type=module', '-e', CHILD], {
      stdio: ['ignore', 'pipe', 'inherit'],
    })
    t.after(() => child.kill('SIGKILL'))
    let output = ''
    child.stdout.setEncoding('utf8')
    child.stdout.on('data', (chunk) => {
      output += chunk
    })
    await once(child.stdout, 'data')
    const exited = once(child, 'close')
    child.kill(signal)
    const [code] = await exited
    assert.equal(output, 'ready\nclosed\n')
    assert.equal(code, 130)
  })
}

function fakeRun() {
  const proc = Object.assign(new EventEmitter(), { exit: () => {} })
  const run = { proc, closes: 0 }
  run.stop = closeOnInterrupt(
    {
      close: () => {
        run.closes += 1
        return new Promise(() => {})
      },
    },
    /** @type {any} */ (proc),
  )
  return run
}

test('a second hangup during cleanup is ignored, even after the run unwinds', () => {
  const run = fakeRun()
  run.proc.emit('SIGHUP')
  run.stop()
  run.proc.emit('SIGHUP')
  assert.equal(run.closes, 1)
  assert.equal(run.proc.listenerCount('SIGHUP'), 1)
})

test('a run that finished stops listening', () => {
  const run = fakeRun()
  run.stop()
  for (const signal of ['SIGHUP', 'SIGINT', 'SIGTERM']) {
    assert.equal(run.proc.listenerCount(signal), 0)
  }
})
