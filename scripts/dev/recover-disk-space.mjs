#!/usr/bin/env node

// Reclaims disk from build and test leftovers that pile up on any developer machine. Each step
// finds its own target and skips cleanly when the tool or directory is absent, so one command is
// safe on hosts with different layouts. A step only removes what it can prove is regenerable:
// - linked git worktrees that are clean, idle for RECOVER_WORKTREE_IDLE_DAYS (7), and not in use
//   by a process, a running Bazel server or a live boss session, with their Bazel output bases
//   (worktree-reaper.mjs; branches are kept, so committed work survives). After
//   RECOVER_WORKTREE_SALVAGE_DAYS (30) idle, uncommitted work and loose commits no longer hold a
//   worktree: they are saved to ~/.cache/bossanova/reaped first. Landed Claude Code agent
//   worktrees go sooner, within the grace period (agent-worktree-reaper.mjs, run by disk-guard);
// - Bazel output bases whose workspace no longer exists (deleted worktrees), unless their server
//   is still alive;
// - golangci-lint cache entries unused for an hour, down to GOLANGCI_CACHE_MAX_GIB (8 GiB): with
//   many worktrees nearly all of it is under a day old, so the Go cache's one-day floor frees nothing;
// - Go build cache entries unused for two hours, down to GO_CACHE_MAX_GIB (20 GiB), and the whole
//   Go module cache once it passes GO_MODCACHE_MAX_GIB (20 GiB);
// - bossd logs, Maestro test output and salvaged worktree changes past their LOG_RETENTION;
// - `.terraform/providers` folders holding their own provider copies (`terraform init` relinks
//   them; it says so once when no shared plugin cache is configured);
// - Playwright and puppeteer browsers beyond the newest two of each, and Xcode DerivedData no
//   build has touched for two weeks;
// - os.mkdtemp / os.MkdirTemp-shaped directories in the temp roots that this user owns and that
//   nothing has touched for three days;
// - package-manager caches (npm, yarn, pnpm, uv, bun, and brew's old versions and downloads)
//   through each manager's own clean command, plus the npx cache npm's command leaves behind;
// - simulator devices whose runtime is gone (`xcrun simctl delete unavailable`).
// It also reports when swap is holding a large share of the disk, which no cleanup can reclaim.
// `--dry-run` lists what each step would remove and runs nothing.

import { execFileSync } from 'node:child_process'
import * as fs from 'node:fs'
import { homedir, platform, tmpdir, userInfo } from 'node:os'
import { isAbsolute, join } from 'node:path'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { golangciAdmissionConfig } from '../test-infra/golangci-admission.mjs'
import { GOLANGCI_CACHE_SIGNATURE, GiB, evictGoCache, formatGiB } from './clean-go-build-cache.mjs'
import { defaultWorktreeRoots, reapWorktrees } from './worktree-reaper.mjs'

const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR
// Go refreshes an entry's mtime only once it is about an hour old, so a younger floor can trim
// entries a running build has just used.
const GO_CACHE_MIN_AGE_MS = 2 * HOUR
const OUTPUT_BASE = /^[0-9a-f]{32}$/
// os.mkdtemp appends six alphanumerics to its prefix; Go's os.MkdirTemp appends a decimal run.
export const TEMP_NAMES = [/^[A-Za-z][\w.-]*-[A-Za-z0-9]{6}$/, /^[A-Za-z][\w.-]*?\d{6,10}$/]
const BROWSER_BUILD = /^(.+)-(\d+(?:\.\d+)+)$/
const SWAP_REPORT_BYTES = 8 * GiB

function lstat(fsImpl, path) {
  try {
    return fsImpl.lstatSync(path)
  } catch (error) {
    if (error.code === 'ENOENT' || error.code === 'ENOTDIR') return null
    throw error
  }
}

function readdir(fsImpl, path) {
  try {
    return fsImpl.readdirSync(path)
  } catch (error) {
    if (['ENOENT', 'ENOTDIR', 'EACCES', 'EPERM'].includes(error.code)) return []
    throw error
  }
}

