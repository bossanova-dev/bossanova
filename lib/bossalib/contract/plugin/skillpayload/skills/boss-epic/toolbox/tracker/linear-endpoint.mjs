import { readFileSync } from 'node:fs'
import { findConfigFile, loadSkillConfig, trackerConfigFor } from '../skill-config.mjs'

const LINEAR_GRAPHQL_URL = 'https://api.linear.app/graphql'

/** @param {any} block a `trackerConfig.linear` block */
function refuseDeclaredApiUrl(block) {
  if (Object.hasOwn(block ?? {}, 'apiUrl'))
    throw new Error(
      'trackerConfig.linear.apiUrl is declared but LINEAR_API_ENDPOINT is empty; no request sent',
    )
}

/**
 * @param {{env?: NodeJS.ProcessEnv, cwd?: string, config?: any}} [deps] `config` when already loaded
 * @returns {string} `LINEAR_API_ENDPOINT`, or Linear's own URL
 */
export function linearEndpoint({ env = process.env, cwd, config } = {}) {
  if (env.LINEAR_API_ENDPOINT) return env.LINEAR_API_ENDPOINT
  refuseDeclaredApiUrl(trackerConfigFor(config ?? loadSkillConfig({ env, cwd }), 'linear'))
  return LINEAR_GRAPHQL_URL
}

/** @param {string} file */
function readLinearBlock(file) {
  try {
    return JSON.parse(readFileSync(file, 'utf8'))?.trackerConfig?.linear
  } catch {
    return undefined
  }
}

/**
 * The URL for a request whose caller names none. Throws when the nearest `.boss-skills.json`
 * declares `apiUrl` and the variable is empty. Reads only that key, so a missing or malformed file
 * declares nothing (as in bossd) and a config the full loader rejects does not stop the request.
 *
 * @param {{env?: NodeJS.ProcessEnv, cwd?: string}} [deps]
 * @returns {string}
 */
export function defaultLinearEndpoint({ env = process.env, cwd = process.cwd() } = {}) {
  if (env.LINEAR_API_ENDPOINT) return env.LINEAR_API_ENDPOINT
  const file = findConfigFile(cwd)
  if (file) refuseDeclaredApiUrl(readLinearBlock(file))
  return LINEAR_GRAPHQL_URL
}
