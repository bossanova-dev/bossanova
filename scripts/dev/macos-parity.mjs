#!/usr/bin/env node

// `make macos-parity`: every screen pair in services/macos/parity/screens.json, the web's
// capture beside the Mac's, light and dark, on one review page. Both draw the web's design world,
// so what differs is design, not data. The Mac's half comes from the snapshot driver, the web's
// from the parity Playwright capture (services/web/e2e/parity).

import { execFileSync } from 'node:child_process'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { compare } from './macos-parity-compare.mjs'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
export const SCREENS = 'services/macos/parity/screens.json'
export const DEVIATIONS = 'services/macos/parity/deviations.json'
const OUT = path.join(ROOT, '.verify-evidence/macos-parity')

/** @typedef {{ screen: string, web: string, scope?: string, viewport?: { width: number, height: number } }} Pair */
/** @typedef {ReturnType<typeof compare>} Findings */

/**
 * The review page: for each pair and scheme, the web on the left and the Mac on the right.
 * @param {Pair[]} pairs
 */
export function renderPage(pairs, findings = /** @type {Record<string, Findings>} */ ({})) {
  const esc = (/** @type {string} */ s) =>
    s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
  const list = (/** @type {string} */ title, /** @type {string[]} */ lines) =>
    lines.length === 0
      ? ''
      : `<h3>${title} (${lines.length})</h3><ul>${lines.map((l) => `<li>${esc(l)}</li>`).join('')}</ul>`
  const report = (/** @type {string} */ screen) => {
    const f = findings[screen]
    if (!f) return ''
    const at = (/** @type {{ x: number, y: number }} */ i) => ` at ${i.x},${i.y}`
    return `<div class="findings">${
      list(
        'On the web, not on the Mac',
        f.missing.map((i) => `${i.role} “${i.name}”${at(i)}`),
      ) +
        list(
          'On the Mac, not on the web',
          f.extra.map((i) => `${i.role} “${i.name}”${at(i)}`),
        ) +
        list(
          'Placed or sized differently (Mac minus web)',
          f.moved.map(
            (m) =>
              `“${m.name}” x${m.dx >= 0 ? '+' : ''}${m.dx} y${m.dy >= 0 ? '+' : ''}${m.dy} w${m.dw >= 0 ? '+' : ''}${m.dw} h${m.dh >= 0 ? '+' : ''}${m.dh}`,
          ),
        ) || '<p>No differences.</p>'
    }</div>`
  }
  const rows = pairs
    .flatMap(({ screen, web }) =>
      ['light', 'dark'].map(
        (scheme) => `<section>
<h2>${esc(screen)} <small>${scheme} · web ${esc(web)}</small></h2>${scheme === 'light' ? report(screen) : ''}
<div class="pair"><figure><figcaption>Web</figcaption><img src="web/${esc(screen)}-${scheme}.png" alt="Web, ${esc(screen)}, ${scheme}"></figure>
<figure><figcaption>Mac</figcaption><img src="mac/${esc(screen)}-${scheme}.png" alt="Mac, ${esc(screen)}, ${scheme}"></figure></div>
</section>`,
      ),
    )
    .join('\n')
  return `<!doctype html><html><head><meta charset="utf-8"><title>macOS parity</title>
<meta name="robots" content="noindex, nofollow">
<style>body{font:14px system-ui;margin:24px;background:#f4f4f5;color:#18181b}h2{font-size:15px;margin:28px 0 8px}small{color:#71717a;font-weight:400}
.pair{display:grid;grid-template-columns:1fr 1fr;gap:12px}figure{margin:0}figcaption{font-size:12px;color:#71717a;margin-bottom:4px}
img{width:100%;border:1px solid #d4d4d8;border-radius:6px;background:#fff}
.findings{background:#fff;border:1px solid #d4d4d8;border-radius:6px;padding:4px 16px;margin-bottom:12px}h3{font-size:13px;margin:12px 0 4px}ul{margin:0 0 8px;padding-left:18px;font-size:13px}</style></head><body>
<h1>macOS parity</h1><p>Each screen of <code>${SCREENS}</code> on the web's design fixture: the web on the left, the Mac on the right.</p>
${rows}
</body></html>
`
}

function main() {
  parseArgs({ options: {}, strict: true })
  /** @type {Pair[]} */
  const pairs = JSON.parse(readFileSync(path.join(ROOT, SCREENS), 'utf8'))
  mkdirSync(path.join(OUT, 'mac'), { recursive: true })
  mkdirSync(path.join(OUT, 'web'), { recursive: true })
  execFileSync(
    'swift',
    [
      'run',
      '--package-path',
      'services/macos',
      'bossanova-snapshots',
      '--out',
      path.join(OUT, 'mac'),
      '--only',
      pairs.map((p) => p.screen).join(','),
    ],
    { cwd: ROOT, stdio: 'inherit' },
  )
  execFileSync(
    'pnpm',
    ['exec', 'playwright', 'test', '-c', 'e2e/parity/playwright.parity.config.ts'],
    {
      cwd: path.join(ROOT, 'services/web'),
      stdio: 'inherit',
    },
  )
  /** @type {import('./macos-parity-compare.mjs').Deviation[]} */
  const deviations = JSON.parse(readFileSync(path.join(ROOT, DEVIATIONS), 'utf8'))
  /** @type {Record<string, Findings>} */
  const findings = {}
  for (const { screen, viewport } of pairs) {
    const read = (/** @type {string} */ side) =>
      JSON.parse(readFileSync(path.join(OUT, side, `${screen}-light.json`), 'utf8'))
    // Both inventories hold only what their window shows; the web's is already clipped to it.
    const web = viewport ? { w: viewport.width, h: viewport.height } : { w: 1440, h: 900 }
    findings[screen] = compare(read('web'), read('mac'), {
      screen,
      deviations,
      web,
      mac: { w: 4000, h: 4000 },
    })
    const f = findings[screen]
    console.log(
      `${screen}: ${f.missing.length} missing on the Mac, ${f.extra.length} extra, ${f.moved.length} moved`,
    )
  }
  writeFileSync(path.join(OUT, 'findings.json'), `${JSON.stringify(findings, null, 1)}\n`)
  writeFileSync(path.join(OUT, 'index.html'), renderPage(pairs, findings))
  console.log(`macos-parity: ${path.relative(ROOT, path.join(OUT, 'index.html'))}`)
}

if (isMainModule(import.meta.url)) main()
