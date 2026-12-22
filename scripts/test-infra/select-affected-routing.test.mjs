#!/usr/bin/env node

// Drift gate for workflow path filters versus the local affected-test selector.
//
// CI workflows and scripts/test-infra/select-affected-tests.mjs are separate routing tables.
// Keep every intentional divergence in workflowRouteExemptions with a reason, and
// fail when a workflow adds a path class that neither routes locally nor is exempt.
//
// BOS-1242 removed a second test here, which asserted that test-scripts.yml's on.push.paths list
// was byte-identical to the dorny/paths-filter list duplicated inside its `check` job. That job
// published a step's completion status as a job output, so every consumer condition reading it was
// a tautology and the inner filter was never read. Deleting the dead job deleted the duplicate
// list, so the drift the test guarded no longer has two copies to drift between, and
// scripts/guards/check-vacuous-job-gates.mjs is the ratchet that stops the dead-output shape
// coming back. test-scripts.yml has since moved to an unfiltered pull_request trigger, so it has no
// route table here at all.

import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { selectTargets, selectBazelAffected } from './select-affected-tests.mjs'
import { classifyLines, pushPaths } from '../dev/workflow-yaml-lib.mjs'

const repoRoot = path.dirname(fileURLToPath(new URL('../../Makefile', import.meta.url)))

export const workflowRouteRules = [
  // Writes CI caches on main pushes and tests nothing, so there is no local target.
  { workflow: 'seed-ci-caches.yml', requiredTarget: null },
  { workflow: 'test-docs.yml', requiredTarget: null },
  { workflow: 'test-hermes-plugin.yml', requiredTarget: 'test-hermes-plugin' },
  // Swift needs macOS and Xcode, so `make test` does not route to it; `make macos-test` runs it.
  { workflow: 'test-macos.yml', requiredTarget: null },
  { workflow: 'test-marketing.yml', requiredTarget: 'test-web' },
  { workflow: 'test-plugin-distribution.yml', requiredTarget: null },
  { workflow: 'test-proto.yml', requiredTarget: null },
  // Terraform fmt and validate have no worktree-local make target.
  { workflow: 'test-terraform.yml', requiredTarget: null },
  { workflow: 'test-warehouse.yml', requiredTarget: 'test-warehouse' },
  // Playwright real-stack has no worktree-local make target; it boots bossd + bosso.
  { workflow: 'test-web-real-stack.yml', requiredTarget: null },
  { workflow: 'test-web.yml', requiredTarget: 'test-web' },
]

export const workflowRouteExemptions = [
  {
    workflow: 'test-marketing.yml',
    pattern: 'scripts/dev/ensure-lychee.sh',
    reason:
      'installer fixtures run in test-scripts; marketing CI additionally exercises the installed binary against dist',
  },
  {
    workflow: 'test-marketing.yml',
    pattern: 'scripts/dev/retry.sh',
    reason:
      'network retry fixtures run in test-scripts; marketing CI exercises retries through the lychee installer',
  },
  {
    workflow: 'test-web.yml',
    pattern: 'skills-toolbox/verify/verify-proof-player.mjs',
    reason:
      'the proof player runs inside the web review frame, so test-web e2e drives it; its unit tests stay in test-scripts',
  },
  {
    workflow: 'test-docs.yml',
    pattern: 'services/docs/**',
    reason: 'docs workflow has no root make target; services/docs owns its suite-local make test',
  },
  {
    workflow: 'test-plugin-distribution.yml',
    pattern: 'plugins/**',
    reason: 'plugin distribution guard has no local make target; plugin code routes by module',
  },
  {
    workflow: 'test-proto.yml',
    pattern: 'lib/bossalib/gen/**',
    reason:
      'generated Go files route through the Go test import graph to consumer packages, not one proto target',
  },
  {
    workflow: 'test-proto.yml',
    pattern: 'lib/bossalib/go.mod',
    reason: 'module graph file routes through graph-wide/module checks instead of one proto target',
  },
  {
    workflow: 'test-proto.yml',
    pattern: 'services/docs/openapi/**',
    reason: 'OpenAPI specs feed the bossalib apiversion ledger row, not a single proto target',
  },
  {
    workflow: 'test-proto.yml',
    pattern: 'services/web/src/gen/**',
    reason: 'web generated-code consumers route to test-web, not a single proto target',
  },
  {
    workflow: 'test-proto.yml',
    pattern: 'services/web/package.json',
    reason: 'web codegen package inputs route to test-web, not a single proto target',
  },
  {
    workflow: 'test-proto.yml',
    pattern: 'lib/bossalib/go.sum',
    reason: 'module graph file routes through graph-wide/module checks instead of one proto target',
  },
]

test('workflow route rules cover every path-filtered workflow', () => {
  assert.deepEqual(pathFilteredWorkflows(), workflowRouteRules.map((rule) => rule.workflow).sort())
})

