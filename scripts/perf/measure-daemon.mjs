#!/usr/bin/env node
// Measure what a daemon crash loses and how much memory bossd and the TUI use, on isolated
// control-boss stacks. Needs `make build plugins`; see docs/testing/daemon-measurements.md.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { buildRelease } from './measure-build.mjs'
import { footprintAt, footprintTable } from './measure-footprint.mjs'
import { measureRecovery, recoveryTable, RECOVERY_PHASES } from './measure-recovery.mjs'
import { PerfStack } from './perf-stack.mjs'

const ROOT = path.resolve(import.meta.dirname, '../..')

const USAGE = `usage: measure-daemon.mjs build
       measure-daemon.mjs recovery --out <dir> [--phases ${RECOVERY_PHASES.join(',')}]
         [--trials 100] [--clean-trials 20] [--creation-trials 24] [--archive-trials 21]
         [--merge-trials 9] [--landed-trials 3] [--supervised-trials 5]
       measure-daemon.mjs footprint --out <dir> [--counts 0,10,50,200] [--window-seconds 60]
         [--settle-seconds 60] [--interval-seconds 5] [--latency-samples 20]
         [--profile-seconds 20]`

const OPTIONS = /** @type {const} */ ({
  out: { type: 'string' },
  phases: { type: 'string', default: RECOVERY_PHASES.join(',') },
  trials: { type: 'string', default: '100' },
  'clean-trials': { type: 'string', default: '20' },
  'creation-trials': { type: 'string', default: '24' },
  'archive-trials': { type: 'string', default: '21' },
  'merge-trials': { type: 'string', default: '9' },
  'landed-trials': { type: 'string', default: '3' },
  'supervised-trials': { type: 'string', default: '5' },
  counts: { type: 'string', default: '0,10,50,200' },
  'window-seconds': { type: 'string', default: '60' },
  'settle-seconds': { type: 'string', default: '60' },
  'interval-seconds': { type: 'string', default: '5' },
  'latency-samples': { type: 'string', default: '20' },
  'profile-seconds': { type: 'string', default: '20' },
  help: { type: 'boolean', short: 'h', default: false },
})

function count(values, name) {
  const value = Number(values[name])
  if (!Number.isInteger(value) || value < 0) throw new Error(`--${name} must be a whole number`)
  return value
}

export function parseCommand(argv) {
  const parsed = parseArgs({ args: argv, options: OPTIONS, allowPositionals: true })
  const values = /** @type {Record<string, any>} */ (parsed.values)
  if (values.help) return { help: true }
  const [command, ...rest] = parsed.positionals
  if (!['build', 'recovery', 'footprint'].includes(command) || rest.length) {
    throw new Error('expected one command: build, recovery or footprint')
  }
  if (command === 'build') return { command }
  if (!values.out) throw new Error('--out is required')
  if (command === 'footprint') {
    const counts = values.counts.split(',').map(Number)
    if (!counts.every((value) => Number.isInteger(value) && value >= 0)) {
      throw new Error('--counts must be whole numbers')
    }
    return {
      command,
      out: path.resolve(values.out),
      counts,
      windowSeconds: count(values, 'window-seconds'),
      settleSeconds: count(values, 'settle-seconds'),
      intervalSeconds: count(values, 'interval-seconds'),
      latencySamples: count(values, 'latency-samples'),
      profileSeconds: count(values, 'profile-seconds'),
    }
  }
  return {
    command,
    out: path.resolve(values.out),
    phases: values.phases.split(',').filter(Boolean),
    trials: count(values, 'trials'),
    cleanTrials: count(values, 'clean-trials'),
    creationTrials: count(values, 'creation-trials'),
    archiveTrials: count(values, 'archive-trials'),
    mergeTrials: count(values, 'merge-trials'),
    landedTrials: count(values, 'landed-trials'),
    supervisedTrials: count(values, 'supervised-trials'),
  }
}

function tool(command, args) {
  try {
    return execFileSync(command, args, { cwd: ROOT, encoding: 'utf8' }).trim()
  } catch {
    return null
  }
}

