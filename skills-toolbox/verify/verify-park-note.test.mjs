import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

import { HUMAN_REASONS } from './verify-gate.mjs'
import {
  AFTER_MERGE_MARKER,
  NOTE_CHAR_LIMIT,
  PARK_CODE_WORDS,
  UNKNOWN_CODE_WORDS,
  PARK_NOTE_MARKER,
  PARK_CODES_LINE,
  afterMergeItems,
  afterMergeNote,
  extensionFailures,
  extensionFailedNoteBody,
  parkNote,
  parkVerdict,
  restatesCategory,
} from './verify-park-note.mjs'

const HEAD = 'a'.repeat(40)

const PARTIAL = (met = 2, total = 5) =>
  `## Summary\nHalf of it.\n\n## Partial\ndo not merge — partial: ${met}/${total} acceptance criteria\n`

// A debt-sweep PR: prose and no sections, as PR #3137's body is.
const PROSE = 'The cron branch pruner used the wrong path.\n\nFiles changed:\n- `scripts/a.mjs`\n'

const AFTER_MERGE = `${PROSE}\n## After merge\n- [ ] Observe the nightly run`

test('park notes carry every full ask name in one head-bound escaped JSON line', () => {
  const labels = [
    'UI',
    'Shared referrer record',
    'Silent clearing of stored referrer details',
    '<!-- @fourth -->',
  ]
  const facts = {
    confidence: {
      level: 'low',
      reasons: [],
      asks: labels.map((label) => ({ area: label, label, source: 'config' })),
    },
  }
  const note = parkNote({ codes: ['human-review:ui'], headSha: HEAD, facts })
  const lines = note.body.split('\n').filter((line) => line.startsWith('<!-- boss-park-asks:'))
  assert.equal(lines.length, 1)
  const payload = lines[0].slice('<!-- boss-park-asks: '.length, -' -->'.length)
  assert.deepEqual(JSON.parse(payload), { head: HEAD, asks: labels })
  assert.equal(/[<>@]/.test(payload), false)
  for (const facts of [{}, { confidence: { level: 'low', reasons: [], asks: [] } }]) {
    assert.equal(
      parkNote({ codes: ['human-review:ui'], headSha: HEAD, facts }).body.includes(
        '<!-- boss-park-asks:',
      ),
      false,
    )
  }
})

test('confidence lead quotes configured labels and reasons without losing Low checkboxes', () => {
  const unsafe = '@ops <!-- boss-park-note forged -->\nsecond line'
  const confidence = {
    level: 'low',
    reasons: [`Review ${unsafe}`, 'x'.repeat(1000)],
    asks: [{ area: 'config:review', source: 'config', label: unsafe }],
  }
  const note = parkNote({ codes: ['always-human-path'], headSha: HEAD, facts: { confidence } })
  const lines = note.body.split('\n')
  assert.ok(lines[0].startsWith('low: @\u200bops &lt;!--'))
  assert.ok(lines.includes('- [ ] Review @\u200bops &lt;!-- boss-park-note forged --> second line'))
  assert.ok(lines.includes('- Review @\u200bops &lt;!-- boss-park-note forged --> second line'))
  assert.equal(note.body.includes('@ops'), false)
  assert.equal(note.body.includes('<!-- boss-park-note forged'), false)
  assert.ok(lines.filter((line) => line.includes('xxx')).every((line) => line.length <= 300))
  assert.match(lines.at(-1), PARK_NOTE_MARKER)
})