test('workflow path filters either route to the local target or carry a reasoned exemption', () => {
  assert.deepEqual(validateWorkflowRoutes(), [])
})

test('every path-filtered workflow self-edit runs the routing gate', () => {
  for (const { workflow } of workflowRouteRules) {
    const selected = selectTargets([`.github/workflows/${workflow}`]).map(({ target }) => target)
    assert.ok(selected.includes('test-scripts'), `${workflow} must select test-scripts`)
  }
})

test('push path extraction ignores pull_request paths that appear first', () => {
  const workflow = [
    'name: synthetic',
    '',
    'on:',
    '  pull_request:',
    '    paths:',
    '      - pull-request-only/**',
    '  push:',
    '    branches-ignore:',
    "      - 'main'",
    '    paths:',
    '      - push-only/**',
    '',
  ].join('\n')

  assert.deepEqual(extractPushPaths(workflow), ['push-only/**'])
})

test('in-job shell path filters retain local routing coverage without a push trigger', () => {
  const workflow = [
    'on:',
    '  pull_request:',
    'jobs:',
    '  check:',
    '    steps:',
    '      - run: |',
    '          case "$file" in',
    '            services/web/*|unrouted/new-input/*) run=true ;;',
    '          esac',
  ].join('\n')
  const patterns = extractWorkflowPaths(workflow)
  assert.deepEqual(patterns, ['services/web/**', 'unrouted/new-input/**'])
  assert.deepEqual(
    validateWorkflowRoutes({
      workflows: new Map([['synthetic.yml', patterns]]),
      rules: [{ workflow: 'synthetic.yml', requiredTarget: 'test-web' }],
      exemptions: [],
    }),
    ['synthetic.yml unrouted/new-input/** -> test-smoke, expected test-web or an exemption'],
  )
})

test('workflow route validation fails when a new pattern has no route or exemption', () => {
  const failures = validateWorkflowRoutes({
    workflows: new Map([['synthetic.yml', ['scripts/**', 'unrouted/new-input/**']]]),
    rules: [{ workflow: 'synthetic.yml', requiredTarget: 'test-scripts' }],
    exemptions: [],
  })

  assert.deepEqual(failures, [
    'synthetic.yml unrouted/new-input/** -> test-smoke, expected test-scripts or an exemption',
  ])
})

test('workflow route validation fails when an exemption points at a removed pattern', () => {
  const failures = validateWorkflowRoutes({
    workflows: new Map([['synthetic.yml', ['scripts/**']]]),
    rules: [{ workflow: 'synthetic.yml', requiredTarget: 'test-scripts' }],
    exemptions: [
      {
        workflow: 'synthetic.yml',
        pattern: 'gone/**',
        reason: 'proves removed-pattern exemptions fail',
      },
    ],
  })

  assert.deepEqual(failures, ['synthetic.yml gone/** exemption is stale because pattern is absent'])
})

test('workflow route validation fails when an exemption now routes correctly', () => {
  const failures = validateWorkflowRoutes({
    workflows: new Map([['synthetic.yml', ['scripts/**']]]),
    rules: [{ workflow: 'synthetic.yml', requiredTarget: 'test-scripts' }],
    exemptions: [
      {
        workflow: 'synthetic.yml',
        pattern: 'scripts/**',
        reason: 'proves routing exemptions fail once the selector covers them',
      },
    ],
  })

  assert.deepEqual(failures, [
    'synthetic.yml scripts/** exemption is stale because it now routes to test-scripts',
  ])
})

test('workflow route validation fails when a null-target exemption now routes to test-scripts', () => {
  const failures = validateWorkflowRoutes({
    workflows: new Map([['synthetic.yml', ['scripts/**']]]),
    rules: [{ workflow: 'synthetic.yml', requiredTarget: null }],
    exemptions: [
      {
        workflow: 'synthetic.yml',
        pattern: 'scripts/**',
        reason: 'proves null-target routing exemptions fail once covered by the scripts gate',
      },
    ],
  })

  assert.deepEqual(failures, [
    'synthetic.yml scripts/** exemption is stale because it now routes to test-scripts',
  ])
})

