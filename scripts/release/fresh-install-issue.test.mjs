import assert from 'node:assert/strict'
import { describe, test } from 'node:test'

import {
  GITHUB_DEFAULT_LABELS,
  GITHUB_DEFAULT_STATES,
} from '../../skills-toolbox/tracker/github-config.mjs'
import { FreshInstallStepError } from './fresh-install.mjs'
import {
  BUILD_DONE_MS,
  ISSUE_POLL_MS,
  LABELS_MS,
  LABELS_POLL_MS,
  LIVE_ISSUE_PREFIX,
  PLAN_DONE_MS,
  REQUIRED_QUEUE_LABELS,
  SAMPLE_ISSUE_BODY,
  isBfiLivePr,
  resetSampleIssues,
  runBuildPrStep,
  runIssueCleanup,
  runIssueOpenStep,
  runPlanStep,
  runQueueLabelsStep,
} from './fresh-install-issue.mjs'

const SAMPLE_REPO = 'acme/fresh-install-sample'

function fail(step, detail, output = '') {
  throw new FreshInstallStepError(step, detail, output)
}

function requireExitZero(step, label, res) {
  if (res.timedOut) fail(step, `${label} timed out`, res.stderr)
  if (res.error) fail(step, `${label} failed: ${res.error.message}`, res.stderr)
  if (res.status !== 0) {
    fail(step, `${label} exited with status ${res.status}`, `${res.stdout}\n${res.stderr}`.trim())
  }
}

