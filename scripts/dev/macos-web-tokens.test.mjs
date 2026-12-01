import assert from 'node:assert/strict'
import { test } from 'node:test'

import { lchToRGB, readScale, readTokens, renderSwift, swiftName } from './macos-web-tokens.mjs'

const css = `
:root {
  --H: 262;
  --bg: lch(9.471% 6.568 var(--H));
  --hair: lch(100% 0 0 / 0.106);
  --accent: #4b9df8;
  --dot: var(--accent);
  --gap: 8px;
  --soft: color-mix(in srgb, #4b9df8 18%, transparent);
}
:root[data-theme='light'] {
  --bg: lch(97.94% 0.5 var(--H));
  --hair: lch(0% 0 0 / 0.1);
}
`

test('LCH converts to the sRGB a browser draws', () => {
  assert.equal(lchToRGB(9.471, 6.568, 262), 0x151b23)
  assert.equal(lchToRGB(97.94, 0.5, 262), 0xf9f9fa)
  assert.equal(lchToRGB(100, 0, 0), 0xffffff)
})

test('light inherits the dark root where it does not override, and aliases resolve', () => {
  const byName = Object.fromEntries(readTokens(css).map((t) => [t.name, t]))
  assert.deepEqual(byName.accent.light, { rgb: 0x4b9df8, alpha: 1 })
  assert.deepEqual(byName.dot.dark, { rgb: 0x4b9df8, alpha: 1 })
  assert.deepEqual(byName.hair.light, { rgb: 0x000000, alpha: 0.1 })
  assert.deepEqual(byName.hair.dark, { rgb: 0xffffff, alpha: 0.106 })
  assert.equal(byName.bg.light.rgb, 0xf9f9fa)
  assert.equal(byName.bg.dark.rgb, 0x151b23)
})

test('only colours become tokens', () => {
  const names = readTokens(css).map((t) => t.name)
  assert.deepEqual(names.sort(), ['accent', 'bg', 'dot', 'hair'])
})

test('tokens render as Swift constants named after the web token', () => {
  const swift = renderSwift(readTokens(css))
  assert.match(
    swift,
    /\/\/\/ `--hair`\n {2}public static let hair = web\(light: 0x000000, lightAlpha: 0\.1, dark: 0xFFFFFF, darkAlpha: 0\.106\)/,
  )
  assert.match(swift, /public static let bg = web\(light: 0xF9F9FA, dark: 0x151B23\)/)
  assert.equal(swiftName('bg-sidebar'), 'bgSidebar')
  assert.equal(swiftName('text-2'), 'text2')
  assert.equal(swiftName('p-ok'), 'pOk')
})

const scaleCss = `
:root {
  --bg: #000000;
}
:root {
  --sp-8: 8px;
  --r-md: 8px;
  --r-control: var(--r-md);
  --lh-relaxed: 1.6;
  --track-tight: -0.1px;
  --fs-code: 0.9375em;
  --ease-out: cubic-bezier(0, 0, 0.2, 1);
}
:root[data-theme='light'] {
  --bg: #ffffff;
}
`

test('the scale reads every root block, follows aliases and leaves out em values', () => {
  const scale = Object.fromEntries(readScale(scaleCss).map((t) => [t.name, t.value]))
  assert.deepEqual(scale, {
    'sp-8': 8,
    'r-md': 8,
    'r-control': 8,
    'lh-relaxed': 1.6,
    'track-tight': -0.1,
  })
})

test('the scale renders as points named after the web token', () => {
  const swift = renderSwift(readTokens(scaleCss), readScale(scaleCss))
  assert.match(swift, /\/\/\/ `--r-control`\n {2}public static let rControl: CGFloat = 8/)
  assert.match(swift, /public static let lhRelaxed: CGFloat = 1\.6/)
})