function readText(fsImpl, path) {
  try {
    return fsImpl.readFileSync(path, 'utf8').trim()
  } catch (error) {
    if (['ENOENT', 'ENOTDIR', 'EACCES', 'EPERM'].includes(error.code)) return ''
    throw error
  }
}

function pidAlive(pid) {
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    return error.code === 'EPERM'
  }
}

/** Every Bazel output user root this host could be using, whichever OS defaults apply. */
/** @param {{ env?: NodeJS.ProcessEnv, home?: string, user?: string }} [options] */
export function bazelOutputUserRoots({ env = process.env, home = homedir(), user } = {}) {
  const name = `_bazel_${user ?? userInfo().username}`
  const roots = [
    env.BAZEL_OUTPUT_USER_ROOT,
    join('/private/var/tmp', name),
    join(home, '.cache', 'bazel', name),
    env.XDG_CACHE_HOME && join(env.XDG_CACHE_HOME, 'bazel', name),
  ]
  return [...new Set(roots.filter(Boolean))]
}

/** This user's output bases in root, with the workspace each was built from and its server pid. */
export function readOutputBases(
  root,
  { fsImpl = fs, isAlive = pidAlive, uid = process.getuid?.() } = {},
) {
  const bases = []
  for (const name of readdir(fsImpl, root)) {
    if (!OUTPUT_BASE.test(name)) continue
    const path = join(root, name)
    const stat = lstat(fsImpl, path)
    if (!stat?.isDirectory() || (uid !== undefined && stat.uid !== uid)) continue
    const workspace = readText(fsImpl, join(path, 'DO_NOT_BUILD_HERE'))
    if (!isAbsolute(workspace)) continue
    const pid = Number(readText(fsImpl, join(path, 'server', 'server.pid.txt')))
    const alive = Number.isInteger(pid) && pid > 0 && isAlive(pid)
    bases.push({ path, workspace, pid, alive })
  }
  return bases
}

/** Output bases whose DO_NOT_BUILD_HERE workspace is gone; ones with a live server are busy. */
export function findOrphanOutputBases(root, options = {}) {
  const orphans = []
  const busy = []
  for (const { path, workspace, pid, alive } of readOutputBases(root, options)) {
    if (lstat(options.fsImpl ?? fs, workspace)) continue
    if (alive) busy.push({ path, workspace, pid })
    else orphans.push({ path, workspace })
  }
  return { orphans, busy }
}

/** Remove a tree whose directories Bazel left read-only, never following a symlink out of it. */
export function removeTree(path, fsImpl = fs) {
  try {
    fsImpl.rmSync(path, { recursive: true, force: true, maxRetries: 3 })
    return
  } catch (error) {
    // macOS reports a read-only subdirectory as ENOTEMPTY rather than EACCES.
    if (!['EACCES', 'EPERM', 'ENOTEMPTY'].includes(error.code)) throw error
  }
  const stack = [path]
  while (stack.length > 0) {
    const dir = stack.pop()
    const stat = lstat(fsImpl, dir)
    if (!stat?.isDirectory()) continue
    fsImpl.chmodSync(dir, stat.mode | 0o700)
    for (const name of readdir(fsImpl, dir)) stack.push(join(dir, name))
  }
  fsImpl.rmSync(path, { recursive: true, force: true, maxRetries: 3 })
}

function compareVersions(a, b) {
  const left = a.split('.').map(Number)
  const right = b.split('.').map(Number)
  for (let i = 0; i < Math.max(left.length, right.length); i++) {
    const delta = (left[i] ?? 0) - (right[i] ?? 0)
    if (delta !== 0) return delta
  }
  return 0
}

