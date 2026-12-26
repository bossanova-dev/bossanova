// skills-toolbox/tracker/adapter.mjs
// The Linear-bound face of the tracker-adapter seam shared by the boss-plan /
// boss-build / boss-epic skills. The tracker-AGNOSTIC contract — typedefs,
// TRACKER_CAPABILITIES, OPTIONAL_TRACKER_CAPABILITIES, OPTIONAL_TRACKER_OPERATIONS,
// TRACKER_STATE_ROLES, REQUIRED_TRACKER_OPERATIONS, assertConforms, and the
// registry-parameterized resolver — lives in ./adapter-core.mjs, which imports
// nothing. This module adds exactly one thing on top: the BUILDERS registry that
// binds "linear" to the reference implementation.
//
// Everything the core exports is re-exported here, so this remains the module every
// existing consumer imports from. Import ./adapter-core.mjs directly only when you
// want the contract WITHOUT the Linear implementation and its transitive helpers
// (linear-gate-lib, linear-deps-lib, linear-claim, bs-epic-lib, dag-scheduler,
// skill-config) — writing a non-Linear adapter, vendoring the interface into a repo
// with a different tracker, or reading the manifests in a lint gate.
// node builtins only (the cron worktree is dependency-free — mirrors
// linear-gate-lib.mjs).

import { createGithubAdapter } from './github.mjs'
import { loadSkillConfig, adapterFor } from '../skill-config.mjs'
import { createLinearAdapter } from './linear.mjs'
import { linearEndpoint } from './linear-endpoint.mjs'
import { createRoutedLinearAdapter } from './linear-routed.mjs'
import { teamsCredentialGap } from './linear-team-scope.mjs'
import { linearTeamEntries } from './linear-teams.mjs'
import { resolveTrackerAdapter as resolveFromBuilders } from './adapter-core.mjs'

export {
  TRACKER_CAPABILITIES,
  OPTIONAL_TRACKER_CAPABILITIES,
  OPTIONAL_TRACKER_OPERATIONS,
  TRACKER_STATE_ROLES,
  REQUIRED_TRACKER_OPERATIONS,
  assertConforms,
} from './adapter-core.mjs'

/** @typedef {import('./adapter-core.mjs').TrackerAdapter} TrackerAdapter */
/** @typedef {import('./adapter-core.mjs').TrackerOperation} TrackerOperation */

/**
 * Read the argument names declared by an operation summary's leading
 * `{arg, other=default}` block.
 * @param {TrackerOperation} operation
 * @returns {Set<string>}
 */
export function declaredOperationArgKeys(operation) {
  const match =
    typeof operation?.summary === 'string' ? operation.summary.match(/^\{([^}]*)\}/) : null
  return new Set(
    (match?.[1] ?? '')
      .split(',')
      .map((part) => part.trim().split(/[=:(]/)[0].trim())
      .filter(Boolean),
  )
}

/**
 * Assert that an emitted write-plan entry can be replayed against a tracker
 * adapter operation contract.
 * @param {{op?: string, args?: object, runtimeArgs?: unknown}} entry
 * @param {{operationMap?: Record<string, TrackerOperation>}} adapter
 * @param {{nonAdapterOps?: string[], deliberatelyOmitted?: Record<string, string[]|Set<string>>}} [options]
 */
export function assertWritePlanEntryExecutable(entry, adapter, options = {}) {
  const operationMap = adapter?.operationMap ?? {}
  const nonAdapterOps = new Set(options.nonAdapterOps ?? [])
  for (const op of nonAdapterOps) {
    if (op in operationMap) throw new Error(`${op} is now an adapter operation — re-partition`)
  }

  const op = entry?.op
  if (nonAdapterOps.has(op)) return

  const operation = operationMap[op]
  if (!operation) throw new Error(`${op}: not a tracker adapter operation`)

  const args = entry?.args
  const emittedArgs = args && typeof args === 'object' && !Array.isArray(args) ? args : {}
  if (!Array.isArray(entry?.runtimeArgs))
    throw new Error(`${op}: runtimeArgs must always be present`)

  const declared = declaredOperationArgKeys(operation)
  if (declared.size === 0) throw new Error(`${op}: could not read declared args from its summary`)

  const omitted = new Set(options.deliberatelyOmitted?.[op] ?? [])
  for (const key of Object.keys(emittedArgs)) {
    if (omitted.has(key)) {
      throw new Error(`${op}: "${key}" is pinned as deliberately omitted but is emitted`)
    }
    if (!declared.has(key)) {
      throw new Error(
        `${op}: emits "${key}", which its adapter summary does not declare (${[...declared].join(', ')})`,
      )
    }
  }
  for (const key of entry.runtimeArgs) {
    if (!declared.has(key)) throw new Error(`${op}: runtimeArg "${key}" is not a declared argument`)
  }

  const covered = new Set([...Object.keys(emittedArgs), ...entry.runtimeArgs])
  for (const key of declared) {
    if (omitted.has(key)) continue
    if (!covered.has(key)) {
      throw new Error(
        `${op}: declared argument "${key}" is neither emitted nor listed in runtimeArgs`,
      )
    }
  }
}

