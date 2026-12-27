// Finds what agent sessions leave behind under home, and tells what a running one still uses.

import { execFileSync } from 'node:child_process'
import * as fs from 'node:fs'
import { join, sep } from 'node:path'

import { readdir } from './disk-fs-lib.mjs'
import { idleScratchDirs, openPaths } from './idle-scratch-dirs.mjs'

const DAY = 24 * 60 * 60 * 1000
const MKTEMP_NAME = /^tmp\.[A-Za-z0-9]{10}$/

/**
 * A check that nothing under a path is open, so no terraform command is running its providers. One
 * listing takes seconds and a host can hold a hundred copies, so each serves for `maxAgeMs`.
 */
export function openFileCheck({ maxAgeMs = 10 * 1000 } = {}) {
  /** @type {string[] | null} */
  let open = null
  let listedMs = -Infinity
  return (path) => {
    if (Date.now() - listedMs > maxAgeMs) {
      open = openPaths()
      listedMs = Date.now()
    }
    return open !== null && !open.some((held) => held === path || held.startsWith(path + sep))
  }
}

/**
 * Packages in npm's npx cache that no process runs from. An MCP server started with npx runs out of
 * its folder for as long as its session lives, so deleting one breaks that session.
 * @param {string} root
 * @param {{ open?: string[] | null, commands?: string[] | null }} [options]
 */
export function unusedNpxPackages(root, { open = openPaths(), commands = processCommands() } = {}) {
  if (open === null || commands === null) return []
  return readdir(fs, root)
    .map((name) => join(root, name))
    .filter((path) => {
      const inside = path + sep
      return (
        !open.some((held) => held === path || held.startsWith(inside)) &&
        !commands.some((command) => command.includes(inside))
      )
    })
}

/** Command line of every process, or null when ps cannot say. */
function processCommands() {
  try {
    const out = execFileSync('ps', ['-axww', '-o', 'args='], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
      maxBuffer: 256 << 20,
    })
    return out.split('\n').filter(Boolean)
  } catch {
    return null
  }
}

/** ~/builds/<app>/tmp, where agent sessions point TMPDIR to keep off a small /tmp. */
export function sessionTempRoots(home) {
  const builds = join(home, 'builds')
  return readdir(fs, builds).map((app) => join(builds, app, 'tmp'))
}

/**
 * Folders in a session temp root that nothing has touched for three days. A day longer than /tmp gets,
 * because agents leave files here and name the folder in a report someone may still have to read.
 */
export function idleSessionFolders(root, options = {}) {
  return idleScratchDirs(root, { minIdleMs: 3 * DAY, ...options })
}

/** `mktemp -d` folders forgotten in ~/.cache. */
export function forgottenMktempDirs(home, options = {}) {
  return idleScratchDirs(join(home, '.cache'), { ...options, names: MKTEMP_NAME })
}
