#!/usr/bin/env node
import { tempDir } from '../test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import * as fs from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'

import {
  bazelOutputUserRoots,
  expireLogs,
  expiredFiles,
  findIdleOutputBases,
  findOrphanOutputBases,
  findStaleTempDirs,
  idleRepoInstalls,
  leftoverWorktreeCaches,
  golangciCacheDir,
  parseSwapUsage,
  removeEmptyDirs,
  removePaths,
  removeTree,
  retireOutputBase,
  recoverGolangciCaches,
  run,
  stalePlaywrightBuilds,
  stalePuppeteerBuilds,
  staleDerivedData,
  staleDeviceSupport,
  trimGoCache,
  trimGoModCache,
} from './recover-disk-space.mjs'
import { forgottenMktempDirs, idleSessionFolders, unusedNpxPackages } from './session-leftovers.mjs'
import { copiedTerraformProviders } from './terraform-provider-copies.mjs'
import { reapWorktrees } from './worktree-reaper.mjs'

const NOW = Date.UTC(2026, 9, 20)
const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR

function fixture(t, prefix = 'recover-disk-space-') {
  const dir = fs.realpathSync(tempDir(prefix))
  t.after(() => {
    removeTree(dir)
  })
  return dir
}

// An empty host: every folder `run` can reach, including the ones it would otherwise take from the
// machine, is inside one fixture.
function host(t, env = {}) {
  const home = fixture(t, 'recover-disk-space-home-')
  const temp = join(home, 'tmp')
  fs.mkdirSync(temp)
  return {
    home,
    temp,
    env: {
      RECOVER_WORKTREE_ROOTS: join(home, 'worktrees'),
      BAZEL_OUTPUT_USER_ROOT: join(home, 'bazel'),
      BOSS_GOLANGCI_SLOT_DIR: join(home, 'slots'),
      ...env,
    },
    system: { temp: [temp], scratch: temp, bazel: join(home, 'shared-bazel') },
  }
}

const noTools = (command) => {
  throw Object.assign(new Error(`spawn ${command} ENOENT`), { code: 'ENOENT' })
}
const reap = (options) => reapWorktrees({ ...options, cwds: [], sessions: new Set() })

function outputBase(root, name, { workspace, pid } = {}) {
  const path = join(root, name)
  fs.mkdirSync(join(path, 'server'), { recursive: true })
  if (workspace !== undefined) fs.writeFileSync(join(path, 'DO_NOT_BUILD_HERE'), workspace)
  if (pid !== undefined) fs.writeFileSync(join(path, 'server', 'server.pid.txt'), String(pid))
  return path
}

function age(path, ms) {
  fs.utimesSync(path, new Date(NOW - ms), new Date(NOW - ms))
}

test('finds output bases of deleted workspaces and keeps live or busy ones', (t) => {
  const root = fixture(t)
  const live = fixture(t, 'recover-disk-space-workspace-')
  const gone = join(live, 'deleted-worktree')
  const orphan = outputBase(root, 'a'.repeat(32), { workspace: gone })
  outputBase(root, 'b'.repeat(32), { workspace: live })
  const busy = outputBase(root, 'c'.repeat(32), { workspace: gone, pid: 4242 })
  const deadServer = outputBase(root, 'd'.repeat(32), { workspace: gone, pid: 4343 })
  outputBase(root, 'e'.repeat(32))
  outputBase(root, 'f'.repeat(32), { workspace: 'relative/path' })
  outputBase(root, 'install', { workspace: gone })
  outputBase(root, '0'.repeat(31), { workspace: gone })

  const result = findOrphanOutputBases(root, { isAlive: (pid) => pid === 4242 })
  assert.deepEqual(result.orphans.map((entry) => entry.path).sort(), [orphan, deadServer].sort())
  assert.deepEqual(result.busy, [{ path: busy, workspace: gone, pid: 4242 }])
})