/** Puppeteer browser builds older than the newest `keep` for each browser and platform. */
export function stalePuppeteerBuilds(root, { keep = 2, fsImpl = fs } = {}) {
  const stale = []
  for (const browser of readdir(fsImpl, root)) {
    const groups = new Map()
    for (const build of readdir(fsImpl, join(root, browser))) {
      const match = BROWSER_BUILD.exec(build)
      const path = join(root, browser, build)
      if (!match || !lstat(fsImpl, path)?.isDirectory()) continue
      const builds = groups.get(match[1]) ?? []
      builds.push({ path, version: match[2] })
      groups.set(match[1], builds)
    }
    for (const builds of groups.values()) {
      builds.sort((a, b) => compareVersions(b.version, a.version))
      stale.push(...builds.slice(keep).map((build) => build.path))
    }
  }
  return stale
}

/** Temp-shaped directories this user owns that neither they nor their children touched lately. */
export function findStaleTempDirs(
  roots,
  { now = Date.now(), minAgeMs = 3 * DAY, uid = process.getuid?.(), fsImpl = fs } = {},
) {
  const cutoff = now - minAgeMs
  const seen = new Set()
  const stale = []
  for (const root of roots) {
    let real
    try {
      real = fsImpl.realpathSync(root)
    } catch {
      continue
    }
    if (seen.has(real)) continue
    seen.add(real)
    for (const name of readdir(fsImpl, real)) {
      if (!TEMP_NAMES.some((pattern) => pattern.test(name))) continue
      const path = join(real, name)
      const stat = lstat(fsImpl, path)
      if (!stat?.isDirectory() || stat.mtimeMs > cutoff) continue
      if (uid !== undefined && stat.uid !== uid) continue
      const children = readdir(fsImpl, path).map((child) => lstat(fsImpl, join(path, child)))
      if (children.every((child) => !child || child.mtimeMs <= cutoff)) stale.push(path)
    }
  }
  return stale
}

/** The cache directory golangci-lint uses on this OS, unless GOLANGCI_LINT_CACHE moves it. */
export function golangciCacheDir({ env = process.env, os = platform(), home = homedir() } = {}) {
  if (env.GOLANGCI_LINT_CACHE) return env.GOLANGCI_LINT_CACHE
  if (os === 'darwin') return join(home, 'Library', 'Caches', 'golangci-lint')
  return join(env.XDG_CACHE_HOME || join(home, '.cache'), 'golangci-lint')
}

/** Reclaim lint entries without running the other host cleanup steps. */
export function recoverGolangciCaches({
  dryRun = false,
  env = process.env,
  home = homedir(),
  os = platform(),
  write = (line) => process.stdout.write(`recover-disk-space: ${line}\n`),
} = {}) {
  const pool = join(golangciAdmissionConfig(env).dir, 'caches')
  const caches = new Set([
    golangciCacheDir({ env, os, home }),
    ...readdir(fs, pool)
      .filter((name) => /^slot-\d+$/.test(name))
      .map((name) => join(pool, name)),
  ])
  for (const lintCache of caches) {
    if (!lstat(fs, lintCache)?.isDirectory()) continue
    const capGiB = Number(env.GOLANGCI_CACHE_MAX_GIB ?? '8')
    if (!Number.isFinite(capGiB) || capGiB < 0) {
      write('golangci-lint: GOLANGCI_CACHE_MAX_GIB must be a non-negative number; skipping')
    } else if (dryRun) {
      write(
        `golangci-lint: would evict ${lintCache} entries unused for an hour down to ${capGiB} GiB`,
      )
    } else {
      try {
        const result = evictGoCache({
          dir: lintCache,
          targetBytes: capGiB * GiB,
          minAgeMs: HOUR,
          signature: GOLANGCI_CACHE_SIGNATURE,
        })
        write(
          `golangci-lint: ${lintCache}: ${formatGiB(result.initialBytes)} -> ${formatGiB(result.bytes)} (${result.entriesRemoved} entries)`,
        )
      } catch (error) {
        write(`golangci-lint: skipped ${lintCache}: ${error.message}`)
      }
    }
  }
}

/**
 * Logs nothing reads once they are this old; a file still being written is newer. Agent
 * transcripts never belong here: an idle chat resumes from its Codex rollout or Claude project
 * file and bossd reads a session's agent log, however old either is.
 */
