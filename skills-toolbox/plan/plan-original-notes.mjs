#!/usr/bin/env node

import { randomUUID } from 'node:crypto'
import { readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { parseArgs } from 'node:util'

import { isMainModule } from '../main-module.mjs'
import {
  loadSkillConfig,
  markdownH2Heading,
  planDescriptionSections,
  planSectionsForDescriptionMode,
  scanFences,
  validatePlanDescription,
} from '../skill-config.mjs'

const EX_USAGE = 64
const DESCRIPTION_MODES = Object.freeze(['child-plan', 'epic-parent'])

export const RISKS_APPENDED_HEADING = '## Risks'

const USAGE = [
  'Usage:',
  '  plan-original-notes.mjs extract --stored <file> --out-file <file> --receipt <file>',
  '  plan-original-notes.mjs gate --stored <file> --snapshot <file>',
].join('\n')

/**
 * @typedef {{
 *   outcome: 'planned' | 'not-planned',
 *   snapshotEmpty: boolean,
 *   sourceBytes: number,
 *   snapshotBytes: number,
 *   carried: string[],
 *   dropped: string[],
 *   nestedPlanned: boolean,
 * }} SnapshotReceipt
 */

class UsageError extends Error {}

/**
 * @param {string} heading
 * @returns {string}
 */
function headingKey(heading) {
  return String(heading ?? '')
    .replace(/[\s:]+$/, '')
    .replace(/\s+/g, ' ')
    .toLowerCase()
}

/**
 * @param {string} text
 * @returns {{ index: number, start: number, end: number, raw: string }[]}
 */
function lineRecords(text) {
  /** @type {{ index: number, start: number, end: number, raw: string }[]} */
  const records = []
  let start = 0
  let index = 0
  for (;;) {
    const nl = text.indexOf('\n', start)
    if (nl === -1) {
      records.push({ index, start, end: text.length, raw: text.slice(start) })
      break
    }
    const end = nl + 1
    records.push({ index, start, end, raw: text.slice(start, end) })
    start = end
    index += 1
  }
  return records
}

/**
 * @param {object} config
 * @param {string} text
 * @returns {{ mode: string, terminalHeading: string } | null}
 */
function detectPlanned(config, text) {
  for (const mode of DESCRIPTION_MODES) {
    const contractSections = planSectionsForDescriptionMode(config, mode)
    const terminalHeading = contractSections[contractSections.length - 1]?.heading
    if (!terminalHeading) continue
    const validation = validatePlanDescription(config, text, { mode })
    if (validation.version === null) continue
    const sections = planDescriptionSections(config, text, { mode })
    if (sections.some((section) => section.heading === terminalHeading)) {
      return { mode, terminalHeading }
    }
  }
  return null
}

/**
 * @param {object} config
 * @param {string} terminalHeading
 * @returns {{ canonical: Map<string, string>, droppedSet: Set<string> }}
 */
function templateHeadingTable(config, terminalHeading) {
  /** @type {Map<string, string>} */
  const canonical = new Map()
  /** @type {Set<string>} */
  const droppedSet = new Set()
  const terminalKey = headingKey(terminalHeading)
  const register = (heading, drop) => {
    const key = headingKey(heading)
    if (!canonical.has(key)) canonical.set(key, heading)
    if (drop) droppedSet.add(canonical.get(key))
  }
  for (const mode of DESCRIPTION_MODES) {
    const sections = planSectionsForDescriptionMode(config, mode)
    const modeTerminal = sections[sections.length - 1]?.heading
    const modeTerminalKey = modeTerminal ? headingKey(modeTerminal) : null
    for (const section of sections) {
      const key = headingKey(section.heading)
      const isTerminal =
        key === terminalKey || (modeTerminalKey !== null && key === modeTerminalKey)
      register(section.heading, !isTerminal)
    }
  }
  register(RISKS_APPENDED_HEADING, true)
  canonical.set(terminalKey, terminalHeading)
  return { canonical, droppedSet }
}

/**
 * Pure derivation of the reporter-content snapshot and receipt from a stored tracker description.
 * @param {object} config
 * @param {string} stored
 * @returns {{ snapshot: string, receipt: SnapshotReceipt }}
 */
export function deriveSnapshot(config, stored) {
  const text = String(stored ?? '')
  const sourceBytes = Buffer.byteLength(text, 'utf8')
  const detected = detectPlanned(config, text)
  if (!detected) {
    return {
      snapshot: text,
      receipt: {
        outcome: 'not-planned',
        snapshotEmpty: text.trim() === '',
        sourceBytes,
        snapshotBytes: sourceBytes,
        carried: [],
        dropped: [],
        nestedPlanned: false,
      },
    }
  }

  const { terminalHeading } = detected
  const { canonical, droppedSet } = templateHeadingTable(config, terminalHeading)
  const outside = new Set(scanFences(text).lines.map(({ index }) => index))
  const records = lineRecords(text)

  /** @type {{ start: number, end: number, canonicalHeading: string }[]} */
  const headings = []
  for (const record of records) {
    if (!outside.has(record.index)) continue
    const rawHeading = markdownH2Heading(record.raw.replace(/\r?\n$/, ''))
    if (!rawHeading) continue
    const canonicalHeading = canonical.get(headingKey(rawHeading)) ?? rawHeading
    headings.push({ start: record.start, end: record.end, canonicalHeading })
    if (canonicalHeading === terminalHeading) break
  }

  /** @type {string[]} */
  const parts = []
  /** @type {string[]} */
  const carried = []
  /** @type {string[]} */
  const dropped = []

  const firstHeading = headings[0]
  if (firstHeading && firstHeading.start > 0) {
    const preamble = text.slice(0, firstHeading.start)
    if (preamble.trim() !== '') {
      parts.push(preamble)
      carried.push('(preamble)')
    }
  }

  const terminalIndex = headings.length - 1
  for (let i = 0; i < terminalIndex; i += 1) {
    const current = headings[i]
    const next = headings[i + 1]
    if (droppedSet.has(current.canonicalHeading)) {
      dropped.push(current.canonicalHeading)
    } else {
      parts.push(text.slice(current.start, next.start))
      carried.push(current.canonicalHeading)
    }
  }

  const terminal = headings[terminalIndex]
  const innerBody = terminal ? text.slice(terminal.end).replace(/^(?:\r?\n)?/, '') : ''
  parts.push(innerBody)

  const snapshot = parts.join('')
  const snapshotBytes = Buffer.byteLength(snapshot, 'utf8')
  const nestedPlanned = detectPlanned(config, snapshot) !== null

  return {
    snapshot,
    receipt: {
      outcome: 'planned',
      snapshotEmpty: snapshot.trim() === '',
      sourceBytes,
      snapshotBytes,
      carried,
      dropped,
      nestedPlanned,
    },
  }
}

/**
 * @param {Buffer} expected
 * @param {Buffer} actual
 * @returns {number}
 */
function firstDifferingByteOffset(expected, actual) {
  const limit = Math.min(expected.length, actual.length)
  for (let i = 0; i < limit; i += 1) {
    if (expected[i] !== actual[i]) return i
  }
  return expected.length === actual.length ? -1 : limit
}

/**
 * @param {{ path: string, content: Buffer }[]} entries
 */
function writeFilesAtomic(entries) {
  const temps = entries.map(({ path }) =>
    join(dirname(path), `.plan-original-notes-${randomUUID()}.tmp`),
  )
  try {
    for (let i = 0; i < entries.length; i += 1) {
      writeFileSync(temps[i], entries[i].content, { flag: 'wx' })
    }
    for (let i = 0; i < entries.length; i += 1) {
      renameSync(temps[i], entries[i].path)
    }
  } finally {
    for (const temp of temps) {
      rmSync(temp, { force: true })
    }
  }
}

/**
 * @param {string[]} argv
 * @returns {
 *   | { help: true }
 *   | { help: false, verb: 'extract', stored: string, outFile: string, receipt: string }
 *   | { help: false, verb: 'gate', stored: string, snapshot: string }
 * }
 */
function parseCliArgs(argv) {
  let parsed
  try {
    parsed = parseArgs({
      args: argv,
      allowPositionals: true,
      strict: true,
      tokens: true,
      options: {
        stored: { type: 'string' },
        'out-file': { type: 'string' },
        receipt: { type: 'string' },
        snapshot: { type: 'string' },
        help: { type: 'boolean', short: 'h' },
      },
    })
  } catch (error) {
    throw new UsageError(error instanceof Error ? error.message : String(error))
  }

  const { positionals, values, tokens } = parsed
  if (values.help) return { help: true }

  /** @type {Set<string>} */
  const seen = new Set()
  for (const token of tokens) {
    if (token.kind !== 'option') continue
    if (seen.has(token.name)) throw new UsageError(`--${token.name} given more than once`)
    seen.add(token.name)
  }

  if (positionals.length !== 1) {
    throw new UsageError('expected a single subcommand: extract or gate')
  }
  const subcommand = positionals[0]

  /** @param {'stored' | 'out-file' | 'receipt' | 'snapshot'} name */
  const requireString = (name) => {
    const value = values[name]
    if (typeof value !== 'string' || value.trim() === '') {
      throw new UsageError(`--${name} <file> is required`)
    }
    return value
  }

  if (subcommand === 'extract') {
    if (values.snapshot !== undefined) {
      throw new UsageError('--snapshot is not valid for extract')
    }
    return {
      help: false,
      verb: 'extract',
      stored: requireString('stored'),
      outFile: requireString('out-file'),
      receipt: requireString('receipt'),
    }
  }
  if (subcommand === 'gate') {
    if (values['out-file'] !== undefined) {
      throw new UsageError('--out-file is not valid for gate')
    }
    if (values.receipt !== undefined) {
      throw new UsageError('--receipt is not valid for gate')
    }
    return {
      help: false,
      verb: 'gate',
      stored: requireString('stored'),
      snapshot: requireString('snapshot'),
    }
  }
  throw new UsageError(`unknown subcommand "${subcommand}"; expected extract or gate`)
}

/**
 * @param {string[]} argv
 * @returns {number}
 */
function main(argv) {
  let command
  try {
    command = parseCliArgs(argv)
  } catch (error) {
    console.error(`plan-original-notes: ${error instanceof Error ? error.message : String(error)}`)
    console.error(USAGE)
    return EX_USAGE
  }

  if (command.help) {
    console.log(USAGE)
    return 0
  }

  try {
    const config = loadSkillConfig({ cwd: process.cwd() })
    const storedText = readFileSync(command.stored, 'utf8')
    const { snapshot, receipt } = deriveSnapshot(config, storedText)
    const snapshotBuffer = Buffer.from(snapshot, 'utf8')

    if (command.verb === 'extract') {
      const receiptLine = `${JSON.stringify(receipt)}\n`
      writeFilesAtomic([
        { path: command.outFile, content: snapshotBuffer },
        { path: command.receipt, content: Buffer.from(receiptLine, 'utf8') },
      ])
      process.stdout.write(receiptLine)
      return 0
    }

    const actualBuffer = readFileSync(command.snapshot)
    if (!actualBuffer.equals(snapshotBuffer)) {
      const offset = firstDifferingByteOffset(snapshotBuffer, actualBuffer)
      console.error(
        `plan-original-notes: snapshot differs from derived original notes at byte offset ${offset} ` +
          `(expected ${snapshotBuffer.length} bytes, got ${actualBuffer.length} bytes)`,
      )
      return 1
    }
    if (receipt.snapshotEmpty) {
      process.stdout.write('--allow-empty-original\n')
    }
    return 0
  } catch (error) {
    console.error(`plan-original-notes: ${error instanceof Error ? error.message : String(error)}`)
    return 1
  }
}

if (isMainModule(import.meta.url)) {
  process.exitCode = main(process.argv.slice(2))
}
