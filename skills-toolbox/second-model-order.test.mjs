import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import {
  SECOND_MODEL_AGENTS,
  DEFAULT_SECOND_MODEL_ORDER,
  normalizeSecondModelSetting,
  secondModelCandidates,
} from './second-model-order.mjs'
import { loadSkillConfig, reviewSecondModel } from './skill-config.mjs'

function withCapturedWarnings(fn) {
  const warnings = []
  const origWarn = console.warn
  console.warn = (...args) => warnings.push(args.join(' '))
  try {
    const result = fn()
    return { result, warnings }
  } finally {
    console.warn = origWarn
  }
}

function makeTempConfigDir(t, configObj) {
  const dir = mkdtempSync(join(tmpdir(), 'second-model-order-'))
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  writeFileSync(join(dir, '.boss-skills.json'), JSON.stringify(configObj), 'utf8')
  return dir
}

test('SECOND_MODEL_AGENTS and DEFAULT_SECOND_MODEL_ORDER expose frozen canonical order', () => {
  assert.deepEqual(SECOND_MODEL_AGENTS, ['codex', 'claude', 'antigravity'])
  assert.deepEqual(DEFAULT_SECOND_MODEL_ORDER, ['codex', 'claude', 'antigravity'])
  assert.equal(Object.isFrozen(SECOND_MODEL_AGENTS), true)
  assert.equal(Object.isFrozen(DEFAULT_SECOND_MODEL_ORDER), true)
})

test('normalizeSecondModelSetting accepts booleans and valid ordered agent arrays', () => {
  assert.deepEqual(normalizeSecondModelSetting(true), { value: true, warning: null })
  assert.deepEqual(normalizeSecondModelSetting(false), { value: false, warning: null })

  const input = ['antigravity', 'codex']
  const normalized = normalizeSecondModelSetting(input)
  assert.deepEqual(normalized, { value: ['antigravity', 'codex'], warning: null })
  assert.notEqual(normalized.value, input)

  assert.deepEqual(normalizeSecondModelSetting(['claude']), {
    value: ['claude'],
    warning: null,
  })
  assert.deepEqual(normalizeSecondModelSetting(['antigravity', 'claude', 'codex']), {
    value: ['antigravity', 'claude', 'codex'],
    warning: null,
  })
})

test('normalizeSecondModelSetting rejects malformed values with descriptive warnings and defaults to true', () => {
  const unknown = normalizeSecondModelSetting(['codex', 'gemini'])
  assert.equal(unknown.value, true)
  assert.match(unknown.warning, /unknown agent.*gemini/i)
  assert.match(unknown.warning, /; using true$/)

  const duplicate = normalizeSecondModelSetting(['codex', 'antigravity', 'codex'])
  assert.equal(duplicate.value, true)
  assert.match(duplicate.warning, /duplicate.*codex/i)
  assert.match(duplicate.warning, /; using true$/)

  const empty = normalizeSecondModelSetting([])
  assert.equal(empty.value, true)
  assert.match(empty.warning, /empty/i)
  assert.match(empty.warning, /; using true$/)

  for (const badArray of [['codex', 42], [null], [true], [{}]]) {
    const res = normalizeSecondModelSetting(badArray)
    assert.equal(res.value, true)
    assert.match(res.warning, /string/i)
    assert.match(res.warning, /; using true$/)
  }

  for (const scalar of ['codex', 123, null, { order: ['codex'] }, undefined]) {
    const res = normalizeSecondModelSetting(scalar)
    assert.equal(res.value, true)
    assert.ok(typeof res.warning === 'string' && res.warning.length > 0)
    assert.match(res.warning, /; using true$/)
  }
})

