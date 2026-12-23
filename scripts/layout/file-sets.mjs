import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawnSync } from 'node:child_process'
import { parseArgs } from 'node:util'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'

export const SCRIPT_TREES = ['scripts', 'skills-toolbox']

// Most script tests wait on subprocesses and timers, not the CPU, so node's default of one
// file per spare core left CI's 2 vCPU runner running files serially. Six files at once
// measured 305 s against 557 s there; larger machines keep node's default.
export function testConcurrency(parallelism = os.availableParallelism()) {
  return Math.max(parallelism - 1, 6)
}

export function isFixturePath(file) {
  return (
    file
      .split('/')
      .some((part) => ['fixtures', 'testdata', 'assets', 'node_modules', '.git'].includes(part)) ||
    file.includes('skill-parity/baseline/')
  )
}

function walk(root, directory) {
  if (!fs.existsSync(path.join(root, directory))) return []
  return fs.readdirSync(path.join(root, directory), { withFileTypes: true }).flatMap((entry) => {
    const file = `${directory}/${entry.name}`
    if (isFixturePath(file)) return []
    if (entry.isDirectory()) return walk(root, file)
    return entry.isFile() ? [file] : []
  })
}

/** One recursive selection for the test, formatting and syntax runners. */
export function resolveFileSets(repoRoot) {
  const trees = SCRIPT_TREES.flatMap((tree) => walk(repoRoot, tree))
  const skills = '.claude/skills'
  const gates = fs.existsSync(path.join(repoRoot, skills))
    ? fs
        .readdirSync(path.join(repoRoot, skills))
        .flatMap((skill) => walk(repoRoot, `${skills}/${skill}/gate`))
    : []
  const verify = [
    ...walk(repoRoot, `${skills}/verify/bin`),
    ...walk(repoRoot, `${skills}/verify/lib`),
  ]
  const script = (file) => /\.(?:cjs|mjs)$/.test(file)
  const syntax = [
    ...new Set([
      ...trees.filter(script),
      ...gates.filter(script),
      ...verify.filter((file) => script(file) || file.startsWith(`${skills}/verify/bin/`)),
    ]),
  ].sort()
  return {
    test: [...trees, ...verify].filter((file) => file.endsWith('.test.mjs')).sort(),
    format: syntax,
    syntax,
  }
}

function main() {
  const { values, positionals } = parseArgs({
    strict: true,
    allowPositionals: true,
    options: {
      root: { type: 'string', default: process.cwd() },
      list: { type: 'boolean', default: false },
    },
  })
  const action = positionals[0]
  if (!['test', 'format', 'syntax'].includes(action) || positionals.length !== 1)
    throw new Error('usage: file-sets.mjs test|format|syntax [--root path] [--list]')
  const files = resolveFileSets(values.root)[action]
  if (!files.length) throw new Error(`${action}: no script files selected`)
  if (values.list) {
    console.log(JSON.stringify(files))
    return
  }
  if (action === 'syntax')
    throw new Error('syntax is a file-list only action; use lint-scripts.mjs to check syntax')
  const prettier = path.join(values.root, 'node_modules/prettier/bin/prettier.cjs')
  process.exitCode =
    action === 'test'
      ? runTestBatches(values.root, files)
      : run(values.root, [prettier, '--write'], files)
}

/** Runs `node <args> <files>` and returns its exit status. */
function run(root, args, files) {
  const result = spawnSync(process.execPath, [...args, ...files], { cwd: root, stdio: 'inherit' })
  if (result.error) throw result.error
  return result.status ?? 1
}

/** Preserves the existing suite boundaries: tests in the two trees share temporary repository
 * fixtures and must not race each other across tree roots. Stops at the first failing tree. */
export function runTestBatches(root, files) {
  const reporter = /(?:^|\s)--test-reporter(?:=|\s|$)/.test(process.env.NODE_OPTIONS || '')
    ? []
    : ['--test-reporter=tap']
  for (const tree of [...SCRIPT_TREES, '.claude/skills/verify']) {
    const batch = files.filter((file) => file.startsWith(`${tree}/`))
    if (!batch.length) continue
    const status = run(
      root,
      ['--test', `--test-concurrency=${testConcurrency()}`, ...reporter],
      batch,
    )
    if (status !== 0) return status
  }
  return 0
}

if (isMainModule(import.meta.url)) main()
