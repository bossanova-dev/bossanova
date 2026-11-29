#!/usr/bin/env node

// Fresh-install harness for BOS-2680 (part a): stages a Homebrew-layout release
// install from this tree (or --artifacts) and verifies zero-config registration
// defaults inside a blank HOME with no credentials or prior Bossanova config.

import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { pluginSumLines } from './gen-plugin-sums.mjs'

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')

export const DEFAULT_VERSION = 'v0.0.0'
export const DEFAULT_SAMPLE_ORIGIN = 'https://github.com/bossanova-dev/fresh-install-sample.git'
export const DEFAULT_FORMULA_PATH = path.join(REPO_ROOT, 'infra/homebrew/bossanova.rb')

export const FORBIDDEN_ENV_PREFIXES = Object.freeze([
  'BOSS_',
  'BOSSD_',
  'GH_',
  'LINEAR_',
  'ANTHROPIC_',
  'OPENAI_',
])
export const FORBIDDEN_ENV_EXACT = new Set(['BOSS_SOCKET'])
export const REQUIRED_STAGES = Object.freeze(['plan', 'build', 'verify'])
export const FORBIDDEN_STAGES = Object.freeze(['retro'])
export const DEFAULTS_MARKER = 'boss-defaults'

export const COMMAND_TIMEOUT_MS = 60_000
export const BUILD_TIMEOUT_MS = 300_000
export const DAEMON_SOCKET_BUDGET_MS = 30_000
export const REGISTER_STEP_BUDGET_MS = 60_000
export const OVERALL_BUDGET_MS = 300_000

const TMUX_SIZE = ['120', '40']
const DEFAULT_POLL_MS = 200
const DEFAULT_KEY_DELAY_MS = 150
const DEFAULT_SETTLE_POLLS = 5

const CORE_BINARIES = Object.freeze([
  { name: 'boss', pkg: './services/boss/cmd/boss' },
  { name: 'bossd', pkg: './services/bossd/cmd' },
  { name: 'boss-mcp', pkg: './services/mcp/cmd' },
])
const FORBIDDEN_REPO_FILES = Object.freeze([
  '.boss-project.json',
  '.boss-skills.json',
  '.mcp.json',
  '.claude',
  '.codex',
])
const SYSTEM_PATH_DIRS = Object.freeze(['/usr/bin', '/bin', '/usr/sbin', '/sbin'])
const MISSING_PLIST_LINE = /FAIL LaunchAgent plist .*: no such file or directory/i
const DOCTOR_UNHEALTHY_LINE =
  /(?:\b(?:FAIL|ERROR)\b|[✗×])|^\s*(?:service PATH:\s*stale\b|staged bossd:.*—\s*stale\b|running executable:.*—\s*(?:not running|stale)\b|protected root\b.+:\s*(?:denied|blocked|error)\b|credential sharing:\s*(?:revoked|unenrolled|enrollment_expired|enrollment_pending|bootstrap_unpinned)\b)/i

/** @typedef {{ status: number | null, stdout: string, stderr: string, timedOut: boolean, error?: Error | null }} CommandResult */
/** @typedef {(cmd: string, args: string[], opts?: { cwd?: string, env?: Record<string, string>, timeout?: number }) => CommandResult} CommandRunner */

export class FreshInstallStepError extends Error {
  /** @param {string} step @param {string} detail @param {string} [output] */
  constructor(step, detail, output = '') {
    super(`fresh-install: step ${step} failed: ${detail}`)
    this.name = 'FreshInstallStepError'
    this.step = step
    this.detail = detail
    this.output = output
  }
}

/** @param {string} step @param {string} detail @param {string} [output] @returns {never} */
function fail(step, detail, output = '') {
  throw new FreshInstallStepError(step, detail, output)
}

/** @param {FreshInstallStepError} err @returns {string} */
export function formatStepFailure(err) {
  return `fresh-install: step ${err.step} failed: ${err.detail}`
}

/** @param {string} [platform] @param {string} [arch] @returns {{ goos: string, goarch: string }} */
export function hostPlatformArch(platform = process.platform, arch = process.arch) {
  /** @type {Record<string, string>} */
  const osMap = { darwin: 'darwin', linux: 'linux' }
  /** @type {Record<string, string>} */
  const archMap = { arm64: 'arm64', x64: 'amd64' }
  const goos = osMap[platform]
  const goarch = archMap[arch]
  if (!goos || !goarch) throw new Error(`unsupported host platform/arch: ${platform}/${arch}`)
  return { goos, goarch }
}

/**
 * Parse `%w[...]` plugin list from `def install` in the Homebrew formula.
 * @param {string} [formulaPath]
 * @param {(filePath: string, encoding: BufferEncoding) => string} [readFile]
 * @returns {string[]}
 */
