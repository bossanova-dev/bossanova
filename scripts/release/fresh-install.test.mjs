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
    assert.ok(result.steps.some((s) => s.name === 'register'), 'register step completes')
    assert.deepEqual(enterOnSetup, [3, 3], 'both registrations accept the loaded review exactly once')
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
