// Build into bin/ what a person runs: the flags of perform-production-release.yml, plus the stub
// runner the stack needs. The version string is not a release one, so bossd does not require the
// plugin checksum manifest only a published release carries.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'

const BUILDINFO = 'github.com/recurser/bossalib/kit/buildinfo'

// The plugins a default install loads. The release also ships opencode, which stays off until a
// person opts in, and acp, which serves only agents a person adds.
export const MEASURED_PLUGINS = [
  'dependabot',
  'repair',
  'claude',
  'codex',
  'linear',
  'antigravity',
  'grok',
  'sentry',
]

export function releaseBuilds() {
  return [
    ['boss', './services/boss/cmd/boss'],
    ['bossd', './services/bossd/cmd'],
    ...[...MEASURED_PLUGINS, 'stub-runner'].map((name) => [
      `bossd-plugin-${name}`,
      `./plugins/bossd-plugin-${name}`,
    ]),
  ]
}

export function buildRelease(root, { commit, exec = execFileSync, log = (_line) => {} }) {
  const ldflags = [
    '-s -w',
    `-X ${BUILDINFO}.Version=measure`,
    `-X ${BUILDINFO}.Commit=${commit}`,
    `-X ${BUILDINFO}.Date=${new Date().toISOString()}`,
  ].join(' ')
  const goWork = fs.readFileSync(path.join(root, 'go.work'), 'utf8')
  const toolchain = goWork.match(/^toolchain (\S+)$/m)?.[1]
  const env = { ...process.env, CGO_ENABLED: '0', ...(toolchain && { GOTOOLCHAIN: toolchain }) }
  for (const [name, target] of releaseBuilds()) {
    log(`building bin/${name}`)
    exec('go', ['build', '-ldflags', ldflags, '-o', path.join('bin', name), target], {
      cwd: root,
      env,
      stdio: 'inherit',
    })
  }
}
