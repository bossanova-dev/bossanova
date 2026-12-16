#!/usr/bin/env node
// The implementer escalation ladder: which model and effort each build task's implementer runs
// on, run cheap first and escalated on a recorded failure.
//
//   implementer-ladder.mjs pick    --ledger <file> --task <id> --agent <a> --self <m> [--file <path>]... [--raise <reason>]...
//   implementer-ladder.mjs next    --ledger <file> --task <id> --agent <a> --self <m>
//   implementer-ladder.mjs record  --ledger <file> --task <id> --outcome <outcome> [--note <text>]
//   implementer-ladder.mjs section --ledger <file>
//
// `pick` and `next` print the attempt's dispatch spec as JSON and upsert it in the ledger, one JSON
// line per task and step, so a resume converges. A task starts on the routine step unless a path
// it touches matches a configured security or database review area, or the caller raises it with a
// listed reason; nothing lowers a start. A task already in the ledger resumes where it stopped: a
// landed one is printed as is (dispatch nothing), a failed one escalates, an unfinished one
// re-dispatches its step. `next` escalates past a recorded failure to the first later step that
// runs a different model or effort. On Codex a step naming no effort runs at the session's own
// effort, read from its rollout, unless a Codex config sets a subagent default. When no later step
// differs, a task's first failure still gets one retry on the next step; otherwise `next` prints
// `exhausted: true`.
// `section` prints the PR body's `## Implementer routing` section.

import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs'
import { dirname } from 'node:path'
import { parseArgs } from 'node:util'

import { isMainModule } from '../main-module.mjs'
import { loadSkillConfig } from '../skill-config.mjs'
import {
  MODEL_AGENTS,
  codexSubagentDefaults,
  isModelName,
  resolveDispatch,
  sameDispatch,
} from '../skill-models.mjs'
import { reviewAreas } from '../verify/verify-areas.mjs'
import { reviewPolicyFromBlock } from '../verify/verify-review-policy.mjs'

/** @typedef {import('../skill-models.mjs').ModelAgent} ModelAgent */
/** @typedef {{ role: string, effort?: string }} Step */
/**
 * @typedef {{
 *   task: string, step: number, role: string, model: string | null, effort: string | null,
 *   reasons: string[], outcome: string, note?: string,
 * }} Attempt
 */
/** @typedef {{ task: string, exhausted: true, step: number }} Exhausted */

/** @type {readonly Step[]} */
export const LADDER = Object.freeze([
  { role: 'buildImplementer' },
  { role: 'buildImplementerHard' },
  { role: 'buildImplementerHard', effort: 'high' },
])

// What a caller may name to start a task on the hard step.
export const RAISE_REASONS = Object.freeze([
  'cross-package-interface',
  'concurrency',
  'novel-algorithm',
  'underspecified',
])

// The review-area categories whose paths start a task on the hard step.
const FLOOR_CATEGORIES = Object.freeze(['security', 'database'])
const HARD_STEP = 1

export const DISPATCHED = 'dispatched'
// Attempt outcomes: `landed` passed its receipts with its commits in the log; the rest escalate.
export const OUTCOMES = Object.freeze(['landed', 'escalate', 'failed', 'empty'])
const ESCALATING = new Set(['escalate', 'failed', 'empty'])

export const USAGE = `usage: implementer-ladder.mjs pick|next|record|section --ledger <file> [--task <id>] [--agent <${MODEL_AGENTS.join('|')}> --self <model>] [--file <path>]... [--raise <${RAISE_REASONS.join('|')}>]... [--outcome <${OUTCOMES.join('|')}>] [--note <text>]`

class UsageError extends Error {}

/**
 * The floor reasons for `files`: one `review area <label>: <paths>` per configured security or
 * database review area they touch, matched by verify's own path matcher.
 * @param {string[]} files
 * @param {unknown} verifyDefaults
 * @returns {string[]}
 */
export function floorReasons(files, verifyDefaults) {
  const risky = reviewPolicyFromBlock(verifyDefaults).alwaysReview.filter((area) =>
    FLOOR_CATEGORIES.some(
      (category) =>
        area.parkCode === `human-review:${category}` || area.name.toLowerCase() === category,
    ),
  )
  return reviewAreas(files, { alwaysReview: risky, noSignOff: [], deprecations: [] })
    .areas.filter((area) => area.source === 'config')
    .map((area) => `review area ${area.label}: ${area.paths.join(', ')}`)
}

/** @param {string} ledger @returns {Attempt[]} */
export function readLedger(ledger) {
  if (!existsSync(ledger)) return []
  return readFileSync(ledger, 'utf8')
    .split('\n')
    .filter((line) => line.trim())
    .map((line) => JSON.parse(line))
}

