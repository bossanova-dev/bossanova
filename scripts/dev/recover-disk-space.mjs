#!/usr/bin/env node

// Reclaims disk from build and test leftovers that pile up on any developer machine. Each step
// finds its own target and skips cleanly when the tool or directory is absent, so one command is
// safe on hosts with different layouts. A step only removes what it can prove is regenerable:
// - linked git worktrees that are clean, idle for RECOVER_WORKTREE_IDLE_DAYS (7), and not in use
//   by a process, a running Bazel server or a live boss session, with their Bazel output bases
//   (worktree-reaper.mjs; branches are kept, so committed work survives). After
//   RECOVER_WORKTREE_SALVAGE_DAYS (30) idle, uncommitted work and loose commits no longer hold a
//   worktree: they are saved to ~/.cache/bossanova/reaped first. One whose commits are all on a
//   remote or upstream, with no ignored file worth keeping, goes after
//   RECOVER_LANDED_WORKTREE_IDLE_DAYS (2) instead of 7. Landed Claude Code agent
//   worktrees go sooner, within the grace period (agent-worktree-reaper.mjs, run by disk-guard);
// - Bazel output bases whose workspace no longer exists (deleted worktrees), unless their server
//   is still alive, and those of any workspace no build has used for RECOVER_BAZEL_IDLE_DAYS (3);
// - node_modules and similar installed folders that removed worktrees left under ~/.bossanova/worktrees;
// - golangci-lint cache entries unused for an hour, down to GOLANGCI_CACHE_MAX_GIB (8 GiB): with
//   many worktrees nearly all of it is under a day old, so the Go cache's one-day floor frees nothing;
// - Go build cache entries unused for two hours, down to GO_CACHE_MAX_GIB (20 GiB), and the whole
//   Go module cache once it passes GO_MODCACHE_MAX_GIB (20 GiB);
// - bossd logs, Maestro test output and salvaged worktree changes past their LOG_RETENTION;
// - `.terraform/providers` folders holding their own provider copies (`terraform init` relinks
//   them; it says so once when no shared plugin cache is configured);
// - Playwright and puppeteer browsers beyond the newest two of each, and Xcode DerivedData no
//   build has touched for two weeks, and Xcode device symbols for all but a device's newest OS;
// - os.mkdtemp / os.MkdirTemp-shaped directories in the temp roots that this user owns and that
//   nothing has touched for three days, and Codex runtime installs abandoned as long ago;
// - folders of any name in /tmp untouched for two days, with no open file, socket or git repository
//   inside (idle-scratch-dirs.mjs);
// - dependency folders of repositories nobody has touched for 30 days;
// - git-ignored `.next` and Gatsby `.cache` folders no build has written for 14 days, in any
//   checkout or linked worktree, however active, unless a process is working in that project
//   (build-cache-finders.mjs);
// - entries unused for two hours in any Go or golangci-lint cache left in a temp directory;
// - Android NDKs but the newest, once installed for 30 days, that nothing has open
//   (android-sdk-leftovers.mjs);
// - Docker and Earthly build cache unused for three days, untagged images and Docker Scout's cache;
// - package-manager caches (npm, yarn, pnpm, uv, bun, and brew's old versions and downloads)
//   through each manager's own clean command where it has one, plus the npx cache npm's command leaves behind;
// - simulator devices whose runtime is gone (`xcrun simctl delete unavailable`).
// It also reports when swap is holding a large share of the disk, which no cleanup can reclaim, and
// model, Android emulator and iOS simulator folders of 5 GiB or more, which only their owner can judge.
// A step that fails is reported and the rest still run; the run then exits nonzero.
// `--dry-run` lists what each step would remove and runs nothing.

