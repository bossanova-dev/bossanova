#!/usr/bin/env node

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'
import { cssDeclarations } from './css-declarations.mjs'

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const SCAN = 'services/web/src'
const TOKEN_STYLESHEETS = ['lib/ui-tokens/index.css', 'lib/ui-tokens/app.css']

const VAR_REFERENCE = /(?<![\w-])var\(\s*(--[\w-]+)/gi
const JS_COMMENT_OR_STRING = /'(?:\\.|[^'\\\n])*'|"(?:\\.|[^"\\\n])*"|\/\/[^\n]*|\/\*[\s\S]*?\*\//g
const RUNTIME_CUSTOM_PROPERTY = /(['"])(--[\w-]+)\1\s*:|\.setProperty\(\s*(['"])(--[\w-]+)\3/g

/**
 * @param {string} text
 * @param {number} offset
 * @returns {number}
 */
function lineAt(text, offset) {
  let line = 1
  for (let i = 0; i < offset; i++) {
    if (text.charCodeAt(i) === 10) line += 1
  }
  return line
}

/**
 * @param {string} a
 * @param {string} b
 * @returns {number}
 */
function levenshtein(a, b) {
  if (a === b) return 0
  if (a.length === 0) return b.length
  if (b.length === 0) return a.length
  /** @type {number[]} */
  let prev = Array.from({ length: b.length + 1 }, (_, i) => i)
  /** @type {number[]} */
  let curr = new Array(b.length + 1)
  for (let i = 1; i <= a.length; i++) {
    curr[0] = i
    for (let j = 1; j <= b.length; j++) {
      const cost = a.charCodeAt(i - 1) === b.charCodeAt(j - 1) ? 0 : 1
      curr[j] = Math.min(prev[j] + 1, curr[j - 1] + 1, prev[j - 1] + cost)
    }
    ;[prev, curr] = [curr, prev]
  }
  return prev[b.length]
}

/**
 * @param {string} a
 * @param {string} b
 * @returns {number}
 */
function commonPrefixLength(a, b) {
  const limit = Math.min(a.length, b.length)
  let i = 0
  while (i < limit && a.charCodeAt(i) === b.charCodeAt(i)) i += 1
  return i
}

/**
 * @param {string} css
 * @returns {Set<string>}
 */
export function definedCustomProperties(css) {
  /** @type {Set<string>} */
  const defined = new Set()
  for (const { property } of cssDeclarations(css)) {
    if (/^-{2}/.test(property)) defined.add(property)
  }
  return defined
}

/**
 * @param {string} source
 * @returns {Set<string>}
 */
export function runtimeCustomProperties(source) {
  const stripped = source.replace(JS_COMMENT_OR_STRING, (match) =>
    match.startsWith('//') || match.startsWith('/*') ? match.replace(/[^\n]/g, ' ') : match,
  )
  /** @type {Set<string>} */
  const found = new Set()
  for (const match of stripped.matchAll(RUNTIME_CUSTOM_PROPERTY)) {
    const name = match[2] ?? match[4]
    if (name) found.add(name)
  }
  return found
}

/**
 * @param {string} name
 * @param {Iterable<string>} defined
 * @returns {string | null}
 */
export function nearestToken(name, defined) {
  const lowerName = name.toLowerCase()
  /** @type {{candidate: string, lowerDist: number, exactDist: number, prefix: number} | null} */
  let best = null
  for (const candidate of defined) {
    const lowerCandidate = candidate.toLowerCase()
    const lowerDist = lowerCandidate === lowerName ? 0 : levenshtein(lowerName, lowerCandidate)
    const exactDist = levenshtein(name, candidate)
    const prefix = commonPrefixLength(lowerName, lowerCandidate)
    if (
      !best ||
      lowerDist < best.lowerDist ||
      (lowerDist === best.lowerDist &&
        (exactDist < best.exactDist ||
          (exactDist === best.exactDist &&
            (prefix > best.prefix || (prefix === best.prefix && candidate < best.candidate)))))
    ) {
      best = { candidate, lowerDist, exactDist, prefix }
    }
  }
  return best ? best.candidate : null
}

/**
 * @param {string} css
 * @param {Iterable<string>} [defined]
 * @returns {{line: number, name: string, suggestion: string | null}[]}
 */
export function undefinedCustomProperties(css, defined = new Set()) {
  const declarations = cssDeclarations(css)
  /** @type {Set<string>} */
  const localDefined = new Set(defined)
  for (const declaration of declarations) {
    if (/^-{2}/.test(declaration.property)) localDefined.add(declaration.property)
  }
  /** @type {{line: number, name: string, suggestion: string | null}[]} */
  const failures = []
  for (const declaration of declarations) {
    for (const match of declaration.value.matchAll(VAR_REFERENCE)) {
      const name = match[1]
      if (!localDefined.has(name)) {
        failures.push({
          line: lineAt(css, declaration.valueStart + match.index),
          name,
          suggestion: nearestToken(name, localDefined),
        })
      }
    }
  }
  return failures
}

/**
 * @param {{file: string, line: number, name: string, suggestion: string | null}} failure
 * @returns {string}
 */
export function formatFailure({ file, line, name, suggestion }) {
  const hint = suggestion ? ` (did you mean ${suggestion}?)` : ''
  return `${file}:${line}: undefined custom property ${name}${hint}`
}

/**
 * @param {string} repoRoot
 * @param {string[]} patterns
 * @returns {string[]}
 */
function gitFiles(repoRoot, patterns) {
  return execFileSync('git', ['ls-files', '-z', '--', ...patterns], {
    cwd: repoRoot,
    encoding: 'utf8',
  })
    .split('\0')
    .filter(Boolean)
    .sort()
}

/**
 * @param {string} [repoRoot]
 * @returns {{
 *   failures: {file: string, line: number, name: string, suggestion: string | null, message: string}[],
 *   defined: Set<string>,
 *   stylesheetCount: number,
 * }}
 */
export function scanStylesheets(repoRoot = REPO_ROOT) {
  const tokenFiles = gitFiles(repoRoot, TOKEN_STYLESHEETS)
  const webCssFiles = gitFiles(repoRoot, [`${SCAN}/*.css`])
  const webTsFiles = gitFiles(repoRoot, [`${SCAN}/*.ts`, `${SCAN}/*.tsx`]).filter(
    (file) => !file.endsWith('.test.ts') && !file.endsWith('.test.tsx'),
  )

  /** @type {Set<string>} */
  const defined = new Set()
  for (const file of tokenFiles) {
    for (const name of definedCustomProperties(
      fs.readFileSync(path.join(repoRoot, file), 'utf8'),
    )) {
      defined.add(name)
    }
  }

  /** @type {Map<string, string>} */
  const webCssContents = new Map()
  for (const file of webCssFiles) {
    const css = fs.readFileSync(path.join(repoRoot, file), 'utf8')
    webCssContents.set(file, css)
    for (const name of definedCustomProperties(css)) defined.add(name)
  }

  for (const file of webTsFiles) {
    const source = fs.readFileSync(path.join(repoRoot, file), 'utf8')
    for (const name of runtimeCustomProperties(source)) defined.add(name)
  }

  /** @type {{file: string, line: number, name: string, suggestion: string | null, message: string}[]} */
  const failures = []
  for (const [file, css] of webCssContents) {
    for (const found of undefinedCustomProperties(css, defined)) {
      failures.push({
        file,
        ...found,
        message: formatFailure({ file, ...found }),
      })
    }
  }

  return { failures, defined, stylesheetCount: webCssFiles.length }
}

if (isMainModule(import.meta.url)) {
  parseArgs({ options: {}, allowPositionals: false, strict: true })
  const { failures, defined, stylesheetCount } = scanStylesheets()
  if (failures.length) {
    for (const failure of failures) console.error(failure.message)
    process.exitCode = 1
  } else {
    console.log(
      `Web CSS custom properties OK (${defined.size} defined across ${stylesheetCount} stylesheets)`,
    )
  }
}
