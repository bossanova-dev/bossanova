import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { test } from 'node:test'

import { BACKGROUND_ENV, coalesce, isWatched, launchEnv, projectInputs } from './macos-dev.mjs'

test('only app and BossanovaKit sources rebuild the app', () => {
  assert.equal(isWatched('services/macos/Sources/BossUI/RootView.swift'), true)
  assert.equal(isWatched('services/macos/App/Info.plist'), true)
  assert.equal(isWatched('services/macos/project.yml'), true)
  assert.equal(isWatched('lib/bossanova-kit/Sources/BossCore/Session.swift'), true)
  assert.equal(isWatched('lib/bossanova-kit/Package.swift'), true)

  assert.equal(isWatched('services/macos/build/Build/Products/Debug/Bossanova.app/x'), false)
  assert.equal(isWatched('services/macos/Bossanova.xcodeproj/project.pbxproj'), false)
  assert.equal(isWatched('services/macos/Tests/BossUITests/AppModelTests.swift'), false)
  assert.equal(isWatched('services/macos/Package.resolved'), false)
  assert.equal(isWatched('lib/bossanova-kit/.build/debug/BossCore.o'), false)
  assert.equal(isWatched('services/macos/Sources/BossUI/.RootView.swift.swp'), false)
})

test('edits during a build collapse into exactly one more build', async () => {
  let runs = 0
  /** @type {() => void} */
  let finishFirst = () => {}
  const first = new Promise((resolve) => {
    finishFirst = () => resolve(undefined)
  })
  const trigger = coalesce(async () => {
    runs += 1
    if (runs === 1) await first
  })

  const done = trigger()
  trigger()
  trigger()
  trigger()
  finishFirst()
  await done
  assert.equal(runs, 2)

  await trigger()
  assert.equal(runs, 3)
})

test('a failed build leaves the trigger usable', async () => {
  let runs = 0
  const trigger = coalesce(async () => {
    runs += 1
    if (runs === 1) throw new Error('build failed')
  })
  await assert.rejects(trigger())
  await trigger()
  assert.equal(runs, 2)
})

test('the Xcode project regenerates when App/ gains a file or project.yml changes, not on edits', () => {
  const root = mkdtempSync(path.join(tmpdir(), 'macos-dev-'))
  try {
    mkdirSync(path.join(root, 'services/macos/App'), { recursive: true })
    writeFileSync(path.join(root, 'services/macos/project.yml'), 'name: Bossanova\n')
    writeFileSync(path.join(root, 'services/macos/App/BossanovaApp.swift'), 'struct A {}\n')
    const before = projectInputs(root)

    writeFileSync(path.join(root, 'services/macos/App/BossanovaApp.swift'), 'struct B {}\n')
    assert.equal(projectInputs(root), before)

    writeFileSync(path.join(root, 'services/macos/App/Intents.swift'), '')
    const added = projectInputs(root)
    assert.notEqual(added, before)

    writeFileSync(path.join(root, 'services/macos/project.yml'), 'name: Bossanova2\n')
    assert.notEqual(projectInputs(root), added)
  } finally {
    rmSync(root, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('a relaunch stays behind the app in front unless Bossanova was in front', () => {
  const env = { PATH: '/usr/bin' }
  const background = (launch) => launchEnv({ env, ...launch })[BACKGROUND_ENV] === '1'
  assert.equal(background({ relaunch: false, frontBundle: 'com.apple.Terminal' }), false)
  assert.equal(background({ relaunch: true, frontBundle: 'com.apple.Terminal' }), true)
  assert.equal(background({ relaunch: true, frontBundle: '' }), true)
  assert.equal(background({ relaunch: true, frontBundle: 'dev.bossanova.mac' }), false)
  assert.equal(launchEnv({ env, relaunch: true, frontBundle: 'x' }).PATH, '/usr/bin')
})