describe('fresh-install-issue', () => {
  test('exports expected budgets, prefix, body, and toolbox-derived queue labels', () => {
    assert.equal(LABELS_MS, 3 * 60 * 1000)
    assert.equal(LABELS_POLL_MS, 15 * 1000)
    assert.equal(PLAN_DONE_MS, 75 * 60 * 1000)
    assert.equal(BUILD_DONE_MS, 150 * 60 * 1000)
    assert.equal(ISSUE_POLL_MS, 60 * 1000)
    assert.equal(LIVE_ISSUE_PREFIX, 'bfi-live-')
    assert.match(SAMPLE_ISSUE_BODY, /shout\(text\)/)
    assert.match(SAMPLE_ISSUE_BODY, /upper/i)
    assert.deepEqual(
      [...REQUIRED_QUEUE_LABELS],
      [
        GITHUB_DEFAULT_STATES.unplanned,
        GITHUB_DEFAULT_LABELS.agentPlan,
        GITHUB_DEFAULT_STATES.planned,
        GITHUB_DEFAULT_LABELS.agentBuild,
      ],
    )
  })

  test('step queue-labels: passes when all four exist (case-insensitive) or appear on second poll; fails at LABELS_MS naming missing labels', async () => {
    const calls = []
    let t1 = 1_000_000
    const res1 = await runQueueLabelsStep({
      sampleRepo: SAMPLE_REPO,
      execJson: (step, cmd, args) => {
        calls.push({ step, cmd, args })
        return {
          data: [
            { name: GITHUB_DEFAULT_STATES.unplanned.toUpperCase() },
            { name: GITHUB_DEFAULT_LABELS.agentPlan },
            { name: GITHUB_DEFAULT_STATES.planned },
            { name: GITHUB_DEFAULT_LABELS.agentBuild.toUpperCase() },
          ],
          stdout: '[]',
        }
      },
      now: () => t1,
      sleepMs: async (ms) => {
        t1 += ms
      },
      fail,
    })
    assert.equal(calls.length, 1)
    assert.equal(calls[0].cmd, 'gh')
    assert.deepEqual(calls[0].args, [
      'label',
      'list',
      '--repo',
      SAMPLE_REPO,
      '--limit',
      '1000',
      '--json',
      'name',
    ])
    assert.equal(res1.labels.length, 4)

    let t2 = 2_000_000
    let polls = 0
    const sleepCalls = []
    const res2 = await runQueueLabelsStep({
      sampleRepo: SAMPLE_REPO,
      execJson: () => {
        polls += 1
        if (polls === 1) {
          return {
            data: [
              { name: GITHUB_DEFAULT_STATES.unplanned },
              { name: GITHUB_DEFAULT_LABELS.agentPlan },
              { name: GITHUB_DEFAULT_STATES.planned },
            ],
            stdout: '[]',
          }
        }
        return {
          data: REQUIRED_QUEUE_LABELS.map((name) => ({ name })),
          stdout: '[]',
        }
      },
      now: () => t2,
      sleepMs: async (ms) => {
        sleepCalls.push(ms)
        t2 += ms
      },
      fail,
    })
    assert.equal(polls, 2)
    assert.deepEqual(sleepCalls, [LABELS_POLL_MS])
    assert.equal(res2.labels.length, 4)

    let t3 = 3_000_000
    await assert.rejects(
      () =>
        runQueueLabelsStep({
          sampleRepo: SAMPLE_REPO,
          execJson: () => ({
            data: [
              { name: GITHUB_DEFAULT_STATES.unplanned },
              { name: GITHUB_DEFAULT_STATES.planned },
            ],
            stdout: '[]',
          }),
          now: () => t3,
          sleepMs: async (ms) => {
            t3 += ms
          },
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'queue-labels' &&
        err.detail.includes(GITHUB_DEFAULT_LABELS.agentPlan) &&
        err.detail.includes(GITHUB_DEFAULT_LABELS.agentBuild) &&
        /registration/i.test(err.detail),
    )

    await assert.rejects(
      () =>
        runQueueLabelsStep({
          sampleRepo: SAMPLE_REPO,
          execJson: () => ({ data: { unexpected: true }, stdout: '{}' }),
          now: () => 1_000_000,
          sleepMs: async () => {},
          fail,
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'queue-labels',
    )
  })

  test('step issue-open: invokes gh issue create with exact queue labels and bfi-live- title; fails on non-zero exit or unparseable output', () => {
    const seen = []
    const logs = []
    const res = runIssueOpenStep({
      sampleRepo: SAMPLE_REPO,
      runId: 'run-42',
      execChecked: (step, cmd, args) => {
        seen.push({ step, cmd, args })
        return {
          status: 0,
          stdout: `https://github.com/${SAMPLE_REPO}/issues/17\n`,
          stderr: '',
          timedOut: false,
        }
      },
      requireExitZero,
      now: () => 5_555_000,
      fail,
      log: (line) => logs.push(line),
    })

    assert.equal(seen.length, 1)
    assert.equal(seen[0].cmd, 'gh')
    assert.deepEqual(seen[0].args, [
      'issue',
      'create',
      '--repo',
      SAMPLE_REPO,
      '--title',
      `${LIVE_ISSUE_PREFIX}run-42: add a shout function`,
      '--body',
      SAMPLE_ISSUE_BODY,
      '--label',
      GITHUB_DEFAULT_STATES.unplanned,
      '--label',
      GITHUB_DEFAULT_LABELS.agentPlan,
    ])
    assert.equal(res.issueNumber, 17)
    assert.equal(res.issueUrl, `https://github.com/${SAMPLE_REPO}/issues/17`)
    assert.equal(res.labelledAtMs, 5_555_000)
    assert.ok(logs.some((line) => line.includes(res.issueUrl)))

    assert.throws(
      () =>
        runIssueOpenStep({
          sampleRepo: SAMPLE_REPO,
          runId: 'run-43',
          execChecked: () => ({
            status: 1,
            stdout: '',
            stderr: 'label not found',
            timedOut: false,
          }),
          requireExitZero,
          now: () => 1000,
          fail,
        }),
      (err) => err instanceof FreshInstallStepError && err.step === 'issue-open',
    )

    assert.throws(
      () =>
        runIssueOpenStep({
          sampleRepo: SAMPLE_REPO,
          runId: 'run-44',
          execChecked: () => ({
            status: 0,
            stdout: 'created ok without url\n',
            stderr: '',
            timedOut: false,
          }),
          requireExitZero,
          now: () => 1000,
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'issue-open' &&
        /parse issue URL/i.test(err.detail),
    )
  })

  test('step plan: passes with planned + agent-build (logging agent-question); fails on needs-human, closed, or timeout; checks once before deadline', async () => {
    const issueUrl = `https://github.com/${SAMPLE_REPO}/issues/17`

    let t1 = 1_000_000
    const logs1 = []
    const res1 = await runPlanStep({
      sampleRepo: SAMPLE_REPO,
      issueNumber: 17,
      issueUrl,
      labelledAtMs: t1,
      execJson: () => ({
        data: {
          state: 'OPEN',
          labels: [
            { name: GITHUB_DEFAULT_STATES.planned },
            { name: GITHUB_DEFAULT_LABELS.agentBuild },
            { name: GITHUB_DEFAULT_LABELS.agentQuestion },
          ],
        },
        stdout: '{}',
      }),
      now: () => t1,
      sleepMs: async (ms) => {
        t1 += ms
      },
      fail,
      log: (line) => logs1.push(line),
    })
    assert.equal(res1.plannedAtMs, 1_000_000)
    assert.equal(res1.hasAgentQuestion, true)
    assert.ok(logs1.some((line) => line.includes(GITHUB_DEFAULT_LABELS.agentQuestion)))

    let sleeps2 = 0
    await assert.rejects(
      () =>
        runPlanStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          labelledAtMs: 2_000_000,
          execJson: () => ({
            data: {
              state: 'OPEN',
              labels: [
                { name: GITHUB_DEFAULT_STATES.unplanned },
                { name: GITHUB_DEFAULT_LABELS.needsHuman },
              ],
            },
            stdout: '{}',
          }),
          now: () => 2_000_000,
          sleepMs: async () => {
            sleeps2 += 1
          },
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'plan' &&
        err.detail.includes(issueUrl) &&
        /unattended/i.test(err.detail),
    )
    assert.equal(sleeps2, 0)

    await assert.rejects(
      () =>
        runPlanStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          labelledAtMs: 3_000_000,
          execJson: () => ({
            data: { state: 'CLOSED', labels: [] },
            stdout: '{}',
          }),
          now: () => 3_000_000,
          sleepMs: async () => {},
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'plan' &&
        err.detail.includes(issueUrl) &&
        /closed/i.test(err.detail),
    )

    let t4 = 4_000_000
    await assert.rejects(
      () =>
        runPlanStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          labelledAtMs: t4,
          execJson: () => ({
            data: {
              state: 'OPEN',
              labels: [
                { name: GITHUB_DEFAULT_STATES.unplanned },
                { name: GITHUB_DEFAULT_LABELS.agentPlan },
              ],
            },
            stdout: '{}',
          }),
          now: () => t4,
          sleepMs: async (ms) => {
            t4 += ms
          },
          fail,
          diagnose: () => 'bossd tail line',
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'plan' &&
        err.detail.includes(
          `still ${GITHUB_DEFAULT_STATES.unplanned} (no plan tick picked it up)`,
        ) &&
        err.output === 'bossd tail line',
    )

    const labelledAt5 = 5_000_000
    const pastDeadline = labelledAt5 + PLAN_DONE_MS + 10 * 60 * 1000
    const res5 = await runPlanStep({
      sampleRepo: SAMPLE_REPO,
      issueNumber: 17,
      issueUrl,
      labelledAtMs: labelledAt5,
      execJson: () => ({
        data: {
          state: 'open',
          labels: [GITHUB_DEFAULT_STATES.planned, GITHUB_DEFAULT_LABELS.agentBuild],
        },
        stdout: '{}',
      }),
      now: () => pastDeadline,
      sleepMs: async () => {
        throw new Error('should not sleep when first read already succeeded')
      },
      fail,
    })
    assert.equal(res5.plannedAtMs, pastDeadline)
    assert.equal(res5.hasAgentQuestion, false)
  })

  test('step plan: passes when factory-build has already moved the issue to in-progress or in-review with agent-build; still rejects missing agent-build or needs-human', async () => {
    const issueUrl = `https://github.com/${SAMPLE_REPO}/issues/17`

    const logsInProgress = []
    const resInProgress = await runPlanStep({
      sampleRepo: SAMPLE_REPO,
      issueNumber: 17,
      issueUrl,
      labelledAtMs: 1_000_000,
      execJson: () => ({
        data: {
          state: 'OPEN',
          labels: [
            { name: GITHUB_DEFAULT_STATES.inProgress },
            { name: GITHUB_DEFAULT_LABELS.agentBuild },
          ],
        },
        stdout: '{}',
      }),
      now: () => 2_000_000,
      sleepMs: async () => {
        throw new Error('should not sleep when issue is already in-progress')
      },
      fail,
      log: (line) => logsInProgress.push(line),
    })
    assert.equal(resInProgress.plannedAtMs, 2_000_000)
    assert.equal(resInProgress.hasAgentQuestion, false)
    assert.ok(logsInProgress.some((line) => line.includes(GITHUB_DEFAULT_STATES.inProgress)))

    const logsInReview = []
    const resInReview = await runPlanStep({
      sampleRepo: SAMPLE_REPO,
      issueNumber: 17,
      issueUrl,
      labelledAtMs: 1_000_000,
      execJson: () => ({
        data: {
          state: 'OPEN',
          labels: [
            { name: GITHUB_DEFAULT_STATES.inReview },
            { name: GITHUB_DEFAULT_LABELS.agentBuild },
            { name: GITHUB_DEFAULT_LABELS.agentQuestion },
          ],
        },
        stdout: '{}',
      }),
      now: () => 1_000_000 + PLAN_DONE_MS + 60_000,
      sleepMs: async () => {
        throw new Error('should not sleep when issue is already in-review')
      },
      fail,
      log: (line) => logsInReview.push(line),
    })
    assert.equal(resInReview.plannedAtMs, 1_000_000 + PLAN_DONE_MS + 60_000)
    assert.equal(resInReview.hasAgentQuestion, true)
    assert.ok(
      logsInReview.some(
        (line) =>
          line.includes(GITHUB_DEFAULT_STATES.inReview) &&
          line.includes(GITHUB_DEFAULT_LABELS.agentQuestion),
      ),
    )

    let tNoBuildLabel = 3_000_000
    await assert.rejects(
      () =>
        runPlanStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          labelledAtMs: tNoBuildLabel,
          execJson: () => ({
            data: {
              state: 'OPEN',
              labels: [{ name: GITHUB_DEFAULT_STATES.inProgress }],
            },
            stdout: '{}',
          }),
          now: () => tNoBuildLabel,
          sleepMs: async (ms) => {
            tNoBuildLabel += ms
          },
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'plan' &&
        err.detail.includes(`current state ${GITHUB_DEFAULT_STATES.inProgress}`),
    )

    await assert.rejects(
      () =>
        runPlanStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          labelledAtMs: 4_000_000,
          execJson: () => ({
            data: {
              state: 'OPEN',
              labels: [
                { name: GITHUB_DEFAULT_STATES.inProgress },
                { name: GITHUB_DEFAULT_LABELS.agentBuild },
                { name: GITHUB_DEFAULT_LABELS.needsHuman },
              ],
            },
            stdout: '{}',
          }),
          now: () => 4_000_000,
          sleepMs: async () => {
            throw new Error('should fail immediately on needs-human')
          },
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'plan' &&
        err.detail.includes(GITHUB_DEFAULT_LABELS.needsHuman),
    )
  })

  test('step build-pr: matches draft changing source file; ignores other issues; rejects bootstrap-only, planned, and in-progress timeouts', async () => {
    const issueUrl = `https://github.com/${SAMPLE_REPO}/issues/17`
    const otherIssueUrl = `https://github.com/${SAMPLE_REPO}/issues/999`
    const ticketLine = (url) => `Tracker issue: ${url}\n\nSummary`

    const matchedSeen = []
    let t1 = 1_000_000
    const res1 = await runBuildPrStep({
      sampleRepo: SAMPLE_REPO,
      issueNumber: 17,
      issueUrl,
      plannedAtMs: t1,
      sourceFile: 'src/index.mjs',
      execJson: (_step, _cmd, args) => {
        if (args[1] === 'list') {
          return {
            data: [
              {
                number: 11,
                url: `https://github.com/${SAMPLE_REPO}/pull/11`,
                body: ticketLine(otherIssueUrl),
                isDraft: false,
                headRefName: 'cron-build-other',
              },
              {
                number: 12,
                url: `https://github.com/${SAMPLE_REPO}/pull/12`,
                body: ticketLine(issueUrl),
                isDraft: true,
                headRefName: 'cron-build-17',
              },
            ],
            stdout: '[]',
          }
        }
        if (args[1] === 'view' && args[2] === '12') {
          return { data: { files: [{ path: './src/index.mjs' }] }, stdout: '{}' }
        }
        throw new Error(`unexpected gh call: ${args.join(' ')}`)
      },
      now: () => t1,
      sleepMs: async (ms) => {
        t1 += ms
      },
      onMatchedPr: (pr) => matchedSeen.push(pr),
      fail,
    })
    assert.deepEqual(res1, {
      prNumber: 12,
      prUrl: `https://github.com/${SAMPLE_REPO}/pull/12`,
      headRefName: 'cron-build-17',
      isDraft: true,
    })
    assert.equal(matchedSeen.length, 1)
    assert.equal(matchedSeen[0].prNumber, 12)

    let t2 = 2_000_000
    const matched2 = []
    await assert.rejects(
      () =>
        runBuildPrStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          plannedAtMs: t2,
          sourceFile: 'src/index.mjs',
          execJson: (_step, _cmd, args) => {
            if (args[0] === 'pr' && args[1] === 'list') {
              return {
                data: [
                  {
                    number: 14,
                    url: `https://github.com/${SAMPLE_REPO}/pull/14`,
                    body: ticketLine(issueUrl),
                    isDraft: true,
                    headRefName: 'cron-build-17',
                  },
                ],
                stdout: '[]',
              }
            }
            if (args[0] === 'pr' && args[1] === 'view') {
              return { data: { files: [{ path: 'README.md' }] }, stdout: '{}' }
            }
            if (args[0] === 'issue' && args[1] === 'view') {
              return {
                data: { state: 'OPEN', labels: [{ name: GITHUB_DEFAULT_STATES.inProgress }] },
                stdout: '{}',
              }
            }
            throw new Error(`unexpected gh call: ${args.join(' ')}`)
          },
          now: () => t2,
          sleepMs: async (ms) => {
            t2 += ms
          },
          onMatchedPr: (pr) => matched2.push(pr),
          fail,
          diagnose: () => 'daemon diag',
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'build-pr' &&
        err.detail.includes('build PR #14 has only the bootstrap commit') &&
        err.detail.includes(GITHUB_DEFAULT_STATES.inProgress) &&
        err.output === 'daemon diag',
    )
    assert.ok(matched2.some((p) => p.prNumber === 14))

    let t3 = 3_000_000
    await assert.rejects(
      () =>
        runBuildPrStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          plannedAtMs: t3,
          sourceFile: 'src/index.mjs',
          execJson: (_step, _cmd, args) => {
            if (args[0] === 'pr' && args[1] === 'list') {
              return {
                data: [
                  {
                    number: 20,
                    url: `https://github.com/${SAMPLE_REPO}/pull/20`,
                    body: ticketLine(otherIssueUrl),
                    isDraft: false,
                    headRefName: 'cron-build-999',
                  },
                ],
                stdout: '[]',
              }
            }
            if (args[0] === 'issue' && args[1] === 'view') {
              return {
                data: { state: 'OPEN', labels: [{ name: GITHUB_DEFAULT_STATES.planned }] },
                stdout: '{}',
              }
            }
            throw new Error(`unexpected gh call: ${args.join(' ')}`)
          },
          now: () => t3,
          sleepMs: async (ms) => {
            t3 += ms
          },
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'build-pr' &&
        err.detail.includes(`${GITHUB_DEFAULT_STATES.planned}: no build tick picked it up`),
    )

    let t4 = 4_000_000
    await assert.rejects(
      () =>
        runBuildPrStep({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          issueUrl,
          plannedAtMs: t4,
          sourceFile: '',
          execJson: (_step, _cmd, args) => {
            if (args[0] === 'pr' && args[1] === 'list') {
              return { data: [], stdout: '[]' }
            }
            if (args[0] === 'issue' && args[1] === 'view') {
              return {
                data: { state: 'OPEN', labels: [{ name: GITHUB_DEFAULT_STATES.inProgress }] },
                stdout: '{}',
              }
            }
            throw new Error(`unexpected gh call: ${args.join(' ')}`)
          },
          now: () => t4,
          sleepMs: async (ms) => {
            t4 += ms
          },
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'build-pr' &&
        err.detail.includes(`${GITHUB_DEFAULT_STATES.inProgress}: build started but opened no PR`),
    )

    const res5 = await runBuildPrStep({
      sampleRepo: SAMPLE_REPO,
      issueNumber: 17,
      issueUrl,
      plannedAtMs: 1_000,
      sourceFile: '',
      execJson: (_step, _cmd, args) => {
        if (args[1] === 'list') {
          return {
            data: [
              {
                number: 15,
                url: `https://github.com/${SAMPLE_REPO}/pull/15`,
                body: ticketLine(issueUrl),
                isDraft: false,
                headRefName: 'cron-build-17',
              },
            ],
            stdout: '[]',
          }
        }
        return { data: { files: [{ path: 'app.ts' }] }, stdout: '{}' }
      },
      now: () => 1_000 + BUILD_DONE_MS + 60_000,
      sleepMs: async () => {
        throw new Error('should not sleep when first read matches')
      },
      fail,
    })
    assert.equal(res5.prNumber, 15)
    assert.equal(res5.isDraft, false)
  })

  test('step issue-cleanup: closes PR with --delete-branch and issue as not planned; attempts both halves on failure; respects optional fail', () => {
    const calls1 = []
    const logs1 = []
    runIssueCleanup({
      sampleRepo: SAMPLE_REPO,
      issueNumber: 17,
      buildPrNumber: 12,
      execChecked: (_step, cmd, args) => {
        calls1.push({ cmd, args })
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      },
      log: (line) => logs1.push(line),
      fail,
    })
    assert.equal(calls1.length, 2)
    assert.deepEqual(calls1[0].args, [
      'pr',
      'close',
      '12',
      '--repo',
      SAMPLE_REPO,
      '--delete-branch',
      '--comment',
      'Closed by fresh-install cleanup',
    ])
    assert.deepEqual(calls1[1].args, [
      'issue',
      'close',
      '17',
      '--repo',
      SAMPLE_REPO,
      '--reason',
      'not planned',
      '--comment',
      'Closed by fresh-install cleanup',
    ])
    assert.equal(logs1.length, 2)

    const calls2 = []
    assert.throws(
      () =>
        runIssueCleanup({
          sampleRepo: SAMPLE_REPO,
          issueNumber: 17,
          buildPrNumber: 12,
          execChecked: (_step, _cmd, args) => {
            calls2.push(args)
            if (args[0] === 'pr') {
              return { status: 1, stdout: '', stderr: 'pr close boom', timedOut: false }
            }
            return { status: 0, stdout: '', stderr: '', timedOut: false }
          },
          log: () => {},
          fail,
        }),
      (err) =>
        err instanceof FreshInstallStepError &&
        err.step === 'issue-cleanup' &&
        err.output.includes('pr close boom'),
    )
    assert.equal(calls2.length, 2)
    assert.equal(calls2[1][0], 'issue')

    const calls3 = []
    const logs3 = []
    assert.doesNotThrow(() =>
      runIssueCleanup({
        sampleRepo: SAMPLE_REPO,
        issueNumber: 17,
        buildPrNumber: 12,
        execChecked: (_step, _cmd, args) => {
          calls3.push(args)
          if (args[0] === 'pr') throw new Error('spawn failed')
          return { status: 1, stdout: '', stderr: 'issue close boom', timedOut: false }
        },
        log: (line) => logs3.push(line),
      }),
    )
    assert.equal(calls3.length, 2)
    assert.equal(logs3.length, 2)
  })

  test('resetSampleIssues and isBfiLivePr: closes stale open bfi-live- issues, tracks open and closed ids, and leaves unrelated issues/PRs alone', () => {
    const closeCalls = []
    const res = resetSampleIssues({
      sampleRepo: SAMPLE_REPO,
      execJson: () => ({
        data: [
          { number: 5, title: `${LIVE_ISSUE_PREFIX}old-open: add a shout function`, state: 'OPEN' },
          {
            number: 6,
            title: `${LIVE_ISSUE_PREFIX}old-closed: add a shout function`,
            state: 'CLOSED',
          },
          { number: 7, title: 'unrelated human issue', state: 'OPEN' },
        ],
        stdout: '[]',
      }),
      execChecked: (_step, cmd, args) => {
        closeCalls.push({ cmd, args })
        return { status: 0, stdout: '', stderr: '', timedOut: false }
      },
      requireExitZero,
      fail,
    })

    assert.deepEqual(res.closedIssues, [5])
    assert.deepEqual([...res.bfiIssueIds].sort(), ['GH-5', 'GH-6'])
    assert.equal(closeCalls.length, 1)
    assert.deepEqual(closeCalls[0].args, [
      'issue',
      'close',
      '5',
      '--repo',
      SAMPLE_REPO,
      '--reason',
      'not planned',
      '--comment',
      'Closed by fresh-install sample-reset',
    ])

    assert.equal(
      isBfiLivePr({ headRefName: `${LIVE_ISSUE_PREFIX}run-1`, body: '' }, res.bfiIssueIds),
      true,
    )
    assert.equal(
      isBfiLivePr(
        {
          headRefName: 'cron-build-5',
          body: `Tracker issue: https://github.com/${SAMPLE_REPO}/issues/5\n`,
        },
        res.bfiIssueIds,
      ),
      true,
    )
    assert.equal(
      isBfiLivePr(
        {
          headRefName: 'cron-build-6',
          body: `Tracker issue: https://github.com/${SAMPLE_REPO}/issues/6\n`,
        },
        res.bfiIssueIds,
      ),
      true,
    )
    assert.equal(
      isBfiLivePr(
        {
          headRefName: 'feature/human-work',
          body: `Tracker issue: https://github.com/${SAMPLE_REPO}/issues/7\n`,
        },
        res.bfiIssueIds,
      ),
      false,
    )
    assert.equal(
      isBfiLivePr({ headRefName: 'feature/human-work', body: 'Regular PR body' }, res.bfiIssueIds),
      false,
    )
  })
})
