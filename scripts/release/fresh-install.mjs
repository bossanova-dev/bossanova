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
import {
  checkDoctorFailure,
  checkSeededStageCrons,
  checkUntrustedRepoDefaults,
  compareFactoryView,
  expectedGitHubRepository,
  findPromptLikeEnding,
  formatDefaultsShownDocs,
  parseRepoList,
  stripAnsi,
  verifyTrackerProbe,
} from './fresh-install-defaults.mjs'
import { assertNoLiveEnvLeak, createLiveRunner } from './fresh-install-live.mjs'
import { McpCallError, callMcpTool } from './fresh-install-mcp.mjs'
import { pluginSumLines } from './gen-plugin-sums.mjs'

export {
  DEFAULTS_MARKER,
  FORBIDDEN_STAGES,
  REQUIRED_STAGES,
  expectedGitHubRepository,
  findDisabledStageReason,
  findPromptLikeEnding,
  parseRepoList,
} from './fresh-install-defaults.mjs'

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

/** @typedef {{ status: number | null, stdout: string, stderr: string, timedOut: boolean, error?: Error | null }} CommandResult */
/** @typedef {(cmd: string, args: string[], opts?: { cwd?: string, env?: Record<string, string>, timeout?: number, input?: string }) => CommandResult} CommandRunner */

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
  const goos = /** @type {Record<string, string>} */ ({ darwin: 'darwin', linux: 'linux' })[
    platform
  ]
  const goarch = /** @type {Record<string, string>} */ ({ arm64: 'arm64', x64: 'amd64' })[arch]
  if (!goos || !goarch) throw new Error(`unsupported host platform/arch: ${platform}/${arch}`)
  return { goos, goarch }
}

/** @param {string} [formulaPath] @param {(filePath: string, encoding: BufferEncoding) => string} [readFile] @returns {string[]} */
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
    stdio: [opts.input !== undefined ? 'pipe' : 'ignore', 'pipe', 'pipe'],
    input: opts.input,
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
  if (res.status === 0) return
  const stderr = res.stderr.trim()
  fail(step, `${label} exited ${res.status}${stderr ? `: ${stderr}` : ''}`, combineOutput(res))
}

function parseJsonOutput(step, label, text, stderr = '') {
  try {
    return JSON.parse(text)
  } catch (err) {
    const s = stderr.trim()
    const msg = `invalid JSON from ${label}: ${/** @type {Error} */ (err).message}${s ? ` (stderr: ${s})` : ''}`
    fail(step, msg, [text, stderr].filter(Boolean).join('\n').trim())
  }
}

/**
 * Stage a Homebrew-layout prefix either from `--artifacts` or by building from this tree.
 * @param {{ outDir: string, version?: string, artifactsDir?: string, formulaPath?: string, repoRoot?: string, platform?: string, arch?: string, runCmd?: CommandRunner, now?: () => Date, log?: (line: string) => void }} opts
 */
