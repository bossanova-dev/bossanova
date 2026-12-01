import assert from 'node:assert/strict'
import { test } from 'node:test'

import { readIcons, renderSwift } from './macos-web-icons.mjs'

test('the web icons are read from its TypeScript source, small boxes included', async () => {
  const icons = await readIcons(`
    type Part = readonly [string, Record<string, string>]
    export const ICON_PARTS = {
      plus: [['path', { d: 'M12 5v14M5 12h14' }]],
      filter: [['path', { d: 'M1 1h2', strokeWidth: '1.5' }]],
    } as const satisfies Record<string, readonly Part[]>
    export const SMALL_ICONS: ReadonlySet<string> = new Set(['filter'])
  `)
  assert.deepEqual(Object.keys(icons.parts), ['plus', 'filter'])
  assert.deepEqual(icons.small, ['filter'])
  const swift = renderSwift(icons)
  assert.match(swift, /case plus\n {2}case filter\n/)
  assert.match(swift, /static let small: Set<WebIconName> = \[\.filter\]/)
  assert.match(
    swift,
    /WebIconPart\(tag: "path", attributes: \["d": "M1 1h2", "strokeWidth": "1\.5"\]\)/,
  )
})
