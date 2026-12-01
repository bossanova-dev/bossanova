import assert from 'node:assert/strict'
import { test } from 'node:test'

import { compare, normalize } from './macos-parity-compare.mjs'

const item = (role, name, x, y, w = 80, h = 20) => ({ role, name, x, y, w, h })

test('words compare without case, punctuation or a spelled-out ellipsis', () => {
  assert.equal(normalize('Other comments…'), 'other comments...')
  assert.equal(normalize('Sessions, 9'), 'sessions 9')
  assert.equal(normalize('fresh-claim #12644 · +292 −24'), 'fresh-claim #12644 +292 −24')
})

test('a web element the Mac does not draw near its place is missing', () => {
  const web = [item('StaticText', 'Trash', 12, 89), item('Button', 'Claude', 1240, 900)]
  const mac = [item('Button', 'Claude', 1240, 900)]
  const { missing, extra, moved } = compare(web, mac, { web: { w: 1440, h: 1000 } })
  assert.deepEqual(
    missing.map((m) => m.name),
    ['Trash'],
  )
  assert.deepEqual(extra, [])
  assert.deepEqual(moved, [])
})

test('one Mac control holding several of the web runs of text is all of them', () => {
  const web = [
    item('StaticText', 'fresh-claim #12644', 270, 400),
    item('StaticText', 'Give invoices a due date', 270, 424),
  ]
  const mac = [
    item('Button', 'fresh-claim #12644, Give invoices a due date, Merge', 262, 395, 322, 133),
  ]
  const { missing, extra } = compare(web, mac)
  assert.deepEqual(missing, [])
  assert.deepEqual(extra, [])
})

test('the same element drawn elsewhere or at another size is moved, not missing', () => {
  const web = [item('StaticText', 'Default model', 1325, 905, 100, 20)]
  const mac = [item('StaticText', 'Default model', 1325, 933, 110, 24)]
  const { missing, moved } = compare(web, mac, {
    web: { w: 1440, h: 1000 },
    mac: { w: 1440, h: 1000 },
  })
  assert.deepEqual(missing, [])
  assert.deepEqual(
    moved.map(({ dx, dy, dw, dh }) => ({ dx, dy, dw, dh })),
    [{ dx: 0, dy: 28, dw: 10, dh: 4 }],
  )
})

test('a Mac element no web element accounts for is extra', () => {
  const { extra } = compare([], [item('StaticText', 'Replies', 1050, 80)])
  assert.deepEqual(
    extra.map((e) => e.name),
    ['Replies'],
  )
})

test('a deviation moves a region where the Mac is meant to draw it, and accepts a one-sided element', () => {
  const deviations = [
    { reason: 'below the window buttons', region: { x: 0, y: 0, w: 244, h: 900 }, dy: 28 },
    { reason: 'named handle', name: 'Resize the chat list', side: 'mac' },
  ]
  const web = [item('StaticText', 'delta', 22, 330)]
  const mac = [
    item('StaticText', 'delta', 22, 358),
    item('Unknown', 'Resize the chat list', 521, 44),
  ]
  assert.deepEqual(compare(web, mac, { deviations }), { missing: [], extra: [], moved: [] })
  const without = compare(web, mac)
  assert.equal(without.moved.length, 1)
  assert.equal(without.extra.length, 1)
})

test('elements outside the viewport are not compared', () => {
  const web = [item('StaticText', 'below the fold', 10, 950)]
  assert.deepEqual(compare(web, []).missing, [])
})

test('text matched to the control wrapping it compares only where their centres sit', () => {
  const web = [item('StaticText', 'New session', 1340, 14, 74, 16)]
  const mac = [item('Button', 'New session', 1321, 8, 111, 28)]
  assert.deepEqual(compare(web, mac).moved, [])
})
