#!/usr/bin/env node
// The model a skill names for one dispatch role, from `.boss-skills.json` `models`.
//
//   skill-models.mjs resolve --role <role> --agent <claude|codex|antigravity> [--root <dir>]
//   skill-models.mjs dispatch --role <role> --agent <agent> --self <your model> [--root <dir>]
//
// `resolve` prints the configured model and a newline, for a CLI argv or `boss new --model`. With
// none configured, or a malformed entry (which warns on stderr), it prints the role's built-in
// default for the agent, or nothing when the role has none; the skill then keeps its own default.
// Only Claude has built-in defaults.
//
// `dispatch` prints one JSON object `{"model", "effort"}` for a subagent dispatch, plus
// `"forkTurns": "none"` on Codex; null means omit that field from the call. An unconfigured role
// names its built-in default; a judgement role with none runs on `--self`. On Claude the effort
// follows the model family, because a subagent on another model than the session's runs at that
// model's default effort rather than the session's.
//
// With a vendor subagent pool active (`CLAUDE_CODE_SUBAGENT_MODEL` names a non-Anthropic model)
// every Claude dispatch that names no model runs on the vendor. `dispatch` names no model for an
// unconfigured, non-judgement role in `.boss-skills.json` `subagentPoolRoles` (default
// `buildImplementer`), so only the listed roles run on the pool.
//
// Both exit 0 on every outcome except a usage error (exit 2).
//
// Without `--root` the config is the checkout's, found upward from the working directory. With
// `--root` it is `<dir>/.boss-skills.json` alone: verify passes its trusted tree there, so the head
// it judges cannot pick its own graders, and a missing tree or file configures nothing rather than
// falling back to the head.

import {
  closeSync,
  existsSync,
  fstatSync,
  openSync,
  readFileSync,
  readSync,
  readdirSync,
  statSync,
} from 'node:fs'
import { homedir } from 'node:os'
import { dirname, isAbsolute, join } from 'node:path'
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
  'buildImplementer',
  'buildImplementerHard',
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

// A Claude role's model when the config names none. The factory runs on Sonnet; only planning
// stays on Opus, named because the chat dispatching it is itself Sonnet. An epic child is a main
// build session and needs the 1M window (bare `claude-opus-5` is 200K). `buildImplementerHard` is
// absent: it is the escalation step, so it runs on the build session's own model. Another agent's
// CLI would reject a Claude id, so only Claude has defaults.
const DEFAULT_CLAUDE_ROLE_MODELS = Object.freeze({
  planDrafter: 'opus',
  buildImplementer: 'sonnet',
  reviewMember: 'sonnet',
  reviewCorrectness: 'sonnet',
  reviewSecurity: 'sonnet',
  reviewGuidelines: 'sonnet',
  reviewVerifier: 'sonnet',
  reviewSecondModel: 'sonnet',
  verifyJudge: 'sonnet',
  verifyResolution: 'sonnet',
  verifyIntent: 'sonnet',
  verifyProofAuthor: 'sonnet',
  verifyExtension: 'sonnet',
  verifySecondJudge: 'sonnet',
  epicChild: 'opus[1m]',
})

/**
 * The model `role` runs on for `agent` when the config names none, or null for the agent's own
 * default.
 * @param {string} role
 * @param {string} agent
 * @returns {string | null}
 */
export function defaultRoleModel(role, agent) {
  if (agent !== 'claude') return null
  return /** @type {Record<string, string>} */ (DEFAULT_CLAUDE_ROLE_MODELS)[role] ?? null
}

// The value reaches an argv element and a dispatch call, so it is one token that cannot read as a
// flag: an Agent-tool alias such as `sonnet`, or a CLI id such as `opus[1m]`, `gpt-5.5`,
// `gemini-3-pro`.
const MODEL_NAME = /^[A-Za-z0-9][A-Za-z0-9._:/@[\]-]{0,127}$/

/** @param {string} value */
export const isModelName = (value) => MODEL_NAME.test(value)

// Judgement roles never run on the harness's subagent default or a vendor pool: with no configured
// model and no built-in default, they run on the dispatcher's own model.
const JUDGEMENT_ROLES = new Set([
  'planDrafter',
  'buildImplementerHard',
  'reviewMember',
  'reviewCorrectness',
  'reviewSecurity',
  'verifyJudge',
  'verifyResolution',
])

