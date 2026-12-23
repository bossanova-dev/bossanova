#!/usr/bin/env node
import { tempDir } from '../test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import * as fs from 'node:fs'
import { join, relative } from 'node:path'
import test from 'node:test'

import {
  frameworkUsage,
  isIdleFrameworkCache,
  staleFrameworkCaches,
  tempGoCaches,
} from './build-cache-finders.mjs'
import { GOLANGCI_CACHE_SIGNATURE, GO_CACHE_SIGNATURE } from './clean-go-build-cache.mjs'
import { trimTempGoCaches } from './recover-disk-space.mjs'

const NOW = Date.UTC(2026, 9, 20)
const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR

const fixture = (t) => fs.realpathSync(tempDir('build-cache-finders-', t))

function age(path, ms) {
  fs.utimesSync(path, new Date(NOW - ms), new Date(NOW - ms))
}

function goCache(dir, signature = GO_CACHE_SIGNATURE) {
  fs.mkdirSync(join(dir, 'ab'), { recursive: true })
  fs.writeFileSync(join(dir, 'README'), `${signature}\n`)
  return dir
}

function entry(dir, id, ms) {
  const path = join(dir, 'ab', `${String(id).padStart(64, '0')}-d`)
  fs.writeFileSync(path, 'x')
  age(path, ms)
  return path
}

test('finds caches one or two folders down, and only ones with a cache signature', (t) => {
  const root = fixture(t)
  const outside = goCache(join(fixture(t), 'elsewhere'))
  const top = goCache(join(root, 'gocache'))
  const nested = goCache(join(root, 'session', 'lint'), GOLANGCI_CACHE_SIGNATURE)
  goCache(join(root, 'a', 'b', 'too-deep'))
  goCache(join(root, 'other-tool'), 'This directory holds somebody else.')
  const configured = goCache(join(root, 'configured'))
  fs.symlinkSync(outside, join(root, 'link'))
  fs.symlinkSync(root, join(fixture(t), 'alias'))

  const found = (options) =>
    tempGoCaches([root, root, join(root, 'missing')], { exclude: [configured], ...options })
  assert.deepEqual(
    found()
      .map(({ dir }) => relative(root, dir))
      .sort(),
    [relative(root, top), relative(root, nested)].sort(),
  )
  assert.equal(found().find(({ dir }) => dir === nested)?.signature, GOLANGCI_CACHE_SIGNATURE)
  assert.deepEqual(found({ uid: fs.lstatSync(root).uid + 1 }), [])
})

test('evicts temp cache entries unused for two hours, sparing the configured caches', (t) => {
  const home = fixture(t)
  const root = join(home, 'tmp')
  const forgotten = goCache(join(root, 'forgotten'))
  const lint = goCache(join(root, 'lint'), GOLANGCI_CACHE_SIGNATURE)
  const configured = goCache(join(root, 'configured'))
  const configuredLint = goCache(join(root, 'configured-lint'), GOLANGCI_CACHE_SIGNATURE)
  const stale = [entry(forgotten, 1, 3 * HOUR), entry(lint, 2, 3 * HOUR)]
  const recent = entry(forgotten, 3, 90 * 60 * 1000)
  const kept = [recent, entry(configured, 4, 3 * HOUR), entry(configuredLint, 5, 3 * HOUR)]
  const trim = (dryRun) =>
    trimTempGoCaches({
      dryRun,
      home,
      os: 'linux',
      env: { GOLANGCI_LINT_CACHE: configuredLint, BOSS_GOLANGCI_SLOT_DIR: join(home, 'slots') },
      exec: () => `${configured}\n`,
      write: () => {},
      roots: [root],
      now: NOW,
    })

  trim(true)
  for (const path of stale) assert.equal(fs.existsSync(path), true, 'a dry run removes nothing')
  trim(false)
  for (const path of stale) assert.equal(fs.existsSync(path), false, path)
  for (const path of kept) assert.equal(fs.existsSync(path), true, path)
})

function folder(root, path, ms, childMs = ms) {
  const dir = join(root, path)
  fs.mkdirSync(dir, { recursive: true })
  fs.writeFileSync(join(dir, 'build'), 'x')
  age(join(dir, 'build'), childMs)
  age(dir, ms)
  return dir
}

