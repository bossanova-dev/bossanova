#!/usr/bin/env node
import { tempDir } from '../test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import * as fs from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'

import { reportOwnerJudged } from './owner-judged-folders.mjs'

const KIB_PER_GIB = 1024 ** 2
const fixture = (t) => fs.realpathSync(tempDir('owner-judged-folders-', t))

function make(...parts) {
  const dir = join(...parts)
  fs.mkdirSync(dir, { recursive: true })
  return dir
}

// `sizes` maps a folder to the GiB du reports for it; anything else it sizes is empty.
function report(home, sizes, { env = {}, os = 'darwin' } = {}) {
  const lines = []
  const exec = (command, args) => {
    assert.equal(command, 'du')
    return `${(sizes[args.at(-1)] ?? 0) * KIB_PER_GIB}\t${args.at(-1)}\n`
  }
  reportOwnerJudged({ env, home, os, exec, write: (line) => lines.push(line) })
  return lines
}

test('reports folders of 5 GiB or more and removes nothing', (t) => {
  const home = fixture(t)
  const hugging = make(home, '.cache', 'huggingface', 'hub')
  const ollama = make(home, '.ollama', 'models')
  const avds = make(home, '.android', 'avd')
  const simulators = make(home, 'Library', 'Developer', 'CoreSimulator', 'Devices')
  const sizes = { [hugging]: 5, [ollama]: 4, [avds]: 12, [simulators]: 28 }

  const lines = report(home, sizes)
  assert.equal(lines.length, 3)
  assert.match(lines[0], new RegExp(`^hugging face models: kept ${hugging} \\(5\\.00 GiB\\)`))
  assert.match(lines[1], new RegExp(`^android emulators: kept ${avds} \\(12\\.00 GiB\\)`))
  assert.match(lines[2], new RegExp(`^ios simulators: kept ${simulators} \\(28\\.00 GiB\\)`))
  assert.match(lines[2], /xcrun simctl delete <device>/)
  assert.equal(report(home, sizes, { os: 'linux' }).length, 2, 'no iOS simulators off macOS')
  for (const dir of [hugging, ollama, avds, simulators]) assert.equal(fs.existsSync(dir), true)
})

test('follows each tool to the folder its environment names', (t) => {
  const home = fixture(t)
  const hub = make(home, 'a')
  const hfHome = make(home, 'b', 'hub')
  const xdg = make(home, 'c', 'huggingface', 'hub')
  const ollama = make(home, 'd')
  const sizes = { [hub]: 9, [hfHome]: 9, [xdg]: 9, [ollama]: 9 }
  const env = {
    HF_HUB_CACHE: hub,
    HF_HOME: join(home, 'b'),
    XDG_CACHE_HOME: join(home, 'c'),
    OLLAMA_MODELS: ollama,
  }
  const kept = (override) =>
    report(home, sizes, { env: override }).map((line) => / kept (\S+)/.exec(line)?.[1])

  assert.deepEqual(kept(env), [hub, ollama])
  assert.deepEqual(kept({ ...env, HF_HUB_CACHE: '' }), [hfHome, ollama])
  assert.deepEqual(kept({ ...env, HF_HUB_CACHE: '', HF_HOME: '' }), [xdg, ollama])
})

test('sizes the folder a link points at, and tolerates a partial or missing du', (t) => {
  const home = fixture(t)
  const disk = make(home, 'disk')
  make(home, '.ollama')
  const models = join(home, '.ollama', 'models')
  fs.symlinkSync(disk, models)
  assert.match(report(home, { [disk]: 7 })[0], new RegExp(`^ollama models: kept ${models} `))

  const lines = []
  const withDu = (exec) =>
    reportOwnerJudged({ env: {}, home, os: 'linux', exec, write: (line) => lines.push(line) })
  withDu(() => {
    throw Object.assign(new Error('spawn du ENOENT'), { code: 'ENOENT' })
  })
  assert.deepEqual(lines, [])
  withDu(() => {
    throw Object.assign(new Error('du: Permission denied'), {
      status: 1,
      stdout: `${8 * KIB_PER_GIB}\t${disk}\n`,
    })
  })
  assert.match(lines[0], /\(8\.00 GiB\)/)
})
