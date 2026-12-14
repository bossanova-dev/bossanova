#!/usr/bin/env node
// Pick the second-model review agent from the configured fallback order.
//
//   second-model.mjs pick --self <claude|codex|antigravity> [--repo <dir>]
//
// Probes each candidate other than `--self` in the configured order and stops at
// the first ready agent. Prints one JSON line:
//   {"agent": "<agent>" | null, "skipped": [{"agent", "reason"}], "reason": "<one line>"}
// Exits 0 on every picker outcome; exits 2 on usage errors. Never runs a review.

import { parseArgs } from 'node:util'

import { isMainModule } from '../main-module.mjs'
import { SECOND_MODEL_AGENTS, secondModelCandidates } from '../second-model-order.mjs'
import { loadSkillConfig } from '../skill-config.mjs'
import { probeDetailed as probeAntigravityDetailed } from './antigravity-review.mjs'
import { diagnoseClaudeFailure, probeDetailed as probeClaudeDetailed } from './claude-review.mjs'
import { probeDetailed as probeCodexDetailed } from './codex-review.mjs'
import { describeProbe } from './cross-review-lib.mjs'

/** @typedef {import('../second-model-order.mjs').SecondModelAgent} SecondModelAgent */
/** @typedef {{ classification: string, detail?: Record<string, unknown> | null, attempts?: number }} ProbeResult */
/** @typedef {{ agent: SecondModelAgent, reason: string }} SkippedCandidate */
/** @typedef {{ agent: SecondModelAgent | null, skipped: SkippedCandidate[], reason: string }} PickResult */

export const USAGE = 'usage: second-model.mjs pick --self <claude|codex|antigravity> [--repo <dir>]'

/**
 * @param {unknown} value
 * @returns {string}
 */
const oneLine = (value) =>
  String(value ?? '')
    .replace(/\s+/g, ' ')
    .trim()

/**
 * @param {string} value
 * @returns {value is SecondModelAgent}
 */
function isSecondModelAgent(value) {
  return SECOND_MODEL_AGENTS.includes(/** @type {SecondModelAgent} */ (value))
}

/**
 * Probe one candidate agent with its own adapter's `probeDetailed`.
 * @param {SecondModelAgent} agent
 * @param {{ env?: Record<string, string | undefined>, repo?: string }} [options]
 * @returns {Promise<ProbeResult>}
 */
export async function probeCandidate(agent, { env = process.env, repo = process.cwd() } = {}) {
  if (agent === 'claude') return probeClaudeDetailed({ env, repo })
  if (agent === 'codex') return probeCodexDetailed({ env, repo })
  return probeAntigravityDetailed({ env })
}

/**
 * Format a non-ready candidate's skip reason identically to its adapter's `probe` stderr line.
 * @param {SecondModelAgent} agent
 * @param {ProbeResult} result
 * @param {{ env?: Record<string, string | undefined>, repo?: string }} [options]
 * @returns {Promise<string>}
 */
export async function formatSkipReason(
  agent,
  result,
  { env = process.env, repo = process.cwd() } = {},
) {
  const { classification, detail, attempts } = result
  if (agent === 'claude') {
    const claudeOpts = { env, repo, detail, attempts }
    return oneLine(`claude-review: ${await diagnoseClaudeFailure(classification, claudeOpts)}`)
  }
  return oneLine(`${agent}-review: ${describeProbe(agent, classification, { detail, attempts })}`)
}

/**
 * @param {SkippedCandidate[]} skipped
 * @returns {string}
 */
function joinSkipped(skipped) {
  return skipped.map((entry) => `skipped ${entry.agent} (${entry.reason})`).join('; ')
}

/**
 * Resolve candidates from `.boss-skills.json` and probe in order until one is ready.
 * @param {{
 *   self: SecondModelAgent,
 *   repo?: string,
 *   env?: Record<string, string | undefined>,
 *   config?: { review?: { secondModel?: unknown } },
 *   probe?: (agent: SecondModelAgent, opts: { env: Record<string, string | undefined>, repo: string }) => Promise<ProbeResult>,
 *   stderr?: (chunk: string) => unknown,
 * }} options
 * @returns {Promise<PickResult>}
 */