test('finds framework caches no build has written for 14 days, in active checkouts too', (t) => {
  const root = fixture(t)
  const repo = join(root, 'repo')
  const git = (...args) => execFileSync('git', args, { cwd: repo, stdio: 'ignore' })
  fs.mkdirSync(repo)
  git('init', '-q', '-b', 'main')
  git('config', 'user.email', 'test@example.com')
  git('config', 'user.name', 'Test')
  git('config', 'commit.gpgsign', 'false')
  fs.writeFileSync(join(repo, '.gitignore'), '.next/\n.cache/\n')
  for (const path of ['web', 'site', 'tool', 'fresh', 'building', 'kept']) {
    fs.mkdirSync(join(repo, path))
    fs.writeFileSync(join(repo, path, 'source'), '')
  }
  fs.writeFileSync(join(repo, 'site', 'gatsby-config.ts'), '')
  git('add', '.')
  git('add', '--force', '--', '.gitignore')
  git('commit', '-q', '-m', 'init')
  const linked = join(root, 'linked')
  git('worktree', 'add', '-q', '-b', 'side', linked)

  const next = folder(repo, 'web/.next', 15 * DAY)
  const gatsby = folder(repo, 'site/.cache', 15 * DAY)
  folder(repo, 'tool/.cache', 90 * DAY)
  folder(repo, 'fresh/.next', 13 * DAY)
  folder(repo, 'building/.next', 90 * DAY, DAY)
  const inLinked = folder(linked, 'web/.next', 15 * DAY)
  // Not ignored, so it may be somebody's only copy.
  fs.writeFileSync(join(repo, 'kept', '.gitignore'), '!.next/\n')
  folder(repo, 'kept/.next', 90 * DAY)

  const found = (cwds, servers = []) =>
    staleFrameworkCaches([root], { now: NOW, usage: { cwds, servers } }).sort()
  const all = [next, gatsby, inLinked].sort()
  assert.deepEqual(found([]), all)
  assert.deepEqual(found([repo]), all, 'a shell at the root')
  assert.deepEqual(found([join(repo, 'web')]), [gatsby, inLinked].sort(), 'a server in the project')
  assert.deepEqual(found([repo], [repo]), [inLinked], 'a server started from the root')
  assert.deepEqual(staleFrameworkCaches([root], { now: NOW, usage: null }), [], 'nobody can say')
  const missing = { now: NOW, usage: { cwds: [], servers: [] } }
  assert.deepEqual(staleFrameworkCaches([join(root, 'missing')], missing), [])
})

// Three processes, `served` being the folder lsof gives for the framework server among them.
function processes(
  served,
  { proc = [], ps = '  11 next-server (v15.1.0)\n  12 -zsh\n  13 vim /repo/docs/next.md\n' } = {},
) {
  const outputs = {
    ps,
    lsof: `${served ? `p11\nfcwd\nn${served}\n` : ''}p12\nfcwd\nn/c\np13\nfcwd\nn/d\n`,
  }
  return frameworkUsage({ exec: (command) => outputs[command], proc: () => new Map(proc) })
}

test('tells framework servers from other processes, by lsof or else by /proc', (t) => {
  const project = join(fixture(t), 'José')
  fs.mkdirSync(project)
  fs.writeFileSync(join(project, 'package.json'), '{}')
  const expected = { cwds: ['/c', '/d', project], servers: [project] }
  const sorted = (usage) => ({ ...usage, cwds: usage?.cwds.sort() })
  assert.deepEqual(sorted(processes(project)), expected)
  // `é` as lsof writes it without a UTF-8 locale.
  const escaped = Buffer.from(project)
    .toString('latin1')
    .replace(/[\x80-\xff]/g, (byte) => `\\x${byte.charCodeAt(0).toString(16)}`)
  assert.deepEqual(sorted(processes(escaped)), expected)
  assert.deepEqual(sorted(processes('', { proc: [['11', project]] })), expected)
  assert.deepEqual(processes('', { ps: '  12 -zsh\n' })?.servers, [])
})

test('gives up when a server cannot be placed, or without lsof or ps', (t) => {
  const project = fixture(t)
  const without = (missing) => {
    const exec = (command) => {
      if (command === missing) throw Object.assign(new Error(), { code: 'ENOENT' })
      return command === 'ps' ? '  12 -zsh\n' : 'p12\nfcwd\nn/c\n'
    }
    return frameworkUsage({ exec, proc: () => new Map() })
  }
  assert.deepEqual(without(''), { cwds: ['/c'], servers: [] })
  assert.equal(without('lsof'), null)
  assert.equal(without('ps'), null)
  assert.equal(processes(''), null, 'lsof left the server out')
  assert.equal(processes('/'), null, 'started by a service manager')
  assert.equal(processes(project), null, 'started outside any project')
})

test('a server holds its build however the accents in the folder name are encoded', (t) => {
  const onDisk = join(fixture(t), 'cafe\u0301')
  fs.mkdirSync(onDisk)
  const cache = folder(onDisk, '.next', 15 * DAY)
  // Only a filesystem that treats both spellings as one name can be asked by the other.
  const asked = fs.existsSync(cache.normalize('NFC')) ? cache.normalize('NFC') : cache
  const idle = (cwds) => isIdleFrameworkCache(asked, { now: NOW, usage: { cwds, servers: [] } })
  assert.equal(idle([]), true)
  assert.equal(idle([fs.realpathSync.native(onDisk)]), false)
})