test('finds output bases no build has used lately, sparing live servers and recent builds', (t) => {
  const root = fixture(t)
  const workspace = fixture(t, 'recover-disk-space-workspace-')
  const base = (letter, builtMs, options) => {
    const path = outputBase(root, letter.repeat(32), { workspace, ...options })
    fs.writeFileSync(join(path, 'command.log'), '')
    age(join(path, 'command.log'), builtMs)
    age(path, 30 * DAY)
    return path
  }
  const idle = base('a', 4 * DAY, { pid: 4343 })
  base('b', 2 * DAY)
  base('c', 4 * DAY, { pid: 4242 })
  base('d', 4 * DAY, { workspace: join(workspace, 'gone') })
  assert.deepEqual(findIdleOutputBases(root, { now: NOW, isAlive: (pid) => pid === 4242 }), [idle])
})

test('an idle output base leaves its usual path before deletion starts, unless a build came back', (t) => {
  const root = fixture(t)
  const add = (letter) => {
    const path = outputBase(root, letter.repeat(32), { workspace: root })
    fs.writeFileSync(join(path, 'command.log'), '')
    age(join(path, 'command.log'), 4 * DAY)
    return path
  }
  const idle = add('a')
  const rebuilt = add('b')
  age(join(rebuilt, 'command.log'), 0)
  let pathFreeDuringRemoval = false
  const remove = (path) => {
    pathFreeDuringRemoval = !fs.existsSync(idle)
    removeTree(path)
  }
  assert.equal(retireOutputBase(idle, { now: NOW, remove }), true)
  assert.equal(pathFreeDuringRemoval, true)
  assert.equal(retireOutputBase(rebuilt, { now: NOW, remove }), false)
  assert.deepEqual(fs.readdirSync(root), ['b'.repeat(32)])
})

test('a blank wait setting means its default, not zero', (t) => {
  let waits
  run({
    ...host(t, { RECOVER_LANDED_WORKTREE_IDLE_DAYS: ' ', RECOVER_BAZEL_IDLE_DAYS: '' }),
    dryRun: true,
    exec: () => '',
    write: () => {},
    reap: ({ landedIdleMs }) => {
      waits = landedIdleMs
    },
  })
  assert.equal(waits, 2 * DAY)
})

test('keeps the newest device symbols for each model and removes the older versions', (t) => {
  const xcode = fixture(t)
  const add = (...parts) => {
    const path = join(xcode, ...parts)
    fs.mkdirSync(path, { recursive: true })
    return path
  }
  const old = add('iOS DeviceSupport', 'iPhone15,2 27.9.1 (24A446)')
  add('iOS DeviceSupport', 'iPhone15,2 27.10.1 (24B156)')
  add('iOS DeviceSupport', 'iPhone12,1 26.0 (23A1)')
  add('iOS DeviceSupport', 'notes')
  add('watchOS DeviceSupport', 'Watch6,11 26.6.1 (23U95)')
  add('Archives', 'App 1.0 (1)')
  add('Archives', 'App 2.0 (2)')
  assert.deepEqual(staleDeviceSupport(xcode), [old])
})

test('finds only installed folders in leftovers, never inside a tree git still tracks', (t) => {
  const root = fixture(t)
  const add = (path, ms = 8 * DAY) => {
    const full = join(root, path)
    fs.mkdirSync(full, { recursive: true })
    age(full, ms)
    return full
  }
  const left = add('repo/gone/services/web/node_modules')
  add('repo/gone/services/web/bin')
  add('repo/busy/node_modules', DAY)
  add('repo/dave/live/node_modules')
  fs.writeFileSync(join(root, 'repo/dave/live/.git'), 'gitdir: elsewhere')
  const beside = add('repo/dave/removed/node_modules')
  assert.deepEqual(leftoverWorktreeCaches(root, { now: NOW }).sort(), [beside, left].sort())
})

