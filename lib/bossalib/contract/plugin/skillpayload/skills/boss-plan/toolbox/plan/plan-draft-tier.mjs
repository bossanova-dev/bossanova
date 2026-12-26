import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { parseArgs } from 'node:util'
import { labelKey } from '../label-identity.mjs'
import { isMainModule } from '../main-module.mjs'
import { fencedLineMap } from '../markdown-prose.mjs'
import { labelName, loadSkillConfig, validatePlanDescription } from '../skill-config.mjs'
import { configForTicket } from '../tracker/linear-teams.mjs'
import { hasPlanArtifact, readLabels } from './plan-epic-phase25.mjs'
import { planScratchBasename } from './plan-scratch-paths.mjs'
import { scanText } from './plan-secret-scan.mjs'

export const DRAFT_TIERS = {
  light: {
    recon: 'Read the named files and their direct tests.',
    testRuns: 0,
    planBytes: 8192,
  },
  standard: {
    recon:
      'Read the named files, direct tests, touched module conventions and one consumer per changed contract.',
    testRuns: 1,
    planBytes: 24576,
  },
  full: {
    recon: 'Full recon; use the epic path for an epic.',
    testRuns: null,
    planBytes: null,
  },
}

/** The largest estimate that may skip the plan or take the light draft. */
export const SMALL_ESTIMATE = 2

/** How a queued ticket is planned. A `direct` ticket gets no drafter and no plan. */
export const ROUTES = {
  direct: { planReviewers: false },
  light: { planReviewers: false },
  full: { planReviewers: true },
}

export const SENSITIVE_AREAS = [
  'auth',
  'permissions',
  'money',
  'migration',
  'deletion',
  'public-contract',
]

/**
 * Size one ticket. The caller judges `estimate` (used only when the ticket has none), `sensitive`,
 * `clear` (says what to change and how to tell it is done), `openQuestion` and `redact` (the text holds
 * a secret or personal data, which a scan alone can miss); the rest is read off the ticket.
 *
 * @param {{issue: Record<string, any>, estimate: number, sensitive: string, clear: boolean,
 *          openQuestion: boolean, redact: boolean, config: object}} input
 * @returns {{route: keyof typeof ROUTES, reason: string, estimate: number}}
 */
export function routeTicket({
  issue,
  estimate: judged,
  sensitive,
  clear,
  openQuestion,
  redact,
  config,
}) {
  // A tracker may spell the ticket's own estimate `{value, name}`.
  const own = issue.estimate?.value ?? issue.estimate
  const estimate = Number.isInteger(own) ? own : judged
  const route = (/** @type {keyof typeof ROUTES} */ name, /** @type {string} */ reason) => ({
    route: name,
    reason,
    estimate,
  })
  if (sensitive !== 'none') return route('full', `touches ${sensitive}`)
  if (estimate > SMALL_ESTIMATE)
    return route('full', `estimate ${estimate} is over ${SMALL_ESTIMATE}`)
  if (!Array.isArray(issue?.labels?.nodes ?? issue?.labels))
    return route('full', 'the ticket labels are unreadable')
  const labels = readLabels(issue).map(labelKey)
  if (labels.includes(labelKey(labelName(config, 'needsHuman'))))
    return route('full', 'the ticket needs a human')
  const description = issue.description ?? ''
  // A plan the ticket already carries would be built from, stale or not.
  if (hasPlanArtifact(issue) || validatePlanDescription(config, description).ok)
    return route('full', 'the ticket already carries a plan')
  // Only the planned path redacts, so a ticket with something to redact takes it.
  if (redact || scanText(`${issue.title ?? ''}\n${description}`, { hostnames: true }).length > 0)
    return route('full', 'the ticket text needs redaction')
  // The direct path reads the title and description only.
  const attachments = issue.attachments?.nodes ?? issue.attachments
  if (!Array.isArray(attachments) || attachments.length > 0)
    return route('light', `estimate ${estimate}, not sensitive, but its attachments need reading`)
  if (labels.includes(labelKey(labelName(config, 'epic'))))
    return route('light', 'an epic is planned, never built as one ticket')
  if (openQuestion)
    return route('light', `estimate ${estimate}, not sensitive, but has an open question`)
  if (!clear || !description.trim())
    return route('light', `estimate ${estimate}, not sensitive, but leaves something to work out`)
  return route(
    'direct',
    `estimate ${estimate}, not sensitive, says what to change and how to tell it is done`,
  )
}

/** @param {number} estimate @returns {keyof typeof DRAFT_TIERS} */
export function tierForEstimate(estimate) {
  if (!Number.isInteger(estimate) || estimate < 0) throw new Error('invalid estimate')
  return estimate <= 1 ? 'light' : estimate <= 3 ? 'standard' : 'full'
}

/** @param {string} text */
export function planBodyBytes(text) {
  const lines = text.split('\n')
  const literal = fencedLineMap(lines.map((line) => line.replace(/\r$/, '')))
  let offset = 0
  for (const [index, line] of lines.entries()) {
    if (!literal[index] && /^##[ \t]+Original notes[ \t]*\r?$/i.test(line)) {
      return Buffer.byteLength(text.slice(0, offset))
    }
    offset += line.length + 1
  }
  return Buffer.byteLength(text)
}

/** @typedef {{estimate: number, tier: keyof typeof DRAFT_TIERS, at: string}} TierSelection */
/** @typedef {{estimate?: number, tier?: keyof typeof DRAFT_TIERS, history?: TierSelection[], route?: keyof typeof ROUTES, reason?: string}} TierRecord */