export function parseFormulaPlugins(
  formulaPath = DEFAULT_FORMULA_PATH,
  readFile = (p, enc) => fs.readFileSync(p, enc),
) {
  const source = readFile(formulaPath, 'utf8')
  const match = /def\s+install\b([\s\S]*?)(?:\n\s*def\s+\w+|\n\s*test\s+do\b|\nend\s*$)/.exec(
    source,
  )
  const arr = /%w\[([^\]]+)\]/.exec(match ? match[1] : '')
  if (!arr) throw new Error(`missing %w[...] plugin array in def install block of ${formulaPath}`)
  const plugins = arr[1].trim().split(/\s+/).filter(Boolean)
  if (!plugins.length) throw new Error(`empty %w[...] plugin array in ${formulaPath}`)
  return plugins
}

/** @type {CommandRunner} */
export function defaultRunCommand(cmd, args, opts = {}) {
  const res = spawnSync(cmd, args, {
    cwd: opts.cwd,
    env: opts.env,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
    timeout: opts.timeout ?? COMMAND_TIMEOUT_MS,
  })
  const errCode = /** @type {{ code?: string } | undefined} */ (res.error)?.code
  return {
    status: res.status,
    stdout: typeof res.stdout === 'string' ? res.stdout : '',
    stderr: typeof res.stderr === 'string' ? res.stderr : '',
    timedOut: errCode === 'ETIMEDOUT',
    error: res.error ?? null,
  }
}

function combineOutput(res) {
  return [res.stdout, res.stderr].filter(Boolean).join('\n').trim()
}

function requireExitZero(step, label, res) {
  if (res.status !== 0) fail(step, `${label} exited ${res.status}`, combineOutput(res))
}

function parseJsonOutput(step, label, text) {
  try {
    return JSON.parse(text)
  } catch (err) {
    fail(step, `invalid JSON from ${label}: ${/** @type {Error} */ (err).message}`, text)
  }
}

/**
 * Stage a Homebrew-layout prefix either from `--artifacts` or by building from this tree.
 * @param {{ outDir: string, version?: string, artifactsDir?: string, formulaPath?: string, repoRoot?: string, platform?: string, arch?: string, runCmd?: CommandRunner, now?: () => Date, log?: (line: string) => void }} options
 */
export function stageInstall({
  outDir,
  version = DEFAULT_VERSION,
  artifactsDir,
  formulaPath = DEFAULT_FORMULA_PATH,
  repoRoot = REPO_ROOT,
  platform = process.platform,
  arch = process.arch,
  runCmd = defaultRunCommand,
  now = () => new Date(),
  log = (line) => console.log(line),
}) {
  if (!outDir) throw new Error('stage requires --out <prefix>')
  const absOut = path.resolve(outDir)
  const binDir = path.join(absOut, 'bin')
  const pluginsDir = path.join(absOut, 'libexec', 'plugins')
  const plugins = parseFormulaPlugins(formulaPath)
  fs.mkdirSync(binDir, { recursive: true })
  fs.mkdirSync(pluginsDir, { recursive: true })

  if (artifactsDir) {
    const absArtifacts = path.resolve(artifactsDir)
    const { goos, goarch } = hostPlatformArch(platform, arch)
    const suffix = `${goos}-${goarch}`
    const copyBin = (name, destDir) => {
      const src = path.join(absArtifacts, `${name}-${suffix}`)
      if (!fs.existsSync(src)) throw new Error(`missing release artifact: ${src}`)
      const dest = path.join(destDir, name)
      fs.copyFileSync(src, dest)
      fs.chmodSync(dest, 0o755)
    }
    for (const bin of CORE_BINARIES) copyBin(bin.name, binDir)
    for (const plugin of plugins) copyBin(plugin, pluginsDir)
  } else {
    const rev = runCmd('git', ['rev-parse', '--short', 'HEAD'], {
      cwd: repoRoot,
      env: /** @type {Record<string, string>} */ (process.env),
      timeout: COMMAND_TIMEOUT_MS,
    })
    const commit = rev.status === 0 && rev.stdout.trim() ? rev.stdout.trim() : 'unknown'
    const date = now()
      .toISOString()
      .replace(/\.\d{3}Z$/, 'Z')
    const pkg = 'github.com/recurser/bossalib/kit/buildinfo'
    const ldflags = `-s -w -X ${pkg}.Version=${version} -X ${pkg}.Commit=${commit} -X ${pkg}.Date=${date}`
    const buildEnv = /** @type {Record<string, string>} */ ({ ...process.env, CGO_ENABLED: '0' })
    const targets = [
      ...CORE_BINARIES.map((b) => ({ name: b.name, pkg: b.pkg, dest: path.join(binDir, b.name) })),
      ...plugins.map((p) => ({ name: p, pkg: `./plugins/${p}`, dest: path.join(pluginsDir, p) })),
    ]
    for (const target of targets) {
      log(`stage: building ${target.name} (${version})`)
      const res = runCmd('go', ['build', '-ldflags', ldflags, '-o', target.dest, target.pkg], {
        cwd: repoRoot,
        env: buildEnv,
        timeout: BUILD_TIMEOUT_MS,
      })
      if (res.status !== 0) {
        throw new Error(`go build failed for ${target.name} (${target.pkg}): ${combineOutput(res)}`)
      }
      fs.chmodSync(target.dest, 0o755)
    }
  }

  const checksumsPath = path.join(pluginsDir, 'plugins.sum')
  const header = '# bossd plugin checksums (generated by scripts/release/gen-plugin-sums.mjs)\n'
  fs.writeFileSync(checksumsPath, `${header}${pluginSumLines(pluginsDir).join('\n')}\n`)
  log(`stage: staged ${CORE_BINARIES.length} binaries and ${plugins.length} plugins into ${absOut}`)
  return { outDir: absOut, binDir, pluginsDir, plugins, checksumsPath }
}