test('empties only ignored dependency folders of repositories idle for 30 days', (t) => {
  const root = fs.realpathSync(fixture(t))
  const old = `@${Math.floor((NOW - 40 * DAY) / 1000)} +0000`
  const repo = (name, { edited = false, tracked = false } = {}) => {
    const path = join(root, name)
    const git = (...args) =>
      execFileSync('git', args, {
        cwd: path,
        env: { ...process.env, GIT_COMMITTER_DATE: old, GIT_AUTHOR_DATE: old },
      })
    fs.mkdirSync(join(path, 'web', 'node_modules'), { recursive: true })
    fs.writeFileSync(join(path, 'web', 'node_modules', 'index.js'), '')
    fs.mkdirSync(join(path, 'data'))
    fs.writeFileSync(join(path, 'data', 'only-copy'), '')
    fs.writeFileSync(join(path, '.gitignore'), tracked ? 'data/\n' : 'node_modules/\ndata/\n')
    git('init', '-q', '-b', 'main')
    git('config', 'user.email', 'test@example.com')
    git('config', 'user.name', 'Test')
    git('config', 'commit.gpgsign', 'false')
    git('add', '.')
    git('commit', '-q', '-m', 'init')
    age(join(path, '.git', 'HEAD'), 40 * DAY)
    age(join(path, 'web', 'node_modules'), 40 * DAY)
    if (edited) fs.writeFileSync(join(path, 'notes.txt'), 'today')
    return join(path, 'web', 'node_modules')
  }
  const idle = repo('idle')
  repo('edited', { edited: true })
  repo('vendored', { tracked: true })
  const busy = repo('busy')
  assert.deepEqual(
    idleRepoInstalls([root], { now: NOW, cwds: [join(busy, '..')] }).map((path) =>
      path.replace(/\/$/, ''),
    ),
    [idle],
  )
  assert.deepEqual(idleRepoInstalls([root], { now: NOW, cwds: null }), [])
})

test('skips output bases owned by another user', (t) => {
  const root = fixture(t)
  outputBase(root, 'a'.repeat(32), { workspace: join(root, 'gone') })
  const uid = fs.lstatSync(root).uid + 1
  assert.deepEqual(findOrphanOutputBases(root, { uid }).orphans, [])
})

test('an absent root yields nothing', () => {
  assert.deepEqual(findOrphanOutputBases('/nonexistent/recover-disk-space'), {
    orphans: [],
    busy: [],
  })
})

test('removes read-only trees without following symlinks out of them', (t) => {
  const root = fixture(t)
  const outside = fixture(t, 'recover-disk-space-outside-')
  fs.writeFileSync(join(outside, 'keep'), 'keep')
  const tree = join(root, 'base')
  fs.mkdirSync(join(tree, 'external', 'repo'), { recursive: true })
  fs.writeFileSync(join(tree, 'external', 'repo', 'BUILD'), '')
  fs.symlinkSync(outside, join(tree, 'external', 'link'))
  fs.chmodSync(join(tree, 'external', 'repo'), 0o555)
  fs.chmodSync(join(tree, 'external'), 0o555)

  removeTree(tree)
  assert.equal(fs.existsSync(tree), false)
  assert.equal(fs.readFileSync(join(outside, 'keep'), 'utf8'), 'keep')
})

test('keeps the newest two puppeteer builds per browser and platform', (t) => {
  const root = fixture(t)
  const builds = {
    chrome: ['mac_arm-99.0.1.1', 'mac_arm-129.0.6668.100', 'mac_arm-130.0.6723.69', 'linux-1.2.3'],
    'chrome-headless-shell': ['mac_arm-131.0.6778.85', 'mac_arm-131.0.6778.108'],
  }
  for (const [browser, names] of Object.entries(builds)) {
    for (const name of names) fs.mkdirSync(join(root, browser, name), { recursive: true })
  }
  fs.writeFileSync(join(root, 'chrome', 'mac_arm-1.0.0.0'), 'not a directory')
  fs.mkdirSync(join(root, 'chrome', 'notes'))

  assert.deepEqual(stalePuppeteerBuilds(root), [join(root, 'chrome', 'mac_arm-99.0.1.1')])
  assert.deepEqual(
    stalePuppeteerBuilds(root, { keep: 1 }).sort(),
    [
      join(root, 'chrome', 'mac_arm-129.0.6668.100'),
      join(root, 'chrome', 'mac_arm-99.0.1.1'),
      join(root, 'chrome-headless-shell', 'mac_arm-131.0.6778.85'),
    ].sort(),
  )
})

