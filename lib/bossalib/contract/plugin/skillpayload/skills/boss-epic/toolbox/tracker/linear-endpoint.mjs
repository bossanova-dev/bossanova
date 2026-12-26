import { loadSkillConfig, trackerConfigFor } from '../skill-config.mjs'

/**
 * @param {{env?: NodeJS.ProcessEnv, cwd?: string, config?: any}} [deps] `config` when already loaded
 * @returns {string | undefined} `LINEAR_API_ENDPOINT`, or undefined for the default endpoint
 */
export function linearEndpoint({ env = process.env, cwd, config } = {}) {
  if (env.LINEAR_API_ENDPOINT) return env.LINEAR_API_ENDPOINT
  const declared = trackerConfigFor(config ?? loadSkillConfig({ env, cwd }), 'linear')
  if (Object.hasOwn(declared ?? {}, 'apiUrl'))
    throw new Error(
      'trackerConfig.linear.apiUrl is declared but LINEAR_API_ENDPOINT is empty; no request sent',
    )
  return undefined
}
