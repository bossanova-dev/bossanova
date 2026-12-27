#!/usr/bin/env node

// The Mac and iPhone apps draw only the web's colour tokens. Their views name a colour through `Palette` or
// `Token`, which lib/bossanova-kit/Sources/BossApp/WebPalette.swift and the generated
// WebTokens.generated.swift define from lib/ui-tokens/app.css; a system style (.secondary,
// .primary), a SwiftUI or AppKit colour (Color.yellow, NSColor.labelColor, Color(red:)), a
// material, a named colour or a grouped form on the system's ground (use tokenForm()) anywhere
// else fails. `Color(hex:)` stays: it draws the colour an operator picked for a label. There is
// no baseline: the count is zero and stays there.

import fs from 'node:fs'
import path from 'node:path'
import { execFileSync } from 'node:child_process'
import { parseArgs } from 'node:util'
import { fileURLToPath } from 'node:url'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
export const SCAN = [
  'services/macos/Sources/BossUI',
  'services/macos/App',
  'services/ios/Sources/BossMobile',
  'services/ios/App',
  'services/ios/LiveCard',
  'lib/bossanova-kit/Sources/BossApp',
]
/** Where colours are made from tokens; nothing else may make one. */
export const TOKEN_FILES = new Set([
  'services/macos/Sources/BossUI/Theme.swift',
  'lib/bossanova-kit/Sources/BossApp/WebPalette.swift',
  'lib/bossanova-kit/Sources/BossApp/WebTokens.generated.swift',
])
const REMEDY =
  'name a colour through Palette or Token (Sources/BossUI/Theme.swift); add a Palette role for a web token when none fits'

const RULES = [
  {
    name: 'a system style',
    pattern: /(?<![\w.]|Palette|Token)\.(?:primary|secondary|tertiary|quaternary|quinary)\b/g,
  },
  { name: 'a SwiftUI colour', pattern: /\bColor\.(?!clear\b|boss[A-Z])\w+/g },
  { name: 'a colour made in place', pattern: /\bColor\s*\((?!\s*(?:hex|webHex):)/g },
  { name: 'an AppKit colour', pattern: /\bNSColor\b/g },
  // Palette.body, .secondary and .tertiary step up under Increase Contrast; the raw tokens do not.
  { name: 'a text token without its contrast step', pattern: /\bToken\.text[234]\b/g },
  { name: 'a material', pattern: /\.\w*Material\b/g },
  // A sheet or popover paints the system's ground; tokenSheet() and tokenPopover() paint the web's.
  { name: 'a sheet on the system ground', pattern: /(?<![\w.])\.(?:sheet|popover)\(/g },
  // A grouped form paints the system's ground; tokenForm() paints the web's.
  { name: 'a form on the system ground', pattern: /\.formStyle\(\s*\.grouped\s*\)/g },
  {
    name: 'a named colour',
    pattern:
      /(?<![\w.])\.(?:white|black|red|orange|yellow|green|mint|teal|cyan|blue|indigo|purple|pink|brown|gray|grey)\b/g,
  },
]

/** Swift with its comments and string literals blanked, so a word in prose never counts. */
function code(/** @type {string} */ swift) {
  return swift
    .replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, ' '))
    .replace(/"""[\s\S]*?"""/g, (m) => m.replace(/[^\n]/g, ' '))
    .replace(/"(?:\\.|[^"\\\n])*"/g, (m) => ' '.repeat(m.length))
    .replace(/\/\/[^\n]*/g, (m) => ' '.repeat(m.length))
}

/**
 * The colours a Swift file draws that do not come from a token.
 * @param {string} swift
 * @returns {{ line: number, rule: string, text: string }[]}
 */
export function strayColours(swift) {
  const lines = code(swift).split('\n')
  const found = []
  /** @type {number[]} */
  const lists = []
  let grounded = 0
  for (const [i, line] of lines.entries()) {
    for (const { name, pattern } of RULES) {
      for (const m of line.matchAll(pattern)) found.push({ line: i + 1, rule: name, text: m[0] })
    }
    for (const _ of line.matchAll(/(?<![\w.])List\s*[({]/g)) lists.push(i + 1)
    grounded += (line.match(/\.token(?:List|Ground)\(/g) ?? []).length
  }
  // A list paints the system's ground unless tokenList(), or tokenGround() on the iPhone, gives it
  // the web's; a file needs one for each list it draws.
  for (const line of lists.slice(grounded)) {
    found.push({ line, rule: 'a list on the system ground', text: 'List' })
  }
  return found
}

export function scan(repoRoot = REPO_ROOT) {
  const files = execFileSync(
    'git',
    [
      'ls-files',
      '-z',
      '--cached',
      '--others',
      '--exclude-standard',
      '--',
      ...SCAN.map((d) => `${d}/*.swift`),
    ],
    {
      cwd: repoRoot,
      encoding: 'utf8',
    },
  )
    .split('\0')
    .filter((f) => f && !TOKEN_FILES.has(f) && fs.existsSync(path.join(repoRoot, f)))
    .sort()
  return files.flatMap((file) =>
    strayColours(fs.readFileSync(path.join(repoRoot, file), 'utf8')).map((hit) => ({
      file,
      ...hit,
    })),
  )
}

if (isMainModule(import.meta.url)) {
  parseArgs({ options: {}, strict: true })
  const hits = scan()
  if (hits.length) {
    for (const h of hits) console.error(`${h.file}:${h.line}: ${h.rule}, ${h.text}`)
    console.error(`${hits.length} colours outside the web's tokens; ${REMEDY}`)
    process.exitCode = 1
  } else {
    console.log(`macOS colours OK (every colour in ${SCAN.join(' and ')} comes from a web token)`)
  }
}
