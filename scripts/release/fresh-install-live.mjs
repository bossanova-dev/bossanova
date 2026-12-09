import fs from 'node:fs'
import path from 'node:path'

import { RECEIPT_CONTEXT } from '../../skills-toolbox/commit-status.mjs'
import { PROOF_MARKER, parseProofLine } from '../../skills-toolbox/verify/verify-proof.mjs'
import { RECEIPT_DESCRIPTION_PREFIX } from '../../skills-toolbox/verify/verify-review.mjs'
import {
  VERIFY_CONTEXT,
  VERIFY_DESCRIPTIONS,
  claimState,
  isSendBack,
} from '../../skills-toolbox/verify/verify-vocabulary.mjs'
import {
  isBfiLivePr,
  resetSampleIssues,
  runBuildPrStep,
  runIssueCleanup,
  runIssueOpenStep,
  runPlanStep,
  runQueueLabelsStep,
} from './fresh-install-issue.mjs'

export const LIVE_ENV_PREFIX = 'BFI_LIVE_'
export const LIVE_BRANCH_PREFIX = 'bfi-live-'
export const VERIFY_START_MS = 15 * 60 * 1000
export const VERIFY_DONE_MS = 60 * 60 * 1000
export const PROOF_MS = 10 * 60 * 1000
export const LIVE_POLL_MS = 30 * 1000

const SAMPLE_REPO_RE = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/
const LIVE_FORBIDDEN_ENV_PREFIXES = Object.freeze([
  'BOSS_',
  'BOSSD_',
  'GH_',
  'BFI_LIVE_',
  'LINEAR_',
  'ANTHROPIC_',
  'OPENAI_',
])
const LIVE_FORBIDDEN_ENV_EXACT = new Set(['BOSS_SOCKET'])
const SOURCE_EXTENSIONS = Object.freeze(['.mjs', '.js', '.cjs', '.ts', '.py', '.go'])
const IGNORED_DIRS = new Set(['.git', 'node_modules', 'dist', 'build', '.next'])

/** @typedef {{ status: number | null, stdout: string, stderr: string, timedOut: boolean, error?: Error | null }} CommandResult */
/** @typedef {(step: string, detail: string, output?: string) => never} FailFn */
/** @typedef {(step: string, cmd: string, args: string[], opts?: { cwd?: string, timeout?: number, input?: string }) => CommandResult} ExecCheckedFn */
/** @typedef {(step: string, cmd: string, args: string[], label: string, opts?: { cwd?: string, timeout?: number, input?: string }) => { data: unknown, stdout: string }} ExecJsonFn */
/** @typedef {(step: string, label: string, res: CommandResult) => void} RequireExitZeroFn */
/** @typedef {{ context?: string, state?: string, description?: string, updatedAt?: string, updated_at?: string }} CommitStatus */
/** @typedef {(opts: { prefix: string, workDir: string, homeDir: string, shimsDir?: string, hostToolDirs?: string[], lang?: string }) => Record<string, string>} BuildBlankEnvFn */

/** @param {Record<string, string | undefined>} parentEnv @param {FailFn} fail */
export function assertNoLiveEnvLeak(parentEnv, fail) {
  const leaked = Object.keys(parentEnv ?? {})
    .filter((k) => k.startsWith(LIVE_ENV_PREFIX) && parentEnv[k] !== undefined)
    .sort()
  if (leaked.length > 0) {
    fail('blank-home', `live env variables leaked into offline run: ${leaked.join(', ')}`)
  }
}

/** @param {Record<string, string | undefined>} parentEnv @param {FailFn} fail @returns {{ ghToken: string, claudeToken: string, sampleRepo: string }} */
export function parseLiveCredentials(parentEnv, fail) {
  const src = parentEnv ?? {}
  const ghToken = typeof src.BFI_LIVE_GH_TOKEN === 'string' ? src.BFI_LIVE_GH_TOKEN.trim() : ''
  const claudeToken =
    typeof src.BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN === 'string'
      ? src.BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN.trim()
      : ''
  const sampleRepo =
    typeof src.BFI_LIVE_SAMPLE_REPO === 'string' ? src.BFI_LIVE_SAMPLE_REPO.trim() : ''

  /** @type {string[]} */
  const missing = []
  if (!ghToken) missing.push('BFI_LIVE_GH_TOKEN')
  if (!claudeToken) missing.push('BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN')
  if (!sampleRepo) missing.push('BFI_LIVE_SAMPLE_REPO')
  if (missing.length > 0) {
    fail('live-credentials', `missing required live environment variables: ${missing.join(', ')}`)
  }
  if (!SAMPLE_REPO_RE.test(sampleRepo)) {
    fail('live-credentials', 'malformed BFI_LIVE_SAMPLE_REPO: expected OWNER/NAME')
  }
  return { ghToken, claudeToken, sampleRepo }
}

