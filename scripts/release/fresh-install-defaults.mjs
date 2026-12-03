/** @typedef {'on' | 'off' | 'missing'} NormalisedStageState */
/** @typedef {'unset' | 'merge' | 'rebase' | 'squash'} NormalisedMergeStrategy */

/**
 * @typedef {{
 *   id: string,
 *   name: string,
 *   enabled: boolean,
 *   schedule: string,
 *   prompt: string,
 *   agentName: string,
 *   gateCommand: string,
 *   managedBy: string,
 * }} NormalisedCronJob
 */

/**
 * @typedef {{
 *   stage: string,
 *   state: NormalisedStageState,
 *   jobs: NormalisedCronJob[],
 * }} NormalisedFactoryStage
 */

/**
 * @typedef {{
 *   id: string,
 *   displayName: string,
 *   mergeStrategy: NormalisedMergeStrategy,
 *   canAutoMerge: boolean,
 *   canAutoMergeDependabot: boolean,
 *   canAutoRepair: boolean,
 *   shouldArchiveSessionsAfterMerge: boolean,
 *   shouldKeepBranchesCurrent: boolean,
 *   canAutoDeleteBranches: boolean,
 *   isTrusted: boolean,
 *   setupScript: string,
 *   serveScript: string,
 *   hasLinearKey: boolean,
 *   hasSentryKey: boolean,
 * }} NormalisedRepoSettings
 */

/**
 * @typedef {{
 *   tracker: string,
 *   reason: string,
 *   githubRepository: string,
 *   errorMessage: string,
 * }} NormalisedFactoryTracker
 */

/**
 * @typedef {{
 *   stages: NormalisedFactoryStage[],
 *   settings: NormalisedRepoSettings,
 *   tracker: NormalisedFactoryTracker,
 * }} NormalisedFactoryView
 */

/**
 * @typedef {{
 *   name?: string,
 *   tracker?: string,
 *   repository?: string,
 *   githubRepository?: string,
 * }} ExpectedTracker
 */

/** @type {readonly (keyof NormalisedCronJob)[]} */
const JOB_COMPARE_FIELDS = Object.freeze([
  'name',
  'enabled',
  'schedule',
  'prompt',
  'agentName',
  'gateCommand',
  'managedBy',
])

/** @type {readonly (keyof NormalisedCronJob)[]} */
const JOB_ALL_FIELDS = Object.freeze(['id', ...JOB_COMPARE_FIELDS])

/** @type {readonly (keyof NormalisedRepoSettings)[]} */
const SETTINGS_FIELDS = Object.freeze([
  'id',
  'displayName',
  'mergeStrategy',
  'canAutoMerge',
  'canAutoMergeDependabot',
  'canAutoRepair',
  'shouldArchiveSessionsAfterMerge',
  'shouldKeepBranchesCurrent',
  'canAutoDeleteBranches',
  'isTrusted',
  'setupScript',
  'serveScript',
  'hasLinearKey',
  'hasSentryKey',
])

/** @type {readonly (keyof NormalisedFactoryTracker)[]} */
const TRACKER_FIELDS = Object.freeze(['tracker', 'reason', 'githubRepository', 'errorMessage'])

export const REQUIRED_STAGES = Object.freeze(['plan', 'build', 'verify'])
export const FORBIDDEN_STAGES = Object.freeze(['retro'])
export const DEFAULTS_MARKER = 'boss-defaults'

/**
 * @param {unknown} value
 * @returns {value is Record<string, unknown>}
 */
