// Finds build caches that outlive their use: Go and golangci-lint caches that a session pointed
// into a temp directory, and framework caches left in checkouts that are otherwise still in use.

import { execFileSync } from 'node:child_process'
import * as fs from 'node:fs'
import { basename, dirname, join, sep } from 'node:path'

import { GOLANGCI_CACHE_SIGNATURE, GO_CACHE_SIGNATURE } from './clean-go-build-cache.mjs'
import { lsofPaths, lstat, procCwds, readdir } from './disk-fs-lib.mjs'
import { discoverRepos, ignoredPaths, listWorktrees } from './worktree-reaper.mjs'

const DAY = 24 * 60 * 60 * 1000
const SIGNATURES = [GO_CACHE_SIGNATURE, GOLANGCI_CACHE_SIGNATURE]
// Next renames its process to `next-server (v…)`; the others keep their command line.
const FRAMEWORK_SERVER =
  /(?:^|[\s/])(?:next-server\b|(?:next|gatsby)\s+(?:start|dev|serve|develop)\b)/
const GATSBY_CONFIGS = ['js', 'cjs', 'mjs', 'ts'].map((type) => `gatsby-config.${type}`)

function realpath(path) {
  try {
    // The native call also gives the case on disk, which is how lsof names a folder on macOS.
    return fs.realpathSync.native(path)
  } catch {
    return null
  }
}

function cacheSignature(dir) {
  const readme = join(dir, 'README')
  if (!lstat(fs, readme)?.isFile()) return null
  const first = fs.readFileSync(readme, 'utf8').split('\n', 1)[0]
  return SIGNATURES.find((signature) => signature === first) ?? null
}

/**
 * Go and golangci-lint caches one or two folders below the roots that this user owns, except those
 * in `exclude`, which have caps of their own. Symlinks are never followed.
 * @param {string[]} roots
 * @param {{ exclude?: string[], uid?: number }} [options]
 * @returns {Array<{ dir: string, signature: string }>}
 */
export function tempGoCaches(roots, { exclude = [], uid = process.getuid?.() } = {}) {
  const excluded = new Set(exclude.map(realpath))
  const found = []
  const visit = (dir, depth) => {
    try {
      const stat = lstat(fs, dir)
      if (!stat?.isDirectory() || (uid !== undefined && stat.uid !== uid)) return
      const signature = cacheSignature(dir)
      if (signature) {
        if (!excluded.has(dir)) found.push({ dir, signature })
      } else if (depth < 2) {
        for (const name of readdir(fs, dir)) visit(join(dir, name), depth + 1)
      }
    } catch {
      // A folder that vanished or cannot be read is left alone.
    }
  }
  for (const root of new Set(roots.map(realpath))) {
    if (root === null) continue
    for (const name of readdir(fs, root)) visit(join(root, name), 1)
  }
  return found
}

/** A repository's main checkout and its linked worktrees. */
function checkoutsOf(commonDir) {
  const main = basename(commonDir) === '.git' ? [dirname(commonDir)] : []
  try {
    const linked = listWorktrees(commonDir).filter((worktree) => !worktree.prunable)
    return [...main, ...linked.map((worktree) => worktree.path ?? '')]
  } catch {
    return main
  }
}

function isProject(dir) {
  try {
    return ['package.json', '.git'].some((name) => lstat(fs, join(dir, name)))
  } catch {
    return false
  }
}

/** A bare `.cache` can hold anything, so only one beside a Gatsby config is known to be a build's. */
function isFrameworkCache(path) {
  const name = basename(path)
  if (name === '.next') return true
  return (
    name === '.cache' &&
    GATSBY_CONFIGS.some((config) => lstat(fs, join(dirname(path), config))?.isFile())
  )
}

