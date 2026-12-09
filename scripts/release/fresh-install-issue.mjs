import {
  GITHUB_DEFAULT_LABELS,
  GITHUB_DEFAULT_STATES,
} from '../../skills-toolbox/tracker/github-config.mjs'
import { parseTicketLine } from '../../skills-toolbox/verify/verify-admission.mjs'

export const LABELS_MS = 3 * 60 * 1000
export const LABELS_POLL_MS = 15 * 1000
export const PLAN_DONE_MS = 75 * 60 * 1000
export const BUILD_DONE_MS = 150 * 60 * 1000
export const ISSUE_POLL_MS = 60 * 1000
export const LIVE_ISSUE_PREFIX = 'bfi-live-'
export const SAMPLE_ISSUE_BODY =
  "Add an exported `shout(text)` function that returns `text` upper-cased to the repository's one source file, and use it once."
export const REQUIRED_QUEUE_LABELS = Object.freeze([
  GITHUB_DEFAULT_STATES.unplanned,
  GITHUB_DEFAULT_LABELS.agentPlan,
  GITHUB_DEFAULT_STATES.planned,
  GITHUB_DEFAULT_LABELS.agentBuild,
])

const SOURCE_EXTENSIONS = Object.freeze(['.mjs', '.js', '.cjs', '.ts', '.py', '.go'])
const WORKFLOW_STATES = Object.freeze([
  GITHUB_DEFAULT_STATES.unplanned,
  GITHUB_DEFAULT_STATES.planned,
  GITHUB_DEFAULT_STATES.inProgress,
  GITHUB_DEFAULT_STATES.inReview,
])
const PLANNED_OR_LATER_STATES = Object.freeze([
  GITHUB_DEFAULT_STATES.planned,
  GITHUB_DEFAULT_STATES.inProgress,
  GITHUB_DEFAULT_STATES.inReview,
])

/** @typedef {{ status: number | null, stdout: string, stderr: string, timedOut: boolean, error?: Error | null }} CommandResult */
/** @typedef {(step: string, detail: string, output?: string) => never} FailFn */
/** @typedef {(step: string, cmd: string, args: string[], opts?: { cwd?: string, timeout?: number, input?: string }) => CommandResult} ExecCheckedFn */
/** @typedef {(step: string, cmd: string, args: string[], label: string, opts?: { cwd?: string, timeout?: number, input?: string }) => { data: unknown, stdout: string }} ExecJsonFn */
/** @typedef {(step: string, label: string, res: CommandResult) => void} RequireExitZeroFn */
/** @typedef {{ prNumber: number, prUrl: string, headRefName: string, isDraft: boolean }} MatchedPr */

/** @param {unknown} rawLabels @returns {string[]} */
function extractLabelNames(rawLabels) {
  if (!Array.isArray(rawLabels)) return []
  /** @type {string[]} */
  const names = []
  for (const entry of rawLabels) {
    if (typeof entry === 'string') {
      const trimmed = entry.trim()
      if (trimmed) names.push(trimmed)
    } else if (entry && typeof entry === 'object') {
      const name = /** @type {{ name?: unknown }} */ (entry).name
      if (typeof name === 'string' && name.trim()) names.push(name.trim())
    }
  }
  return names
}

/** @param {readonly string[]} labels @param {string} target @returns {boolean} */
function hasLabel(labels, target) {
  const want = target.toLowerCase()
  return labels.some((label) => label.toLowerCase() === want)
}

/** @param {readonly string[]} labels @returns {string | null} */
function findStateLabel(labels) {
  for (const state of WORKFLOW_STATES) {
    if (hasLabel(labels, state)) return state
  }
  return null
}

