import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { after, describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  DEFAULT_FORMULA_PATH,
  DEFAULT_SAMPLE_ORIGIN,
  FreshInstallStepError,
  assertCleanEnv,
  buildBlankEnv,
  findDisabledStageReason,
  findPromptLikeEnding,
  formatStepFailure,
  hostPlatformArch,
  parseCliArgs,
  parseFormulaPlugins,
  parseRepoList,
  runScenario,
  stageInstall,
} from './fresh-install.mjs'
import { McpCallError } from './fresh-install-mcp.mjs'
import {
  LIVE_POLL_MS,
  PROOF_MS,
  VERIFY_DONE_MS,
  VERIFY_START_MS,
  buildLiveEnv,
  createRedactor,
  evaluateReviewStep,
  redact,
  runProofStep,
  runSampleReset,
  runVerifyStep,
} from './fresh-install-live.mjs'
import { RECEIPT_CONTEXT } from '../../skills-toolbox/commit-status.mjs'
import {
  GITHUB_DEFAULT_LABELS,
  GITHUB_DEFAULT_STATES,
} from '../../skills-toolbox/tracker/github-config.mjs'
import { PROOF_MARKER } from '../../skills-toolbox/verify/verify-proof.mjs'
import { RECEIPT_DESCRIPTION_PREFIX } from '../../skills-toolbox/verify/verify-review.mjs'
import { VERIFY_CONTEXT } from '../../skills-toolbox/verify/verify-vocabulary.mjs'
import { REQUIRED_QUEUE_LABELS } from './fresh-install-issue.mjs'

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')

function createStagedPrefix(baseDir, plugins) {
  const prefix = path.join(baseDir, 'prefix')
  const binDir = path.join(prefix, 'bin')
  const pluginsDir = path.join(prefix, 'libexec', 'plugins')
  fs.mkdirSync(binDir, { recursive: true })
  fs.mkdirSync(pluginsDir, { recursive: true })
  for (const name of ['boss', 'bossd', 'boss-mcp']) {
    fs.writeFileSync(path.join(binDir, name), '#!/bin/sh\nexit 0\n', { mode: 0o755 })
  }
  const sumLines = []
  for (const plugin of plugins) {
    fs.writeFileSync(path.join(pluginsDir, plugin), '#!/bin/sh\nexit 0\n', { mode: 0o755 })
    sumLines.push(`${'0'.repeat(64)}  ${plugin}`)
  }
  fs.writeFileSync(path.join(pluginsDir, 'plugins.sum'), `${sumLines.join('\n')}\n`)
  return prefix
}