test('secondModelCandidates resolves default order minus self for each host', () => {
  assert.deepEqual(secondModelCandidates({ review: { secondModel: true } }, 'claude'), [
    'codex',
    'antigravity',
  ])
  assert.deepEqual(secondModelCandidates({ review: { secondModel: true } }, 'codex'), [
    'claude',
    'antigravity',
  ])
  assert.deepEqual(secondModelCandidates({ review: { secondModel: true } }, 'antigravity'), [
    'codex',
    'claude',
  ])

  assert.deepEqual(secondModelCandidates({}, 'claude'), ['codex', 'antigravity'])
  assert.deepEqual(secondModelCandidates({ review: {} }, 'codex'), ['claude', 'antigravity'])
  assert.deepEqual(secondModelCandidates(null, 'antigravity'), ['codex', 'claude'])
  assert.deepEqual(secondModelCandidates({ review: { secondModel: 'invalid' } }, 'claude'), [
    'codex',
    'antigravity',
  ])
  assert.deepEqual(secondModelCandidates({ review: { secondModel: [] } }, 'claude'), [
    'codex',
    'antigravity',
  ])
})

test('secondModelCandidates honors false and preserves configured order minus self', () => {
  assert.deepEqual(secondModelCandidates({ review: { secondModel: false } }, 'claude'), [])
  assert.deepEqual(secondModelCandidates({ review: { secondModel: false } }, 'codex'), [])
  assert.deepEqual(secondModelCandidates({ review: { secondModel: false } }, 'antigravity'), [])

  const cfg = { review: { secondModel: ['antigravity', 'codex'] } }
  assert.deepEqual(secondModelCandidates(cfg, 'claude'), ['antigravity', 'codex'])
  assert.deepEqual(secondModelCandidates(cfg, 'codex'), ['antigravity'])
  assert.deepEqual(secondModelCandidates(cfg, 'antigravity'), ['codex'])

  assert.deepEqual(secondModelCandidates({ review: { secondModel: ['claude'] } }, 'claude'), [])
})

test('loadSkillConfig keeps valid review.secondModel arrays and keeps reviewSecondModel true', (t) => {
  const dir = makeTempConfigDir(t, {
    review: { secondModel: ['codex', 'antigravity'] },
  })
  const { result: config, warnings } = withCapturedWarnings(() =>
    loadSkillConfig({ cwd: dir, env: {}, home: dir }),
  )
  assert.deepEqual(warnings, [])
  assert.deepEqual(config.review.secondModel, ['codex', 'antigravity'])
  assert.equal(reviewSecondModel(config), true)
  assert.deepEqual(secondModelCandidates(config, 'claude'), ['codex', 'antigravity'])
  assert.deepEqual(secondModelCandidates(config, 'codex'), ['antigravity'])
})

test('loadSkillConfig keeps review.secondModel false and reviewSecondModel false', (t) => {
  const dir = makeTempConfigDir(t, {
    review: { secondModel: false },
  })
  const { result: config, warnings } = withCapturedWarnings(() =>
    loadSkillConfig({ cwd: dir, env: {}, home: dir }),
  )
  assert.deepEqual(warnings, [])
  assert.equal(config.review.secondModel, false)
  assert.equal(reviewSecondModel(config), false)
  assert.deepEqual(secondModelCandidates(config, 'claude'), [])
})

test('loadSkillConfig warns and falls back to true on malformed review.secondModel', (t) => {
  for (const [badValue, expectedPattern] of [
    [['codex', 'bogus'], /unknown agent.*bogus/i],
    [['codex', 'codex'], /duplicate.*codex/i],
    [[], /empty/i],
    [['codex', 7], /string/i],
    ['codex', /review\.secondModel/i],
    [null, /review\.secondModel/i],
  ]) {
    const dir = makeTempConfigDir(t, { review: { secondModel: badValue } })
    const { result: config, warnings } = withCapturedWarnings(() =>
      loadSkillConfig({ cwd: dir, env: {}, home: dir }),
    )
    assert.equal(config.review.secondModel, true)
    assert.equal(reviewSecondModel(config), true)
    assert.equal(warnings.length, 1, `expected 1 warning for ${JSON.stringify(badValue)}`)
    assert.match(warnings[0], /^skill-config: /)
    assert.match(warnings[0], expectedPattern)
    assert.match(warnings[0], /; using true$/)
  }
})