const CLAUDE_FAMILIES = Object.freeze(['opus', 'sonnet', 'haiku', 'fable'])

// The Claude effort a dispatch names per model family; a family absent here keeps its default.
const CLAUDE_EFFORT_BY_FAMILY = Object.freeze({ opus: 'medium', sonnet: 'high' })

// Roles whose Claude effort does not follow the family.
const CLAUDE_ROLE_EFFORT = Object.freeze({ verifyJudge: 'high' })

/**
 * The Claude family a model alias or id names, matched by substring (`opus[1m]`, `claude-sonnet-5`).
 * @param {string | null | undefined} model
 * @returns {string | null}
 */
export function claudeFamily(model) {
  const id = String(model ?? '').toLowerCase()
  return CLAUDE_FAMILIES.find((family) => id.includes(family)) ?? null
}

export const USAGE = [
  `usage: skill-models.mjs resolve --role <role> --agent <${MODEL_AGENTS.join('|')}> [--root <dir>]`,
  `       skill-models.mjs dispatch --role <role> --agent <${MODEL_AGENTS.join('|')}> --self <your model> [--root <dir>]`,
].join('\n')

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
 * The `models` and `subagentPoolRoles` values from `<root>/.boss-skills.json` when `root` is given,
 * else from the checkout.
 * @param {string | undefined} root
 * @param {{ env?: Record<string, string | undefined>, cwd?: string }} deps
 * @returns {{ models?: unknown, subagentPoolRoles?: unknown }}
 */
function loadBlocks(root, deps) {
  if (root === undefined) {
    const { models, subagentPoolRoles } = loadSkillConfig({
      cwd: deps.cwd ?? process.cwd(),
      env: deps.env,
    })
    return { models, subagentPoolRoles }
  }
  if (!isAbsolute(root) || !existsSync(root) || !statSync(root).isDirectory()) {
    throw new Error(`--root ${JSON.stringify(root)} is not an absolute directory`)
  }
  let raw
  try {
    raw = readFileSync(join(root, CONFIG_FILENAME), 'utf8')
  } catch (e) {
    if (/** @type {NodeJS.ErrnoException} */ (e).code === 'ENOENT') return {}
    throw e
  }
  const config = JSON.parse(raw)
  if (!config || typeof config !== 'object' || Array.isArray(config)) {
    throw new Error(`${join(root, CONFIG_FILENAME)} must contain a JSON object`)
  }
  return { models: config.models, subagentPoolRoles: config.subagentPoolRoles }
}

/**
 * @typedef {{
 *   role: string,
 *   agent: ModelAgent,
 *   root?: string,
 *   env?: Record<string, string | undefined>,
 *   cwd?: string,
 *   stderr?: (chunk: string) => unknown,
 * }} ModelOptions
 */

/**
 * The config blocks, or none after a warning on `stderr` when the config cannot be loaded.
 * @param {ModelOptions} options
 * @returns {{ models?: unknown, subagentPoolRoles?: unknown }}
 */
function loadBlocksOrWarn({ root, env, cwd, stderr = (chunk) => process.stderr.write(chunk) }) {
  try {
    return loadBlocks(root, { env, cwd })
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    stderr(`skill-models: ${message}; using the skill's default model\n`)
    return {}
  }
}

/**
 * The model configured for `role` on `agent` in `models`; a malformed entry warns on `stderr`.
 * @param {unknown} models
 * @param {ModelOptions} options
 * @returns {string | null}
 */
function configuredModel(models, { role, agent, stderr = (chunk) => process.stderr.write(chunk) }) {
  const { model, warning } = resolveRoleModel(models, role, agent)
  if (warning) stderr(`skill-models: ${warning}\n`)
  return model
}

/**
 * Resolve the configured model for `role` on `agent`, falling back to the role's default.
 * When `root` is provided, reads only `<root>/.boss-skills.json` and never falls back to `cwd`.
 * Warns on `stderr` on config load/parse errors or malformed role values.
 * @param {ModelOptions} options
 * @returns {string | null}
 */
export function resolveConfiguredModel(options) {
  const configured = configuredModel(loadBlocksOrWarn(options).models, options)
  return configured ?? defaultRoleModel(options.role, options.agent)
}

// The roles allowed to run on a vendor subagent pool when the config names none.
const DEFAULT_SUBAGENT_POOL_ROLES = Object.freeze(['buildImplementer'])

