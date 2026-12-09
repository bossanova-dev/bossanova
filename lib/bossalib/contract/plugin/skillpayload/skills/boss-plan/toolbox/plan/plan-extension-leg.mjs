#!/usr/bin/env node
// Resolve declared extension leg deadlines and settle plan-reviewer results with note retraction.
import fs from 'node:fs'
import { parseArgs } from 'node:util'
import { resolveLegTimeoutMs } from '../bs-dispatch-await.mjs'
import { isMainModule } from '../main-module.mjs'
import { addTrigger, retractTrigger } from '../notes-record.mjs'
import { discoverExtensions, validateResult } from '../skill-extensions.mjs'

/**
 * @param {NodeJS.ProcessEnv} [env]
 */
function modeFromEnv(env = process.env) {
  return env.BOSS_UNATTENDED === 'true' || env.BOSS_CRON === 'true' ? 'headless' : undefined
}

/**
 * @param {{ core: string, role: string, name: string, root?: string, builtinDir?: string, env?: NodeJS.ProcessEnv }} options
 */
export function resolveExtensionLegMs(options) {
  const env = options.env ?? process.env
  const root = options.root ?? process.cwd()
  const { extensions } = discoverExtensions({
    core: options.core,
    role: options.role,
    root,
    mode: modeFromEnv(env),
    ...(options.builtinDir !== undefined ? { builtinDir: options.builtinDir } : {}),
  })
  const descriptor = extensions.find((ext) => ext.name === options.name)
  if (!descriptor) {
    throw new Error(
      `extension ${JSON.stringify(options.name)} not discovered for core ${JSON.stringify(options.core)} role ${JSON.stringify(options.role)}`,
    )
  }
  return resolveLegTimeoutMs({ declaredMs: descriptor.legTimeoutMs, env })
}

/**
 * @param {{ core: string, role: string, name: string, outPath: string, waitExit?: number, root?: string, buffer?: string, runId?: string, builtinDir?: string, env?: NodeJS.ProcessEnv }} options
 */
export function settleExtensionLeg(options) {
  const env = options.env ?? process.env
  const root = options.root ?? process.cwd()
  let missing = false
  let parseError = null
  let envelope = null

  try {
    const raw = fs.readFileSync(options.outPath, 'utf8')
    try {
      envelope = JSON.parse(raw)
    } catch (error) {
      parseError = error instanceof Error ? error.message : String(error)
    }
  } catch (error) {
    if (error && typeof error === 'object' && 'code' in error && error.code === 'ENOENT') {
      missing = true
    } else {
      parseError = error instanceof Error ? error.message : String(error)
    }
  }

  if (!missing && parseError === null) {
    const validation = validateResult(envelope, options.role)
    if (validation.ok) {
      const retracted = retractTrigger(
        {
          core: options.core,
          trigger: 'extension-failed',
          where: options.name,
          buffer: options.buffer,
          runId: options.runId,
        },
        { env },
      )
      return { action: 'fold', retracted: retracted.retracted ?? 0 }
    }
    const reason = validation.errors.join('; ') || 'invalid result envelope'
    const added = addTrigger(
      {
        core: options.core,
        trigger: 'extension-failed',
        where: options.name,
        detail: reason,
        buffer: options.buffer,
        runId: options.runId,
      },
      { env, root },
    )
    return { action: 'skip', reason, recorded: Boolean(added.ok && !added.refused) }
  }

  let reason
  if (missing && options.waitExit === 96) {
    let effectiveMs
    try {
      effectiveMs = resolveExtensionLegMs({
        core: options.core,
        role: options.role,
        name: options.name,
        root,
        builtinDir: options.builtinDir,
        env,
      })
    } catch {
      effectiveMs = resolveLegTimeoutMs({ env })
    }
    reason = `timed out after ${effectiveMs}ms`
  } else if (missing && options.waitExit === 97) {
    reason = 'abandoned'
  } else if (missing) {
    reason = 'missing result envelope'
  } else {
    reason = `invalid JSON: ${parseError}`
  }

  const added = addTrigger(
    {
      core: options.core,
      trigger: 'extension-failed',
      where: options.name,
      detail: reason,
      buffer: options.buffer,
      runId: options.runId,
    },
    { env, root },
  )
  return { action: 'skip', reason, recorded: Boolean(added.ok && !added.refused) }
}

function usage() {
  return [
    'usage: plan-extension-leg.mjs <deadline|settle> [flags]',
    '  deadline --core <core> --role <role> --name <name> [--root <dir>]',
    '  settle --core <core> --role <role> --name <name> --out <path> [--wait-exit <code>] [--root <dir>] [--buffer <path>] [--run-id <id>]',
  ].join('\n')
}

/**
 * @param {string[]} argv
 */
export function main(argv = process.argv.slice(2)) {
  const [command, ...rest] = argv
  const fail = (message) => {
    process.stderr.write(`${message}\n`)
    return 2
  }
  if (command !== 'deadline' && command !== 'settle') {
    return fail(usage())
  }
  const optionDefs =
    command === 'deadline'
      ? {
          core: { type: /** @type {const} */ ('string') },
          role: { type: /** @type {const} */ ('string') },
          name: { type: /** @type {const} */ ('string') },
          root: { type: /** @type {const} */ ('string') },
        }
      : {
          core: { type: /** @type {const} */ ('string') },
          role: { type: /** @type {const} */ ('string') },
          name: { type: /** @type {const} */ ('string') },
          out: { type: /** @type {const} */ ('string') },
          'wait-exit': { type: /** @type {const} */ ('string') },
          root: { type: /** @type {const} */ ('string') },
          buffer: { type: /** @type {const} */ ('string') },
          'run-id': { type: /** @type {const} */ ('string') },
        }

  let parsed
  try {
    parsed = parseArgs({
      args: rest,
      strict: true,
      allowPositionals: false,
      options: optionDefs,
    })
  } catch (error) {
    return fail(error instanceof Error ? error.message : String(error))
  }

  const values = /** @type {Record<string, string | undefined>} */ (parsed.values)
  const { core, role, name, root } = values
  if (!core || !role || !name) {
    return fail(`${command} requires --core, --role, and --name`)
  }

  if (command === 'deadline') {
    try {
      const ms = resolveExtensionLegMs({ core, role, name, root })
      process.stdout.write(`${ms}\n`)
      return 0
    } catch (error) {
      return fail(error instanceof Error ? error.message : String(error))
    }
  }

  const outPath = values.out
  if (!outPath) {
    return fail('settle requires --out')
  }
  let waitExit
  if (values['wait-exit'] !== undefined) {
    if (!/^[0-9]+$/.test(values['wait-exit'])) {
      return fail(`--wait-exit requires a non-negative integer, got: ${values['wait-exit']}`)
    }
    waitExit = Number.parseInt(values['wait-exit'], 10)
  }

  const result = settleExtensionLeg({
    core,
    role,
    name,
    outPath,
    waitExit,
    root,
    buffer: values.buffer,
    runId: values['run-id'],
  })
  process.stdout.write(`${JSON.stringify(result)}\n`)
  return 0
}

if (isMainModule(import.meta.url)) {
  process.exitCode = main()
}