/** @param {string} text @param {readonly (string | null | undefined)[]} secrets @returns {string} */
export function redact(text, secrets) {
  if (typeof text !== 'string' || !text) return text
  const tokens = secrets
    .filter((s) => typeof s === 'string' && s.length > 0)
    .map((s) => /** @type {string} */ (s))
    .sort((a, b) => b.length - a.length)
  let out = text
  for (const token of tokens) out = out.split(token).join('[REDACTED]')
  return out
}

/** @param {readonly (string | null | undefined)[]} secrets @returns {(text: string) => string} */
export function createRedactor(secrets) {
  const cleaned = secrets
    .filter((s) => typeof s === 'string' && s.length > 0)
    .map((s) => /** @type {string} */ (s))
    .sort((a, b) => b.length - a.length)
  return (text) => redact(text, cleaned)
}

/** @param {{ prefix: string, workDir: string, homeDir: string, shimsDir?: string, liveToolDirs?: string[], claudeToken: string, buildBlankEnv: BuildBlankEnvFn, lang?: string, fail?: FailFn }} opts @returns {Record<string, string>} */
export function buildLiveEnv({
  prefix,
  workDir,
  homeDir,
  shimsDir,
  liveToolDirs = [],
  claudeToken,
  buildBlankEnv,
  lang,
  fail,
}) {
  const env = buildBlankEnv({
    prefix,
    workDir,
    homeDir,
    shimsDir,
    hostToolDirs: liveToolDirs,
    lang,
  })
  env.CLAUDE_CODE_OAUTH_TOKEN = claudeToken
  const bad = Object.keys(env).filter(
    (k) =>
      LIVE_FORBIDDEN_ENV_EXACT.has(k) || LIVE_FORBIDDEN_ENV_PREFIXES.some((p) => k.startsWith(p)),
  )
  if (bad.length > 0) {
    const msg = `forbidden live env variables: ${bad.sort().join(', ')}`
    if (fail) fail('blank-home', msg)
    throw new Error(msg)
  }
  return env
}

/** @param {{ ghToken: string, execChecked: ExecCheckedFn, requireExitZero: RequireExitZeroFn }} opts */
export function runGhLogin({ ghToken, execChecked, requireExitZero }) {
  requireExitZero(
    'gh-login',
    'gh auth login --with-token --insecure-storage',
    execChecked('gh-login', 'gh', ['auth', 'login', '--with-token', '--insecure-storage'], {
      input: `${ghToken}\n`,
    }),
  )
  requireExitZero('gh-login', 'gh auth status', execChecked('gh-login', 'gh', ['auth', 'status']))
  requireExitZero(
    'gh-login',
    'gh auth setup-git',
    execChecked('gh-login', 'gh', ['auth', 'setup-git']),
  )
  requireExitZero(
    'gh-login',
    'git config --global user.name',
    execChecked('gh-login', 'git', ['config', '--global', 'user.name', 'Fresh Install']),
  )
  requireExitZero(
    'gh-login',
    'git config --global user.email',
    execChecked('gh-login', 'git', [
      'config',
      '--global',
      'user.email',
      'fresh-install@example.test',
    ]),
  )
}

/** @param {{ execChecked: ExecCheckedFn, requireExitZero: RequireExitZeroFn }} opts */
export function runAgentCliCheck({ execChecked, requireExitZero }) {
  requireExitZero(
    'agent-cli',
    'claude --version',
    execChecked('agent-cli', 'claude', ['--version']),
  )
}

/** @param {{ sampleRepo: string, execChecked: ExecCheckedFn, execJson: ExecJsonFn, requireExitZero: RequireExitZeroFn, fail?: FailFn }} opts @returns {{ closed: number[], closedIssues: number[] }} */
export function runSampleReset({ sampleRepo, execChecked, execJson, requireExitZero, fail }) {
  const { closedIssues, bfiIssueIds } = resetSampleIssues({
    sampleRepo,
    execJson,
    execChecked,
    requireExitZero,
    fail,
  })
  const { data, stdout } = execJson(
    'sample-reset',
    'gh',
    [
      'pr',
      'list',
      '--repo',
      sampleRepo,
      '--state',
      'open',
      '--json',
      'number,headRefName,body',
      '--limit',
      '100',
    ],
    'gh pr list',
  )
  if (!Array.isArray(data)) {
    const msg = 'gh pr list did not return an array'
    if (fail) fail('sample-reset', msg, stdout)
    throw new Error(msg)
  }
  /** @type {number[]} */
  const closed = []
  for (const pr of data) {
    if (!pr || typeof pr !== 'object') continue
    const entry = /** @type {{ number?: unknown, headRefName?: unknown, body?: unknown }} */ (pr)
    const num = entry.number
    if (!isBfiLivePr(entry, bfiIssueIds)) continue
    if (typeof num !== 'number' && typeof num !== 'string') continue
    const closeRes = execChecked('sample-reset', 'gh', [
      'pr',
      'close',
      String(num),
      '--repo',
      sampleRepo,
      '--delete-branch',
      '--comment',
      'Closed by fresh-install sample-reset',
    ])
    requireExitZero('sample-reset', `gh pr close #${num}`, closeRes)
    closed.push(Number(num))
  }
  return { closed, closedIssues }
}