/**
 * The roles allowed to run on a vendor subagent pool: the `subagentPoolRoles` array, or the default
 * when it is absent or malformed (an array of anything but role names).
 * @param {unknown} value the `.boss-skills.json` `subagentPoolRoles` value
 * @returns {{ roles: readonly string[], warning: string | null }}
 */
export function resolveSubagentPoolRoles(value) {
  if (value === undefined) return { roles: DEFAULT_SUBAGENT_POOL_ROLES, warning: null }
  if (!Array.isArray(value) || !value.every((role) => MODEL_ROLES.includes(role))) {
    return {
      roles: DEFAULT_SUBAGENT_POOL_ROLES,
      warning: `subagentPoolRoles must be an array of role names (${MODEL_ROLES.join(', ')}); using the default`,
    }
  }
  return { roles: value, warning: null }
}

// What `CLAUDE_CODE_SUBAGENT_MODEL` holds for an Anthropic model: an alias, optionally with the 1M
// window suffix, or a `claude-` id. Anything else (`glm-5.4`, `anthropic/claude-sonnet-4`) is a
// vendor's.
const ANTHROPIC_SUBAGENT_MODEL = /^(?:(?:opus|sonnet|haiku|fable)(?:\[1m\])?|claude-.+)$/

/**
 * Whether a `CLAUDE_CODE_SUBAGENT_MODEL` value names a vendor's model, which a vendor subagent pool
 * sets. Unset and empty are not.
 * @param {string | null | undefined} value
 * @returns {boolean}
 */
export function isVendorSubagentModel(value) {
  const id = String(value ?? '')
    .trim()
    .toLowerCase()
  return id !== '' && !ANTHROPIC_SUBAGENT_MODEL.test(id)
}

/**
 * The model a dispatch naming `model` runs on. One that names no model runs on the session's model,
 * or on Claude on `CLAUDE_CODE_SUBAGENT_MODEL` when set. Codex `spawn_agent` and Antigravity
 * `invoke_subagent` inherit the parent's model; with `inheritsModel` false (Codex's
 * `default_subagent_model` is set) the model is unknown (null).
 * @param {{ model: string | null, agent: ModelAgent, self: string, inheritsModel?: boolean, env?: Record<string, string | undefined> }} options
 * @returns {string | null}
 */
function runsOn({ model, agent, self, inheritsModel = true, env }) {
  if (model) return model
  if (agent === 'claude') return (env ?? process.env).CLAUDE_CODE_SUBAGENT_MODEL || self
  return inheritsModel ? self : null
}

const ROLLOUT_CHUNK = 1 << 20

/**
 * The `effort` of the last `turn_context` line in a Codex rollout, read backwards from the end in
 * chunks so a long session's rollout is not read whole; undefined when it has none.
 * @param {string} rollout
 * @returns {unknown}
 */
function lastTurnEffort(rollout) {
  const fd = openSync(rollout, 'r')
  try {
    let end = fstatSync(fd).size
    let partial = Buffer.alloc(0)
    while (end > 0) {
      const start = Math.max(0, end - ROLLOUT_CHUNK)
      const chunk = Buffer.alloc(end - start)
      readSync(fd, chunk, 0, chunk.length, start)
      const text = Buffer.concat([chunk, partial])
      const cut = start === 0 ? -1 : text.indexOf(0x0a)
      if (start > 0 && cut === -1) {
        partial = text
      } else {
        partial = text.subarray(0, Math.max(cut, 0))
        const lines = text
          .subarray(cut + 1)
          .toString('utf8')
          .split('\n')
          .reverse()
        for (const line of lines) {
          if (!line.includes('"turn_context"')) continue
          const entry = JSON.parse(line)
          if (entry?.type === 'turn_context') return entry.payload?.effort
        }
      }
      end = start
    }
    return undefined
  } finally {
    closeSync(fd)
  }
}

/** @param {Record<string, string | undefined>} env */
const codexHome = (env) => env.CODEX_HOME || join(env.HOME || homedir(), '.codex')

/**
 * The reasoning effort the running Codex session's latest turn runs at, or null when unknown. Codex
 * exports `CODEX_THREAD_ID` to the commands it runs and records each turn's effort, however it was
 * set (config, profile, `-c model_reasoning_effort`, `/model`), in that thread's rollout under
 * `$CODEX_HOME/sessions`.
 * @param {Record<string, string | undefined>} env
 * @returns {string | null}
 */
