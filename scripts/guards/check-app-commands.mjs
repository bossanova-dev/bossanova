#!/usr/bin/env node

// The web, Mac and iPhone apps never tell a person to run a command. Someone on a phone is away
// from a keyboard, and many who use Bossanova don't know a terminal, so every step has to be one
// the app itself offers. An error a computer sends with a command in it goes through the plain
// errors tables. There is no baseline: the count is zero and stays there. Comments may name one.

import fs from 'node:fs'
import path from 'node:path'
import { execFileSync } from 'node:child_process'
import { parseArgs } from 'node:util'
import { fileURLToPath } from 'node:url'
import { isMainModule } from '../../skills-toolbox/main-module.mjs'

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
export const SCAN = [
  'services/ios/App',
  'services/ios/LiveCard',
  'services/ios/Sources',
  'services/macos/App',
  'services/macos/Sources',
  'lib/bossanova-kit/Sources',
  'services/web/src',
]
/** The tables that take commands out of errors, and the made-up world of previews. */
export const EXEMPT = new Set([
  'lib/bossanova-kit/Sources/BossCore/PlainErrors.swift',
  'services/web/src/shared/lib/plainErrors.ts',
  'lib/bossanova-kit/Sources/BossClient/PreviewWorld.swift',
])
const COMMAND =
  /\b(?:boss (?:account|agents?|attach|auth|chat|cron|daemon|devices|doctor|env|init|login|logout|ls|mcp|new|plugins?|repo|session|settings|skills|task|update|upgrade|version)|gh (?:auth|extension|pr|repo)|brew (?:install|tap|upgrade)|npm (?:i|install)|npx|sudo|launchctl|systemctl)\b/g
const REMEDY =
  'say what to do in the app, as “Open Bossanova on it and sign in again.”; if only a command can do it today, build the step first'

/** Source with its comments blanked. A `//` after a colon is an address. */
function code(/** @type {string} */ source) {
  return source
    .replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, ' '))
    .replace(/(?<!:)\/\/[^\n]*/g, '')
}

/**
 * The commands a source file could show a person.
 * @param {string} source
 * @returns {{ line: number, text: string }[]}
 */
export function commands(source) {
  return code(source)
    .split('\n')
    .flatMap((line, i) => [...line.matchAll(COMMAND)].map((m) => ({ line: i + 1, text: m[0] })))
}

export function scan(repoRoot = REPO_ROOT) {
  return execFileSync('git', ['ls-files', '-z', '--', ...SCAN], {
    cwd: repoRoot,
    encoding: 'utf8',
  })
    .split('\0')
    .filter(
      (f) =>
        /\.(?:swift|tsx?)$/.test(f) &&
        !/\/gen\/|\.generated\.|\.test\.tsx?$/.test(f) &&
        !EXEMPT.has(f) &&
        fs.existsSync(path.join(repoRoot, f)),
    )
    .sort()
    .flatMap((file) =>
      commands(fs.readFileSync(path.join(repoRoot, file), 'utf8')).map((hit) => ({ file, ...hit })),
    )
}

if (isMainModule(import.meta.url)) {
  parseArgs({ options: {}, strict: true })
  const hits = scan()
  if (hits.length) {
    for (const h of hits) console.error(`${h.file}:${h.line}: names the command ${h.text}`)
    console.error(`${hits.length} commands in the apps; ${REMEDY}`)
    process.exitCode = 1
  } else {
    console.log('App commands OK (no app tells a person to run one)')
  }
}