export const LOG_RETENTION = [
  { label: 'bossd logs', path: ['.bossanova', 'logs'], days: 7 },
  { label: 'maestro test output', path: ['.maestro', 'tests'], days: 3 },
  { label: 'salvaged worktree changes', path: ['.cache', 'bossanova', 'reaped'], days: 90 },
]

const PLAYWRIGHT_BUILD = /^(.+)-(\d+)$/
const TERRAFORM_SKIP = new Set(['node_modules', '.git', 'vendor'])

/** Playwright browser builds older than the newest `keep` of each browser. */
export function stalePlaywrightBuilds(root, { keep = 2, fsImpl = fs } = {}) {
  const groups = new Map()
  for (const name of readdir(fsImpl, root)) {
    const match = PLAYWRIGHT_BUILD.exec(name)
    if (!match || !lstat(fsImpl, join(root, name))?.isDirectory()) continue
    const builds = groups.get(match[1]) ?? []
    builds.push({ path: join(root, name), build: Number(match[2]) })
    groups.set(match[1], builds)
  }
  return [...groups.values()].flatMap((builds) =>
    builds
      .sort((a, b) => b.build - a.build)
      .slice(keep)
      .map((entry) => entry.path),
  )
}

function holdsRegularFile(dir, fsImpl) {
  for (const name of readdir(fsImpl, dir)) {
    const stat = lstat(fsImpl, join(dir, name))
    if (stat?.isFile() || (stat?.isDirectory() && holdsRegularFile(join(dir, name), fsImpl))) {
      return true
    }
  }
  return false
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
      if (name === '.terraform') {
        const providers = join(path, 'providers')
        if (holdsRegularFile(providers, fsImpl)) found.push(providers)
      } else if (depth < maxDepth) walk(path, depth + 1)
    }
  }
  for (const root of roots) walk(root, 1)
  return found
}

function terraformCacheConfigured(env, home) {
  if (env.TF_PLUGIN_CACHE_DIR) return true
  return /^\s*plugin_cache_dir\s*=/m.test(
    readText(fs, env.TF_CLI_CONFIG_FILE || join(home, '.terraformrc')),
  )
}

/** Xcode DerivedData project folders no build has touched within `maxAgeMs`. */
export function staleDerivedData(
  root,
  { now = Date.now(), maxAgeMs = 14 * DAY, fsImpl = fs } = {},
) {
  return readdir(fsImpl, root)
    .filter((name) => !name.endsWith('.noindex'))
    .map((name) => join(root, name))
    .filter((path) => {
      const stat = lstat(fsImpl, path)
      if (!stat?.isDirectory()) return false
      // A build may only touch files below the project folder, so take the newest of the places
      // every build writes: the build log and product folders as well as the project's info.plist.
      const touched = [
        'info.plist',
        join('Logs', 'Build'),
        join('Build', 'Products'),
        join('Build', 'Intermediates.noindex'),
      ]
        .map((entry) => lstat(fsImpl, join(path, entry))?.mtimeMs ?? 0)
        .reduce((latest, ms) => Math.max(latest, ms), stat.mtimeMs)
      return touched < now - maxAgeMs
    })
}

/** Clear the Go module cache once it outgrows GO_MODCACHE_MAX_GIB (20 GiB); go refetches on demand. */
export function trimGoModCache({ dryRun, env, exec, write }) {
  const capGiB = Number(env.GO_MODCACHE_MAX_GIB ?? '20')
  if (!Number.isFinite(capGiB) || capGiB < 0) {
    write('go module cache: GO_MODCACHE_MAX_GIB must be a non-negative number; skipping')
    return
  }
  try {
    const modCache = String(exec('go', ['env', 'GOMODCACHE'], { encoding: 'utf8' })).trim()
    if (!lstat(fs, modCache)?.isDirectory()) return
    let kib
    try {
      kib = Number(String(exec('du', ['-sk', modCache], { encoding: 'utf8' })).split('\t')[0])
    } catch (error) {
      kib = Number(String(error.stdout ?? '').split('\t')[0])
    }
    const bytes = kib * 1024
    if (!(bytes > capGiB * GiB)) {
      write(`go module cache: ${formatGiB(bytes)}, within ${capGiB} GiB`)
    } else if (dryRun) {
      write(`go module cache: would clear ${modCache} (${formatGiB(bytes)} > ${capGiB} GiB)`)
    } else {
      exec('go', ['clean', '-modcache'], { stdio: 'ignore', timeout: 30 * 60 * 1000 })
      write(`go module cache: cleared ${formatGiB(bytes)}; modules download again on demand`)
    }
  } catch (error) {
    if (error.code !== 'ENOENT') write(`go module cache: skipped: ${error.message.split('\n')[0]}`)
  }
}

