#!/usr/bin/env node

import assert from 'node:assert/strict'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  findReleaseSigningViolations,
  findReleaseSigningViolationsInRepo,
  renderVerdict,
} from './check-release-signing.mjs'

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')

// The notarize and release jobs as they shipped v1.209.0 unsigned, trimmed to the lines that matter.
const signingJob = (stepIf) =>
  [
    'jobs:',
    '  notarize:',
    "    if: needs.version.outputs.released == 'true'",
    '    runs-on: ubicloud',
    '    steps:',
    '      - name: Check signing configuration',
    '        id: check',
    '        run: echo "configured=false" >> "$GITHUB_OUTPUT"',
    '      - uses: actions/download-artifact@0000000000000000000000000000000000000000 # v8',
    ...(stepIf ? [`        ${stepIf}`] : []),
    '        with:',
    '          name: binaries-darwin-${{ matrix.goarch }}',
    '      - name: Sign binaries',
    ...(stepIf ? [`        ${stepIf}`] : []),
    '        run: rcodesign sign artifacts/*',
    '      - uses: actions/upload-artifact@0000000000000000000000000000000000000000 # v7',
    ...(stepIf ? [`        ${stepIf}`] : []),
    '        with:',
    '          name: binaries-darwin-${{ matrix.goarch }}-signed',
    '          path: artifacts/*',
  ].join('\n')

const releaseJob = (organize) =>
  [
    '  release:',
    '    needs: [version, build, notarize]',
    '    runs-on: ubicloud',
    '    steps:',
    '      - name: Organize artifacts',
    '        run: |',
    '          # Copy signed darwin binaries, warn if falling back to unsigned',
    ...organize.map((line) => `          ${line}`),
    '          cp artifacts-all/binaries-linux-amd64/* artifacts/',
  ].join('\n')

const SIGNED_ONLY = [
  'cp artifacts-all/binaries-darwin-amd64-signed/* artifacts/',
  'cp artifacts-all/binaries-darwin-arm64-signed/* artifacts/',
]

test('a signing step skipped when secrets are missing fails', () => {
  const source = [
    signingJob("if: steps.check.outputs.configured == 'true'"),
    releaseJob(SIGNED_ONLY),
  ].join('\n')
  const { signingJobs, offenders } = findReleaseSigningViolations(source)
  assert.deepEqual(signingJobs, ['notarize'])
  assert.deepEqual(
    offenders.map((o) => [o.line, o.rule]),
    [
      [10, 'conditional-signing'],
      [14, 'conditional-signing'],
      [17, 'conditional-signing'],
    ],
  )
})

test('a signing step that continues on error fails', () => {
  const source = [signingJob('continue-on-error: true'), releaseJob(SIGNED_ONLY)].join('\n')
  const { offenders } = findReleaseSigningViolations(source)
  assert.equal(offenders.length, 3)
  assert.ok(offenders.every((o) => o.rule === 'conditional-signing'))
})

test('a release that falls back to unsigned darwin binaries fails', () => {
  const source = [
    signingJob(null),
    releaseJob([
      'cp artifacts-all/binaries-darwin-amd64-signed/* artifacts/ || cp artifacts-all/binaries-darwin-amd64/* artifacts/',
      'cp artifacts-all/binaries-darwin-arm64/* artifacts/',
    ]),
  ].join('\n')
  const { offenders } = findReleaseSigningViolations(source)
  assert.deepEqual(
    offenders.map((o) => [o.line, o.rule]),
    [
      [25, 'unsigned-darwin-artifact'],
      [26, 'unsigned-darwin-artifact'],
    ],
  )
})

test('a release reading every darwin artifact by pattern fails', () => {
  const source = [
    signingJob(null),
    releaseJob(['cp -r artifacts-all/binaries-darwin-* artifacts/']),
  ].join('\n')
  const { offenders } = findReleaseSigningViolations(source)
  assert.deepEqual(
    offenders.map((o) => o.rule),
    ['unsigned-darwin-artifact'],
  )
})

test('an unconditional signing job and a signed-only release pass', () => {
  const { signingJobs, offenders } = findReleaseSigningViolations(
    [signingJob(null), releaseJob(SIGNED_ONLY)].join('\n'),
  )
  assert.deepEqual(signingJobs, ['notarize'])
  assert.deepEqual(offenders, [])
})

test('a tree with no signing job fails rather than passing empty', () => {
  const result = findReleaseSigningViolations(releaseJob(SIGNED_ONLY).replace(/^/, 'jobs:\n'))
  const verdict = renderVerdict({ files: ['x.yml'], ...result })
  assert.equal(verdict.ok, false)
})

test('the repository workflows pass', () => {
  const verdict = renderVerdict(findReleaseSigningViolationsInRepo(repoRoot))
  assert.equal(verdict.ok, true, verdict.text)
})