/** Builds write a cache's top level, so the folder and its children date the last one. */
function lastBuildMs(dir) {
  return readdir(fs, dir)
    .map((name) => lstat(fs, join(dir, name))?.mtimeMs ?? 0)
    .reduce((latest, ms) => Math.max(latest, ms), lstat(fs, dir)?.mtimeMs ?? Infinity)
}

/**
 * Where processes are working: all of them, and those serving or building with a framework. Null
 * when lsof or ps cannot say, or when a server's folder is unknown or no project: a service manager
 * starts one in `/`, and nothing then tells which build it reads.
 * @typedef {{ cwds: string[], servers: string[] }} Usage
 * @returns {Usage | null}
 */
export function frameworkUsage({ exec = execFileSync, proc = procCwds } = {}) {
  const output = (command, args) => {
    try {
      return String(
        exec(command, args, {
          encoding: 'utf8',
          stdio: ['ignore', 'pipe', 'ignore'],
          maxBuffer: 256 << 20,
        }),
      )
    } catch (error) {
      // lsof exits 1 when it cannot read some process, after printing all the ones it could.
      return String(error?.stdout ?? '')
    }
  }
  const serving = new Set()
  const processes = output('ps', ['-axww', '-o', 'pid=,args='])
  for (const line of processes.split('\n')) {
    const match = /^\s*(\d+)\s+(.*)$/.exec(line)
    if (match && FRAMEWORK_SERVER.test(match[2])) serving.add(match[1])
  }
  const byPid = proc()
  for (const block of output('lsof', ['-nP', '-d', 'cwd', '-Fpn']).split(/^p/m)) {
    const [cwd] = lsofPaths(block)
    if (cwd) byPid.set(block.split('\n', 1)[0], cwd)
  }
  if (processes === '' || byPid.size === 0) return null
  const servers = [...serving].map((pid) => byPid.get(pid))
  const located = servers.filter((cwd) => cwd !== undefined && isProject(cwd))
  return located.length < servers.length ? null : { cwds: [...byPid.values()], servers: located }
}

/**
 * Whether no build has written the framework cache at `path` for `minIdleMs` and nothing may be
 * reading it: a production server uses its build without writing it. Any process inside the project
 * counts, and above it, at the root of a monorepo, only a framework's own, since a shell there says
 * nothing.
 * @param {string} path
 * @param {{ now?: number, minIdleMs?: number, usage?: Usage | null }} [options]
 */
export function isIdleFrameworkCache(
  path,
  { now = Date.now(), minIdleMs = 14 * DAY, usage = frameworkUsage() } = {},
) {
  if (usage === null || !lstat(fs, path)?.isDirectory() || !isFrameworkCache(path)) return false
  if (now - lastBuildMs(path) < minIdleMs) return false
  // git on macOS composes the accents in a name, and lsof gives the name as it is on disk.
  const project = realpath(dirname(path))
  if (project === null) return false
  return (
    !usage.cwds.some((cwd) => cwd === project || cwd.startsWith(project + sep)) &&
    !usage.servers.some((cwd) => project.startsWith(cwd + sep))
  )
}

/**
 * Ignored `.next` and Gatsby `.cache` folders that are idle, in every checkout under the roots.
 * @param {string[]} roots
 * @param {{ now?: number, minIdleMs?: number, usage?: Usage | null }} [options]
 */
export function staleFrameworkCaches(
  roots,
  { now = Date.now(), minIdleMs = 14 * DAY, usage = frameworkUsage() } = {},
) {
  if (usage === null) return []
  const checkouts = new Set(discoverRepos(roots).flatMap(checkoutsOf).map(realpath))
  const found = []
  for (const checkout of checkouts) {
    if (checkout === null) continue
    try {
      for (const entry of ignoredPaths(checkout)) {
        if (!entry.endsWith('/')) continue
        const path = join(checkout, entry.slice(0, -1))
        if (isIdleFrameworkCache(path, { now, minIdleMs, usage })) found.push(path)
      }
    } catch {
      // A checkout git cannot read is left alone.
    }
  }
  return found
}
