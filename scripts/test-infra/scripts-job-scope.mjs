#!/usr/bin/env node
// Which tests and lint checks test-scripts.yml's `scripts` job runs for a feature PR. A change
// that stays inside AREAS runs the ones recorded in scripts-job-reads.json as reaching those
// areas, plus the guards whose registered `scans` match them; anything else runs the whole
// suite. A test or check with no record runs in every narrowed plan, and a run that reaches
// more than its record says prints a notice.

import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { trackedFiles } from '../dev/tree-scan-lib.mjs'
import { commandScript } from '../guards/check-registry.mjs'
import { loadRegistry, scannedFiles } from '../guards/registry.mjs'
import { resolveFileSets, runTestBatches } from '../layout/file-sets.mjs'
import { parseManifest, runChecks } from '../lint/run-lint-checks.mjs'

const ROOT = path.resolve(fileURLToPath(new URL('../..', import.meta.url)))
const TRACER = fileURLToPath(new URL('read-trace.cjs', import.meta.url))
export const READS = 'scripts/test-infra/scripts-job-reads.json'

// Adding one means recording again, or nothing is selected for it.
export const AREAS = [
  'docs',
  'infra',
  'lib/bossalib',
  'lib/bossanova-kit',
  'lib/web-helpers',
  'plugins',
  'proto',
  'services/boss',
  'services/bossd',
  'services/bosso',
  'services/docs',
  'services/macos',
  'services/marketing',
  'services/mcp',
  'services/mcp-gateway',
  'services/web',
]

// The areas a change stays inside, or [] for the whole suite.
export function narrowedAreas(files) {
  const areas = new Set()
  for (const file of files.filter(Boolean)) {
    const area = AREAS.find((candidate) => file.startsWith(`${candidate}/`))
    if (!area) return []
    areas.add(area)
  }
  return [...areas].sort()
}

function everything(repoRoot) {
  const manifest = path.join(repoRoot, 'scripts/lint/lint-checks.txt')
  const checks = parseManifest(fs.readFileSync(manifest, 'utf8'), {
    scriptsDir: path.join(repoRoot, 'scripts'),
    rootDir: repoRoot,
  }).map((check) => {
    const script = path.relative(repoRoot, path.resolve(check.cwd, check.argv[0]))
    return { ...check, key: `lint:${[script, ...check.argv.slice(1)].join(' ')}` }
  })
  return { tests: resolveFileSets(repoRoot).test, checks }
}

// A recording misses names-only listings and files handed to a Go scanner on stdin. A guard
// declares its inputs, so those count too: its lint check, or its proof when it has none.
async function declaredReaders(repoRoot, areas, checks) {
  const { records, errors } = await loadRegistry(repoRoot)
  if (errors.length) throw new Error(errors.join('\n'))
  const tracked = trackedFiles(repoRoot).filter((file) =>
    areas.some((area) => file.startsWith(`${area}/`)),
  )
  const linted = new Set(checks.map((check) => check.key.slice('lint:'.length).split(' ')[0]))
  return new Set(
    records
      .filter(
        (record) =>
          record.wiring.ci?.workflow === 'test-scripts.yml' &&
          scannedFiles(repoRoot, record.scans, { tracked }).length > 0,
      )
      .map((record) => {
        const script = commandScript(record.command)
        return linted.has(script) ? `lint:${script}` : record.proof.file
      }),
  )
}

// The palette test builds `boss`, so it follows that module and the ones it replaces locally.
// No areas means the whole suite.
export function needsPalette(areas) {
  const goMod = fs.readFileSync(path.join(ROOT, 'services/boss/go.mod'), 'utf8')
  const built = [
    'services/boss',
    ...[...goMod.matchAll(/=>\s+\.\.\/\.\.\/(\S+)/g)].map((m) => m[1]),
  ]
  return !areas.length || areas.some((area) => built.includes(area))
}

/**
 * @param {string[]} areas
 * @param {{ repoRoot?: string, reads?: Record<string, string> }} [options]
 */
export async function planAreas(areas, { repoRoot = ROOT, reads } = {}) {
  const unknown = areas.filter((area) => !AREAS.includes(area))
  if (unknown.length) throw new Error(`unknown area: ${unknown.join(' ')}`)
  const records = reads ?? JSON.parse(fs.readFileSync(path.join(repoRoot, READS), 'utf8'))
  const { tests, checks } = everything(repoRoot)
  const declared = await declaredReaders(repoRoot, areas, checks)
  const reaches = (key) =>
    declared.has(key.split(' ')[0]) ||
    records[key] === undefined ||
    records[key].split(' ').some((item) => areas.includes(item))
  return { tests: tests.filter(reaches), checks: checks.filter((c) => reaches(c.key)) }
}

