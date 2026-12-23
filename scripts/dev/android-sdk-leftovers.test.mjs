#!/usr/bin/env node
import { tempDir } from '../test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import * as fs from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'

import { androidSdkRoot, staleNdks } from './android-sdk-leftovers.mjs'

const NOW = Date.UTC(2026, 9, 20)
const DAY = 24 * 60 * 60 * 1000

const fixture = (t) => fs.realpathSync(tempDir('android-sdk-leftovers-', t))

function ndk(sdk, version, ms, { complete = true } = {}) {
  const dir = join(sdk, 'ndk', version)
  fs.mkdirSync(dir, { recursive: true })
  if (complete) fs.writeFileSync(join(dir, 'source.properties'), '')
  fs.utimesSync(dir, new Date(NOW - ms), new Date(NOW - ms))
  return dir
}

test('finds the SDK where the tools look for it', () => {
  const home = '/home/u'
  assert.equal(androidSdkRoot({ env: {}, home, os: 'darwin' }), '/home/u/Library/Android/sdk')
  assert.equal(androidSdkRoot({ env: {}, home, os: 'linux' }), '/home/u/Android/Sdk')
  assert.equal(androidSdkRoot({ env: { ANDROID_SDK_ROOT: '/b' }, home, os: 'linux' }), '/b')
  assert.equal(
    androidSdkRoot({ env: { ANDROID_HOME: '/a', ANDROID_SDK_ROOT: '/b' }, home, os: 'linux' }),
    '/a',
  )
})

test('keeps the newest NDK, any installed in the last 30 days, and anything else in the folder', (t) => {
  const sdk = fixture(t)
  const old = ndk(sdk, '9.0.1', 90 * DAY)
  ndk(sdk, '26.1.10909125', 29 * DAY)
  ndk(sdk, '27.1.12297006', 90 * DAY)
  ndk(sdk, 'notes', 90 * DAY)
  const open = () => []
  assert.deepEqual(staleNdks(sdk, { now: NOW, open }), [old])
  assert.deepEqual(staleNdks(join(sdk, 'missing'), { now: NOW, open }), [])
  assert.deepEqual(staleNdks(sdk, { now: NOW, open, uid: fs.lstatSync(sdk).uid + 1 }), [])
})

test('an NDK whose download failed is neither the newest nor removable', (t) => {
  const sdk = fixture(t)
  ndk(sdk, '25.0.1', 90 * DAY, { complete: false })
  ndk(sdk, '26.1.1', 90 * DAY)
  ndk(sdk, '27.1.1', 90 * DAY, { complete: false })
  assert.deepEqual(staleNdks(sdk, { now: NOW, open: () => [] }), [])
})

test('keeps an NDK a build has open, and every NDK when nothing can say', (t) => {
  const sdk = fixture(t)
  const busy = ndk(sdk, '25.0.1', 90 * DAY)
  const idle = ndk(sdk, '25.0.10', 90 * DAY)
  ndk(sdk, '27.1.1', 90 * DAY)
  const found = (open) => staleNdks(sdk, { now: NOW, open: () => open })
  assert.deepEqual(found([join(busy, 'toolchains', 'clang')]), [idle])
  assert.deepEqual(found(null), [])
})