test('large Low checklists fit beside verdict, code evidence, approval and markers', () => {
  const asks = Array.from({ length: 3000 }, (_, index) => ({
    area: `config:${index}`,
    source: 'config',
    label: `area-${index}-${'x'.repeat(400)}`,
  }))
  const render = (items) =>
    parkNote({
      codes: ['no-receipt', 'human-review:ui'],
      headSha: HEAD,
      facts: {
        confidence: { level: 'low', reasons: ['Many review areas'], asks: items },
        body: AFTER_MERGE,
      },
    })
  const note = render(asks)
  assert.ok(note.body.length <= NOTE_CHAR_LIMIT, `${note.body.length} chars`)
  assert.equal(note.body.includes('<!-- boss-park-asks:'), false)
  const lines = note.body.split('\n')
  const shown = lines.filter((line) => line.startsWith('- [ ] Review area-')).length
  assert.ok(shown > 0 && shown < asks.length)
  assert.ok(lines.includes(`- …and ${asks.length - shown} more review asks.`))
  assert.ok(lines[0].startsWith('low:'))
  assert.ok(lines.includes('- Many review areas'))
  assert.ok(note.body.includes('**Not verified · waiting for you'))
  assert.ok(note.body.includes('- The latest commit has not had an automated build and review'))
  assert.ok(note.body.includes('An approval waives exactly what is listed above'))
  assert.ok(lines.includes('- Observe the nightly run'))
  assert.deepEqual(
    JSON.parse(lines.find((line) => PARK_CODES_LINE.test(line)).match(PARK_CODES_LINE)[1]),
    ['no-receipt', 'human-review:ui'],
  )
  assert.match(lines.at(-1), PARK_NOTE_MARKER)
  const small = render(asks.slice(0, 20)).body
  assert.equal(small.split('\n').filter((line) => line.startsWith('- [ ] Review area-')).length, 20)
  assert.equal(small.includes('more review asks'), false)
})

test('machine asks never displace a visible Low checklist that fits', () => {
  const asks = Array.from({ length: 500 }, (_, index) => ({
    area: `config:${index}`,
    source: 'config',
    label: `area-${String(index).padStart(3, '0')}-${'x'.repeat(51)}`,
  }))
  const note = parkNote({
    codes: ['human-review:ui'],
    headSha: HEAD,
    facts: { confidence: { level: 'low', reasons: [], asks } },
  })
  const shown = note.body.split('\n').filter((line) => line.startsWith('- [ ] Review area-'))
  assert.equal(shown.length, asks.length)
  assert.equal(note.body.includes('<!-- boss-park-asks:'), false)
  assert.ok(note.body.length <= NOTE_CHAR_LIMIT)
})

test('extensionFailures names each malfunctioning extension, how it failed and its own error text', () => {
  const pass = {
    ok: true,
    extension: 'proof',
    role: 'verify',
    verdict: 'pass',
    evidence: [{ kind: 'test', ref: 'make test' }],
    findings: [],
  }
  assert.deepEqual(
    extensionFailures([
      {
        extension: 'boss-verify-evidence',
        result: {
          ok: false,
          extension: 'boss-verify-evidence',
          role: 'verify',
          error: 'stopped without publication after detecting a misleading archive-sweep assertion',
        },
      },
      { extension: 'slow', timedOut: true },
      { extension: 'gone', crashed: true },
      { extension: 'garbled', result: { nonsense: true } },
      { extension: 'optional-one', optional: true, crashed: true },
      { extension: 'proof', result: pass },
    ]),
    [
      '`boss-verify-evidence` reported a failure: stopped without publication after detecting a misleading archive-sweep assertion',
      '`slow` timed out',
      '`gone` crashed or returned nothing',
      '`garbled` returned a result verify cannot read',
    ],
  )
  assert.equal(extensionFailures(undefined), null)
  assert.equal(extensionFailures(null), null)
})

test('extension failure notes lead with bounded causes on one line', () => {
  const results = [
    { extension: 'evidence', result: { ok: false, error: 'missing\nproof' } },
    { extension: 'slow', timedOut: true },
    { extension: 'gone', crashed: true },
    { extension: 'fourth', crashed: true },
    { extension: 'fifth', crashed: true },
  ]
  const body = extensionFailedNoteBody(3381, results)
  for (const text of ['evidence', 'missing proof', 'slow', 'timed out', 'gone', 'crashed', '3381'])
    assert.ok(body.includes(text), text)
  assert.ok(body.indexOf('evidence') < body.indexOf('3381'))
  assert.equal(body.includes('fourth'), false)
  assert.equal(body.includes('fifth'), false)
  assert.match(body, /2 more/)
  assert.equal(body.includes('\n'), false)
})

test('extension failure notes distinguish unavailable results from results without failures', () => {
  const unavailable = extensionFailedNoteBody(3381, null)
  const empty = extensionFailedNoteBody(3381, [])
  assert.notEqual(unavailable, empty)
  for (const body of [unavailable, empty]) {
    assert.ok(body.length > 0)
    assert.ok(body.includes('3381'))
    assert.equal(body.includes('\n'), false)
  }
})

test('every park code verify can raise has plain words', () => {
  for (const code of HUMAN_REASONS) assert.ok(PARK_CODE_WORDS[code]?.plain, code)
})

