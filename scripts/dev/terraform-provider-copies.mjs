// Finds Terraform provider binaries that each checkout copied for itself instead of linking.

import * as fs from 'node:fs'
import { join } from 'node:path'

import { lstat, readText, readdir } from './disk-fs-lib.mjs'

const TERRAFORM_SKIP = new Set(['node_modules', '.git', 'vendor'])

function holdsRegularFile(dir, fsImpl) {
  for (const name of readdir(fsImpl, dir)) {
    const stat = lstat(fsImpl, join(dir, name))
    if (stat?.isFile() || (stat?.isDirectory() && holdsRegularFile(join(dir, name), fsImpl))) {
      return true
    }
  }
  return false
}

/** TF_DATA_DIR renames `.terraform`, so a hidden folder laid out like one counts too. */
function isTerraformDataDir(name, providers, fsImpl) {
  return (
    name.startsWith('.') &&
    readdir(fsImpl, providers).some((host) =>
      /^registry\.(terraform\.io|opentofu\.org)$/.test(host),
    )
  )
}

/**
 * `.terraform/providers` folders under the roots that hold their own copies of provider binaries
 * instead of links into a shared plugin cache. `terraform init` restores them, and the rest of
 * `.terraform` (the selected workspace, backend settings and modules) is left alone.
 */
export function copiedTerraformProviders(roots, { maxDepth = 6, fsImpl = fs } = {}) {
  const found = []
  const walk = (dir, depth) => {
    for (const name of readdir(fsImpl, dir)) {
      const path = join(dir, name)
      if (TERRAFORM_SKIP.has(name) || name.startsWith('bazel-')) continue
      if (!lstat(fsImpl, path)?.isDirectory()) continue
      const providers = join(path, 'providers')
      if (name === '.terraform' || isTerraformDataDir(name, providers, fsImpl)) {
        if (holdsRegularFile(providers, fsImpl)) found.push(providers)
      } else if (depth < maxDepth) walk(path, depth + 1)
    }
  }
  for (const root of roots) walk(root, 1)
  return found
}

export function terraformCacheConfigured(env, home) {
  if (env.TF_PLUGIN_CACHE_DIR) return true
  return /^\s*plugin_cache_dir\s*=/m.test(
    readText(fs, env.TF_CLI_CONFIG_FILE || join(home, '.terraformrc')),
  )
}
