#!/usr/bin/env node

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import {
  classifyLines,
  keyColumn,
  keyValue,
  listWorkflowFiles,
  nestedUnder,
  structuralLines,
} from '../dev/workflow-yaml-lib.mjs'

// Darwin release binaries ship signed and notarized, or the release fails. macOS pins a user's
// privacy grants to the Developer ID signature, so v1.209.0's ad-hoc-signed bossd wedged a host:
// its signing job skipped every step behind a "secrets configured" output, and the release job
// fell back to the unsigned artifacts with a warning.
//
// The signing job is the one that uploads a `binaries-darwin-*-signed` artifact. None of its steps
// may carry `if:` or `continue-on-error:`, and no other line of any workflow may name an unsigned
// `binaries-darwin-*` artifact.

const DARWIN_ARTIFACT = /binaries-darwin-(?:\$\{\{[^}]*\}\}|[^\s'"/${}])*/g
const isSigned = (name) => name.endsWith('-signed')

// The job keys and line spans of one workflow, with the steps of each job.
function readJobs(lines) {
  const jobsAt = lines.findIndex((e) => e.indent === 0 && keyValue(e.text)?.key === 'jobs')
  if (jobsAt === -1) return []
  const body = nestedUnder(lines, jobsAt, 0)
  if (body.length === 0) return []
  const jobIndent = lines[body[0]].indent
  const starts = body.filter((i) => lines[i].indent === jobIndent)
  return starts.map((start) => {
    const nested = nestedUnder(lines, start, jobIndent)
    const keyIndent = Math.min(...nested.map((i) => lines[i].indent))
    const keys = new Map()
    let stepsAt = -1
    for (const i of nested) {
      if (lines[i].indent !== keyIndent || lines[i].text.startsWith('-')) continue
      const kv = keyValue(lines[i].text)
      if (!kv) continue
      keys.set(kv.key, { value: kv.value, line: lines[i].line })
      if (kv.key === 'steps') stepsAt = i
    }
    const last = nested.length > 0 ? lines[nested.at(-1)].line : lines[start].line
    return {
      job: keyValue(lines[start].text)?.key ?? '',
      from: lines[start].line,
      to: last,
      keys,
      steps: stepsAt === -1 ? [] : readSteps(lines, stepsAt),
    }
  })
}

// Each step's own keys (with lines) and every value nested anywhere under it.
function readSteps(lines, stepsAt) {
  const stepsIndent = lines[stepsAt].indent
  const items = []
  for (let i = stepsAt + 1; i < lines.length; i++) {
    const { indent, text } = lines[i]
    if (indent < stepsIndent || (indent === stepsIndent && !text.startsWith('-'))) break
    if (text.startsWith('-')) items.push(i)
  }
  const itemIndent = items.length > 0 ? lines[items[0]].indent : -1
  return items
    .filter((i) => lines[i].indent === itemIndent)
    .map((i) => {
      const column = keyColumn(lines[i])
      const own = []
      const values = []
      for (const j of [i, ...nestedUnder(lines, i, lines[i].indent)]) {
        const kv = keyValue(lines[j].text)
        if (!kv) continue
        values.push(kv)
        if (j === i || lines[j].indent === column) own.push({ ...kv, line: lines[j].line })
      }
      return { own, values }
    })
}

const uploadsSignedDarwin = (step) =>
  step.values.some((kv) => kv.key === 'uses' && kv.value.startsWith('actions/upload-artifact')) &&
  step.values.some(
    (kv) => kv.key === 'name' && kv.value.startsWith('binaries-darwin-') && isSigned(kv.value),
  )

/**
 * Signing-job and unsigned-artifact violations in one workflow.
 *
 * @param {string} contents Whole workflow file text.
 * @returns {{signingJobs: string[], offenders: {line: number, rule: string, text: string}[]}}
 */
export function findReleaseSigningViolations(contents) {
  const jobs = readJobs(structuralLines(contents))
  const signing = jobs.filter((job) => job.steps.some(uploadsSignedDarwin))
  const offenders = []

  for (const job of signing) {
    const jobContinue = job.keys.get('continue-on-error')
    if (jobContinue) {
      offenders.push({
        line: jobContinue.line,
        rule: 'conditional-signing',
        text: `job \`${job.job}\` sets continue-on-error`,
      })
    }
    for (const step of job.steps) {
      for (const kv of step.own) {
        if (kv.key !== 'if' && kv.key !== 'continue-on-error') continue
        offenders.push({
          line: kv.line,
          rule: 'conditional-signing',
          text: `job \`${job.job}\` step sets ${kv.key}: ${kv.value}`,
        })
      }
    }
  }

  const inSigningJob = (line) => signing.some((job) => line >= job.from && line <= job.to)
  for (const entry of classifyLines(contents)) {
    if (entry.kind === 'blank' || entry.kind === 'comment' || inSigningJob(entry.line)) continue
    const text = entry.kind === 'structural' ? entry.text : entry.raw
    if (entry.kind === 'scalar' && text.trimStart().startsWith('#')) continue
    for (const match of text.matchAll(DARWIN_ARTIFACT)) {
      if (isSigned(match[0])) continue
      offenders.push({ line: entry.line, rule: 'unsigned-darwin-artifact', text: text.trim() })
    }
  }

  return { signingJobs: signing.map((job) => job.job), offenders }
}

/**
 * Scan every workflow file.
 *
 * @param {string} repoRoot Absolute repository root.
 * @param {{fs?: typeof fs}} [deps] Injected filesystem.
 */
export function findReleaseSigningViolationsInRepo(repoRoot, { fs: fsImpl = fs } = {}) {
  const files = listWorkflowFiles(repoRoot, { fs: fsImpl })
  const signingJobs = []
  const offenders = []
  for (const relative of files) {
    const text = fsImpl.readFileSync(path.join(repoRoot, ...relative.split('/')), 'utf8')
    const result = findReleaseSigningViolations(text)
    signingJobs.push(...result.signingJobs.map((job) => `${relative}#${job}`))
    offenders.push(...result.offenders.map((o) => ({ ...o, file: relative })))
  }
  return { files, signingJobs, offenders }
}

export function renderVerdict({ files, signingJobs, offenders }) {
  if (signingJobs.length === 0) {
    return {
      ok: false,
      text:
        `No job uploads a binaries-darwin-*-signed artifact (${files.length} workflow files ` +
        'read): the signing job this guard protects is missing or renamed.',
    }
  }
  if (offenders.length > 0) {
    return {
      ok: false,
      text: [
        'Darwin release binaries could ship unsigned:',
        ...offenders.map((o) => `  - ${o.file}:${o.line} (${o.rule}) ${o.text}`),
        '',
        'Fail the signing job when a secret is missing instead of skipping its steps, and',
        'publish darwin binaries only from the binaries-darwin-*-signed artifacts.',
      ].join('\n'),
    }
  }
  return {
    ok: true,
    text: `Darwin release binaries come only from ${signingJobs.join(', ')}, which never skips a step.`,
  }
}

function main() {
  parseArgs({ options: {}, strict: true, allowPositionals: false })
  const repoRoot = path.join(path.dirname(fileURLToPath(import.meta.url)), '../..')
  const verdict = renderVerdict(findReleaseSigningViolationsInRepo(repoRoot))
  if (!verdict.ok) {
    console.error(verdict.text)
    process.exit(1)
  }
  console.log(verdict.text)
}

if (isMainModule(import.meta.url)) main()
