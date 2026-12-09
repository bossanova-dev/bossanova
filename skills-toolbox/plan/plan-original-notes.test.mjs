import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { DEFAULT_CONFIG } from '../skill-config.mjs'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { originalNotesBodies } from './plan-image-guard.mjs'
import { RISKS_APPENDED_HEADING, deriveSnapshot } from './plan-original-notes.mjs'

// Pin this suite's gate-outcome destination. Why, and the test enforcing it: gate-outcome.test.mjs.
process.env.BOSS_GATE_OUTCOME_FILE = join(tempDir('gate-outcome-suite-'), 'outcomes.tsv')

const HERE = dirname(fileURLToPath(import.meta.url))
const CLI = resolve(HERE, 'plan-original-notes.mjs')

function withTempDir(fn) {
  const dir = mkdtempSync(join(tmpdir(), 'plan-original-notes-'))
  try {
    return fn(dir)
  } finally {
    rmSync(dir, { recursive: true, force: true, maxRetries: 5 })
  }
}

function runCli(args, { cwd = HERE } = {}) {
  return spawnSync(process.execPath, [CLI, ...args], {
    cwd,
    encoding: 'utf8',
  })
}

function plannedDescription({
  preamble = '',
  sections = [
    ['## Summary', 'Short summary of the change.'],
    ['## Key changes', '- `src/app.mjs`: update behaviour.'],
    ['## Planning', '- Contract: v1\n- Agent-friendly: yes'],
  ],
  originalHeading = '## Original notes',
  originalSeparator = '\n\n',
  originalBody = 'Original reporter text.\n',
} = {}) {
  const renderedSections = sections.map(([heading, body]) => `${heading}\n\n${body}`).join('\n\n')
  return `${preamble}${renderedSections}\n\n${originalHeading}${originalSeparator}${originalBody}`
}

describe('RISKS_APPENDED_HEADING', () => {
  test('exports ## Risks', () => {
    assert.equal(RISKS_APPENDED_HEADING, '## Risks')
  })
})

