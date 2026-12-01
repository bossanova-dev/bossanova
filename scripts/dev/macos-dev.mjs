#!/usr/bin/env node

// `make macos-dev`: rebuilds Bossanova.app whenever the Mac app's or BossanovaKit's sources change
// and relaunches it. Swift cannot swap code into a running app without injection tooling, so each
// rebuild restarts the app. A failed build leaves the running app alone. The app inherits this
// process's environment, so `BOSS_FAKE_BACKEND=1 make macos-dev` runs it against the preview world.

import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { readdirSync, readFileSync, watch } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const APP_BINARY =
  'services/macos/build/Build/Products/Debug/Bossanova.app/Contents/MacOS/Bossanova'
const WATCH_ROOTS = ['services/macos', 'lib/bossanova-kit']
export const WATCHED = [
  'services/macos/App/',
  'services/macos/Sources/',
  'services/macos/Package.swift',
  'services/macos/project.yml',
  'lib/bossanova-kit/Sources/',
  'lib/bossanova-kit/Package.swift',
]
const DEBOUNCE_MS = 200
const QUIT_GRACE_MS = 5000
const BUNDLE_ID = 'dev.bossanova.mac'
/** Set for a relaunch the app makes without taking the front from whatever the person is using. */
export const BACKGROUND_ENV = 'BOSS_LAUNCH_IN_BACKGROUND'

/**
 * The environment for a launch: a relaunch stays behind the app in front unless Bossanova was the
 * one in front. The first launch is the one the person asked for, so it comes forward.
 * @param {{ relaunch: boolean, frontBundle: string, env: NodeJS.ProcessEnv }} launch
 */
export function launchEnv({ relaunch, frontBundle, env }) {
  if (!relaunch || frontBundle === BUNDLE_ID) return env
  return { ...env, [BACKGROUND_ENV]: '1' }
}

/** The bundle id of the app in front, or "" when it cannot be read. */
function frontBundle() {
  try {
    const front = execFileSync('lsappinfo', ['front'], { encoding: 'utf8' }).trim()
    const info = execFileSync('lsappinfo', ['info', '-only', 'bundleid', front], {
      encoding: 'utf8',
    })
    return /"CFBundleIdentifier"="([^"]*)"/.exec(info)?.[1] ?? ''
  } catch {
    return ''
  }
}

/**
 * Whether a change to this repository-relative path should rebuild the app.
 * @param {string} rel
 */
export function isWatched(rel) {
  if (rel.split('/').some((part) => part.startsWith('.'))) return false
  return WATCHED.some((w) => (w.endsWith('/') ? rel.startsWith(w) : rel === w))
}

/**
 * Runs `task` on every trigger, never two at once. Triggers that arrive while it runs collapse
 * into one more run after it, so the last edit is always built.
 * @param {() => Promise<void>} task
 * @returns {() => Promise<void>}
 */
export function coalesce(task) {
  /** @type {Promise<void> | null} */
  let running = null
  let again = false
  return () => {
    if (running) {
      again = true
      return running
    }
    running = (async () => {
      try {
        do {
          again = false
          await task()
        } while (again)
      } finally {
        running = null
      }
    })()
    return running
  }
}

/**
 * The inputs XcodeGen reads: project.yml and the files under App/. The Swift packages find their
 * own new files, but the app target's file list is fixed when the project is generated.
 * @param {string} root
 */
export function projectInputs(root) {
  const app = path.join(root, 'services/macos/App')
  const files = readdirSync(app, { recursive: true, encoding: 'utf8' }).sort()
  return [readFileSync(path.join(root, 'services/macos/project.yml'), 'utf8'), ...files].join('\n')
}

/**
 * Builds the app through the Makefile's own target, regenerating the Xcode project only when asked.
 * @param {boolean} regenerate
 * @returns {Promise<boolean>}
 */
async function build(regenerate) {
  const args = regenerate ? ['macos-build'] : ['-o', 'macos-project', 'macos-build']
  const child = spawn('make', ['--no-print-directory', ...args], { cwd: ROOT, stdio: 'inherit' })
  const [code] = await once(child, 'exit')
  return code === 0
}

function main() {
  parseArgs({ options: {}, strict: true })

  /** @type {import('node:child_process').ChildProcess | null} */
  let app = null
  /** @type {string | null} */
  let builtInputs = null

  const stopApp = async () => {
    const old = app
    app = null
    if (!old || old.exitCode !== null || old.signalCode !== null) return
    const exited = once(old, 'exit')
    old.kill('SIGTERM')
    const timer = setTimeout(() => old.kill('SIGKILL'), QUIT_GRACE_MS)
    await exited
    clearTimeout(timer)
  }

  /** @param {NodeJS.ProcessEnv} env */
  const startApp = (env) => {
    const child = spawn(path.join(ROOT, APP_BINARY), [], { stdio: 'inherit', env })
    child.on('error', (err) => console.log(`macos-dev: the app did not start: ${err.message}`))
    child.on('exit', (code, signal) => {
      if (app !== child) return
      app = null
      console.log(`macos-dev: the app exited (${signal ?? code}); save a file to relaunch it`)
    })
    app = child
  }

  const rebuild = coalesce(async () => {
    const inputs = projectInputs(ROOT)
    const regenerate = inputs !== builtInputs
    const started = Date.now()
    console.log(`macos-dev: building${regenerate ? ' (regenerating the Xcode project)' : ''}`)
    if (!(await build(regenerate))) {
      console.log('macos-dev: the build failed; the running app is unchanged')
      return
    }
    builtInputs = inputs
    console.log(`macos-dev: built in ${((Date.now() - started) / 1000).toFixed(1)}s, relaunching`)
    const env = launchEnv({ relaunch: app !== null, frontBundle: frontBundle(), env: process.env })
    await stopApp()
    startApp(env)
  })

  const rebuildReporting = () => {
    rebuild().catch((/** @type {Error} */ err) => console.log(`macos-dev: ${err.message}`))
  }

  /** @type {NodeJS.Timeout | undefined} */
  let debounce
  for (const dir of WATCH_ROOTS) {
    watch(path.join(ROOT, dir), { recursive: true }, (_event, filename) => {
      if (!filename || !isWatched(`${dir}/${filename}`)) return
      clearTimeout(debounce)
      debounce = setTimeout(rebuildReporting, DEBOUNCE_MS)
    })
  }

  for (const signal of /** @type {const} */ (['SIGINT', 'SIGTERM'])) {
    process.on(signal, () => {
      void stopApp().then(() => process.exit(0))
    })
  }

  console.log(`macos-dev: watching ${WATCHED.join(', ')}`)
  rebuildReporting()
}

if (isMainModule(import.meta.url)) main()