/** @param {string} filePath @returns {string} */
function normalizePosixPath(filePath) {
  return filePath.replaceAll('\\', '/').replace(/^\.\//, '')
}

/** @param {unknown} files @param {string} normalizedSource @returns {boolean} */
function prChangesSource(files, normalizedSource) {
  if (!Array.isArray(files)) return false
  for (const file of files) {
    const rawPath =
      typeof file === 'string'
        ? file
        : file && typeof file === 'object'
          ? /** @type {{ path?: unknown }} */ (file).path
          : null
    if (typeof rawPath !== 'string' || !rawPath.trim()) continue
    const candidate = normalizePosixPath(rawPath.trim())
    if (normalizedSource) {
      if (candidate === normalizedSource) return true
    } else {
      const lower = candidate.toLowerCase()
      if (SOURCE_EXTENSIONS.some((ext) => lower.endsWith(ext))) return true
    }
  }
  return false
}

/** @param {string} label @param {CommandResult} res @returns {{ message: string, output: string }} */
function describeFailedCommand(label, res) {
  const reason = res.timedOut ? 'timed out' : res.error ? res.error.message : `exit ${res.status}`
  const output = [res.stdout, res.stderr]
    .filter((part) => typeof part === 'string' && part.trim())
    .join('\n')
  return { message: `${label} failed (${reason})`, output }
}

/**
 * @param {{ sampleRepo: string, execJson: ExecJsonFn, now?: () => number, sleepMs: (ms: number) => Promise<void>, labelsMs?: number, labelsPollMs?: number, fail: FailFn, log?: (line: string) => void }} opts
 * @returns {Promise<{ labels: string[] }>}
 */
export async function runQueueLabelsStep({
  sampleRepo,
  execJson,
  now = () => Date.now(),
  sleepMs,
  labelsMs = LABELS_MS,
  labelsPollMs = LABELS_POLL_MS,
  fail,
  log,
}) {
  const startedAtMs = now()
  while (true) {
    const { data, stdout } = execJson(
      'queue-labels',
      'gh',
      ['label', 'list', '--repo', sampleRepo, '--limit', '1000', '--json', 'name'],
      'gh label list',
    )
    if (!Array.isArray(data)) {
      return fail('queue-labels', 'gh label list did not return an array', stdout)
    }
    const labels = extractLabelNames(data)
    const missing = REQUIRED_QUEUE_LABELS.filter((required) => !hasLabel(labels, required))
    if (missing.length === 0) {
      log?.(`queue-labels: found required labels (${REQUIRED_QUEUE_LABELS.join(', ')})`)
      return { labels }
    }
    if (now() >= startedAtMs + labelsMs) {
      return fail(
        'queue-labels',
        `missing required queue labels after ${labelsMs}ms: ${missing.join(', ')} (registration should have created them)`,
      )
    }
    await sleepMs(labelsPollMs)
  }
}

/**
 * @param {{ sampleRepo: string, runId: string, execChecked: ExecCheckedFn, requireExitZero: RequireExitZeroFn, now?: () => number, fail: FailFn, log?: (line: string) => void }} opts
 * @returns {{ issueNumber: number, issueUrl: string, labelledAtMs: number }}
 */
export function runIssueOpenStep({
  sampleRepo,
  runId,
  execChecked,
  requireExitZero,
  now = () => Date.now(),
  fail,
  log,
}) {
  const title = `${LIVE_ISSUE_PREFIX}${runId}: add a shout function`
  const res = execChecked('issue-open', 'gh', [
    'issue',
    'create',
    '--repo',
    sampleRepo,
    '--title',
    title,
    '--body',
    SAMPLE_ISSUE_BODY,
    '--label',
    GITHUB_DEFAULT_STATES.unplanned,
    '--label',
    GITHUB_DEFAULT_LABELS.agentPlan,
  ])
  requireExitZero('issue-open', 'gh issue create', res)
  const match = /https:\/\/github\.com\/[^\s]+\/issues\/(\d+)/.exec(res.stdout)
  if (!match) {
    return fail('issue-open', 'could not parse issue URL from gh issue create output', res.stdout)
  }
  const issueUrl = match[0]
  const issueNumber = Number(match[1])
  const labelledAtMs = now()
  log?.(`issue-open: opened ${issueUrl}`)
  return { issueNumber, issueUrl, labelledAtMs }
}

/**
 * @param {{ sampleRepo: string, issueNumber: number, issueUrl: string, labelledAtMs: number, execJson: ExecJsonFn, now?: () => number, sleepMs: (ms: number) => Promise<void>, planDoneMs?: number, issuePollMs?: number, fail: FailFn, log?: (line: string) => void, diagnose?: () => string }} opts
 * @returns {Promise<{ plannedAtMs: number, hasAgentQuestion: boolean, labels: string[] }>}
 */
export async function runPlanStep({
  sampleRepo,
  issueNumber,
  issueUrl,
  labelledAtMs,
  execJson,
  now = () => Date.now(),
  sleepMs,
  planDoneMs = PLAN_DONE_MS,
  issuePollMs = ISSUE_POLL_MS,
  fail,
  log,
  diagnose,
}) {
  while (true) {
    const { data, stdout } = execJson(
      'plan',
      'gh',
      ['issue', 'view', String(issueNumber), '--repo', sampleRepo, '--json', 'state,labels'],
      'gh issue view',
    )
    if (!data || typeof data !== 'object' || Array.isArray(data)) {
      return fail('plan', 'gh issue view did not return an object', stdout)
    }
    const issue = /** @type {{ state?: unknown, labels?: unknown }} */ (data)
    const state = typeof issue.state === 'string' ? issue.state.trim().toUpperCase() : ''
    const labels = extractLabelNames(issue.labels)

    if (state === 'CLOSED') {
      return fail('plan', `issue was closed before planning finished: ${issueUrl}`)
    }
    if (hasLabel(labels, GITHUB_DEFAULT_LABELS.needsHuman)) {
      return fail(
        'plan',
        `planner could not plan issue unattended (${GITHUB_DEFAULT_LABELS.needsHuman}): ${issueUrl}`,
      )
    }
    const plannedState = PLANNED_OR_LATER_STATES.find((s) => hasLabel(labels, s))
    if (
      state === 'OPEN' &&
      plannedState &&
      !hasLabel(labels, GITHUB_DEFAULT_STATES.unplanned) &&
      hasLabel(labels, GITHUB_DEFAULT_LABELS.agentBuild)
    ) {
      const hasAgentQuestion = hasLabel(labels, GITHUB_DEFAULT_LABELS.agentQuestion)
      const plannedAtMs = now()
      const stateSuffix =
        plannedState === GITHUB_DEFAULT_STATES.planned ? '' : `, state=${plannedState}`
      log?.(
        hasAgentQuestion
          ? `plan: planned (${GITHUB_DEFAULT_LABELS.agentQuestion} added${stateSuffix})`
          : stateSuffix
            ? `plan: planned (${plannedState})`
            : 'plan: planned',
      )
      return { plannedAtMs, hasAgentQuestion, labels }
    }

    if (now() >= labelledAtMs + planDoneMs) {
      const stateLabel = findStateLabel(labels)
      const detail =
        stateLabel === GITHUB_DEFAULT_STATES.unplanned
          ? `issue was not planned within ${planDoneMs}ms: still ${GITHUB_DEFAULT_STATES.unplanned} (no plan tick picked it up)`
          : stateLabel
            ? `issue was not planned within ${planDoneMs}ms: current state ${stateLabel}`
            : `issue was not planned within ${planDoneMs}ms: labels=[${labels.join(', ')}]`
      return fail('plan', detail, diagnose?.() ?? '')
    }
    await sleepMs(issuePollMs)
  }
}

/**
 * @param {{ sampleRepo: string, issueNumber: number, issueUrl: string, plannedAtMs: number, sourceFile?: string | null, execJson: ExecJsonFn, now?: () => number, sleepMs: (ms: number) => Promise<void>, buildDoneMs?: number, issuePollMs?: number, onMatchedPr?: (pr: MatchedPr) => void, fail: FailFn, log?: (line: string) => void, diagnose?: () => string }} opts
 * @returns {Promise<MatchedPr>}
 */
export async function runBuildPrStep({
  sampleRepo,
  issueNumber,
  issueUrl,
  plannedAtMs,
  sourceFile = '',
  execJson,
  now = () => Date.now(),
  sleepMs,
  buildDoneMs = BUILD_DONE_MS,
  issuePollMs = ISSUE_POLL_MS,
  onMatchedPr,
  fail,
  log,
  diagnose,
}) {
  const targetId = `GH-${issueNumber}`
  const normalizedSource =
    typeof sourceFile === 'string' && sourceFile.trim() ? normalizePosixPath(sourceFile.trim()) : ''

  while (true) {
    const { data, stdout } = execJson(
      'build-pr',
      'gh',
      [
        'pr',
        'list',
        '--repo',
        sampleRepo,
        '--state',
        'open',
        '--json',
        'number,url,body,isDraft,headRefName',
      ],
      'gh pr list',
    )
    if (!Array.isArray(data)) {
      return fail('build-pr', 'gh pr list did not return an array', stdout)
    }

    /** @type {number | null} */
    let bootstrapOnlyPr = null
    for (const raw of data) {
      if (!raw || typeof raw !== 'object') continue
      const pr =
        /** @type {{ number?: unknown, url?: unknown, body?: unknown, isDraft?: unknown, headRefName?: unknown }} */ (
          raw
        )
      if (typeof pr.body !== 'string') continue
      if (parseTicketLine(pr.body)?.id !== targetId) continue
      const prNumber = Number(pr.number)
      if (!Number.isInteger(prNumber) || prNumber <= 0) continue

      /** @type {MatchedPr} */
      const matched = {
        prNumber,
        prUrl: typeof pr.url === 'string' ? pr.url : '',
        headRefName: typeof pr.headRefName === 'string' ? pr.headRefName : '',
        isDraft: pr.isDraft === true,
      }
      onMatchedPr?.(matched)

      const view = execJson(
        'build-pr',
        'gh',
        ['pr', 'view', String(prNumber), '--repo', sampleRepo, '--json', 'files'],
        `gh pr view #${prNumber}`,
      )
      const files =
        view.data && typeof view.data === 'object' && !Array.isArray(view.data)
          ? /** @type {{ files?: unknown }} */ (view.data).files
          : null
      if (prChangesSource(files, normalizedSource)) {
        log?.(
          `build-pr: matched ${matched.isDraft ? 'draft' : 'ready'} PR #${matched.prNumber} (${matched.prUrl})`,
        )
        return matched
      }
      bootstrapOnlyPr = prNumber
    }

    if (now() >= plannedAtMs + buildDoneMs) {
      /** @type {string[]} */
      let labels = []
      try {
        const issueRes = execJson(
          'build-pr',
          'gh',
          ['issue', 'view', String(issueNumber), '--repo', sampleRepo, '--json', 'state,labels'],
          'gh issue view',
        )
        if (issueRes.data && typeof issueRes.data === 'object' && !Array.isArray(issueRes.data)) {
          labels = extractLabelNames(/** @type {{ labels?: unknown }} */ (issueRes.data).labels)
        }
      } catch {
        labels = []
      }
      const stateLabel = findStateLabel(labels)
      let detail = ''
      if (bootstrapOnlyPr !== null) {
        const stateSuffix = stateLabel ? ` (issue state: ${stateLabel})` : ''
        detail = `build PR #${bootstrapOnlyPr} has only the bootstrap commit after ${buildDoneMs}ms${stateSuffix} (${issueUrl})`
      } else if (stateLabel === GITHUB_DEFAULT_STATES.planned) {
        detail = `no build PR opened within ${buildDoneMs}ms (${GITHUB_DEFAULT_STATES.planned}: no build tick picked it up; ${issueUrl})`
      } else if (stateLabel === GITHUB_DEFAULT_STATES.inProgress) {
        detail = `no build PR opened within ${buildDoneMs}ms (${GITHUB_DEFAULT_STATES.inProgress}: build started but opened no PR; ${issueUrl})`
      } else if (stateLabel) {
        detail = `no build PR opened within ${buildDoneMs}ms (current state: ${stateLabel}; ${issueUrl})`
      } else {
        detail = `no build PR opened within ${buildDoneMs}ms (labels=[${labels.join(', ')}]; ${issueUrl})`
      }
      return fail('build-pr', detail, diagnose?.() ?? '')
    }
    await sleepMs(issuePollMs)
  }
}

/**
 * @param {{ sampleRepo: string, issueNumber?: number | null, buildPrNumber?: number | null, execChecked: ExecCheckedFn, log?: (line: string) => void, fail?: FailFn }} opts
 */
export function runIssueCleanup({
  sampleRepo,
  issueNumber,
  buildPrNumber,
  execChecked,
  log,
  fail,
}) {
  /** @type {string[]} */
  const errors = []
  /** @type {string[]} */
  const outputs = []

  if (typeof buildPrNumber === 'number' && Number.isInteger(buildPrNumber) && buildPrNumber > 0) {
    try {
      const res = execChecked('issue-cleanup', 'gh', [
        'pr',
        'close',
        String(buildPrNumber),
        '--repo',
        sampleRepo,
        '--delete-branch',
        '--comment',
        'Closed by fresh-install cleanup',
      ])
      if (res.status === 0 && !res.timedOut && !res.error) {
        log?.(`issue-cleanup: closed build PR #${buildPrNumber}`)
      } else {
        const desc = describeFailedCommand(`gh pr close #${buildPrNumber}`, res)
        errors.push(desc.message)
        if (desc.output) outputs.push(desc.output)
        log?.(`issue-cleanup: ${desc.message}`)
      }
    } catch (err) {
      const msg = `gh pr close #${buildPrNumber} threw: ${err instanceof Error ? err.message : String(err)}`
      errors.push(msg)
      log?.(`issue-cleanup: ${msg}`)
    }
  }

  if (typeof issueNumber === 'number' && Number.isInteger(issueNumber) && issueNumber > 0) {
    try {
      const res = execChecked('issue-cleanup', 'gh', [
        'issue',
        'close',
        String(issueNumber),
        '--repo',
        sampleRepo,
        '--reason',
        'not planned',
        '--comment',
        'Closed by fresh-install cleanup',
      ])
      if (res.status === 0 && !res.timedOut && !res.error) {
        log?.(`issue-cleanup: closed issue #${issueNumber}`)
      } else {
        const desc = describeFailedCommand(`gh issue close #${issueNumber}`, res)
        errors.push(desc.message)
        if (desc.output) outputs.push(desc.output)
        log?.(`issue-cleanup: ${desc.message}`)
      }
    } catch (err) {
      const msg = `gh issue close #${issueNumber} threw: ${err instanceof Error ? err.message : String(err)}`
      errors.push(msg)
      log?.(`issue-cleanup: ${msg}`)
    }
  }

  if (errors.length > 0 && fail) {
    fail('issue-cleanup', errors.join('; '), outputs.join('\n'))
  }
}

/**
 * @param {{ sampleRepo: string, execJson: ExecJsonFn, execChecked: ExecCheckedFn, requireExitZero: RequireExitZeroFn, fail?: FailFn }} opts
 * @returns {{ closedIssues: number[], bfiIssueIds: Set<string> }}
 */
export function resetSampleIssues({ sampleRepo, execJson, execChecked, requireExitZero, fail }) {
  const { data, stdout } = execJson(
    'sample-reset',
    'gh',
    [
      'issue',
      'list',
      '--repo',
      sampleRepo,
      '--state',
      'all',
      '--limit',
      '1000',
      '--json',
      'number,title,state',
    ],
    'gh issue list',
  )
  if (!Array.isArray(data)) {
    const msg = 'gh issue list did not return an array'
    if (fail) fail('sample-reset', msg, stdout)
    throw new Error(msg)
  }

  /** @type {number[]} */
  const closedIssues = []
  /** @type {Set<string>} */
  const bfiIssueIds = new Set()

  for (const raw of data) {
    if (!raw || typeof raw !== 'object') continue
    const issue = /** @type {{ number?: unknown, title?: unknown, state?: unknown }} */ (raw)
    if (typeof issue.title !== 'string' || !issue.title.startsWith(LIVE_ISSUE_PREFIX)) continue
    if (typeof issue.number !== 'number' && typeof issue.number !== 'string') continue
    const num = Number(issue.number)
    if (!Number.isInteger(num) || num <= 0) continue

    bfiIssueIds.add(`GH-${num}`)
    if (String(issue.state ?? '').toUpperCase() === 'OPEN') {
      const closeRes = execChecked('sample-reset', 'gh', [
        'issue',
        'close',
        String(num),
        '--repo',
        sampleRepo,
        '--reason',
        'not planned',
        '--comment',
        'Closed by fresh-install sample-reset',
      ])
      requireExitZero('sample-reset', `gh issue close #${num}`, closeRes)
      closedIssues.push(num)
    }
  }

  return { closedIssues, bfiIssueIds }
}

/**
 * @param {{ headRefName?: unknown, body?: unknown } | null | undefined} pr
 * @param {ReadonlySet<string>} [bfiIssueIds]
 * @returns {boolean}
 */
export function isBfiLivePr(pr, bfiIssueIds) {
  if (!pr || typeof pr !== 'object') return false
  if (typeof pr.headRefName === 'string' && pr.headRefName.startsWith(LIVE_ISSUE_PREFIX)) {
    return true
  }
  if (typeof pr.body === 'string' && bfiIssueIds && bfiIssueIds.size > 0) {
    const ticket = parseTicketLine(pr.body)
    if (ticket && bfiIssueIds.has(ticket.id)) return true
  }
  return false
}