/** @param {{ sampleRepo: string, sampleDir: string, forbiddenRepoFiles: readonly string[], execChecked: ExecCheckedFn, requireExitZero: RequireExitZeroFn, fail: FailFn }} opts @returns {string} */
export function cloneSampleRepo({
  sampleRepo,
  sampleDir,
  forbiddenRepoFiles,
  execChecked,
  requireExitZero,
  fail,
}) {
  const originUrl = `https://github.com/${sampleRepo}.git`
  requireExitZero(
    'sample-repo',
    `git clone ${originUrl}`,
    execChecked('sample-repo', 'git', ['clone', originUrl, sampleDir]),
  )
  for (const forbidden of forbiddenRepoFiles) {
    if (fs.existsSync(path.join(sampleDir, forbidden))) {
      fail('sample-repo', `sample repo unexpectedly contains config: ${forbidden}`)
    }
  }
  return originUrl
}

/** @param {string} sampleDir @returns {string | null} */
function findSourceFile(sampleDir) {
  if (!fs.existsSync(sampleDir)) return null
  /** @param {string} dir @returns {string | null} */
  const walk = (dir) => {
    const entries = fs
      .readdirSync(dir, { withFileTypes: true })
      .sort((a, b) => a.name.localeCompare(b.name))
    for (const entry of entries) {
      if (entry.isDirectory()) {
        if (entry.name.startsWith('.') || IGNORED_DIRS.has(entry.name)) continue
        const found = walk(path.join(dir, entry.name))
        if (found) return found
      } else if (
        entry.isFile() &&
        SOURCE_EXTENSIONS.includes(path.extname(entry.name).toLowerCase())
      ) {
        return path.join(dir, entry.name)
      }
    }
    return null
  }
  return walk(sampleDir)
}

/** @param {string} sampleDir @param {string} runId */
function applySampleChange(sampleDir, runId) {
  const safeId = String(runId).replace(/[^A-Za-z0-9]/g, '_')
  const target = findSourceFile(sampleDir)
  if (!target) {
    const fallback = path.join(sampleDir, 'src', 'bfi-live.mjs')
    fs.mkdirSync(path.dirname(fallback), { recursive: true })
    fs.writeFileSync(
      fallback,
      `export function bfiLiveGreeting_${safeId}(name) {\n  return \`hello \${name} (${runId})\`\n}\nexport const bfiLiveSample_${safeId} = bfiLiveGreeting_${safeId}('bossanova')\n`,
    )
    return
  }
  const ext = path.extname(target).toLowerCase()
  const existing = fs.readFileSync(target, 'utf8')
  const sep = existing.endsWith('\n') || existing.length === 0 ? '' : '\n'
  const snippet =
    ext === '.py'
      ? `\ndef bfi_live_greeting_${safeId}(name):\n    return f"hello {name} (${runId})"\n\n_bfi_live_sample_${safeId} = bfi_live_greeting_${safeId}("bossanova")\n`
      : ext === '.go'
        ? `\nfunc bfiLiveGreeting_${safeId}(name string) string {\n\treturn "hello " + name + " (${runId})"\n}\nvar _ = bfiLiveGreeting_${safeId}("bossanova")\n`
        : `\nfunction bfiLiveGreeting_${safeId}(name) {\n  return \`hello \${name} (${runId})\`\n}\nvoid bfiLiveGreeting_${safeId}('bossanova')\n`
  fs.writeFileSync(target, `${existing}${sep}${snippet}`)
}