test('finds only old, temp-shaped directories with no recently touched children', (t) => {
  const root = fixture(t)
  const make = (name, ms, child) => {
    const path = join(root, name)
    fs.mkdirSync(path)
    if (child) {
      fs.writeFileSync(join(path, child.name), '')
      age(join(path, child.name), child.ms)
    }
    age(path, ms)
    return path
  }
  const nodeTemp = make('plan-image-guard-4G2x0N', 4 * DAY)
  const goTemp = make('bossd-security-1139060453', 4 * DAY)
  make('skill-ext-Ctd34F', 2 * DAY)
  make('bda-2qzvKY', 4 * DAY, { name: 'fresh', ms: DAY })
  make('_bazel_dave', 40 * DAY)
  make('tmux-501', 40 * DAY)
  make('Projects', 40 * DAY)
  fs.writeFileSync(join(root, 'probe-dECTno'), '')
  age(join(root, 'probe-dECTno'), 40 * DAY)
  fs.symlinkSync(nodeTemp, join(root, 'alias-AbCdEf'))

  const stale = findStaleTempDirs([root, root], { now: NOW })
  assert.deepEqual(stale.sort(), [goTemp, nodeTemp].sort())
  assert.deepEqual(findStaleTempDirs([root], { now: NOW, uid: fs.lstatSync(root).uid + 1 }), [])
})

test('resolves cache roots for each OS layout and honours overrides', () => {
  const home = '/home/u'
  assert.equal(
    golangciCacheDir({ env: {}, os: 'darwin', home }),
    '/home/u/Library/Caches/golangci-lint',
  )
  assert.equal(golangciCacheDir({ env: {}, os: 'linux', home }), '/home/u/.cache/golangci-lint')
  assert.equal(
    golangciCacheDir({ env: { XDG_CACHE_HOME: '/x' }, os: 'linux', home }),
    '/x/golangci-lint',
  )
  assert.equal(golangciCacheDir({ env: { GOLANGCI_LINT_CACHE: '/g' }, os: 'darwin', home }), '/g')
  assert.deepEqual(
    bazelOutputUserRoots({ env: { BAZEL_OUTPUT_USER_ROOT: '/b' }, home, user: 'u' }),
    ['/b', '/private/var/tmp/_bazel_u', '/home/u/.cache/bazel/_bazel_u'],
  )
})

test('parses macOS swap usage', () => {
  const text = 'total = 66560.00M  used = 65580.75M  free = 979.25M  (encrypted)'
  assert.equal(parseSwapUsage(text), 65580.75 * 1024 ** 2)
  assert.equal(parseSwapUsage('garbage'), null)
})

test('evicts stale pool entries across existing slots while preserving fresh entries', (t) => {
  const root = fixture(t)
  const slots = join(root, 'slots')
  const callerCache = join(root, 'caller-cache')
  const makeCache = (dir) => {
    fs.mkdirSync(join(dir, 'aa'), { recursive: true })
    fs.writeFileSync(
      join(dir, 'README'),
      'This directory holds cached build artifacts from golangci-lint.\n',
    )
    const stale = join(dir, 'aa', `${'a'.repeat(64)}-d`)
    const fresh = join(dir, 'aa', `${'b'.repeat(64)}-d`)
    fs.writeFileSync(stale, 'stale entry')
    fs.writeFileSync(fresh, 'fresh entry')
    const old = new Date(Date.now() - 2 * 60 * 60 * 1000)
    fs.utimesSync(stale, old, old)
    return { stale, fresh }
  }
  const entries = [0, 3].map((slot) => makeCache(join(slots, 'caches', `slot-${slot}`)))
  const caller = makeCache(callerCache)
  const unrelated = makeCache(join(slots, 'caches', 'unrelated'))
  const env = {
    BOSS_GOLANGCI_SLOT_DIR: slots,
    BOSS_GOLANGCI_SLOTS: '1',
    GOLANGCI_LINT_CACHE: callerCache,
    GOLANGCI_CACHE_MAX_GIB: '0',
  }
  recoverGolangciCaches({ dryRun: true, env, write: () => {} })
  assert.ok(entries.every(({ stale }) => fs.existsSync(stale)))
  recoverGolangciCaches({ env, write: () => {} })
  for (const { stale, fresh } of [...entries, caller]) {
    assert.equal(fs.existsSync(stale), false)
    assert.equal(fs.existsSync(fresh), true)
  }
  assert.equal(fs.existsSync(unrelated.stale), true)
})