import { execFileSync } from 'node:child_process'
import * as fs from 'node:fs'
import { homedir, platform, tmpdir, userInfo } from 'node:os'
import { basename, dirname, isAbsolute, join } from 'node:path'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { golangciAdmissionConfig } from '../test-infra/golangci-admission.mjs'
import { androidSdkRoot, staleNdks } from './android-sdk-leftovers.mjs'
import {
  frameworkUsage,
  isIdleFrameworkCache,
  staleFrameworkCaches,
  tempGoCaches,
} from './build-cache-finders.mjs'
import { GOLANGCI_CACHE_SIGNATURE, GiB, evictGoCache, formatGiB } from './clean-go-build-cache.mjs'
import { compareVersions, duBytes, lstat, readText, readdir } from './disk-fs-lib.mjs'
import { idleScratchDirs } from './idle-scratch-dirs.mjs'
import { reportOwnerJudged } from './owner-judged-folders.mjs'
import {
  defaultWorktreeRoots,
  discoverRepos,
  ignoredPaths,
  processCwds,
  reapWorktrees,
  worktreeFacts,
} from './worktree-reaper.mjs'

const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR
// Go refreshes an entry's mtime only once it is about an hour old, so a younger floor can trim
// entries a running build has just used.
const GO_CACHE_MIN_AGE_MS = 2 * HOUR
const OUTPUT_BASE = /^[0-9a-f]{32}$/
const RETIRED_BASE = /^[0-9a-f]{32}\.reaping$/
// os.mkdtemp appends six alphanumerics to its prefix; Go's os.MkdirTemp appends a decimal run.
export const TEMP_NAMES = [/^[A-Za-z][\w.-]*-[A-Za-z0-9]{6}$/, /^[A-Za-z][\w.-]*?\d{6,10}$/]
const BROWSER_BUILD = /^(.+)-(\d+(?:\.\d+)+)$/
// Never source, whatever the project: outside a repository nothing says whether `bin` or `build` is.
const INSTALLED_DIRS = new Set(['node_modules', '.turbo', '.build', '.venv', '__pycache__'])
const CODEX_INSTALL = /^codex-runtime-install-/
const DEVICE_SUPPORT = /^(.*?) ?(\d+(?:\.\d+)+) \([^)]+\)/
const SWAP_REPORT_BYTES = 8 * GiB
// Host-wide folders that neither `home` nor the environment can move, so a test has to pass its own.
const SYSTEM_ROOTS = {
  temp: [tmpdir(), '/tmp', '/var/tmp'],
  scratch: '/tmp',
  bazel: '/private/var/tmp',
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
/** @param {{ env?: NodeJS.ProcessEnv, home?: string, user?: string, shared?: string }} [options] */
export function bazelOutputUserRoots({
  env = process.env,
  home = homedir(),
  user,
  shared = SYSTEM_ROOTS.bazel,
} = {}) {
  const name = `_bazel_${user ?? userInfo().username}`
  const roots = [
    env.BAZEL_OUTPUT_USER_ROOT,
    shared && join(shared, name),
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
    const lastBuildMs = lstat(fsImpl, join(path, 'command.log'))?.mtimeMs ?? stat.mtimeMs
    bases.push({ path, workspace, pid, alive, lastBuildMs })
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

/**
 * Output bases of existing workspaces that no server holds and no build has used for `minIdleMs`.
 * Everything in one is a build product, and the shared disk cache makes the next build cheap.
 */
export function findIdleOutputBases(
  root,
  { now = Date.now(), minIdleMs = 3 * DAY, isAlive = pidAlive } = {},
) {
  return readOutputBases(root, { isAlive })
    .filter(({ alive, lastBuildMs }) => !alive && now - lastBuildMs >= minIdleMs)
    .filter(({ workspace }) => lstat(fs, workspace))
    .map(({ path }) => path)
}

/**
 * Remove an output base if it is still idle. Deleting one takes minutes, so it is renamed first: a
 * build that starts meanwhile gets a fresh base at the usual path instead of a half-deleted one.
 */
export function retireOutputBase(
  path,
  { remove = removeTree, now = Date.now(), minIdleMs = 3 * DAY } = {},
) {
  if (!findIdleOutputBases(dirname(path), { now, minIdleMs }).includes(path)) return false
  const retired = `${path}.reaping`
  fs.renameSync(path, retired)
  remove(retired)
  return true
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
  {
    now = Date.now(),
    minAgeMs = 3 * DAY,
    uid = process.getuid?.(),
    names = TEMP_NAMES,
    fsImpl = fs,
  } = {},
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
      if (!names.some((pattern) => pattern.test(name))) continue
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

/** Every golangci-lint cache this host builds into: the configured one and the pool's slots. */
function golangciCaches({ env, os, home }) {
  const pool = join(golangciAdmissionConfig(env).dir, 'caches')
  return new Set([
    golangciCacheDir({ env, os, home }),
    ...readdir(fs, pool)
      .filter((name) => /^slot-\d+$/.test(name))
      .map((name) => join(pool, name)),
  ])
}

/** Reclaim lint entries without running the other host cleanup steps. */
export function recoverGolangciCaches({
  dryRun = false,
  env = process.env,
  home = homedir(),
  os = platform(),
  write = (line) => process.stdout.write(`recover-disk-space: ${line}\n`),
} = {}) {
  for (const lintCache of golangciCaches({ env, os, home })) {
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

/**
 * Debug symbols Xcode copied off a device for every OS version but its newest. They are named
 * `<model> <version> (<build>)`, and Xcode copies a missing one again when the device connects.
 */
export function staleDeviceSupport(xcodeRoot, { fsImpl = fs } = {}) {
  const stale = []
  for (const platformDir of readdir(fsImpl, xcodeRoot)) {
    if (!platformDir.endsWith(' DeviceSupport')) continue
    const byModel = new Map()
    for (const name of readdir(fsImpl, join(xcodeRoot, platformDir))) {
      const match = DEVICE_SUPPORT.exec(name)
      if (!match) continue
      const versions = byModel.get(match[1]) ?? []
      versions.push({ path: join(xcodeRoot, platformDir, name), version: match[2] })
      byModel.set(match[1], versions)
    }
    for (const versions of byModel.values()) {
      const newest = versions
        .map(({ version }) => version)
        .sort(compareVersions)
        .at(-1)
      stale.push(...versions.filter((v) => v.version !== newest).map(({ path }) => path))
    }
  }
  return stale
}

/**
 * Regenerable folders that a removed worktree left behind: a build still running when the tree went
 * writes them back into a folder git no longer tracks. A repository or worktree is never entered, and
 * every file outside a regenerable folder is left alone.
 */
export function leftoverWorktreeCaches(
  root,
  { now = Date.now(), minIdleMs = 7 * DAY, maxDepth = 6, fsImpl = fs } = {},
) {
  const isDir = (path) => lstat(fsImpl, path)?.isDirectory() === true
  const search = (dir, depth) => {
    const names = readdir(fsImpl, dir)
    if (names.includes('.git')) return []
    const found = []
    for (const name of names) {
      const path = join(dir, name)
      if (!isDir(path)) continue
      if (INSTALLED_DIRS.has(name)) {
        found.push(path)
        continue
      }
      if (depth < maxDepth) found.push(...search(path, depth + 1))
    }
    return found
  }
  return readdir(fsImpl, root)
    .map((repo) => join(root, repo))
    .filter(isDir)
    .flatMap((repo) => readdir(fsImpl, repo).map((name) => join(repo, name)))
    .filter(isDir)
    .flatMap((folder) => search(folder, 1))
    .filter((path) => now - (lstat(fsImpl, path)?.mtimeMs ?? now) >= minIdleMs)
}

/**
 * Ignored dependency folders of checkouts nobody has worked in for `minIdleMs`:
 * no commit, checkout or edit, no process inside, and no install or build of the folder itself.
 */
export function idleRepoInstalls(
  roots,
  { now = Date.now(), minIdleMs = 30 * DAY, cwds = processCwds() } = {},
) {
  const found = []
  for (const commonDir of discoverRepos(roots)) {
    if (basename(commonDir) !== '.git') continue
    const checkout = {
      commonDir,
      path: dirname(commonDir),
      branch: null,
      locked: false,
      prunable: false,
    }
    try {
      const facts = worktreeFacts(checkout, { cwds, sessions: new Set(), outputBases: [] })
      if (facts.inUse !== false || now - facts.lastActiveMs < minIdleMs) continue
      for (const entry of ignoredPaths(facts.path)) {
        if (!entry.endsWith('/') || !INSTALLED_DIRS.has(basename(entry))) continue
        const path = join(facts.path, entry)
        if (now - (lstat(fs, path)?.mtimeMs ?? now) >= minIdleMs) found.push(path)
      }
    } catch {
      // A checkout git cannot read is left alone.
    }
  }
  return found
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
    const bytes = duBytes(exec, modCache)
    if (bytes === null) {
      write(`go module cache: could not size ${modCache}; skipping`)
    } else if (bytes <= capGiB * GiB) {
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

/**
 * Evict entries unused for two hours from every Go and golangci-lint cache a session left under the
 * temp roots. The configured caches have their own caps and are left to them.
 */
export function trimTempGoCaches({ dryRun, env, home, os, exec, write, roots, now = Date.now() }) {
  let goCache = env.GOCACHE
  try {
    goCache = String(exec('go', ['env', 'GOCACHE'], { encoding: 'utf8' })).trim()
  } catch {
    // Without go there is no configured cache beyond what the environment names.
  }
  const exclude = [...golangciCaches({ env, os, home }), ...(goCache ? [goCache] : [])]
  for (const { dir, signature } of tempGoCaches(roots, { exclude })) {
    if (dryRun) {
      write(`temp go caches: would evict ${dir} entries unused for two hours`)
      continue
    }
    try {
      const result = evictGoCache({
        dir,
        targetBytes: 0,
        minAgeMs: GO_CACHE_MIN_AGE_MS,
        signature,
        now,
      })
      if (result.entriesRemoved === 0) continue
      write(
        `temp go caches: ${dir}: ${formatGiB(result.initialBytes)} -> ${formatGiB(result.bytes)} (${result.entriesRemoved} entries)`,
      )
    } catch (error) {
      write(`temp go caches: skipped ${dir}: ${error.message.split('\n')[0]}`)
    }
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
  ['brew', ['cleanup', '--prune=all']],
  ['docker', ['scout', 'cache', 'prune', '--force']],
  ['docker', ['builder', 'prune', '--force', '--filter', 'until=72h']],
  ['docker', ['image', 'prune', '--force']],
  ['earthly', ['prune', '--age', '3d']],
]

function freeBytes(path) {
  const { bavail, bsize } = fs.statfsSync(path)
  return Number(bavail) * Number(bsize)
}

/**
 * Remove each path and report the count. `still` looks again right before each removal, for a finder
 * slow enough that work can start in a folder meanwhile.
 */
export function removePaths(label, paths, { dryRun, write, still = (_path) => true }) {
  if (paths.length === 0) return write(`${label}: nothing to remove`)
  if (dryRun) {
    for (const path of paths) write(`${label}: would remove ${path}`)
    return
  }
  let removed = 0
  for (const path of paths) {
    try {
      if (!still(path)) {
        write(`${label}: kept ${path}; it came into use`)
        continue
      }
      removeTree(path)
      removed++
    } catch (error) {
      write(`${label}: could not remove ${path}: ${error.message}`)
    }
  }
  write(`${label}: removed ${removed} of ${paths.length}`)
}

/** Runs every step, and returns the labels of those that failed. */
export function run({
  dryRun = false,
  env = process.env,
  home = homedir(),
  os = platform(),
  exec = execFileSync,
  write = (line) => process.stdout.write(`recover-disk-space: ${line}\n`),
  reap = reapWorktrees,
  system = SYSTEM_ROOTS,
  usage = frameworkUsage,
} = {}) {
  /** @type {string[]} */
  const failed = []
  const step = (label, action) => {
    try {
      action()
    } catch (error) {
      failed.push(label)
      write(`${label}: skipped: ${String(error?.message ?? error).split('\n')[0]}`)
    }
  }
  const removeAll = (label, paths, still = undefined) =>
    removePaths(label, paths, { dryRun, write, still })
  const sweep = (label, find, still = undefined) =>
    step(label, () => removeAll(label, find(), still))
  /** @type {string[]} */
  let bazelRoots = []
  let bazelKnown = false
  step('bazel output roots', () => {
    bazelRoots = bazelOutputUserRoots({ env, home, shared: system.bazel })
    bazelKnown = true
  })
  const repoRoots = () => defaultWorktreeRoots({ env, home })

  // First, because parallel -race and coverage runs can grow the Go build cache by 15-20 GiB while
  // the worktree and Bazel walks below take most of an hour. The trim is quick, keeps what running
  // builds use and reports its own failures, so the slower steps never stand in its way.
  step('go build cache', () => trimGoCache({ dryRun, env, exec, write }))
  step('temp go caches', () =>
    trimTempGoCaches({ dryRun, env, home, os, exec, write, roots: system.temp }),
  )

  const days = (name, fallback) => {
    const value = Number(env[name]?.trim() || fallback)
    return Number.isFinite(value) && value >= 0 ? value : null
  }
  step('worktrees', () => {
    if (!bazelKnown) throw new Error('cannot tell which ones a Bazel server is using')
    const landedDays = days('RECOVER_LANDED_WORKTREE_IDLE_DAYS', 2)
    const idleDays = Number(env.RECOVER_WORKTREE_IDLE_DAYS ?? '7')
    const salvageDays = Number(env.RECOVER_WORKTREE_SALVAGE_DAYS ?? '30')
    if (!Number.isFinite(idleDays) || idleDays < 0) {
      write('worktrees: RECOVER_WORKTREE_IDLE_DAYS must be a non-negative number; skipping')
    } else if (landedDays === null) {
      write('worktrees: RECOVER_LANDED_WORKTREE_IDLE_DAYS must be a non-negative number; skipping')
    } else if (!Number.isFinite(salvageDays) || salvageDays < idleDays) {
      write(
        'worktrees: RECOVER_WORKTREE_SALVAGE_DAYS must be a number no smaller than RECOVER_WORKTREE_IDLE_DAYS; skipping',
      )
    } else {
      reap({
        roots: repoRoots(),
        outputBases: bazelRoots.flatMap((root) => readOutputBases(root)),
        removeTree,
        dryRun,
        minIdleMs: idleDays * DAY,
        landedIdleMs: landedDays * DAY,
        salvageAfterMs: salvageDays * DAY,
        salvageDir: join(home, '.cache', 'bossanova', 'reaped'),
        write,
      })
    }
  })

  sweep('caches left by removed worktrees', () =>
    leftoverWorktreeCaches(join(home, '.bossanova', 'worktrees')),
  )

  sweep('dependencies of repositories idle 30+ days', () => idleRepoInstalls(repoRoots()))
  sweep(
    'framework build caches idle 14+ days',
    () => staleFrameworkCaches(repoRoots(), { usage: usage() }),
    (path) => isIdleFrameworkCache(path, { usage: usage() }),
  )

  sweep('terraform provider copies', () => copiedTerraformProviders(repoRoots()))
  step('terraform', () => {
    if (!terraformCacheConfigured(env, home)) {
      write(
        'terraform: no shared plugin cache, so every init copies its providers again; add plugin_cache_dir = "$HOME/.terraform.d/plugin-cache" to ~/.terraformrc',
      )
    }
  })

  for (const root of bazelRoots) {
    const label = `bazel output bases of deleted workspaces in ${root}`
    step(label, () => {
      const { orphans, busy } = findOrphanOutputBases(root)
      for (const { path, pid } of busy) {
        write(`bazel: kept ${path}; its server (pid ${pid}) is alive`)
      }
      if (orphans.length > 0 || busy.length > 0) {
        removeAll(
          label,
          orphans.map((orphan) => orphan.path),
        )
      }
    })
  }
  const bazelDays = days('RECOVER_BAZEL_IDLE_DAYS', 3)
  if (bazelDays === null) {
    write('bazel: RECOVER_BAZEL_IDLE_DAYS must be a non-negative number; skipping idle bases')
  } else {
    for (const root of bazelRoots) {
      step(`bazel output bases idle ${bazelDays}+ days in ${root}`, () => {
        const idle = findIdleOutputBases(root, { minIdleMs: bazelDays * DAY })
        if (dryRun) {
          if (idle.length > 0) removeAll(`bazel output bases idle ${bazelDays}+ days`, idle)
          return
        }
        for (const path of idle) {
          try {
            if (retireOutputBase(path, { minIdleMs: bazelDays * DAY })) {
              write(`bazel: removed ${path}, idle ${bazelDays}+ days`)
            }
          } catch (error) {
            write(`bazel: could not remove ${path}: ${error.message}`)
          }
        }
        const interrupted = readdir(fs, root).filter((name) => RETIRED_BASE.test(name))
        if (interrupted.length > 0) {
          removeAll(
            'bazel output bases an earlier run was removing',
            interrupted.map((name) => join(root, name)),
          )
        }
      })
    }
  }

  step('golangci-lint', () => recoverGolangciCaches({ dryRun, env, home, os, write }))
  step('go module cache', () => trimGoModCache({ dryRun, env, exec, write }))
  step('logs', () => expireLogs({ dryRun, home, write }))

  step('playwright browsers', () => {
    const playwright =
      env.PLAYWRIGHT_BROWSERS_PATH ||
      (os === 'darwin'
        ? join(home, 'Library', 'Caches', 'ms-playwright')
        : join(home, '.cache', 'ms-playwright'))
    if (lstat(fs, playwright)?.isDirectory())
      removeAll('playwright browsers', stalePlaywrightBuilds(playwright))
  })

  if (os === 'darwin') {
    step('xcode derived data', () => {
      const derived = join(home, 'Library', 'Developer', 'Xcode', 'DerivedData')
      if (lstat(fs, derived)?.isDirectory())
        removeAll('xcode derived data', staleDerivedData(derived))
    })
    sweep('xcode device support', () =>
      staleDeviceSupport(join(home, 'Library', 'Developer', 'Xcode')),
    )
  }

  const sdk = androidSdkRoot({ env, home, os })
  sweep(
    'android ndk',
    () => staleNdks(sdk),
    (path) => staleNdks(sdk).includes(path),
  )

  step('puppeteer browsers', () => {
    const puppeteer = env.PUPPETEER_CACHE_DIR || join(home, '.cache', 'puppeteer')
    if (!lstat(fs, puppeteer)?.isDirectory()) return
    removeAll('puppeteer browsers', stalePuppeteerBuilds(puppeteer))
    write(
      'puppeteer: a project pinned to a removed build restores it with `npx puppeteer browsers install`',
    )
  })

  sweep('stale temp dirs', () => findStaleTempDirs(system.temp))
  sweep('forgotten scratch folders', () => idleScratchDirs(system.scratch))
  sweep('abandoned codex runtime installs', () =>
    findStaleTempDirs([join(home, '.cache', 'codex-runtimes')], { names: [CODEX_INSTALL] }),
  )

  step('package managers', () => {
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
  })

  // Not `bun pm cache rm`: a version manager's bun shim refuses to run outside a project that pins it.
  step('bun cache', () => {
    const bun = env.BUN_INSTALL_CACHE_DIR || join(home, '.bun', 'install', 'cache')
    if (lstat(fs, bun)?.isDirectory()) removeAll('bun cache', [bun])
  })

  // `npm cache clean` empties _cacache only; npx keeps its installed packages beside it.
  step('npx packages', () => {
    const npx = join(env.npm_config_cache || join(home, '.npm'), '_npx')
    if (lstat(fs, npx)?.isDirectory()) removeAll('npx packages', [npx])
  })

  // xcrun without Xcode opens the Command Line Tools installer, so require simulator state first.
  step('simulators', () => {
    const devices = join(home, 'Library', 'Developer', 'CoreSimulator', 'Devices')
    if (os !== 'darwin' || !lstat(fs, devices)) return
    if (dryRun) return write('simulators: would run `xcrun simctl delete unavailable`')
    try {
      exec('xcrun', ['simctl', 'delete', 'unavailable'], {
        stdio: 'ignore',
        timeout: 5 * 60 * 1000,
      })
      write('simulators: deleted devices whose runtime is gone')
    } catch {
      write('simulators: `xcrun simctl delete unavailable` failed; skipped')
    }
  })

  step('large folders', () => reportOwnerJudged({ env, home, os, exec, write }))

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
  return failed
}

function main() {
  const { values } = parseArgs({
    options: { 'dry-run': { type: 'boolean', default: false } },
    strict: true,
  })
  const home = homedir()
  const before = freeBytes(home)
  const failed = run({ dryRun: values['dry-run'], home })
  const after = freeBytes(home)
  process.stdout.write(
    `recover-disk-space: free space ${formatGiB(before)} -> ${formatGiB(after)} on the home volume\n`,
  )
  // disk-guard logs a failed cleanup from the exit status, so a skipped step must stay visible.
  if (failed.length > 0) process.exitCode = 1
}

if (isMainModule(import.meta.url)) main()
