#!/usr/bin/env node

// Writes the Mac app's copy of the web's colour tokens. The web names every colour through the
// tokens in lib/ui-tokens/app.css; the Mac app reads the same tokens, converted to sRGB for light
// and dark, from a generated Swift file, so both draw one palette. `--check` exits 1 when the
// Swift file no longer matches.

import { readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { regionUntilNext } from '../test-infra/gate-region-lib.mjs'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
export const SOURCE = 'lib/ui-tokens/app.css'
export const TARGET = 'lib/bossanova-kit/Sources/BossApp/WebTokens.generated.swift'

/**
 * The custom properties declared in the first block that `selector` opens.
 * @param {string} css
 * @param {string} selector
 * @returns {Map<string, string>}
 */
export function declarations(css, selector) {
  const body = regionUntilNext(css, `${selector} {`, '\n}', `${SOURCE} ${selector}`)
  const out = new Map()
  for (const m of body.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/--([\w-]+):\s*([^;]+);/g)) {
    out.set(m[1], m[2].trim())
  }
  return out
}

/**
 * The custom properties of every plain `:root` block, in order: the colours, then the scale.
 * @param {string} css
 * @returns {Map<string, string>}
 */
export function rootDeclarations(css) {
  const out = new Map()
  for (const block of css.matchAll(/^:root \{\n([\s\S]*?)^\}/gm)) {
    const body = block[1].replace(/\/\*[\s\S]*?\*\//g, '')
    for (const m of body.matchAll(/--([\w-]+):\s*([^;]+);/g)) out.set(m[1], m[2].trim())
  }
  return out
}

/** The scale families the Mac app lays out with: spacing, radii, type and line heights, control
 * heights, icons, panel widths, strokes and tracking. */
export const SCALE_FAMILIES = ['sp', 'r', 'fs', 'lh', 'h', 'icon', 'panel-w', 'stroke', 'track']

/**
 * The web's scale in points: px values as they are, unitless numbers (line-height ratios) as
 * numbers, aliases followed. Values relative to the font (em) have no fixed size and are left out.
 * @param {string} css
 * @returns {{ name: string, value: number }[]}
 */
export function readScale(css) {
  const tokens = rootDeclarations(css)
  /** @returns {number | null} */
  const valueOf = (/** @type {string} */ name, depth = 0) => {
    const raw = tokens.get(name)
    if (raw === undefined || depth > 8) return null
    const alias = raw.match(/^var\(--([\w-]+)\)$/)
    if (alias) return valueOf(alias[1], depth + 1)
    const px = raw.match(/^(-?[\d.]+)px$/)
    if (px) return Number(px[1])
    if (/^-?[\d.]+$/.test(raw)) return Number(raw)
    return null
  }
  return [...tokens.keys()]
    .filter((name) => SCALE_FAMILIES.some((f) => name.startsWith(`${f}-`)))
    .map((name) => ({ name, value: valueOf(name) }))
    .filter((t) => t.value !== null)
    .map((t) => ({ name: t.name, value: /** @type {number} */ (t.value) }))
}

/**
 * CSS lch() to sRGB, through Lab and XYZ under D50 and Bradford to D65, as CSS Color 4 does.
 * @param {number} l
 * @param {number} c
 * @param {number} h
 * @returns {number} 0xRRGGBB
 */
export function lchToRGB(l, c, h) {
  const a = c * Math.cos((h * Math.PI) / 180)
  const b = c * Math.sin((h * Math.PI) / 180)
  const e = 216 / 24389
  const k = 24389 / 27
  const fy = (l + 16) / 116
  const fx = fy + a / 500
  const fz = fy - b / 200
  const inv = (/** @type {number} */ t) => (t ** 3 > e ? t ** 3 : (116 * t - 16) / k)
  const x = (inv(fx) * 0.3457) / 0.3585
  const y = l > k * e ? fy ** 3 : l / k
  const z = (inv(fz) * (1 - 0.3457 - 0.3585)) / 0.3585
  const x65 = 0.955473421488075 * x - 0.02309845494876471 * y + 0.06325924320057072 * z
  const y65 = -0.0283697093338637 * x + 1.0099953980813041 * y + 0.021041441191917323 * z
  const z65 = 0.012314014864481998 * x - 0.020507649298898964 * y + 1.330365926242124 * z
  const linear = [
    3.2409699419045226 * x65 - 1.5373831775700939 * y65 - 0.4986107602930034 * z65,
    -0.9692436362808796 * x65 + 1.8759675015077202 * y65 + 0.04155505740717559 * z65,
    0.05563007969699366 * x65 - 0.20397695888897652 * y65 + 1.0569715142428786 * z65,
  ]
  return linear
    .map((v) => Math.min(1, Math.max(0, v)))
    .map((v) => (v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055))
    .reduce((rgb, v) => rgb * 256 + Math.round(v * 255), 0)
}

/**
 * A token's colour, following var() aliases, or null when it is not a plain colour.
 * @param {Map<string, string>} tokens
 * @param {string} name
 * @returns {{ rgb: number, alpha: number } | null}
 */
export function resolve(tokens, name, depth = 0) {
  const value = tokens.get(name)
  if (value === undefined || depth > 8) return null
  const alias = value.match(/^var\(--([\w-]+)\)$/)
  if (alias) return resolve(tokens, alias[1], depth + 1)
  const hex = value.match(/^#([0-9a-f]{6})$/i)
  if (hex) return { rgb: Number.parseInt(hex[1], 16), alpha: 1 }
  const lch = value.match(
    /^lch\(\s*([\d.]+)%?\s+([\d.]+)\s+(var\(--H\)|[\d.]+)\s*(?:\/\s*([\d.]+)(%?))?\s*\)$/,
  )
  if (!lch) return null
  const hue = lch[3] === 'var(--H)' ? Number(tokens.get('H')) : Number(lch[3])
  const alpha = lch[4] === undefined ? 1 : Number(lch[4]) / (lch[5] ? 100 : 1)
  return { rgb: lchToRGB(Number(lch[1]), Number(lch[2]), hue), alpha }
}

/** `text-2` → `text2`, `bg-sidebar` → `bgSidebar`. */
export function swiftName(/** @type {string} */ token) {
  return token.replace(/-([a-z0-9])/g, (_, ch) => ch.toUpperCase())
}

/**
 * Every colour token, light and dark. Light is the dark root with the light theme's overrides on
 * top, as the cascade gives it.
 * @param {string} css
 */
export function readTokens(css) {
  const dark = rootDeclarations(css)
  const light = new Map([...dark, ...declarations(css, ":root[data-theme='light']")])
  return [...dark.keys()]
    .map((name) => ({ name, light: resolve(light, name), dark: resolve(dark, name) }))
    .filter((t) => t.light && t.dark)
}

const hexOf = (/** @type {number} */ n) => `0x${n.toString(16).toUpperCase().padStart(6, '0')}`
const alphaOf = (/** @type {number} */ a) => String(Number(a.toFixed(3)))

/**
 * @param {ReturnType<typeof readTokens>} tokens
 * @param {ReturnType<typeof readScale>} [scale]
 */
export function renderSwift(tokens, scale = []) {
  const lines = tokens.map(({ name, light, dark }) => {
    const l = /** @type {{rgb: number, alpha: number}} */ (light)
    const d = /** @type {{rgb: number, alpha: number}} */ (dark)
    const la = l.alpha === 1 ? '' : `, lightAlpha: ${alphaOf(l.alpha)}`
    const da = d.alpha === 1 ? '' : `, darkAlpha: ${alphaOf(d.alpha)}`
    return `  /// \`--${name}\`\n  public static let ${swiftName(name)} = web(light: ${hexOf(l.rgb)}${la}, dark: ${hexOf(d.rgb)}${da})`
  })
  return [
    `// Generated by scripts/dev/macos-web-tokens.mjs from ${SOURCE}. Do not edit: run`,
    '// `make macos-tokens`. `make macos-test` fails when this file and the stylesheet differ.',
    '',
    'import SwiftUI',
    '',
    'extension Token {',
    ...lines,
    '}',
    '',
    "/// The web's scale in points: spacing, radii, type sizes and line heights, control heights, icons,",
    '/// panel widths, strokes and tracking. Line-height ratios (`lh` without a unit) are multiples of',
    '/// the font size.',
    'public enum Scale {',
    ...scale.map(
      ({ name, value }) =>
        `  /// \`--${name}\`\n  public static let ${swiftName(name)}: CGFloat = ${Number(value.toFixed(4))}`,
    ),
    '}',
    '',
  ].join('\n')
}

function main() {
  const { values } = parseArgs({
    options: { check: { type: 'boolean', default: false } },
    strict: true,
  })
  const css = readFileSync(path.join(ROOT, SOURCE), 'utf8')
  const swift = renderSwift(readTokens(css), readScale(css))
  const target = path.join(ROOT, TARGET)
  if (values.check) {
    let current = ''
    try {
      current = readFileSync(target, 'utf8')
    } catch {}
    if (current !== swift) {
      console.error(`${TARGET} is out of date with ${SOURCE}; run make macos-tokens`)
      process.exitCode = 1
    }
    return
  }
  writeFileSync(target, swift)
}

if (isMainModule(import.meta.url)) main()
