#!/usr/bin/env node

import { spawn, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { StringDecoder } from 'node:string_decoder'
import { parseArgs } from 'node:util'

import {
  agyTrustSettings,
  assemblePrompt,
  boundedStderrTail,
  classifyProbe,
  describeProbe,
  encodeAgyTurn,
  lastAgyResult,
  matchesAuthFailure,
  modelArgs,
  PROBE_PROMPT,
  PROBE_RETRY_BACKOFF_MS,
  PROBE_TIMEOUT_MS,
  redactCredentialValues,
  resolveLegFitTimeout,
  reviewHelperTimeoutMs,
  reviewPreamble,
  runProbeStage,
  sanitizeOutput,
  withProbeRetry,
} from './cross-review-lib.mjs'
import { ANTIGRAVITY_AUTH_SIGNATURES, resolveAntigravityBin } from '../agent-cli.mjs'
import { isMainModule } from '../main-module.mjs'

export { classifyProbe, sanitizeOutput }

const EMBED_DIFF_LIMIT_BYTES = 200 * 1024
const DIFF_COLLECTION_BUDGET_MS = 30_000
const MIN_NDJSON_LINE_BYTES = 4 * 1024 * 1024

/**
 * Resolve the review helper timeout in milliseconds.
 * Parses `BOSS_CROSS_REVIEW_TIMEOUT_MS` (plain decimal digits only); falls back
 * to the shared leg-fitted review helper default.
 * @param {Record<string, string | undefined>} [env]
 * @param {{ cwd?: string }} [options]
 * @returns {number}
 */
export function resolveTimeoutMs(env = process.env, { cwd } = {}) {
  const raw = env?.BOSS_CROSS_REVIEW_TIMEOUT_MS
  if (raw != null && /^[0-9]+$/.test(String(raw))) {
    const n = Number(raw)
    if (Number.isInteger(n) && n > 0) return n
  }
  return reviewHelperTimeoutMs(env, { cwd })
}

/**
 * Resolve the run timeout clamped strictly below the extension leg, writing one
 * stderr line when an explicit override was clamped.
 * @param {Record<string, string | undefined>} [env]
 * @param {{ stderr?: { write: (chunk: string) => unknown }, cwd?: string }} [options]
 * @returns {number}
 */
export function resolveRunTimeoutMs(env = process.env, { stderr = process.stderr, cwd } = {}) {
  const fit = resolveLegFitTimeout('antigravity-review', resolveTimeoutMs(env, { cwd }), env, {
    cwd,
  })
  if (fit.note) stderr.write(`${fit.note}\n`)
  return fit.timeoutMs
}

/**
 * Build the non-interactive, read-only `agy` argv. Pre-trusts `cwd` only when
 * non-empty so callers never bypass folder trust for an untrusted repository.
 * @param {string} [cwd]
 * @param {string} [model]
 * @returns {string[]}
 */
export function buildAntigravityArgv(cwd = '', model = '') {
  const args = [
    '--input-format',
    'stream-json',
    '--output-format',
    'stream-json',
    '--mode',
    'plan',
    '--disable-slash-commands',
    ...modelArgs(model),
  ]
  const settings = agyTrustSettings(cwd)
  if (settings !== '') args.push('--settings', settings)
  return args
}

/**
 * Assemble the review prompt, embedding `diffText` when present and non-empty,
 * otherwise instructing the reviewer over `base...head`.
 * @param {{ base?: string, head?: string, repo?: string, diffText?: string, falsificationReference?: string }} [options]
 * @returns {string}
 */
export function buildAntigravityPrompt({
  base = '',
  head = '',
  repo = '',
  diffText = '',
  falsificationReference,
} = {}) {
  const preamble = reviewPreamble(falsificationReference, { checkoutRoot: repo })
  const range = `${base}...${head}`
  if (typeof diffText === 'string' && diffText !== '') {
    return assemblePrompt({ preamble, range, diffText, tierA: false })
  }
  return assemblePrompt({ preamble, range, tierA: false })
}

/**
 * @param {string} repo
 * @param {string} base
 * @param {string} head
 * @param {number} timeoutMs
 * @returns {string}
 */
function bestEffortDiff(repo, base, head, timeoutMs) {
  try {
    const result = spawnSync(
      'git',
      ['diff', '--no-ext-diff', '--no-textconv', `${base}...${head}`],
      {
        cwd: repo,
        encoding: 'utf8',
        maxBuffer: 4 * 1024 * 1024,
        timeout: typeof timeoutMs === 'number' && timeoutMs > 0 ? timeoutMs : undefined,
        killSignal: 'SIGKILL',
      },
    )
    if (result.status !== 0 || typeof result.stdout !== 'string') return ''
    if (Buffer.byteLength(result.stdout, 'utf8') >= EMBED_DIFF_LIMIT_BYTES) return ''
    return result.stdout
  } catch {
    return ''
  }
}

/**
 * @typedef {{ classification: string, detail: Record<string, unknown> | null, attempts: number }} ProbeDetail
 */

/**
 * Readiness classification (`ready` | `not_authed` | `not_installed` | `error`).
 * @param {{ env?: Record<string, string | undefined>, timeoutMs?: number, retryBackoffMs?: number, sleep?: (ms: number) => Promise<void> }} [opts]
 * @returns {Promise<string>}
 */
export async function probe(opts = {}) {
  return (await probeDetailed(opts)).classification
}

/**
 * Detailed readiness probe in a fresh temporary directory so repository hooks
 * never run during readiness checks.
 * @param {{ env?: Record<string, string | undefined>, timeoutMs?: number, retryBackoffMs?: number, sleep?: (ms: number) => Promise<void> }} [options]
 * @returns {Promise<ProbeDetail>}
 */
export async function probeDetailed({
  env = process.env,
  timeoutMs = PROBE_TIMEOUT_MS,
  retryBackoffMs = PROBE_RETRY_BACKOFF_MS,
  sleep,
} = {}) {
  const bin = resolveAntigravityBin(env)
  if (bin === null) return { classification: 'not_installed', detail: null, attempts: 1 }

  const probeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'antigravity-probe-'))
  try {
    return await withProbeRetry(
      async () =>
        runProbeStage(bin, buildAntigravityArgv(probeDir), {
          env,
          repo: probeDir,
          timeoutMs,
          nonZeroStatus: 'error',
          authSignatures: ANTIGRAVITY_AUTH_SIGNATURES,
          stage: 'exec',
          stdinText: encodeAgyTurn(PROBE_PROMPT),
          validateOutput: (stdout) => lastAgyResult(stdout)?.status === 'SUCCESS',
        }),
      { backoffMs: retryBackoffMs, sleep },
    )
  } finally {
    try {
      fs.rmSync(probeDir, { recursive: true, force: true, maxRetries: 3 })
    } catch {}
  }
}

