#!/usr/bin/env node
// The model a skill names for one dispatch role, from `.boss-skills.json` `models`.
//
//   skill-models.mjs resolve --role <role> --agent <claude|codex|antigravity> [--root <dir>]
//
// Prints the configured model and a newline. With none configured, or a malformed entry (which
// warns on stderr), it prints the role's default for the agent, or nothing when the role has none;
// the skill then keeps its own default. Exits 0 on every outcome except a usage error (exit 2).
//
// Without `--root` the config is the checkout's, found upward from the working directory. With
// `--root` it is `<dir>/.boss-skills.json` alone: verify passes its trusted tree there, so the head
// it judges cannot pick its own graders, and a missing tree or file resolves nothing rather than
// falling back to the head.

import { existsSync, readFileSync, statSync } from 'node:fs'
import { isAbsolute, join } from 'node:path'
import { parseArgs } from 'node:util'

import { isMainModule } from './main-module.mjs'
import { SECOND_MODEL_AGENTS } from './second-model-order.mjs'
import { CONFIG_FILENAME, loadSkillConfig } from './skill-config.mjs'

/** @typedef {import('./second-model-order.mjs').SecondModelAgent} ModelAgent */

export const MODEL_AGENTS = SECOND_MODEL_AGENTS

// Every dispatch role a skill resolves. The config schema repeats this list, and a build test
// keeps the two equal.
export const MODEL_ROLES = Object.freeze([
  'planDrafter',
  'planChild',
  'buildImplementer',
  'reviewMember',
  'reviewCorrectness',
  'reviewSecurity',
  'reviewGuidelines',
  'reviewVerifier',
  'reviewSecondModel',
  'verifyJudge',
  'verifyResolution',
  'verifyIntent',
  'verifyProofAuthor',
  'verifyExtension',
  'verifySecondJudge',
  'epicChild',
])

// A role's model when the config names none. An epic's claude child needs the 1M window (bare
// `claude-opus-5` is 200K); another agent's CLI would reject a claude id, so it gets none.
const DEFAULT_ROLE_MODELS = Object.freeze({ epicChild: Object.freeze({ claude: 'opus[1m]' }) })

/**
 * The model `role` runs on for `agent` when the config names none, or null for the agent's own
 * default.
 * @param {string} role
 * @param {string} agent
 * @returns {string | null}
 */
export function defaultRoleModel(role, agent) {
  const byAgent = /** @type {Record<string, Record<string, string>>} */ (DEFAULT_ROLE_MODELS)[role]
  return byAgent?.[agent] ?? null
}

// The value reaches an argv element and a dispatch call, so it is one token that cannot read as a
// flag: an Agent-tool alias such as `sonnet`, or a CLI id such as `opus[1m]`, `gpt-5.5`,
// `gemini-3-pro`.
const MODEL_NAME = /^[A-Za-z0-9][A-Za-z0-9._:/@[\]-]{0,127}$/

export const USAGE = `usage: skill-models.mjs resolve --role <role> --agent <${MODEL_AGENTS.join('|')}> [--root <dir>]`

/** @param {unknown} value @returns {value is Record<string, unknown>} */
const isRecord = (value) => value !== null && typeof value === 'object' && !Array.isArray(value)

/**
 * The model configured for `role` on `agent`. A string value applies to every agent; an object
 * maps agent names to models.
 * @param {unknown} models the `.boss-skills.json` `models` value
 * @param {string} role
 * @param {ModelAgent} agent
 * @returns {{ model: string | null, warning: string | null }}
 */
export function resolveRoleModel(models, role, agent) {
  if (models === undefined) return { model: null, warning: null }
  if (!isRecord(models)) return { model: null, warning: 'models must be an object; ignored' }
  const value = models[role]
  if (value === undefined) return { model: null, warning: null }
  let model = value
  let key = `models.${role}`
  if (isRecord(value)) {
    const unknown = Object.keys(value).filter(
      (name) => !MODEL_AGENTS.includes(/** @type {ModelAgent} */ (name)),
    )
    if (unknown.length > 0) {
      return {
        model: null,
        warning: `${key} names unknown agent ${unknown.join(', ')} (expected ${MODEL_AGENTS.join(', ')}); ignored`,
      }
    }
    model = value[agent]
    key = `${key}.${agent}`
    if (model === undefined) return { model: null, warning: null }
  }
  if (typeof model !== 'string' || !MODEL_NAME.test(model)) {
    return {
      model: null,
      warning: `${key} must be a model name or an object of model names keyed by agent; ignored`,
    }
  }
  return { model, warning: null }
}