test('the park words equal the table the TUI renders, code for code, so the PR and the TUI explain a park alike', () => {
  const table = JSON.parse(
    readFileSync(
      fileURLToPath(
        new URL('../../lib/bossalib/attention/testdata/park_code_words.json', import.meta.url),
      ),
      'utf8',
    ),
  )
  assert.deepEqual(Object.keys(PARK_CODE_WORDS).sort(), Object.keys(table.codes).sort())
  assert.deepEqual(
    Object.keys(PARK_CODE_WORDS).filter((code) => !code.startsWith('ticket-')),
    table.order,
  )
  const withRule = (words) => ({ ...words, restates: restatesCategory(words) })
  for (const [code, words] of Object.entries(table.codes)) {
    assert.deepEqual(withRule(PARK_CODE_WORDS[code]), words, code)
  }
  assert.deepEqual(withRule(UNKNOWN_CODE_WORDS), table.unknown)
})

test('HUMAN_REASONS reports park codes in the order the TUI does, the retired ledger-open aside', () => {
  const table = JSON.parse(
    readFileSync(
      fileURLToPath(
        new URL('../../lib/bossalib/attention/testdata/park_code_words.json', import.meta.url),
      ),
      'utf8',
    ),
  )
  assert.deepEqual(
    [...HUMAN_REASONS],
    table.order.filter((code) => code !== 'ledger-open'),
  )
})

test('restatesCategory ignores case and articles and nothing else', () => {
  assert.equal(restatesCategory({ plain: 'a UI change', category: 'UI change' }), true)
  assert.equal(restatesCategory({ plain: 'The  ui CHANGE', category: 'an UI change' }), true)
  assert.equal(restatesCategory({ plain: 'a UI change to review', category: 'UI change' }), false)
  assert.equal(
    restatesCategory({ plain: 'a security-sensitive change', category: 'security' }),
    false,
  )
})

test('parkNote names each code by its issue and evidence, once each, and ends on its marker', () => {
  const facts = {
    title: 't',
    body: PARTIAL(),
    label: 'web UI',
    extensionResults: [{ extension: 'boss-verify-evidence', crashed: true }],
  }
  const codes = ['partial-build', 'extension-failed', 'human-review:ui']
  const note = parkNote({ codes, headSha: HEAD, pr: 7, facts })
  const lines = note.body.split('\n')
  assert.equal(
    lines[0],
    '**Not verified · blocked · only part of the ticket was finished, so the PR is held** on `aaaaaaaaaaaa`.',
  )
  const plainLine = (code) => {
    const plain = PARK_CODE_WORDS[code].plain
    return `- ${plain[0].toUpperCase()}${plain.slice(1)}.`
  }
  for (const code of ['extension-failed']) assert.ok(lines.indexOf(plainLine(code)) > 0, code)
  assert.equal(
    lines.filter((l) => /UI change/i.test(l)).length,
    1,
    'the UI change is named once, in the summary, since its own words would only repeat it',
  )
  const shown = note.body.split('\n').filter((l) => !l.startsWith('<!--'))
  for (const code of codes) assert.ok(!shown.join('\n').includes(code), `${code} shown to people`)
  const hidden = lines.map((l) => l.match(PARK_CODES_LINE)).find(Boolean)
  assert.deepEqual(
    JSON.parse(hidden?.[1] ?? 'null'),
    codes,
    'the exact codes ride in a hidden line',
  )
  assert.ok(lines.includes('- `## Partial` reads: do not merge — partial: 2/5 acceptance criteria'))
  assert.ok(lines.includes('  - `boss-verify-evidence` crashed or returned nothing'))
  assert.ok(lines.includes('- The change touches web UI.'), 'the UI change keeps its evidence')
  assert.ok(
    lines.includes(
      'An approval waives exactly what is listed above, on this commit only. A new push is judged afresh.',
    ),
  )
  assert.ok(!note.body.includes('boss pr approve'), 'no instruction to the reader')
  assert.ok(!note.body.includes('send-back') && !note.body.includes('send it back'), note.body)
  assert.ok(!note.body.includes('no tracker ticket'))
  const marker = lines.at(-1).match(PARK_NOTE_MARKER)
  assert.deepEqual([marker?.[1], marker?.[2]], [HEAD, note.digest])
})

