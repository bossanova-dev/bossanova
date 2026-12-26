import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

const script = fs.readFileSync(
  path.join(path.dirname(fileURLToPath(import.meta.url)), 'upgrade-boss-host.sh'),
  'utf8',
)

/**
 * Runs the script the way SSH does, on stdin, against fake commands.
 * @param {{ upgradeStatus?: number, outdated?: string, supervised?: boolean, chatsAfter?: string, mcp?: string }} [host]
 */
function upgrade({
  upgradeStatus = 0,
  outdated = '',
  supervised = true,
  chatsAfter = '7',
  mcp = 'running',
} = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'upgrade-boss-host-'))
  try {
    const log = path.join(dir, 'log')
    const fakes = {
      brew: `echo "brew $*" >> ${log}
if [ "$1" = outdated ] && [ -n "${outdated}" ]; then echo "${outdated}"; exit 1; fi`,
      tmux: `if grep -q 'daemon restart' ${log} 2>/dev/null; then echo ${chatsAfter}; else echo 7; fi`,
      boss: `echo "boss $*" >> ${log}
case "$1 $2" in
  "upgrade --yes") exit ${upgradeStatus} ;;
  "daemon restart") echo '{"daemon": {"supervised": ${supervised}}}' ;;
  "mcp status") echo "MCP server is ${mcp}."; sleep 0.2; echo "  URL: http://127.0.0.1" ;;
esac`,
    }
    for (const [name, body] of Object.entries(fakes)) {
      fs.writeFileSync(path.join(dir, name), `#!/bin/bash\n${body}\n`, { mode: 0o755 })
    }
    const result = spawnSync('bash', ['-s', '--', 'alpha'], {
      input: script,
      encoding: 'utf8',
      env: { ...process.env, PATH: `${dir}:/usr/bin:/bin` },
    })
    const calls = fs.readFileSync(log, 'utf8').trim().split('\n')
    return { status: result.status, output: result.stdout + result.stderr, calls }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5 })
  }
}

test('upgrades, then restarts the daemon and the MCP server', () => {
  const { status, output, calls } = upgrade()
  assert.equal(status, 0, output)
  assert.deepEqual(calls, [
    'brew update --quiet',
    'boss upgrade --yes --no-restart',
    'brew outdated --quiet bossanova',
    'boss daemon restart --json',
    'boss mcp status',
    'boss mcp start',
    'boss version',
  ])
  assert.match(output, /^\[alpha\] done$/m)
})

test('a failed upgrade leaves the running daemon alone', () => {
  const { status, calls } = upgrade({ upgradeStatus: 1 })
  assert.notEqual(status, 0)
  assert.ok(!calls.some((call) => call.startsWith('boss daemon')), calls.join('\n'))
})

test('fails when a newer release is still waiting to be installed', () => {
  const { status, output, calls } = upgrade({ outdated: 'bossanova' })
  assert.notEqual(status, 0)
  assert.match(output, /\[alpha\] FAILED/)
  assert.ok(!calls.some((call) => call.startsWith('boss daemon')), calls.join('\n'))
})

test('an MCP server that is not running stays stopped', () => {
  const { status, calls } = upgrade({ mcp: 'installed but not running' })
  assert.equal(status, 0)
  assert.ok(!calls.includes('boss mcp start'))
})

test('fails when the daemon comes back without its service manager', () => {
  const { status, output } = upgrade({ supervised: false })
  assert.notEqual(status, 0)
  assert.match(output, /\[alpha\] FAILED/)
})

test('fails when the restart ended the running chats', () => {
  for (const chatsAfter of ['8', '""']) {
    const { status, output } = upgrade({ chatsAfter })
    assert.notEqual(status, 0)
    assert.match(output, /\[alpha\] FAILED/)
  }
})