export function stageInstall(opts) {
  const version = opts.version ?? DEFAULT_VERSION
  const formulaPath = opts.formulaPath ?? DEFAULT_FORMULA_PATH
  const repoRoot = opts.repoRoot ?? REPO_ROOT
  const runCmd = opts.runCmd ?? defaultRunCommand
  const log = opts.log ?? ((line) => console.log(line))
  if (!opts.outDir) throw new Error('stage requires --out <prefix>')
  const absOut = path.resolve(opts.outDir)
  const binDir = path.join(absOut, 'bin')
  const pluginsDir = path.join(absOut, 'libexec', 'plugins')
  const plugins = parseFormulaPlugins(formulaPath)
  fs.mkdirSync(binDir, { recursive: true })
  fs.mkdirSync(pluginsDir, { recursive: true })

  if (opts.artifactsDir) {
    const { goos, goarch } = hostPlatformArch(opts.platform, opts.arch)
    const copyBin = (name, destDir) => {
      const src = path.join(path.resolve(opts.artifactsDir), `${name}-${goos}-${goarch}`)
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
    const date = (opts.now ?? (() => new Date()))()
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
 * @param {{ prefix: string, workDir: string, homeDir: string, shimsDir?: string, hostToolDirs?: string[], lang?: string }} opts
 * @returns {Record<string, string>}
 */
export function buildBlankEnv(opts) {
  const pathParts = [
    path.join(opts.prefix, 'bin'),
    ...(opts.shimsDir ? [opts.shimsDir] : []),
    ...(opts.hostToolDirs ?? []),
    ...SYSTEM_PATH_DIRS,
  ].filter((dir, idx, list) => Boolean(dir) && list.indexOf(dir) === idx)

  return {
    HOME: opts.homeDir,
    XDG_CONFIG_HOME: path.join(opts.homeDir, '.config'),
    XDG_DATA_HOME: path.join(opts.homeDir, '.local', 'share'),
    XDG_STATE_HOME: path.join(opts.homeDir, '.local', 'state'),
    XDG_CACHE_HOME: path.join(opts.homeDir, '.cache'),
    TMPDIR: path.join(opts.workDir, 'tmp'),
    TERM: 'xterm-256color',
    LANG: opts.lang ?? 'C.UTF-8',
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
    } catch {}
  }
  return null
}

/** @param {string} homeDir @param {Record<string, string>} env @param {string} [platform] @returns {string} */
export function defaultDaemonSocketPath(homeDir, env, platform = process.platform) {
  return platform === 'darwin'
    ? path.join(homeDir, 'Library', 'Application Support', 'bossanova', 'bossd.sock')
    : path.join(env.XDG_CONFIG_HOME || path.join(homeDir, '.config'), 'bossanova', 'bossd.sock')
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
    const entries = fs
      .readdirSync(skillsRoot, { withFileTypes: true })
      .sort((a, b) => a.name.localeCompare(b.name))
    for (const entry of entries) {
      if (!entry.isDirectory()) continue
      const candidate = path.join(skillsRoot, entry.name, 'toolbox', 'skill-config.mjs')
      if (fs.existsSync(candidate)) return candidate
    }
  } catch {}
  return null
}

function classifyRepoAddScreen(pane, submittedDetails) {
  const clean = stripAnsi(pane)
  if (!clean.trim()) return 'empty'
  if (
    clean.includes('Repository registered!') ||
    (clean.includes('[enter] settings') && clean.includes('[a]dd')) ||
    (submittedDetails && clean.includes('You have no active sessions'))
  )
    return 'done'
  if (
    clean.includes('Loading repositories') ||
    clean.includes('Waiting for bossd to shut down') ||
    clean.includes('Restarting daemon')
  )
    return 'submitting'
  if (submittedDetails) {
    if (clean.includes('Repository setup') && clean.includes('[enter] looks good')) return 'setup'
    if (clean.includes('Loading repository setup') || clean.includes('Loading setup questions'))
      return 'submitting'
  }
  if (clean.includes('Open project') && clean.includes('Clone from URL')) return 'source'
  if (clean.includes('Validating ')) return 'validating'
  if (clean.includes('Add a local repository') && clean.includes('Trust this repository?'))
    return 'details'
  if (clean.includes('Add a local repository') && clean.includes('Path')) return 'path'
  return submittedDetails && clean.includes('Add a local repository') ? 'submitting' : 'unexpected'
}

async function driveRepoAddTui(opts) {
  const { stepName, tmuxSocket, sessionName, bossBin, repoPath, trust, env, runCmd, sleepMs } = opts
  const tmux = (...args) =>
    runCmd('tmux', ['-L', tmuxSocket, ...args], { env, timeout: COMMAND_TIMEOUT_MS })
  const sendKeys = async (...keys) => {
    requireExitZero(stepName, 'tmux send-keys', tmux('send-keys', '-t', sessionName, ...keys))
    if (opts.keyDelayMs > 0) await sleepMs(opts.keyDelayMs)
  }

  const startArgs = ['new-session', '-d', '-s', sessionName, '-x', TMUX_SIZE[0], '-y', TMUX_SIZE[1]]
  requireExitZero(
    stepName,
    'tmux new-session (boss repo add)',
    tmux(...startArgs, bossBin, 'repo', 'add'),
  )

  const deadline = Date.now() + opts.budgetMs
  const handled = new Set()
  let unexpectedStreak = 0
  let lastPane = ''
  const actions = {
    source: async () => sendKeys('Enter'),
    path: async () => {
      for (const k of [['C-e'], ['C-u'], ['-l', repoPath], ['Enter']]) await sendKeys(...k)
    },
    details: async () => {
      const seq = ['Enter', 'Enter', ...(trust ? ['Left'] : []), 'Enter', 'Enter', 'Enter', 'Enter']
      for (const k of seq) await sendKeys(k)
    },
    setup: async () => sendKeys('Enter'),
  }

  try {
    while (Date.now() <= deadline) {
      const cap = tmux('capture-pane', '-p', '-t', sessionName)
      if (cap.status !== 0) {
        if (handled.has('details')) return
        fail(
          stepName,
          `tmux capture-pane exited ${cap.status} before registration completed`,
          lastPane || combineOutput(cap),
        )
      }
      lastPane = cap.stdout
      const screen = classifyRepoAddScreen(lastPane, handled.has('details'))
      if (screen === 'done') return
      if (screen === 'empty' || screen === 'validating' || screen === 'submitting') {
        unexpectedStreak = 0
        await sleepMs(opts.pollIntervalMs)
        continue
      }
      if (screen in actions && !handled.has(screen)) {
        unexpectedStreak = 0
        handled.add(screen)
        await actions[/** @type {keyof typeof actions} */ (screen)]()
        continue
      }
      if (handled.has(screen)) {
        await sleepMs(opts.pollIntervalMs)
        continue
      }
      if (++unexpectedStreak >= opts.paneSettlePolls) {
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
  for (const args of [
    ['init', '-b', 'main'],
    ['config', 'user.name', 'Fresh Install'],
    ['config', 'user.email', 'fresh-install@example.test'],
    ['-c', 'commit.gpgsign=false', 'add', '.'],
    ['-c', 'commit.gpgsign=false', 'commit', '-m', 'Initial commit'],
    ['remote', 'add', 'origin', sampleOrigin],
  ]) {
    const res = execChecked('sample-repo', 'git', args, { cwd: repoDir })
    requireExitZero('sample-repo', `git ${args.join(' ')}`, res)
  }
  for (const forbidden of FORBIDDEN_REPO_FILES) {
    if (fs.existsSync(path.join(repoDir, forbidden))) {
      fail('sample-repo', `sample repo unexpectedly contains config: ${forbidden}`)
    }
  }
}

/**
 * Run the full fresh-install scenario as an ordered list of named steps.
 * @param {{ prefix: string, workDir?: string, sampleOrigin?: string, version?: string, keep?: boolean, live?: boolean, parentEnv?: Record<string, string | undefined>, now?: () => number, verifyStartMs?: number, verifyDoneMs?: number, proofMs?: number, livePollMs?: number, labelsMs?: number, labelsPollMs?: number, planDoneMs?: number, buildDoneMs?: number, issuePollMs?: number, runId?: string, formulaPath?: string, platform?: string, runCmd?: CommandRunner, callMcp?: typeof callMcpTool, resolveHostTool?: (name: string) => string | null, socketExists?: (socketPath: string) => boolean, sleepMs?: (ms: number) => Promise<void>, daemonSocketBudgetMs?: number, registerBudgetMs?: number, pollIntervalMs?: number, keyDelayMs?: number, paneSettlePolls?: number, log?: (line: string) => void, onTeardown?: (info: { workDir: string, failed: boolean, kept: boolean }) => void }} options
 */
export async function runScenario(options) {
  const sampleOrigin = options.sampleOrigin ?? DEFAULT_SAMPLE_ORIGIN
  const live = Boolean(options.live)
  const parentEnv = options.parentEnv ?? process.env
  const now = options.now ?? (() => Date.now())
  const formulaPath = options.formulaPath ?? DEFAULT_FORMULA_PATH
  const platform = options.platform ?? process.platform
  const runCmd = options.runCmd ?? defaultRunCommand
  const callMcp = options.callMcp ?? callMcpTool
  const resolveHostTool = options.resolveHostTool ?? defaultResolveHostTool
  const socketExists = options.socketExists ?? ((p) => fs.existsSync(p))
  const sleepMs = options.sleepMs ?? defaultSleepMs
  const daemonSocketBudgetMs = options.daemonSocketBudgetMs ?? DAEMON_SOCKET_BUDGET_MS
  const pollIntervalMs = options.pollIntervalMs ?? DEFAULT_POLL_MS
  const log = options.log ?? ((line) => console.log(line))

  if (!options.prefix) fail('blank-home', 'missing --prefix <dir>')
  const absPrefix = path.resolve(options.prefix)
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
  let effectiveSampleOrigin = sampleOrigin
  let sampleRepoId = ''
  let trustedOrigin = ''
  let trustedRepoId = ''
  /** @type {{ name: string, repository: string }} */
  let trustedTracker = { name: '', repository: '' }
  /** @type {Awaited<ReturnType<ReturnType<typeof createLiveRunner>['runPrSteps']>> | null} */
  let liveOutcome = null
  let failed = false
  let redactText = (/** @type {string} */ text) => text
  const safeLog = (/** @type {string} */ line) => log(redactText(line))
  const redactStepErr = (/** @type {unknown} */ err) =>
    live && err instanceof FreshInstallStepError
      ? new FreshInstallStepError(err.step, redactText(err.detail), redactText(err.output))
      : err

  const execChecked = (step, cmd, args, opts = {}) => {
    const res = runCmd(cmd, args, {
      cwd: opts.cwd,
      env,
      timeout: opts.timeout ?? COMMAND_TIMEOUT_MS,
      input: opts.input,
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
    return { data: parseJsonOutput(step, label, res.stdout, res.stderr), stdout: res.stdout }
  }
  const bossJson = (step, args, label) => execJson(step, bossBin, args, label)

  const runStep = async (name, fn) => {
    const startMs = Date.now()
    await fn()
    const durationMs = Date.now() - startMs
    completedSteps.push({ name, durationMs })
    safeLog(`fresh-install: step ${name} ok (${durationMs}ms)`)
  }

  const liveRun = live
    ? createLiveRunner({
        parentEnv,
        prefix: absPrefix,
        runId: options.runId ?? `${Date.now().toString(36)}-${process.pid}`,
        forbiddenRepoFiles: FORBIDDEN_REPO_FILES,
        execChecked,
        execJson,
        requireExitZero,
        runCmd,
        resolveHostTool,
        buildBlankEnv,
        runStep,
        now,
        sleepMs,
        verifyStartMs: options.verifyStartMs,
        verifyDoneMs: options.verifyDoneMs,
        proofMs: options.proofMs,
        livePollMs: options.livePollMs,
        labelsMs: options.labelsMs,
        labelsPollMs: options.labelsPollMs,
        planDoneMs: options.planDoneMs,
        buildDoneMs: options.buildDoneMs,
        issuePollMs: options.issuePollMs,
        log: safeLog,
        fail,
        timeoutMs: COMMAND_TIMEOUT_MS,
      })
    : null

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
    budgetMs: options.registerBudgetMs ?? REGISTER_STEP_BUDGET_MS,
    pollIntervalMs,
    keyDelayMs: options.keyDelayMs ?? DEFAULT_KEY_DELAY_MS,
    paneSettlePolls: options.paneSettlePolls ?? DEFAULT_SETTLE_POLLS,
  })

  try {
    if (liveRun)
      await liveRun.loadCredentials((fn) => {
        redactText = fn
      })

    await runStep('blank-home', () => {
      if (!live) assertNoLiveEnvLeak(parentEnv, fail)
      if (options.workDir) {
        const resolved = path.resolve(options.workDir)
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
      if (liveRun) {
        env = liveRun.setupBlankHome({ workDir, homeDir, shimsDir })
      } else {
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
      }
      safeLog(
        `blank-home: env keys=[${Object.keys(env).sort().join(', ')}] HOME=${env.HOME} PATH=${env.PATH}`,
      )
    })

    await runStep('install', () => {
      const ver = execChecked('install', bossBin, ['version'])
      requireExitZero('install', 'boss version', ver)
      const verOut = ver.stdout.trim()
      const versionMatches = options.version
        ? verOut.includes(options.version)
        : /\bv\d+\.\d+\.\d+\b/.test(verOut)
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

    if (liveRun) await liveRun.runSetup()

    await runStep('sample-repo', () => {
      if (liveRun) {
        effectiveSampleOrigin = liveRun.cloneSample(sampleDir)
        trustedDir = sampleDir
        trustedOrigin = effectiveSampleOrigin
      } else {
        initSampleGitRepo(sampleDir, sampleOrigin, execChecked)
        trustedOrigin = sampleOrigin.replace(/(\.git)?\/?$/, '-trusted$1')
        initSampleGitRepo(trustedDir, trustedOrigin, execChecked)
      }
    })

    await runStep('daemon', async () => {
      const startRes = execChecked('daemon', bossBin, ['daemon', 'start', '--detached'])
      requireExitZero('daemon', 'boss daemon start --detached', startRes)
      const socketPath = defaultDaemonSocketPath(homeDir, env, platform)
      const deadline = Date.now() + daemonSocketBudgetMs
      while (!socketExists(socketPath)) {
        if (Date.now() >= deadline)
          fail(
            'daemon',
            `socket ${socketPath} not ready within ${daemonSocketBudgetMs}ms`,
            combineOutput(startRes),
          )
        await sleepMs(pollIntervalMs)
      }
      const doctor = execChecked('daemon', bossBin, ['daemon', 'doctor'])
      if (doctor.status !== 0) {
        const out = combineOutput(doctor)
        const doctorErr = checkDoctorFailure({ status: doctor.status, output: out, platform })
        if (doctorErr) fail('daemon', doctorErr, out)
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
      const { data: repo, stdout } = bossJson(
        'repo-defaults',
        ['repo', 'show', sampleRepoId, '--json'],
        'boss repo show',
      )
      const defaultsErr = checkUntrustedRepoDefaults(repo)
      if (defaultsErr) fail('repo-defaults', defaultsErr, stdout)
      const untrusted = bossJson(
        'repo-defaults',
        ['cron', 'ls', '--repo', sampleRepoId, '--json'],
        'boss cron ls',
      )
      if (!Array.isArray(untrusted.data) || untrusted.data.length !== 0) {
        const got = Array.isArray(untrusted.data) ? untrusted.data.length : typeof untrusted.data
        fail('repo-defaults', `expected 0 crons on untrusted repo, got ${got}`, untrusted.stdout)
      }
    })

    await runStep('stage-crons', async () => {
      if (live) {
        const rmRes = execChecked('stage-crons', bossBin, ['repo', 'remove', sampleRepoId])
        requireExitZero('stage-crons', 'boss repo remove', rmRes)
      }
      await driveRepoAddTui(tuiOpts('stage-crons', 'bfi-register-trusted', trustedDir, true))
      const lsRes = execChecked('stage-crons', bossBin, ['repo', 'ls'])
      requireExitZero('stage-crons', 'boss repo ls', lsRes)
      const trustedRepo = parseRepoList(lsRes.stdout).find(
        (r) => canonicalPath(r.localPath) === canonicalPath(trustedDir),
      )
      if (!trustedRepo) fail('stage-crons', `trusted repo ${trustedDir} not listed`, lsRes.stdout)
      trustedRepoId = trustedRepo.id
      const { data: jobs, stdout } = bossJson(
        'stage-crons',
        ['cron', 'ls', '--repo', trustedRepoId, '--json'],
        'boss cron ls',
      )
      const logPath = path.join(env.XDG_STATE_HOME, 'bossanova', 'logs', 'bossd.log')
      const logText = fs.existsSync(logPath) ? fs.readFileSync(logPath, 'utf8') : ''
      const cronsErr = checkSeededStageCrons(jobs, logText)
      if (cronsErr) fail('stage-crons', cronsErr, stdout)
    })

    await runStep('tracker', () => {
      const skillConfigPath = findInstalledSkillConfig(homeDir)
      if (!skillConfigPath)
        fail(
          'skills-installed',
          'no boss skill toolbox installed under ~/.claude/skills (BOS-2678)',
        )
      if (!expectedGitHubRepository(effectiveSampleOrigin))
        fail('tracker', `sample origin is not a GitHub URL: ${effectiveSampleOrigin}`)
      const evalCode = [
        `const mod = await import(${JSON.stringify(pathToFileURL(skillConfigPath).href)});`,
        `const home = ${JSON.stringify(homeDir)};`,
        'const probe = (cwd) => ({ config: mod.loadSkillConfig({ cwd, env: process.env, home }), detection: typeof mod.detectTracker === "function" ? mod.detectTracker({ cwd, env: process.env, home }) : null });',
        `const sample = probe(${JSON.stringify(sampleDir)}), trusted = probe(${JSON.stringify(trustedDir)});`,
        'process.stdout.write(JSON.stringify({ ...sample, trusted }) + "\\n");',
      ].join('\n')
      const { data: parsed, stdout } = execJson(
        'tracker',
        'node',
        ['--input-type=module', '-e', evalCode],
        'skill-config probe',
        { cwd: sampleDir },
      )
      const checked = verifyTrackerProbe(parsed, {
        sampleOrigin: effectiveSampleOrigin,
        trustedOrigin,
        sameRepo: trustedRepoId === sampleRepoId,
      })
      if (checked.error) fail('tracker', checked.error, stdout)
      trustedTracker = checked.trustedTracker
    })

    await runStep('defaults-shown', async () => {
      const cliFactory = bossJson(
        'defaults-shown',
        ['repo', 'factory', trustedRepoId, '--json'],
        'boss repo factory',
      )
      const crons = bossJson(
        'defaults-shown',
        ['cron', 'ls', '--repo', trustedRepoId, '--json'],
        'boss cron ls',
      )
      const repo = bossJson(
        'defaults-shown',
        ['repo', 'show', trustedRepoId, '--json'],
        'boss repo show',
      )

      let mcpRecorded = false
      /** @param {import('./fresh-install-mcp.mjs').McpCallOutcome} o */
      const recordMcpOutcome = (o) => {
        if (mcpRecorded) return
        mcpRecorded = true
        nonTuiCommands.push({
          step: 'defaults-shown',
          label: 'boss-mcp tools/call get_repo_factory',
          timedOut: Boolean(o.timedOut),
          stdout: o.stdout ?? '',
          stderr: o.stderr ?? '',
          output: o.output ?? '',
        })
      }

      /** @type {unknown} */
      let mcpData
      try {
        mcpData = await callMcp({
          binary: path.join(absPrefix, 'bin', 'boss-mcp'),
          env,
          tool: 'get_repo_factory',
          args: { repo_id: trustedRepoId },
          deadlineMs: COMMAND_TIMEOUT_MS,
          onOutcome: recordMcpOutcome,
        })
      } catch (err) {
        const mcpErr = err instanceof McpCallError ? err : null
        const msg = err instanceof Error ? err.message : String(err)
        const detail = msg.startsWith('mcp:') ? msg : `mcp: ${msg}`
        recordMcpOutcome({
          timedOut: Boolean(mcpErr?.timedOut),
          status: mcpErr?.status ?? null,
          stdout: mcpErr?.stdout ?? '',
          stderr: mcpErr?.stderr ?? '',
          output: mcpErr?.output ?? detail,
        })
        fail('defaults-shown', detail, mcpErr?.output ?? '')
      }
      recordMcpOutcome({ timedOut: false, status: 0, stdout: '', stderr: '', output: '' })

      const capturedDocs = formatDefaultsShownDocs({
        repoId: trustedRepoId,
        cliStdout: cliFactory.stdout,
        mcpData,
        cronsStdout: crons.stdout,
        repoStdout: repo.stdout,
      })
      safeLog(`defaults-shown: captured documents:\n${capturedDocs}`)
      /** @type {string[]} */
      let mismatches
      try {
        mismatches = compareFactoryView({
          cli: cliFactory.data,
          mcp: mcpData,
          crons: crons.data,
          repo: repo.data,
          tracker: trustedTracker,
        })
      } catch (err) {
        fail('defaults-shown', err instanceof Error ? err.message : String(err), capturedDocs)
      }
      if (mismatches.length > 0) fail('defaults-shown', mismatches.join('; '), capturedDocs)
    })

    if (liveRun) liveOutcome = await liveRun.runPrSteps(sampleDir, env)

    await runStep('no-input', () => {
      for (const cmd of nonTuiCommands) {
        if (cmd.timedOut)
          fail('no-input', `command timed out in ${cmd.step}: ${cmd.label}`, cmd.output)
        const promptOut = findPromptLikeEnding(cmd.stdout) || findPromptLikeEnding(cmd.stderr)
        if (promptOut)
          fail(
            'no-input',
            `prompt-like output in ${cmd.step} (${cmd.label}): ${promptOut}`,
            cmd.output,
          )
      }
    })

    if (liveRun && liveOutcome) safeLog(liveRun.formatSummary(liveOutcome))
    return { workDir, steps: completedSteps, ...(liveOutcome ? { live: liveOutcome } : {}) }
  } catch (err) {
    failed = true
    throw redactStepErr(err)
  } finally {
    const bestEffort = (/** @type {() => void} */ fn) => {
      try {
        fn()
      } catch {}
    }
    try {
      if (liveRun) {
        try {
          await liveRun.cleanupPr(failed, () => (failed = true), redactStepErr)
        } finally {
          await liveRun.cleanupIssue(failed, () => (failed = true), redactStepErr)
        }
      }
    } finally {
      if (env.HOME) {
        bestEffort(() => runCmd(bossBin, ['daemon', 'stop'], { env, timeout: COMMAND_TIMEOUT_MS }))
        bestEffort(() =>
          runCmd('tmux', ['-L', tmuxSocket, 'kill-server'], { env, timeout: COMMAND_TIMEOUT_MS }),
        )
      }
      if (liveRun && homeDir) liveRun.scrubCredentials(homeDir, env)
      const kept = Boolean(options.keep || failed)
      if (workDir && !kept) {
        fs.rmSync(workDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
      } else if (workDir && failed) {
        safeLog(`fresh-install: kept work directory for inspection: ${workDir}`)
      }
      options.onTeardown?.({ workDir, failed, kept })
    }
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
      live: { type: 'boolean', default: false },
    },
    allowPositionals: true,
    strict: true,
  })
  if (values.help) return { verb: 'help', help: true }
  const [verb, ...extra] = positionals
  if (extra.length > 0) throw new Error(`unexpected positional arguments: ${extra.join(' ')}`)
  if (verb === 'stage') {
    if (values.prefix || values.work || values['sample-origin'] || values.keep || values.live) {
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
      live: Boolean(values.live),
    }
  }
  throw new Error(`expected verb "stage" or "run", got ${JSON.stringify(verb ?? '')}`)
}

function usage() {
  return [
    'Usage:',
    '  node scripts/release/fresh-install.mjs stage --out <prefix> [--version v0.0.0] [--artifacts <dir>]',
    '  node scripts/release/fresh-install.mjs run --prefix <prefix> [--work <dir>] [--sample-origin <url>] [--keep] [--live]',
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
  if (parsed.verb === 'help') return console.log(usage())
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
      live: parsed.live,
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