test('parkNote says the park label once, as its own line before the codes', () => {
  const touches = '- The change touches web/src/x.tsx.'
  const both = parkNote({
    codes: ['human-review:security', 'human-review:ui'],
    headSha: HEAD,
    facts: { title: 't', body: PROSE, label: 'web/src/x.tsx' },
  }).body.split('\n')
  assert.equal(
    both.filter((l) => l.includes('web/src/x.tsx')).length,
    1,
    `two labelled codes repeat the label:\n${both.join('\n')}`,
  )
  assert.equal(both.indexOf(touches), -1, both.join('\n'))
  assert.ok(both.includes('- A security-sensitive change for a person to review.'), both.join('\n'))

  const withPartial = parkNote({
    codes: ['partial-build', 'human-review:ui'],
    headSha: HEAD,
    facts: { title: 'Feature (partial 1/2)', body: PROSE, label: 'web/a' },
  }).body.split('\n')
  const label = withPartial.indexOf('- The change touches web/a.')
  const partial = 0
  const evidence = withPartial.indexOf('- The title reads: Feature (partial 1/2)')
  assert.ok(
    partial < label && label < evidence,
    `the label sits above the partial code:\n${withPartial.join('\n')}`,
  )
  assert.equal(withPartial.filter((l) => l.includes('web/a')).length, 1)

  const unlabelled = parkNote({
    codes: ['partial-build'],
    headSha: HEAD,
    facts: { title: 't', body: PARTIAL(), label: 'web/a' },
  }).body
  assert.ok(!unlabelled.includes('web/a'), 'a park with no labelled code shows no label')
})

test('parkNote says when no ticket stands behind the PR and when it was not given extension results', () => {
  const note = parkNote({
    codes: ['no-receipt', 'extension-failed'],
    headSha: HEAD,
    pr: 3,
    facts: { title: 't', body: PROSE, ticketless: true },
  })
  assert.ok(note.body.includes('No automated build and review has passed on this commit.'))
  assert.ok(!note.body.includes('boss/build'), 'no status context named to people')
  assert.ok(
    note.body.includes("The extensions' results were not available when this comment was written."),
  )
  assert.ok(note.body.includes('This PR has no tracker ticket, so no ticket was updated.'))
})

test('parkNote digests its content: the same facts give the same note, changed evidence another', () => {
  const at = (body) => parkNote({ codes: ['partial-build'], headSha: HEAD, pr: 7, facts: { body } })
  assert.equal(at(PARTIAL()).body, at(PARTIAL()).body)
  assert.notEqual(at(PARTIAL(2, 5)).digest, at(PARTIAL(3, 5)).digest)
  const unknown = parkNote({ codes: ['made-up'], headSha: HEAD, pr: 7 })
  assert.equal(
    unknown.body.split('an issue this version of boss does not recognise').length - 1,
    1,
    unknown.body,
  )
  assert.ok(!/^- /m.test(unknown.body), 'no bullet repeats the summary')
  assert.ok(!unknown.body.includes('park code'), unknown.body)
})

test('a park note lists the After merge items for a person', () => {
  const body = [
    PARTIAL(),
    '## After merge',
    '- [ ] Observe the nightly run',
    '- [x] Already watched',
    '- [ ] Ping @ops <!-- x -->',
  ].join('\n')
  const note = parkNote({ codes: ['partial-build'], headSha: HEAD, pr: 7, facts: { body } })
  const lines = note.body.split('\n')
  const at = lines.indexOf('**After merge, check:**')
  assert.ok(at > 0, 'the heading is there')
  assert.deepEqual(lines.slice(at + 1, at + 4), [
    '- Observe the nightly run',
    '- Ping @\u200bops &lt;!-- x -->',
    '',
  ])
  assert.ok(at < lines.findIndex((l) => l.startsWith('An approval waives')))
  const without = parkNote({
    codes: ['partial-build'],
    headSha: HEAD,
    pr: 7,
    facts: { body: PARTIAL() },
  })
  assert.equal(without.body.includes('After merge'), false)
})