// Keep each builder and its credential requirement in the same registration.
const TRACKERS = {
  github: {
    build: ({ env }) => createGithubAdapter({ env }),
    credentialGap: (_env, _config) => null,
  },
  linear: {
    build: ({ env, fetchImpl, bindTeam }) => {
      const config = loadSkillConfig({ env, bindTeam })
      if (linearTeamEntries(config).length)
        return createRoutedLinearAdapter({ config, env, fetchImpl })
      return createLinearAdapter({
        apiKey: env.LINEAR_API_KEY,
        fetchImpl,
        endpoint: linearEndpoint({ env, config }),
        env,
        config,
      })
    },
    credentialGap: (env, config) => {
      const gap = teamsCredentialGap(config, env)
      if (gap !== undefined) return gap
      return typeof env.LINEAR_API_KEY === 'string' && env.LINEAR_API_KEY.trim() !== ''
        ? null
        : 'LINEAR_API_KEY is not set'
    },
  },
}
/**
 * Resolve the tracker name without constructing an authenticated adapter.
 * `env.TRACKER` wins; otherwise the loaded config (which carries the detected
 * tracker) supplies it, with `'linear'` as the final fallback.
 * @param {{env?: NodeJS.ProcessEnv, config?: ReturnType<typeof loadSkillConfig>, cwd?: string, home?: string, bindTeam?: boolean}} [options]
 */
export function configuredTrackerName({ env = process.env, config, cwd, home, bindTeam } = {}) {
  return (
    env.TRACKER ??
    adapterFor(
      config ??
        loadSkillConfig({
          env,
          bindTeam,
          ...(cwd !== undefined ? { cwd } : {}),
          ...(home !== undefined ? { home } : {}),
        }),
      'tracker',
    ) ??
    'linear'
  )
}

/**
 * A GitHub login is exercised by the first tracker read, rather than an env key. Pass the loaded
 * config: when it lists several Linear teams, each has its own key variable.
 * @param {{tracker: string, env: NodeJS.ProcessEnv, config?: object}} options
 */
export function trackerCredentialGap({ tracker, env, config }) {
  if (!Object.hasOwn(TRACKERS, tracker)) return `unknown tracker: ${tracker}`
  return TRACKERS[tracker].credentialGap(env, config)
}

/**
 * Resolve the configured tracker adapter. `env.TRACKER` selects the adapter
 * (default "linear"); unknown values throw. This is the single pluggable
 * choke point — new trackers register a builder and credential requirement in TRACKERS above.
 *
 * Signature-compatible with every existing call site: one optional options object,
 * synchronous return. The unknown-tracker / empty-TRACKER rules live in the core. `bindTeam: false`
 * ignores the run's Linear team, for a scan of every team.
 * @param {{env?: object, fetchImpl?: typeof fetch, bindTeam?: boolean}} [opts]
 * @returns {TrackerAdapter}
 */
export function resolveTrackerAdapter({ env = process.env, fetchImpl = fetch, bindTeam } = {}) {
  const tracker = configuredTrackerName({ env, bindTeam })
  const builders = Object.fromEntries(
    Object.entries(TRACKERS).map(([name, { build }]) => [
      name,
      (options) => build({ ...options, bindTeam }),
    ]),
  )
  return resolveFromBuilders({ builders, env: { ...env, TRACKER: tracker }, fetchImpl })
}