export function validateWorkflowRoutes({
  workflows = realWorkflowPaths(),
  rules = workflowRouteRules,
  exemptions = workflowRouteExemptions,
} = {}) {
  const failures = []
  const exemptionByKey = new Map()

  for (const exemption of exemptions) {
    assert.equal(typeof exemption.reason, 'string', 'workflow route exemptions need a reason')
    assert.notEqual(
      exemption.reason.trim(),
      '',
      'workflow route exemptions need a non-empty reason',
    )
    exemptionByKey.set(exemptionKey(exemption.workflow, exemption.pattern), exemption)
  }

  for (const rule of rules) {
    const patterns = workflows.get(rule.workflow)
    assert.ok(patterns, `${rule.workflow} must be present in the workflow path set`)
    for (const pattern of patterns) {
      const key = exemptionKey(rule.workflow, pattern)
      if (exemptionByKey.has(key)) continue
      const requiredTarget = requiredTargetForPattern(rule, pattern)
      if (requiredTarget === null) {
        continue
      }
      const selected = targetsForPattern(pattern)
      if (!selected.includes(requiredTarget)) {
        failures.push(
          `${rule.workflow} ${pattern} -> ${selected.join(',')}, expected ${requiredTarget} or an exemption`,
        )
      }
    }
  }

  for (const exemption of exemptions) {
    const patterns = workflows.get(exemption.workflow)
    if (!patterns?.includes(exemption.pattern)) {
      failures.push(
        `${exemption.workflow} ${exemption.pattern} exemption is stale because pattern is absent`,
      )
      continue
    }
    const rule = rules.find((candidate) => candidate.workflow === exemption.workflow)
    if (!rule) continue
    const selected = targetsForPattern(exemption.pattern)
    const requiredTarget = requiredTargetForPattern(rule, exemption.pattern)
    const staleTarget =
      requiredTarget !== null
        ? requiredTarget
        : selected.includes('test-scripts')
          ? 'test-scripts'
          : null
    if (staleTarget !== null && selected.includes(staleTarget)) {
      failures.push(
        `${exemption.workflow} ${exemption.pattern} exemption is stale because it now routes to ${staleTarget}`,
      )
    }
  }

  return failures.sort()
}

function requiredTargetForPattern(rule, pattern) {
  if (pattern === `.github/workflows/${rule.workflow}`) return 'test-scripts'
  return rule.requiredTarget
}

function realWorkflowPaths() {
  return new Map(
    workflowRouteRules.map(({ workflow }) => [
      workflow,
      extractWorkflowPaths(readWorkflow(workflow)),
    ]),
  )
}

function pathFilteredWorkflows() {
  const workflowsDir = path.join(repoRoot, '.github', 'workflows')
  return fs
    .readdirSync(workflowsDir)
    .filter((name) => name.endsWith('.yml') || name.endsWith('.yaml'))
    .filter((name) => extractWorkflowPaths(readWorkflow(name), { required: false }).length > 0)
    .sort()
}

function readWorkflow(name) {
  return fs.readFileSync(path.join(repoRoot, '.github', 'workflows', name), 'utf8')
}

export function extractPushPaths(text, { required = true } = {}) {
  const { hasPush, paths } = pushPaths(text)
  if (!required && paths === null) return []
  assert.ok(hasPush, 'workflow push block not found')
  assert.notEqual(paths, null, 'workflow push.paths block not found')
  return paths
}

// The web workflows scope paths inside shell steps so dispatch and PR events share
// the same selection. Shell case '*' matches slashes, unlike a path glob's '*'.
function extractWorkflowPaths(text, { required = true } = {}) {
  const paths = extractPushPaths(text, { required: false })
  for (const line of classifyLines(text)) {
    if (line.kind !== 'scalar') continue
    const match = /^\s*([^()]+)\)\s*run=true\s*;;\s*$/.exec(line.raw)
    if (match) {
      paths.push(...match[1].split('|').map((pattern) => pattern.trim().replace(/\/\*$/, '/**')))
    }
  }
  if (required) assert.ok(paths.length > 0, 'workflow path filter not found')
  return paths
}

function targetsForPattern(pattern) {
  return selectTargets([probePathForPattern(pattern)]).map(({ target }) => target)
}

function probePathForPattern(pattern) {
  if (pattern === '**/go.mod') return 'services/bosso/go.mod'
  if (pattern === '**/*.go') return 'services/bosso/internal/server/__probe__.go'
  if (pattern === '.claude/skills/**') return '.claude/skills/__probe__/SKILL.md'
  if (pattern === '.codex/skills/**') return '.codex/skills/__probe__/SKILL.md'
  if (pattern === 'plugins/**') return 'plugins/bossd-plugin-claude/main.go'
  if (pattern === 'lib/bossalib/contract/plugin/skillpayload/skills/**') {
    return 'lib/bossalib/contract/plugin/skillpayload/skills/boss-build/SKILL.md'
  }
  if (pattern.endsWith('/**')) return `${pattern.slice(0, -3)}/__probe__`
  if (pattern.includes('*'))
    return pattern.replaceAll('**', '__probe__').replaceAll('*', '__probe__')
  return pattern
}

function exemptionKey(workflow, pattern) {
  return `${workflow}\0${pattern}`
}

test('nested part guides select scripts without selecting their owning module', () => {
  for (const root of [
    'services/boss',
    'services/web',
    'plugins',
    'lib/bossalib',
    'scripts',
    'skills-toolbox',
  ]) {
    for (const basename of ['AGENTS.md', 'CLAUDE.md']) {
      const file = root + '/' + basename
      assert.deepEqual(
        selectTargets([file]).map(({ target }) => target),
        ['test-scripts'],
        file,
      )
      assert.deepEqual(selectBazelAffected([file]).patterns, [], file)
    }
  }
})