// Every process started from here on records what it reaches.
function startRecording() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'script-reads-'))
  Object.assign(process.env, {
    SCRIPT_READS_DIR: dir,
    SCRIPT_READS_ROOT: ROOT,
    SCRIPT_READS_AREAS: AREAS.join(' '),
    NODE_OPTIONS: [process.env.NODE_OPTIONS, `--require ${JSON.stringify(TRACER)}`]
      .filter(Boolean)
      .join(' '),
  })
  return dir
}

export function observedReads(dir) {
  const observed = new Map()
  for (const file of fs.readdirSync(dir)) {
    for (const line of fs.readFileSync(path.join(dir, file), 'utf8').split('\n')) {
      const [key, item] = line.split('\t')
      if (item) observed.set(key, (observed.get(key) ?? new Set()).add(item))
    }
  }
  return observed
}

// Records that claim less than a run reached, which would let a later change skip them.
export function underRecorded(observed, records, keys) {
  return keys.flatMap((key) => {
    if (records[key] === undefined) return []
    const known = records[key].split(' ')
    const missing = [...(observed.get(key) ?? [])].filter((item) => !known.includes(item))
    return missing.length ? [`"${key}": add ${missing.sort().join(' ')}`] : []
  })
}

// Names what the run reached beyond the records, or with `record` rewrites them. A run that
// failed may have stopped early, so it rewrites nothing.
/** @param {string} dir @param {{ record?: boolean, status?: number }} [run] */
function settle(dir, { record = false, status } = {}) {
  const observed = observedReads(dir)
  fs.rmSync(dir, { recursive: true, force: true })
  const { tests, checks } = everything(ROOT)
  const keys = [...tests, ...checks.map((check) => check.key)].sort()
  if (record) {
    if (status !== 0) return
    const lines = keys.map((key) => [key, [...(observed.get(key) ?? [])].sort().join(' ')])
    fs.writeFileSync(
      path.join(ROOT, READS),
      `${JSON.stringify(Object.fromEntries(lines), null, 2)}\n`,
    )
    return
  }
  const records = JSON.parse(fs.readFileSync(path.join(ROOT, READS), 'utf8'))
  const unlisted = keys.filter((key) => records[key] === undefined)
  if (unlisted.length) {
    console.log(`::notice::No record, so every narrowed run includes: ${unlisted.join(', ')}`)
  }
  const behind = underRecorded(observed, records, keys)
  if (behind.length) {
    console.log(
      `::notice::${READS} is behind: ${behind.join('; ')}. Add those items, or run: node scripts/test-infra/scripts-job-scope.mjs exec --record -- make lint-scripts test-scripts`,
    )
  }
}

async function main() {
  const { values, positionals } = parseArgs({
    strict: true,
    allowPositionals: true,
    options: { record: { type: 'boolean', default: false } },
  })
  const [verb, ...rest] = positionals
  if (verb === 'plan') {
    // Changed paths on stdin. Empty `areas` means the whole suite, whatever follows.
    const areas = narrowedAreas(fs.readFileSync(0, 'utf8').split('\n'))
    console.log(`areas=${areas.join(' ')}\npalette=${needsPalette(areas)}`)
  } else if (verb === 'run' && rest.length) {
    const { tests, checks } = await planAreas(rest)
    console.log(`Running ${tests.length} test files and ${checks.length} lint checks.`)
    const dir = startRecording()
    const { exitCode } = await runChecks(checks)
    const testStatus = runTestBatches(ROOT, tests)
    // The real-tree gates `make -C scripts test` ends with. No record selects them.
    const gates = spawnSync('make', ['--no-print-directory', '-C', 'scripts', 'test-gates'], {
      stdio: 'inherit',
      cwd: ROOT,
    })
    process.exitCode = testStatus || exitCode || (gates.status ?? 1)
    settle(dir)
  } else if (verb === 'exec' && rest.length) {
    const dir = startRecording()
    const { status } = spawnSync(rest[0], rest.slice(1), { stdio: 'inherit', cwd: ROOT })
    process.exitCode = status ?? 1
    settle(dir, { record: values.record, status: process.exitCode })
  } else {
    throw new Error('usage: scripts-job-scope.mjs plan < paths | run <area>... | exec -- <command>')
  }
}

if (isMainModule(import.meta.url)) await main()