/** @param {{ sampleRepo: string, sampleDir: string, runId: string, execChecked: ExecCheckedFn, requireExitZero: RequireExitZeroFn, fail: FailFn }} opts @returns {{ prNumber: number, prUrl: string, headSha: string, branch: string }} */
export function runOpenPr({ sampleRepo, sampleDir, runId, execChecked, requireExitZero, fail }) {
  const branch = `${LIVE_BRANCH_PREFIX}${runId}`
  const defaultRefRes = execChecked('open-pr', 'git', ['rev-parse', '--abbrev-ref', 'HEAD'], {
    cwd: sampleDir,
  })
  requireExitZero('open-pr', 'git rev-parse --abbrev-ref HEAD', defaultRefRes)
  const defaultBranch = defaultRefRes.stdout.trim() || 'main'

  requireExitZero(
    'open-pr',
    `git checkout -b ${branch}`,
    execChecked('open-pr', 'git', ['checkout', '-b', branch], { cwd: sampleDir }),
  )
  applySampleChange(sampleDir, runId)
  requireExitZero(
    'open-pr',
    'git add -A',
    execChecked('open-pr', 'git', ['add', '-A'], { cwd: sampleDir }),
  )
  requireExitZero(
    'open-pr',
    'git commit',
    execChecked(
      'open-pr',
      'git',
      ['-c', 'commit.gpgsign=false', 'commit', '-m', `bfi-live: sample change (${runId})`],
      { cwd: sampleDir },
    ),
  )

  const shaRes = execChecked('open-pr', 'git', ['rev-parse', 'HEAD'], { cwd: sampleDir })
  requireExitZero('open-pr', 'git rev-parse HEAD', shaRes)
  const headSha = shaRes.stdout.trim()
  if (!/^[0-9a-f]{40}$/i.test(headSha))
    fail('open-pr', `unexpected HEAD SHA: ${headSha}`, shaRes.stdout)

  requireExitZero(
    'open-pr',
    `git push -u origin ${branch}`,
    execChecked('open-pr', 'git', ['push', '-u', 'origin', branch], { cwd: sampleDir }),
  )
  const prRes = execChecked('open-pr', 'gh', [
    'pr',
    'create',
    '--repo',
    sampleRepo,
    '--head',
    branch,
    '--title',
    `Fresh install live check (${runId})`,
    '--body',
    `Automated live fresh-install check for run ${runId}.`,
  ])
  requireExitZero('open-pr', 'gh pr create', prRes)
  const prMatch = /https:\/\/github\.com\/[^\s]+\/pull\/(\d+)/.exec(prRes.stdout)
  if (!prMatch) fail('open-pr', 'could not parse PR URL from gh pr create output', prRes.stdout)

  requireExitZero(
    'open-pr',
    `git checkout ${defaultBranch}`,
    execChecked('open-pr', 'git', ['checkout', defaultBranch], { cwd: sampleDir }),
  )
  requireExitZero(
    'open-pr',
    `git branch -D ${branch}`,
    execChecked('open-pr', 'git', ['branch', '-D', branch], { cwd: sampleDir }),
  )
  return { prNumber: Number(prMatch[1]), prUrl: prMatch[0], headSha, branch }
}

/** @param {CommitStatus[]} statuses @param {string} context @returns {(CommitStatus & { updatedAt: string }) | null} */
function latestStatusForContext(statuses, context) {
  /** @type {(CommitStatus & { updatedAt: string }) | null} */
  let best = null
  let bestEpoch = Number.NaN
  for (const raw of statuses) {
    if (!raw || typeof raw !== 'object' || raw.context !== context) continue
    const updatedAt =
      typeof raw.updatedAt === 'string'
        ? raw.updatedAt
        : typeof raw.updated_at === 'string'
          ? raw.updated_at
          : ''
    const entry = { ...raw, updatedAt }
    const epoch = Date.parse(updatedAt)
    if (
      best === null ||
      (Number.isFinite(bestEpoch) && Number.isFinite(epoch) && epoch > bestEpoch)
    ) {
      best = entry
      bestEpoch = epoch
    }
  }
  return best
}

/** @param {{ sampleRepo: string, headSha: string, prOpenedAtMs: number, execJson: ExecJsonFn, now?: () => number, sleepMs: (ms: number) => Promise<void>, verifyStartMs?: number, verifyDoneMs?: number, livePollMs?: number, fail: FailFn, diagnose?: () => string }} opts @returns {Promise<{ status: CommitStatus & { updatedAt: string }, description: string, statuses: CommitStatus[] }>} */
export async function runVerifyStep({
  sampleRepo,
  headSha,
  prOpenedAtMs,
  execJson,
  now = () => Date.now(),
  sleepMs,
  verifyStartMs = VERIFY_START_MS,
  verifyDoneMs = VERIFY_DONE_MS,
  livePollMs = LIVE_POLL_MS,
  fail,
  diagnose,
}) {
  let seenVerify = false
  let lastDescription = ''

  while (true) {
    const { data, stdout } = execJson(
      'verify',
      'gh',
      ['api', `repos/${sampleRepo}/commits/${headSha}/statuses`],
      'gh api commit statuses',
    )
    if (!Array.isArray(data))
      fail('verify', 'gh api commit statuses did not return an array', stdout)
    const statuses = /** @type {CommitStatus[]} */ (data)
    const latest = latestStatusForContext(statuses, VERIFY_CONTEXT)
    const currentMs = now()

    if (latest) {
      seenVerify = true
      lastDescription = typeof latest.description === 'string' ? latest.description : ''
      if (claimState(latest, { now: currentMs }).kind === 'terminal') {
        return { status: latest, description: lastDescription, statuses }
      }
    }

    if (!seenVerify && currentMs >= prOpenedAtMs + verifyStartMs) {
      fail('verify', `no verify tick reached the PR within ${verifyStartMs}ms`, diagnose?.() ?? '')
    }
    if (currentMs >= prOpenedAtMs + verifyDoneMs) {
      const suffix = lastDescription ? `: last status "${lastDescription}"` : ''
      fail('verify', `verify did not finish within ${verifyDoneMs}ms${suffix}`, diagnose?.() ?? '')
    }
    await sleepMs(livePollMs)
  }
}