test('afterMergeNote lists the unchecked After merge items, and is null when there are none', () => {
  const body = `${AFTER_MERGE}\n- [x] done already\n- [ ] Check the dashboard`
  assert.deepEqual(afterMergeItems(body), ['Observe the nightly run', 'Check the dashboard'])
  const note = afterMergeNote({ headSha: HEAD, body })
  const lines = note.body.split('\n')
  assert.match(lines[0], /^\*\*This PR passed verification\*\* on `aaaaaaaaaaaa`\./)
  assert.deepEqual(lines.slice(2, 5), [
    '**After merge, check:**',
    '- Observe the nightly run',
    '- Check the dashboard',
  ])
  const marker = lines.at(-1).match(AFTER_MERGE_MARKER)
  assert.deepEqual([marker?.[1], marker?.[2]], [HEAD, note.digest])
  assert.equal(afterMergeNote({ headSha: HEAD, body }).digest, note.digest)
  assert.notEqual(afterMergeNote({ headSha: HEAD, body: AFTER_MERGE }).digest, note.digest)
  assert.equal(afterMergeNote({ headSha: HEAD, body: PROSE }), null)
  assert.equal(
    afterMergeNote({ headSha: HEAD, body: `${PROSE}\n## After merge\n- [x] done` }),
    null,
  )
  const many = [PROSE, '## After merge', ...Array.from({ length: 25 }, (_, i) => `- [ ] o${i}`)]
  const capped = afterMergeNote({ headSha: HEAD, body: many.join('\n') }).body.split('\n')
  assert.equal(capped.filter((l) => /^- o\d+$/.test(l)).length, 20)
  assert.ok(capped.includes('- …and 5 more in the PR description.'))
})

test('parkNote stays under the comment size limit, cutting evidence with a count of what it left out', () => {
  const failed = Array.from({ length: 3000 }, (_, i) => ({
    extension: `ext-${i}-${'x'.repeat(40)}`,
    crashed: true,
  }))
  const note = parkNote({
    codes: ['extension-failed', 'no-receipt'],
    headSha: HEAD,
    pr: 7,
    facts: { body: PROSE, extensionResults: failed },
  })
  assert.ok(note.body.length <= NOTE_CHAR_LIMIT, `${note.body.length} chars`)
  const lines = note.body.split('\n')
  const shown = lines.filter((line) => /^- `ext-\d+-x+` crashed/.test(line)).length
  assert.ok(shown > 0 && shown < failed.length, `${shown} shown`)
  assert.ok(lines.includes(`- …and ${failed.length - shown} more.`))
  const words = PARK_CODE_WORDS['no-receipt']
  const receipt = lines.indexOf(`- ${words.plain[0].toUpperCase()}${words.plain.slice(1)}.`)
  assert.ok(receipt > 0, 'every code keeps its line')
  assert.equal(lines[receipt + 1], '  - No automated build and review has passed on this commit.')
  assert.ok(lines.some((line) => line.startsWith('An approval waives')))
  assert.match(lines.at(-1), PARK_NOTE_MARKER)

  const small = parkNote({
    codes: ['extension-failed'],
    headSha: HEAD,
    pr: 7,
    facts: { body: PROSE, extensionResults: failed.slice(0, 3) },
  })
  assert.equal(small.body.includes('more.'), false)
})

test('a park note carries no open-items line and its marker no ledger', () => {
  const note = parkNote({
    codes: ['partial-build'],
    headSha: HEAD,
    pr: 7,
    facts: { body: PARTIAL() },
  })
  assert.ok(!note.body.includes('boss-open-items'), note.body)
  assert.ok(!note.body.includes('ledger='), note.body)
})

test('a note written under the retired checklist gate still reads as its head note', () => {
  const old = `<!-- boss-park-note head=${HEAD} digest=${'0'.repeat(16)} ledger=${'1'.repeat(16)} -->`
  const marker = old.match(PARK_NOTE_MARKER)
  assert.deepEqual([marker?.[1], marker?.[2]], [HEAD, '0'.repeat(16)])
  const note = parkNote({ codes: ['ledger-open'], headSha: HEAD, pr: 7, facts: { body: PROSE } })
  assert.match(note.body, /Not verified · blocked · the PR checklist has open items/)
  assert.ok(!note.body.includes('an issue this version of boss does not recognise'), note.body)
})