test('log retention removes only expired files and the folders they leave empty', (t) => {
  const root = fixture(t)
  const write = (relative, ms) => {
    const path = join(root, relative)
    fs.mkdirSync(join(path, '..'), { recursive: true })
    fs.writeFileSync(path, 'x'.repeat(10))
    age(path, ms)
    return path
  }
  const old = write('2026/09/01/rollout-old.jsonl', 40 * DAY)
  const fresh = write('2026/10/19/rollout-fresh.jsonl', 2 * DAY)
  const mixedOld = write('2026/10/02/rollout-a.jsonl', 40 * DAY)
  const mixedFresh = write('2026/10/02/rollout-b.jsonl', 1 * DAY)

  const { files, bytes } = expiredFiles(root, { cutoffMs: NOW - 30 * DAY })
  assert.deepEqual(files.sort(), [old, mixedOld].sort())
  assert.equal(bytes, 20)

  for (const file of files) fs.rmSync(file)
  removeEmptyDirs(root)
  assert.equal(fs.existsSync(join(root, '2026', '09')), false)
  assert.equal(fs.existsSync(fresh), true)
  assert.equal(fs.existsSync(mixedFresh), true)
  assert.equal(fs.existsSync(root), true)
})

test('expiring logs keeps agent transcripts and session stores however old they are', (t) => {
  const home = fixture(t)
  const old = (relative) => {
    const path = join(home, relative)
    fs.mkdirSync(join(path, '..'), { recursive: true })
    fs.writeFileSync(path, 'x')
    age(path, 400 * DAY)
    return path
  }
  const kept = [
    old('.codex/sessions/2025/09/01/rollout-2025-09-01T00-00-00-idle.jsonl'),
    old('.claude/projects/-Users-me-repo/0f6c3a52-idle.jsonl'),
    old('.bossanova/agent-logs/0f6c3a52-idle.log'),
  ]
  const daemonLog = old('.bossanova/logs/bossd.log.1')

  expireLogs({ dryRun: false, home, write: () => {}, now: NOW })

  for (const path of kept) assert.equal(fs.existsSync(path), true, `kept ${path}`)
  assert.equal(fs.existsSync(daemonLog), false)
})

test('the Go cache trim spares entries a build used within the last two hours', (t) => {
  const dir = fixture(t, 'recover-disk-space-gocache-')
  fs.writeFileSync(
    join(dir, 'README'),
    'This directory holds cached build artifacts from the Go build system.\n',
  )
  const entry = (id, ms) => {
    fs.mkdirSync(join(dir, 'ab'), { recursive: true })
    const path = join(dir, 'ab', `${String(id).padStart(64, '0')}-d`)
    fs.writeFileSync(path, 'x')
    age(path, ms)
    return path
  }
  const recent = entry(1, 90 * 60 * 1000)
  const stale = entry(2, 3 * HOUR)
  const exec = (command, args) => {
    assert.deepEqual([command, ...args], ['go', 'env', 'GOCACHE'])
    return `${dir}\n`
  }

  trimGoCache({ dryRun: false, env: { GO_CACHE_MAX_GIB: '0' }, exec, write: () => {}, now: NOW })

  assert.equal(fs.existsSync(recent), true)
  assert.equal(fs.existsSync(stale), false)
})

