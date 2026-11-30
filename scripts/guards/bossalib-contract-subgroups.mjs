#!/usr/bin/env node
// guard-id: bossalib-contract-subgroups
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { trackedFiles } from '../dev/tree-scan-lib.mjs'
import { scannedFiles } from './registry.mjs'
import record from './registry/bossalib-contract-subgroups.mjs'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const CONTRACT_PREFIX = 'lib/bossalib/contract/'
const ALLOWED_SUBGROUPS = new Set(['cloud', 'daemon', 'plugin'])

/**
 * Find Go packages under lib/bossalib/contract/ placed outside cloud/, daemon/, or plugin/.
 *
 * @param {string[]} files
 * @returns {string[]}
 */
export function findContractSubgroupViolations(files) {
  /** @type {Set<string>} */
  const offenders = new Set()
  for (const file of files) {
    if (!file.startsWith(CONTRACT_PREFIX) || !file.endsWith('.go')) continue
    const rel = file.slice(CONTRACT_PREFIX.length)
    const parts = rel.split('/')
    if (parts.length < 2 || !ALLOWED_SUBGROUPS.has(parts[0])) {
      offenders.add(path.posix.dirname(file))
    }
  }
  return [...offenders]
    .sort()
    .map(
      (pkgDir) =>
        `${pkgDir}: Go package under ${CONTRACT_PREFIX} must live inside cloud/, daemon/, or plugin/`,
    )
}

/**
 * Check tracked Go files under lib/bossalib/contract/ in the given repository root.
 *
 * @param {{root?: string}} [options]
 * @returns {{filesScanned: number, violations: string[]}}
 */
export function checkBossalibContractSubgroups({ root = ROOT } = {}) {
  const files = scannedFiles(root, record.scans, { tracked: trackedFiles(root) })
  return { filesScanned: files.length, violations: findContractSubgroupViolations(files) }
}

if (isMainModule(import.meta.url)) {
  const { values } = parseArgs({
    options: { root: { type: 'string', default: ROOT } },
    allowPositionals: false,
    strict: true,
  })
  const { filesScanned, violations } = checkBossalibContractSubgroups({
    root: path.resolve(values.root),
  })
  for (const violation of violations) console.error(violation)
  if (!violations.length) {
    console.log(`Bossalib contract subgroups OK (${filesScanned} files scanned)`)
  }
  process.exitCode = violations.length ? 1 : 0
}