describe('deriveSnapshot', () => {
  test('copies a non-planned reporter description byte for byte with UTF-8 byte counts', () => {
    const stored = 'Reporter bug — see café notes.\n\n## Steps\n\n1. Open app\n2. Crash\n'
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    const expectedBytes = Buffer.byteLength(stored, 'utf8')
    assert.notEqual(expectedBytes, stored.length)
    assert.equal(snapshot, stored)
    assert.deepEqual(receipt, {
      outcome: 'not-planned',
      snapshotEmpty: false,
      sourceBytes: expectedBytes,
      snapshotBytes: expectedBytes,
      carried: [],
      dropped: [],
      nestedPlanned: false,
    })
  })

  test('treats an empty or whitespace-only stored description as not-planned and snapshotEmpty', () => {
    for (const stored of ['', '   \n\n\t\n']) {
      const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
      assert.equal(snapshot, stored)
      assert.deepEqual(receipt, {
        outcome: 'not-planned',
        snapshotEmpty: true,
        sourceBytes: Buffer.byteLength(stored, 'utf8'),
        snapshotBytes: Buffer.byteLength(stored, 'utf8'),
        carried: [],
        dropped: [],
        nestedPlanned: false,
      })
    }
  })

  test('does not classify a fenced ## Planning / ## Original notes example as planned', () => {
    for (const fence of ['```', '~~~']) {
      const stored = [
        'Reporter example of the template:',
        '',
        `${fence}markdown`,
        '## Summary',
        '',
        'Example.',
        '',
        '## Planning',
        '',
        '- Contract: v1',
        '',
        '## Original notes',
        '',
        'Inner example.',
        fence,
        '',
      ].join('\n')
      const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
      assert.equal(snapshot, stored)
      assert.equal(receipt.outcome, 'not-planned')
      assert.equal(receipt.snapshotEmpty, false)
      assert.deepEqual(receipt.carried, [])
      assert.deepEqual(receipt.dropped, [])
      assert.equal(receipt.nestedPlanned, false)
    }
  })

  test('shape 1: keeps only the inner body and drops every template heading plus ## Risks', () => {
    const inner = 'Please fix the login redirect.\n\nIncludes details.\n'
    const stored = plannedDescription({
      sections: [
        ['## Summary', 'Summary text.'],
        ['## Approach', 'Approach text.'],
        ['## Key changes', '- `a.mjs`'],
        ['## Testing', 'Unit tests.'],
        ['## Risks / unknowns', '- Risk one.'],
        ['## Premises', '- [ ] P1 — check: `true`'],
        ['## Acceptance criteria', '- [ ] AC1 — check: `true`'],
        ['## Required proof', '- [ ] Unit tests.'],
        ['## Proof harness analysis', 'None.'],
        ['## Why this needs a human', 'Needs sign-off.'],
        ['## Open Questions', '- Q1?'],
        ['## Planning', '- Contract: v1'],
        ['## Risks', '- Appended risk note.'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.deepEqual(receipt, {
      outcome: 'planned',
      snapshotEmpty: false,
      sourceBytes: Buffer.byteLength(stored, 'utf8'),
      snapshotBytes: Buffer.byteLength(inner, 'utf8'),
      carried: [],
      dropped: [
        '## Summary',
        '## Approach',
        '## Key changes',
        '## Testing',
        '## Risks / unknowns',
        '## Premises',
        '## Acceptance criteria',
        '## Required proof',
        '## Proof harness analysis',
        '## Why this needs a human',
        '## Open Questions',
        '## Planning',
        '## Risks',
      ],
      nestedPlanned: false,
    })
  })

  test('drops case and trailing-colon variants of template headings under their canonical names', () => {
    const inner = 'Reporter note.\n'
    const stored = plannedDescription({
      sections: [
        ['## summary:', 'Summary text.'],
        ['## Acceptance Criteria:', '- [ ] AC1 — check: `true`'],
        ['## risks:', '- Risk note.'],
        ['## Planning', '- Contract: v1'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.deepEqual(receipt.carried, [])
    assert.deepEqual(receipt.dropped, [
      '## Summary',
      '## Acceptance criteria',
      '## Risks',
      '## Planning',
    ])
  })

  test('drops custom template headings declared in config.planContract', () => {
    const customConfig = {
      ...DEFAULT_CONFIG,
      planContract: {
        version: 1,
        sections: [
          ...DEFAULT_CONFIG.planContract.sections.slice(0, -1),
          { heading: '## Rollout notes', required: 'optional' },
          DEFAULT_CONFIG.planContract.sections.at(-1),
        ],
      },
    }
    const inner = 'Reporter request.\n'
    const stored = plannedDescription({
      sections: [
        ['## Summary', 'Summary.'],
        ['## Rollout notes', 'Deploy in two stages.'],
        ['## Planning', '- Contract: v1'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(customConfig, stored)
    assert.equal(snapshot, inner)
    assert.deepEqual(receipt.carried, [])
    assert.deepEqual(receipt.dropped, ['## Summary', '## Rollout notes', '## Planning'])
  })

  test('shape 2: keeps the preamble byte-exact, then the inner body', () => {
    const preamble = 'Moved from another tracker.\n\nAdded context.\n\n---\n\n'
    const inner = '## Problem\n\nOriginal issue body.\n'
    const stored = plannedDescription({
      preamble,
      sections: [
        ['## Summary', 'Old summary.'],
        ['## Key changes', '* `a.mjs`'],
        ['## Planning', '* Contract: v1'],
        ['## Risks', '* Overlap note.'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, `${preamble}${inner}`)
    assert.equal(receipt.outcome, 'planned')
    assert.equal(receipt.snapshotEmpty, false)
    assert.deepEqual(receipt.carried, ['(preamble)'])
    assert.deepEqual(receipt.dropped, ['## Summary', '## Key changes', '## Planning', '## Risks'])
    assert.equal(receipt.nestedPlanned, false)
  })

  test('ignores a whitespace-only preamble before the first template H2', () => {
    const inner = 'Actual reporter text.\n'
    const stored = plannedDescription({ preamble: '\n  \n', originalBody: inner })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.deepEqual(receipt.carried, [])
  })

  test('shape 3: carries ## Scope change byte-exact, then the inner body', () => {
    const scopeBody = 'Updated requirement from product.\n- Keep backward compat.'
    const inner = 'Original request.\n'
    const stored = plannedDescription({
      sections: [
        ['## Summary', 'Old summary.'],
        ['## Scope change', scopeBody],
        ['## Planning', '- Contract: v1'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, `## Scope change\n\n${scopeBody}\n\n${inner}`)
    assert.equal(receipt.outcome, 'planned')
    assert.deepEqual(receipt.carried, ['## Scope change'])
    assert.deepEqual(receipt.dropped, ['## Summary', '## Planning'])
    assert.equal(receipt.nestedPlanned, false)
  })

  test('shape 4: keeps scope-change notes added inside the inner ## Original notes body', () => {
    const inner = [
      'Original bug report.',
      '',
      '## Scope update',
      '',
      'Also handle empty payload.',
      '',
    ].join('\n')
    const stored = plannedDescription({ originalBody: inner })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.equal(receipt.outcome, 'planned')
    assert.deepEqual(receipt.carried, [])
    assert.equal(receipt.nestedPlanned, false)
  })

  test('shape 5: empty inner Original notes gives snapshotEmpty: true (empty and whitespace-only)', () => {
    const emptyNoTrailing = plannedDescription({ originalSeparator: '', originalBody: '' })
    const res1 = deriveSnapshot(DEFAULT_CONFIG, emptyNoTrailing)
    assert.equal(res1.snapshot, '')
    assert.equal(res1.receipt.outcome, 'planned')
    assert.equal(res1.receipt.snapshotEmpty, true)
    assert.equal(res1.receipt.snapshotBytes, 0)

    const emptyOneNewline = plannedDescription({ originalSeparator: '\n', originalBody: '' })
    const res2 = deriveSnapshot(DEFAULT_CONFIG, emptyOneNewline)
    assert.equal(res2.snapshot, '')
    assert.equal(res2.receipt.outcome, 'planned')
    assert.equal(res2.receipt.snapshotEmpty, true)
    assert.equal(res2.receipt.snapshotBytes, 0)

    const trailingBlanks = plannedDescription({ originalSeparator: '\n\n', originalBody: '\n\n' })
    const res3 = deriveSnapshot(DEFAULT_CONFIG, trailingBlanks)
    assert.equal(res3.snapshot, '\n\n')
    assert.equal(res3.receipt.outcome, 'planned')
    assert.equal(res3.receipt.snapshotEmpty, true)
    assert.equal(res3.receipt.snapshotBytes, 2)
  })

  test('carries a reporter-pasted plan inside a +++ collapsible whole with nestedPlanned: true', () => {
    const preamble = 'Re-filed from upstream.\n\n---\n\n'
    const inner = [
      '## Problem',
      '',
      'Summary of evidence.',
      '',
      '+++ Pasted previous plan',
      '## Summary',
      '',
      'Earlier summary.',
      '',
      '## Planning',
      '',
      '* Contract: v1',
      '',
      '## Original notes',
      '',
      'Deepest reporter text.',
      '+++',
      '',
    ].join('\n')
    const stored = plannedDescription({
      preamble,
      sections: [
        ['## Summary', 'Outer summary.'],
        ['## Planning', '* Contract: v1'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, `${preamble}${inner}`)
    assert.equal(receipt.outcome, 'planned')
    assert.deepEqual(receipt.carried, ['(preamble)'])
    assert.deepEqual(receipt.dropped, ['## Summary', '## Planning'])
    assert.equal(receipt.nestedPlanned, true)
  })

  test('detects * bullets (* Contract: v1) as planned', () => {
    const inner = 'Notes under star-bulleted contract.\n'
    const stored = plannedDescription({
      sections: [
        ['## Summary', 'Summary.'],
        ['## Planning', '* Contract: v1\n* Agent-friendly: yes'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.equal(receipt.outcome, 'planned')
    assert.equal(receipt.nestedPlanned, false)
  })

  test('unwraps a double-nested description one level only and sets nestedPlanned: true', () => {
    const innerPlanned = plannedDescription({
      sections: [
        ['## Summary', 'Inner summary.'],
        ['## Planning', '- Contract: v1'],
      ],
      originalBody: 'Original reporter text.\n',
    })
    const outerPlanned = plannedDescription({
      sections: [
        ['## Summary', 'Outer summary.'],
        ['## Planning', '- Contract: v1'],
      ],
      originalBody: innerPlanned,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, outerPlanned)
    assert.equal(snapshot, innerPlanned)
    assert.equal(receipt.outcome, 'planned')
    assert.equal(receipt.nestedPlanned, true)
    assert.deepEqual(receipt.dropped, ['## Summary', '## Planning'])
  })

  test('treats a stamped epic-parent overview as planned and drops ## Child tickets', () => {
    const inner = 'Epic reporter requirements.\n'
    const stored = plannedDescription({
      sections: [
        ['## Summary', 'Epic overview summary.'],
        ['## Child tickets', '- TCK-2: first slice\n- TCK-3: second slice'],
        ['## Planning', '- Contract: v1'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.equal(receipt.outcome, 'planned')
    assert.deepEqual(receipt.carried, [])
    assert.deepEqual(receipt.dropped, ['## Summary', '## Child tickets', '## Planning'])
    assert.equal(receipt.nestedPlanned, false)
  })

  test('leaves an unstamped epic-parent overview as not-planned without widening detection', () => {
    const stored = [
      '## Summary',
      '',
      'Epic overview without Contract stamp.',
      '',
      '## Child tickets',
      '',
      '- TCK-2: first slice',
      '',
      '## Planning',
      '',
      '- Target repo: acme/app',
      '',
      '## Original notes',
      '',
      'Epic reporter requirements.',
      '',
    ].join('\n')
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, stored)
    assert.equal(receipt.outcome, 'not-planned')
    assert.deepEqual(receipt.dropped, [])
    assert.equal(receipt.nestedPlanned, false)
  })

  test('keeps a fenced ## Original notes inside the inner body as content', () => {
    const inner = [
      'Reporter explanation:',
      '',
      '```markdown',
      '## Original notes',
      '',
      'Quoted notes inside a fence.',
      '```',
      '',
      'Trailing paragraph.',
      '',
    ].join('\n')
    const stored = plannedDescription({ originalBody: inner })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.equal(receipt.outcome, 'planned')
    assert.equal(receipt.nestedPlanned, false)
  })

  test('ignores a fenced ## Original notes inside an earlier template section', () => {
    const inner = 'Real reporter notes.\n'
    const stored = plannedDescription({
      sections: [
        ['## Summary', 'Summary.'],
        ['## Approach', '```markdown\n## Original notes\n\nQuoted example.\n```'],
        ['## Planning', '- Contract: v1'],
      ],
      originalBody: inner,
    })
    const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
    assert.equal(snapshot, inner)
    assert.equal(receipt.outcome, 'planned')
    assert.deepEqual(receipt.dropped, ['## Summary', '## Approach', '## Planning'])
  })

  test('cross-check: derived inner body equals originalNotesBodies(stored)[0] for exact headings', () => {
    const cases = [
      plannedDescription({ originalBody: 'Plain inner body.\n' }),
      plannedDescription({ originalBody: '## Subheading\n\nLine 1\nLine 2\n' }),
      plannedDescription({ originalSeparator: '\n', originalBody: '' }),
      plannedDescription({ originalSeparator: '\n\n', originalBody: '\n\n' }),
      plannedDescription({ originalBody: 'No trailing newline' }),
      '## Summary\r\n\r\nCRLF summary.\r\n\r\n## Planning\r\n\r\n- Contract: v1\r\n\r\n## Original notes\r\n\r\nCRLF line 1\r\nCRLF line 2\r\n',
    ]
    for (const stored of cases) {
      const { snapshot, receipt } = deriveSnapshot(DEFAULT_CONFIG, stored)
      assert.equal(receipt.outcome, 'planned')
      assert.equal(snapshot, originalNotesBodies(stored)[0])
    }
  })

  test('passes signed upload URLs through unchanged in planned and non-planned descriptions', () => {
    const signedUrl =
      'https://uploads.linear.app/org-1/asset-1/img.png?signature=abc123&expires=9999999999'
    const plannedStored = plannedDescription({
      preamble: `See ![top](${signedUrl})\n\n`,
      originalBody: `And ![inner](${signedUrl})\n`,
    })
    const planned = deriveSnapshot(DEFAULT_CONFIG, plannedStored)
    assert.equal(planned.snapshot, `See ![top](${signedUrl})\n\nAnd ![inner](${signedUrl})\n`)

    const rawStored = `Fresh report with ![shot](${signedUrl})\n`
    const raw = deriveSnapshot(DEFAULT_CONFIG, rawStored)
    assert.equal(raw.snapshot, rawStored)
  })
})

describe('CLI extract and gate', () => {
  test('extract writes snapshot and receipt atomically and prints receipt JSON; gate passes exact match', () => {
    withTempDir((dir) => {
      const storedPath = join(dir, 'source.md')
      const outPath = join(dir, 'orig.md')
      const receiptPath = join(dir, 'receipt.json')
      const stored = plannedDescription({
        preamble: 'Context — added by human.\n\n',
        originalBody: 'Original reporter body.\n',
      })
      writeFileSync(storedPath, stored, 'utf8')

      const extracted = runCli([
        'extract',
        '--stored',
        storedPath,
        '--out-file',
        outPath,
        '--receipt',
        receiptPath,
      ])
      assert.equal(extracted.status, 0, extracted.stderr)
      const lines = extracted.stdout.trimEnd().split('\n')
      assert.equal(lines.length, 1)
      const stdoutReceipt = JSON.parse(lines[0])
      const fileReceipt = JSON.parse(readFileSync(receiptPath, 'utf8'))
      assert.deepEqual(stdoutReceipt, fileReceipt)
      assert.equal(stdoutReceipt.outcome, 'planned')
      assert.equal(stdoutReceipt.snapshotEmpty, false)
      assert.deepEqual(stdoutReceipt.carried, ['(preamble)'])
      assert.equal(stdoutReceipt.sourceBytes, statSync(storedPath).size)
      assert.equal(stdoutReceipt.snapshotBytes, statSync(outPath).size)
      assert.equal(
        readFileSync(outPath, 'utf8'),
        'Context — added by human.\n\nOriginal reporter body.\n',
      )

      const gated = runCli(['gate', '--stored', storedPath, '--snapshot', outPath])
      assert.equal(gated.status, 0, gated.stderr)
      assert.equal(gated.stdout, '')
    })
  })

  test('gate fails with exit 1 and first differing byte offset when 1 byte is added, removed, or changed', () => {
    withTempDir((dir) => {
      const storedPath = join(dir, 'source.md')
      const outPath = join(dir, 'orig.md')
      const receiptPath = join(dir, 'receipt.json')
      const stored = plannedDescription({ originalBody: 'abcdef\n' })
      writeFileSync(storedPath, stored, 'utf8')

      const extracted = runCli([
        'extract',
        '--stored',
        storedPath,
        '--out-file',
        outPath,
        '--receipt',
        receiptPath,
      ])
      assert.equal(extracted.status, 0, extracted.stderr)

      const addedPath = join(dir, 'added.md')
      writeFileSync(addedPath, 'abcdef\n!', 'utf8')
      const added = runCli(['gate', '--stored', storedPath, '--snapshot', addedPath])
      assert.equal(added.status, 1)
      assert.equal(added.stdout, '')
      assert.match(added.stderr, /byte offset 7\b/)

      const removedPath = join(dir, 'removed.md')
      writeFileSync(removedPath, 'abdef\n', 'utf8')
      const removed = runCli(['gate', '--stored', storedPath, '--snapshot', removedPath])
      assert.equal(removed.status, 1)
      assert.equal(removed.stdout, '')
      assert.match(removed.stderr, /byte offset 2\b/)

      const changedPath = join(dir, 'changed.md')
      writeFileSync(changedPath, 'abcDef\n', 'utf8')
      const changed = runCli(['gate', '--stored', storedPath, '--snapshot', changedPath])
      assert.equal(changed.status, 1)
      assert.equal(changed.stdout, '')
      assert.match(changed.stderr, /byte offset 3\b/)
    })
  })

  test('gate prints --allow-empty-original only for an empty derivation', () => {
    withTempDir((dir) => {
      const cases = [
        { name: 'empty-stored', stored: '', expectFlag: true },
        {
          name: 'shape5-empty',
          stored: plannedDescription({ originalSeparator: '\n', originalBody: '' }),
          expectFlag: true,
        },
        {
          name: 'shape5-whitespace',
          stored: plannedDescription({ originalSeparator: '\n\n', originalBody: '\n  \n' }),
          expectFlag: true,
        },
        {
          name: 'non-empty-planned',
          stored: plannedDescription({ originalBody: 'Real notes.\n' }),
          expectFlag: false,
        },
        {
          name: 'non-empty-raw',
          stored: 'Fresh notes.\n',
          expectFlag: false,
        },
      ]

      for (const { name, stored, expectFlag } of cases) {
        const storedPath = join(dir, `${name}.source.md`)
        const outPath = join(dir, `${name}.orig.md`)
        const receiptPath = join(dir, `${name}.receipt.json`)
        writeFileSync(storedPath, stored, 'utf8')

        const ext = runCli([
          'extract',
          '--stored',
          storedPath,
          '--out-file',
          outPath,
          '--receipt',
          receiptPath,
        ])
        assert.equal(ext.status, 0, `${name}: ${ext.stderr}`)

        const gate = runCli(['gate', '--stored', storedPath, '--snapshot', outPath])
        assert.equal(gate.status, 0, `${name}: ${gate.stderr}`)
        assert.equal(gate.stdout, expectFlag ? '--allow-empty-original\n' : '', name)
      }
    })
  })

  test('usage errors exit 64 and --help exits 0', () => {
    const help = runCli(['--help'])
    assert.equal(help.status, 0)
    assert.match(help.stdout, /extract/)
    assert.match(help.stdout, /gate/)

    const invalidCases = [
      [],
      ['bogus'],
      ['extract', 'extra', '--stored', 'a', '--out-file', 'b', '--receipt', 'c'],
      ['extract', '--stored', 'a', '--out-file', 'b'],
      ['extract', '--stored', 'a', '--receipt', 'c'],
      ['extract', '--out-file', 'b', '--receipt', 'c'],
      ['extract', '--stored', 'a', '--out-file', 'b', '--receipt', 'c', '--snapshot', 'd'],
      ['extract', '--stored', 'a', '--out-file', 'b', '--receipt', 'c', '--unknown', 'x'],
      ['gate', '--stored', 'a'],
      ['gate', '--snapshot', 'b'],
      ['gate', '--stored', 'a', '--snapshot', 'b', '--out-file', 'c'],
      ['gate', '--stored', 'a', '--snapshot', 'b', '--receipt', 'c'],
    ]
    for (const args of invalidCases) {
      const res = runCli(args)
      assert.equal(res.status, 64, `expected 64 for ${JSON.stringify(args)}, got ${res.status}`)
      assert.equal(res.stdout, '')
    }
  })

  test('missing input file exits 1', () => {
    withTempDir((dir) => {
      const res = runCli([
        'gate',
        '--stored',
        join(dir, 'does-not-exist.md'),
        '--snapshot',
        join(dir, 'also-missing.md'),
      ])
      assert.equal(res.status, 1)
      assert.match(res.stderr, /plan-original-notes:/)
    })
  })
})