function isRecord(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

/**
 * @param {Record<string, unknown> | null | undefined} obj
 * @param {string[]} keys
 * @returns {{ key: string | null, value: unknown }}
 */
function pickKey(obj, keys) {
  if (!isRecord(obj)) return { key: null, value: undefined }
  for (const key of keys) {
    if (Object.prototype.hasOwnProperty.call(obj, key) && obj[key] !== undefined) {
      return { key, value: obj[key] }
    }
  }
  return { key: null, value: undefined }
}

/**
 * @param {Record<string, unknown> | null | undefined} obj
 * @param {...string} keys
 * @returns {string}
 */
function readString(obj, ...keys) {
  const { value } = pickKey(obj, keys)
  return typeof value === 'string' ? value : ''
}

/**
 * @param {Record<string, unknown> | null | undefined} obj
 * @param {...string} keys
 * @returns {boolean}
 */
function readBool(obj, ...keys) {
  const { value } = pickKey(obj, keys)
  return Boolean(value)
}

/**
 * @param {unknown} value
 * @returns {NormalisedStageState}
 */
function normaliseStageState(value) {
  if (value === 1 || value === 'REPO_FACTORY_STAGE_STATE_ENABLED') return 'on'
  if (value === 2 || value === 'REPO_FACTORY_STAGE_STATE_DISABLED') return 'off'
  if (value === 3 || value === 'REPO_FACTORY_STAGE_STATE_MISSING') return 'missing'
  throw new Error(`unknown RepoFactoryStageState for key "state": ${JSON.stringify(value)}`)
}

/**
 * @param {Record<string, unknown> | null | undefined} settingsObj
 * @returns {NormalisedMergeStrategy}
 */
function normaliseProtoMergeStrategy(settingsObj) {
  const { key, value } = pickKey(settingsObj, ['mergeStrategy', 'merge_strategy'])
  if (
    value === undefined ||
    value === null ||
    value === 0 ||
    value === 'MERGE_STRATEGY_UNSPECIFIED'
  ) {
    return 'unset'
  }
  if (value === 1 || value === 'MERGE_STRATEGY_MERGE') return 'merge'
  if (value === 2 || value === 'MERGE_STRATEGY_REBASE') return 'rebase'
  if (value === 3 || value === 'MERGE_STRATEGY_SQUASH') return 'squash'
  const keyName = key ?? 'mergeStrategy'
  throw new Error(`unknown MergeStrategy for key "${keyName}": ${JSON.stringify(value)}`)
}

/**
 * @param {unknown} value
 * @returns {'merge' | 'rebase' | 'squash'}
 */
function parseRepoMergeStrategy(value) {
  if (value === 'rebase') return 'rebase'
  if (value === 'squash') return 'squash'
  return 'merge'
}

/**
 * @param {unknown} rawJob
 * @returns {NormalisedCronJob}
 */
function normaliseProtoCronJob(rawJob) {
  const job = isRecord(rawJob) ? rawJob : {}
  return {
    id: readString(job, 'id'),
    name: readString(job, 'name'),
    enabled: readBool(job, 'isEnabled', 'is_enabled'),
    schedule: readString(job, 'schedule'),
    prompt: readString(job, 'prompt'),
    agentName: readString(job, 'agentName', 'agent_name'),
    gateCommand: readString(job, 'gateCommand', 'gate_command'),
    managedBy: readString(job, 'managedBy', 'managed_by'),
  }
}

/**
 * Normalise a raw `GetRepoFactoryResponse` JSON object from either protojson
 * (camelCase or UseProtoNames snake_case, string enums) or `encoding/json`
 * (snake_case, numeric enums, omitted zero values).
 *
 * @param {unknown} raw
 * @returns {NormalisedFactoryView}
 */
export function normaliseFactoryView(raw) {
  if (!isRecord(raw)) {
    throw new TypeError(`expected factory view object, got ${raw === null ? 'null' : typeof raw}`)
  }

  const rawStages = Array.isArray(raw.stages) ? raw.stages : []
  /** @type {NormalisedFactoryStage[]} */
  const stages = rawStages.map((rawStage) => {
    if (!isRecord(rawStage)) {
      throw new TypeError('expected stage entry object in factory view')
    }
    const { value: rawJobs } = pickKey(rawStage, ['cronJobs', 'cron_jobs'])
    const jobsList = Array.isArray(rawJobs) ? rawJobs : []
    return {
      stage: readString(rawStage, 'stage'),
      state: normaliseStageState(rawStage.state),
      jobs: jobsList.map(normaliseProtoCronJob),
    }
  })

  const rawSettings = isRecord(raw.settings) ? raw.settings : {}
  /** @type {NormalisedRepoSettings} */
  const settings = {
    id: readString(rawSettings, 'id'),
    displayName: readString(rawSettings, 'displayName', 'display_name'),
    mergeStrategy: normaliseProtoMergeStrategy(rawSettings),
    canAutoMerge: readBool(rawSettings, 'canAutoMerge', 'can_auto_merge'),
    canAutoMergeDependabot: readBool(
      rawSettings,
      'canAutoMergeDependabot',
      'can_auto_merge_dependabot',
    ),
    canAutoRepair: readBool(rawSettings, 'canAutoRepair', 'can_auto_repair'),
    shouldArchiveSessionsAfterMerge: readBool(
      rawSettings,
      'shouldArchiveSessionsAfterMerge',
      'should_archive_sessions_after_merge',
    ),
    shouldKeepBranchesCurrent: readBool(
      rawSettings,
      'shouldKeepBranchesCurrent',
      'should_keep_branches_current',
    ),
    canAutoDeleteBranches: readBool(
      rawSettings,
      'canAutoDeleteBranches',
      'can_auto_delete_branches',
    ),
    isTrusted: readBool(rawSettings, 'isTrusted', 'is_trusted'),
    setupScript: readString(rawSettings, 'setupScript', 'setup_script'),
    serveScript: readString(rawSettings, 'serveScript', 'serve_script'),
    hasLinearKey: readBool(rawSettings, 'hasLinearKey', 'has_linear_key'),
    hasSentryKey: readBool(rawSettings, 'hasSentryKey', 'has_sentry_key'),
  }

  const rawTracker = isRecord(raw.tracker) ? raw.tracker : {}
  /** @type {NormalisedFactoryTracker} */
  const tracker = {
    tracker: readString(rawTracker, 'tracker'),
    reason: readString(rawTracker, 'reason'),
    githubRepository: readString(rawTracker, 'githubRepository', 'github_repository'),
    errorMessage: readString(rawTracker, 'errorMessage', 'error_message'),
  }

  return { stages, settings, tracker }
}

/**
 * Normalise the JSON array returned by `boss cron ls --json` to the shared job shape.
 *
 * @param {unknown} raw
 * @returns {NormalisedCronJob[]}
 */
export function normaliseCronList(raw) {
  if (!Array.isArray(raw)) {
    throw new TypeError(`expected cron list array, got ${raw === null ? 'null' : typeof raw}`)
  }
  return raw.map((entry) => {
    const row = isRecord(entry) ? entry : {}
    return {
      id: readString(row, 'id'),
      name: readString(row, 'name'),
      enabled: readBool(row, 'enabled', 'isEnabled', 'is_enabled'),
      schedule: readString(row, 'schedule'),
      prompt: readString(row, 'prompt'),
      agentName: readString(row, 'agentName', 'agent_name'),
      gateCommand: readString(row, 'gateCommand', 'gate_command'),
      managedBy: readString(row, 'managedBy', 'managed_by'),
    }
  })
}

/**
 * Normalise the JSON object returned by `boss repo show --json` to the shared settings shape.
 *
 * @param {unknown} raw
 * @returns {NormalisedRepoSettings}
 */
export function normaliseRepoRow(raw) {
  if (!isRecord(raw)) {
    throw new TypeError(`expected repo row object, got ${raw === null ? 'null' : typeof raw}`)
  }
  const { value: rawStrategy } = pickKey(raw, ['mergeStrategy', 'merge_strategy'])
  return {
    id: readString(raw, 'id'),
    displayName: readString(raw, 'displayName', 'display_name'),
    mergeStrategy: parseRepoMergeStrategy(rawStrategy),
    canAutoMerge: readBool(raw, 'canAutoMerge', 'can_auto_merge'),
    canAutoMergeDependabot: readBool(raw, 'canAutoMergeDependabot', 'can_auto_merge_dependabot'),
    canAutoRepair: readBool(raw, 'canAutoRepair', 'can_auto_repair'),
    shouldArchiveSessionsAfterMerge: readBool(
      raw,
      'shouldArchiveSessionsAfterMerge',
      'should_archive_sessions_after_merge',
    ),
    shouldKeepBranchesCurrent: readBool(
      raw,
      'shouldKeepBranchesCurrent',
      'should_keep_branches_current',
    ),
    canAutoDeleteBranches: readBool(raw, 'canAutoDeleteBranches', 'can_auto_delete_branches'),
    isTrusted: readBool(raw, 'isTrusted', 'is_trusted'),
    setupScript: readString(raw, 'setupScript', 'setup_script'),
    serveScript: readString(raw, 'serveScript', 'serve_script'),
    hasLinearKey: readBool(
      raw,
      'hasLinearApiKey',
      'has_linear_api_key',
      'hasLinearKey',
      'has_linear_key',
    ),
    hasSentryKey: readBool(
      raw,
      'hasSentryAuthToken',
      'has_sentry_auth_token',
      'hasSentryKey',
      'has_sentry_key',
    ),
  }
}

/**
 * @param {unknown} value
 * @returns {string}
 */
function fmt(value) {
  return JSON.stringify(value)
}

/**
 * @param {NormalisedFactoryView} cliView
 * @param {NormalisedFactoryView} mcpView
 * @returns {string | null}
 */
function findFirstMcpMismatch(cliView, mcpView) {
  if (mcpView.stages.length !== cliView.stages.length) {
    return `mcp.stages.length: mcp has ${mcpView.stages.length}, cli has ${cliView.stages.length}`
  }

  for (let i = 0; i < cliView.stages.length; i += 1) {
    const cliStage = cliView.stages[i]
    const mcpStage = mcpView.stages[i]
    if (mcpStage.stage !== cliStage.stage) {
      return `mcp.stages[${i}].stage: mcp has ${fmt(mcpStage.stage)}, cli has ${fmt(cliStage.stage)}`
    }
    const label = cliStage.stage || String(i)
    if (mcpStage.state !== cliStage.state) {
      return `mcp.stages.${label}.state: mcp says ${fmt(mcpStage.state)}, cli says ${fmt(cliStage.state)}`
    }
    if (mcpStage.jobs.length !== cliStage.jobs.length) {
      return `mcp.stages.${label}.jobs.length: mcp has ${mcpStage.jobs.length}, cli has ${cliStage.jobs.length}`
    }
    for (let j = 0; j < cliStage.jobs.length; j += 1) {
      const cliJob = cliStage.jobs[j]
      const mcpJob = mcpStage.jobs[j]
      for (const field of JOB_ALL_FIELDS) {
        if (mcpJob[field] !== cliJob[field]) {
          return `mcp.stages.${label}.jobs[${j}].${field}: mcp has ${fmt(mcpJob[field])}, cli has ${fmt(cliJob[field])}`
        }
      }
    }
  }

  for (const field of SETTINGS_FIELDS) {
    if (mcpView.settings[field] !== cliView.settings[field]) {
      return `mcp.settings.${field}: mcp has ${fmt(mcpView.settings[field])}, cli has ${fmt(cliView.settings[field])}`
    }
  }

  for (const field of TRACKER_FIELDS) {
    if (mcpView.tracker[field] !== cliView.tracker[field]) {
      return `mcp.tracker.${field}: mcp has ${fmt(mcpView.tracker[field])}, cli has ${fmt(cliView.tracker[field])}`
    }
  }

  return null
}

/**
 * @param {string} stageName
 * @param {NormalisedStageState} viewState
 * @param {NormalisedStageState} expectedState
 * @param {NormalisedCronJob[]} actualJobs
 * @returns {string}
 */
function formatStageStateMismatch(stageName, viewState, expectedState, actualJobs) {
  if (expectedState === 'on') {
    const enabled = actualJobs.filter((j) => j.enabled)
    const names = enabled.map((j) => `${j.id} (${j.name})`).join(', ')
    const verb = enabled.length === 1 ? 'is' : 'are'
    return `stages.${stageName}: view says ${viewState}, expected on because cron ${names} ${verb} enabled in boss cron ls`
  }
  if (expectedState === 'off') {
    const names = actualJobs.map((j) => `${j.id} (${j.name})`).join(', ')
    const verb = actualJobs.length === 1 ? 'is' : 'are'
    return `stages.${stageName}: view says ${viewState}, expected off because cron ${names} ${verb} disabled in boss cron ls`
  }
  return `stages.${stageName}: view says ${viewState}, expected missing because no listed job exists in boss cron ls`
}

/**
 * Compare raw CLI and MCP factory view responses against raw `boss cron ls --json`,
 * raw `boss repo show --json`, and the tracker resolved by the installed skills.
 *
 * Returns an empty array when all surfaces and sources agree; otherwise returns
 * mismatch strings prefixed with `<area>.<item>: `.
 *
 * @param {{
 *   cli: unknown,
 *   mcp: unknown,
 *   crons: unknown,
 *   repo: unknown,
 *   tracker: ExpectedTracker,
 * }} inputs
 * @returns {string[]}
 */
export function compareFactoryView({ cli, mcp, crons, repo, tracker }) {
  const cliView = normaliseFactoryView(cli)
  const mcpView = normaliseFactoryView(mcp)
  const cronList = normaliseCronList(crons)
  const repoSettings = normaliseRepoRow(repo)

  const mcpDiff = findFirstMcpMismatch(cliView, mcpView)
  if (mcpDiff) return [mcpDiff]

  /** @type {string[]} */
  const mismatches = []

  /** @type {Map<string, NormalisedCronJob>} */
  const cronsById = new Map()
  for (const job of cronList) {
    cronsById.set(job.id, job)
  }

  /** @type {Map<string, string>} */
  const seenJobStage = new Map()

  for (const stageEntry of cliView.stages) {
    const stageName = stageEntry.stage
    /** @type {NormalisedCronJob[]} */
    const actualJobs = []

    for (const viewJob of stageEntry.jobs) {
      const priorStage = seenJobStage.get(viewJob.id)
      if (priorStage !== undefined) {
        mismatches.push(
          `stages.${stageName}: job ${viewJob.id} (${viewJob.name}) also listed under stage ${priorStage}`,
        )
      } else {
        seenJobStage.set(viewJob.id, stageName)
      }

      const actualJob = cronsById.get(viewJob.id)
      if (!actualJob) {
        mismatches.push(
          `stages.${stageName}: view lists job ${viewJob.id} (${viewJob.name}), but it is missing from boss cron ls`,
        )
        continue
      }

      actualJobs.push(actualJob)
      for (const field of JOB_COMPARE_FIELDS) {
        if (viewJob[field] !== actualJob[field]) {
          const jobLabel = actualJob.name || viewJob.name
          mismatches.push(
            `stages.${stageName}: job ${viewJob.id} (${jobLabel}) ${field} is ${fmt(viewJob[field])} in view, but ${fmt(actualJob[field])} in boss cron ls`,
          )
        }
      }
    }

    /** @type {NormalisedStageState} */
    const expectedState =
      actualJobs.length === 0 ? 'missing' : actualJobs.some((j) => j.enabled) ? 'on' : 'off'
    if (stageEntry.state !== expectedState) {
      mismatches.push(
        formatStageStateMismatch(stageName, stageEntry.state, expectedState, actualJobs),
      )
    }
  }

  for (const cronJob of cronList) {
    if (!seenJobStage.has(cronJob.id)) {
      mismatches.push(
        `stages.unlisted: cron ${cronJob.id} (${cronJob.name}) exists in boss cron ls, but is listed under no stage in view`,
      )
    }
  }

  for (const field of SETTINGS_FIELDS) {
    if (cliView.settings[field] !== repoSettings[field]) {
      mismatches.push(
        `defaults.${field}: view says ${fmt(cliView.settings[field])}, repo row says ${fmt(repoSettings[field])}`,
      )
    }
  }

  const viewTracker = cliView.tracker
  const reasonSuffix = viewTracker.reason ? ` (reason: ${viewTracker.reason})` : ''
  const expectedTrackerName =
    typeof tracker?.name === 'string'
      ? tracker.name
      : typeof tracker?.tracker === 'string'
        ? tracker.tracker
        : ''
  const expectedRepo =
    typeof tracker?.repository === 'string'
      ? tracker.repository
      : typeof tracker?.githubRepository === 'string'
        ? tracker.githubRepository
        : ''

  if (viewTracker.errorMessage !== '') {
    mismatches.push(
      `tracker.error: view reported error ${fmt(viewTracker.errorMessage)}, expected empty${reasonSuffix}`,
    )
  }
  if (viewTracker.tracker !== expectedTrackerName) {
    mismatches.push(
      `tracker.name: view says ${fmt(viewTracker.tracker)}, skills resolved ${fmt(expectedTrackerName)}${reasonSuffix}`,
    )
  }
  if (viewTracker.githubRepository !== expectedRepo) {
    mismatches.push(
      `tracker.repository: view says ${fmt(viewTracker.githubRepository)}, skills resolved ${fmt(expectedRepo)}${reasonSuffix}`,
    )
  }

  return mismatches
}

/** @param {string} text @returns {string} */
export function stripAnsi(text) {
  // eslint-disable-next-line no-control-regex
  return text.replace(/\u001b\[[0-9;?]*[ -/]*[@-~]/g, '')
}

/** @param {string} output @returns {Array<{ id: string, name: string, localPath: string, branch: string, trusted: string, setup: string }>} */
export function parseRepoList(output) {
  const clean = stripAnsi(output).trim()
  if (!clean || clean === 'No repositories registered.') return []
  /** @type {Array<{ id: string, name: string, localPath: string, branch: string, trusted: string, setup: string }>} */
  const rows = []
  for (const rawLine of clean.split(/\r?\n/)) {
    const line = rawLine.trim()
    if (!line || /^[-─═\s]+$/.test(line) || /^ID\s+NAME\s+PATH\b/.test(line)) continue
    const cols = line.split(/\s{2,}/)
    const parts = cols.length >= 3 ? cols : line.split(/\s+/)
    if (parts.length < 3) continue
    rows.push({
      id: parts[0],
      name: parts[1],
      localPath: parts[2],
      branch: parts[3] ?? '',
      trusted: parts[4] ?? '',
      setup: parts[5] ?? '',
    })
  }
  return rows
}

/** @param {string} originUrl @returns {string | null} */
export function expectedGitHubRepository(originUrl) {
  const trimmed = originUrl.trim()
  const https = /^https?:\/\/github\.com\/([^/\s]+\/[^/\s]+?)(?:\.git)?\/?$/i.exec(trimmed)
  if (https) return https[1]
  const ssh = /^git@github\.com:([^/\s]+\/[^/\s]+?)(?:\.git)?$/i.exec(trimmed)
  return ssh ? ssh[1] : null
}

/** @param {string} text @returns {string | null} */
export function findPromptLikeEnding(text) {
  if (!text || text.endsWith('\n')) return null
  const last = text.split('\n').at(-1) ?? ''
  if (!last.trim()) return null
  return /(?:\?|:\s*|\[[yY]\/[nN]\]|\[[nN]\/[yY]\])\s*$/.test(last) ? last : null
}

/**
 * Find the most recent preflight or error reason recorded in bossd.log for a disabled stage cron.
 *
 * @param {string} logText
 * @param {{ stage: string, jobName: string }} target
 * @returns {string | null}
 */
export function findDisabledStageReason(logText, { stage, jobName }) {
  if (!logText) return null
  for (const raw of logText.split(/\r?\n/).reverse()) {
    const line = raw.trim()
    if (!line) continue
    if (line.startsWith('{')) {
      try {
        const entry = JSON.parse(line)
        if (entry.stage === stage || entry.job === jobName) {
          if (typeof entry.preflight === 'string' && entry.preflight.trim())
            return entry.preflight.trim()
          if (typeof entry.error === 'string' && entry.error.trim()) return entry.error.trim()
        }
      } catch {
        // fall through to text match
      }
    }
    if (
      (line.includes(jobName) || line.includes(`stage=${stage}`)) &&
      line.includes('preflight=')
    ) {
      const m = /preflight=(?:"([^"]+)"|(\S+))/.exec(line)
      if (m) return (m[1] ?? m[2]).trim()
    }
  }
  return null
}

/**
 * Verify zero-config untrusted repo defaults from `boss repo show --json`.
 * Returns a failure detail string or `null` when defaults match.
 *
 * @param {unknown} rawRepo
 * @returns {string | null}
 */
export function checkUntrustedRepoDefaults(rawRepo) {
  const repo = isRecord(rawRepo) ? rawRepo : {}
  const autoMerge = typeof repo.canAutoMerge === 'boolean' ? repo.canAutoMerge : repo.can_auto_merge
  const autoRepair =
    typeof repo.canAutoRepair === 'boolean' ? repo.canAutoRepair : repo.can_auto_repair
  const isTrusted = typeof repo.isTrusted === 'boolean' ? repo.isTrusted : repo.is_trusted
  if (autoMerge !== false) return `expected auto-merge false, got ${autoMerge}`
  if (autoRepair !== true) return `expected auto-repair true, got ${autoRepair}`
  if (isTrusted !== false) return `expected isTrusted false, got ${isTrusted}`
  return null
}

/**
 * Verify seeded stage crons for a trusted repo from `boss cron ls --json`.
 * Returns a failure detail string or `null` when all seeded stage crons match.
 *
 * @param {unknown} jobs
 * @param {string} daemonLogText
 * @returns {string | null}
 */
export function checkSeededStageCrons(jobs, daemonLogText) {
  if (!Array.isArray(jobs)) return 'boss cron ls did not return array'
  const matchStage = (/** @type {string} */ stage) =>
    jobs.find((j) => {
      if (!isRecord(j)) return false
      const prompt = typeof j.prompt === 'string' ? j.prompt.trim() : ''
      return (
        j.name === `factory-${stage}` || prompt === `/boss-${stage}` || prompt === `$boss-${stage}`
      )
    })
  for (const forbidden of FORBIDDEN_STAGES) {
    const hit = matchStage(forbidden)
    if (hit) return `unexpected ${forbidden} stage cron seeded (${hit.name})`
  }
  for (const stage of REQUIRED_STAGES) {
    const jobName = `factory-${stage}`
    const job = matchStage(stage)
    if (!job) return `missing required default stage cron: ${stage} (${jobName})`
    if (job.managed_by !== DEFAULTS_MARKER) {
      return `${stage} (${job.name}) managed_by=${job.managed_by}, want ${DEFAULTS_MARKER}`
    }
    if (job.enabled !== true) {
      const reason =
        job.disabled_reason ||
        job.reason ||
        findDisabledStageReason(daemonLogText, { stage, jobName }) ||
        'no preflight reason recorded in bossd.log'
      return `stage cron ${stage} (${job.name}) disabled: ${reason}`
    }
  }
  return null
}

const MISSING_PLIST_LINE = /FAIL LaunchAgent plist .*: no such file or directory/i
const DOCTOR_UNHEALTHY_LINE =
  /(?:\b(?:FAIL|ERROR)\b|[✗×])|^\s*(?:service PATH:\s*stale\b|staged bossd:.*—\s*stale\b|running executable:.*—\s*(?:not running|stale)\b|protected root\b.+:\s*(?:denied|blocked|error)\b|credential sharing:\s*(?:revoked|unenrolled|enrollment_expired|enrollment_pending|bootstrap_unpinned)\b)/i

/**
 * Evaluate a non-zero `boss daemon doctor` output. Returns a failure message or `null`
 * when the only failure is a missing LaunchAgent plist on darwin with a reachable socket.
 *
 * @param {{ status: number | null, output: string, platform: string }} params
 * @returns {string | null}
 */
export function checkDoctorFailure({ status, output, platform }) {
  const lines = output.split(/\r?\n/)
  const failLines = lines.filter((l) => DOCTOR_UNHEALTHY_LINE.test(l))
  const other = failLines.find((l) => !MISSING_PLIST_LINE.test(l))
  const ok = platform === 'darwin' && !other && failLines.length > 0
  if (ok && /daemon socket:.*reachable/i.test(output)) return null
  const bad = other ?? failLines[0] ?? lines[0] ?? `exit ${status}`
  return `boss daemon doctor failed: ${bad.trim()}`
}

/**
 * Validate the combined sample + trusted skill-config probe output and return
 * the trusted repo's resolved tracker for `defaults-shown`.
 *
 * @param {unknown} rawParsed
 * @param {{ sampleOrigin: string, trustedOrigin: string, sameRepo: boolean }} opts
 * @returns {{ error: string | null, trustedTracker: { name: string, repository: string } }}
 */
export function verifyTrackerProbe(rawParsed, { sampleOrigin, trustedOrigin, sameRepo }) {
  const emptyTracker = { name: '', repository: '' }
  const expectedRepo = expectedGitHubRepository(sampleOrigin)
  if (!expectedRepo) {
    return {
      error: `sample origin is not a GitHub URL: ${sampleOrigin}`,
      trustedTracker: emptyTracker,
    }
  }
  const parsed = isRecord(rawParsed) ? rawParsed : {}
  const sampleConfig = isRecord(parsed.config) ? parsed.config : {}
  const sampleAdapters = isRecord(sampleConfig.adapters) ? sampleConfig.adapters : {}
  const sampleDetection = isRecord(parsed.detection) ? parsed.detection : {}
  const tracker = sampleAdapters.tracker
  const reason = typeof sampleDetection.reason === 'string' ? sampleDetection.reason : ''
  if (tracker !== 'github') {
    const suffix = reason ? ` (reason: ${reason})` : ''
    return {
      error: `expected tracker "github", got "${tracker}"${suffix}`,
      trustedTracker: emptyTracker,
    }
  }
  const sampleTrackerCfg = isRecord(sampleConfig.trackerConfig) ? sampleConfig.trackerConfig : {}
  const sampleGithub = isRecord(sampleTrackerCfg.github) ? sampleTrackerCfg.github : {}
  if (sampleGithub.repository !== expectedRepo) {
    return {
      error: `expected github.repository "${expectedRepo}", got "${sampleGithub.repository}"`,
      trustedTracker: emptyTracker,
    }
  }
  const trustedEntry = isRecord(parsed.trusted) ? parsed.trusted : null
  const trustedConfig =
    trustedEntry && isRecord(trustedEntry.config)
      ? trustedEntry.config
      : sameRepo
        ? sampleConfig
        : null
  if (!trustedConfig) {
    return {
      error: 'missing trusted tracker config in skill-config probe',
      trustedTracker: emptyTracker,
    }
  }
  const trustedAdapters = isRecord(trustedConfig.adapters) ? trustedConfig.adapters : {}
  const trustedTrackerCfg = isRecord(trustedConfig.trackerConfig) ? trustedConfig.trackerConfig : {}
  const trustedGithub = isRecord(trustedTrackerCfg.github) ? trustedTrackerCfg.github : {}
  const trustedTracker = {
    name: typeof trustedAdapters.tracker === 'string' ? trustedAdapters.tracker : '',
    repository: typeof trustedGithub.repository === 'string' ? trustedGithub.repository : '',
  }
  const expectedTrustedRepo = expectedGitHubRepository(trustedOrigin)
  if (trustedEntry && isRecord(trustedEntry.config) && expectedTrustedRepo) {
    if (trustedTracker.name !== 'github') {
      const tDet = isRecord(trustedEntry.detection) ? trustedEntry.detection : {}
      const tReason = typeof tDet.reason === 'string' ? tDet.reason : ''
      const suffix = tReason ? ` (reason: ${tReason})` : ''
      return {
        error: `expected trusted tracker "github", got "${trustedTracker.name}"${suffix}`,
        trustedTracker,
      }
    }
    if (trustedTracker.repository !== expectedTrustedRepo) {
      return {
        error: `expected trusted github.repository "${expectedTrustedRepo}", got "${trustedTracker.repository}"`,
        trustedTracker,
      }
    }
  }
  return { error: null, trustedTracker }
}

/**
 * Format the four JSON documents inspected by `defaults-shown` for logging and failure diagnostics.
 *
 * @param {{ repoId: string, cliStdout: string, mcpData: unknown, cronsStdout: string, repoStdout: string }} docs
 * @returns {string}
 */
export function formatDefaultsShownDocs({ repoId, cliStdout, mcpData, cronsStdout, repoStdout }) {
  return [
    `boss repo factory ${repoId} --json:\n${cliStdout.trim()}`,
    `boss-mcp get_repo_factory (${repoId}):\n${JSON.stringify(mcpData)}`,
    `boss cron ls --repo ${repoId} --json:\n${cronsStdout.trim()}`,
    `boss repo show ${repoId} --json:\n${repoStdout.trim()}`,
  ].join('\n\n')
}
