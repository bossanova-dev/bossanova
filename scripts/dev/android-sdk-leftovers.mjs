// Finds NDK releases the Android SDK can fetch again.

import * as fs from 'node:fs'
import { homedir, platform } from 'node:os'
import { join, sep } from 'node:path'

import { compareVersions, lstat, readdir } from './disk-fs-lib.mjs'
import { openPaths } from './idle-scratch-dirs.mjs'

const DAY = 24 * 60 * 60 * 1000
// A project pinned to a removed NDK fetches it again, so this caps that to once a month.
const MIN_INSTALL_AGE_MS = 30 * DAY
const NDK_VERSION = /^\d+(\.\d+)+$/

/** @param {{ env?: NodeJS.ProcessEnv, home?: string, os?: NodeJS.Platform }} [options] */
export function androidSdkRoot({ env = process.env, home = homedir(), os = platform() } = {}) {
  return (
    env.ANDROID_HOME ||
    env.ANDROID_SDK_ROOT ||
    (os === 'darwin' ? join(home, 'Library', 'Android', 'sdk') : join(home, 'Android', 'Sdk'))
  )
}

/**
 * Every complete NDK but the newest that this user installed at least 30 days ago and no process
 * has open. A download that failed holds no source.properties, and must not pass for the newest.
 * @param {string} sdk
 * @param {{ now?: number, uid?: number, open?: () => string[] | null }} [options]
 */
export function staleNdks(
  sdk,
  { now = Date.now(), uid = process.getuid?.(), open = openPaths } = {},
) {
  try {
    const root = fs.realpathSync(join(sdk, 'ndk'))
    const old = readdir(fs, root)
      .filter((name) => NDK_VERSION.test(name) && lstat(fs, join(root, name))?.isDirectory())
      .filter((name) => lstat(fs, join(root, name, 'source.properties'))?.isFile())
      .sort(compareVersions)
      .slice(0, -1)
      .map((version) => join(root, version))
      .filter((path) => {
        const stat = fs.lstatSync(path)
        return (uid === undefined || stat.uid === uid) && now - stat.mtimeMs >= MIN_INSTALL_AGE_MS
      })
    if (old.length === 0) return []
    const held = open()
    if (held === null) return []
    return old.filter((path) => !held.some((file) => file === path || file.startsWith(path + sep)))
  } catch {
    // No SDK here, or one this user cannot read.
    return []
  }
}