/** @param {string} ledger @param {Attempt} attempt */
function upsert(ledger, attempt) {
  const rest = readLedger(ledger).filter(
    (row) => !(row.task === attempt.task && row.step === attempt.step),
  )
  mkdirSync(dirname(ledger), { recursive: true })
  const staged = `${ledger}.tmp`
  writeFileSync(staged, [...rest, attempt].map((row) => `${JSON.stringify(row)}\n`).join(''))
  renameSync(staged, ledger)
}

/** @param {Attempt[]} rows @param {string} task @returns {Attempt | undefined} */
const latest = (rows, task) =>
  rows.filter((row) => row.task === task).sort((a, b) => b.step - a.step)[0]

/**
 * The role, model and effort step `step` dispatches.
 * @param {{ step: number, agent: ModelAgent, self: string, cwd?: string, env?: Record<string, string | undefined>, stderr?: (chunk: string) => unknown }} options
 * @returns {{ role: string, model: string | null, effort: string | null }}
 */
function resolveStep({ step, agent, self, cwd, env, stderr }) {
  const { role, effort } = LADDER[step]
  return { role, ...resolveDispatch({ role, agent, self, effort, cwd, env, stderr }) }
}

/**
 * Record step `step` of `task` as dispatched on `spec` and return the attempt.
 * @param {{ ledger: string, task: string, step: number, reasons: string[], spec: { role: string, model: string | null, effort: string | null } }} options
 * @returns {Attempt}
 */
function dispatchStep({ ledger, task, step, reasons, spec }) {
  const attempt = { task, step, ...spec, reasons, outcome: DISPATCHED }
  upsert(ledger, attempt)
  return attempt
}

/**
 * The starting attempt for a task.
 * @param {{ ledger: string, task: string, files: string[], raise: string[], agent: ModelAgent, self: string, cwd?: string, env?: Record<string, string | undefined>, stderr?: (chunk: string) => unknown }} options
 * @returns {Attempt | Exhausted}
 */
export function pick({
  ledger,
  task,
  files,
  raise,
  agent,
  self,
  cwd,
  env,
  stderr = (chunk) => process.stderr.write(chunk),
}) {
  const unknown = raise.filter((reason) => !RAISE_REASONS.includes(reason))
  if (unknown.length > 0) {
    throw new UsageError(
      `--raise ${unknown.join(', ')} is not a raise reason (expected ${RAISE_REASONS.join(', ')})`,
    )
  }
  let floor
  try {
    floor = floorReasons(files, loadSkillConfig({ cwd: cwd ?? process.cwd(), env }).verifyDefaults)
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    stderr(`implementer-ladder: ${message}; starting on the hard step\n`)
    floor = ['review areas unreadable']
  }
  const reasons = [...floor, ...raise.map((reason) => `raised: ${reason}`)]
  const prior = latest(readLedger(ledger), task)
  if (prior?.outcome === 'landed') return prior
  if (prior && ESCALATING.has(prior.outcome)) {
    return next({ ledger, task, agent, self, cwd, env, stderr })
  }
  const start = Math.max(reasons.length > 0 ? HARD_STEP : 0, prior?.step ?? 0)
  const kept = [...new Set([...(prior?.reasons ?? []), ...reasons])]
  const spec = resolveStep({ step: start, agent, self, cwd, env, stderr })
  return dispatchStep({ ledger, task, step: start, reasons: kept, spec })
}

/**
 * The attempt after the task's latest failed one: the first later step whose model or effort
 * differs from the failed attempt's, since re-running the same dispatch escalates nothing. When
 * none differs (a Sonnet session runs every step on sonnet at high effort), a task's first failure
 * still re-dispatches the next step once, so no session leaves a task with no retry. Else
 * `exhausted`.
 * @param {{ ledger: string, task: string, agent: ModelAgent, self: string, cwd?: string, env?: Record<string, string | undefined>, stderr?: (chunk: string) => unknown }} options
 * @returns {Attempt | Exhausted}
 */
export function next({ ledger, task, agent, self, cwd, env, stderr }) {
  const rows = readLedger(ledger)
  const prior = latest(rows, task)
  if (!prior) throw new UsageError(`task ${task} has no attempt; pick it first`)
  if (!ESCALATING.has(prior.outcome)) {
    throw new UsageError(
      `task ${task} step ${prior.step} is ${prior.outcome}; record a failed outcome before escalating`,
    )
  }
  const inherited = agent === 'codex' ? codexSubagentDefaults({ env, cwd }) : {}
  /** @type {{ step: number, spec: ReturnType<typeof resolveStep> } | undefined} */
  let retry
  for (let step = prior.step + 1; step < LADDER.length; step += 1) {
    const spec = resolveStep({ step, agent, self, cwd, env, stderr })
    if (!sameDispatch(spec, prior, { agent, self, ...inherited, env })) {
      return dispatchStep({ ledger, task, step, reasons: prior.reasons, spec })
    }
    retry ??= { step, spec }
  }
  const firstFailure = rows.filter((row) => row.task === task).length === 1
  if (retry && firstFailure) {
    return dispatchStep({ ledger, task, ...retry, reasons: prior.reasons })
  }
  return { task, exhausted: true, step: prior.step }
}

