import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import {
  definedCustomProperties,
  formatFailure,
  nearestToken,
  runtimeCustomProperties,
  scanStylesheets,
  undefinedCustomProperties,
} from './check-web-css-custom-properties.mjs'

function withGitFixture(files, fn) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'web-css-custom-props-'))
  try {
    execFileSync('git', ['init', '-q'], { cwd: dir })
    for (const [rel, content] of Object.entries(files)) {
      const full = path.join(dir, rel)
      fs.mkdirSync(path.dirname(full), { recursive: true })
      fs.writeFileSync(full, content)
    }
    execFileSync('git', ['add', '.'], { cwd: dir })
    fn(dir)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
}

test('an undefined custom property in a web stylesheet fails naming file, line, property and nearest token', () => {
  const file = 'services/web/src/features/devices/DeviceJoin.css'
  const tokens =
    ':root {\n  --text: #fff;\n  --text-2: #ccc;\n  --fs-small: 13px;\n  --sp-8: 8px;\n}\n'
  const broken =
    '.device-join-verdict {\n  color: var(--text-secondary);\n  font-size: var(--text-sm);\n  gap: var(--sp-9, 8px);\n}\n'
  const fixed =
    '.device-join-verdict {\n  color: var(--text-2);\n  font-size: var(--fs-small);\n  gap: var(--sp-8);\n}\n'

  withGitFixture({ 'lib/ui-tokens/app.css': tokens, [file]: broken }, (dir) => {
    const result = scanStylesheets(dir)
    assert.equal(result.failures.length, 3)
    assert.deepEqual(
      result.failures.map((f) => [f.file, f.line, f.name]),
      [
        [file, 2, '--text-secondary'],
        [file, 3, '--text-sm'],
        [file, 4, '--sp-9'],
      ],
    )
    for (const failure of result.failures) {
      assert.ok(failure.suggestion && result.defined.has(failure.suggestion))
      assert.ok(failure.message.includes(`${file}:${failure.line}`))
      assert.ok(failure.message.includes(failure.name))
      assert.ok(failure.message.includes(`did you mean ${failure.suggestion}?`))
    }

    fs.writeFileSync(path.join(dir, file), fixed)
    assert.deepEqual(scanStylesheets(dir).failures, [])
  })
})

test('var() with fallback, nested var(), calc(), color-mix(), uppercase VAR() and custom property values are checked', () => {
  const defined = new Set(['--sp-8', '--text'])
  const css = [
    '.a {',
    '  padding: var(--missing, 8px);',
    '  gap: var(--sp-8, var(--missing-nested));',
    '  margin: calc(var(--sp-8) + var(--missing-calc));',
    '  color: color-mix(in srgb, VAR(--missing-upper) 50%, var(--text));',
    '  --alias: var(--missing-alias);',
    '}',
  ].join('\n')

  const failures = undefinedCustomProperties(css, defined)
  assert.deepEqual(
    failures.map((f) => [f.line, f.name]),
    [
      [2, '--missing'],
      [3, '--missing-nested'],
      [4, '--missing-calc'],
      [5, '--missing-upper'],
      [6, '--missing-alias'],
    ],
  )
})

test('component-scoped custom property defined in the same file passes', () => {
  const css = '.row {\n  --pad-y: 4px;\n  padding-block: var(--pad-y);\n}\n'
  assert.deepEqual(undefinedCustomProperties(css, new Set()), [])
})

test('custom property names are case-sensitive', () => {
  const defined = definedCustomProperties(':root {\n  --H: 262;\n  --accent: #4b9df8;\n}\n')
  assert.ok(defined.has('--H'))
  assert.ok(!defined.has('--h'))

  assert.deepEqual(undefinedCustomProperties('.a { color: lch(50% 10 var(--H)); }', defined), [])

  const failures = undefinedCustomProperties('.a { color: lch(50% 10 var(--h)); }', defined)
  assert.equal(failures.length, 1)
  assert.equal(failures[0].name, '--h')
  assert.equal(failures[0].suggestion, '--H')
})

