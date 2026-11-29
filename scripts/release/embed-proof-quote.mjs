#!/usr/bin/env node

import { createHash } from 'node:crypto'
import { readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { proofQuote } from '../../skills-toolbox/verify/verify-proof-quote.mjs'
import { region } from '../test-infra/gate-region-lib.mjs'

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')

export const BEGIN_MARKER =
  '// BEGIN generated proof-quote: node scripts/release/embed-proof-quote.mjs (source: skills-toolbox/verify/verify-proof-quote.mjs)'
export const END_MARKER = '// END generated proof-quote'

export const DEFAULT_TARGETS = Object.freeze([
  'infra/modules/cf-user-uploads/worker.mjs',
  'infra/modules/cf-proof-host/worker.mjs',
])

/**
 * Build the served script text and its 12-hex-char content hash from `proofQuote`,
 * matching the wrapper format used by `skills-toolbox/verify/verify-proof-player.mjs`.
 *
 * @returns {{ script: string, version: string }}
 */
export function buildProofQuote() {
  const script = `;(${proofQuote.toString()})(document)\n`
  const version = createHash('sha256').update(script).digest('hex').slice(0, 12)
  return { script, version }
}

/**
 * Render the generated region block that is embedded into each proof-host Worker.
 *
 * @param {{ script: string, version: string }} [artifact]
 * @returns {string}
 */
export function renderRegion(artifact = buildProofQuote()) {
  return [
    BEGIN_MARKER,
    `export const PROOF_QUOTE_VERSION = '${artifact.version}'`,
    `export const PROOF_QUOTE_SCRIPT =\n  ${JSON.stringify(artifact.script)}`,
    END_MARKER,
  ].join('\n')
}

/**
 * Return `source` with the marked proof-quote region replaced by `rendered`.
 * Fails closed when either marker is missing or out of order.
 *
 * @param {string} source
 * @param {string} rendered
 * @param {string} label
 * @returns {string}
 */
export function rewriteWorkerSource(source, rendered, label) {
  const existing = region(source, BEGIN_MARKER, END_MARKER, label)
  return source.replace(existing + END_MARKER, () => rendered)
}

/**
 * Check or update the marked proof-quote region in each target file.
 *
 * @param {string[]} argv
 * @param {{ stdout?: NodeJS.WritableStream, stderr?: NodeJS.WritableStream }} [io]
 * @returns {number}
 */
export function runCli(argv, io = {}) {
  const stdout = io.stdout ?? process.stdout
  const stderr = io.stderr ?? process.stderr

  const { values } = parseArgs({
    args: argv,
    options: {
      check: { type: 'boolean', default: false },
      file: { type: 'string', multiple: true },
    },
    strict: true,
    allowPositionals: false,
  })

  const checkOnly = Boolean(values.check)
  const rawFiles = Array.isArray(values.file) ? values.file : []
  const targets =
    rawFiles.length > 0
      ? rawFiles.map((filePath) => ({
          absPath: path.resolve(filePath),
          label: filePath,
        }))
      : DEFAULT_TARGETS.map((relPath) => ({
          absPath: path.join(REPO_ROOT, relPath),
          label: relPath,
        }))

  const rendered = renderRegion()
  /** @type {string[]} */
  const stale = []

  for (const target of targets) {
    const current = readFileSync(target.absPath, 'utf8')
    const next = rewriteWorkerSource(current, rendered, target.label)
    if (next === current) continue
    if (checkOnly) {
      stale.push(target.label)
    } else {
      writeFileSync(target.absPath, next, 'utf8')
      stdout.write(`updated ${target.label}\n`)
    }
  }

  if (checkOnly && stale.length > 0) {
    stderr.write(
      `proof-quote region is stale in:\n${stale.map((label) => `  - ${label}`).join('\n')}\n` +
        'Run: node scripts/release/embed-proof-quote.mjs\n',
    )
    return 1
  }

  return 0
}

if (isMainModule(import.meta.url)) {
  try {
    process.exitCode = runCli(process.argv.slice(2))
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err)
    process.stderr.write(`${message}\n`)
    process.exitCode = 1
  }
}