/** @param {{ statuses: CommitStatus[], verifyDescription: string, fail: FailFn }} opts @returns {{ outcome: 'receipt' | 'send-back' }} */
export function evaluateReviewStep({ statuses, verifyDescription, fail }) {
  const desc = typeof verifyDescription === 'string' ? verifyDescription : ''
  const receipt = latestStatusForContext(statuses, RECEIPT_CONTEXT)
  if (
    receipt &&
    receipt.state === 'success' &&
    typeof receipt.description === 'string' &&
    receipt.description.startsWith(RECEIPT_DESCRIPTION_PREFIX)
  ) {
    return { outcome: 'receipt' }
  }
  if (isSendBack(desc)) return { outcome: 'send-back' }
  if (desc.startsWith(VERIFY_DESCRIPTIONS.needsHuman) && desc.includes('extension-failed')) {
    fail('review', `verify review was unusable: ${desc}`)
  }
  if (receipt) {
    fail(
      'review',
      `${RECEIPT_CONTEXT} status lacks expected review receipt prefix (verify: ${desc})`,
    )
  }
  fail('review', `no verify review receipt or send-back (verify: ${desc})`)
}

/** @param {string} body @returns {string} */
function stripProofMarkers(body) {
  return body
    .split(/\r?\n/)
    .filter((line) => !line.includes(PROOF_MARKER) && !/<!--\s*boss-proof\/1\b/.test(line))
    .join('\n')
    .trim()
}

/** @param {{ sampleRepo: string, prNumber: number, headSha: string, verifiedAtMs: number, execJson: ExecJsonFn, now?: () => number, sleepMs: (ms: number) => Promise<void>, proofMs?: number, livePollMs?: number, log?: (line: string) => void, fail: FailFn }} opts @returns {Promise<{ outcome: 'page' | 'comment-fallback', page: string | null, commentUrl: string }>} */
export async function runProofStep({
  sampleRepo,
  prNumber,
  headSha,
  verifiedAtMs,
  execJson,
  now = () => Date.now(),
  sleepMs,
  proofMs = PROOF_MS,
  livePollMs = LIVE_POLL_MS,
  log,
  fail,
}) {
  const targetHead = headSha.toLowerCase()
  while (true) {
    const { data, stdout } = execJson(
      'proof',
      'gh',
      ['api', `repos/${sampleRepo}/issues/${prNumber}/comments`],
      'gh api issue comments',
    )
    if (!Array.isArray(data)) {
      return fail('proof', 'gh api issue comments did not return an array', stdout)
    }
    for (let i = data.length - 1; i >= 0; i -= 1) {
      const comment = data[i]
      if (!comment || typeof comment !== 'object') continue
      const body = /** @type {{ body?: unknown }} */ (comment).body
      if (typeof body !== 'string') continue
      const parsed = parseProofLine(body)
      if (!parsed || parsed.head !== targetHead) continue
      const htmlUrl = /** @type {{ html_url?: unknown }} */ (comment).html_url
      const fallbackUrl = /** @type {{ url?: unknown }} */ (comment).url
      const commentUrl =
        typeof htmlUrl === 'string' ? htmlUrl : typeof fallbackUrl === 'string' ? fallbackUrl : ''
      if (typeof parsed.page === 'string' && parsed.page.startsWith('https://')) {
        log?.(`proof: outcome=page page=${parsed.page} comment=${commentUrl}`)
        return { outcome: 'page', page: parsed.page, commentUrl }
      }
      if (parsed.page === null && stripProofMarkers(body).length > 0) {
        log?.(`proof: outcome=comment-fallback comment=${commentUrl}`)
        return { outcome: 'comment-fallback', page: null, commentUrl }
      }
    }
    if (now() >= verifiedAtMs + proofMs) {
      fail('proof', `no proof comment for head ${targetHead.slice(0, 12)} within ${proofMs}ms`)
    }
    await sleepMs(livePollMs)
  }
}

