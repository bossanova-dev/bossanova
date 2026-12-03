import assert from 'node:assert/strict'
import { describe, test } from 'node:test'

import {
  compareFactoryView,
  normaliseCronList,
  normaliseFactoryView,
  normaliseRepoRow,
} from './fresh-install-defaults.mjs'

function makeFreshInstallFixtures() {
  const planJobProto = {
    id: 'cron-plan',
    repo_id: 'repo-1',
    name: 'factory-plan',
    prompt: '/boss-plan',
    schedule: '*/15 * * * *',
    is_enabled: true,
    agent_name: 'claude',
    gate_command: 'boss-gate plan',
    managed_by: 'boss-defaults',
  }
  const buildJobProto = {
    id: 'cron-build',
    repo_id: 'repo-1',
    name: 'factory-build',
    prompt: '/boss-build',
    schedule: '*/10 * * * *',
    is_enabled: true,
    agent_name: 'claude',
    gate_command: 'boss-gate build',
    managed_by: 'boss-defaults',
  }
  const verifyJobProto = {
    id: 'cron-verify',
    repo_id: 'repo-1',
    name: 'factory-verify',
    prompt: '/boss-verify',
    schedule: '*/5 * * * *',
    is_enabled: true,
    agent_name: 'claude',
    gate_command: 'boss-gate verify',
    managed_by: 'boss-defaults',
  }

  const cli = {
    stages: [
      {
        stage: 'plan',
        job_name: 'factory-plan',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: [structuredClone(planJobProto)],
      },
      {
        stage: 'build',
        job_name: 'factory-build',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: [structuredClone(buildJobProto)],
      },
      {
        stage: 'verify',
        job_name: 'factory-verify',
        state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
        cron_jobs: [structuredClone(verifyJobProto)],
      },
      {
        stage: 'retro',
        job_name: 'factory-retro',
        state: 'REPO_FACTORY_STAGE_STATE_MISSING',
        cron_jobs: [],
      },
    ],
    settings: {
      id: 'repo-1',
      display_name: 'fresh-install-sample',
      merge_strategy: 'MERGE_STRATEGY_MERGE',
      can_auto_merge: false,
      can_auto_merge_dependabot: true,
      can_auto_repair: true,
      should_archive_sessions_after_merge: true,
      should_keep_branches_current: false,
      can_auto_delete_branches: true,
      can_auto_rotate: true,
      is_trusted: true,
      setup_script: null,
      serve_script: null,
      has_linear_key: false,
      has_sentry_key: false,
    },
    tracker: {
      tracker: 'github',
      reason: 'github-origin',
      github_repository: 'bossanova-dev/fresh-install-sample',
      error_message: '',
    },
  }

  const mcp = structuredClone(cli)

  const crons = [
    {
      id: 'cron-plan',
      repo_id: 'repo-1',
      name: 'factory-plan',
      prompt: '/boss-plan',
      schedule: '*/15 * * * *',
      enabled: true,
      agent_name: 'claude',
      gate_command: 'boss-gate plan',
      managed_by: 'boss-defaults',
    },
    {
      id: 'cron-build',
      repo_id: 'repo-1',
      name: 'factory-build',
      prompt: '/boss-build',
      schedule: '*/10 * * * *',
      enabled: true,
      agent_name: 'claude',
      gate_command: 'boss-gate build',
      managed_by: 'boss-defaults',
    },
    {
      id: 'cron-verify',
      repo_id: 'repo-1',
      name: 'factory-verify',
      prompt: '/boss-verify',
      schedule: '*/5 * * * *',
      enabled: true,
      agent_name: 'claude',
      gate_command: 'boss-gate verify',
      managed_by: 'boss-defaults',
    },
  ]

  const repo = {
    id: 'repo-1',
    displayName: 'fresh-install-sample',
    localPath: '/tmp/sample',
    originUrl: 'https://github.com/bossanova-dev/fresh-install-sample.git',
    defaultBaseBranch: 'main',
    canAutoMerge: false,
    canAutoMergeDependabot: true,
    canAutoRepair: true,
    shouldArchiveSessionsAfterMerge: true,
    canAutoDeleteBranches: true,
    shouldKeepBranchesCurrent: false,
    mergeStrategy: 'merge',
    worktreeBaseDir: '/tmp/worktrees',
    setupScript: null,
    serveScript: null,
    sentryOrg: '',
    hasLinearApiKey: false,
    hasSentryAuthToken: false,
    isTrusted: true,
  }

  const tracker = {
    name: 'github',
    repository: 'bossanova-dev/fresh-install-sample',
  }

  return { cli, mcp, crons, repo, tracker }
}