function makeCannedHarness(overrides = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'bfi-test-'))
  const plugins = ['bossd-plugin-claude', 'bossd-plugin-repair']
  const formulaPath = path.join(root, 'bossanova.rb')
  fs.writeFileSync(
    formulaPath,
    `class Bossanova < Formula\n  def install\n    %w[${plugins.join(' ')}].each do |p|\n    end\n  end\nend\n`,
  )
  const prefix = createStagedPrefix(root, plugins)
  const workDir = path.join(root, 'work')
  const sampleDir = path.join(workDir, 'sample')
  const trustedDir = path.join(workDir, 'sample-trusted')

  let registerCalls = 0
  let paneIdx = 0
  const defaultPanes = [
    'Open project\nClone from URL\n[enter] select  [esc] back',
    'Add a local repository\nPath\n[enter] continue  [esc] back',
    'Validating /tmp/sample…',
    'Add a local repository\nName\nSetup command\nTrust this repository?\nMerge strategy\nAutomation\nAdd Repository',
    'Repository registered!\n  ID:   repo-1',
  ]
  const panesPerCall = overrides.panesPerCall ?? [defaultPanes, defaultPanes]

  const logLines = []
  const teardownCalls = []
  const recordedCommands = []
  const recordedMcpCalls = []

  const defaultUntrustedRepoShow = overrides.repoShow ?? {
    id: 'repo-untrusted',
    displayName: 'sample',
    localPath: sampleDir,
    originUrl: DEFAULT_SAMPLE_ORIGIN,
    defaultBaseBranch: 'main',
    canAutoMerge: false,
    canAutoMergeDependabot: true,
    canAutoRepair: true,
    isTrusted: false,
    mergeStrategy: 'merge',
  }

  const defaultTrustedRepoShow = overrides.trustedRepoShow ?? {
    id: 'repo-trusted',
    displayName: 'sample-trusted',
    localPath: trustedDir,
    originUrl: DEFAULT_SAMPLE_ORIGIN.replace(/(\.git)?\/?$/, '-trusted$1'),
    defaultBaseBranch: 'main',
    canAutoMerge: false,
    canAutoMergeDependabot: true,
    canAutoRepair: true,
    shouldArchiveSessionsAfterMerge: true,
    shouldKeepBranchesCurrent: false,
    canAutoDeleteBranches: false,
    mergeStrategy: 'merge',
    setupScript: null,
    serveScript: null,
    hasLinearApiKey: false,
    hasSentryAuthToken: false,
    isTrusted: true,
  }

  const defaultTrustedCrons = overrides.trustedCrons ?? [
    {
      id: 'cron-plan',
      repo_id: 'repo-trusted',
      name: 'factory-plan',
      prompt: '/boss-plan',
      schedule: '*/15 * * * *',
      enabled: true,
      agent_name: 'claude',
      managed_by: 'boss-defaults',
    },
    {
      id: 'cron-build',
      repo_id: 'repo-trusted',
      name: 'factory-build',
      prompt: '/boss-build',
      schedule: '*/15 * * * *',
      enabled: true,
      agent_name: 'claude',
      managed_by: 'boss-defaults',
    },
    {
      id: 'cron-verify',
      repo_id: 'repo-trusted',
      name: 'factory-verify',
      prompt: '/boss-verify',
      schedule: '*/10 * * * *',
      enabled: true,
      agent_name: 'claude',
      managed_by: 'boss-defaults',
    },
  ]

  const toProtoCronJob = (job) => ({
    id: job.id,
    name: job.name,
    is_enabled: job.enabled,
    schedule: job.schedule ?? '',
    prompt: job.prompt ?? '',
    agent_name: job.agent_name ?? '',
    gate_command: job.gate_command ?? '',
    managed_by: job.managed_by ?? '',
  })

  const defaultFactoryView = overrides.factoryView ?? {
    stages: [
      {
        stage: 'plan',
        job_name: 'factory-plan',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: defaultTrustedCrons.filter((j) => j.name === 'factory-plan').map(toProtoCronJob),
      },
      {
        stage: 'build',
        job_name: 'factory-build',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: defaultTrustedCrons
          .filter((j) => j.name === 'factory-build')
          .map(toProtoCronJob),
      },
      {
        stage: 'verify',
        job_name: 'factory-verify',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: defaultTrustedCrons
          .filter((j) => j.name === 'factory-verify')
          .map(toProtoCronJob),
      },
      {
        stage: 'retro',
        job_name: 'factory-retro',
        state: 'REPO_FACTORY_STAGE_STATE_MISSING',
        cron_jobs: [],
      },
    ],
    settings: {
      id: 'repo-trusted',
      display_name: 'sample-trusted',
      merge_strategy: 'MERGE_STRATEGY_MERGE',
      can_auto_merge: false,
      can_auto_merge_dependabot: true,
      can_auto_repair: true,
      should_archive_sessions_after_merge: true,
      should_keep_branches_current: false,
      can_auto_delete_branches: false,
      is_trusted: true,
      setup_script: '',
      serve_script: '',
      has_linear_key: false,
      has_sentry_key: false,
    },
    tracker: {
      tracker: 'github',
      reason: 'github-origin',
      github_repository: 'bossanova-dev/fresh-install-sample-trusted',
      error_message: '',
    },
  }

  const defaultTrackerPayload = overrides.trackerPayload ?? {
    config: {
      adapters: { tracker: 'github' },
      trackerConfig: { github: { repository: 'bossanova-dev/fresh-install-sample' } },
    },
    detection: {
      tracker: 'github',
      reason: 'github-origin',
      block: { repository: 'bossanova-dev/fresh-install-sample' },
    },
    trusted: {
      config: {
        adapters: { tracker: 'github' },
        trackerConfig: { github: { repository: 'bossanova-dev/fresh-install-sample-trusted' } },
      },
      detection: {
        tracker: 'github',
        reason: 'github-origin',
        block: { repository: 'bossanova-dev/fresh-install-sample-trusted' },
      },
    },
  }

  const installSkillsOnRegister = overrides.installSkillsOnRegister ?? true
  const bossdLogContent = overrides.bossdLogContent ?? ''

  const runCmd = (cmd, args, opts = {}) => {
    recordedCommands.push({ cmd, args, opts })
    const base = path.basename(cmd)

    if (base === 'git') {
      return { status: 0, stdout: '', stderr: '', timedOut: false }
    }

    if (base === 'boss') {
      if (args[0] === 'version') {
        return {
          status: 0,
          stdout: 'boss v0.0.0 (abc1234) built 2026-01-01T00:00:00Z\n',
          stderr: '',
          timedOut: false,
        }
      }
      if (args[0] === 'daemon' && args[1] === 'start') {
        if (bossdLogContent) {
          const logDir = path.join(workDir, 'home', '.local', 'state', 'bossanova', 'logs')
          fs.mkdirSync(logDir, { recursive: true })
          fs.writeFileSync(path.join(logDir, 'bossd.log'), bossdLogContent)
        }
        return { status: 0, stdout: 'Daemon started.\n', stderr: '', timedOut: false }
      }
      if (args[0] === 'daemon' && args[1] === 'doctor') {
        if (overrides.doctorResult) return overrides.doctorResult
        return { status: 0, stdout: 'Daemon doctor OK\n', stderr: '', timedOut: false }
      }
      if (args[0] === 'daemon' && args[1] === 'stop') {
        return { status: 0, stdout: 'Stopped standalone bossd.\n', stderr: '', timedOut: false }
      }
      if (args[0] === 'repo' && args[1] === 'ls') {
        const rows = [
          'ID              NAME            PATH                                    BRANCH  TRUSTED  SETUP',
          `repo-untrusted  sample          ${sampleDir}  main    no       -`,
        ]
        if (registerCalls >= 2) {
          rows.push(`repo-trusted    sample-trusted  ${trustedDir}  main    yes      -`)
        }
        return { status: 0, stdout: `${rows.join('\n')}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'repo' && args[1] === 'show') {
        const repoPayload =
          args[2] === 'repo-trusted' ? defaultTrustedRepoShow : defaultUntrustedRepoShow
        return {
          status: 0,
          stdout: `${JSON.stringify(repoPayload)}\n`,
          stderr: '',
          timedOut: false,
        }
      }
      if (args[0] === 'repo' && args[1] === 'factory') {
        if (overrides.factoryCliResult) return overrides.factoryCliResult
        return {
          status: 0,
          stdout: `${JSON.stringify(defaultFactoryView)}\n`,
          stderr: '',
          timedOut: false,
        }
      }
      if (args[0] === 'cron' && args[1] === 'ls') {
        const repoIdx = args.indexOf('--repo')
        const repoId = repoIdx >= 0 ? args[repoIdx + 1] : ''
        const jobs =
          repoId === 'repo-untrusted' ? (overrides.untrustedCrons ?? []) : defaultTrustedCrons
        return {
          status: 0,
          stdout: `${JSON.stringify(jobs)}\n`,
          stderr: '',
          timedOut: false,
        }
      }
    }

    if (base === 'node') {
      if (overrides.nodeResult) return overrides.nodeResult
      return {
        status: 0,
        stdout: `${JSON.stringify(defaultTrackerPayload)}\n`,
        stderr: '',
        timedOut: false,
      }
    }

    if (base === 'tmux') {
      const sub = args.find((a) =>
        ['new-session', 'capture-pane', 'send-keys', 'kill-session', 'kill-server'].includes(a),
      )
      if (sub === 'new-session') {
        registerCalls += 1
        paneIdx = 0
        if (installSkillsOnRegister) {
          const skillToolbox = path.join(
            workDir,
            'home',
            '.claude',
            'skills',
            'boss-build',
            'toolbox',
          )
          fs.mkdirSync(skillToolbox, { recursive: true })
          fs.writeFileSync(path.join(skillToolbox, 'skill-config.mjs'), '// stub\n')
        }
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      }
      if (sub === 'capture-pane') {
        const seq = panesPerCall[registerCalls - 1] ?? defaultPanes
        const text = seq[Math.min(paneIdx, seq.length - 1)]
        paneIdx += 1
        return { status: 0, stdout: `${text}\n`, stderr: '', timedOut: false }
      }
      return { status: 0, stdout: '', stderr: '', timedOut: false }
    }

    return { status: 0, stdout: '', stderr: '', timedOut: false }
  }

  const defaultCallMcp = async (opts) => {
    recordedMcpCalls.push(opts)
    const view = overrides.mcpFactoryView ?? defaultFactoryView
    const text = `${JSON.stringify(view)}\n`
    opts.onOutcome?.({ timedOut: false, status: 0, stdout: text, stderr: '', output: text })
    return view
  }

  return {
    root,
    prefix,
    workDir,
    formulaPath,
    logLines,
    teardownCalls,
    recordedCommands,
    recordedMcpCalls,
    defaultFactoryView,
    options: {
      prefix,
      workDir,
      formulaPath,
      sampleOrigin: DEFAULT_SAMPLE_ORIGIN,
      keep: overrides.keep ?? false,
      runCmd: overrides.runCmd ?? runCmd,
      callMcp: overrides.callMcp ?? defaultCallMcp,
      resolveHostTool: (name) => `/usr/bin/${name}`,
      socketExists: () => true,
      sleepMs: async () => {},
      keyDelayMs: 0,
      pollIntervalMs: 0,
      paneSettlePolls: 1,
      log: (line) => logLines.push(line),
      onTeardown: (info) => teardownCalls.push(info),
    },
  }
}

describe('fresh-install harness', () => {
  const tempDirs = []
  after(() => {
    for (const dir of tempDirs) {
      fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    }
  })

  test('parseFormulaPlugins reads %w[...] from real infra/homebrew/bossanova.rb', () => {
    const plugins = parseFormulaPlugins(DEFAULT_FORMULA_PATH)
    assert.ok(Array.isArray(plugins) && plugins.length > 0, 'expected non-empty plugin list')
    assert.ok(plugins.includes('bossd-plugin-claude'), 'expected bossd-plugin-claude')
    assert.ok(plugins.includes('bossd-plugin-repair'), 'expected bossd-plugin-repair')
    for (const p of plugins) {
      assert.match(p, /^bossd-plugin-/)
    }
  })

  test('parseFormulaPlugins throws naming the formula file when %w[...] is missing', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bfi-formula-'))
    tempDirs.push(dir)
    const badFormula = path.join(dir, 'missing-plugins.rb')
    fs.writeFileSync(badFormula, 'class Bossanova < Formula\n  def install\n  end\nend\n')
    assert.throws(
      () => parseFormulaPlugins(badFormula),
      (err) => err instanceof Error && err.message.includes(badFormula),
    )
  })

  test('stage --artifacts lays out bin/, libexec/plugins/ and plugins.sum for every formula plugin', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bfi-stage-'))
    tempDirs.push(dir)
    const artifactsDir = path.join(dir, 'artifacts')
    const outDir = path.join(dir, 'prefix')
    fs.mkdirSync(artifactsDir, { recursive: true })

    const { goos, goarch } = hostPlatformArch()
    const suffix = `${goos}-${goarch}`
    const formulaPlugins = parseFormulaPlugins(DEFAULT_FORMULA_PATH)

    for (const bin of ['boss', 'bossd', 'boss-mcp', ...formulaPlugins]) {
      fs.writeFileSync(path.join(artifactsDir, `${bin}-${suffix}`), `stub-${bin}\n`)
    }

    const result = stageInstall({
      outDir,
      artifactsDir,
      formulaPath: DEFAULT_FORMULA_PATH,
      repoRoot: REPO_ROOT,
    })

    for (const bin of ['boss', 'bossd', 'boss-mcp']) {
      const target = path.join(outDir, 'bin', bin)
      assert.ok(fs.existsSync(target), `expected ${target}`)
      assert.ok((fs.statSync(target).mode & 0o111) !== 0, `${bin} must be executable`)
    }

    const checksums = fs.readFileSync(result.checksumsPath, 'utf8')
    for (const plugin of formulaPlugins) {
      const target = path.join(outDir, 'libexec', 'plugins', plugin)
      assert.ok(fs.existsSync(target), `expected plugin ${target}`)
      assert.ok((fs.statSync(target).mode & 0o111) !== 0, `${plugin} must be executable`)
      assert.match(checksums, new RegExp(`^[0-9a-f]{64}  ${plugin}$`, 'm'))
    }
  })

  test('buildBlankEnv drops every forbidden prefix and BOSS_SOCKET from a polluted environment', () => {
    const saved = {
      BOSS_TOKEN: process.env.BOSS_TOKEN,
      BOSSD_PORT: process.env.BOSSD_PORT,
      GH_TOKEN: process.env.GH_TOKEN,
      LINEAR_API_KEY: process.env.LINEAR_API_KEY,
      ANTHROPIC_API_KEY: process.env.ANTHROPIC_API_KEY,
      OPENAI_API_KEY: process.env.OPENAI_API_KEY,
      BOSS_SOCKET: process.env.BOSS_SOCKET,
    }
    try {
      process.env.BOSS_TOKEN = 'secret-boss'
      process.env.BOSSD_PORT = '9999'
      process.env.GH_TOKEN = 'secret-gh'
      process.env.LINEAR_API_KEY = 'secret-linear'
      process.env.ANTHROPIC_API_KEY = 'secret-anthropic'
      process.env.OPENAI_API_KEY = 'secret-openai'
      process.env.BOSS_SOCKET = '/tmp/leaked.sock'

      const env = buildBlankEnv({
        prefix: '/tmp/bfi-prefix',
        workDir: '/tmp/bfi-work',
        homeDir: '/tmp/bfi-work/home',
        shimsDir: '/tmp/bfi-work/shims',
      })

      assert.equal(env.HOME, '/tmp/bfi-work/home')
      assert.equal(env.XDG_CONFIG_HOME, '/tmp/bfi-work/home/.config')
      assert.equal(env.XDG_STATE_HOME, '/tmp/bfi-work/home/.local/state')
      assert.equal(env.GIT_CONFIG_NOSYSTEM, '1')
      assert.ok(env.PATH.startsWith('/tmp/bfi-prefix/bin:/tmp/bfi-work/shims:'))
      assert.doesNotThrow(() => assertCleanEnv(env))

      for (const forbidden of [
        'BOSS_TOKEN',
        'BOSSD_PORT',
        'GH_TOKEN',
        'LINEAR_API_KEY',
        'ANTHROPIC_API_KEY',
        'OPENAI_API_KEY',
        'BOSS_SOCKET',
      ]) {
        assert.equal(Object.hasOwn(env, forbidden), false, `must not inherit ${forbidden}`)
      }

      assert.throws(
        () => assertCleanEnv({ ...env, BOSS_SOCKET: '/tmp/bad.sock' }),
        (err) => err instanceof FreshInstallStepError && err.step === 'blank-home',
      )
      assert.throws(
        () => assertCleanEnv({ ...env, LINEAR_API_KEY: 'lin_api_xxx' }),
        (err) => err instanceof FreshInstallStepError && err.step === 'blank-home',
      )
    } finally {
      for (const [k, v] of Object.entries(saved)) {
        if (v === undefined) delete process.env[k]
        else process.env[k] = v
      }
    }
  })

  test('helpers parse repo list, prompt endings, and disabled stage reasons', () => {
    const table = [
      'ID     NAME    PATH              BRANCH  TRUSTED  SETUP',
      'r-123  sample  /tmp/bfi/sample   main    no       -',
    ].join('\n')
    assert.deepEqual(parseRepoList(table), [
      {
        id: 'r-123',
        name: 'sample',
        localPath: '/tmp/bfi/sample',
        branch: 'main',
        trusted: 'no',
        setup: '-',
      },
    ])
    assert.deepEqual(parseRepoList('No repositories registered.\n'), [])

    assert.equal(findPromptLikeEnding('Proceed? [y/N]'), 'Proceed? [y/N]')
    assert.equal(findPromptLikeEnding('Enter password: '), 'Enter password: ')
    assert.equal(findPromptLikeEnding('Done.\n'), null)

    const logText = JSON.stringify({
      level: 'warn',
      job: 'factory-verify',
      stage: 'verify',
      preflight:
        'gate script /home/.claude/skills/boss-verify/toolbox/cron-gates/boss-verify.mjs is not installed',
      message: 'seeded default factory stage cron disabled after preflight failure',
    })
    assert.match(
      findDisabledStageReason(logText, { stage: 'verify', jobName: 'factory-verify' }) ?? '',
      /gate script.*not installed/,
    )
  })

  test('parseCliArgs parses stage/run flags strictly and rejects unknown flags', () => {
    const staged = parseCliArgs(['stage', '--out', '/tmp/p', '--version', 'v1.2.3'])
    assert.equal(staged.verb, 'stage')
    assert.equal(staged.out, '/tmp/p')
    assert.equal(staged.version, 'v1.2.3')

    const ran = parseCliArgs(['run', '--prefix', '/tmp/p', '--keep'])
    assert.equal(ran.verb, 'run')
    assert.equal(ran.prefix, '/tmp/p')
    assert.equal(ran.keep, true)

    assert.throws(() => parseCliArgs(['run', '--prefix', '/tmp/p', '--bogus']))
  })

  test('broken default: missing verify cron fails step stage-crons naming verify', async () => {
    const h = makeCannedHarness({
      trustedCrons: [
        {
          id: 'c1',
          repo_id: 'repo-trusted',
          name: 'factory-plan',
          prompt: '/boss-plan',
          enabled: true,
          managed_by: 'boss-defaults',
        },
        {
          id: 'c2',
          repo_id: 'repo-trusted',
          name: 'factory-build',
          prompt: '/boss-build',
          enabled: true,
          managed_by: 'boss-defaults',
        },
      ],
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'stage-crons')
    assert.match(caught.detail, /verify/i)
    assert.match(formatStepFailure(caught), /^fresh-install: step stage-crons failed: .*verify/i)
    assert.equal(h.teardownCalls.length, 1, 'teardown must run once in finally on failure')
    assert.ok(fs.existsSync(h.workDir), 'failed run must keep work dir for log inspection')
  })

  test('broken default: disabled verify cron fails step stage-crons carrying preflight reason', async () => {
    const preflightReason = 'node is not on the daemon PATH'
    const h = makeCannedHarness({
      trustedCrons: [
        {
          id: 'c1',
          repo_id: 'repo-trusted',
          name: 'factory-plan',
          prompt: '/boss-plan',
          enabled: true,
          managed_by: 'boss-defaults',
        },
        {
          id: 'c2',
          repo_id: 'repo-trusted',
          name: 'factory-build',
          prompt: '/boss-build',
          enabled: true,
          managed_by: 'boss-defaults',
        },
        {
          id: 'c3',
          repo_id: 'repo-trusted',
          name: 'factory-verify',
          prompt: '/boss-verify',
          enabled: false,
          managed_by: 'boss-defaults',
        },
      ],
      bossdLogContent: `${JSON.stringify({
        level: 'warn',
        job: 'factory-verify',
        stage: 'verify',
        preflight: preflightReason,
        message: 'seeded default factory stage cron disabled after preflight failure',
      })}\n`,
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'stage-crons')
    assert.match(caught.detail, /verify/i)
    assert.ok(caught.detail.includes(preflightReason), `expected reason in: ${caught.detail}`)
    assert.match(formatStepFailure(caught), /^fresh-install: step stage-crons failed:/)
  })

  test('broken default: retro cron seeded fails step stage-crons naming retro', async () => {
    const h = makeCannedHarness({
      trustedCrons: [
        {
          id: 'c1',
          repo_id: 'repo-trusted',
          name: 'factory-plan',
          prompt: '/boss-plan',
          enabled: true,
          managed_by: 'boss-defaults',
        },
        {
          id: 'c2',
          repo_id: 'repo-trusted',
          name: 'factory-build',
          prompt: '/boss-build',
          enabled: true,
          managed_by: 'boss-defaults',
        },
        {
          id: 'c3',
          repo_id: 'repo-trusted',
          name: 'factory-verify',
          prompt: '/boss-verify',
          enabled: true,
          managed_by: 'boss-defaults',
        },
        {
          id: 'c4',
          repo_id: 'repo-trusted',
          name: 'factory-retro',
          prompt: '/boss-retro',
          enabled: true,
          managed_by: 'boss-defaults',
        },
      ],
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'stage-crons')
    assert.match(caught.detail, /retro/i)
  })

  test('broken default: tracker resolving to linear fails step tracker with reason', async () => {
    const h = makeCannedHarness({
      trackerPayload: {
        config: { adapters: { tracker: 'linear' }, trackerConfig: { linear: {} } },
        detection: { tracker: 'linear', reason: 'default' },
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'tracker')
    assert.match(caught.detail, /linear/i)
    assert.match(caught.detail, /default/i)
    assert.match(formatStepFailure(caught), /^fresh-install: step tracker failed:/)
  })

  test('broken default: missing skill toolbox fails step skills-installed naming BOS-2678', async () => {
    const h = makeCannedHarness({ installSkillsOnRegister: false })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'skills-installed')
    assert.match(caught.detail, /BOS-2678/)
    assert.match(formatStepFailure(caught), /^fresh-install: step skills-installed failed:/)
  })

  test('post-submit TUI timeout fails step register with captured pane instead of succeeding', async () => {
    const stuckPane = 'Add a local repository\nError: registration failed on server'
    const h = makeCannedHarness({
      panesPerCall: [
        [
          'Open project\nClone from URL\n[enter] select  [esc] back',
          'Add a local repository\nPath\n[enter] continue  [esc] back',
          'Add a local repository\nName\nSetup command\nTrust this repository?\nMerge strategy\nAutomation\nAdd Repository',
          stuckPane,
        ],
      ],
    })
    tempDirs.push(h.root)

    const realNow = Date.now
    let fakeNow = realNow()
    Date.now = () => fakeNow
    let caught
    try {
      await runScenario({
        ...h.options,
        sleepMs: async () => {
          fakeNow += 120_000
        },
      })
    } catch (err) {
      caught = err
    } finally {
      Date.now = realNow
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'register')
    assert.match(caught.detail, /timed out/i)
    assert.ok(caught.output.includes(stuckPane), 'timeout error must include captured pane text')

    // Clean tmux exit after submit still succeeds and moves on to boss repo ls.
    const exitHarness = makeCannedHarness()
    tempDirs.push(exitHarness.root)
    const baseRunCmd = exitHarness.options.runCmd
    let captureCount = 0
    const exitResult = await runScenario({
      ...exitHarness.options,
      runCmd: (cmd, args, opts) => {
        if (path.basename(cmd) === 'tmux' && args.includes('capture-pane')) {
          captureCount += 1
          // After details pane (4th capture in first registration), simulate clean TUI exit.
          if (captureCount === 5) {
            return { status: 1, stdout: '', stderr: "can't find pane", timedOut: false }
          }
        }
        return baseRunCmd(cmd, args, opts)
      },
    })
    assert.equal(exitResult.steps[4].name, 'register')
  })

  test('repository setup review after the add wizard is accepted and registration completes', async () => {
    const detailsPane =
      'Add a local repository\nName\nSetup command\nTrust this repository?\nMerge strategy\nAutomation\nAdd Repository'
    const review = (footer) =>
      [
        '█▄▄  Repository setup',
        'Repository setup: @bossanova-dev/fresh-install-sample',
        'Before you start [pgup/pgdown] scroll',
        '[t] trust repository',
        '    Setting                   Value                      Source',
        '    Tracker                   github                     detected',
        `  ${footer}  [p] set up Bossanova PR  [m]erge policy  [esc] skip`,
      ].join('\n')
    // The review loads its fields, then its setup questions, before Enter accepts it.
    const setupPanes = [
      '█▄▄  Repository setup\nLoading repository setup…',
      review('Loading setup questions…'),
      review('[enter] looks good'),
    ]
    const h = makeCannedHarness()
    tempDirs.push(h.root)
    const baseRunCmd = h.options.runCmd
    let screen = 'source'
    let detailsEnters = 0
    let setupPolls = 0
    const enterOnSetup = []
    const pane = (text) => ({ status: 0, stdout: `${text}\n`, stderr: '', timedOut: false })
    const result = await runScenario({
      ...h.options,
      runCmd: (cmd, args, opts) => {
        if (path.basename(cmd) !== 'tmux') return baseRunCmd(cmd, args, opts)
        if (args.includes('new-session')) screen = 'source'
        if (args.includes('send-keys') && args.includes('Enter')) {
          if (screen === 'source') screen = 'path'
          else if (screen === 'path') {
            screen = 'details'
            detailsEnters = 0
          } else if (screen === 'details') {
            // Submitting the six-field form opens the review the add wizard now ends with.
            detailsEnters += 1
            if (detailsEnters === 6) {
              screen = 'setup'
              setupPolls = 0
            }
          } else if (screen === 'setup') {
            enterOnSetup.push(setupPolls)
            screen = 'home'
          }
        }
        if (args.includes('capture-pane')) {
          if (screen === 'source') return pane('Open project\nClone from URL\n[enter] select')
          if (screen === 'path') return pane('Add a local repository\nPath\n[enter] continue')
          if (screen === 'details') return pane(detailsPane)
          if (screen === 'setup') {
            setupPolls += 1
            return pane(setupPanes[Math.min(setupPolls, setupPanes.length) - 1])
          }
          return pane('You have no active sessions')
        }
        return baseRunCmd(cmd, args, opts)
      },
    })
    assert.ok(
      result.steps.some((s) => s.name === 'register'),
      'register step completes',
    )
    assert.deepEqual(
      enterOnSetup,
      [3, 3],
      'both registrations accept the loaded review exactly once',
    )
  })

  test('broken default: unexpected TUI screen fails step register with captured pane text', async () => {
    const unexpectedPane = 'Sign in to Bossanova Cloud?\nPress [y/N] to continue'
    const h = makeCannedHarness({
      panesPerCall: [[unexpectedPane]],
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'register')
    assert.ok(caught.output.includes(unexpectedPane), 'error output must carry captured pane text')
    assert.match(formatStepFailure(caught), /^fresh-install: step register failed:/)
  })

  test('broken default: repo show reporting canAutoMerge/can_auto_merge true fails step repo-defaults', async () => {
    for (const badPayload of [
      { canAutoMerge: true, canAutoRepair: true, isTrusted: false },
      { can_auto_merge: true, can_auto_repair: true, is_trusted: false },
    ]) {
      const h = makeCannedHarness({ repoShow: badPayload })
      tempDirs.push(h.root)

      let caught
      try {
        await runScenario(h.options)
      } catch (err) {
        caught = err
      }
      assert.ok(caught instanceof FreshInstallStepError)
      assert.equal(caught.step, 'repo-defaults')
      assert.match(caught.detail, /auto-merge/i)
      assert.match(formatStepFailure(caught), /^fresh-install: step repo-defaults failed:/)
    }
  })

  test('broken default: non-TUI command ending with a prompt-like line fails step no-input', async () => {
    const h = makeCannedHarness({
      doctorResult: {
        status: 0,
        stdout: 'Continue setup? [y/N]',
        stderr: '',
        timedOut: false,
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'no-input')
    assert.match(caught.detail, /prompt-like/i)
    assert.match(formatStepFailure(caught), /^fresh-install: step no-input failed:/)
  })

  test('darwin detached doctor tolerates only a missing LaunchAgent plist when socket is reachable', async () => {
    const okHarness = makeCannedHarness({
      doctorResult: {
        status: 1,
        stdout:
          [
            'FAIL LaunchAgent plist /tmp/home/Library/LaunchAgents/com.bossanova.bossd.plist: open /tmp/home/Library/LaunchAgents/com.bossanova.bossd.plist: no such file or directory',
            'daemon socket: /tmp/home/Library/Application Support/bossanova/bossd.sock — reachable',
          ].join('\n') + '\n',
        stderr: '',
        timedOut: false,
      },
    })
    tempDirs.push(okHarness.root)
    const okResult = await runScenario({ ...okHarness.options, platform: 'darwin' })
    assert.equal(okResult.steps[3].name, 'daemon')

    const badHarness = makeCannedHarness({
      doctorResult: {
        status: 1,
        stdout:
          [
            'FAIL LaunchAgent plist /tmp/home/Library/LaunchAgents/com.bossanova.bossd.plist: open /tmp/home/Library/LaunchAgents/com.bossanova.bossd.plist: no such file or directory',
            'FAIL staged bossd: checksum mismatch',
            'daemon socket: /tmp/home/Library/Application Support/bossanova/bossd.sock — reachable',
          ].join('\n') + '\n',
        stderr: '',
        timedOut: false,
      },
    })
    tempDirs.push(badHarness.root)
    let caught
    try {
      await runScenario({ ...badHarness.options, platform: 'darwin' })
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'daemon')
    assert.match(caught.detail, /FAIL LaunchAgent|FAIL staged bossd/i)

    const nonFailCases = [
      'staged bossd: /tmp/home/Library/Application Support/bossanova/bin/bossd — stale (staged binary differs from source)',
      'running executable: /tmp/home/bin/bossd (PID 42) — not running (the recorded process is gone; this daemon state record is stale)',
      'running executable: /tmp/home/bin/bossd (PID 42) — stale: the process started 2026-01-01T00:00:00Z but the staged binary was written 2026-01-01T01:00:00Z',
      'protected root /Users/test/Desktop: denied (operation not permitted)',
      'protected root /Users/test/Documents: blocked',
      "service PATH: stale — the running daemon still uses the installed PATH; run 'boss daemon restart'",
      'credential sharing: revoked — synced Codex accounts are unusable on this machine',
      '✗ standalone symbol failure',
    ]
    for (const badLine of nonFailCases) {
      const h = makeCannedHarness({
        doctorResult: {
          status: 1,
          stdout:
            [
              'FAIL LaunchAgent plist /tmp/home/Library/LaunchAgents/com.bossanova.bossd.plist: open /tmp/home/Library/LaunchAgents/com.bossanova.bossd.plist: no such file or directory',
              badLine,
              'daemon socket: /tmp/home/Library/Application Support/bossanova/bossd.sock — reachable',
            ].join('\n') + '\n',
          stderr: 'boss: daemon doctor found unhealthy state\n',
          timedOut: false,
        },
      })
      tempDirs.push(h.root)
      let errCaught
      try {
        await runScenario({ ...h.options, platform: 'darwin' })
      } catch (err) {
        errCaught = err
      }
      assert.ok(errCaught instanceof FreshInstallStepError, `expected failure for: ${badLine}`)
      assert.equal(errCaught.step, 'daemon')
      assert.ok(
        errCaught.detail.includes(badLine),
        `expected detail to include "${badLine}", got: ${errCaught.detail}`,
      )
    }
  })

  test('blank-home rejects non-empty --work dir and preserves existing contents', async () => {
    const h = makeCannedHarness({ keep: false })
    tempDirs.push(h.root)
    fs.mkdirSync(h.workDir, { recursive: true })
    const existingFile = path.join(h.workDir, 'important.txt')
    fs.writeFileSync(existingFile, 'do not delete\n')

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'blank-home')
    assert.match(caught.detail, /work dir not empty/i)
    assert.equal(fs.readFileSync(existingFile, 'utf8'), 'do not delete\n')
    assert.equal(fs.existsSync(path.join(h.workDir, 'home')), false)

    const fileWork = path.join(h.root, 'not-a-dir')
    fs.writeFileSync(fileWork, 'keep file\n')
    let fileErr
    try {
      await runScenario({ ...h.options, workDir: fileWork })
    } catch (err) {
      fileErr = err
    }
    assert.ok(fileErr instanceof FreshInstallStepError)
    assert.equal(fileErr.step, 'blank-home')
    assert.match(fileErr.detail, /not a directory/i)
    assert.equal(fs.readFileSync(fileWork, 'utf8'), 'keep file\n')
  })

  test('defaults-shown: factory view disagreeing with cron list fails with stages.verify path', async () => {
    const base = makeCannedHarness()
    tempDirs.push(base.root)
    const badView = structuredClone(base.defaultFactoryView)
    badView.stages.find((s) => s.stage === 'verify').state = 'REPO_FACTORY_STAGE_STATE_DISABLED'

    const h = makeCannedHarness({ factoryView: badView, mcpFactoryView: badView })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'defaults-shown')
    assert.match(
      formatStepFailure(caught),
      /^fresh-install: step defaults-shown failed: stages\.verify:/,
    )
  })

  test('defaults-shown: boss repo factory exiting non-zero fails naming command and stderr', async () => {
    const h = makeCannedHarness({
      factoryCliResult: {
        status: 1,
        stdout: '',
        stderr: 'daemon unavailable: connection refused\n',
        timedOut: false,
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'defaults-shown')
    assert.match(caught.detail, /boss repo factory/)
    assert.ok(
      caught.detail.includes('daemon unavailable: connection refused'),
      `expected stderr in detail, got: ${caught.detail}`,
    )
    assert.match(
      formatStepFailure(caught),
      /^fresh-install: step defaults-shown failed: .*boss repo factory/,
    )
  })

  test('defaults-shown: boss repo factory printing non-JSON fails naming command', async () => {
    const h = makeCannedHarness({
      factoryCliResult: {
        status: 0,
        stdout: 'Stages\n  plan on\n',
        stderr: '',
        timedOut: false,
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'defaults-shown')
    assert.match(caught.detail, /boss repo factory/)
    assert.match(
      formatStepFailure(caught),
      /^fresh-install: step defaults-shown failed: .*boss repo factory/,
    )
  })

  test('defaults-shown: MCP get_repo_factory disagreeing with CLI view fails with mcp. path', async () => {
    const base = makeCannedHarness()
    tempDirs.push(base.root)
    const badMcpView = structuredClone(base.defaultFactoryView)
    badMcpView.stages.find((s) => s.stage === 'verify').state = 'REPO_FACTORY_STAGE_STATE_DISABLED'

    const h = makeCannedHarness({ mcpFactoryView: badMcpView })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'defaults-shown')
    assert.match(formatStepFailure(caught), /^fresh-install: step defaults-shown failed: mcp\./)
  })

  test('defaults-shown: MCP timeout fails with mcp: timed out and records timeout for no-input', async () => {
    const seenOpts = []
    const hTimeout = makeCannedHarness({
      callMcp: async (opts) => {
        seenOpts.push(opts)
        const err = new McpCallError('mcp: timed out', {
          timedOut: true,
          status: null,
          stdout: '',
          stderr: '',
          output: '',
        })
        opts.onOutcome?.({ timedOut: true, status: null, stdout: '', stderr: '', output: '' })
        throw err
      },
    })
    tempDirs.push(hTimeout.root)

    let caught
    try {
      await runScenario(hTimeout.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'defaults-shown')
    assert.equal(caught.detail, 'mcp: timed out')
    assert.equal(
      formatStepFailure(caught),
      'fresh-install: step defaults-shown failed: mcp: timed out',
    )
    assert.equal(seenOpts.length, 1)
    assert.equal(typeof seenOpts[0].onOutcome, 'function')

    const base = makeCannedHarness()
    tempDirs.push(base.root)
    const hNoInput = makeCannedHarness({
      callMcp: async (opts) => {
        opts.onOutcome?.({
          timedOut: true,
          status: null,
          stdout: '',
          stderr: '',
          output: 'mcp deadline exceeded',
        })
        return base.defaultFactoryView
      },
    })
    tempDirs.push(hNoInput.root)

    let noInputErr
    try {
      await runScenario(hNoInput.options)
    } catch (err) {
      noInputErr = err
    }
    assert.ok(noInputErr instanceof FreshInstallStepError)
    assert.equal(noInputErr.step, 'no-input')
    assert.match(noInputErr.detail, /timed out.*defaults-shown.*get_repo_factory/)
  })

  test('happy path passes every step in order and calls teardown once in finally', async () => {
    const h = makeCannedHarness()
    tempDirs.push(h.root)

    const result = await runScenario(h.options)
    assert.deepEqual(
      result.steps.map((s) => s.name),
      [
        'blank-home',
        'install',
        'sample-repo',
        'daemon',
        'register',
        'repo-defaults',
        'stage-crons',
        'tracker',
        'defaults-shown',
        'no-input',
      ],
    )
    assert.equal(h.recordedMcpCalls.length, 1)
    assert.equal(h.recordedMcpCalls[0].tool, 'get_repo_factory')
    assert.deepEqual(h.recordedMcpCalls[0].args, { repo_id: 'repo-trusted' })
    assert.equal(h.recordedMcpCalls[0].binary, path.join(h.prefix, 'bin', 'boss-mcp'))

    const allLogs = h.logLines.join('\n')
    assert.match(allLogs, /boss repo factory repo-trusted --json/)
    assert.match(allLogs, /boss-mcp get_repo_factory \(repo-trusted\)/)
    assert.match(allLogs, /boss cron ls --repo repo-trusted --json/)
    assert.match(allLogs, /boss repo show repo-trusted --json/)

    assert.equal(h.teardownCalls.length, 1, 'teardown must run exactly once on success')
    assert.equal(h.teardownCalls[0].failed, false)
    assert.equal(fs.existsSync(h.workDir), false, 'successful run without --keep removes work dir')
  })
})

const LIVE_GH_TOKEN = 'ghp_live_secret_token_9876543210'
const LIVE_CLAUDE_TOKEN = 'sk-ant-oat01-live-secret-token-abcdef'
const LIVE_SAMPLE_REPO = 'acme/bfi-sample'
const LIVE_HEAD_SHA = 'a'.repeat(40)
const OTHER_HEAD_SHA = 'b'.repeat(40)
const SAMPLE_PROOF_DIGEST = `sha256:${'0'.repeat(64)}`

function makeProofComment({
  head = LIVE_HEAD_SHA,
  page = null,
  level = 'moderate',
  bodyText = 'Proof summary details.',
  htmlUrl = `https://github.com/${LIVE_SAMPLE_REPO}/pull/42#issuecomment-1`,
} = {}) {
  const wire = JSON.stringify({
    schema: 'boss-proof/1',
    head,
    page,
    level,
    asks: [],
    loweredBy: [],
    digest: SAMPLE_PROOF_DIGEST,
  })
  const marker = `${PROOF_MARKER} ${wire} -->`
  return {
    html_url: htmlUrl,
    body: bodyText ? `${marker}\n\n${bodyText}` : marker,
  }
}

function makeLiveHarness(overrides = {}) {
  const sampleRepo = overrides.sampleRepo ?? LIVE_SAMPLE_REPO
  const sampleOrigin = `https://github.com/${sampleRepo}.git`
  const prNumber = overrides.prNumber ?? 42
  const headSha = overrides.headSha ?? LIVE_HEAD_SHA
  const prUrl = `https://github.com/${sampleRepo}/pull/${prNumber}`
  const issueNumber = overrides.issueNumber ?? 7
  const issueUrl = `https://github.com/${sampleRepo}/issues/${issueNumber}`
  const buildPrNumber = overrides.buildPrNumber ?? 43
  const buildPrUrl = `https://github.com/${sampleRepo}/pull/${buildPrNumber}`

  let fakeNow = overrides.startNowMs ?? 1_700_000_000_000
  const events = []

  const baseFactoryView = {
    stages: [
      {
        stage: 'plan',
        job_name: 'factory-plan',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: [
          {
            id: 'cron-plan',
            name: 'factory-plan',
            is_enabled: true,
            schedule: '*/15 * * * *',
            prompt: '/boss-plan',
            agent_name: 'claude',
            gate_command: '',
            managed_by: 'boss-defaults',
          },
        ],
      },
      {
        stage: 'build',
        job_name: 'factory-build',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: [
          {
            id: 'cron-build',
            name: 'factory-build',
            is_enabled: true,
            schedule: '*/15 * * * *',
            prompt: '/boss-build',
            agent_name: 'claude',
            gate_command: '',
            managed_by: 'boss-defaults',
          },
        ],
      },
      {
        stage: 'verify',
        job_name: 'factory-verify',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: [
          {
            id: 'cron-verify',
            name: 'factory-verify',
            is_enabled: true,
            schedule: '*/10 * * * *',
            prompt: '/boss-verify',
            agent_name: 'claude',
            gate_command: '',
            managed_by: 'boss-defaults',
          },
        ],
      },
      {
        stage: 'retro',
        job_name: 'factory-retro',
        state: 'REPO_FACTORY_STAGE_STATE_MISSING',
        cron_jobs: [],
      },
    ],
    settings: {
      id: 'repo-trusted',
      display_name: 'sample',
      merge_strategy: 'MERGE_STRATEGY_MERGE',
      can_auto_merge: false,
      can_auto_merge_dependabot: true,
      can_auto_repair: true,
      should_archive_sessions_after_merge: true,
      should_keep_branches_current: false,
      can_auto_delete_branches: false,
      is_trusted: true,
      setup_script: '',
      serve_script: '',
      has_linear_key: false,
      has_sentry_key: false,
    },
    tracker: {
      tracker: 'github',
      reason: 'github-origin',
      github_repository: sampleRepo,
      error_message: '',
    },
  }

  const trackerPayload = {
    config: {
      adapters: { tracker: 'github' },
      trackerConfig: { github: { repository: sampleRepo } },
    },
    detection: {
      tracker: 'github',
      reason: 'github-origin',
      block: { repository: sampleRepo },
    },
    trusted: {
      config: {
        adapters: { tracker: 'github' },
        trackerConfig: { github: { repository: sampleRepo } },
      },
      detection: {
        tracker: 'github',
        reason: 'github-origin',
        block: { repository: sampleRepo },
      },
    },
  }

  const base = makeCannedHarness({
    factoryView: baseFactoryView,
    mcpFactoryView: baseFactoryView,
    trackerPayload,
    keep: overrides.keep ?? false,
  })

  const sampleDir = path.join(base.workDir, 'sample')
  const homeDir = path.join(base.workDir, 'home')
  const baseRunCmd = base.options.runCmd
  const liveCommands = []

  const untrustedRepoShow = {
    id: 'repo-untrusted',
    displayName: 'sample',
    localPath: sampleDir,
    originUrl: sampleOrigin,
    defaultBaseBranch: 'main',
    canAutoMerge: false,
    canAutoMergeDependabot: true,
    canAutoRepair: true,
    isTrusted: false,
    mergeStrategy: 'merge',
  }
  const trustedRepoShow = {
    id: 'repo-trusted',
    displayName: 'sample',
    localPath: sampleDir,
    originUrl: sampleOrigin,
    defaultBaseBranch: 'main',
    canAutoMerge: false,
    canAutoMergeDependabot: true,
    canAutoRepair: true,
    shouldArchiveSessionsAfterMerge: true,
    shouldKeepBranchesCurrent: false,
    canAutoDeleteBranches: false,
    mergeStrategy: 'merge',
    setupScript: null,
    serveScript: null,
    hasLinearApiKey: false,
    hasSentryAuthToken: false,
    isTrusted: true,
  }

  let repoRemoved = false
  let issueOpened = false
  const defaultStatuses = overrides.statuses ?? [
    {
      context: VERIFY_CONTEXT,
      state: 'success',
      description: 'needs human: human PR',
      updated_at: '2026-01-01T00:05:00Z',
    },
    {
      context: RECEIPT_CONTEXT,
      state: 'success',
      description: `${RECEIPT_DESCRIPTION_PREFIX}clean`,
      updated_at: '2026-01-01T00:04:00Z',
    },
  ]
  const defaultComments = overrides.comments ?? [makeProofComment({ head: headSha, page: null })]
  const defaultLabels = overrides.labels ?? REQUIRED_QUEUE_LABELS.map((name) => ({ name }))
  const defaultIssueView = overrides.issueView ?? {
    state: 'OPEN',
    labels: [
      { name: GITHUB_DEFAULT_STATES.planned },
      { name: GITHUB_DEFAULT_LABELS.agentBuild },
      { name: GITHUB_DEFAULT_LABELS.agentQuestion },
    ],
  }
  const defaultBuildPrs = overrides.buildPrs ?? [
    {
      number: buildPrNumber,
      url: buildPrUrl,
      body: `Tracker issue: ${issueUrl}\n\nAdds shout(text).`,
      isDraft: true,
      headRefName: `boss/gh-${issueNumber}-shout`,
    },
  ]
  const defaultPrFiles = overrides.prFiles ?? [{ path: 'src/index.mjs' }]

  const runCmd = (cmd, args, opts = {}) => {
    liveCommands.push({ cmd, args, opts })
    const baseName = path.basename(cmd)

    if (overrides.onCmd) {
      const custom = overrides.onCmd(cmd, args, opts, {
        sampleDir,
        homeDir,
        events,
      })
      if (custom !== undefined) return custom
    }

    if (baseName === 'gh') {
      if (args[0] === 'auth' && args[1] === 'login') {
        events.push('gh-auth-login')
        const ghCfgDir = path.join(homeDir, '.config', 'gh')
        fs.mkdirSync(ghCfgDir, { recursive: true })
        fs.writeFileSync(path.join(ghCfgDir, 'hosts.yml'), 'github.com:\n  oauth_token: stub\n')
        fs.writeFileSync(path.join(homeDir, '.git-credentials'), 'https://x:stub@github.com\n')
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      }
      if (args[0] === 'auth' && args[1] === 'status') {
        return { status: 0, stdout: 'Logged in to github.com\n', stderr: '', timedOut: false }
      }
      if (args[0] === 'auth' && args[1] === 'setup-git') {
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      }
      if (args[0] === 'auth' && args[1] === 'logout') {
        events.push('gh-auth-logout')
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      }
      if (args[0] === 'label' && args[1] === 'list') {
        const labels =
          typeof overrides.getLabels === 'function' ? overrides.getLabels() : defaultLabels
        return { status: 0, stdout: `${JSON.stringify(labels)}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'issue' && args[1] === 'list') {
        const list = overrides.openIssues ?? []
        return { status: 0, stdout: `${JSON.stringify(list)}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'issue' && args[1] === 'create') {
        issueOpened = true
        events.push('gh-issue-create')
        return { status: 0, stdout: `${issueUrl}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'issue' && args[1] === 'view') {
        const view =
          typeof overrides.getIssueView === 'function' ? overrides.getIssueView() : defaultIssueView
        return { status: 0, stdout: `${JSON.stringify(view)}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'issue' && args[1] === 'close') {
        events.push(`gh-issue-close:${args[2]}`)
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      }
      if (args[0] === 'pr' && args[1] === 'list') {
        const list =
          typeof overrides.getPrList === 'function'
            ? overrides.getPrList({ issueOpened })
            : issueOpened
              ? defaultBuildPrs
              : (overrides.openPrs ?? [])
        return { status: 0, stdout: `${JSON.stringify(list)}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'pr' && args[1] === 'view') {
        const view =
          typeof overrides.getPrView === 'function'
            ? overrides.getPrView(args[2])
            : { files: defaultPrFiles }
        return { status: 0, stdout: `${JSON.stringify(view)}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'pr' && args[1] === 'create') {
        events.push('gh-pr-create')
        return { status: 0, stdout: `${prUrl}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'pr' && args[1] === 'close') {
        events.push(`gh-pr-close:${args[2]}`)
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      }
      if (args[0] === 'api' && args[1]?.includes('/statuses')) {
        const statuses =
          typeof overrides.getStatuses === 'function' ? overrides.getStatuses() : defaultStatuses
        return { status: 0, stdout: `${JSON.stringify(statuses)}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'api' && args[1]?.includes('/comments')) {
        const comments =
          typeof overrides.getComments === 'function' ? overrides.getComments() : defaultComments
        return { status: 0, stdout: `${JSON.stringify(comments)}\n`, stderr: '', timedOut: false }
      }
      return { status: 0, stdout: '', stderr: '', timedOut: false }
    }

    if (baseName === 'claude') {
      fs.mkdirSync(path.join(homeDir, '.claude'), { recursive: true })
      fs.writeFileSync(path.join(homeDir, '.claude', '.credentials.json'), '{"token":"stub"}\n')
      fs.writeFileSync(path.join(homeDir, '.claude.json'), '{"oauth":"stub"}\n')
      fs.mkdirSync(path.join(homeDir, '.config', 'claude'), { recursive: true })
      fs.writeFileSync(path.join(homeDir, '.config', 'claude', 'auth.json'), '{"token":"stub"}\n')
      return { status: 0, stdout: '2.0.0 (Claude Code)\n', stderr: '', timedOut: false }
    }

    if (baseName === 'git') {
      if (args[0] === 'clone') {
        const targetDir = args[2]
        fs.mkdirSync(path.join(targetDir, 'src'), { recursive: true })
        fs.writeFileSync(path.join(targetDir, 'README.md'), '# Sample\n')
        fs.writeFileSync(path.join(targetDir, 'src', 'index.mjs'), 'export const x = 1\n')
        if (overrides.cloneExtraFiles) {
          for (const [rel, content] of Object.entries(overrides.cloneExtraFiles)) {
            const full = path.join(targetDir, rel)
            fs.mkdirSync(path.dirname(full), { recursive: true })
            fs.writeFileSync(full, content)
          }
        }
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      }
      if (args[0] === 'rev-parse' && args[1] === '--abbrev-ref') {
        return { status: 0, stdout: 'main\n', stderr: '', timedOut: false }
      }
      if (args[0] === 'rev-parse' && args[1] === 'HEAD') {
        return { status: 0, stdout: `${headSha}\n`, stderr: '', timedOut: false }
      }
      return { status: 0, stdout: '', stderr: '', timedOut: false }
    }

    if (baseName === 'boss') {
      if (args[0] === 'repo' && args[1] === 'remove') {
        repoRemoved = true
        return { status: 0, stdout: 'Removed.\n', stderr: '', timedOut: false }
      }
      if (args[0] === 'repo' && args[1] === 'ls') {
        const id = repoRemoved ? 'repo-trusted' : 'repo-untrusted'
        const trusted = repoRemoved ? 'yes' : 'no'
        const rows = [
          'ID              NAME    PATH                                    BRANCH  TRUSTED  SETUP',
          `${id}  sample  ${sampleDir}  main    ${trusted}      -`,
        ]
        return { status: 0, stdout: `${rows.join('\n')}\n`, stderr: '', timedOut: false }
      }
      if (args[0] === 'repo' && args[1] === 'show') {
        const payload = args[2] === 'repo-trusted' ? trustedRepoShow : untrustedRepoShow
        return { status: 0, stdout: `${JSON.stringify(payload)}\n`, stderr: '', timedOut: false }
      }
    }

    return baseRunCmd(cmd, args, opts)
  }

  const parentEnv =
    overrides.parentEnv ??
    Object.freeze({
      BFI_LIVE_GH_TOKEN: LIVE_GH_TOKEN,
      BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN: LIVE_CLAUDE_TOKEN,
      BFI_LIVE_SAMPLE_REPO: sampleRepo,
    })

  return {
    ...base,
    sampleDir,
    homeDir,
    liveCommands,
    events,
    options: {
      ...base.options,
      live: true,
      parentEnv,
      runId: overrides.runId ?? 'test-run-1',
      now: () => fakeNow,
      sleepMs: async (ms) => {
        fakeNow += ms
      },
      runCmd,
      resolveHostTool: (name) => `/opt/tools/${name}/bin/${name}`,
      onTeardown: (info) => {
        events.push(`teardown:failed=${info.failed}:kept=${info.kept}`)
        base.teardownCalls.push(info)
      },
    },
  }
}

describe('fresh-install live leg', () => {
  const tempDirs = []
  after(() => {
    for (const dir of tempDirs) {
      fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    }
  })

  test('parseCliArgs accepts run --live and rejects stage --live', () => {
    const ran = parseCliArgs(['run', '--prefix', '/tmp/p', '--live'])
    assert.equal(ran.verb, 'run')
    assert.equal(ran.prefix, '/tmp/p')
    assert.equal(ran.live, true)

    assert.throws(() => parseCliArgs(['stage', '--out', '/tmp/p', '--live']), /run-only flags/i)
  })

  test('offline run refuses BFI_LIVE_* in parentEnv at blank-home without leaking values', async () => {
    const ghSecret = 'ghp_offline_leak_secret_111'
    const claudeSecret = 'sk-ant-offline-leak-222'
    const h = makeCannedHarness()
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario({
        ...h.options,
        live: false,
        parentEnv: {
          BFI_LIVE_GH_TOKEN: ghSecret,
          BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN: claudeSecret,
          BFI_LIVE_SAMPLE_REPO: LIVE_SAMPLE_REPO,
        },
      })
    } catch (err) {
      caught = err
    }

    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'blank-home')
    assert.ok(caught.detail.includes('BFI_LIVE_GH_TOKEN'))
    assert.ok(caught.detail.includes('BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN'))
    assert.ok(caught.detail.includes('BFI_LIVE_SAMPLE_REPO'))

    const combined = `${caught.message}\n${caught.detail}\n${caught.output}\n${h.logLines.join('\n')}`
    assert.equal(combined.includes(ghSecret), false, 'gh secret must not appear in error or logs')
    assert.equal(
      combined.includes(claudeSecret),
      false,
      'claude secret must not appear in error or logs',
    )
  })

  test('buildLiveEnv sets CLAUDE_CODE_OAUTH_TOKEN and forbids GH_* and BFI_LIVE_* prefixes', () => {
    const env = buildLiveEnv({
      prefix: '/tmp/bfi-prefix',
      workDir: '/tmp/bfi-work',
      homeDir: '/tmp/bfi-work/home',
      shimsDir: '/tmp/bfi-work/shims',
      liveToolDirs: ['/opt/node/bin', '/opt/gh/bin', '/opt/claude/bin'],
      claudeToken: LIVE_CLAUDE_TOKEN,
      buildBlankEnv,
    })

    assert.equal(env.CLAUDE_CODE_OAUTH_TOKEN, LIVE_CLAUDE_TOKEN)
    for (const key of Object.keys(env)) {
      assert.equal(key.startsWith('GH_'), false, `unexpected GH_ env var: ${key}`)
      assert.equal(key.startsWith('BFI_LIVE_'), false, `unexpected BFI_LIVE_ env var: ${key}`)
      assert.equal(key.startsWith('BOSS_'), false, `unexpected BOSS_ env var: ${key}`)
      assert.equal(key.startsWith('BOSSD_'), false, `unexpected BOSSD_ env var: ${key}`)
      assert.equal(key.startsWith('LINEAR_'), false, `unexpected LINEAR_ env var: ${key}`)
      assert.equal(key.startsWith('ANTHROPIC_'), false, `unexpected ANTHROPIC_ env var: ${key}`)
      assert.equal(key.startsWith('OPENAI_'), false, `unexpected OPENAI_ env var: ${key}`)
      assert.notEqual(key, 'BOSS_SOCKET')
    }

    assert.throws(
      () =>
        buildLiveEnv({
          prefix: '/tmp/bfi-prefix',
          workDir: '/tmp/bfi-work',
          homeDir: '/tmp/bfi-work/home',
          claudeToken: LIVE_CLAUDE_TOKEN,
          buildBlankEnv: (o) => ({ ...buildBlankEnv(o), GH_TOKEN: 'leaked' }),
          fail: (step, detail) => {
            throw new FreshInstallStepError(step, detail)
          },
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'blank-home',
    )
  })

  test('gh token reaches runner only via stdin to gh auth login --with-token, never in args or env', async () => {
    const h = makeLiveHarness()
    tempDirs.push(h.root)

    await runScenario(h.options)

    const loginCalls = h.liveCommands.filter(
      (c) =>
        path.basename(c.cmd) === 'gh' &&
        c.args[0] === 'auth' &&
        c.args[1] === 'login' &&
        c.args.includes('--with-token'),
    )
    assert.equal(loginCalls.length, 1, 'expected exactly one gh auth login --with-token call')
    assert.ok(
      loginCalls[0].args.includes('--insecure-storage'),
      'expected gh auth login to pass --insecure-storage so credentials stay in blank HOME',
    )
    assert.equal(loginCalls[0].opts.input, `${LIVE_GH_TOKEN}\n`)

    for (const call of h.liveCommands) {
      for (const arg of call.args) {
        assert.equal(
          String(arg).includes(LIVE_GH_TOKEN),
          false,
          `gh token leaked into args of ${call.cmd} ${call.args.join(' ')}`,
        )
      }
      for (const [k, v] of Object.entries(call.opts.env ?? {})) {
        assert.equal(
          String(v).includes(LIVE_GH_TOKEN),
          false,
          `gh token leaked into env.${k} of ${call.cmd}`,
        )
        assert.equal(k.startsWith('GH_'), false, `GH_* var ${k} leaked into env`)
        assert.equal(k.startsWith('BFI_LIVE_'), false, `BFI_LIVE_* var ${k} leaked into env`)
      }
    }
  })

  test('redact() replaces every token value in captured output and live failure logs', async () => {
    const text = `auth failed for ${LIVE_GH_TOKEN} and ${LIVE_CLAUDE_TOKEN} (again ${LIVE_GH_TOKEN})`
    const redacted = redact(text, [LIVE_GH_TOKEN, LIVE_CLAUDE_TOKEN, '', null, undefined])
    assert.equal(redacted.includes(LIVE_GH_TOKEN), false)
    assert.equal(redacted.includes(LIVE_CLAUDE_TOKEN), false)
    assert.equal(redacted, 'auth failed for [REDACTED] and [REDACTED] (again [REDACTED])')

    const redactor = createRedactor(['tok', 'tok_longer'])
    assert.equal(redactor('using tok_longer and tok'), 'using [REDACTED] and [REDACTED]')

    const h = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'gh' && args[0] === 'auth' && args[1] === 'status') {
          return {
            status: 1,
            stdout: `token=${LIVE_GH_TOKEN}`,
            stderr: `claude=${LIVE_CLAUDE_TOKEN}`,
            timedOut: false,
          }
        }
        return undefined
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'gh-login')
    const surfaced = `${caught.message}\n${caught.detail}\n${caught.output}\n${h.logLines.join('\n')}`
    assert.equal(surfaced.includes(LIVE_GH_TOKEN), false)
    assert.equal(surfaced.includes(LIVE_CLAUDE_TOKEN), false)
    assert.ok(surfaced.includes('[REDACTED]'))
  })

  test('step live-credentials: missing vars and malformed BFI_LIVE_SAMPLE_REPO fail naming var only', async () => {
    const hMissing = makeLiveHarness({
      parentEnv: { BFI_LIVE_GH_TOKEN: LIVE_GH_TOKEN },
    })
    tempDirs.push(hMissing.root)
    let missingErr
    try {
      await runScenario(hMissing.options)
    } catch (err) {
      missingErr = err
    }
    assert.ok(missingErr instanceof FreshInstallStepError)
    assert.equal(missingErr.step, 'live-credentials')
    assert.ok(missingErr.detail.includes('BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN'))
    assert.ok(missingErr.detail.includes('BFI_LIVE_SAMPLE_REPO'))
    assert.equal(missingErr.detail.includes(LIVE_GH_TOKEN), false)

    const badRepo = 'https://github.com/acme/bad-format'
    const hMalformed = makeLiveHarness({
      parentEnv: {
        BFI_LIVE_GH_TOKEN: LIVE_GH_TOKEN,
        BFI_LIVE_CLAUDE_CODE_OAUTH_TOKEN: LIVE_CLAUDE_TOKEN,
        BFI_LIVE_SAMPLE_REPO: badRepo,
      },
    })
    tempDirs.push(hMalformed.root)
    let malformedErr
    try {
      await runScenario(hMalformed.options)
    } catch (err) {
      malformedErr = err
    }
    assert.ok(malformedErr instanceof FreshInstallStepError)
    assert.equal(malformedErr.step, 'live-credentials')
    assert.ok(malformedErr.detail.includes('BFI_LIVE_SAMPLE_REPO'))
    assert.equal(malformedErr.detail.includes(badRepo), false)
    assert.equal(malformedErr.detail.includes(LIVE_GH_TOKEN), false)
    assert.equal(malformedErr.detail.includes(LIVE_CLAUDE_TOKEN), false)
  })

  test('step gh-login: fails when gh auth login or gh auth status exits non-zero', async () => {
    for (const subcmd of ['login', 'status']) {
      const h = makeLiveHarness({
        onCmd: (cmd, args) => {
          if (path.basename(cmd) === 'gh' && args[0] === 'auth' && args[1] === subcmd) {
            return { status: 1, stdout: '', stderr: `auth ${subcmd} failed`, timedOut: false }
          }
          return undefined
        },
      })
      tempDirs.push(h.root)

      let caught
      try {
        await runScenario(h.options)
      } catch (err) {
        caught = err
      }
      assert.ok(caught instanceof FreshInstallStepError)
      assert.equal(caught.step, 'gh-login')
      assert.match(caught.detail, new RegExp(`gh auth ${subcmd}`))
    }
  })

  test('step agent-cli: fails when claude --version exits non-zero', async () => {
    const h = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'claude' && args[0] === '--version') {
          return { status: 127, stdout: '', stderr: 'claude not found', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'agent-cli')
    assert.match(caught.detail, /claude --version/)
  })

  test('step sample-reset: fails on gh pr list error and closes only bfi-live-* PRs', async () => {
    const hFail = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'gh' && args[0] === 'pr' && args[1] === 'list') {
          return { status: 1, stdout: '', stderr: 'HTTP 403', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(hFail.root)

    let caught
    try {
      await runScenario(hFail.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'sample-reset')

    const closedArgs = []
    const res = runSampleReset({
      sampleRepo: LIVE_SAMPLE_REPO,
      execJson: () => ({
        data: [
          { number: 10, headRefName: 'bfi-live-old-1' },
          { number: 11, headRefName: 'feature/keep-me' },
          { number: 12, headRefName: 'my-bfi-live-not-prefix' },
          { number: 13, headRefName: 'bfi-live-old-2' },
        ],
        stdout: '[]',
      }),
      execChecked: (_step, _cmd, args) => {
        closedArgs.push(args)
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      },
      requireExitZero: () => {},
      fail: (step, detail) => {
        throw new FreshInstallStepError(step, detail)
      },
    })
    assert.deepEqual(res.closed, [10, 13])
    assert.equal(closedArgs.length, 2)
    assert.equal(closedArgs[0][2], '10')
    assert.equal(closedArgs[1][2], '13')
  })

  test('step sample-repo: fails on git clone failure and on forbidden config file in cloned repo', async () => {
    const hCloneFail = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'git' && args[0] === 'clone') {
          return { status: 128, stdout: '', stderr: 'repository not found', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(hCloneFail.root)
    let cloneErr
    try {
      await runScenario(hCloneFail.options)
    } catch (err) {
      cloneErr = err
    }
    assert.ok(cloneErr instanceof FreshInstallStepError)
    assert.equal(cloneErr.step, 'sample-repo')

    const hForbidden = makeLiveHarness({
      cloneExtraFiles: { '.boss-project.json': '{}\n' },
    })
    tempDirs.push(hForbidden.root)
    let forbiddenErr
    try {
      await runScenario(hForbidden.options)
    } catch (err) {
      forbiddenErr = err
    }
    assert.ok(forbiddenErr instanceof FreshInstallStepError)
    assert.equal(forbiddenErr.step, 'sample-repo')
    assert.match(forbiddenErr.detail, /\.boss-project\.json/)
  })

  test('step open-pr: fails when gh pr create exits non-zero', async () => {
    const h = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'gh' && args[0] === 'pr' && args[1] === 'create') {
          return { status: 1, stdout: '', stderr: 'pull request create failed', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'open-pr')
    assert.match(caught.detail, /gh pr create/)
  })

  test('step verify: start timeout, done timeout with waiting description, and terminal needs human', async () => {
    const fail = (step, detail, output) => {
      throw new FreshInstallStepError(step, detail, output)
    }

    let t1 = 1_000_000
    await assert.rejects(
      () =>
        runVerifyStep({
          sampleRepo: LIVE_SAMPLE_REPO,
          headSha: LIVE_HEAD_SHA,
          prOpenedAtMs: t1,
          execJson: () => ({ data: [], stdout: '[]' }),
          now: () => t1,
          sleepMs: async (ms) => {
            t1 += ms
          },
          verifyStartMs: VERIFY_START_MS,
          verifyDoneMs: VERIFY_DONE_MS,
          livePollMs: LIVE_POLL_MS,
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'verify' &&
        /no verify tick/i.test(err.detail),
    )

    let t2 = 2_000_000
    await assert.rejects(
      () =>
        runVerifyStep({
          sampleRepo: LIVE_SAMPLE_REPO,
          headSha: LIVE_HEAD_SHA,
          prOpenedAtMs: t2,
          execJson: () => ({
            data: [
              {
                context: VERIFY_CONTEXT,
                state: 'pending',
                description: 'waiting: ci-not-settled',
                updated_at: '2026-01-01T00:01:00Z',
              },
            ],
            stdout: '[]',
          }),
          now: () => t2,
          sleepMs: async (ms) => {
            t2 += ms
          },
          verifyStartMs: VERIFY_START_MS,
          verifyDoneMs: VERIFY_DONE_MS,
          livePollMs: LIVE_POLL_MS,
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'verify' &&
        err.detail.includes('waiting: ci-not-settled'),
    )

    let t3 = 3_000_000
    let polls = 0
    const res = await runVerifyStep({
      sampleRepo: LIVE_SAMPLE_REPO,
      headSha: LIVE_HEAD_SHA,
      prOpenedAtMs: t3,
      execJson: () => {
        polls += 1
        if (polls === 1) {
          return {
            data: [
              {
                context: VERIFY_CONTEXT,
                state: 'pending',
                description: 'verifying… run-1',
                updated_at: new Date(t3).toISOString(),
              },
            ],
            stdout: '[]',
          }
        }
        return {
          data: [
            {
              context: VERIFY_CONTEXT,
              state: 'success',
              description: 'needs human: human PR',
              updated_at: new Date(t3).toISOString(),
            },
          ],
          stdout: '[]',
        }
      },
      now: () => t3,
      sleepMs: async (ms) => {
        t3 += ms
      },
      verifyStartMs: VERIFY_START_MS,
      verifyDoneMs: VERIFY_DONE_MS,
      livePollMs: LIVE_POLL_MS,
      fail,
    })
    assert.equal(res.description, 'needs human: human PR')
  })

  test('step review: accepts receipt and send-backs; rejects extension-failed, bad prefix, and other verdicts', () => {
    const fail = (step, detail, output) => {
      throw new FreshInstallStepError(step, detail, output)
    }

    assert.deepEqual(
      evaluateReviewStep({
        statuses: [
          {
            context: RECEIPT_CONTEXT,
            state: 'success',
            description: `${RECEIPT_DESCRIPTION_PREFIX}ok`,
            updated_at: '2026-01-01T00:01:00Z',
          },
        ],
        verifyDescription: 'needs human: human PR',
        fail,
      }),
      { outcome: 'receipt' },
    )

    assert.deepEqual(
      evaluateReviewStep({
        statuses: [],
        verifyDescription: 'defect: missing nil check',
        fail,
      }),
      { outcome: 'send-back' },
    )

    assert.deepEqual(
      evaluateReviewStep({
        statuses: [],
        verifyDescription: 'blocked: reviewer raised P1',
        fail,
      }),
      { outcome: 'send-back' },
    )

    assert.throws(
      () =>
        evaluateReviewStep({
          statuses: [],
          verifyDescription: 'needs human: review extension-failed',
          fail,
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'review',
    )

    assert.throws(
      () =>
        evaluateReviewStep({
          statuses: [
            {
              context: RECEIPT_CONTEXT,
              state: 'success',
              description: 'built by something else',
              updated_at: '2026-01-01T00:01:00Z',
            },
          ],
          verifyDescription: 'needs human: policy',
          fail,
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'review',
    )

    assert.throws(
      () =>
        evaluateReviewStep({
          statuses: [],
          verifyDescription: 'needs human: policy',
          fail,
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'review',
    )
  })

  test('step proof: rejects wrong head or no note; accepts comment-fallback and https page', async () => {
    const fail = (step, detail, output) => {
      throw new FreshInstallStepError(step, detail, output)
    }

    let t1 = 1_000_000
    await assert.rejects(
      () =>
        runProofStep({
          sampleRepo: LIVE_SAMPLE_REPO,
          prNumber: 42,
          headSha: LIVE_HEAD_SHA,
          verifiedAtMs: t1,
          execJson: () => ({
            data: [makeProofComment({ head: OTHER_HEAD_SHA, page: null })],
            stdout: '[]',
          }),
          now: () => t1,
          sleepMs: async (ms) => {
            t1 += ms
          },
          proofMs: PROOF_MS,
          livePollMs: LIVE_POLL_MS,
          fail,
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'proof',
    )

    let t2 = 2_000_000
    const fallback = await runProofStep({
      sampleRepo: LIVE_SAMPLE_REPO,
      prNumber: 42,
      headSha: LIVE_HEAD_SHA,
      verifiedAtMs: t2,
      execJson: () => ({
        data: [
          makeProofComment({
            head: LIVE_HEAD_SHA,
            page: null,
            bodyText: '## Verification Proof\nAll checks passed.',
          }),
        ],
        stdout: '[]',
      }),
      now: () => t2,
      sleepMs: async (ms) => {
        t2 += ms
      },
      proofMs: PROOF_MS,
      livePollMs: LIVE_POLL_MS,
      fail,
    })
    assert.equal(fallback.outcome, 'comment-fallback')
    assert.equal(fallback.page, null)

    let t3 = 3_000_000
    const pageUrl = 'https://proof.bossanova.dev/p/abc123'
    const hosted = await runProofStep({
      sampleRepo: LIVE_SAMPLE_REPO,
      prNumber: 42,
      headSha: LIVE_HEAD_SHA,
      verifiedAtMs: t3,
      execJson: () => ({
        data: [makeProofComment({ head: LIVE_HEAD_SHA, page: pageUrl, bodyText: '' })],
        stdout: '[]',
      }),
      now: () => t3,
      sleepMs: async (ms) => {
        t3 += ms
      },
      proofMs: PROOF_MS,
      livePollMs: LIVE_POLL_MS,
      fail,
    })
    assert.equal(hosted.outcome, 'page')
    assert.equal(hosted.page, pageUrl)

    let t4 = 4_000_000
    await assert.rejects(
      () =>
        runProofStep({
          sampleRepo: LIVE_SAMPLE_REPO,
          prNumber: 42,
          headSha: LIVE_HEAD_SHA,
          verifiedAtMs: t4,
          execJson: () => ({ data: [{ body: 'just a regular comment' }], stdout: '[]' }),
          now: () => t4,
          sleepMs: async (ms) => {
            t4 += ms
          },
          proofMs: PROOF_MS,
          livePollMs: LIVE_POLL_MS,
          fail,
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'proof',
    )
  })

  test('step pr-cleanup: gh pr close failure on a passing run fails pr-cleanup', async () => {
    const h = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'gh' && args[0] === 'pr' && args[1] === 'close') {
          return { status: 1, stdout: '', stderr: 'failed to close PR', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'pr-cleanup')
  })

  test('failed live run closes PR, runs gh auth logout before keeping dir, and scrubs credentials', async () => {
    const h = makeLiveHarness({
      comments: [],
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'proof')

    const closeIdx = h.events.indexOf('gh-pr-close:42')
    const logoutIdx = h.events.indexOf('gh-auth-logout')
    const teardownIdx = h.events.indexOf('teardown:failed=true:kept=true')
    assert.ok(closeIdx >= 0, 'expected PR to be closed on failure')
    assert.ok(logoutIdx > closeIdx, 'expected gh auth logout after pr-cleanup')
    assert.ok(teardownIdx > logoutIdx, 'expected gh auth logout before keeping workDir')

    assert.equal(fs.existsSync(h.workDir), true, 'failed run keeps workDir for inspection')
    assert.equal(fs.existsSync(path.join(h.homeDir, '.config', 'gh')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.git-credentials')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.claude', '.credentials.json')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.claude.json')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.config', 'claude')), false)
  })

  test('successful full live run executes all steps in order, logs outcomes, cleans up PR and issue, and scrubs credentials', async () => {
    const h = makeLiveHarness({ keep: true })
    tempDirs.push(h.root)

    const result = await runScenario(h.options)
    assert.deepEqual(
      result.steps.map((s) => s.name),
      [
        'live-credentials',
        'blank-home',
        'install',
        'gh-login',
        'agent-cli',
        'sample-reset',
        'sample-repo',
        'daemon',
        'register',
        'repo-defaults',
        'stage-crons',
        'tracker',
        'defaults-shown',
        'open-pr',
        'queue-labels',
        'issue-open',
        'verify',
        'review',
        'proof',
        'plan',
        'build-pr',
        'no-input',
        'pr-cleanup',
        'issue-cleanup',
      ],
    )

    const allLogs = h.logLines.join('\n')
    assert.match(allLogs, /verify=needs human: human PR/)
    assert.match(allLogs, /review=receipt/)
    assert.match(allLogs, /proof=comment-fallback/)
    assert.match(allLogs, /plan=planned \(agent-question\)/)
    assert.match(allLogs, /build=draft #43/)
    assert.ok(allLogs.includes(`https://github.com/${LIVE_SAMPLE_REPO}/pull/43`))

    const prCloseIdx = h.events.indexOf('gh-pr-close:42')
    const buildPrCloseIdx = h.events.indexOf('gh-pr-close:43')
    const issueCloseIdx = h.events.indexOf('gh-issue-close:7')
    const logoutIdx = h.events.indexOf('gh-auth-logout')
    assert.ok(prCloseIdx >= 0, 'expected human PR #42 to be closed')
    assert.ok(buildPrCloseIdx > prCloseIdx, 'expected build PR #43 to be closed after human PR')
    assert.ok(issueCloseIdx > buildPrCloseIdx, 'expected issue #7 to be closed after build PR')
    assert.ok(logoutIdx > issueCloseIdx, 'expected gh auth logout after issue-cleanup')
    assert.equal(fs.existsSync(path.join(h.homeDir, '.config', 'gh')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.git-credentials')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.claude', '.credentials.json')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.claude.json')), false)
    assert.equal(fs.existsSync(path.join(h.homeDir, '.config', 'claude')), false)
  })

  test('step sample-reset: closes stale bfi-live- issues and PRs naming them, leaving unrelated ones alone', () => {
    const closedIssues = []
    const closedPrs = []
    const res = runSampleReset({
      sampleRepo: LIVE_SAMPLE_REPO,
      execJson: (_step, _cmd, args) => {
        if (args[0] === 'issue' && args[1] === 'list') {
          return {
            data: [
              { number: 20, title: 'bfi-live-old-run: add a shout function', state: 'OPEN' },
              { number: 21, title: 'bfi-live-closed-run: add a shout function', state: 'CLOSED' },
              { number: 22, title: 'Human issue to keep', state: 'OPEN' },
            ],
            stdout: '[]',
          }
        }
        assert.ok(
          args.includes('number,headRefName,body'),
          `expected gh pr list to request body field, got: ${args.join(' ')}`,
        )
        return {
          data: [
            { number: 30, headRefName: 'bfi-live-old-run', body: 'Automated check' },
            {
              number: 31,
              headRefName: 'boss/gh-20-shout',
              body: `Tracker issue: https://github.com/${LIVE_SAMPLE_REPO}/issues/20\n\nBody`,
            },
            {
              number: 32,
              headRefName: 'boss/gh-21-shout',
              body: `Tracker issue: https://github.com/${LIVE_SAMPLE_REPO}/issues/21\n\nBody`,
            },
            {
              number: 33,
              headRefName: 'feature/keep-me',
              body: `Tracker issue: https://github.com/${LIVE_SAMPLE_REPO}/issues/22\n\nBody`,
            },
            { number: 34, headRefName: 'feature/other', body: 'Unrelated PR' },
          ],
          stdout: '[]',
        }
      },
      execChecked: (_step, _cmd, args) => {
        if (args[0] === 'issue' && args[1] === 'close') closedIssues.push(args)
        if (args[0] === 'pr' && args[1] === 'close') closedPrs.push(args)
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      },
      requireExitZero: () => {},
      fail: (step, detail) => {
        throw new FreshInstallStepError(step, detail)
      },
    })
    assert.deepEqual(res.closedIssues, [20])
    assert.deepEqual(res.closed, [30, 31, 32])
    assert.equal(closedIssues.length, 1)
    assert.equal(closedIssues[0][2], '20')
    assert.ok(closedIssues[0].includes('not planned'))
    assert.deepEqual(
      closedPrs.map((a) => a[2]),
      ['30', '31', '32'],
    )
  })

  test('step queue-labels: missing required queue label fails step queue-labels naming it', async () => {
    const h = makeLiveHarness({
      labels: [
        { name: GITHUB_DEFAULT_STATES.unplanned },
        { name: GITHUB_DEFAULT_LABELS.agentPlan },
        { name: GITHUB_DEFAULT_STATES.planned },
      ],
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'queue-labels')
    assert.ok(caught.detail.includes(GITHUB_DEFAULT_LABELS.agentBuild))
    assert.ok(h.events.includes('gh-pr-close:42'), 'expected human PR cleanup on queue-labels fail')
    assert.equal(
      h.events.includes('gh-issue-close:7'),
      false,
      'no issue opened yet so issue-cleanup should not close an issue',
    )
  })

  test('step issue-open: non-zero gh issue create fails step issue-open', async () => {
    const h = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'gh' && args[0] === 'issue' && args[1] === 'create') {
          return { status: 1, stdout: '', stderr: 'label not found', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'issue-open')
    assert.match(caught.detail, /gh issue create/)
  })

  test('step plan: needs-human fails step plan and closes issue in cleanup without masking error', async () => {
    const h = makeLiveHarness({
      issueView: {
        state: 'OPEN',
        labels: [
          { name: GITHUB_DEFAULT_STATES.unplanned },
          { name: GITHUB_DEFAULT_LABELS.needsHuman },
        ],
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'plan')
    assert.ok(caught.detail.includes(GITHUB_DEFAULT_LABELS.needsHuman))
    const issueCloseIdx = h.events.indexOf('gh-issue-close:7')
    const logoutIdx = h.events.indexOf('gh-auth-logout')
    assert.ok(issueCloseIdx >= 0, 'expected issue #7 to be closed on plan failure')
    assert.ok(logoutIdx > issueCloseIdx, 'expected gh auth logout after issue-cleanup')
  })

  test('step build-pr: bootstrap-only PR times out failing build-pr and cleanup closes matched PR and issue without masking error', async () => {
    const h = makeLiveHarness({
      prFiles: [{ path: 'README.md' }],
      onCmd: (cmd, args) => {
        if (
          path.basename(cmd) === 'gh' &&
          args[0] === 'issue' &&
          args[1] === 'close' &&
          args[2] === '7'
        ) {
          return { status: 1, stdout: '', stderr: 'transient close failure', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'build-pr')
    assert.match(caught.detail, /has only the bootstrap commit/)

    const prCloseIdx = h.events.indexOf('gh-pr-close:42')
    const buildPrCloseIdx = h.events.indexOf('gh-pr-close:43')
    const logoutIdx = h.events.indexOf('gh-auth-logout')
    assert.ok(prCloseIdx >= 0, 'expected human PR #42 to be closed')
    assert.ok(buildPrCloseIdx > prCloseIdx, 'expected matched bootstrap PR #43 to be closed')
    assert.ok(logoutIdx > buildPrCloseIdx, 'expected gh auth logout after issue-cleanup')
  })

  test('step issue-cleanup: failure on a passing run fails step issue-cleanup and keeps workDir', async () => {
    const h = makeLiveHarness({
      onCmd: (cmd, args) => {
        if (path.basename(cmd) === 'gh' && args[0] === 'issue' && args[1] === 'close') {
          return { status: 1, stdout: '', stderr: 'failed to close issue', timedOut: false }
        }
        return undefined
      },
    })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'issue-cleanup')
    assert.ok(
      h.events.includes('gh-pr-close:43'),
      'expected build PR close attempted before failing',
    )
    assert.equal(fs.existsSync(h.workDir), true, 'failed issue-cleanup must keep workDir')
  })

  test('failed proof step closes opened issue in cleanup without masking proof error', async () => {
    const h = makeLiveHarness({ comments: [] })
    tempDirs.push(h.root)

    let caught
    try {
      await runScenario(h.options)
    } catch (err) {
      caught = err
    }
    assert.ok(caught instanceof FreshInstallStepError)
    assert.equal(caught.step, 'proof')
    const prCloseIdx = h.events.indexOf('gh-pr-close:42')
    const issueCloseIdx = h.events.indexOf('gh-issue-close:7')
    const logoutIdx = h.events.indexOf('gh-auth-logout')
    assert.ok(prCloseIdx >= 0, 'expected PR #42 closed')
    assert.ok(issueCloseIdx > prCloseIdx, 'expected issue #7 closed after PR #42')
    assert.ok(logoutIdx > issueCloseIdx, 'expected logout after issue-cleanup')
  })
})