/** @param {{ sampleRepo: string, prNumber: number, branch: string, execChecked: ExecCheckedFn, requireExitZero: RequireExitZeroFn }} opts */
export function runPrCleanup({ sampleRepo, prNumber, branch, execChecked, requireExitZero }) {
  requireExitZero(
    'pr-cleanup',
    `gh pr close #${prNumber} (${branch})`,
    execChecked('pr-cleanup', 'gh', [
      'pr',
      'close',
      String(prNumber),
      '--repo',
      sampleRepo,
      '--delete-branch',
      '--comment',
      'Closed by fresh-install cleanup',
    ]),
  )
}

/** @param {{ homeDir: string, env: Record<string, string>, runCmd: (cmd: string, args: string[], opts?: { env?: Record<string, string>, timeout?: number }) => CommandResult, timeoutMs: number }} opts */
export function scrubLiveCredentials({ homeDir, env, runCmd, timeoutMs }) {
  try {
    runCmd('gh', ['auth', 'logout', '-h', 'github.com'], { env, timeout: timeoutMs })
  } catch {}
  for (const target of [
    path.join(homeDir, '.config', 'gh'),
    path.join(homeDir, '.git-credentials'),
    path.join(homeDir, '.claude', '.credentials.json'),
    path.join(homeDir, '.claude.json'),
    path.join(homeDir, '.config', 'claude'),
  ]) {
    try {
      fs.rmSync(target, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    } catch {}
  }
}

/** @param {Record<string, string>} env @returns {string} */
function readDaemonLogTail(env) {
  if (!env.XDG_STATE_HOME) return ''
  const logPath = path.join(env.XDG_STATE_HOME, 'bossanova', 'logs', 'bossd.log')
  if (!fs.existsSync(logPath)) return ''
  try {
    return fs.readFileSync(logPath, 'utf8').split(/\r?\n/).slice(-40).join('\n').trim()
  } catch {
    return ''
  }
}

/**
 * @param {{ verify: { description: string }, review: { outcome: string }, proof: { outcome: string }, plan: { hasAgentQuestion: boolean }, buildPr: { isDraft: boolean, prNumber: number, prUrl: string } }} liveOutcome
 * @returns {string}
 */
export function formatLiveSummary(liveOutcome) {
  const { verify, review, proof, plan, buildPr } = liveOutcome
  const planLabel = plan.hasAgentQuestion ? 'planned (agent-question)' : 'planned'
  const buildLabel = `${buildPr.isDraft ? 'draft' : 'ready'} #${buildPr.prNumber}`
  return `fresh-install: live summary verify=${verify.description} review=${review.outcome} proof=${proof.outcome} plan=${planLabel} build=${buildLabel} ${buildPr.prUrl}`
}

/**
 * @param {{ parentEnv: Record<string, string | undefined>, prefix: string, runId: string, forbiddenRepoFiles: readonly string[], execChecked: ExecCheckedFn, execJson: ExecJsonFn, requireExitZero: RequireExitZeroFn, runCmd: (cmd: string, args: string[], opts?: { env?: Record<string, string>, timeout?: number }) => CommandResult, resolveHostTool: (name: string) => string | null, buildBlankEnv: BuildBlankEnvFn, runStep: (name: string, fn: () => void | Promise<void>) => Promise<void>, now: () => number, sleepMs: (ms: number) => Promise<void>, verifyStartMs?: number, verifyDoneMs?: number, proofMs?: number, livePollMs?: number, labelsMs?: number, labelsPollMs?: number, planDoneMs?: number, buildDoneMs?: number, issuePollMs?: number, log: (line: string) => void, fail: FailFn, timeoutMs: number }} ctx
 */
export function createLiveRunner(ctx) {
  /** @type {{ ghToken: string, claudeToken: string, sampleRepo: string } | null} */
  let creds = null
  /** @type {{ prNumber: number, prUrl: string, headSha: string, branch: string } | null} */
  let openedPr = null
  /** @type {{ issueNumber: number, issueUrl: string } | null} */
  let openedIssue = null
  /** @type {number | null} */
  let matchedBuildPrNumber = null

  return {
    /** @param {(fn: (text: string) => string) => void} setRedactor */
    async loadCredentials(setRedactor) {
      await ctx.runStep('live-credentials', () => {
        creds = parseLiveCredentials(ctx.parentEnv, ctx.fail)
        setRedactor(createRedactor([creds.ghToken, creds.claudeToken]))
      })
    },
    /** @param {{ workDir: string, homeDir: string, shimsDir: string }} dirs */
    setupBlankHome({ workDir, homeDir, shimsDir }) {
      for (const tool of ['git', 'tmux']) {
        const hostPath = ctx.resolveHostTool(tool)
        if (!hostPath) ctx.fail('blank-home', `required host tool not found: ${tool}`)
        const linkPath = path.join(shimsDir, tool)
        if (!fs.existsSync(linkPath)) fs.symlinkSync(hostPath, linkPath)
      }
      /** @type {string[]} */
      const liveToolDirs = []
      for (const tool of ['node', 'gh', 'claude']) {
        const hostPath = ctx.resolveHostTool(tool)
        if (!hostPath) ctx.fail('blank-home', `required host tool not found: ${tool}`)
        liveToolDirs.push(path.dirname(hostPath))
      }
      return buildLiveEnv({
        prefix: ctx.prefix,
        workDir,
        homeDir,
        shimsDir,
        liveToolDirs,
        claudeToken: /** @type {{ claudeToken: string }} */ (creds).claudeToken,
        buildBlankEnv: ctx.buildBlankEnv,
        fail: ctx.fail,
      })
    },
    async runSetup() {
      const c = /** @type {{ ghToken: string, sampleRepo: string }} */ (creds)
      await ctx.runStep('gh-login', () =>
        runGhLogin({
          ghToken: c.ghToken,
          execChecked: ctx.execChecked,
          requireExitZero: ctx.requireExitZero,
        }),
      )
      await ctx.runStep('agent-cli', () =>
        runAgentCliCheck({ execChecked: ctx.execChecked, requireExitZero: ctx.requireExitZero }),
      )
      await ctx.runStep('sample-reset', () => {
        runSampleReset({
          sampleRepo: c.sampleRepo,
          execChecked: ctx.execChecked,
          execJson: ctx.execJson,
          requireExitZero: ctx.requireExitZero,
          fail: ctx.fail,
        })
      })
    },
    /** @param {string} sampleDir */
    cloneSample(sampleDir) {
      const c = /** @type {{ sampleRepo: string }} */ (creds)
      return cloneSampleRepo({
        sampleRepo: c.sampleRepo,
        sampleDir,
        forbiddenRepoFiles: ctx.forbiddenRepoFiles,
        execChecked: ctx.execChecked,
        requireExitZero: ctx.requireExitZero,
        fail: ctx.fail,
      })
    },
    /** @param {string} sampleDir @param {Record<string, string>} env */
    async runPrSteps(sampleDir, env) {
      const c = /** @type {{ sampleRepo: string }} */ (creds)
      const foundSource = findSourceFile(sampleDir)
      const sourceFile = foundSource
        ? path.relative(sampleDir, foundSource).split(path.sep).join('/')
        : null
      /** @type {{ prNumber: number, prUrl: string, headSha: string, branch: string }} */
      let pr = { prNumber: 0, prUrl: '', headSha: '', branch: '' }
      let prOpenedAtMs = 0
      await ctx.runStep('open-pr', () => {
        pr = runOpenPr({
          sampleRepo: c.sampleRepo,
          sampleDir,
          runId: ctx.runId,
          execChecked: ctx.execChecked,
          requireExitZero: ctx.requireExitZero,
          fail: ctx.fail,
        })
        prOpenedAtMs = ctx.now()
        openedPr = pr
        ctx.log(`open-pr: opened ${pr.prUrl} (head=${pr.headSha.slice(0, 12)})`)
      })
      await ctx.runStep('queue-labels', async () => {
        await runQueueLabelsStep({
          sampleRepo: c.sampleRepo,
          execJson: ctx.execJson,
          now: ctx.now,
          sleepMs: ctx.sleepMs,
          labelsMs: ctx.labelsMs,
          labelsPollMs: ctx.labelsPollMs,
          fail: ctx.fail,
          log: ctx.log,
        })
      })
      /** @type {{ issueNumber: number, issueUrl: string, labelledAtMs: number }} */
      let issue = { issueNumber: 0, issueUrl: '', labelledAtMs: 0 }
      await ctx.runStep('issue-open', () => {
        issue = runIssueOpenStep({
          sampleRepo: c.sampleRepo,
          runId: ctx.runId,
          execChecked: ctx.execChecked,
          requireExitZero: ctx.requireExitZero,
          now: ctx.now,
          fail: ctx.fail,
          log: ctx.log,
        })
        openedIssue = { issueNumber: issue.issueNumber, issueUrl: issue.issueUrl }
      })
      /** @type {{ status: CommitStatus & { updatedAt: string }, description: string, statuses: CommitStatus[] }} */
      let verify = { status: { updatedAt: '' }, description: '', statuses: [] }
      let verifiedAtMs = 0
      await ctx.runStep('verify', async () => {
        verify = await runVerifyStep({
          sampleRepo: c.sampleRepo,
          headSha: pr.headSha,
          prOpenedAtMs,
          execJson: ctx.execJson,
          now: ctx.now,
          sleepMs: ctx.sleepMs,
          verifyStartMs: ctx.verifyStartMs,
          verifyDoneMs: ctx.verifyDoneMs,
          livePollMs: ctx.livePollMs,
          fail: ctx.fail,
          diagnose: () => readDaemonLogTail(env),
        })
        verifiedAtMs = ctx.now()
      })
      /** @type {{ outcome: 'receipt' | 'send-back' }} */
      let review = { outcome: 'receipt' }
      await ctx.runStep('review', () => {
        review = evaluateReviewStep({
          statuses: verify.statuses,
          verifyDescription: verify.description,
          fail: ctx.fail,
        })
      })
      /** @type {{ outcome: 'page' | 'comment-fallback', page: string | null, commentUrl: string }} */
      let proof = { outcome: 'comment-fallback', page: null, commentUrl: '' }
      await ctx.runStep('proof', async () => {
        proof = await runProofStep({
          sampleRepo: c.sampleRepo,
          prNumber: pr.prNumber,
          headSha: pr.headSha,
          verifiedAtMs,
          execJson: ctx.execJson,
          now: ctx.now,
          sleepMs: ctx.sleepMs,
          proofMs: ctx.proofMs,
          livePollMs: ctx.livePollMs,
          log: ctx.log,
          fail: ctx.fail,
        })
      })
      /** @type {{ plannedAtMs: number, hasAgentQuestion: boolean, labels: string[] }} */
      let plan = { plannedAtMs: 0, hasAgentQuestion: false, labels: [] }
      await ctx.runStep('plan', async () => {
        plan = await runPlanStep({
          sampleRepo: c.sampleRepo,
          issueNumber: issue.issueNumber,
          issueUrl: issue.issueUrl,
          labelledAtMs: issue.labelledAtMs,
          execJson: ctx.execJson,
          now: ctx.now,
          sleepMs: ctx.sleepMs,
          planDoneMs: ctx.planDoneMs,
          issuePollMs: ctx.issuePollMs,
          fail: ctx.fail,
          log: ctx.log,
          diagnose: () => readDaemonLogTail(env),
        })
      })
      /** @type {{ prNumber: number, prUrl: string, headRefName: string, isDraft: boolean }} */
      let buildPr = { prNumber: 0, prUrl: '', headRefName: '', isDraft: false }
      await ctx.runStep('build-pr', async () => {
        buildPr = await runBuildPrStep({
          sampleRepo: c.sampleRepo,
          issueNumber: issue.issueNumber,
          issueUrl: issue.issueUrl,
          plannedAtMs: plan.plannedAtMs,
          sourceFile,
          execJson: ctx.execJson,
          now: ctx.now,
          sleepMs: ctx.sleepMs,
          buildDoneMs: ctx.buildDoneMs,
          issuePollMs: ctx.issuePollMs,
          onMatchedPr: (m) => {
            matchedBuildPrNumber = m.prNumber
          },
          fail: ctx.fail,
          log: ctx.log,
          diagnose: () => readDaemonLogTail(env),
        })
      })
      return { pr, verify, review, proof, issue, plan, buildPr }
    },
    formatSummary: formatLiveSummary,
    /** @param {boolean} failed @param {() => void} onCleanupFailed @param {(err: unknown) => unknown} redactError */
    async cleanupPr(failed, onCleanupFailed, redactError) {
      if (!openedPr || !creds) return
      const opts = {
        sampleRepo: creds.sampleRepo,
        prNumber: openedPr.prNumber,
        branch: openedPr.branch,
        execChecked: ctx.execChecked,
        requireExitZero: ctx.requireExitZero,
      }
      if (!failed) {
        try {
          await ctx.runStep('pr-cleanup', () => runPrCleanup(opts))
        } catch (cleanupErr) {
          onCleanupFailed()
          throw redactError(cleanupErr)
        }
        return
      }
      try {
        runPrCleanup(opts)
      } catch {}
    },
    /** @param {boolean} failed @param {() => void} onCleanupFailed @param {(err: unknown) => unknown} redactError */
    async cleanupIssue(failed, onCleanupFailed, redactError) {
      if (!creds || (!openedIssue && !matchedBuildPrNumber)) return
      const opts = {
        sampleRepo: creds.sampleRepo,
        issueNumber: openedIssue?.issueNumber ?? null,
        buildPrNumber: matchedBuildPrNumber,
        execChecked: ctx.execChecked,
        log: ctx.log,
      }
      if (!failed) {
        try {
          await ctx.runStep('issue-cleanup', () => runIssueCleanup({ ...opts, fail: ctx.fail }))
        } catch (cleanupErr) {
          onCleanupFailed()
          throw redactError(cleanupErr)
        }
        return
      }
      try {
        runIssueCleanup(opts)
      } catch {}
    },
    /** @param {string} homeDir @param {Record<string, string>} env */
    scrubCredentials(homeDir, env) {
      scrubLiveCredentials({ homeDir, env, runCmd: ctx.runCmd, timeoutMs: ctx.timeoutMs })
    },
  }
}
