#!/usr/bin/env node
import { execFileSync } from 'node:child_process'
import { readFileSync, statSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { parseArgs } from 'node:util'
import { normalizeRepositoryIdentity } from './callback/epic-target.mjs'
import {
  CITATION_PATTERN,
  citationAnchors,
  repoRootIsReadable,
  resolveCitationCoordinate,
} from './citation-coordinate.mjs'
import { isMainModule } from './main-module.mjs'
import { parseTargetRepoDeclaration, readOriginIdentity } from './plan/plan-target-repo.mjs'
import {
  fixedStringNeedle,
  globToRegExp,
  keyChangesSection,
  loadSkillConfig,
  parsePlanCheckItems,
  scanFences,
  tokenizeSimpleShell,
} from './skill-config.mjs'

const ANCHOR_WINDOW = 5
const MAX_HITS = 5
const FIXED_SEARCH_FLAGS = new Set(['--fixed-strings', '--fixed-regexp'])
const NOT_EVALUATED_REASON = 'use `grep -nF` or a two-number `wc` budget check'
const ISO_DATE_RE =
  /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?$/
const IDENTIFIER_SPAN_RE = /^[A-Za-z_$][\w$]{2,}$/
const ABSENCE_CLAIM_RE = /\b(?:no|not|none|absent|free|missing|never|unused)\b/i
const LEADING_DIGITS_SEP_RE = /^(\d+)[_-]/
const LEADING_DIGITS_BOUNDARY_RE = /^(\d+)(?!\d)/
const STALE_PREMISE_KINDS = new Set(
  'anchor-missing path-missing refuted count-drift symbol-missing deleted-since-plan'.split(' '),
)
const DRIFT_KINDS = new Set(
  'relocated anchor-missing path-missing short-file not-evaluated premises-unparsed touched-since-plan deleted-since-plan symbol-missing planned-exists planned-collision history-unknown'.split(
    ' ',
  ),
)

function parseSinceDate(since) {
  if (since === undefined || since === null) return { ok: true, value: null }
  if (typeof since !== 'string') return { ok: false, error: 'Invalid --since timestamp' }
  const trimmed = since.trim()
  const m = ISO_DATE_RE.exec(trimmed)
  if (!m) return { ok: false, error: `Invalid --since timestamp: ${since}` }
  const [y, mo, d] = [Number(m[1]), Number(m[2]), Number(m[3])]
  const probe = new Date(Date.UTC(y, mo - 1, d))
  const badDate =
    probe.getUTCFullYear() !== y || probe.getUTCMonth() + 1 !== mo || probe.getUTCDate() !== d
  const badTime =
    m[4] !== undefined &&
    (Number(m[4]) > 23 || Number(m[5]) > 59 || (m[6] !== undefined && Number(m[6]) > 59))
  if (badDate || badTime || !Number.isFinite(Date.parse(trimmed)))
    return { ok: false, error: `Invalid --since timestamp: ${since}` }
  return { ok: true, value: trimmed }
}

function validateBaseRef(base) {
  if (base === undefined || base === null) return { ok: true, value: null }
  const trimmed = typeof base === 'string' ? base.trim() : ''
  if (!trimmed || trimmed.startsWith('-'))
    return { ok: false, error: `Invalid --base ref: ${base}` }
  return { ok: true, value: trimmed }
}

function tracked(root) {
  try {
    return execFileSync('git', ['ls-files', '-z'], {
      cwd: root,
      encoding: 'utf8',
      maxBuffer: 8 * 1024 * 1024,
      stdio: ['ignore', 'pipe', 'pipe'],
    })
      .split('\0')
      .filter(Boolean)
  } catch {
    return null
  }
}

function createTreeReader(root, base) {
  const hasBase = Boolean(base)
  const baseRef = base || 'HEAD'
  const treeCache = new Map()
  const treeSetCache = new Map()
  let workingTracked
  const git = (args, maxBuffer = 8 * 1024 * 1024) =>
    execFileSync('git', args, {
      cwd: root,
      encoding: 'utf8',
      maxBuffer,
      stdio: ['ignore', 'pipe', 'pipe'],
    })
  const gitLine = (args) => {
    try {
      return git(args, 1024 * 1024).trim() || null
    } catch {
      return null
    }
  }
  const runGrep = (args) => {
    try {
      git(args, 1024 * 1024)
      return 'found'
    } catch (error) {
      return error.status === 1 ? 'missing' : 'unknown'
    }
  }
  const trackedFilesAt = (ref) => {
    if (treeCache.has(ref)) return treeCache.get(ref)
    let files = null
    try {
      files = git(['ls-tree', '-r', '--name-only', '-z', ref]).split('\0').filter(Boolean)
    } catch {}
    treeCache.set(ref, files)
    treeSetCache.set(ref, files ? new Set(files) : null)
    return files
  }
  const trackedFiles = () => {
    if (hasBase) return trackedFilesAt(baseRef)
    if (workingTracked === undefined) workingTracked = tracked(root)
    return workingTracked
  }
  const existsInTree = (relPath) => {
    const normalized = relPath.replace(/^\.\//, '')
    if (!normalized || normalized.includes('..') || normalized.startsWith('/')) return false
    if (!hasBase) return resolveCitationCoordinate(root, normalized).ok
    trackedFilesAt(baseRef)
    const fileSet = treeSetCache.get(baseRef)
    return fileSet ? fileSet.has(normalized) : null
  }
  const existsAtRef = (ref, relPath) => {
    try {
      git(['cat-file', '-e', `${ref}:${relPath}`], 1024 * 1024)
      return true
    } catch {
      return false
    }
  }
  const grepSymbol = (symbol) =>
    runGrep(
      hasBase
        ? ['grep', '-n', '-I', '-F', '-w', '-e', symbol, baseRef, '--']
        : ['grep', '-n', '-I', '-F', '-w', '-e', symbol, '--'],
    )
  const grepFileAtRef = (ref, file, symbol) =>
    runGrep(['grep', '-n', '-I', '-F', '-w', '-e', symbol, ref, '--', file])
  const revListBefore = (ref, since) => gitLine(['rev-list', '-1', `--before=${since}`, ref])
  const revParse = (ref) => gitLine(['rev-parse', '--verify', ref])
  const logPathSince = (ref, since, file) => {
    try {
      const output = git(
        ['log', `--since=${since}`, '--format=%h%x09%s', ref, '--', file],
        1024 * 1024,
      )
      const commits = output
        .trimEnd()
        .split('\n')
        .filter(Boolean)
        .map((row) => {
          const tab = row.indexOf('\t')
          return tab === -1
            ? { sha: row, subject: '' }
            : { sha: row.slice(0, tab), subject: row.slice(tab + 1) }
        })
      return { ok: true, commits }
    } catch (error) {
      return { ok: false, error: error.message }
    }
  }
  return {
    hasBase,
    baseRef,
    trackedFiles,
    trackedFilesAt,
    existsInTree,
    existsAtRef,
    grepSymbol,
    grepFileAtRef,
    revListBefore,
    revParse,
    logPathSince,
  }
}
function locations(body, file, anchors) {
  return body.split('\n').flatMap((line, index) =>
    anchors.some((anchor) => {
      const escaped = anchor.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
      return new RegExp(`(?<![\\w$])${escaped}(?![\\w$])`).test(line)
    })
      ? [{ file, line: index + 1 }]
      : [],
  )
}
function relocate(root, anchors) {
  const hits = []
  for (const anchor of anchors) {
    try {
      const output = execFileSync('git', ['grep', '-n', '-I', '-F', '-w', '--', anchor], {
        cwd: root,
        encoding: 'utf8',
        maxBuffer: 1024 * 1024,
      })
      for (const row of output.trimEnd().split('\n')) {
        const match = /^(.*?):(\d+):/.exec(row)
        // git grep can see a tracked symlink; never accept a coordinate outside the root.
        if (match && resolveCitationCoordinate(root, match[1]).ok)
          hits.push({ file: match[1], line: Number(match[2]) })
      }
    } catch (error) {
      if (error.status !== 1) return { locations: [], relocation: 'unknown' }
    }
  }
  return {
    locations: hits.slice(0, MAX_HITS),
    ambiguous: hits.length > MAX_HITS,
    relocation: hits.length ? 'found' : 'missing',
  }
}
function allIdenticalCopies(root, candidates) {
  let first = null
  for (const candidate of candidates) {
    const read = resolveCitationCoordinate(root, candidate)
    if (!read.ok) return false
    let bytes
    try {
      bytes = readFileSync(read.path)
    } catch {
      return false
    }
    if (first === null) first = bytes
    else if (!first.equals(bytes)) return false
  }
  return first !== null
}
function collectPlanPaths(root, blocks) {
  const paths = new Set()
  for (const { text } of blocks) {
    const block = text.replace(/\n\s*/g, ' ')
    for (const { file } of citationAnchors(block)) {
      const read = resolveCitationCoordinate(root, file)
      if (read.ok) paths.add(relative(root, read.path).replace(/\\/g, '/'))
    }
    for (const { file } of pathSpans(text)) {
      if (classifyPathSpan(file).kind !== 'repo-path') continue
      const read = resolveCitationCoordinate(root, file)
      if (read.ok) paths.add(relative(root, read.path).replace(/\\/g, '/'))
    }
  }
  return paths
}
function createShorthandResolver(root, planPaths, getTracked) {
  return function resolveShorthand(span) {
    if (!span || span.includes('..') || span.startsWith('/')) return { kind: 'none' }
    const needle = span.replace(/^\.\//, '')
    if (!needle) return { kind: 'none' }
    const suffix = '/' + needle
    const planHits = [...planPaths].filter((path) => path.endsWith(suffix))
    if (planHits.length === 1) {
      return { kind: 'resolved', resolvedAs: planHits[0], resolution: 'plan-path' }
    }
    const trackedFiles = getTracked()
    if (!trackedFiles) return { kind: 'none' }
    const candidates = trackedFiles.filter((path) => path.endsWith(suffix))
    if (candidates.length === 0) return { kind: 'none' }
    if (candidates.length === 1) {
      return resolveCitationCoordinate(root, candidates[0]).ok
        ? { kind: 'resolved', resolvedAs: candidates[0], resolution: 'suffix' }
        : { kind: 'none' }
    }
    const prefixHits = candidates.filter((candidate) => {
      const prefix = candidate.slice(0, candidate.length - needle.length)
      return [...planPaths].some((planPath) => planPath.startsWith(prefix))
    })
    if (prefixHits.length === 1 && resolveCitationCoordinate(root, prefixHits[0]).ok) {
      return { kind: 'resolved', resolvedAs: prefixHits[0], resolution: 'plan-prefix' }
    }
    if (allIdenticalCopies(root, candidates)) {
      const shortest = [...candidates].sort(
        (a, b) => a.length - b.length || (a < b ? -1 : a > b ? 1 : 0),
      )[0]
      return { kind: 'resolved', resolvedAs: shortest, resolution: 'identical-copies' }
    }
    return { kind: 'ambiguous', candidates: candidates.slice(0, MAX_HITS) }
  }
}
function citation(root, file, line, anchors, resolveShorthand) {
  let target = file
  let resolved = null
  let coordinate = resolveCitationCoordinate(root, file, line)
  if (!coordinate.ok && coordinate.code === 'unreadable' && resolveShorthand) {
    const hit = resolveShorthand(file)
    if (hit.kind === 'resolved') {
      const next = resolveCitationCoordinate(root, hit.resolvedAs, line)
      if (next.ok || next.code === 'short-file') {
        target = hit.resolvedAs
        resolved = { resolvedAs: hit.resolvedAs, resolution: hit.resolution }
        coordinate = next
      }
    } else if (hit.kind === 'ambiguous') {
      return {
        kind: 'path-missing',
        reason: coordinate.code,
        candidates: hit.candidates,
        ...(anchors.length ? relocate(root, anchors) : {}),
      }
    }
  }
  if (!coordinate.ok && coordinate.code !== 'short-file') {
    return {
      kind: 'path-missing',
      reason: coordinate.code,
      ...(coordinate.code !== 'escapes-root' && anchors.length ? relocate(root, anchors) : {}),
    }
  }
  if (!anchors.length) {
    return {
      kind: coordinate.ok ? 'current' : 'short-file',
      unanchored: true,
      ...(resolved ? { ...resolved, locations: [{ file: target, line }] } : {}),
    }
  }
  const body = coordinate.ok ? coordinate.body : resolveCitationCoordinate(root, target).body
  const hits = locations(body, target, anchors)
  if (hits.length)
    return {
      kind: hits.some((hit) => Math.abs(hit.line - line) <= ANCHOR_WINDOW) ? 'current' : 'moved',
      locations: hits,
      ...(resolved ?? {}),
    }
  const elsewhere = relocate(root, anchors)
  return {
    kind:
      elsewhere.relocation === 'found'
        ? 'relocated'
        : elsewhere.relocation === 'unknown'
          ? 'unknown'
          : 'anchor-missing',
    ...elsewhere,
    ...(resolved ?? {}),
  }
}

// Reject syntax rather than executing it. Quoted literal metacharacters remain valid search text.
function simpleCommand(command) {
  let quote = null
  for (const char of command) {
    if (quote) {
      if (quote === '"' && /[$`\\]/.test(char)) return false
      if (char === quote) quote = null
      continue
    }
    if (char === "'" || char === '"') {
      quote = char
      continue
    }
    if (/[;|&$`\\>\n\r()]/.test(char)) return false
  }
  return quote === null
}
function premise(root, item) {
  const command = item.check || ''
  const pending = { kind: 'not-evaluated', command, reason: NOT_EVALUATED_REASON }
  if (!simpleCommand(command)) return pending
  const tokens = tokenizeSimpleShell(command)
  const negate = tokens[0] === '!'
  if (negate) tokens.shift()
  if (tokens[0] === 'git' && tokens[1] === 'grep') tokens.shift()
  const program = tokens.shift()
  const claim = item.text
    .split(/—\s*check:/i)[0]
    .replace(/`[^`]*`/g, '')
    .replace(new RegExp(CITATION_PATTERN, 'g'), '')
  const numbers = claim.match(/\b\d+\b/g) || []
  let claimed = Number(numbers[0])
  let budget
  let measured
  if (program === 'wc') {
    const mode = tokens.shift()
    if (tokens[0] === '<') tokens.shift()
    if (negate || !['-c', '-l'].includes(mode) || tokens.length !== 1) return pending
    if (numbers.length === 2) {
      const budgets = [
        ...claim.matchAll(
          /\b(?:(\d+)[- ](?:lines?|bytes?)\s+(?:budget|cap|limit)|(?:budget|cap|limit)\s+of\s+(\d+))\b/gi,
        ),
      ]
      if (budgets.length !== 1) return pending
      budget = Number(budgets[0][1] ?? budgets[0][2])
      claimed = Number(claim.replace(budgets[0][0], '').match(/\b\d+\b/)[0])
    } else if (numbers.length !== 1) return pending
    const read = resolveCitationCoordinate(root, tokens[0])
    if (!read.ok) return { kind: 'refuted', command, reason: read.code }
    measured =
      mode === '-c' ? readFileSync(read.path).length : (read.body.match(/\n/g) || []).length
  } else if (program === 'grep' || program === 'rg') {
    // Only flags whose semantics are implemented below are accepted. Unknown options stay manual.
    let count = false,
      word = false,
      needle = null
    const paths = []
    let options = true
    for (const token of tokens) {
      if (options && token === '--') {
        options = false
        continue
      }
      if (options && token.startsWith('-')) {
        if (FIXED_SEARCH_FLAGS.has(token)) continue
        if (!/^-[FncwqhrR]+$/.test(token)) return pending
        count ||= token.includes('c')
        word ||= token.includes('w')
      } else if (needle === null) needle = token
      else paths.push(token)
    }
    if (!needle || fixedStringNeedle(command) !== needle || tokens.includes('<')) return pending
    if (count && (paths.length !== 1 || numbers.length !== 1 || negate)) return pending
    let files = paths.length ? paths : tracked(root)
    if (!files) return pending
    const expanded = []
    for (const file of files) {
      const read = resolveCitationCoordinate(root, file)
      if (read.ok) {
        expanded.push(file)
        continue
      }
      if (!read.path) return pending
      let directory = false
      try {
        directory = statSync(read.path).isDirectory()
      } catch {}
      if (
        !directory ||
        (program === 'grep' && !tokens.some((token) => /^-[A-Za-z]*[rR]/.test(token)))
      )
        return pending
      const all = tracked(root)
      if (!all) return pending
      const prefix = resolve(root, file) + '/'
      expanded.push(...all.filter((path) => resolve(root, path).startsWith(prefix)))
    }
    files = expanded
    let hits = 0
    for (const file of files) {
      const read = resolveCitationCoordinate(root, file)
      if (!read.ok) return pending
      const lines = read.body.split('\n')
      if (lines.at(-1) === '') lines.pop()
      hits += word
        ? locations(lines.join('\n'), file, [needle]).length
        : lines.filter((line) => line.includes(needle)).length
    }
    if (!count)
      return {
        kind: (negate ? hits === 0 : hits > 0) ? 'confirmed' : 'refuted',
        command,
        measured: hits,
      }
    measured = hits
  } else return pending
  return {
    kind: measured === claimed ? 'confirmed' : 'count-drift',
    command,
    claimed,
    measured,
    ...(budget === undefined ? {} : { budget, headroom: budget - measured }),
  }
}

export function classifyPathSpan(span) {
  if (/^[a-z][a-z\d+.-]*:\/\//i.test(span)) return { kind: 'url' }
  if (span.startsWith('~/')) return { kind: 'outside-repo', reason: 'home-relative' }
  if (/^\$(?:[a-z_][\w]*|\{[a-z_][\w]*\})\//i.test(span))
    return { kind: 'outside-repo', reason: 'variable' }
  if (span.startsWith('/')) return { kind: 'outside-repo', reason: 'absolute' }
  if (/[*?\[\]{}]/.test(span)) return { kind: 'pattern' }
  return { kind: 'repo-path' }
}

function normalizePathSpan(span) {
  return span.replace(/^(?:--[\w-]+|[\w.-]+)=/, '')
}

function fileSpans(text) {
  return [...text.matchAll(/`+([^`\n]+)`+/g)]
    .map((match) => ({
      file: normalizePathSpan(match[1]),
      index: match.index,
      length: match[0].length,
    }))
    .filter(({ file }) => /\.[\w-]+$/.test(file) && !/\s/.test(file))
}

function pathSpans(text) {
  return fileSpans(text).filter(({ file }) => /\//.test(file))
}

function identifierSpans(text) {
  const out = []
  for (const match of text.matchAll(/`+([^`\n]+)`+/g)) {
    const span = match[1].trim()
    if (IDENTIFIER_SPAN_RE.test(span)) out.push(span)
  }
  return out
}

const PLANNED_BEFORE_RE =
  /\b(?:new(?: file| module| test)?|creates?|adds?)(?:\*{1,2}|_{1,2})?:?(?:\*{1,2}|_{1,2})?\s*(?:\*{1,2}|_{1,2})?$/i
const PLANNED_AFTER_RE =
  /^(?:\*{1,2}|_{1,2})?\s*(?:\(\s*(?:new\b|(?:created?|added)\s*[,)])|:\s*(?:a\s+)?new\b|[—-]\s*new\b)/i
const EXPLICIT_NEW_BEFORE_RE =
  /\bnew(?: file| module| test)?(?:\*{1,2}|_{1,2})?:?(?:\*{1,2}|_{1,2})?\s*(?:\*{1,2}|_{1,2})?$/i
const EXPLICIT_NEW_AFTER_RE = /^(?:\*{1,2}|_{1,2})?\s*\(\s*new(?:\s+(?:file|module|test))?\s*[,)]/i
const ATX_HEADING_RE = /^ {0,3}(#{1,6})[ \t]+(.*?)[ \t#]*$/
const ILLUSTRATIVE_HEADING_RE =
  /^(?:examples?(?:[\s-]+usage)?|usage[\s-]+examples?|test[\s-]+scenarios?|(?:test[\s-]+)?fixtures?):?$/i
const ILLUSTRATIVE_PROSE_RE =
  /(?:\be\.g\.(?!\w)|\b(?:for\s+(?:example|instance)|such\s+as|placeholders?|hypothetical(?:ly)?|illustrative|does\s+not\s+exist|doesn['’]t\s+exist|no\s+longer\s+exists?|never\s+existed|is\s+(?:absent|gone)|was\s+(?:removed|deleted))\b)/i

function stripInlineCode(text) {
  return text.replace(/`+[^`\n]+`+/g, ' ')
}

function isIllustrativeBlock(text, heading) {
  return (
    ILLUSTRATIVE_HEADING_RE.test(heading.trim()) ||
    ILLUSTRATIVE_PROSE_RE.test(stripInlineCode(text))
  )
}

function addPlannedPath(paths, file, plannedBy) {
  if (classifyPathSpan(file).kind !== 'repo-path') return
  const normalized = file.replace(/^\.\//, '')
  if (!normalized || normalized.includes('..')) return
  if (plannedBy === 'marker' || !paths.has(normalized)) paths.set(normalized, plannedBy)
}

function plannedPaths(config, blocks, planText, description) {
  const paths = new Map()
  for (const { text } of blocks)
    for (const { file, index, length } of pathSpans(text)) {
      const before = text.slice(0, index)
      const after = text.slice(index + length)
      if (PLANNED_BEFORE_RE.test(before) || PLANNED_AFTER_RE.test(after)) {
        addPlannedPath(paths, file, 'marker')
      }
    }
  for (const source of [planText, description]) {
    if (typeof source !== 'string' || source.length === 0) continue
    const section = keyChangesSection(config, source)
    if (!section) continue
    for (const { line } of scanFences(section).lines) {
      for (const { file } of pathSpans(line)) addPlannedPath(paths, file, 'key-changes')
    }
  }
  return paths
}

function matchPlanned(planned, file) {
  const normalized = file.replace(/^\.\//, '')
  if (!normalized || normalized.includes('..') || normalized.startsWith('/')) return null
  const exact = planned.get(normalized)
  if (exact) return exact
  const suffix = '/' + normalized
  let matchedBy = null
  for (const [plannedPath, plannedBy] of planned) {
    if (!plannedPath.endsWith(suffix)) continue
    if (plannedBy === 'marker') return 'marker'
    matchedBy = plannedBy
  }
  return matchedBy
}

function explicitNewPaths(blocks) {
  const paths = new Map()
  for (const { text, inPremise } of blocks) {
    for (const { file, index, length } of fileSpans(text)) {
      if (classifyPathSpan(file).kind !== 'repo-path') continue
      if (
        !EXPLICIT_NEW_BEFORE_RE.test(text.slice(0, index)) &&
        !EXPLICIT_NEW_AFTER_RE.test(text.slice(index + length))
      )
        continue
      const normalized = file.replace(/^\.\//, '')
      if (!normalized || normalized.includes('..')) continue
      const prev = paths.get(normalized)
      if (prev) prev.inPremise ||= inPremise
      else paths.set(normalized, { rawFile: file, text, inPremise })
    }
  }
  return paths
}

function plannedConflicts(explicitNew, reader, reportedExists) {
  const out = []
  for (const [normalized, { rawFile: file, text, inPremise }] of explicitNew) {
    if (!reportedExists.has(normalized) && reader.existsInTree(normalized) === true)
      out.push({ source: 'path', text, inPremise, file, kind: 'planned-exists' })
    const slash = normalized.lastIndexOf('/')
    const dir = slash === -1 ? '' : normalized.slice(0, slash + 1)
    const digitsMatch = LEADING_DIGITS_SEP_RE.exec(normalized.slice(dir.length))
    if (!digitsMatch) continue
    const files = reader.trackedFiles()
    if (!files) continue
    const digits = digitsMatch[1]
    const collisions = files
      .filter((c) => {
        if (c === normalized) return false
        const inDir = dir
          ? c.startsWith(dir) && !c.slice(dir.length).includes('/')
          : !c.includes('/')
        const candDigits = inDir ? LEADING_DIGITS_BOUNDARY_RE.exec(c.slice(dir.length)) : null
        return Boolean(candDigits && candDigits[1] === digits)
      })
      .sort()
    if (collisions.length > 0)
      out.push({ source: 'path', text, inPremise, file, kind: 'planned-collision', collisions })
  }
  return out
}

function historyItems(items, reader, since, explicitNew) {
  if (!since) return []
  const cited = new Map()
  for (const item of items) {
    const isPath =
      item.source === 'path' &&
      (item.kind === 'present' || item.kind === 'absent' || item.kind === 'planned')
    if ((!isPath && item.source !== 'citation') || item.reason === 'escapes-root') continue
    const raw = item.resolvedAs ?? item.file
    if (classifyPathSpan(raw).kind !== 'repo-path') continue
    const file = raw.replace(/^\.\//, '')
    if (!file || file.includes('..')) continue
    if (item.source === 'path' && item.kind === 'planned' && explicitNew?.has(file)) continue
    cited.set(file, Boolean(cited.get(file) || item.inPremise))
  }
  const out = []
  for (const [file, inPremise] of cited) {
    const logged = reader.logPathSince(reader.baseRef, since, file)
    if (!logged.ok) {
      out.push({
        source: 'history',
        file,
        inPremise,
        kind: 'history-unknown',
        reason: logged.error,
      })
      break
    }
    if (logged.commits.length === 0) continue
    const exists = reader.existsAtRef(reader.baseRef, file)
    const more = logged.commits.length - MAX_HITS
    out.push({
      source: 'history',
      file,
      inPremise,
      kind: exists ? 'touched-since-plan' : 'deleted-since-plan',
      commits: logged.commits.slice(0, MAX_HITS),
      ...(more > 0 ? { more } : {}),
    })
  }
  return out
}

function symbolItems(parsed, blocks, reader, since) {
  const out = []
  const seen = new Set()
  for (const item of parsed.premises) {
    if (/^!(?:\s|$)/.test((item.check || '').trim())) continue
    const claim = (item.claim ?? item.text).split(/—\s*check:/i)[0]
    if (ABSENCE_CLAIM_RE.test(stripInlineCode(claim))) continue
    for (const symbol of identifierSpans(claim)) {
      const key = `${symbol}\0`
      if (seen.has(key)) continue
      seen.add(key)
      if (reader.grepSymbol(symbol) === 'missing')
        out.push({
          source: 'symbol',
          text: item.text,
          inPremise: true,
          symbol,
          kind: 'symbol-missing',
        })
    }
  }
  if (!since) return out
  const planCommit = reader.revListBefore(reader.baseRef, since)
  if (!planCommit || planCommit === reader.revParse(reader.baseRef)) return out
  const baseFiles = reader.trackedFilesAt(reader.baseRef)
  if (!baseFiles) return out
  const baseFileSet = new Set(baseFiles)
  for (const block of blocks) {
    if (block.inPremise) continue
    const files = new Set([...block.citedFiles].filter((file) => baseFileSet.has(file)))
    for (const { file } of fileSpans(block.text)) {
      if (classifyPathSpan(file).kind !== 'repo-path') continue
      const normalized = file.replace(/^\.\//, '')
      if (baseFileSet.has(normalized)) files.add(normalized)
    }
    if (files.size === 0) continue
    for (const file of files) {
      for (const symbol of identifierSpans(block.text)) {
        const key = `${symbol}\0${file}`
        if (seen.has(key)) continue
        seen.add(key)
        if (
          reader.grepFileAtRef(reader.baseRef, file, symbol) === 'missing' &&
          reader.grepFileAtRef(planCommit, file, symbol) === 'found'
        )
          out.push({
            source: 'symbol',
            text: block.text,
            file,
            inPremise: false,
            symbol,
            kind: 'symbol-missing',
          })
      }
    }
  }
  return out
}

function checkTargetRepo(config, description, root, readOrigin) {
  if (typeof description !== 'string' || description.length === 0) return null
  const declaration = parseTargetRepoDeclaration(config, description)
  if (!declaration.declared) return null
  if ('error' in declaration) {
    return { verdict: 'unknown', reason: declaration.error, root, checked: 0, items: [] }
  }
  const rootRepo = normalizeRepositoryIdentity(readOrigin(root))
  if (!rootRepo) {
    return {
      verdict: 'unknown',
      reason: 'origin-unreadable',
      targetRepo: declaration.repo,
      root,
      checked: 0,
      items: [],
    }
  }
  if (rootRepo !== declaration.repo) {
    return {
      verdict: 'unknown',
      reason: 'target-repo-mismatch',
      targetRepo: declaration.repo,
      rootRepo,
      root,
      checked: 0,
      items: [],
    }
  }
  return null
}

export function recheckPlan(
  config,
  planText,
  { root = process.cwd(), description, readOrigin = readOriginIdentity, since, base } = {},
) {
  root = resolve(root)
  if (typeof planText !== 'string' || !repoRootIsReadable(root))
    return { verdict: 'unknown', root, checked: 0, items: [] }
  const parsedSince = parseSinceDate(since)
  if (!parsedSince.ok)
    return { verdict: 'unknown', error: parsedSince.error, root, checked: 0, items: [] }
  const parsedBase = validateBaseRef(base)
  if (!parsedBase.ok)
    return { verdict: 'unknown', error: parsedBase.error, root, checked: 0, items: [] }
  const targetRefusal = checkTargetRepo(config, description, root, readOrigin)
  if (targetRefusal) return targetRefusal
  const reader = createTreeReader(root, parsedBase.value)
  const parsed = parsePlanCheckItems(config, planText)
  const items = []
  const premiseTexts = parsed.premises.map((item) => item.text)
  // Join continuation lines into their list item so anchors can accompany multiline citations.
  let currentHeading = ''
  const blocks = []
  for (const { line } of scanFences(parsed.text).lines) {
    const headingMatch = ATX_HEADING_RE.exec(line)
    if (headingMatch) {
      currentHeading = headingMatch[2]
      blocks.push({ text: line, heading: currentHeading, isHeading: true })
    } else if (/^\s+\S/.test(line) && blocks.length && !blocks[blocks.length - 1].isHeading) {
      blocks[blocks.length - 1].text += '\n' + line
    } else {
      blocks.push({ text: line, heading: currentHeading, isHeading: false })
    }
  }
  for (const entry of blocks) {
    entry.inPremise = premiseTexts.some(
      (p) =>
        entry.text.includes(p) ||
        (p.includes(entry.text.replace(/^\s*-\s*\[[ xX]\]\s*/, '')) && entry.text.trim() !== ''),
    )
    entry.citedFiles = new Set()
  }
  const planned = plannedPaths(config, blocks, parsed.text, description)
  const explicitNew = explicitNewPaths(blocks)
  const reportedPlannedExists = new Set()
  let trackedFiles
  const getTracked = () => {
    if (trackedFiles === undefined) trackedFiles = tracked(root)
    return trackedFiles
  }
  const planPaths = collectPlanPaths(root, blocks)
  const resolveShorthand = createShorthandResolver(root, planPaths, getTracked)
  for (const entry of blocks) {
    const { text, heading, inPremise } = entry
    const block = text.replace(/\n\s*/g, ' ')
    const illustrative = isIllustrativeBlock(text, heading)
    for (const { file, line, anchors } of citationAnchors(block)) {
      const checkedCitation = citation(root, file, line, anchors, resolveShorthand)
      const citedPath = (checkedCitation.resolvedAs ?? file).replace(/^\.\//, '')
      if (citedPath && !citedPath.includes('..')) entry.citedFiles.add(citedPath)
      items.push({
        source: 'citation',
        text,
        inPremise,
        file,
        line,
        anchors,
        ...checkedCitation,
      })
    }
    for (const { file } of pathSpans(text)) {
      const classification = classifyPathSpan(file)
      const item = { source: 'path', text, inPremise, file }
      if (classification.kind !== 'repo-path') {
        if (classification.kind === 'pattern') {
          const supported = !/[\[\]{}]/.test(file)
          const files = supported ? getTracked() : null
          const pattern = globToRegExp(file.replace(/^\.\//, ''))
          items.push({
            ...item,
            ...classification,
            matches: supported
              ? (files?.filter((path) => pattern.test(path)).length ?? null)
              : null,
          })
        } else items.push({ ...item, ...classification })
        continue
      }
      const normalized = file.replace(/^\.\//, '')
      const isExplicitNew = explicitNew.has(normalized)
      if (isExplicitNew) {
        const exists = reader.existsInTree(normalized)
        if (exists === true) {
          reportedPlannedExists.add(normalized)
          items.push({ ...item, kind: 'planned-exists' })
          continue
        }
        if (exists === false) {
          items.push({ ...item, kind: 'planned', plannedBy: 'marker', reason: 'unreadable' })
          continue
        }
      }
      if (reader.hasBase) {
        const directPlanned = planned.get(normalized)
        if (directPlanned && reader.existsInTree(normalized) === false) {
          items.push({ ...item, kind: 'planned', plannedBy: directPlanned, reason: 'unreadable' })
          continue
        }
      }
      const read = resolveCitationCoordinate(root, file)
      if (read.ok) {
        entry.citedFiles.add(normalized)
        items.push({ ...item, kind: 'present' })
        continue
      }
      if (read.code === 'unreadable') {
        const hit = resolveShorthand(file)
        if (hit.kind === 'resolved') {
          const plannedBy = reader.hasBase ? matchPlanned(planned, hit.resolvedAs) : null
          if (plannedBy && reader.existsInTree(hit.resolvedAs) === false) {
            items.push({
              ...item,
              kind: 'planned',
              plannedBy,
              resolvedAs: hit.resolvedAs,
              reason: 'unreadable',
            })
            continue
          }
          const target = resolveCitationCoordinate(root, hit.resolvedAs)
          if (target.ok) {
            entry.citedFiles.add(hit.resolvedAs)
            items.push({
              ...item,
              kind: 'present',
              resolvedAs: hit.resolvedAs,
              resolution: hit.resolution,
            })
            continue
          }
        } else if (hit.kind === 'ambiguous') {
          items.push({ ...item, kind: 'ambiguous', candidates: hit.candidates })
          continue
        }
      }
      const plannedBy = read.code === 'unreadable' ? matchPlanned(planned, file) : null
      if (plannedBy) {
        items.push({ ...item, kind: 'planned', plannedBy, reason: read.code })
        continue
      }
      if (read.code === 'unreadable' && illustrative) {
        items.push({ ...item, kind: 'illustrative', reason: read.code })
        continue
      }
      items.push({ ...item, kind: 'absent', reason: read.code })
    }
  }
  items.push(...plannedConflicts(explicitNew, reader, reportedPlannedExists))
  for (const item of parsed.premises)
    items.push({ source: 'premise', text: item.text, inPremise: true, ...premise(root, item) })
  if (parsed.unparsedPremiseSections > 0) {
    items.push({
      source: 'premise',
      inPremise: true,
      kind: 'premises-unparsed',
      sections: parsed.unparsedPremiseSections,
    })
  }
  items.push(...historyItems(items, reader, parsedSince.value, explicitNew))
  items.push(...symbolItems(parsed, blocks, reader, parsedSince.value))
  const stale = items.some((item) => item.inPremise && STALE_PREMISE_KINDS.has(item.kind))
  // An absent path is a missing existing prerequisite; outside a premise it needs a new location.
  const drift = items.some(
    (item) => DRIFT_KINDS.has(item.kind) || (item.kind === 'absent' && !item.inPremise),
  )
  return {
    verdict: stale ? 'stale' : drift ? 'drifted' : 'current',
    root,
    checked: items.length,
    items,
  }
}

function readIssueDescription(filePath) {
  const issue = JSON.parse(readFileSync(filePath, 'utf8'))
  if (!issue || typeof issue !== 'object' || Array.isArray(issue))
    throw new Error('Expected issue JSON object')
  if (issue.description === undefined || issue.description === null) return undefined
  if (typeof issue.description !== 'string')
    throw new Error('Expected issue description to be a string')
  return issue.description
}

export function main(args = process.argv.slice(2)) {
  let result
  try {
    const { values, positionals } = parseArgs({
      args,
      strict: true,
      allowPositionals: true,
      options: {
        root: { type: 'string' },
        'issue-json': { type: 'string' },
        base: { type: 'string' },
        since: { type: 'string' },
        help: { type: 'boolean' },
      },
    })
    if (values.help) {
      process.stdout.write(
        'Usage: plan-recheck.mjs <plan> [--root <dir>] [--issue-json <file>] [--base <ref>] [--since <iso>]\n',
      )
      return 0
    }
    if (positionals.length !== 1) throw new Error('Expected one plan path')
    const description =
      values['issue-json'] !== undefined ? readIssueDescription(values['issue-json']) : undefined
    result = recheckPlan(loadSkillConfig(), readFileSync(positionals[0], 'utf8'), {
      root: values.root,
      description,
      base: values.base,
      since: values.since,
    })
  } catch (error) {
    result = { verdict: 'unknown', checked: 0, items: [], error: error.message }
  }
  process.stdout.write(JSON.stringify(result, null, 2) + '\n')
  return result.verdict === 'unknown' ? 2 : result.verdict === 'current' ? 0 : 1
}
if (isMainModule(import.meta.url)) process.exitCode = main()
