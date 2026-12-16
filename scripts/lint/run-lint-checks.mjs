#!/usr/bin/env node
// Runs the read-only lint checks listed in a manifest (scripts/lint/lint-checks.txt)
// concurrently through a bounded worker pool. Each check's combined stdout/stderr is
// printed as ONE contiguous block labelled with its command, as soon as the check ends,
// and failures are summarised at the end. Exit status is non-zero if any check failed.
//
// Manifest lines: `<node args>` run from the scripts/ directory, or `root: <node args>` run
// from the repo root. Blank lines and `#` comments are ignored. Checks share no ordering, so
// every listed check must be read-only.
//
//   --jobs N / BOSS_LINT_JOBS=N   concurrency bound (default: available CPUs)

import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { parseArgs } from 'node:util'
import { fileURLToPath } from 'node:url'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'

const scriptDirectory = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(scriptDirectory, '../..')
const scriptsRoot = path.join(repoRoot, 'scripts')

/**
 * @typedef {{label: string, argv: string[], cwd: string}} Check
 * @typedef {{check: Check, status: number, signal: string | null, output: string, ms: number}} CheckResult
 */

/**
 * @param {string} text
 * @param {{scriptsDir?: string, rootDir?: string}} [dirs]
 * @returns {Check[]}
 */
export function parseManifest(text, { scriptsDir = scriptsRoot, rootDir = repoRoot } = {}) {
  /** @type {Check[]} */
  const checks = []
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (line === '' || line.startsWith('#')) continue
    const atRoot = line.startsWith('root:')
    const argv = (atRoot ? line.slice('root:'.length) : line).trim().split(/\s+/)
    checks.push({
      label: `${atRoot ? '(repo root) ' : ''}node ${argv.join(' ')}`,
      argv,
      cwd: atRoot ? rootDir : scriptsDir,
    })
  }
  return checks
}

/** @param {Check} check @returns {Promise<CheckResult>} */
function runCheck(check) {
  return new Promise((resolve) => {
    const started = Date.now()
    let output = ''
    const finish = (status, signal, extra = '') =>
      resolve({ check, status, signal, output: output + extra, ms: Date.now() - started })
    const child = spawn(process.execPath, check.argv, {
      cwd: check.cwd,
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    child.stdout.on('data', (chunk) => (output += chunk))
    child.stderr.on('data', (chunk) => (output += chunk))
    child.on('error', (error) => finish(1, null, `spawn error: ${error.message}\n`))
    child.on('close', (code, signal) => finish(code ?? 1, signal))
  })
}

/**
 * @param {Check[]} checks
 * @param {{jobs?: number, write?: (text: string) => void, run?: (check: Check) => Promise<CheckResult>}} [options]
 * @returns {Promise<{failures: CheckResult[], exitCode: number}>}
 */
export async function runChecks(
  checks,
  { jobs = defaultJobs(), write = (t) => process.stdout.write(t), run = runCheck } = {},
) {
  const limit = Math.max(1, Math.floor(jobs))
  /** @type {CheckResult[]} */
  const failures = []
  let next = 0
  const worker = async () => {
    while (next < checks.length) {
      const check = checks[next++]
      const result = await run(check)
      const failed = result.status !== 0 || Boolean(result.signal)
      const how = result.signal ? `signal ${result.signal}` : `exit code ${result.status}`
      const body =
        result.output === '' || result.output.endsWith('\n') ? result.output : `${result.output}\n`
      // One write per block keeps it contiguous.
      write(`==> ${check.label}\n${body}${failed ? `FAILED (${how})\n` : ''}`)
      if (failed) failures.push(result)
    }
  }
  await Promise.all(Array.from({ length: Math.min(limit, checks.length) }, worker))
  if (failures.length > 0) {
    const lines = failures.map(
      (f) => `  ${f.check.label} (${f.signal ? `signal ${f.signal}` : `exit code ${f.status}`})`,
    )
    write(`\n${failures.length} of ${checks.length} lint checks failed:\n${lines.join('\n')}\n`)
  }
  return { failures, exitCode: failures.length > 0 ? 1 : 0 }
}

export function defaultJobs(env = process.env) {
  const fromEnv = Number.parseInt(env.BOSS_LINT_JOBS ?? '', 10)
  return fromEnv > 0 ? fromEnv : os.availableParallelism()
}

if (isMainModule(import.meta.url)) {
  const { values, positionals } = parseArgs({
    options: { jobs: { type: 'string', short: 'j' } },
    allowPositionals: true,
    strict: true,
  })
  const manifest = positionals[0]
  if (!manifest) {
    process.stderr.write('usage: run-lint-checks.mjs [--jobs N] <manifest>\n')
    process.exit(2)
  }
  const jobs = values.jobs === undefined ? defaultJobs() : Number.parseInt(values.jobs, 10)
  if (!(jobs > 0)) {
    process.stderr.write(`invalid --jobs: ${values.jobs}\n`)
    process.exit(2)
  }
  const checks = parseManifest(fs.readFileSync(path.resolve(scriptsRoot, manifest), 'utf8'))
  const { exitCode } = await runChecks(checks, { jobs })
  process.exit(exitCode)
}
