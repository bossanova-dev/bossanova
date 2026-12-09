// Which paths a repo declares generated, read from one commit's .boss-skills.json.
//
// `verifyDefaults.generatedPaths` names files a rebase may regenerate without anyone re-reading
// them, and `verifyDefaults.generatedChecks` names the CI checks that prove them regenerated from
// source. Globs with no check named prove nothing, so `generatedPathMatchers` returns [] for them,
// as in verify's approval carry. The config comes from a commit (the base the head sits on), never
// the working tree, so a branch cannot widen the set for its own rebase.

import { CONFIG_FILENAME, globToRegExp } from './skill-config.mjs'

const strings = (value) =>
  Array.isArray(value) ? value.filter((item) => typeof item === 'string' && item.trim()) : []

/**
 * The generated-path matchers `rev` declares and whether `verifyDefaults.generatedChecks` names at
 * least one proving check, or `{matchers: [], proven: false}` when the config cannot be read.
 * `read(command, args)` answers `{ok, output}`.
 * @param {(command: string, args: string[]) => {ok?: boolean, output?: unknown}} read
 * @param {string} rev
 * @returns {{matchers: RegExp[], proven: boolean}}
 */
export function declaredGeneratedPaths(read, rev) {
  const shown = read('git', ['show', `${rev}:${CONFIG_FILENAME}`])
  if (!shown.ok || typeof shown.output !== 'string') return { matchers: [], proven: false }
  let config
  try {
    config = JSON.parse(shown.output)
  } catch {
    return { matchers: [], proven: false }
  }
  const defaults = config?.verifyDefaults
  return {
    matchers: strings(defaults?.generatedPaths).map(globToRegExp),
    proven: strings(defaults?.generatedChecks).length > 0,
  }
}

/**
 * The generated-path matchers `rev` declares, or [] when it declares none, names no proving check,
 * or its config cannot be read. `read(command, args)` answers `{ok, output}`.
 * @param {(command: string, args: string[]) => {ok?: boolean, output?: unknown}} read
 * @param {string} rev
 * @returns {RegExp[]}
 */
export function generatedPathMatchers(read, rev) {
  const { matchers, proven } = declaredGeneratedPaths(read, rev)
  return proven ? matchers : []
}

/** @param {RegExp[]} matchers @param {string} path */
export const isGenerated = (matchers, path) => matchers.some((re) => re.test(path))