/**
 * Build a fresh child environment from scratch (never copying process.env).
 * @param {{ prefix: string, workDir: string, homeDir: string, shimsDir?: string, hostToolDirs?: string[], lang?: string }} options
 * @returns {Record<string, string>}
 */
export function buildBlankEnv({
  prefix,
  workDir,
  homeDir,
  shimsDir,
  hostToolDirs = [],
  lang = 'C.UTF-8',
}) {
  const pathParts = [
    path.join(prefix, 'bin'),
    ...(shimsDir ? [shimsDir] : []),
    ...hostToolDirs,
    ...SYSTEM_PATH_DIRS,
  ].filter((dir, idx, list) => Boolean(dir) && list.indexOf(dir) === idx)

  return {
    HOME: homeDir,
    XDG_CONFIG_HOME: path.join(homeDir, '.config'),
    XDG_DATA_HOME: path.join(homeDir, '.local', 'share'),
    XDG_STATE_HOME: path.join(homeDir, '.local', 'state'),
    XDG_CACHE_HOME: path.join(homeDir, '.cache'),
    TMPDIR: path.join(workDir, 'tmp'),
    TERM: 'xterm-256color',
    LANG: lang,
    GIT_CONFIG_NOSYSTEM: '1',
    PATH: pathParts.join(path.delimiter),
  }
}

/** @param {Record<string, string>} env */
export function assertCleanEnv(env) {
  const bad = Object.keys(env).filter(
    (k) => FORBIDDEN_ENV_EXACT.has(k) || FORBIDDEN_ENV_PREFIXES.some((p) => k.startsWith(p)),
  )
  if (bad.length) fail('blank-home', `forbidden env variables: ${bad.sort().join(', ')}`)
}

/** @param {string} name @returns {string | null} */
export function defaultResolveHostTool(name) {
  if (name === 'node') return process.execPath
  for (const dir of (process.env.PATH ?? '').split(path.delimiter)) {
    if (!dir) continue
    const candidate = path.join(dir, name)
    try {
      fs.accessSync(candidate, fs.constants.X_OK)
      if (fs.statSync(candidate).isFile()) return candidate
    } catch {
      // keep searching
    }
  }
  return null
}

/** @param {string} homeDir @param {Record<string, string>} env @param {string} [platform] @returns {string} */
export function defaultDaemonSocketPath(homeDir, env, platform = process.platform) {
  if (platform === 'darwin') {
    return path.join(homeDir, 'Library', 'Application Support', 'bossanova', 'bossd.sock')
  }
  return path.join(env.XDG_CONFIG_HOME || path.join(homeDir, '.config'), 'bossanova', 'bossd.sock')
}