test('a failing step is reported and every later step still runs', (t) => {
  const { home, env, system, temp } = host(t, { GO_CACHE_MAX_GIB: '0' })
  const dir = fixture(t, 'recover-disk-space-gocache-')
  fs.writeFileSync(
    join(dir, 'README'),
    'This directory holds cached build artifacts from the Go build system.\n',
  )
  fs.mkdirSync(join(dir, 'ab'))
  const stale = join(dir, 'ab', `${'2'.padStart(64, '0')}-d`)
  fs.writeFileSync(stale, 'x')
  const old = new Date(Date.now() - 3 * HOUR)
  fs.utimesSync(stale, old, old)
  const leftover = join(temp, 'probe-AbCdEf')
  fs.mkdirSync(leftover)
  fs.utimesSync(leftover, new Date(0), new Date(0))
  const exec = (command, args) => {
    if (command === 'go' && args.join(' ') === 'env GOCACHE') return `${dir}\n`
    return noTools(command)
  }
  let staleAtReap
  const lines = []

  const failed = run({
    env,
    home,
    system,
    exec,
    write: (line) => lines.push(line),
    reap: () => {
      staleAtReap = fs.existsSync(stale)
      throw new Error('reaping failed\nwith a long trace')
    },
  })

  assert.deepEqual(failed, ['worktrees'])
  assert.ok(lines.includes('worktrees: skipped: reaping failed'))
  assert.equal(staleAtReap, false, 'the Go cache was trimmed first')
  assert.equal(fs.existsSync(leftover), false, 'a later step ran')
})

for (const os of /** @type {const} */ (['darwin', 'linux'])) {
  test(`a run completes on an empty ${os} home with no tools installed`, (t) => {
    const lines = []
    const failed = run({
      ...host(t),
      os,
      exec: noTools,
      reap,
      write: (line) => lines.push(line),
    })
    assert.deepEqual(failed, [], lines.join('\n'))
    assert.deepEqual(
      lines.filter((line) => line.includes('skipped')),
      [],
    )
  })
}

test('a run removes the new leftovers, and a dry run lists each once', (t) => {
  const { home, env, system } = host(t)
  const longAgo = new Date(0)
  const old = (path) => {
    fs.mkdirSync(path, { recursive: true })
    fs.utimesSync(path, longAgo, longAgo)
    return path
  }
  const repo = (name, date) => {
    const path = join(env.RECOVER_WORKTREE_ROOTS, name)
    const git = (...args) =>
      execFileSync('git', args, {
        cwd: path,
        env: { ...process.env, GIT_COMMITTER_DATE: date, GIT_AUTHOR_DATE: date },
      })
    fs.mkdirSync(path, { recursive: true })
    fs.writeFileSync(join(path, '.gitignore'), '.next/\n')
    git('init', '-q', '-b', 'main')
    git('config', 'user.email', 'test@example.com')
    git('config', 'user.name', 'Test')
    git('config', 'commit.gpgsign', 'false')
    git('add', '.')
    git('commit', '-q', '-m', 'init')
    if (date) fs.utimesSync(join(path, '.git', 'HEAD'), longAgo, longAgo)
    return old(join(path, '.next'))
  }
  const builds = [repo('idle', '@946684800 +0000'), repo('active', '')]
  const ndk = (version) => {
    const path = join(home, 'Android', 'Sdk', 'ndk', version)
    fs.mkdirSync(path, { recursive: true })
    fs.writeFileSync(join(path, 'source.properties'), '')
    return old(path)
  }
  const leftovers = [...builds, ndk('26.0.1')]
  const newest = ndk('27.0.1')
  const sweep = (dryRun) => {
    const lines = []
    run({
      dryRun,
      env,
      home,
      system,
      os: 'linux',
      exec: noTools,
      reap: () => {},
      usage: () => ({ cwds: [], servers: [] }),
      write: (line) => lines.push(line),
    })
    return lines
  }

  const listed = sweep(true)
  for (const path of leftovers) {
    const mentions = listed.filter((line) => line.replace(/\/$/, '').endsWith(path))
    assert.equal(mentions.length, 1, `${path}\n${listed.join('\n')}`)
    assert.equal(fs.existsSync(path), true, 'a dry run removes nothing')
  }
  sweep(false)
  for (const path of leftovers) assert.equal(fs.existsSync(path), false, path)
  assert.equal(fs.existsSync(newest), true)
})