/**
 * The `models` block from `<root>/.boss-skills.json` when `root` is given, else from the checkout.
 * @param {string | undefined} root
 * @param {{ env?: Record<string, string | undefined>, cwd?: string }} deps
 * @returns {unknown}
 */
function loadModels(root, deps) {
  if (root === undefined) {
    return loadSkillConfig({ cwd: deps.cwd ?? process.cwd(), env: deps.env }).models
  }
  if (!isAbsolute(root) || !existsSync(root) || !statSync(root).isDirectory()) {
    throw new Error(`--root ${JSON.stringify(root)} is not an absolute directory`)
  }
  let raw
  try {
    raw = readFileSync(join(root, CONFIG_FILENAME), 'utf8')
  } catch (e) {
    if (/** @type {NodeJS.ErrnoException} */ (e).code === 'ENOENT') return undefined
    throw e
  }
  const config = JSON.parse(raw)
  if (!config || typeof config !== 'object' || Array.isArray(config)) {
    throw new Error(`${join(root, CONFIG_FILENAME)} must contain a JSON object`)
  }
  return config.models
}

/**
 * Resolve the configured model for `role` on `agent`, falling back to the role's default.
 * When `root` is provided, reads only `<root>/.boss-skills.json` and never falls back to `cwd`.
 * Warns on `stderr` on config load/parse errors or malformed role values.
 * @param {{
 *   role: string,
 *   agent: ModelAgent,
 *   root?: string,
 *   env?: Record<string, string | undefined>,
 *   cwd?: string,
 *   stderr?: (chunk: string) => unknown,
 * }} options
 * @returns {string | null}
 */
export function resolveConfiguredModel({
  role,
  agent,
  root,
  env,
  cwd,
  stderr = (chunk) => process.stderr.write(chunk),
}) {
  /** @type {unknown} */
  let models
  try {
    models = loadModels(root, { env, cwd })
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    stderr(`skill-models: ${message}; using the skill's default model\n`)
  }
  const { model, warning } = resolveRoleModel(models, role, agent)
  if (warning) stderr(`skill-models: ${warning}\n`)
  return model ?? defaultRoleModel(role, agent)
}

/**
 * @param {string[]} argv
 * @param {{ stdout?: (chunk: string) => unknown, stderr?: (chunk: string) => unknown, env?: Record<string, string | undefined>, cwd?: string }} [deps]
 * @returns {Promise<number>}
 */
export async function main(argv, deps = {}) {
  const stdout = deps.stdout ?? ((chunk) => process.stdout.write(chunk))
  const stderr = deps.stderr ?? ((chunk) => process.stderr.write(chunk))
  /** @param {string} message */
  const usage = (message) => {
    stderr(`skill-models: ${message}\n${USAGE}\n`)
    return 2
  }

  /** @type {{ values: { role?: string, agent?: string, root?: string }, positionals: string[] }} */
  let parsed
  try {
    parsed = parseArgs({
      args: argv,
      options: { role: { type: 'string' }, agent: { type: 'string' }, root: { type: 'string' } },
      allowPositionals: true,
      strict: true,
    })
  } catch (error) {
    return usage(error instanceof Error ? error.message : String(error))
  }
  const [cmd, ...extra] = parsed.positionals
  if (cmd !== 'resolve' || extra.length > 0) return usage('expected subcommand "resolve"')
  const { role, agent, root } = parsed.values
  if (role === undefined || !MODEL_ROLES.includes(role)) {
    return usage(`--role must be one of ${MODEL_ROLES.join(', ')}`)
  }
  if (agent === undefined || !MODEL_AGENTS.includes(/** @type {ModelAgent} */ (agent))) {
    return usage(`--agent must be one of ${MODEL_AGENTS.join(', ')}`)
  }

  const chosen = resolveConfiguredModel({
    role,
    agent: /** @type {ModelAgent} */ (agent),
    root,
    env: deps.env,
    cwd: deps.cwd,
    stderr,
  })
  if (chosen) stdout(`${chosen}\n`)
  return 0
}

if (isMainModule(import.meta.url)) {
  main(process.argv.slice(2)).then(
    (code) => {
      process.exitCode = code
    },
    (error) => {
      process.stderr.write(`skill-models: ${error instanceof Error ? error.message : error}\n`)
      process.exitCode = 1
    },
  )
}