function stripAnsi(text) {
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

/** @param {string} logText @param {{ stage: string, jobName: string }} target @returns {string | null} */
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

function canonicalPath(p) {
  try {
    return fs.realpathSync(p)
  } catch {
    return path.resolve(p)
  }
}

function defaultSleepMs(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

function findInstalledSkillConfig(homeDir) {
  const skillsRoot = path.join(homeDir, '.claude', 'skills')
  const preferred = path.join(skillsRoot, 'boss-build', 'toolbox', 'skill-config.mjs')
  if (fs.existsSync(preferred)) return preferred
  if (!fs.existsSync(skillsRoot)) return null
  try {
    const entries = fs.readdirSync(skillsRoot, { withFileTypes: true })
    for (const entry of entries.sort((a, b) => a.name.localeCompare(b.name))) {
      if (!entry.isDirectory()) continue
      const candidate = path.join(skillsRoot, entry.name, 'toolbox', 'skill-config.mjs')
      if (fs.existsSync(candidate)) return candidate
    }
  } catch {
    return null
  }
  return null
}

function classifyRepoAddScreen(pane, submittedDetails) {
  const clean = stripAnsi(pane)
  if (!clean.trim()) return 'empty'
  if (clean.includes('Repository registered!')) return 'done'
  if (clean.includes('[enter] settings') && clean.includes('[a]dd')) return 'done'
  if (submittedDetails && clean.includes('You have no active sessions')) return 'done'
  if (clean.includes('Loading repositories')) return 'submitting'
  if (clean.includes('Waiting for bossd to shut down') || clean.includes('Restarting daemon')) {
    return 'submitting'
  }
  if (clean.includes('Open project') && clean.includes('Clone from URL')) return 'source'
  if (clean.includes('Validating ')) return 'validating'
  if (clean.includes('Add a local repository') && clean.includes('Trust this repository?')) {
    return 'details'
  }
  if (clean.includes('Add a local repository') && clean.includes('Path')) return 'path'
  if (submittedDetails && clean.includes('Add a local repository')) return 'submitting'
  return 'unexpected'
}

async function driveRepoAddTui(opts) {
  const { stepName, tmuxSocket, sessionName, bossBin, repoPath, trust, env, runCmd, sleepMs } = opts
  const tmux = (...args) =>
    runCmd('tmux', ['-L', tmuxSocket, ...args], { env, timeout: COMMAND_TIMEOUT_MS })
  const sendKeys = async (...keys) => {
    requireExitZero(stepName, 'tmux send-keys', tmux('send-keys', '-t', sessionName, ...keys))
    if (opts.keyDelayMs > 0) await sleepMs(opts.keyDelayMs)
  }

  const startRes = tmux(
    'new-session',
    '-d',
    '-s',
    sessionName,
    '-x',
    TMUX_SIZE[0],
    '-y',
    TMUX_SIZE[1],
    bossBin,
    'repo',
    'add',
  )
  requireExitZero(stepName, 'tmux new-session (boss repo add)', startRes)

  const deadline = Date.now() + opts.budgetMs
  let sourceSent = false
  let pathSent = false
  let detailsSent = false
  let unexpectedStreak = 0
  let lastPane = ''

  try {
    while (Date.now() <= deadline) {
      const cap = tmux('capture-pane', '-p', '-t', sessionName)
      if (cap.status !== 0) {
        if (detailsSent) return
        const msg = `tmux capture-pane exited ${cap.status} before registration completed`
        fail(stepName, msg, lastPane || combineOutput(cap))
      }
      lastPane = cap.stdout
      const screen = classifyRepoAddScreen(lastPane, detailsSent)

      if (screen === 'done') return
      if (screen === 'empty' || screen === 'validating' || screen === 'submitting') {
        unexpectedStreak = 0
        await sleepMs(opts.pollIntervalMs)
        continue
      }
      if (screen === 'source' && !sourceSent) {
        unexpectedStreak = 0
        sourceSent = true
        await sendKeys('Enter')
        continue
      }
      if (screen === 'path' && !pathSent) {
        unexpectedStreak = 0
        pathSent = true
        await sendKeys('C-e')
        await sendKeys('C-u')
        await sendKeys('-l', repoPath)
        await sendKeys('Enter')
        continue
      }
      if (screen === 'details' && !detailsSent) {
        unexpectedStreak = 0
        detailsSent = true
        await sendKeys('Enter') // Name
        await sendKeys('Enter') // Setup command
        if (trust) await sendKeys('Left') // Trust this repository?: No -> Yes
        await sendKeys('Enter')
        await sendKeys('Enter') // Merge strategy
        await sendKeys('Enter') // Automation
        await sendKeys('Enter') // Add Repository
        continue
      }
      const alreadyHandled =
        (screen === 'source' && sourceSent) ||
        (screen === 'path' && pathSent) ||
        (screen === 'details' && detailsSent)
      if (alreadyHandled) {
        await sleepMs(opts.pollIntervalMs)
        continue
      }
      unexpectedStreak += 1
      if (unexpectedStreak >= opts.paneSettlePolls) {
        fail(stepName, 'unexpected screen during boss repo add', lastPane.trim())
      }
      await sleepMs(opts.pollIntervalMs)
    }
    fail(stepName, `boss repo add timed out after ${opts.budgetMs}ms`, lastPane.trim())
  } finally {
    tmux('kill-session', '-t', sessionName)
  }
}

function initSampleGitRepo(repoDir, sampleOrigin, execChecked) {
  fs.mkdirSync(path.join(repoDir, 'src'), { recursive: true })
  fs.writeFileSync(path.join(repoDir, 'README.md'), '# Fresh Install Sample\n')
  fs.writeFileSync(path.join(repoDir, 'src', 'index.txt'), 'hello bossanova\n')
  const gitSteps = [
    ['init', '-b', 'main'],
    ['config', 'user.name', 'Fresh Install'],
    ['config', 'user.email', 'fresh-install@example.test'],
    ['-c', 'commit.gpgsign=false', 'add', '.'],
    ['-c', 'commit.gpgsign=false', 'commit', '-m', 'Initial commit'],
    ['remote', 'add', 'origin', sampleOrigin],
  ]
  for (const args of gitSteps) {
    requireExitZero(
      'sample-repo',
      `git ${args.join(' ')}`,
      execChecked('sample-repo', 'git', args, { cwd: repoDir }),
    )
  }
  for (const forbidden of FORBIDDEN_REPO_FILES) {
    if (fs.existsSync(path.join(repoDir, forbidden))) {
      fail('sample-repo', `sample repo unexpectedly contains config: ${forbidden}`)
    }
  }
}

function verifyRepoDefaults(repo, stdout) {
  const autoMerge = typeof repo.canAutoMerge === 'boolean' ? repo.canAutoMerge : repo.can_auto_merge
  const autoRepair =
    typeof repo.canAutoRepair === 'boolean' ? repo.canAutoRepair : repo.can_auto_repair
  const isTrusted = typeof repo.isTrusted === 'boolean' ? repo.isTrusted : repo.is_trusted
  if (autoMerge !== false)
    fail('repo-defaults', `expected auto-merge false, got ${autoMerge}`, stdout)
  if (autoRepair !== true)
    fail('repo-defaults', `expected auto-repair true, got ${autoRepair}`, stdout)
  if (isTrusted !== false)
    fail('repo-defaults', `expected isTrusted false, got ${isTrusted}`, stdout)
}

function verifyStageCrons(jobs, stdout, daemonLogText) {
  if (!Array.isArray(jobs)) fail('stage-crons', 'boss cron ls did not return array', stdout)
  const matchStage = (stage) =>
    jobs.find((j) => {
      const prompt = typeof j.prompt === 'string' ? j.prompt.trim() : ''
      return (
        j.name === `factory-${stage}` || prompt === `/boss-${stage}` || prompt === `$boss-${stage}`
      )
    })
  for (const forbidden of FORBIDDEN_STAGES) {
    const hit = matchStage(forbidden)
    if (hit) fail('stage-crons', `unexpected ${forbidden} stage cron seeded (${hit.name})`, stdout)
  }
  for (const stage of REQUIRED_STAGES) {
    const jobName = `factory-${stage}`
    const job = matchStage(stage)
    if (!job)
      fail('stage-crons', `missing required default stage cron: ${stage} (${jobName})`, stdout)
    if (job.managed_by !== DEFAULTS_MARKER) {
      fail(
        'stage-crons',
        `${stage} (${job.name}) managed_by=${job.managed_by}, want ${DEFAULTS_MARKER}`,
        stdout,
      )
    }
    if (job.enabled !== true) {
      const reason =
        job.disabled_reason ||
        job.reason ||
        findDisabledStageReason(daemonLogText, { stage, jobName }) ||
        'no preflight reason recorded in bossd.log'
      fail('stage-crons', `stage cron ${stage} (${job.name}) disabled: ${reason}`, stdout)
    }
  }
}

/**
 * Run the full fresh-install scenario as an ordered list of named steps.
 * @param {{ prefix: string, workDir?: string, sampleOrigin?: string, version?: string, keep?: boolean, formulaPath?: string, platform?: string, runCmd?: CommandRunner, resolveHostTool?: (name: string) => string | null, socketExists?: (socketPath: string) => boolean, sleepMs?: (ms: number) => Promise<void>, daemonSocketBudgetMs?: number, registerBudgetMs?: number, pollIntervalMs?: number, keyDelayMs?: number, paneSettlePolls?: number, log?: (line: string) => void, onTeardown?: (info: { workDir: string, failed: boolean, kept: boolean }) => void }} options
 */
export async function runScenario(options) {
  const {
    prefix,
    workDir: requestedWorkDir,
    sampleOrigin = DEFAULT_SAMPLE_ORIGIN,
    version,
    keep = false,
    formulaPath = DEFAULT_FORMULA_PATH,
    platform = process.platform,
    runCmd = defaultRunCommand,
    resolveHostTool = defaultResolveHostTool,
    socketExists = (p) => fs.existsSync(p),
    sleepMs = defaultSleepMs,
    daemonSocketBudgetMs = DAEMON_SOCKET_BUDGET_MS,
    registerBudgetMs = REGISTER_STEP_BUDGET_MS,
    pollIntervalMs = DEFAULT_POLL_MS,
    keyDelayMs = DEFAULT_KEY_DELAY_MS,
    paneSettlePolls = DEFAULT_SETTLE_POLLS,
    log = (line) => console.log(line),
    onTeardown,
  } = options

  if (!prefix) fail('blank-home', 'missing --prefix <dir>')
  const absPrefix = path.resolve(prefix)
  const bossBin = path.join(absPrefix, 'bin', 'boss')
  const tmuxSocket = `bfi-${process.pid}`
  /** @type {Array<{ name: string, durationMs: number }>} */
  const completedSteps = []
  /** @type {Array<{ step: string, label: string, timedOut: boolean, stdout: string, stderr: string, output: string }>} */
  const nonTuiCommands = []

  let workDir = ''
  let homeDir = ''
  let sampleDir = ''
  let trustedDir = ''
  /** @type {Record<string, string>} */
  let env = {}
  let sampleRepoId = ''
  let failed = false

  const execChecked = (step, cmd, args, opts = {}) => {
    const res = runCmd(cmd, args, {
      cwd: opts.cwd,
      env,
      timeout: opts.timeout ?? COMMAND_TIMEOUT_MS,
    })
    nonTuiCommands.push({
      step,
      label: `${path.basename(cmd)} ${args.join(' ')}`.trim(),
      timedOut: Boolean(res.timedOut),
      stdout: res.stdout,
      stderr: res.stderr,
      output: combineOutput(res),
    })
    return res
  }

  const execJson = (step, cmd, args, label, opts = {}) => {
    const res = execChecked(step, cmd, args, opts)
    requireExitZero(step, label, res)
    return { data: parseJsonOutput(step, label, res.stdout), stdout: res.stdout }
  }

  const runStep = async (name, fn) => {
    const startMs = Date.now()
    await fn()
    const durationMs = Date.now() - startMs
    completedSteps.push({ name, durationMs })
    log(`fresh-install: step ${name} ok (${durationMs}ms)`)
  }

  const tuiOpts = (stepName, sessionName, repoPath, trust) => ({
    stepName,
    tmuxSocket,
    sessionName,
    bossBin,
    repoPath,
    trust,
    env,
    runCmd,
    sleepMs,
    budgetMs: registerBudgetMs,
    pollIntervalMs,
    keyDelayMs,
    paneSettlePolls,
  })

  try {
    await runStep('blank-home', () => {
      if (requestedWorkDir) {
        const resolved = path.resolve(requestedWorkDir)
        if (fs.existsSync(resolved)) {
          if (!fs.statSync(resolved).isDirectory())
            fail('blank-home', `work path is not a directory: ${resolved}`)
          const entries = fs.readdirSync(resolved)
          if (entries.length) fail('blank-home', `work dir not empty: ${entries.join(', ')}`)
        }
        workDir = resolved
      } else {
        workDir = fs.mkdtempSync(path.join('/tmp', 'bfi-'))
      }
      homeDir = path.join(workDir, 'home')
      const shimsDir = path.join(workDir, 'shims')
      sampleDir = path.join(workDir, 'sample')
      trustedDir = path.join(workDir, 'sample-trusted')
      fs.mkdirSync(homeDir, { recursive: true })
      fs.mkdirSync(path.join(workDir, 'tmp'), { recursive: true })
      fs.mkdirSync(shimsDir, { recursive: true })
      for (const tool of ['git', 'tmux', 'node']) {
        const hostPath = resolveHostTool(tool)
        if (!hostPath) fail('blank-home', `required host tool not found: ${tool}`)
        const linkPath = path.join(shimsDir, tool)
        if (!fs.existsSync(linkPath)) fs.symlinkSync(hostPath, linkPath)
      }
      // Non-executing claude CLI shim so bossd LookPath("claude") succeeds without credentials.
      fs.writeFileSync(path.join(shimsDir, 'claude'), '#!/bin/sh\nexit 0\n', { mode: 0o755 })

      env = buildBlankEnv({ prefix: absPrefix, workDir, homeDir, shimsDir })
      assertCleanEnv(env)
      const keys = Object.keys(env).sort().join(', ')
      log(`blank-home: env keys=[${keys}] HOME=${env.HOME} PATH=${env.PATH}`)
    })

    await runStep('install', () => {
      const ver = execChecked('install', bossBin, ['version'])
      requireExitZero('install', 'boss version', ver)
      const verOut = ver.stdout.trim()
      const versionMatches = version ? verOut.includes(version) : /\bv\d+\.\d+\.\d+\b/.test(verOut)
      if (!verOut.includes('boss') || !versionMatches) {
        fail('install', `boss version missing release stamp: ${verOut}`, verOut)
      }
      const pluginsDir = path.join(absPrefix, 'libexec', 'plugins')
      const sumPath = path.join(pluginsDir, 'plugins.sum')
      if (!fs.existsSync(sumPath)) fail('install', `missing plugins.sum at ${sumPath}`)
      const sumText = fs.readFileSync(sumPath, 'utf8')
      for (const plugin of parseFormulaPlugins(formulaPath)) {
        const pluginPath = path.join(pluginsDir, plugin)
        if (!fs.existsSync(pluginPath)) fail('install', `missing plugin binary: ${pluginPath}`)
        if (!new RegExp(`^[0-9a-f]{64}  ${plugin}$`, 'm').test(sumText)) {
          fail('install', `plugin ${plugin} missing from ${sumPath}`)
        }
      }
    })

    await runStep('sample-repo', () => {
      initSampleGitRepo(sampleDir, sampleOrigin, execChecked)
      const trustedOrigin = sampleOrigin.replace(/(\.git)?\/?$/, '-trusted$1')
      initSampleGitRepo(trustedDir, trustedOrigin, execChecked)
    })

    await runStep('daemon', async () => {
      const startRes = execChecked('daemon', bossBin, ['daemon', 'start', '--detached'])
      requireExitZero('daemon', 'boss daemon start --detached', startRes)
      const socketPath = defaultDaemonSocketPath(homeDir, env, platform)
      const deadline = Date.now() + daemonSocketBudgetMs
      while (!socketExists(socketPath)) {
        if (Date.now() >= deadline) {
          fail(
            'daemon',
            `socket ${socketPath} not ready within ${daemonSocketBudgetMs}ms`,
            combineOutput(startRes),
          )
        }
        await sleepMs(pollIntervalMs)
      }
      const doctor = execChecked('daemon', bossBin, ['daemon', 'doctor'])
      if (doctor.status !== 0) {
        const out = combineOutput(doctor)
        const lines = out.split(/\r?\n/)
        const failLines = lines.filter((l) => DOCTOR_UNHEALTHY_LINE.test(l))
        const other = failLines.find((l) => !MISSING_PLIST_LINE.test(l))
        const ok = platform === 'darwin' && !other && failLines.length > 0
        if (!ok || !/daemon socket:.*reachable/i.test(out)) {
          const bad = other ?? failLines[0] ?? lines[0] ?? `exit ${doctor.status}`
          fail('daemon', `boss daemon doctor failed: ${bad.trim()}`, out)
        }
      }
    })

    await runStep('register', async () => {
      await driveRepoAddTui(tuiOpts('register', 'bfi-register', sampleDir, false))
      const lsRes = execChecked('register', bossBin, ['repo', 'ls'])
      requireExitZero('register', 'boss repo ls', lsRes)
      const repos = parseRepoList(lsRes.stdout)
      if (repos.length !== 1)
        fail('register', `expected 1 repo, found ${repos.length}`, lsRes.stdout)
      if (canonicalPath(repos[0].localPath) !== canonicalPath(sampleDir)) {
        fail('register', `path ${repos[0].localPath} !== ${sampleDir}`, lsRes.stdout)
      }
      sampleRepoId = repos[0].id
    })

    await runStep('repo-defaults', () => {
      const { data: repo, stdout } = execJson(
        'repo-defaults',
        bossBin,
        ['repo', 'show', sampleRepoId, '--json'],
        'boss repo show',
      )
      verifyRepoDefaults(repo, stdout)
      const untrusted = execJson(
        'repo-defaults',
        bossBin,
        ['cron', 'ls', '--repo', sampleRepoId, '--json'],
        'boss cron ls',
      )
      if (!Array.isArray(untrusted.data) || untrusted.data.length !== 0) {
        const got = Array.isArray(untrusted.data) ? untrusted.data.length : typeof untrusted.data
        fail('repo-defaults', `expected 0 crons on untrusted repo, got ${got}`, untrusted.stdout)
      }
    })

    await runStep('stage-crons', async () => {
      await driveRepoAddTui(tuiOpts('stage-crons', 'bfi-register-trusted', trustedDir, true))
      const lsRes = execChecked('stage-crons', bossBin, ['repo', 'ls'])
      requireExitZero('stage-crons', 'boss repo ls', lsRes)
      const trustedRepo = parseRepoList(lsRes.stdout).find(
        (r) => canonicalPath(r.localPath) === canonicalPath(trustedDir),
      )
      if (!trustedRepo) fail('stage-crons', `trusted repo ${trustedDir} not listed`, lsRes.stdout)
      const { data: jobs, stdout } = execJson(
        'stage-crons',
        bossBin,
        ['cron', 'ls', '--repo', trustedRepo.id, '--json'],
        'boss cron ls',
      )
      const logPath = path.join(env.XDG_STATE_HOME, 'bossanova', 'logs', 'bossd.log')
      const logText = fs.existsSync(logPath) ? fs.readFileSync(logPath, 'utf8') : ''
      verifyStageCrons(jobs, stdout, logText)
    })

    await runStep('tracker', () => {
      const skillConfigPath = findInstalledSkillConfig(homeDir)
      if (!skillConfigPath) {
        fail(
          'skills-installed',
          'no boss skill toolbox installed under ~/.claude/skills (BOS-2678)',
        )
      }
      const expectedRepo = expectedGitHubRepository(sampleOrigin)
      if (!expectedRepo) fail('tracker', `sample origin is not a GitHub URL: ${sampleOrigin}`)
      const evalCode = [
        `const mod = await import(${JSON.stringify(pathToFileURL(skillConfigPath).href)});`,
        `const cwd = ${JSON.stringify(sampleDir)};`,
        `const home = ${JSON.stringify(homeDir)};`,
        'const config = mod.loadSkillConfig({ cwd, env: process.env, home });',
        'const detection = typeof mod.detectTracker === "function" ? mod.detectTracker({ cwd, env: process.env, home }) : null;',
        'process.stdout.write(JSON.stringify({ config, detection }) + "\\n");',
      ].join('\n')
      const { data: parsed, stdout } = execJson(
        'tracker',
        'node',
        ['--input-type=module', '-e', evalCode],
        'skill-config probe',
        { cwd: sampleDir },
      )
      const tracker = parsed?.config?.adapters?.tracker
      const reason = parsed?.detection?.reason
      if (tracker !== 'github') {
        const suffix = reason ? ` (reason: ${reason})` : ''
        fail('tracker', `expected tracker "github", got "${tracker}"${suffix}`, stdout)
      }
      const actualRepo = parsed?.config?.trackerConfig?.github?.repository
      if (actualRepo !== expectedRepo) {
        fail('tracker', `expected github.repository "${expectedRepo}", got "${actualRepo}"`, stdout)
      }
    })

    await runStep('no-input', () => {
      for (const cmd of nonTuiCommands) {
        if (cmd.timedOut)
          fail('no-input', `command timed out in ${cmd.step}: ${cmd.label}`, cmd.output)
        const promptOut = findPromptLikeEnding(cmd.stdout) || findPromptLikeEnding(cmd.stderr)
        if (promptOut) {
          fail(
            'no-input',
            `prompt-like output in ${cmd.step} (${cmd.label}): ${promptOut}`,
            cmd.output,
          )
        }
      }
    })

    return { workDir, steps: completedSteps }
  } catch (err) {
    failed = true
    throw err
  } finally {
    if (env.HOME) {
      try {
        runCmd(bossBin, ['daemon', 'stop'], { env, timeout: COMMAND_TIMEOUT_MS })
      } catch {
        // best-effort stop
      }
      try {
        runCmd('tmux', ['-L', tmuxSocket, 'kill-server'], { env, timeout: COMMAND_TIMEOUT_MS })
      } catch {
        // best-effort kill
      }
    }
    const kept = Boolean(keep || failed)
    if (workDir && !kept) {
      fs.rmSync(workDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    } else if (workDir && failed) {
      log(`fresh-install: kept work directory for inspection: ${workDir}`)
    }
    onTeardown?.({ workDir, failed, kept })
  }
}

/** @param {string[]} argv */
export function parseCliArgs(argv) {
  const { values, positionals } = parseArgs({
    args: argv,
    options: {
      help: { type: 'boolean', short: 'h', default: false },
      out: { type: 'string' },
      version: { type: 'string' },
      artifacts: { type: 'string' },
      prefix: { type: 'string' },
      work: { type: 'string' },
      'sample-origin': { type: 'string' },
      keep: { type: 'boolean', default: false },
    },
    allowPositionals: true,
    strict: true,
  })
  if (values.help) return { verb: 'help', help: true }
  const [verb, ...extra] = positionals
  if (extra.length > 0) throw new Error(`unexpected positional arguments: ${extra.join(' ')}`)
  if (verb === 'stage') {
    if (values.prefix || values.work || values['sample-origin'] || values.keep) {
      throw new Error('stage does not accept run-only flags')
    }
    if (!values.out) throw new Error('stage requires --out <prefix>')
    return {
      verb: 'stage',
      out: values.out,
      version: values.version ?? DEFAULT_VERSION,
      artifacts: values.artifacts,
    }
  }
  if (verb === 'run') {
    if (values.out || values.artifacts) throw new Error('run does not accept stage-only flags')
    if (!values.prefix) throw new Error('run requires --prefix <prefix>')
    return {
      verb: 'run',
      prefix: values.prefix,
      work: values.work,
      sampleOrigin: values['sample-origin'] ?? DEFAULT_SAMPLE_ORIGIN,
      version: values.version,
      keep: Boolean(values.keep),
    }
  }
  throw new Error(`expected verb "stage" or "run", got ${JSON.stringify(verb ?? '')}`)
}

function usage() {
  return [
    'Usage:',
    '  node scripts/release/fresh-install.mjs stage --out <prefix> [--version v0.0.0] [--artifacts <dir>]',
    '  node scripts/release/fresh-install.mjs run --prefix <prefix> [--work <dir>] [--sample-origin <url>] [--keep]',
  ].join('\n')
}

async function main() {
  let parsed
  try {
    parsed = parseCliArgs(process.argv.slice(2))
  } catch (err) {
    console.error(/** @type {Error} */ (err).message)
    console.error(usage())
    process.exit(2)
  }
  if (parsed.verb === 'help') {
    console.log(usage())
    return
  }
  if (parsed.verb === 'stage') {
    stageInstall({ outDir: parsed.out, version: parsed.version, artifactsDir: parsed.artifacts })
    return
  }
  try {
    await runScenario({
      prefix: parsed.prefix,
      workDir: parsed.work,
      sampleOrigin: parsed.sampleOrigin,
      version: parsed.version,
      keep: parsed.keep,
    })
  } catch (err) {
    if (err instanceof FreshInstallStepError) {
      console.error(formatStepFailure(err))
      if (err.output) console.error(err.output)
      process.exit(1)
    }
    throw err
  }
}

if (isMainModule(import.meta.url)) {
  await main()
}