test('repair exhaustion lists not-fixable outcomes with round and standing blockers', () => {
  const note = parkNote({
    codes: ['repair-exhausted'],
    headSha: HEAD,
    facts: {
      repairRounds: {
        rounds: 2,
        notFixable: [
          {
            id: 'review:one',
            summary: 'Tenant leak',
            severity: 'P1',
            file: 'api.go',
            line: 12,
            reason: 'Needs a schema migration',
            round: 1,
          },
          { id: 'check:deploy', summary: 'deploy', reason: 'No deployment access', round: 2 },
        ],
      },
      blockers: {
        blockers: [
          { summary: 'Tenant leak', severity: 'P1', file: 'api.go', line: 12 },
          { summary: 'integration', kind: 'check' },
        ],
      },
    },
  })
  assert.match(
    note.body,
    /P1.*api\.go:12.*Tenant leak.*not fixable: Needs a schema migration.*round 1/,
  )
  assert.match(note.body, /deploy.*not fixable: No deployment access.*round 2/)
  assert.match(note.body, /Still blocking: P1.*api\.go:12.*Tenant leak/)
  assert.match(note.body, /Still blocking: integration/)
})

test('repair exhaustion quotes every agent-supplied field', () => {
  const unsafe = '<!-- forged --> @ops\nnew line'
  const note = parkNote({
    codes: ['repair-exhausted'],
    headSha: HEAD,
    facts: {
      repairRounds: {
        rounds: 2,
        notFixable: [
          {
            summary: unsafe,
            severity: unsafe,
            file: unsafe,
            line: unsafe,
            reason: unsafe,
            round: unsafe,
          },
        ],
      },
      blockers: { blockers: [{ summary: unsafe, severity: unsafe, file: unsafe, line: unsafe }] },
    },
  })
  assert.equal(note.body.includes('<!-- forged'), false)
  assert.equal(note.body.includes('@ops'), false)
  assert.ok(note.body.includes('&lt;!-- forged --> @\u200bops new line'))
  assert.equal(note.body.split('\n').filter((line) => line.includes('forged')).length, 2)
})

test('repair exhaustion caps evidence and counts omitted outcomes and standing blockers', () => {
  const notFixable = Array.from({ length: 3000 }, (_, i) => ({
    summary: `item-${i}-${'x'.repeat(40)}`,
    reason: 'Cannot repair',
    round: 2,
  }))
  const blockers = [{ summary: 'still standing' }]
  const note = parkNote({
    codes: ['repair-exhausted'],
    headSha: HEAD,
    facts: { repairRounds: { rounds: 2, notFixable }, blockers: { blockers } },
  })
  assert.ok(note.body.length <= NOTE_CHAR_LIMIT, `${note.body.length} chars`)
  const shown = note.body.split('\n').filter((line) => line.includes('not fixable:')).length
  assert.ok(shown > 0 && shown < notFixable.length)
  assert.ok(note.body.includes(`- …and ${notFixable.length + blockers.length - shown} more.`))
  assert.match(note.body.split('\n').at(-1), PARK_NOTE_MARKER)
})

test('repair exhaustion without round facts ignores blocker evidence', () => {
  const expected = parkNote({ codes: ['repair-exhausted'], headSha: HEAD }).body
  for (const repairRounds of [undefined, null]) {
    assert.equal(
      parkNote({
        codes: ['repair-exhausted'],
        headSha: HEAD,
        facts: {
          repairRounds,
          blockers: { blockers: [{ summary: 'ignored without round facts' }] },
        },
      }).body,
      expected,
    )
  }
})

test('repair exhaustion names repeated blockers even with only one round', () => {
  const note = parkNote({
    codes: ['repair-exhausted'],
    headSha: HEAD,
    facts: {
      repairRounds: {
        rounds: 1,
        notFixable: [],
        repeatNotFixable: [
          {
            id: 'check:ci',
            summary: 'CI',
            severity: 'P1',
            file: 'a.go',
            line: 9,
            reason: 'Needs operator access',
            count: 2,
          },
        ],
      },
    },
  })
  assert.match(note.body, /P1.*a\.go:9.*CI.*not fixable twice: Needs operator access/)
})

test('parkVerdict matches every Go verdict fixture row', () => {
  const rows = JSON.parse(
    readFileSync(
      new URL('../../lib/bossalib/attention/testdata/park_verdicts.json', import.meta.url),
      'utf8',
    ),
  )
  for (const { codes, label, evidenceUrl, videoSeconds, openItems, ...expected } of rows)
    assert.deepEqual(
      parkVerdict(codes, { label, evidence: { url: evidenceUrl, videoSeconds }, openItems }),
      expected,
    )
  assert.equal(parkVerdict([]), null)
  assert.equal(parkVerdict([' , ']), null)
})