/** Files under root last modified before the cutoff, and the bytes they hold. */
export function expiredFiles(root, { cutoffMs, fsImpl = fs }) {
  const files = []
  let bytes = 0
  const walk = (dir) => {
    for (const name of readdir(fsImpl, dir)) {
      const path = join(dir, name)
      const stat = lstat(fsImpl, path)
      if (stat?.isDirectory()) walk(path)
      else if (stat?.isFile() && stat.mtimeMs < cutoffMs) {
        files.push(path)
        bytes += stat.size
      }
    }
  }
  walk(root)
  return { files, bytes }
}

/** Remove the directories under root that removing expired files left empty, deepest first. */
export function removeEmptyDirs(root, fsImpl = fs) {
  for (const name of readdir(fsImpl, root)) {
    const path = join(root, name)
    if (!lstat(fsImpl, path)?.isDirectory()) continue
    removeEmptyDirs(path, fsImpl)
    if (readdir(fsImpl, path).length === 0) fsImpl.rmdirSync(path)
  }
}

/** Evict Go build cache entries unused for two hours, down to GO_CACHE_MAX_GIB (20 GiB). */
export function trimGoCache({ dryRun, env, exec, write, now = Date.now() }) {
  // Evicting by age keeps what current builds use; `go clean -cache` refilled 14 GiB in an afternoon.
  const goCapGiB = Number(env.GO_CACHE_MAX_GIB ?? '20')
  try {
    const goCache = String(exec('go', ['env', 'GOCACHE'], { encoding: 'utf8' })).trim()
    if (!Number.isFinite(goCapGiB) || goCapGiB < 0) {
      write('go build cache: GO_CACHE_MAX_GIB must be a non-negative number; skipping')
    } else if (dryRun) {
      write(
        `go build cache: would evict ${goCache} entries unused for two hours down to ${goCapGiB} GiB`,
      )
    } else {
      const result = evictGoCache({
        dir: goCache,
        targetBytes: goCapGiB * GiB,
        minAgeMs: GO_CACHE_MIN_AGE_MS,
        now,
      })
      write(
        `go build cache: ${goCache}: ${formatGiB(result.initialBytes)} -> ${formatGiB(result.bytes)} (${result.entriesRemoved} entries)`,
      )
    }
  } catch (error) {
    if (error.code !== 'ENOENT') write(`go build cache: skipped: ${error.message.split('\n')[0]}`)
  }
}

/** Remove the LOG_RETENTION files under home that have outlived their retention. */
export function expireLogs({ dryRun, home, write, now = Date.now() }) {
  for (const { label, path, days } of LOG_RETENTION) {
    const root = join(home, ...path)
    if (!lstat(fs, root)?.isDirectory()) continue
    const { files, bytes } = expiredFiles(root, { cutoffMs: now - days * DAY })
    if (dryRun) {
      write(
        `${label}: would remove ${files.length} files older than ${days} days (${formatGiB(bytes)})`,
      )
      continue
    }
    for (const file of files) fs.rmSync(file, { force: true })
    removeEmptyDirs(root)
    write(`${label}: removed ${files.length} files older than ${days} days (${formatGiB(bytes)})`)
  }
}

