#!/usr/bin/env node
import { tempDir } from '../test-infra/test-tmpdir.mjs'

import assert from 'node:assert/strict'
import * as fs from 'node:fs'
import { basename, join } from 'node:path'
import test from 'node:test'

import { idleScratchDirs, openPaths } from './idle-scratch-dirs.mjs'

const DAY = 24 * 60 * 60 * 1000
// Files made now look three days old from here; ctime cannot be set back.
const LATER = Date.now() + 3 * DAY

function scratch(root, ...parts) {
  const file = join(root, ...parts)
  fs.mkdirSync(join(file, '..'), { recursive: true })
  fs.writeFileSync(file, 'x')
  return file
}

test('finds forgotten scratch folders and keeps any that are used, cloned or recently touched', (t) => {
  const root = fs.realpathSync(tempDir('idle-scratch-dirs-', t))
  scratch(root, 'forgotten', 'a', 'b', 'out.log')
  const held = scratch(root, 'held', 'bin', 'server')
  scratch(root, 'clone', 'repo', '.git', 'HEAD')
  scratch(root, 'bare', 'remote.git', 'HEAD')
  scratch(root, 'bare', 'remote.git', 'objects', 'pack', 'p')
  scratch(root, 'bare', 'remote.git', 'refs', 'heads', 'main')
  const edited = scratch(root, 'edited', 'deep', 'er', 'notes.md')
  fs.utimesSync(edited, new Date(LATER), new Date(LATER))
  fs.writeFileSync(join(root, 'loose-file'), 'x')

  const found = (options) =>
    idleScratchDirs(root, { now: LATER, open: [held], ...options }).map((path) => basename(path))
  assert.deepEqual(found(), ['forgotten'])
  assert.deepEqual(found({ now: Date.now() }), [], 'nothing is idle yet')
  assert.deepEqual(found({ open: null }), [], 'open files are unknown')
  assert.deepEqual(found({ uid: (process.getuid?.() ?? 0) + 1 }), [], 'another user owns them')
})

test('a folder a process works in counts as open even when lsof leaves the process out', () => {
  const open = openPaths(process.getuid?.(), () => new Map([['11', '/tmp/demo']]))
  assert.equal(open?.includes('/tmp/demo'), true)
})
