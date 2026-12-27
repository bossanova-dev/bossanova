// Finds folders that agent sessions made by hand in the shared temp directory and then forgot.
// Their names follow no pattern, so what qualifies one is that nothing in it is in use or worth
// keeping: no file touched lately at any depth, none open, no socket and no git repository, whose
// commits may exist nowhere else.

import { execFileSync } from 'node:child_process'
import * as fs from 'node:fs'
import { join, sep } from 'node:path'

import { lsofPaths, procCwds } from './disk-fs-lib.mjs'

const DAY = 24 * 60 * 60 * 1000
const BARE_REPO = ['HEAD', 'objects', 'refs']

/** Every path this user's processes hold open, or null when lsof cannot say. */
export function openPaths(uid = process.getuid?.(), proc = procCwds) {
  if (uid === undefined) return null
  let out
  try {
    out = execFileSync('lsof', ['-nP', '-u', String(uid), '-Fn'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
      maxBuffer: 256 << 20,
    })
  } catch (error) {
    // lsof exits 1 when it cannot read some process, after printing all the ones it could.
    out = String(error?.stdout ?? '')
  }
  const paths = lsofPaths(out)
  return paths.length > 0 ? [...paths, ...proc().values()] : null
}

/** True when nothing under `dir` was touched since `cutoff` and it holds no repository or socket. */
function isForgotten(dir, cutoff) {
  const stack = [dir]
  while (stack.length > 0) {
    const current = stack.pop() ?? dir
    if (fs.lstatSync(current).mtimeMs > cutoff) return false
    const entries = fs.readdirSync(current, { withFileTypes: true })
    const names = new Set(entries.map((entry) => entry.name))
    if (names.has('.git') || BARE_REPO.every((name) => names.has(name))) return false
    for (const entry of entries) {
      if (entry.isSocket()) return false
      const path = join(current, entry.name)
      if (entry.isDirectory()) stack.push(path)
      else {
        // An unpacked archive keeps its old mtimes, so ctime is what dates its arrival.
        const { mtimeMs, ctimeMs } = fs.lstatSync(path)
        if (Math.max(mtimeMs, ctimeMs) > cutoff) return false
      }
    }
  }
  return true
}

/**
 * @param {string} root
 * @param {{ now?: number, minIdleMs?: number, uid?: number, open?: string[] | null, names?: RegExp }} [options]
 */
export function idleScratchDirs(
  root,
  {
    now = Date.now(),
    minIdleMs = 2 * DAY,
    uid = process.getuid?.(),
    open = openPaths(uid),
    names = /^/,
  } = {},
) {
  if (open === null) return []
  let real
  try {
    real = fs.realpathSync(root)
  } catch {
    return []
  }
  const idle = []
  for (const name of fs.readdirSync(real)) {
    if (!names.test(name)) continue
    const path = join(real, name)
    try {
      const stat = fs.lstatSync(path)
      if (!stat.isDirectory() || stat.uid !== uid) continue
      if (open.some((held) => held === path || held.startsWith(path + sep))) continue
      if (isForgotten(path, now - minIdleMs)) idle.push(path)
    } catch {
      // A folder that vanished or cannot be read in full is left alone.
    }
  }
  return idle
}