/** @param {string} file @returns {TierRecord | null} */
function readRecord(file) {
  try {
    return JSON.parse(readFileSync(file, 'utf8'))
  } catch (error) {
    if (/** @type {NodeJS.ErrnoException} */ (error).code === 'ENOENT') return null
    throw error
  }
}

const USAGE = `usage: route --run-scratch <dir> --issue <ID> --issue-json <file> --estimate <n> --sensitive <none|${SENSITIVE_AREAS.join('|')}> --clear <yes|no> --open-question <yes|no> --redact <yes|no>
       select --run-scratch <dir> --issue <ID> --estimate <n> [--sensitive <area>]
       check --run-scratch <dir> --issue <ID> --estimate <n> --plan <path>
       show --run-scratch <dir> --issue <ID>`

/** @param {string} file @param {TierRecord} record */
function writeRecord(file, record) {
  const temporary = `${file}.${process.pid}.tmp`
  try {
    mkdirSync(dirname(file), { recursive: true })
    writeFileSync(temporary, JSON.stringify(record) + '\n', { flag: 'wx' })
    renameSync(temporary, file)
  } finally {
    rmSync(temporary, { force: true })
  }
}

/** @param {string[]} args */
export function runCli(args) {
  const { values, positionals } = parseArgs({
    args,
    allowPositionals: true,
    strict: true,
    options: {
      'run-scratch': { type: 'string' },
      issue: { type: 'string' },
      'issue-json': { type: 'string' },
      estimate: { type: 'string' },
      sensitive: { type: 'string' },
      clear: { type: 'string' },
      'open-question': { type: 'string' },
      redact: { type: 'string' },
      plan: { type: 'string' },
    },
  })
  const [cmd] = positionals
  if (positionals.length !== 1 || !values['run-scratch'] || !values.issue) throw new Error(USAGE)
  const scratch = resolve(values['run-scratch'])
  const file = join(scratch, planScratchBasename('draft-tier', { issueId: values.issue }))
  const previous = readRecord(file)
  if (cmd === 'show') {
    // No recorded route (an interactive run) is the full path.
    const route = previous?.route ?? 'full'
    process.stdout.write(
      JSON.stringify({ route, reason: previous?.reason, ...ROUTES[route] }) + '\n',
    )
    return
  }
  // `Number('')` is 0, which would size a ticket nobody sized as trivial.
  if (!/^\d+$/.test(values.estimate ?? '')) throw new Error(USAGE)
  const estimate = Number(values.estimate)
  const byEstimate = tierForEstimate(estimate)
  const sensitive = values.sensitive
  if (sensitive !== undefined && !['none', ...SENSITIVE_AREAS].includes(sensitive))
    throw new Error(USAGE)
  if (cmd === 'route') {
    const yesNo = [values.clear, values['open-question'], values.redact]
    if (!values['issue-json'] || !sensitive || !yesNo.every((v) => v === 'yes' || v === 'no'))
      throw new Error(USAGE)
    const result = routeTicket({
      issue: JSON.parse(readFileSync(values['issue-json'], 'utf8')),
      estimate,
      sensitive,
      clear: values.clear === 'yes',
      openQuestion: values['open-question'] === 'yes',
      redact: values.redact === 'yes',
      config: configForTicket(loadSkillConfig(), values.issue),
    })
    writeRecord(file, result)
    process.stdout.write(JSON.stringify(result) + '\n')
  } else if (cmd === 'select') {
    // The drafter may raise a light route after reading the code, and nothing lowers one.
    const raised =
      previous?.route === 'light' &&
      (estimate > SMALL_ESTIMATE || (sensitive !== undefined && sensitive !== 'none'))
    const route = raised ? 'full' : previous?.route
    const reason = raised
      ? sensitive && sensitive !== 'none'
        ? `the drafter found it touches ${sensitive}`
        : `the drafter estimated ${estimate}`
      : previous?.reason
    const tier = route === 'light' ? 'light' : byEstimate
    const history = [...(previous?.history ?? []), { estimate, tier, at: new Date().toISOString() }]
    writeRecord(file, { estimate, tier, history, route, reason })
    process.stdout.write(
      JSON.stringify({
        tier,
        ...DRAFT_TIERS[tier],
        testExecution: 'Wrap any targeted test run in beat.',
      }) + '\n',
    )
  } else if (cmd === 'check') {
    if (!values.plan) throw new Error('check requires --plan')
    if (!previous?.tier) throw new Error('draft-tier-missing')
    // A light route whose estimate outgrew it must run `select` again, which raises it.
    const expected =
      previous.route !== 'light' ? byEstimate : estimate <= SMALL_ESTIMATE ? 'light' : null
    if (previous.tier !== expected) throw new Error('draft-tier-stale')
    const bytes = planBodyBytes(readFileSync(values.plan, 'utf8'))
    const ceiling = DRAFT_TIERS[previous.tier].planBytes
    if (ceiling !== null && bytes > ceiling) {
      throw new Error(`plan-over-tier-budget: ${bytes} bytes exceeds ${ceiling}`)
    }
  } else {
    throw new Error('unknown draft-tier command')
  }
}

if (isMainModule(import.meta.url)) {
  try {
    runCli(process.argv.slice(2))
  } catch (error) {
    process.stderr.write(`${error instanceof Error ? error.message : String(error)}\n`)
    process.exitCode = 1
  }
}