/**
 * @typedef {{
 *   ok: boolean,
 *   output: string,
 *   stderr: string,
 *   timedOut: boolean,
 *   exitCode?: number | null,
 *   signal?: string | null,
 *   reason?: string,
 *   resultError?: string,
 * }} AntigravityRunResult
 */

/**
 * Run a non-interactive read-only review via `agy` over piped stream-json.
 * Never throws; failures are returned in the result object.
 * @param {{
 *   env?: Record<string, string | undefined>,
 *   base?: string,
 *   head?: string,
 *   repo?: string,
 *   timeoutMs?: number,
 *   maxBytes?: number,
 *   maxStderrBytes?: number,
 *   falsificationReference?: string,
 *   model?: string,
 * }} [options]
 * @returns {Promise<AntigravityRunResult>}
 */
export async function run({
  env = process.env,
  base = '',
  head = '',
  repo = process.cwd(),
  timeoutMs,
  maxBytes = 65536,
  maxStderrBytes = 4096,
  falsificationReference = env.BOSS_REVIEW_FALSIFICATION_REFERENCE,
  model = '',
} = {}) {
  const bin = resolveAntigravityBin(env)
  if (bin === null) {
    return {
      ok: false,
      output: '',
      stderr: '',
      timedOut: false,
      exitCode: null,
      signal: null,
      reason: describeProbe('antigravity', 'not_installed'),
    }
  }

  const effectiveTimeoutMs =
    typeof timeoutMs === 'number' ? timeoutMs : resolveRunTimeoutMs(env, { cwd: repo })

  const diffBudgetMs = Math.min(effectiveTimeoutMs, DIFF_COLLECTION_BUDGET_MS)
  const diffStart = Date.now()
  const diffText = bestEffortDiff(repo, base, head, diffBudgetMs)
  const agentTimeoutMs = Math.max(0, effectiveTimeoutMs - (Date.now() - diffStart))

  const prompt = buildAntigravityPrompt({
    base,
    head,
    repo,
    diffText,
    falsificationReference,
  })
  const turn = encodeAgyTurn(prompt)
  const embedMode = diffText !== ''
  /** @type {string | null} */
  let sandboxDir = null
  if (embedMode) {
    try {
      sandboxDir = fs.mkdtempSync(path.join(os.tmpdir(), 'antigravity-review-'))
    } catch {
      return {
        ok: false,
        output: '',
        stderr: '',
        timedOut: false,
        exitCode: null,
        signal: null,
        reason: 'failed to create temporary directory',
      }
    }
  }
  const cleanupSandbox = () => {
    if (sandboxDir === null) return
    const dir = sandboxDir
    sandboxDir = null
    try {
      fs.rmSync(dir, { recursive: true, force: true, maxRetries: 3 })
    } catch {}
  }
  const spawnCwd = sandboxDir ?? repo
  const args = buildAntigravityArgv(sandboxDir ?? '', model)

  return new Promise((resolve) => {
    let settled = false
    /** @type {ReturnType<typeof setTimeout> | null} */
    let timer = null
    let timedOut = false

    const decoder = new StringDecoder('utf8')
    const maxLineBytes = Math.max(maxBytes * 8, MIN_NDJSON_LINE_BYTES)
    let lineBuf = ''
    let lineOverflow = false
    /** @type {{ status?: string, response?: string, error?: string, conversation_id?: string } | null} */
    let lastResult = null

    const nonEventStdoutTail = boundedStderrTail(maxStderrBytes)
    const stderrTail = boundedStderrTail(maxStderrBytes)

    /** @param {string} line */
    const consumeLine = (line) => {
      const trimmed = line.trim()
      if (trimmed === '') return
      if (trimmed.startsWith('{')) {
        try {
          const ev = JSON.parse(trimmed)
          if (
            ev !== null &&
            typeof ev === 'object' &&
            !Array.isArray(ev) &&
            typeof ev.event === 'string' &&
            ev.event !== ''
          ) {
            if (
              ev.event === 'result' &&
              ev.result !== null &&
              typeof ev.result === 'object' &&
              !Array.isArray(ev.result)
            ) {
              lastResult = ev.result
            }
            return
          }
        } catch {}
      }
      nonEventStdoutTail.push(Buffer.from(`${line}\n`, 'utf8'))
    }

    /** @param {string} text */
    const pushText = (text) => {
      let start = 0
      for (let idx = text.indexOf('\n', start); idx !== -1; idx = text.indexOf('\n', start)) {
        const part = text.slice(start, idx)
        if (!lineOverflow && lineBuf.length + part.length <= maxLineBytes) {
          consumeLine(lineBuf + part)
        }
        lineBuf = ''
        lineOverflow = false
        start = idx + 1
      }
      const tail = text.slice(start)
      if (tail.length > 0 && !lineOverflow) {
        if (lineBuf.length + tail.length <= maxLineBytes) {
          lineBuf += tail
        } else {
          lineBuf = ''
          lineOverflow = true
        }
      }
    }

    /** @param {AntigravityRunResult} result */
    const settle = (result) => {
      if (settled) return
      settled = true
      if (timer) {
        clearTimeout(timer)
        timer = null
      }
      cleanupSandbox()
      resolve(result)
    }

    /** @type {import('node:child_process').ChildProcessByStdio<import('node:stream').Writable, import('node:stream').Readable, import('node:stream').Readable>} */
    let child
    try {
      child = spawn(bin, args, {
        cwd: spawnCwd,
        env,
        stdio: ['pipe', 'pipe', 'pipe'],
        detached: true,
      })
    } catch {
      settle({
        ok: false,
        output: '',
        stderr: '',
        timedOut: false,
        exitCode: null,
        signal: null,
        reason: 'agy failed to start',
      })
      return
    }

    child.stdin.on('error', () => {})
    child.stdin.end(turn)

    child.stdout.on('data', (chunk) => {
      pushText(decoder.write(chunk))
    })

    child.stderr.on('data', (chunk) => {
      stderrTail.push(chunk)
    })

    child.on('error', (err) => {
      const code = err && typeof err === 'object' && 'code' in err ? String(err.code) : 'error'
      const reason =
        code === 'ENOENT' ? describeProbe('antigravity', 'not_installed') : `agy failed (${code})`
      settle({
        ok: false,
        output: '',
        stderr: redactCredentialValues(stderrTail.tail(), env),
        timedOut,
        exitCode: null,
        signal: null,
        reason,
      })
    })

    child.on('close', (code, signal) => {
      const remaining = decoder.end()
      if (remaining) pushText(remaining)
      if (!lineOverflow && lineBuf.length > 0) consumeLine(lineBuf)

      const stderrText = redactCredentialValues(stderrTail.tail(), env)
      if (timedOut) {
        settle({
          ok: false,
          output: '',
          stderr: stderrText,
          timedOut: true,
          exitCode: code,
          signal,
          reason: 'timed out',
        })
        return
      }

      if (signal) {
        settle({
          ok: false,
          output: '',
          stderr: stderrText,
          timedOut: false,
          exitCode: code,
          signal,
          reason: `killed by signal ${signal}`,
        })
        return
      }

      const rawResultError = typeof lastResult?.error === 'string' ? lastResult.error : ''
      const resultError = redactCredentialValues(
        sanitizeOutput(rawResultError, { maxBytes: maxStderrBytes }),
        env,
      )
      const rawResponse = typeof lastResult?.response === 'string' ? lastResult.response : ''
      const response = redactCredentialValues(sanitizeOutput(rawResponse, { maxBytes }), env)

      if (code === 0 && lastResult !== null && lastResult.status === 'SUCCESS' && response !== '') {
        settle({
          ok: true,
          output: response,
          stderr: stderrText,
          timedOut: false,
          exitCode: code,
          signal: null,
        })
        return
      }

      const authText = [stderrText, resultError, nonEventStdoutTail.tail()]
        .filter(Boolean)
        .join('\n')
      let reason
      if (matchesAuthFailure(authText, ANTIGRAVITY_AUTH_SIGNATURES)) {
        reason = describeProbe('antigravity', 'not_authed')
      } else if (lastResult !== null && lastResult.status !== 'SUCCESS') {
        reason = resultError || `agy result status: ${lastResult.status ?? 'unknown'}`
      } else if (code === 0 && lastResult === null) {
        reason = 'agy returned no result event'
      } else if (code === 0 && response === '') {
        reason = 'agy returned an empty response'
      } else {
        reason = `agy failed (exit ${code ?? 'unknown'})`
      }

      settle({
        ok: false,
        output: '',
        stderr: stderrText,
        timedOut: false,
        exitCode: code,
        signal: null,
        reason,
        ...(resultError ? { resultError } : {}),
      })
    })

    timer = setTimeout(() => {
      timedOut = true
      const pid = child.pid
      if (typeof pid === 'number') {
        try {
          process.kill(-pid, 'SIGTERM')
        } catch {}
        setTimeout(() => {
          try {
            process.kill(-pid, 'SIGKILL')
          } catch {}
        }, 200)
      }
    }, agentTimeoutMs)
  })
}

