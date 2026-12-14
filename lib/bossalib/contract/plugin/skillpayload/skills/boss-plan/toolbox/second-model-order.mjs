/** @typedef {'codex' | 'claude' | 'antigravity'} SecondModelAgent */

/** @type {readonly SecondModelAgent[]} */
export const SECOND_MODEL_AGENTS = Object.freeze(['codex', 'claude', 'antigravity'])

/** @type {readonly SecondModelAgent[]} */
export const DEFAULT_SECOND_MODEL_ORDER = Object.freeze(['codex', 'claude', 'antigravity'])

/**
 * @param {unknown[]} list
 * @returns {{ value: boolean | SecondModelAgent[], warning: string | null }}
 */
function normalizeAgentList(list) {
  if (list.length === 0) {
    return {
      value: true,
      warning: 'review.secondModel must not be an empty list; using true',
    }
  }
  /** @type {Set<SecondModelAgent>} */
  const seen = new Set()
  /** @type {SecondModelAgent[]} */
  const normalized = []
  for (const entry of list) {
    if (typeof entry !== 'string') {
      return {
        value: true,
        warning: `review.secondModel entries must be strings (got ${typeof entry}); using true`,
      }
    }
    const agent = /** @type {SecondModelAgent} */ (entry)
    if (!SECOND_MODEL_AGENTS.includes(agent)) {
      return {
        value: true,
        warning: `review.secondModel contains unknown agent "${entry}" (expected ${SECOND_MODEL_AGENTS.join(', ')}); using true`,
      }
    }
    if (seen.has(agent)) {
      return {
        value: true,
        warning: `review.secondModel contains duplicate agent "${entry}"; using true`,
      }
    }
    seen.add(agent)
    normalized.push(agent)
  }
  return { value: normalized, warning: null }
}

/**
 * Normalize a `review.secondModel` config setting.
 * Accepts `true`, `false`, or a non-empty array of distinct known agents.
 * Anything else returns `{ value: true, warning }` describing the problem.
 *
 * @param {unknown} value
 * @returns {{ value: boolean | SecondModelAgent[], warning: string | null }}
 */
export function normalizeSecondModelSetting(value) {
  if (typeof value === 'boolean') return { value, warning: null }
  if (Array.isArray(value)) return normalizeAgentList(value)
  return {
    value: true,
    warning:
      'review.secondModel must be true, false, or a non-empty list of agent names; using true',
  }
}

/**
 * Return the ordered second-model candidates for a review run, excluding `self`.
 *
 * @param {{ review?: { secondModel?: unknown } } | null | undefined} config
 * @param {string | null | undefined} self
 * @returns {SecondModelAgent[]}
 */
export function secondModelCandidates(config, self) {
  const setting = config?.review?.secondModel
  if (setting === false) return []
  /** @type {readonly SecondModelAgent[]} */
  let order = DEFAULT_SECOND_MODEL_ORDER
  if (setting !== undefined && setting !== true) {
    const normalized = normalizeSecondModelSetting(setting)
    if (normalized.warning === null && Array.isArray(normalized.value)) {
      order = normalized.value
    }
  }
  return order.filter((agent) => agent !== self)
}