describe('normaliseFactoryView', () => {
  test('produces identical output for protojson camelCase and encoding/json snake_case fixtures', () => {
    const protojsonCamel = {
      stages: [
        {
          stage: 'plan',
          state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
          cronJobs: [
            {
              id: 'cron-1',
              name: 'factory-plan',
              isEnabled: true,
              schedule: '*/15 * * * *',
              prompt: '/boss-plan',
              agentName: 'claude',
              gateCommand: 'boss-gate plan',
              managedBy: 'boss-defaults',
            },
          ],
        },
        {
          stage: 'build',
          state: 'REPO_FACTORY_STAGE_STATE_DISABLED',
          cronJobs: [
            {
              id: 'cron-2',
              name: 'factory-build',
              isEnabled: false,
              schedule: '*/10 * * * *',
              prompt: '/boss-build',
              agentName: '',
              gateCommand: '',
              managedBy: '',
            },
          ],
        },
        {
          stage: 'retro',
          state: 'REPO_FACTORY_STAGE_STATE_MISSING',
          cronJobs: [],
        },
      ],
      settings: {
        id: 'repo-1',
        displayName: 'sample',
        mergeStrategy: 'MERGE_STRATEGY_REBASE',
        canAutoMerge: false,
        canAutoMergeDependabot: true,
        canAutoRepair: true,
        shouldArchiveSessionsAfterMerge: true,
        shouldKeepBranchesCurrent: false,
        canAutoDeleteBranches: true,
        canAutoRotate: false,
        isTrusted: false,
        setupScript: 'npm ci',
        serveScript: '',
        hasLinearKey: false,
        hasSentryKey: true,
      },
      tracker: {
        tracker: 'github',
        reason: 'github-origin',
        githubRepository: 'bossanova-dev/sample',
        errorMessage: '',
      },
    }

    const encodingJsonSnake = {
      stages: [
        {
          stage: 'plan',
          state: 1,
          cron_jobs: [
            {
              id: 'cron-1',
              name: 'factory-plan',
              is_enabled: true,
              schedule: '*/15 * * * *',
              prompt: '/boss-plan',
              agent_name: 'claude',
              gate_command: 'boss-gate plan',
              managed_by: 'boss-defaults',
            },
          ],
        },
        {
          stage: 'build',
          state: 2,
          cron_jobs: [
            {
              id: 'cron-2',
              name: 'factory-build',
              schedule: '*/10 * * * *',
              prompt: '/boss-build',
            },
          ],
        },
        {
          stage: 'retro',
          state: 3,
        },
      ],
      settings: {
        id: 'repo-1',
        display_name: 'sample',
        merge_strategy: 2,
        can_auto_merge_dependabot: true,
        can_auto_repair: true,
        should_archive_sessions_after_merge: true,
        can_auto_delete_branches: true,
        setup_script: 'npm ci',
        has_sentry_key: true,
      },
      tracker: {
        tracker: 'github',
        reason: 'github-origin',
        github_repository: 'bossanova-dev/sample',
      },
    }

    const fromCamel = normaliseFactoryView(protojsonCamel)
    const fromSnake = normaliseFactoryView(encodingJsonSnake)
    assert.deepEqual(fromSnake, fromCamel)
    assert.deepEqual(
      fromCamel.stages.map((s) => [s.stage, s.state]),
      [
        ['plan', 'on'],
        ['build', 'off'],
        ['retro', 'missing'],
      ],
    )
    assert.equal(fromCamel.settings.mergeStrategy, 'rebase')
    assert.equal(fromCamel.settings.canAutoMerge, false)
    assert.equal(fromCamel.settings.serveScript, '')
    assert.equal('canAutoRotate' in fromCamel.settings, false)
  })

  test('maps MergeStrategy enum values including UNSPECIFIED/0/omitted to unset', () => {
    const viewWith = (mergeStrategy) =>
      normaliseFactoryView({
        stages: [],
        settings: mergeStrategy === undefined ? {} : { mergeStrategy },
        tracker: {},
      })

    assert.equal(viewWith(undefined).settings.mergeStrategy, 'unset')
    assert.equal(viewWith(0).settings.mergeStrategy, 'unset')
    assert.equal(viewWith('MERGE_STRATEGY_UNSPECIFIED').settings.mergeStrategy, 'unset')
    assert.equal(viewWith(1).settings.mergeStrategy, 'merge')
    assert.equal(viewWith('MERGE_STRATEGY_MERGE').settings.mergeStrategy, 'merge')
    assert.equal(viewWith(2).settings.mergeStrategy, 'rebase')
    assert.equal(viewWith('MERGE_STRATEGY_REBASE').settings.mergeStrategy, 'rebase')
    assert.equal(viewWith(3).settings.mergeStrategy, 'squash')
    assert.equal(viewWith('MERGE_STRATEGY_SQUASH').settings.mergeStrategy, 'squash')
  })

  test('throws on unknown stage state or merge strategy enum values naming key and value', () => {
    assert.throws(
      () =>
        normaliseFactoryView({
          stages: [{ stage: 'plan', state: 'REPO_FACTORY_STAGE_STATE_UNSPECIFIED', cronJobs: [] }],
          settings: {},
          tracker: {},
        }),
      /state.*REPO_FACTORY_STAGE_STATE_UNSPECIFIED/,
    )

    assert.throws(
      () =>
        normaliseFactoryView({
          stages: [{ stage: 'plan', state: 0, cron_jobs: [] }],
          settings: {},
          tracker: {},
        }),
      /state.*0/,
    )

    assert.throws(
      () =>
        normaliseFactoryView({
          stages: [{ stage: 'plan', state: 99, cron_jobs: [] }],
          settings: {},
          tracker: {},
        }),
      /state.*99/,
    )

    assert.throws(
      () =>
        normaliseFactoryView({
          stages: [],
          settings: { mergeStrategy: 'MERGE_STRATEGY_FAST_FORWARD' },
          tracker: {},
        }),
      /mergeStrategy.*MERGE_STRATEGY_FAST_FORWARD/,
    )

    assert.throws(
      () =>
        normaliseFactoryView({
          stages: [],
          settings: { merge_strategy: 7 },
          tracker: {},
        }),
      /merge_strategy.*7/,
    )
  })
})