export function parseSwapUsage(text) {
  const used = /used = ([\d.]+)M/.exec(text)
  return used ? Number(used[1]) * 1024 ** 2 : null
}

/** @type {Array<[string, string[]]>} */
const TOOL_CLEANERS = [
  ['npm', ['cache', 'clean', '--force']],
  ['yarn', ['cache', 'clean']],
  ['pnpm', ['store', 'prune']],
  ['uv', ['cache', 'prune']],
  ['bun', ['pm', 'cache', 'rm']],
  ['brew', ['cleanup', '--prune=all']],
]

function freeBytes(path) {
  const { bavail, bsize } = fs.statfsSync(path)
  return Number(bavail) * Number(bsize)
}

export function run({
  dryRun = false,
  env = process.env,
  home = homedir(),
  os = platform(),
  exec = execFileSync,
  write = (line) => process.stdout.write(`recover-disk-space: ${line}\n`),
  reap = reapWorktrees,
} = {}) {
  const removeAll = (label, paths) => {
    if (paths.length === 0) return write(`${label}: nothing to remove`)
    if (dryRun) {
      for (const path of paths) write(`${label}: would remove ${path}`)
      return
    }
    let removed = 0
    for (const path of paths) {
      try {
        removeTree(path)
        removed++
      } catch (error) {
        write(`${label}: could not remove ${path}: ${error.message}`)
      }
    }
    write(`${label}: removed ${removed} of ${paths.length}`)
  }

  // First, because parallel -race and coverage runs can grow the Go build cache by 15-20 GiB while
  // the worktree and Bazel walks below take most of an hour. The trim is quick, keeps what running
  // builds use and reports its own failures, so the slower steps never stand in its way.
  trimGoCache({ dryRun, env, exec, write })

  const idleDays = Number(env.RECOVER_WORKTREE_IDLE_DAYS ?? '7')
  const salvageDays = Number(env.RECOVER_WORKTREE_SALVAGE_DAYS ?? '30')
  if (!Number.isFinite(idleDays) || idleDays < 0) {
    write('worktrees: RECOVER_WORKTREE_IDLE_DAYS must be a non-negative number; skipping')
  } else if (!Number.isFinite(salvageDays) || salvageDays < idleDays) {
    write(
      'worktrees: RECOVER_WORKTREE_SALVAGE_DAYS must be a number no smaller than RECOVER_WORKTREE_IDLE_DAYS; skipping',
    )
  } else {
    reap({
      roots: defaultWorktreeRoots({ env, home }),
      outputBases: bazelOutputUserRoots({ env, home }).flatMap((root) => readOutputBases(root)),
      removeTree,
      dryRun,
      minIdleMs: idleDays * DAY,
      salvageAfterMs: salvageDays * DAY,
      salvageDir: join(home, '.cache', 'bossanova', 'reaped'),
      write,
    })
  }

  removeAll(
    'terraform provider copies',
    copiedTerraformProviders(defaultWorktreeRoots({ env, home })),
  )
  if (!terraformCacheConfigured(env, home)) {
    write(
      'terraform: no shared plugin cache, so every init copies its providers again; add plugin_cache_dir = "$HOME/.terraform.d/plugin-cache" to ~/.terraformrc',
    )
  }

  for (const root of bazelOutputUserRoots({ env, home })) {
    const { orphans, busy } = findOrphanOutputBases(root)
    for (const { path, pid } of busy) write(`bazel: kept ${path}; its server (pid ${pid}) is alive`)
    if (orphans.length > 0 || busy.length > 0) {
      removeAll(
        `bazel output bases of deleted workspaces in ${root}`,
        orphans.map((orphan) => orphan.path),
      )
    }
  }

  recoverGolangciCaches({ dryRun, env, home, os, write })

  trimGoModCache({ dryRun, env, exec, write })
  expireLogs({ dryRun, home, write })

  const playwright =
    env.PLAYWRIGHT_BROWSERS_PATH ||
    (os === 'darwin'
      ? join(home, 'Library', 'Caches', 'ms-playwright')
      : join(home, '.cache', 'ms-playwright'))
  if (lstat(fs, playwright)?.isDirectory())
    removeAll('playwright browsers', stalePlaywrightBuilds(playwright))

  if (os === 'darwin') {
    const derived = join(home, 'Library', 'Developer', 'Xcode', 'DerivedData')
    if (lstat(fs, derived)?.isDirectory())
      removeAll('xcode derived data', staleDerivedData(derived))
  }

  const puppeteer = env.PUPPETEER_CACHE_DIR || join(home, '.cache', 'puppeteer')
  if (lstat(fs, puppeteer)?.isDirectory()) {
    removeAll('puppeteer browsers', stalePuppeteerBuilds(puppeteer))
    write(
      'puppeteer: a project pinned to a removed build restores it with `npx puppeteer browsers install`',
    )
  }

  removeAll('stale temp dirs', findStaleTempDirs([tmpdir(), '/tmp', '/var/tmp']))

  // An empty project: bun's cache command refuses to run without a package.json, and with no
  // packageManager field a surrounding repo's pin cannot redirect a manager to another version.
  const project = dryRun ? '' : fs.mkdtempSync(join(tmpdir(), 'recover-disk-space-'))
  if (project) fs.writeFileSync(join(project, 'package.json'), '{ "private": true }\n')
  for (const [tool, args] of TOOL_CLEANERS) {
    if (dryRun) {
      write(`${tool}: would run \`${tool} ${args.join(' ')}\` if installed`)
      continue
    }
    try {
      exec(tool, args, {
        cwd: project,
        stdio: ['ignore', 'ignore', 'pipe'],
        timeout: 10 * 60 * 1000,
        env: { ...env, COREPACK_ENABLE_DOWNLOAD_PROMPT: '0' },
      })
      write(`${tool}: ran \`${tool} ${args.join(' ')}\``)
    } catch (error) {
      if (error.code !== 'ENOENT') write(`${tool}: \`${tool} ${args.join(' ')}\` failed; skipped`)
    }
  }
  if (project) removeTree(project)

  // `npm cache clean` empties _cacache only; npx keeps its installed packages beside it.
  const npx = join(env.npm_config_cache || join(home, '.npm'), '_npx')
  if (lstat(fs, npx)?.isDirectory()) removeAll('npx packages', [npx])

  // xcrun without Xcode opens the Command Line Tools installer, so require simulator state first.
  if (
    os === 'darwin' &&
    lstat(fs, join(home, 'Library', 'Developer', 'CoreSimulator', 'Devices'))
  ) {
    if (dryRun) write('simulators: would run `xcrun simctl delete unavailable`')
    else {
      try {
        exec('xcrun', ['simctl', 'delete', 'unavailable'], {
          stdio: 'ignore',
          timeout: 5 * 60 * 1000,
        })
        write('simulators: deleted devices whose runtime is gone')
      } catch {
        write('simulators: `xcrun simctl delete unavailable` failed; skipped')
      }
    }
  }

  if (os === 'darwin') {
    try {
      const used = parseSwapUsage(
        String(exec('sysctl', ['-n', 'vm.swapusage'], { encoding: 'utf8' })),
      )
      if (used !== null && used >= SWAP_REPORT_BYTES) {
        write(
          `swap holds ${formatGiB(used)} on disk; no cleanup reclaims it. Find the process with \`top -o mem\` and restart it, or reboot`,
        )
      }
    } catch {
      // Reporting only: a host without sysctl simply has nothing to say about swap.
    }
  }
}

function main() {
  const { values } = parseArgs({
    options: { 'dry-run': { type: 'boolean', default: false } },
    strict: true,
  })
  const home = homedir()
  const before = freeBytes(home)
  run({ dryRun: values['dry-run'], home })
  const after = freeBytes(home)
  process.stdout.write(
    `recover-disk-space: free space ${formatGiB(before)} -> ${formatGiB(after)} on the home volume\n`,
  )
}

if (isMainModule(import.meta.url)) main()
