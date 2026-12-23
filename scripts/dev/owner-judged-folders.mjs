// Big folders only their owner can judge. Reading a file need not update its access time, so
// nothing proves one unused: they are reported with their size and never removed.

import * as fs from 'node:fs'
import { join } from 'node:path'

import { androidSdkRoot } from './android-sdk-leftovers.mjs'
import { GiB, formatGiB } from './clean-go-build-cache.mjs'
import { duBytes } from './disk-fs-lib.mjs'

const REPORT_BYTES = 5 * GiB

/**
 * `path` is null where the folder does not exist on that OS; `removal` says how to remove part of it
 * when deleting files by hand would not do.
 * @typedef {{ env: NodeJS.ProcessEnv, home: string, os: NodeJS.Platform }} Host
 * @type {Array<{ label: string, path: (host: Host) => string | null, removal?: string }>}
 */
export const OWNER_JUDGED = [
  {
    label: 'hugging face models',
    path: ({ env, home }) =>
      env.HF_HUB_CACHE ||
      join(env.HF_HOME || join(env.XDG_CACHE_HOME || join(home, '.cache'), 'huggingface'), 'hub'),
  },
  {
    label: 'ollama models',
    path: ({ env, home }) => env.OLLAMA_MODELS || join(home, '.ollama', 'models'),
  },
  {
    label: 'android emulators',
    path: ({ env, home }) =>
      env.ANDROID_AVD_HOME || join(env.ANDROID_USER_HOME || join(home, '.android'), 'avd'),
  },
  {
    // An emulator can live where no unattended run can find it, so no image is provably unused.
    label: 'android system images',
    path: (host) => join(androidSdkRoot(host), 'system-images'),
    removal: 'remove one with `sdkmanager --uninstall <package>` or in Android Studio',
  },
  {
    label: 'ios simulators',
    path: ({ home, os }) =>
      os === 'darwin' ? join(home, 'Library', 'Developer', 'CoreSimulator', 'Devices') : null,
    removal:
      'remove one with `xcrun simctl delete <device>`, since deleting its folder by hand leaves the device list wrong',
  },
]

export function reportOwnerJudged({ env, home, os, exec, write }) {
  for (const { label, path, removal } of OWNER_JUDGED) {
    const folder = path({ env, home, os })
    if (folder === null) continue
    let real
    try {
      // These are often links to a bigger disk, and du would size only the link.
      real = fs.realpathSync(folder)
    } catch {
      continue
    }
    const bytes = duBytes(exec, real)
    if (bytes === null || bytes < REPORT_BYTES) continue
    const line = `${label}: kept ${folder} (${formatGiB(bytes)}); only you know whether it is needed`
    write(removal ? `${line}; ${removal}` : line)
  }
}
