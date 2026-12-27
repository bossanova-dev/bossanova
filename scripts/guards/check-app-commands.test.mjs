import assert from 'node:assert/strict'
import test from 'node:test'
import { commands } from './check-app-commands.mjs'

test('a command an app would show fails', () => {
  assert.deepEqual(commands('Text("a")\nText("Run `boss devices request` on it.")'), [
    { line: 2, text: 'boss devices' },
  ])
  assert.equal(commands("const FIX = 'gh auth login'").length, 1)
})

test('comments, addresses and other words pass', () => {
  const source = [
    '// Written by `boss login`.',
    '/* boss daemon\n   install */',
    'let site = "https://bossanova.dev/docs"',
    'Text("Ask your boss, then sign in.")',
  ]
  assert.deepEqual(commands(source.join('\n')), [])
})