/**
 * Set the outcome of the task's latest attempt.
 * @param {{ ledger: string, task: string, outcome: string, note?: string }} options
 * @returns {Attempt}
 */
export function record({ ledger, task, outcome, note }) {
  if (!OUTCOMES.includes(outcome)) {
    throw new UsageError(`--outcome must be one of ${OUTCOMES.join(', ')}`)
  }
  const prior = latest(readLedger(ledger), task)
  if (!prior) throw new UsageError(`task ${task} has no attempt; pick it first`)
  const attempt = { ...prior, outcome, ...(note ? { note } : {}) }
  upsert(ledger, attempt)
  return attempt
}

/** @param {Attempt} attempt */
const label = (attempt) => {
  const runs = [attempt.model ?? 'default model', attempt.effort].filter(Boolean).join('@')
  return `step ${attempt.step} ${runs} ${attempt.outcome}${attempt.note ? ` (${attempt.note})` : ''}`
}

/**
 * The PR body section: one line per task, its attempts in step order, and why it started where it
 * did. Empty when the ledger holds nothing.
 * @param {Attempt[]} rows
 * @returns {string}
 */
export function renderSection(rows) {
  if (rows.length === 0) return ''
  const tasks = [...new Set(rows.map((row) => row.task))]
  const lines = tasks.map((task) => {
    const attempts = rows.filter((row) => row.task === task).sort((a, b) => a.step - b.step)
    const reasons =
      attempts[0].reasons.length > 0 ? `; started: ${attempts[0].reasons.join('; ')}` : ''
    return `- ${task}: ${attempts.map(label).join(' → ')}${reasons}`
  })
  return `## Implementer routing\n\n${lines.join('\n')}\n`
}

/**
 * @param {string[]} argv
 * @param {{ stdout?: (chunk: string) => unknown, stderr?: (chunk: string) => unknown, env?: Record<string, string | undefined>, cwd?: string }} [deps]
 * @returns {number}
 */
export function main(argv, deps = {}) {
  const stdout = deps.stdout ?? ((chunk) => process.stdout.write(chunk))
  const stderr = deps.stderr ?? ((chunk) => process.stderr.write(chunk))
  /** @param {string} message */
  const usage = (message) => {
    stderr(`implementer-ladder: ${message}\n${USAGE}\n`)
    return 2
  }
  let parsed
  try {
    parsed = parseArgs({
      args: argv,
      options: {
        ledger: { type: 'string' },
        task: { type: 'string' },
        agent: { type: 'string' },
        self: { type: 'string' },
        file: { type: 'string', multiple: true },
        raise: { type: 'string', multiple: true },
        outcome: { type: 'string' },
        note: { type: 'string' },
      },
      allowPositionals: true,
      strict: true,
    })
  } catch (error) {
    return usage(error instanceof Error ? error.message : String(error))
  }
  const [cmd, ...extra] = parsed.positionals
  const { ledger, task, agent, self, outcome, note } = parsed.values
  if (extra.length > 0) return usage(`unexpected argument ${extra[0]}`)
  if (!ledger) return usage('--ledger is required')
  const print = (/** @type {unknown} */ value) => stdout(`${JSON.stringify(value)}\n`)
  try {
    if (cmd === 'section') {
      stdout(renderSection(readLedger(ledger)))
      return 0
    }
    if (!task) return usage('--task is required')
    if (cmd === 'record') {
      print(record({ ledger, task, outcome: outcome ?? '', note }))
      return 0
    }
    if (cmd !== 'pick' && cmd !== 'next') return usage('expected pick, next, record or section')
    if (!agent || !MODEL_AGENTS.includes(/** @type {ModelAgent} */ (agent))) {
      return usage(`--agent must be one of ${MODEL_AGENTS.join(', ')}`)
    }
    if (!self || !isModelName(self)) return usage('--self <your model> is required')
    const common = {
      ledger,
      task,
      agent: /** @type {ModelAgent} */ (agent),
      self,
      cwd: deps.cwd,
      env: deps.env,
      stderr,
    }
    print(
      cmd === 'pick'
        ? pick({ ...common, files: parsed.values.file ?? [], raise: parsed.values.raise ?? [] })
        : next(common),
    )
    return 0
  } catch (error) {
    if (error instanceof UsageError) return usage(error.message)
    throw error
  }
}

if (isMainModule(import.meta.url)) {
  try {
    process.exitCode = main(process.argv.slice(2))
  } catch (error) {
    process.stderr.write(
      `implementer-ladder: ${error instanceof Error ? error.message : String(error)}\n`,
    )
    process.exitCode = 1
  }
}