export async function pickSecondModel({
  self,
  repo = process.cwd(),
  env = process.env,
  config,
  probe = probeCandidate,
  stderr = (chunk) => process.stderr.write(chunk),
}) {
  /** @type {{ review?: { secondModel?: unknown } } | undefined} */
  let resolvedConfig = config
  if (resolvedConfig === undefined) {
    try {
      resolvedConfig = loadSkillConfig({ cwd: repo, env })
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error)
      stderr(`second-model: ${oneLine(message)}; using default second-model order\n`)
      resolvedConfig = undefined
    }
  }

  if (resolvedConfig?.review?.secondModel === false) {
    return { agent: null, skipped: [], reason: 'review.secondModel is false' }
  }

  const candidates = secondModelCandidates(resolvedConfig, self)
  if (candidates.length === 0) {
    return {
      agent: null,
      skipped: [],
      reason: `no second-model candidate other than ${self}`,
    }
  }

  /** @type {SkippedCandidate[]} */
  const skipped = []
  for (const candidate of candidates) {
    const result = await probe(candidate, { env, repo })
    if (result.classification === 'ready') {
      return {
        agent: candidate,
        skipped,
        reason: skipped.length > 0 ? joinSkipped(skipped) : '',
      }
    }
    const reason = await formatSkipReason(candidate, result, { env, repo })
    skipped.push({ agent: candidate, reason })
  }

  return {
    agent: null,
    skipped,
    reason: `no second-model candidate ready: ${joinSkipped(skipped)}`,
  }
}

/**
 * @param {string[]} argv
 * @param {{
 *   stdout?: (chunk: string) => unknown,
 *   stderr?: (chunk: string) => unknown,
 *   env?: Record<string, string | undefined>,
 *   cwd?: string,
 * }} [deps]
 * @returns {Promise<number>}
 */
export async function main(argv, deps = {}) {
  const stdout = deps.stdout ?? ((chunk) => process.stdout.write(chunk))
  const stderr = deps.stderr ?? ((chunk) => process.stderr.write(chunk))
  const env = deps.env ?? process.env
  const cwd = deps.cwd ?? process.cwd()

  /** @type {ReturnType<typeof parseArgs>} */
  let parsed
  try {
    parsed = parseArgs({
      args: argv,
      options: {
        self: { type: 'string' },
        repo: { type: 'string' },
      },
      allowPositionals: true,
      strict: true,
    })
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    stderr(`second-model: ${message}\n${USAGE}\n`)
    return 2
  }

  const [command, ...extra] = parsed.positionals
  if (command !== 'pick' || extra.length > 0) {
    stderr(`second-model: expected subcommand "pick"\n${USAGE}\n`)
    return 2
  }

  const selfRaw = parsed.values.self
  if (typeof selfRaw !== 'string' || !isSecondModelAgent(selfRaw)) {
    stderr(`second-model: --self must be one of ${SECOND_MODEL_AGENTS.join(', ')}\n${USAGE}\n`)
    return 2
  }

  const repoRaw = parsed.values.repo
  if (repoRaw !== undefined && (typeof repoRaw !== 'string' || repoRaw.trim() === '')) {
    stderr(`second-model: --repo must be a non-empty directory path\n${USAGE}\n`)
    return 2
  }
  const repo = typeof repoRaw === 'string' ? repoRaw : cwd

  const result = await pickSecondModel({ self: selfRaw, repo, env, stderr })
  stdout(`${JSON.stringify(result)}\n`)
  return 0
}

if (isMainModule(import.meta.url)) {
  main(process.argv.slice(2)).then(
    (code) => {
      process.exitCode = code
    },
    (error) => {
      const message = error instanceof Error ? error.message : String(error)
      process.stderr.write(`second-model: ${message}\n`)
      process.exitCode = 1
    },
  )
}