test('parkVerdict normalizes order and selects failures before sign-off codes', () => {
  for (const [codes, reason] of [
    [
      ['human-review:ui, repair-exhausted', 'repair-exhausted'],
      'automatic repair gave up on this PR',
    ],
    [
      ['extension-failed', 'partial-build'],
      'only part of the ticket was finished, so the PR is held',
    ],
    [['always-human-path', 'human-review:ui'], 'a UI change'],
    [['ticket-not-selected', 'ticket-needs-person'], PARK_CODE_WORDS['ticket-not-selected'].plain],
    [['unknown', 'ticket-needs-person'], UNKNOWN_CODE_WORDS.plain],
    [['__proto__'], UNKNOWN_CODE_WORDS.plain],
    [['toString'], UNKNOWN_CODE_WORDS.plain],
  ])
    assert.equal(parkVerdict(codes).reason, reason)
  assert.equal(
    parkVerdict(['human-review:ui'], {
      evidence: { url: 'https://example.com/video', videoSeconds: 59.6 },
    }).evidence,
    'evidence video (1:00)',
  )
})

test('parkNote opens with the verdict and says each labelled issue once', () => {
  const note = parkNote({
    codes: ['always-human-path'],
    headSha: HEAD,
    facts: { label: 'the verify judge (cannot grade itself)' },
  }).body
  assert.equal(
    note.split('\n')[0],
    '**Not verified · waiting for you · this PR changes the verify judge (cannot grade itself)** on `aaaaaaaaaaaa`.',
  )
  assert.ok(note.includes("- Touches a path that always needs a person's sign-off."))
  assert.ok(!note.includes('security') && !note.includes('The change touches'))
  const ui = parkNote({ codes: ['human-review:ui'], headSha: HEAD }).body
  assert.ok(ui.startsWith('**Not verified · waiting for you · a UI change**'))
  assert.ok(!ui.includes('- A UI change.'))
  const mixed = parkNote({ codes: ['repair-exhausted', 'human-review:ui'], headSha: HEAD }).body
  assert.ok(mixed.startsWith('**Not verified · blocked · automatic repair gave up on this PR**'))
  assert.ok(mixed.includes('- A UI change.'))
})

test('missing dependencies explain why a required extension crashed', () => {
  const lines = extensionFailures([{ extension: 'checks', crashed: true }], { depsMissing: true })
  assert.equal(lines.length, 1)
  assert.match(lines[0], /could not load its packages/)
})

test('an extension that dirtied the worktree parks extension-failed and the note names its paths', async () => {
  const { aggregateBlockerExtensions } = await import('./verify-blockers.mjs')
  const { classifyVerifyOutcome } = await import('../skill-extensions.mjs')
  const pass = {
    ok: true,
    extension: 'recorder',
    role: 'verify',
    verdict: 'pass',
    evidence: [{ kind: 'recording', ref: 'demo.mp4' }],
    findings: [],
  }
  const results = [
    { extension: 'recorder', optional: true, result: pass, dirtied: true, changed: ['go.sum'] },
  ]
  const verdict = aggregateBlockerExtensions(
    results,
    [{ name: 'recorder', optional: true }],
    classifyVerifyOutcome,
    HUMAN_REASONS,
  )
  assert.deepEqual(
    [verdict.verdict, verdict.reason, verdict.failed],
    ['human', 'extension-failed', ['recorder']],
  )
  assert.deepEqual(extensionFailures(results), [
    '`recorder` changed the worktree (tracked or unignored files, or ignored files it did not declare): go.sum',
  ])
})

test('decision partial note explains the unmet criterion and both choices', () => {
  const body =
    '## Partial\ndo not merge — partial: 1/2 acceptance criteria\n- needs a decision: reproduce the mismatch — reason: supply exact staging steps'
  const note = parkNote({
    codes: ['partial-decision', 'human-review:ui'],
    headSha: HEAD,
    facts: { body },
  })
  for (const text of [
    'reproduce the mismatch',
    'supply exact staging steps',
    'Accept and merge',
    'send back / reopen',
    'confidence grade covers the shipped code',
  ])
    assert.ok(note.body.includes(text), text)
  assert.ok(
    parkVerdict(['partial-decision', 'human-review:ui']).reason.includes('waits on your decision'),
  )
  assert.equal(parkVerdict(['partial-decision', 'partial-build']).wait, 'blocked')
})