export function codexSessionEffort(env) {
  const thread = env.CODEX_THREAD_ID
  if (!thread) return null
  const sessions = join(codexHome(env), 'sessions')
  try {
    const name = readdirSync(sessions, { recursive: true, encoding: 'utf8' }).find((file) =>
      file.endsWith(`-${thread}.jsonl`),
    )
    if (!name) return null
    const effort = lastTurnEffort(join(sessions, name))
    return typeof effort === 'string' && /^[a-z]+$/.test(effort) ? effort : null
  } catch {
    return null
  }
}

/**
 * Whether a Codex config the session may load sets `key` on any uncommented line: the user config
 * in `$CODEX_HOME` or a project `.codex/config.toml` in `cwd` or above. A `-c` override on the
 * session's command line is not visible here.
 * @param {string} key
 * @param {{ env: Record<string, string | undefined>, cwd: string }} options
 */
function codexConfigSets(key, { env, cwd }) {
  const files = [join(codexHome(env), 'config.toml')]
  for (let dir = cwd; ; dir = dirname(dir)) {
    files.push(join(dir, '.codex', 'config.toml'))
    if (dirname(dir) === dir) break
  }
  const line = new RegExp(`^[^#\\n]*\\b${key}\\b`, 'm')
  return files.some((file) => {
    try {
      return line.test(readFileSync(file, 'utf8'))
    } catch {
      return false
    }
  })
}

/**
 * What a Codex `spawn_agent` naming no model or no `reasoning_effort` runs on: the session's model
 * and its effort (`codexSessionEffort`), unless a config sets `default_subagent_model` or
 * `default_subagent_reasoning_effort`, which then decide instead and are treated as unknown. A
 * `fork_turns: "none"` dispatch inherits them too (observed on codex-cli 0.167.2).
 * @param {{ env?: Record<string, string | undefined>, cwd?: string }} [options]
 * @returns {{ inheritsModel: boolean, selfEffort: string | null }}
 */
export function codexSubagentDefaults({ env = process.env, cwd = process.cwd() } = {}) {
  const context = { env, cwd }
  return {
    inheritsModel: !codexConfigSets('default_subagent_model', context),
    selfEffort: codexConfigSets('default_subagent_reasoning_effort', context)
      ? null
      : codexSessionEffort(env),
  }
}

/**
 * Whether two dispatch specs run the same model at the same effort. On Claude the family alias of
 * `self` (what a judgement role names when unconfigured) is the session's own model. On Codex a
 * dispatch naming no effort runs at `selfEffort` (`codexSubagentDefaults`). An unknown model or
 * effort (null) matches only another dispatch that leaves it unnamed.
 * @param {{ model: string | null, effort: string | null }} a
 * @param {{ model: string | null, effort: string | null }} b
 * @param {{ agent: ModelAgent, self: string, inheritsModel?: boolean, selfEffort?: string | null, env?: Record<string, string | undefined> }} context
 * @returns {boolean}
 */
export function sameDispatch(a, b, { agent, self, inheritsModel, selfEffort = null, env }) {
  /** @param {string | null} model */
  const identity = (model) => {
    const runs = runsOn({ model, agent, self, inheritsModel, env })
    return agent === 'claude' && runs === claudeFamily(self) ? self : runs
  }
  /** @param {string | null} effort */
  const runsAt = (effort) => (agent === 'codex' ? (effort ?? selfEffort) : effort)
  return identity(a.model) === identity(b.model) && runsAt(a.effort) === runsAt(b.effort)
}

/**
 * @param {unknown} value
 * @param {((chunk: string) => unknown) | undefined} stderr
 * @returns {readonly string[]}
 */
function poolRoles(value, stderr = (chunk) => process.stderr.write(chunk)) {
  const { roles, warning } = resolveSubagentPoolRoles(value)
  if (warning) stderr(`skill-models: ${warning}\n`)
  return roles
}