test('finds Terraform provider copies but not cache links, and keeps the rest of .terraform', (t) => {
  const root = fixture(t)
  const copied = join(root, 'app', 'infra', '.terraform')
  fs.mkdirSync(
    join(copied, 'providers', 'registry', 'hashicorp', 'null', '3.3.2', 'darwin_arm64'),
    {
      recursive: true,
    },
  )
  fs.writeFileSync(
    join(
      copied,
      'providers',
      'registry',
      'hashicorp',
      'null',
      '3.3.2',
      'darwin_arm64',
      'terraform-provider-null',
    ),
    'bin',
  )
  fs.writeFileSync(join(copied, 'environment'), 'production')
  const linked = join(root, 'app', 'linked', '.terraform', 'providers', 'registry')
  fs.mkdirSync(linked, { recursive: true })
  fs.symlinkSync(join(copied, 'providers'), join(linked, 'null'))
  fs.mkdirSync(join(root, 'app', 'node_modules', 'pkg', '.terraform', 'providers'), {
    recursive: true,
  })
  fs.writeFileSync(join(root, 'app', 'node_modules', 'pkg', '.terraform', 'providers', 'x'), 'bin')

  const renamed = join(root, 'app', 'other', '.check-tfdata', 'providers')
  fs.mkdirSync(join(renamed, 'registry.terraform.io'), { recursive: true })
  fs.writeFileSync(join(renamed, 'registry.terraform.io', 'terraform-provider-aws'), 'bin')
  const source = join(root, 'app', 'src', 'providers', 'registry.terraform.io')
  fs.mkdirSync(source, { recursive: true })
  fs.writeFileSync(join(source, 'index.ts'), '')

  assert.deepEqual(copiedTerraformProviders([root]).sort(), [join(copied, 'providers'), renamed])
})

test('keeps the newest two Playwright builds of each browser', (t) => {
  const root = fixture(t)
  for (const name of [
    'chromium-1100',
    'chromium-1187',
    'chromium-1200',
    'firefox-1490',
    'ffmpeg-1011',
  ]) {
    fs.mkdirSync(join(root, name))
  }
  fs.writeFileSync(join(root, '.links'), '')
  assert.deepEqual(stalePlaywrightBuilds(root), [join(root, 'chromium-1100')])
})

test('finds DerivedData projects no build touched for two weeks, never the shared module cache', (t) => {
  const root = fixture(t)
  const old = join(root, 'App-abc')
  const fresh = join(root, 'Other-def')
  const shared = join(root, 'ModuleCache.noindex')
  for (const dir of [old, fresh, shared]) fs.mkdirSync(dir)
  fs.writeFileSync(join(old, 'info.plist'), '')
  age(join(old, 'info.plist'), 30 * DAY)
  age(old, 30 * DAY)
  age(shared, 30 * DAY)
  assert.deepEqual(staleDerivedData(root, { now: NOW }), [old])
})

test('a DerivedData project with a recent build log is not stale, however old its folder', (t) => {
  const root = fixture(t)
  const project = join(root, 'App-xyz')
  fs.mkdirSync(join(project, 'Logs', 'Build'), { recursive: true })
  fs.writeFileSync(join(project, 'info.plist'), '')
  age(join(project, 'info.plist'), 30 * DAY)
  age(project, 30 * DAY)
  age(join(project, 'Logs', 'Build'), 1 * DAY)
  assert.deepEqual(staleDerivedData(root, { now: NOW }), [])
})

test('a folder that came into use after it was found is kept', (t) => {
  const root = fixture(t)
  const [idle, busy] = ['idle', 'busy'].map((name) => {
    fs.mkdirSync(join(root, name))
    return join(root, name)
  })
  const lines = []
  removePaths('caches', [idle, busy], {
    dryRun: false,
    write: (line) => lines.push(line),
    still: (path) => path !== busy,
  })
  assert.equal(fs.existsSync(idle), false)
  assert.equal(fs.existsSync(busy), true)
  assert.match(lines.at(-1), /removed 1 of 2/)
})