describe('normaliseCronList and normaliseRepoRow', () => {
  test('normaliseCronList maps boss cron ls --json rows including omitted managed_by', () => {
    const jobs = normaliseCronList([
      {
        id: 'c1',
        name: 'factory-plan',
        prompt: '/boss-plan',
        schedule: '*/15 * * * *',
        enabled: true,
        agent_name: 'claude',
        gate_command: 'boss-gate plan',
        managed_by: 'boss-defaults',
      },
      {
        id: 'c2',
        name: 'custom-job',
        prompt: 'check stuff',
        schedule: '@hourly',
        enabled: false,
        agent_name: '',
        gate_command: '',
      },
    ])

    assert.deepEqual(jobs, [
      {
        id: 'c1',
        name: 'factory-plan',
        enabled: true,
        schedule: '*/15 * * * *',
        prompt: '/boss-plan',
        agentName: 'claude',
        gateCommand: 'boss-gate plan',
        managedBy: 'boss-defaults',
      },
      {
        id: 'c2',
        name: 'custom-job',
        enabled: false,
        schedule: '@hourly',
        prompt: 'check stuff',
        agentName: '',
        gateCommand: '',
        managedBy: '',
      },
    ])
  })

  test('normaliseRepoRow mirrors ParseMergeStrategy, coerces null scripts, and renames secret flags', () => {
    const base = {
      id: 'repo-1',
      displayName: 'sample',
      canAutoMerge: false,
      canAutoMergeDependabot: true,
      canAutoRepair: true,
      shouldArchiveSessionsAfterMerge: true,
      shouldKeepBranchesCurrent: false,
      canAutoDeleteBranches: true,
      mergeStrategy: '',
      setupScript: null,
      serveScript: null,
      hasLinearApiKey: true,
      hasSentryAuthToken: true,
      isTrusted: false,
    }

    const fromEmpty = normaliseRepoRow(base)
    assert.deepEqual(fromEmpty, {
      id: 'repo-1',
      displayName: 'sample',
      mergeStrategy: 'merge',
      canAutoMerge: false,
      canAutoMergeDependabot: true,
      canAutoRepair: true,
      shouldArchiveSessionsAfterMerge: true,
      shouldKeepBranchesCurrent: false,
      canAutoDeleteBranches: true,
      isTrusted: false,
      setupScript: '',
      serveScript: '',
      hasLinearKey: true,
      hasSentryKey: true,
    })

    const fromUnknown = normaliseRepoRow({
      ...base,
      mergeStrategy: 'fast-forward',
      setupScript: 'make setup',
      serveScript: 'make serve',
      hasLinearApiKey: false,
      hasSentryAuthToken: false,
      isTrusted: undefined,
    })
    assert.equal(fromUnknown.mergeStrategy, 'merge')
    assert.equal(fromUnknown.setupScript, 'make setup')
    assert.equal(fromUnknown.serveScript, 'make serve')
    assert.equal(fromUnknown.hasLinearKey, false)
    assert.equal(fromUnknown.hasSentryKey, false)
    assert.equal(fromUnknown.isTrusted, false)

    assert.equal(normaliseRepoRow({ ...base, mergeStrategy: 'rebase' }).mergeStrategy, 'rebase')
    assert.equal(normaliseRepoRow({ ...base, mergeStrategy: 'squash' }).mergeStrategy, 'squash')
  })
})