/**
 * @param {string[]} argv
 */
async function main(argv) {
  const [cmd, ...rest] = argv

  if (cmd === 'probe') {
    parseArgs({ args: rest, options: {}, strict: true, allowPositionals: false })
    const { classification, detail, attempts } = await probeDetailed({ env: process.env })
    process.stdout.write(`${classification}\n`)
    if (classification !== 'ready') {
      process.stderr.write(
        `antigravity-review: ${describeProbe('antigravity', classification, { detail, attempts })}\n`,
      )
    }
    return
  }

  if (cmd === 'run') {
    const { values } = parseArgs({
      args: rest,
      options: {
        base: { type: 'string' },
        head: { type: 'string' },
        repo: { type: 'string' },
        'falsification-reference': { type: 'string' },
        model: { type: 'string' },
      },
      strict: true,
      allowPositionals: false,
    })
    const base = typeof values.base === 'string' ? values.base : ''
    const head = typeof values.head === 'string' ? values.head : ''
    const repo = typeof values.repo === 'string' ? values.repo : process.cwd()
    const falsificationReference =
      typeof values['falsification-reference'] === 'string'
        ? values['falsification-reference']
        : undefined

    if (!base) throw new Error('--base <SHA> is required')
    if (!head) throw new Error('--head <SHA> is required')

    const result = await run({
      env: process.env,
      base,
      head,
      repo,
      falsificationReference,
      model: values.model ?? '',
    })
    const output = redactCredentialValues(result.output, process.env)
    if (output) process.stdout.write(`${output}\n`)
    if (!result.ok) {
      const reason = result.reason || 'agy failed'
      const stderrTail = redactCredentialValues(result.stderr, process.env)
      const tail = stderrTail ? `\n${stderrTail}` : ''
      process.stderr.write(`antigravity-review: ${reason}${tail}\n`)
      process.exitCode = 1
    }
    return
  }

  throw new Error(`unknown command: ${cmd ?? '(none)'} (expected "probe" or "run")`)
}

if (isMainModule(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    console.error(error instanceof Error ? error.message : String(error))
    process.exitCode = 1
  })
}