test('a module cache nobody can size is left alone', (t) => {
  const lines = []
  const modCache = fixture(t)
  const calls = []
  const exec = (command, args) => {
    calls.push([command, ...args].join(' '))
    if (command === 'go') return `${modCache}\n`
    throw Object.assign(new Error('spawn du ENOENT'), { code: 'ENOENT' })
  }
  trimGoModCache({
    dryRun: false,
    env: { GO_MODCACHE_MAX_GIB: '0' },
    exec,
    write: (line) => lines.push(line),
  })
  assert.equal(calls.includes('go clean -modcache'), false)
  assert.doesNotMatch(lines.join('\n'), /GiB/, 'claims no size')
})

test('worktrees are left alone when the Bazel servers using them are unknown', (t) => {
  const { home, env, system } = host(t)
  let reaped = false
  const failed = run({
    env,
    home,
    os: 'linux',
    exec: () => {
      throw Object.assign(new Error('missing'), { code: 'ENOENT' })
    },
    write: () => {},
    reap: () => {
      reaped = true
    },
    system: {
      ...system,
      get bazel() {
        throw new Error('no such user')
      },
    },
  })
  assert.equal(reaped, false)
  assert.deepEqual(failed, ['bazel output roots', 'worktrees'])
})

test('keeps an npx package that a process runs from, by open file or by command line', (t) => {
  const root = fixture(t)
  const [idle, held, serving] = ['idle', 'held', 'serving'].map((name) => join(root, name))
  for (const dir of [idle, held, serving]) fs.mkdirSync(dir)
  const usage = {
    open: [join(held, 'node_modules', 'native.node')],
    commands: [`node ${serving}/node_modules/.bin/mcp-remote https://example.com`],
  }
  assert.deepEqual(unusedNpxPackages(root, usage), [idle])
  assert.deepEqual(unusedNpxPackages(root, { ...usage, open: null }), [], 'open files are unknown')
  assert.deepEqual(unusedNpxPackages(root, { ...usage, commands: null }), [], 'ps failed')
})

test('finds forgotten mktemp folders in ~/.cache, and nothing else there', (t) => {
  const home = fixture(t)
  const forgotten = join(home, '.cache', 'tmp.Rf8MRBnsPx')
  for (const dir of [forgotten, join(home, '.cache', 'uv')]) {
    fs.mkdirSync(dir, { recursive: true })
    fs.writeFileSync(join(dir, 'file'), 'x')
  }
  assert.deepEqual(forgottenMktempDirs(home, { now: Date.now() + 3 * DAY, open: [] }), [forgotten])
})

test('session folders go after three idle days, unless one holds a checkout or an open file', (t) => {
  const root = fixture(t)
  const add = (...parts) => {
    const file = join(root, ...parts)
    fs.mkdirSync(join(file, '..'), { recursive: true })
    fs.writeFileSync(file, 'x')
    return file
  }
  add('review-12', 'logs', 'out.log')
  add('clone', 'repo', '.git', 'HEAD')
  add('loose-report.md')
  const open = [add('serving', 'bin', 'server')]
  const at = (days) => idleSessionFolders(root, { now: Date.now() + days * DAY, open })
  assert.deepEqual(at(2.5), [])
  assert.deepEqual(at(3.5), [join(root, 'review-12')])
})

test('a run evicts old entries from a Go cache kept in a session temp folder', (t) => {
  const { home, env, system } = host(t)
  const cache = join(home, 'builds', 'app', 'tmp', 'review', 'cache')
  const entry = join(cache, 'ab', `${'ab'.repeat(32)}-d`)
  fs.mkdirSync(join(entry, '..'), { recursive: true })
  fs.writeFileSync(entry, 'x')
  fs.writeFileSync(
    join(cache, 'README'),
    'This directory holds cached build artifacts from the Go build system.\n',
  )
  const old = new Date(Date.now() - 5 * DAY)
  fs.utimesSync(entry, old, old)
  run({ env, home, os: 'linux', exec: noTools, write: () => {}, reap, system })
  assert.equal(fs.existsSync(entry), false)
})