describe('compareFactoryView', () => {
  test('returns [] for a consistent fresh-install fixture', () => {
    const fixtures = makeFreshInstallFixtures()
    assert.deepEqual(compareFactoryView(fixtures), [])
  })

  test('returns [] when cli uses camelCase protojson and mcp uses encoding/json snake_case', () => {
    const fixtures = makeFreshInstallFixtures()
    const cliCamel = {
      stages: [
        {
          stage: 'plan',
          state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
          cronJobs: [
            {
              id: 'cron-plan',
              name: 'factory-plan',
              isEnabled: true,
              schedule: '*/15 * * * *',
              prompt: '/boss-plan',
              agentName: 'claude',
              gateCommand: 'boss-gate plan',
              managedBy: 'boss-defaults',
            },
          ],
        },
        {
          stage: 'build',
          state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
          cronJobs: [
            {
              id: 'cron-build',
              name: 'factory-build',
              isEnabled: true,
              schedule: '*/10 * * * *',
              prompt: '/boss-build',
              agentName: 'claude',
              gateCommand: 'boss-gate build',
              managedBy: 'boss-defaults',
            },
          ],
        },
        {
          stage: 'verify',
          state: 'REPO_FACTORY_STAGE_STATE_ENABLED',
          cronJobs: [
            {
              id: 'cron-verify',
              name: 'factory-verify',
              isEnabled: true,
              schedule: '*/5 * * * *',
              prompt: '/boss-verify',
              agentName: 'claude',
              gateCommand: 'boss-gate verify',
              managedBy: 'boss-defaults',
            },
          ],
        },
        {
          stage: 'retro',
          state: 'REPO_FACTORY_STAGE_STATE_MISSING',
          cronJobs: [],
        },
      ],
      settings: {
        id: 'repo-1',
        displayName: 'fresh-install-sample',
        mergeStrategy: 'MERGE_STRATEGY_MERGE',
        canAutoMerge: false,
        canAutoMergeDependabot: true,
        canAutoRepair: true,
        shouldArchiveSessionsAfterMerge: true,
        shouldKeepBranchesCurrent: false,
        canAutoDeleteBranches: true,
        isTrusted: true,
        setupScript: '',
        serveScript: '',
        hasLinearKey: false,
        hasSentryKey: false,
      },
      tracker: {
        tracker: 'github',
        reason: 'github-origin',
        githubRepository: 'bossanova-dev/fresh-install-sample',
        errorMessage: '',
      },
    }
    const mcpNumeric = {
      stages: [
        {
          stage: 'plan',
          state: 1,
          cron_jobs: [fixtures.cli.stages[0].cron_jobs[0]],
        },
        {
          stage: 'build',
          state: 1,
          cron_jobs: [fixtures.cli.stages[1].cron_jobs[0]],
        },
        {
          stage: 'verify',
          state: 1,
          cron_jobs: [fixtures.cli.stages[2].cron_jobs[0]],
        },
        {
          stage: 'retro',
          state: 3,
        },
      ],
      settings: {
        id: 'repo-1',
        display_name: 'fresh-install-sample',
        merge_strategy: 1,
        can_auto_merge_dependabot: true,
        can_auto_repair: true,
        should_archive_sessions_after_merge: true,
        can_auto_delete_branches: true,
        is_trusted: true,
      },
      tracker: {
        tracker: 'github',
        reason: 'github-origin',
        github_repository: 'bossanova-dev/fresh-install-sample',
      },
    }

    assert.deepEqual(
      compareFactoryView({
        cli: cliCamel,
        mcp: mcpNumeric,
        crons: fixtures.crons,
        repo: fixtures.repo,
        tracker: fixtures.tracker,
      }),
      [],
    )
  })

  test('reports stages.verify when view says verify is on but its job is disabled in boss cron ls', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.crons[2].enabled = false
    const mismatches = compareFactoryView(fixtures)
    assert.ok(mismatches.length >= 1)
    assert.ok(
      mismatches.every((m) => m.startsWith('stages.verify: ')),
      `expected stages.verify prefix, got: ${JSON.stringify(mismatches)}`,
    )
    assert.ok(
      mismatches.some((m) => m.includes('on') && m.includes('off')),
      `expected state mismatch naming both sides, got: ${JSON.stringify(mismatches)}`,
    )
  })

  test('reports stages.<stage> when a job gateCommand differs between view and cron list', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.crons[1].gate_command = 'boss-gate build --strict'
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('stages.build: '), mismatches[0])
    assert.ok(mismatches[0].includes('gateCommand'), mismatches[0])
    assert.ok(mismatches[0].includes('boss-gate build'), mismatches[0])
    assert.ok(mismatches[0].includes('boss-gate build --strict'), mismatches[0])
  })

  test('reports stages.unlisted when a cron exists that the view lists under no stage', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.crons.push({
      id: 'cron-extra',
      repo_id: 'repo-1',
      name: 'factory-retro',
      prompt: '/boss-retro',
      schedule: '@weekly',
      enabled: true,
      agent_name: 'claude',
      gate_command: '',
      managed_by: 'boss-defaults',
    })
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('stages.unlisted: '), mismatches[0])
    assert.ok(mismatches[0].includes('cron-extra'), mismatches[0])
  })

  test('reports stages.<stage> when a job id appears under two stages', () => {
    const fixtures = makeFreshInstallFixtures()
    const duplicateJob = structuredClone(fixtures.cli.stages[2].cron_jobs[0])
    fixtures.cli.stages[3].state = 'REPO_FACTORY_STAGE_STATE_ENABLED'
    fixtures.cli.stages[3].cron_jobs = [duplicateJob]
    fixtures.mcp = structuredClone(fixtures.cli)

    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('stages.retro: '), mismatches[0])
    assert.ok(mismatches[0].includes('cron-verify'), mismatches[0])
    assert.ok(mismatches[0].includes('verify'), mismatches[0])
  })

  test('reports defaults.canAutoRepair when view says true and repo row says false', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.repo.canAutoRepair = false
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('defaults.canAutoRepair: '), mismatches[0])
    assert.ok(mismatches[0].includes('true') && mismatches[0].includes('false'), mismatches[0])
  })

  test('reports defaults.mergeStrategy when merge strategy differs', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.repo.mergeStrategy = 'squash'
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('defaults.mergeStrategy: '), mismatches[0])
    assert.ok(mismatches[0].includes('merge') && mismatches[0].includes('squash'), mismatches[0])
  })

  test('reports defaults.mergeStrategy when view emits UNSPECIFIED against repo default merge', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.cli.settings.merge_strategy = 'MERGE_STRATEGY_UNSPECIFIED'
    fixtures.mcp = structuredClone(fixtures.cli)
    fixtures.repo.mergeStrategy = ''
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('defaults.mergeStrategy: '), mismatches[0])
    assert.ok(mismatches[0].includes('unset') && mismatches[0].includes('merge'), mismatches[0])
  })

  test('reports tracker.name carrying view reason when view says linear but skills resolved github', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.cli.tracker = {
      tracker: 'linear',
      reason: 'linear-mcp',
      github_repository: 'bossanova-dev/fresh-install-sample',
      error_message: '',
    }
    fixtures.mcp = structuredClone(fixtures.cli)
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('tracker.name: '), mismatches[0])
    assert.ok(mismatches[0].includes('linear') && mismatches[0].includes('github'), mismatches[0])
    assert.ok(mismatches[0].includes('linear-mcp'), mismatches[0])
  })

  test('reports tracker.repository carrying view reason when githubRepository differs', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.cli.tracker.github_repository = 'other-org/wrong-repo'
    fixtures.mcp = structuredClone(fixtures.cli)
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('tracker.repository: '), mismatches[0])
    assert.ok(mismatches[0].includes('other-org/wrong-repo'), mismatches[0])
    assert.ok(mismatches[0].includes('bossanova-dev/fresh-install-sample'), mismatches[0])
    assert.ok(mismatches[0].includes('github-origin'), mismatches[0])
  })

  test('reports tracker.error when view tracker has a non-empty error', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.cli.tracker = {
      tracker: 'github',
      reason: 'probe-failed',
      github_repository: 'bossanova-dev/fresh-install-sample',
      error_message: 'skill-config.mjs not found',
    }
    fixtures.mcp = structuredClone(fixtures.cli)
    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('tracker.error: '), mismatches[0])
    assert.ok(mismatches[0].includes('skill-config.mjs not found'), mismatches[0])
    assert.ok(mismatches[0].includes('probe-failed'), mismatches[0])
  })

  test('reports mcp. mismatch first when MCP view differs from CLI view in a stage state', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.mcp.stages[2].state = 'REPO_FACTORY_STAGE_STATE_DISABLED'
    fixtures.repo.canAutoRepair = false

    const mismatches = compareFactoryView(fixtures)
    assert.equal(mismatches.length, 1)
    assert.ok(mismatches[0].startsWith('mcp.'), mismatches[0])
    assert.ok(mismatches[0].includes('verify'), mismatches[0])
    assert.ok(mismatches[0].includes('off') && mismatches[0].includes('on'), mismatches[0])
  })

  test('reports mcp. mismatch when MCP differs in settings or tracker', () => {
    const fixtures = makeFreshInstallFixtures()
    fixtures.mcp.settings.can_auto_merge = true
    const settingsDiff = compareFactoryView(fixtures)
    assert.equal(settingsDiff.length, 1)
    assert.ok(settingsDiff[0].startsWith('mcp.settings.canAutoMerge: '), settingsDiff[0])

    const trackerFixtures = makeFreshInstallFixtures()
    trackerFixtures.mcp.tracker.tracker = 'linear'
    const trackerDiff = compareFactoryView(trackerFixtures)
    assert.equal(trackerDiff.length, 1)
    assert.ok(trackerDiff[0].startsWith('mcp.tracker.tracker: '), trackerDiff[0])
  })

  test('reports stages.<stage> when a view job is missing from boss cron ls or stage says off while enabled', () => {
    const missingFixtures = makeFreshInstallFixtures()
    missingFixtures.crons = missingFixtures.crons.filter((c) => c.id !== 'cron-plan')
    const missingMismatches = compareFactoryView(missingFixtures)
    assert.ok(missingMismatches.length >= 1)
    assert.ok(missingMismatches.every((m) => m.startsWith('stages.plan: ')))
    assert.ok(missingMismatches.some((m) => m.includes('cron-plan') && m.includes('missing')))

    const offFixtures = makeFreshInstallFixtures()
    offFixtures.cli.stages[2].state = 'REPO_FACTORY_STAGE_STATE_DISABLED'
    offFixtures.mcp = structuredClone(offFixtures.cli)
    const offMismatches = compareFactoryView(offFixtures)
    assert.equal(offMismatches.length, 1)
    assert.ok(offMismatches[0].startsWith('stages.verify: '), offMismatches[0])
    assert.ok(offMismatches[0].includes('off') && offMismatches[0].includes('on'), offMismatches[0])
  })

  test('accepts tracker passed with tracker/githubRepository keys', () => {
    const fixtures = makeFreshInstallFixtures()
    assert.deepEqual(
      compareFactoryView({
        ...fixtures,
        tracker: {
          tracker: 'github',
          githubRepository: 'bossanova-dev/fresh-install-sample',
        },
      }),
      [],
    )
  })
})
