// Filesystem reads shared by recover-disk-space and its finders. A path that is missing or that
// this user may not list reads as empty, so one odd folder never ends a cleanup.

import * as fs from 'node:fs'

const ABSENT = ['ENOENT', 'ENOTDIR']
const UNREADABLE = [...ABSENT, 'EACCES', 'EPERM']
const DU_TIMEOUT_MS = 10 * 60 * 1000

export function lstat(fsImpl, path) {
  try {
    return fsImpl.lstatSync(path)
  } catch (error) {
    if (ABSENT.includes(error.code)) return null
    throw error
  }
}

export function readdir(fsImpl, path) {
  try {
    return fsImpl.readdirSync(path)
  } catch (error) {
    if (UNREADABLE.includes(error.code)) return []
    throw error
  }
}

export function readText(fsImpl, path) {
  try {
    return fsImpl.readFileSync(path, 'utf8').trim()
  } catch (error) {
    if (UNREADABLE.includes(error.code)) return ''
    throw error
  }
}

export function compareVersions(a, b) {
  const left = a.split('.').map(Number)
  const right = b.split('.').map(Number)
  for (let i = 0; i < Math.max(left.length, right.length); i++) {
    const delta = (left[i] ?? 0) - (right[i] ?? 0)
    if (delta !== 0) return delta
  }
  return 0
}

/**
 * The paths in `lsof -Fn` output. Without a UTF-8 locale, as under launchd, lsof writes each other
 * byte of a name as \xHH, which would match no real path.
 */
export function lsofPaths(text) {
  return text
    .split('\n')
    .filter((line) => line.startsWith('n/'))
    .map((line) =>
      line
        .slice(1)
        .replace(/(?:\\x[0-9a-f]{2})+/gi, (run) =>
          Buffer.from(run.replaceAll('\\x', ''), 'hex').toString('utf8'),
        ),
    )
}

/**
 * Working directory by pid from Linux's /proc, and nothing elsewhere. lsof there leaves out a process
 * whose name holds an unclosed bracket, as `next-server (v16.4.2)` does once cut to 15 characters.
 * @returns {Map<string, string>}
 */
export function procCwds(fsImpl = fs) {
  const cwds = new Map()
  for (const pid of readdir(fsImpl, '/proc')) {
    if (!/^\d+$/.test(pid)) continue
    try {
      cwds.set(pid, fsImpl.readlinkSync(`/proc/${pid}/cwd`))
    } catch {
      // Another user's process, or one that has ended.
    }
  }
  return cwds
}

/** Bytes under `path` as `du` counts them, or null when du is missing, timed out or said nothing. */
export function duBytes(exec, path) {
  let out
  try {
    out = exec('du', ['-sk', path], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
      timeout: DU_TIMEOUT_MS,
    })
  } catch (error) {
    // du exits nonzero when it cannot read one folder, after printing the total of the rest.
    out = error.stdout
  }
  const kib = /^(\d+)\t/.exec(String(out ?? ''))
  return kib ? Number(kib[1]) * 1024 : null
}