test('comments, strings and non-var() identifiers are ignored', () => {
  const css = [
    '/* color: var(--in-comment); */',
    '.a {',
    '  content: "var(--in-double-string)";',
    "  --label: 'var(--in-single-string)';",
    '  background: foo-var(--prefixed-hyphen);',
    '  border: myvar(--prefixed-word);',
    '}',
  ].join('\n')
  assert.deepEqual(undefinedCustomProperties(css, new Set()), [])
})

test('multi-line declaration reports the exact line of the undefined var()', () => {
  const css = [
    '.card {',
    '  box-shadow:',
    '    var(--ring) 0 0 0 1px,',
    '    var(--missing-shadow) 0 4px 8px;',
    '}',
  ].join('\n')
  const failures = undefinedCustomProperties(css, new Set(['--ring']))
  assert.deepEqual(
    failures.map((f) => [f.line, f.name]),
    [[4, '--missing-shadow']],
  )
})

test('nearestToken prefers case-insensitive exact match, then Levenshtein distance and deterministic ties', () => {
  assert.equal(nearestToken('--h', new Set(['--bg', '--H', '--h-bar'])), '--H')
  assert.equal(nearestToken('--sp-9', new Set(['--bg', '--sp-8', '--text'])), '--sp-8')
  assert.equal(nearestToken('--aB', new Set(['--AC', '--aC'])), '--aC')
  assert.equal(nearestToken('--sp-9', new Set(['--ap-9', '--sp-8'])), '--sp-8')
  assert.equal(nearestToken('--sp-9', new Set(['--sp-8', '--sp-4'])), '--sp-4')
  assert.equal(nearestToken('--anything', new Set()), null)
  assert.equal(
    formatFailure({ file: 'a.css', line: 3, name: '--missing', suggestion: null }),
    'a.css:3: undefined custom property --missing',
  )
})

test('runtimeCustomProperties extracts inline style keys and setProperty while ignoring comments', () => {
  const source = [
    "// style={{ '--commented-line': '1px' }}",
    "/* el.style.setProperty('--commented-block', '1px') */",
    "const docs = 'https://example.com'; const a = { '--chat-w': '280px' }",
    'const b = { "--proof-replies-w": "350px" }',
    "el.style.setProperty('--pop-room', '400px')",
    'el.style.setProperty(\n  "--multiline-prop",\n  "10px",\n)',
  ].join('\n')

  assert.deepEqual([...runtimeCustomProperties(source)].sort(), [
    '--chat-w',
    '--multiline-prop',
    '--pop-room',
    '--proof-replies-w',
  ])
})

test('scanStylesheets allows cross-file CSS and runtime TS/TSX definitions but ignores test files', () => {
  withGitFixture(
    {
      'lib/ui-tokens/index.css': ':root { --bg: #000; }\n',
      'lib/ui-tokens/app.css': ':root { --H: 262; }\n',
      'services/web/src/app/SettingsPage.css': '.set-list { --lp: 56px; }\n',
      'services/web/src/app/SettingsTable.css':
        '.row {\n  background: var(--bg);\n  padding-left: var(--lp);\n  width: var(--chat-w);\n  color: lch(50% 5 var(--H));\n  margin: var(--only-in-test);\n}\n',
      'services/web/src/app/SessionChats.tsx':
        "export const x = { style: { '--chat-w': '280px' } }\n",
      'services/web/src/app/SessionChats.test.tsx':
        "export const t = { style: { '--only-in-test': '10px' } }\n",
    },
    (dir) => {
      const result = scanStylesheets(dir)
      assert.deepEqual(
        result.failures.map((f) => [f.file, f.line, f.name]),
        [['services/web/src/app/SettingsTable.css', 6, '--only-in-test']],
      )
    },
  )
})

test('real web stylesheets pass with zero undefined custom properties', () => {
  const result = scanStylesheets()
  assert.ok(result.defined.size > 0)
  assert.ok(result.stylesheetCount > 0)
  assert.deepEqual(result.failures, [])
})