/**
 * The model and effort a subagent dispatch for `role` names; null means omit that field. The model
 * is the configured one, else the role default, else `self` for a judgement role. On Claude, a
 * model taken from `self` is named by its family alias (the Agent tool takes `opus`, not an id),
 * and the effort follows the family of the model the subagent will run: the named one, else
 * `CLAUDE_CODE_SUBAGENT_MODEL`, else `self`. With a vendor subagent pool active, an unconfigured
 * non-judgement role in `subagentPoolRoles` names no model, so it runs on the vendor in place of
 * its default. With an Anthropic subagent pool under a vendor main pool, `sonnet` is an alias for
 * the vendor's model, so every unconfigured non-judgement role names no model and runs on the
 * subagent pool's Claude model. `effort` overrides the table on Claude and is passed
 * through on Codex, whose `spawn_agent` takes a `reasoning_effort`; Codex otherwise names none.
 * Every Codex dispatch also names `forkTurns: "none"` (`spawn_agent`'s `fork_turns`): its default
 * forks the parent's whole history into the subagent, so the subagent would not start fresh.
 * @param {{
 *   role: string,
 *   agent: ModelAgent,
 *   self: string,
 *   effort?: string,
 *   root?: string,
 *   env?: Record<string, string | undefined>,
 *   cwd?: string,
 *   stderr?: (chunk: string) => unknown,
 * }} options
 * @returns {{ model: string | null, effort: string | null, forkTurns?: 'none' }}
 */
export function resolveDispatch({ role, agent, self, effort, root, env, cwd, stderr }) {
  const options = { role, agent, root, env, cwd, stderr }
  const blocks = loadBlocksOrWarn(options)
  const configured = configuredModel(blocks.models, options)
  const builtIn = defaultRoleModel(role, agent)
  const fromSelf = configured === null && builtIn === null && JUDGEMENT_ROLES.has(role)
  if (agent === 'codex') {
    return {
      model: configured ?? (fromSelf ? self : null),
      effort: effort ?? null,
      forkTurns: 'none',
    }
  }
  if (agent !== 'claude') return { model: configured ?? (fromSelf ? self : null), effort: null }
  const vars = env ?? process.env
  const pooled = () => {
    if (JUDGEMENT_ROLES.has(role) || !vars.CLAUDE_CODE_SUBAGENT_MODEL) return false
    return isVendorSubagentModel(vars.CLAUDE_CODE_SUBAGENT_MODEL)
      ? poolRoles(blocks.subagentPoolRoles, options.stderr).includes(role)
      : isVendorSubagentModel(vars.ANTHROPIC_DEFAULT_SONNET_MODEL)
  }
  const model = fromSelf
    ? (claudeFamily(self) ?? self)
    : (configured ?? (pooled() ? null : builtIn))
  const family = claudeFamily(runsOn({ model, agent, self, env }))
  const effortFor = /** @type {Record<string, string>} */ (CLAUDE_EFFORT_BY_FAMILY)
  const roleEffort = /** @type {Record<string, string>} */ (CLAUDE_ROLE_EFFORT)[role]
  return { model, effort: effort ?? roleEffort ?? (family ? (effortFor[family] ?? null) : null) }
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

  /** @type {{ values: { role?: string, agent?: string, root?: string, self?: string }, positionals: string[] }} */
  let parsed
  try {
    parsed = parseArgs({
      args: argv,
      options: {
        role: { type: 'string' },
        agent: { type: 'string' },
        root: { type: 'string' },
        self: { type: 'string' },
      },
      allowPositionals: true,
      strict: true,
    })
  } catch (error) {
    return usage(error instanceof Error ? error.message : String(error))
  }
  const [cmd, ...extra] = parsed.positionals
  if ((cmd !== 'resolve' && cmd !== 'dispatch') || extra.length > 0) {
    return usage('expected subcommand "resolve" or "dispatch"')
  }
  const { role, agent, root, self } = parsed.values
  if (role === undefined || !MODEL_ROLES.includes(role)) {
    return usage(`--role must be one of ${MODEL_ROLES.join(', ')}`)
  }
  if (agent === undefined || !MODEL_AGENTS.includes(/** @type {ModelAgent} */ (agent))) {
    return usage(`--agent must be one of ${MODEL_AGENTS.join(', ')}`)
  }
  const options = {
    role,
    agent: /** @type {ModelAgent} */ (agent),
    root,
    env: deps.env,
    cwd: deps.cwd,
    stderr,
  }

  if (cmd === 'dispatch') {
    if (self === undefined || !isModelName(self)) {
      return usage('dispatch needs --self <your model>, one model name such as opus or gpt-5.5')
    }
    stdout(`${JSON.stringify(resolveDispatch({ ...options, self }))}\n`)
    return 0
  }
  if (self !== undefined) return usage('--self applies to dispatch only')
  const chosen = resolveConfiguredModel(options)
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