// The build settings of a measured binary, so a debug or race build is visible in the record.
function buildSettings(name) {
  const file = path.join(ROOT, 'bin', name)
  const info = tool('go', ['version', '-m', file])
  if (!info) return null
  const settings = info
    .split('\n')
    .map((line) => line.trim().split(/\s+/))
    .filter(([kind]) => kind === 'build')
    .map(([, setting]) => setting)
    .filter((setting) => /^(-race|-tags|-ldflags|CGO_ENABLED|-trimpath|-gcflags)/.test(setting))
  return { go: info.split('\n')[0].split(': ')[1], settings, bytes: fs.statSync(file).size }
}

function conditions() {
  return {
    date: new Date().toISOString(),
    commit: tool('git', ['rev-parse', 'HEAD']),
    modifiedFiles: tool('git', ['status', '--porcelain'])?.split('\n').filter(Boolean) ?? null,
    machine: {
      cpu: os.cpus()[0]?.model,
      cores: os.cpus().length,
      memoryBytes: os.totalmem(),
      platform: process.platform,
      release: os.release(),
    },
    tmux: tool('tmux', ['-V']),
    node: process.version,
    binaries: { bossd: buildSettings('bossd'), boss: buildSettings('boss') },
    loadAverage: os.loadavg(),
  }
}

/**
 * Close the stack and exit when `proc` is interrupted or its terminal goes away. The returned
 * function stops listening, unless a close is already under way.
 */
export function closeOnInterrupt(stack, proc = process) {
  let closing = false
  const interrupted = () => {
    if (closing) return
    closing = true
    stack.close().finally(() => proc.exit(130))
  }
  // A closing terminal can hang up more than once, so the hangup listener stays. A second SIGINT
  // or SIGTERM still forces the exit.
  proc.on('SIGHUP', interrupted)
  proc.once('SIGINT', interrupted)
  proc.once('SIGTERM', interrupted)
  return () => {
    if (closing) return
    for (const signal of ['SIGHUP', 'SIGINT', 'SIGTERM']) proc.off(signal, interrupted)
  }
}

/** Run `use` on a fresh stack and always clean it up, also when interrupted. */
async function withStack(use, log) {
  const stack = await PerfStack.up(ROOT)
  log(`stack ${stack.runId} up`)
  const stopListening = closeOnInterrupt(stack)
  const { stateDir, socketDir } = stack.state
  try {
    return await use(stack)
  } finally {
    stopListening()
    // A failed cleanup must not hide the failure that led here.
    await stack.close().catch((err) => log(err.message))
    log(
      `stack ${stack.runId} cleaned up (state dir ${fs.existsSync(stateDir) ? 'LEFT' : 'gone'}, ` +
        `socket dir ${fs.existsSync(socketDir) ? 'LEFT' : 'gone'})`,
    )
  }
}

export async function main(argv, { log = (line) => process.stderr.write(`${line}\n`) } = {}) {
  let options
  try {
    options = parseCommand(argv)
  } catch (err) {
    process.stderr.write(`${err.message}\n${USAGE}\n`)
    return 2
  }
  if (options.help) {
    process.stdout.write(`${USAGE}\n`)
    return 0
  }
  if (options.command === 'build') {
    buildRelease(ROOT, { commit: tool('git', ['rev-parse', '--short', 'HEAD']), log })
    return 0
  }
  fs.mkdirSync(options.out, { recursive: true })
  const start = conditions()
  const stamp = start.date.replaceAll(/[:.]/g, '-')
  const file = path.join(options.out, `${options.command}-${process.platform}-${stamp}.json`)
  const save = (results) => {
    const report = {
      command: options.command,
      options,
      conditions: { ...start, loadAverageAtEnd: os.loadavg() },
      results,
    }
    fs.writeFileSync(file, `${JSON.stringify(report, null, 2)}\n`)
  }
  if (options.command === 'footprint') {
    const results = []
    for (const sessions of options.counts) {
      results.push(await withStack((stack) => footprintAt(stack, sessions, options, log), log))
      save(results)
    }
    process.stdout.write(`${footprintTable(results)}\n${file}\n`)
    return 0
  }
  const results = await measureRecovery((use) => withStack(use, log), options, log, save)
  process.stdout.write(`${recoveryTable(results)}\n${file}\n`)
  return 0
}

if (isMainModule(import.meta.url)) {
  // After a hangup nothing reads these; a failed write must not end the cleanup.
  process.stdout.on('error', () => {})
  process.stderr.on('error', () => {})
  process.exitCode = await main(process.argv.slice(2))
}
