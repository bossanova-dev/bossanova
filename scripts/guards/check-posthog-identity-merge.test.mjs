#!/usr/bin/env node

import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  DOCS_ROOT_PATH,
  FORBIDDEN_INIT_OPTIONS,
  MARKETING_ANALYTICS_PATH,
  forbiddenInitOptions,
  identityMergeViolations,
  loadRepoSources,
  posthogWorkflowAssignments,
} from './check-posthog-identity-merge.mjs'

const cleanInit = `posthog.init(token, {
  api_host: host,
  autocapture: false,
  capture_pageview: false,
})
`

const cleanWorkflow = `jobs:
  marketing:
    env:
      PUBLIC_POSTHOG_PROJECT_TOKEN: phc_same
      PUBLIC_POSTHOG_HOST: https://k.example.test
  docs:
    env:
      PUBLIC_POSTHOG_PROJECT_TOKEN: phc_same
      PUBLIC_POSTHOG_HOST: https://k.example.test
`

const cleanInputs = () => ({
  marketingAnalytics: cleanInit,
  docsRoot: cleanInit,
  workflows: { '.github/workflows/release.yml': cleanWorkflow },
})

test('clean synthetic inputs produce no violations', () => {
  assert.deepEqual(identityMergeViolations(cleanInputs()), [])
})

for (const option of FORBIDDEN_INIT_OPTIONS) {
  for (const [label, key] of [
    [MARKETING_ANALYTICS_PATH, 'marketingAnalytics'],
    [DOCS_ROOT_PATH, 'docsRoot'],
  ]) {
    test(`${label} setting ${option} is exactly one violation`, () => {
      const inputs = cleanInputs()
      inputs[key] = cleanInit.replace(
        'autocapture: false,',
        `autocapture: false,\n  ${option}: 'x',`,
      )
      const violations = identityMergeViolations(inputs)
      assert.equal(violations.length, 1, violations.join('\n'))
      assert.match(violations[0], new RegExp(`^${label}: PostHog init sets ${option},`))
    })
  }
}

test('a quoted option key is detected', () => {
  assert.deepEqual(forbiddenInitOptions(`{ "persistence": "memory" }`), ['persistence'])
})

test('option names only match as whole keys', () => {
  assert.deepEqual(forbiddenInitOptions(`{ disable_persistence: true }`), ['disable_persistence'])
  assert.deepEqual(forbiddenInitOptions(`{ persistence_name: 'x' }`), ['persistence_name'])
  assert.deepEqual(forbiddenInitOptions(`const persistence = load()\nfoo(persistence)`), [])
  assert.deepEqual(forbiddenInitOptions(`{ my_persistence: 1, persistenceMode: 2 }`), [])
})

// The second assignment in each file is the docs build's.
for (const [name, label, drifted] of [
  ['PUBLIC_POSTHOG_PROJECT_TOKEN', 'project token', 'phc_other'],
  ['PUBLIC_POSTHOG_HOST', 'host', 'https://other.example.test'],
]) {
  test(`a workflow splitting the ${label} is exactly one violation`, () => {
    const inputs = cleanInputs()
    inputs.workflows['.github/workflows/release.yml'] =
      cleanWorkflow + `  later:\n    env:\n      ${name}: "${drifted}"\n`
    const violations = identityMergeViolations(inputs)
    assert.equal(violations.length, 1, violations.join('\n'))
    assert.match(
      violations[0],
      new RegExp(`^\\.github/workflows/release\\.yml: ${name} .*${label}`),
    )
  })
}

test('different tokens across separate workflow files are allowed', () => {
  const inputs = cleanInputs()
  inputs.workflows['.github/workflows/staging.yml'] = cleanWorkflow.replaceAll(
    'phc_same',
    'phc_staging',
  )
  assert.deepEqual(identityMergeViolations(inputs), [])
})

test('quoted and commented workflow values normalize to one value', () => {
  const assignments = posthogWorkflowAssignments(
    `      PUBLIC_POSTHOG_HOST: 'https://k.example.test'\n      PUBLIC_POSTHOG_HOST: https://k.example.test # shared\n`,
  )
  assert.deepEqual([...assignments.get('PUBLIC_POSTHOG_HOST')], ['https://k.example.test'])
})

test('the real marketing, docs and workflow sources share one anonymous id', () => {
  const sources = loadRepoSources()
  // Non-vacuity: the release workflows the rule exists for are read, and the
  // parser actually sees the token and host in each of them. A parser that
  // silently matched nothing would otherwise pass this test forever.
  for (const workflow of [
    '.github/workflows/perform-production-release.yml',
    '.github/workflows/perform-staging-release.yml',
  ]) {
    assert.ok(workflow in sources.workflows, `${workflow} was not loaded`)
    const assignments = posthogWorkflowAssignments(sources.workflows[workflow])
    for (const name of ['PUBLIC_POSTHOG_PROJECT_TOKEN', 'PUBLIC_POSTHOG_HOST']) {
      assert.ok(assignments.has(name), `${workflow} assigns no ${name}`)
    }
  }
  assert.match(sources.marketingAnalytics, /posthog\.init\(/)
  assert.match(sources.docsRoot, /posthog\.init\(/)
  assert.deepEqual(identityMergeViolations(sources), [])
})
