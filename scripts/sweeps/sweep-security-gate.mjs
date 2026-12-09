// scripts/sweeps/sweep-security-gate.mjs
// Pure-core decision logic for the bs-sweep-dependabot skill. NO side effects,
// NO imports beyond node builtins — the cron worktree is dependency-free.

const SEVERITY_WEIGHT = { critical: 400, high: 300, medium: 200, low: 100 }

export function scoreAlert(alert) {
  const sev = alert?.security_advisory?.severity ?? 'low'
  const scopeBonus = alert?.dependency?.scope === 'runtime' ? 10 : 0
  return (SEVERITY_WEIGHT[sev] ?? 0) + scopeBonus
}

export function parseSemverMajor(version) {
  const m = String(version ?? '').match(/(\d+)/)
  return m ? Number(m[1]) : 0
}

// Upper bound of a vulnerable_version_range like ">= 0.16.0, < 2.0.10".
function upperBoundMajor(range) {
  const m = String(range ?? '').match(/<\s*=?\s*([0-9][^\s,]*)/)
  return m ? parseSemverMajor(m[1]) : null
}

export function isMajorBump(vulnerableRange, fixedVersion) {
  const fixedMajor = parseSemverMajor(fixedVersion)
  const upper = upperBoundMajor(vulnerableRange)
  // No usable upper bound → be conservative and treat as major (defer it).
  if (upper === null) return true
  return fixedMajor > upper
}

// append to scripts/sweeps/sweep-security-gate.mjs
const ghsaOf = (a) => a?.security_advisory?.ghsa_id ?? ''
const pkgOf = (a) => a?.dependency?.package?.name ?? ''
const groupKey = (a) => `${a?.dependency?.package?.ecosystem} ${a?.dependency?.manifest_path}`
const fixedOf = (a) => a?.security_vulnerability?.first_patched_version?.identifier ?? null
const rangeOf = (a) => a?.security_vulnerability?.vulnerable_version_range ?? ''

export function dedupeAgainstPRs(alerts, openPRs = []) {
  const sentinels = new Set()
  const depBranchText = []
  for (const pr of openPRs) {
    // Wire format: PRs opened under the skill's former name carry this marker, so it keeps that name.
    for (const m of String(pr.body ?? '').matchAll(/bs-sweep-security:ghsa:([A-Za-z0-9-]+)/g)) {
      sentinels.add(m[1])
    }
    if (String(pr.headRefName ?? '').startsWith('dependabot/')) depBranchText.push(pr.headRefName)
  }
  return alerts.filter((a) => {
    if (sentinels.has(ghsaOf(a))) return false
    const pkg = pkgOf(a)
    if (pkg && depBranchText.some((b) => b.includes(pkg))) return false
    return true
  })
}

export function selectBatch(alerts, openPRs = [], opts = {}) {
  const maxBatch = opts.maxBatch ?? 10
  const fresh = dedupeAgainstPRs(alerts, openPRs)

  // Group by (ecosystem, manifest).
  const groups = new Map()
  for (const a of fresh) {
    const k = groupKey(a)
    if (!groups.has(k)) groups.set(k, [])
    groups.get(k).push(a)
  }
  if (groups.size === 0)
    return { manifest: null, ecosystem: null, batch: [], deferred: [], dropped: [] }

  // Rank groups: total score desc, count desc, manifest path asc.
  const ranked = [...groups.entries()]
    .map(([k, list]) => ({ k, list, score: list.reduce((s, a) => s + scoreAlert(a), 0) }))
    .sort(
      (x, y) =>
        y.score - x.score ||
        y.list.length - x.list.length ||
        (x.list[0].dependency.manifest_path < y.list[0].dependency.manifest_path ? -1 : 1),
    )

  const chosen = ranked[0].list
  const ecosystem = chosen[0].dependency.package.ecosystem
  const manifest = chosen[0].dependency.manifest_path

  const dropped = []
  const deferred = []
  const fixable = []
  for (const a of chosen) {
    const fixed = fixedOf(a)
    if (!fixed) {
      dropped.push({ number: a.number, ghsa: ghsaOf(a), reason: 'no patched version' })
      continue
    }
    if (isMajorBump(rangeOf(a), fixed)) {
      deferred.push({ number: a.number, ghsa: ghsaOf(a), reason: 'major version bump' })
      continue
    }
    fixable.push(a)
  }
  fixable.sort((x, y) => scoreAlert(y) - scoreAlert(x))
  const batch = fixable.slice(0, maxBatch)
  for (const a of fixable.slice(maxBatch))
    deferred.push({ number: a.number, ghsa: ghsaOf(a), reason: 'over per-run cap' })

  return { manifest, ecosystem, batch, deferred, dropped }
}

// append to scripts/sweeps/sweep-security-gate.mjs
export function classifyOutcome(repairResult, mergeable, reviewDecision) {
  if (repairResult === 'max-attempts' || repairResult === 'blocked') return 'escalate'
  if (
    repairResult === 'green' &&
    mergeable === 'MERGEABLE' &&
    reviewDecision !== 'CHANGES_REQUESTED'
  )
    return 'green'
  return 'retry'
}

// Wire format: sticky state on PRs opened under the skill's former name, so it keeps that name.
const STATE_SENTINEL = '<!-- bs-sweep-security:state -->'

export function parseState(body = '') {
  const text = String(body ?? '')
  const num = (re) => {
    const m = text.match(re)
    return m ? m[1] : null
  }
  return {
    attempts: Number(num(/attempts:\s*(\d+)/) ?? 0),
    lastSha: num(/lastSha:\s*([0-9a-fA-F]+)/) ?? '',
    lastOutcome: num(/lastOutcome:\s*(\w[\w-]*)/) ?? '',
  }
}

export function renderState({ attempts, lastSha, lastOutcome, batchGhsas = [], updatedAt }) {
  // Same wire-format marker dedupeAgainstPRs reads back; it keeps the former name too.
  const ghsaLines = batchGhsas.map((g) => `<!-- bs-sweep-security:ghsa:${g} -->`).join('\n')
  return [
    STATE_SENTINEL,
    '🔒 **bs-sweep-dependabot** automated security fix PR.',
    '',
    '```',
    `attempts: ${Number(attempts)}`,
    `lastSha: ${lastSha}`,
    `lastOutcome: ${lastOutcome}`,
    `updatedAt: ${updatedAt}`,
    '```',
    ghsaLines,
  ].join('\n')
}

// append to scripts/sweeps/sweep-security-gate.mjs
// Cross-run attempt cap for the write path: decide whether to keep watching a
// poison-pill PR or escalate to a human. Pure — no I/O. `escalate` only when the
// attempt budget is spent AND the head has not advanced since the last run; a fresh
// head resets the counter (the prior failures no longer apply to new work).
export function decideAction({ state, currentSha, maxAttempts = 3 }) {
  const st = state ?? { attempts: 0, lastSha: '', lastOutcome: '' }
  if (st.lastSha && st.lastSha !== currentSha) {
    return { action: 'watch', priorAttempts: 0, reset: true }
  }
  if (st.lastSha === currentSha && st.attempts >= maxAttempts) {
    return { action: 'escalate', priorAttempts: st.attempts, reset: false }
  }
  return { action: 'watch', priorAttempts: st.attempts ?? 0, reset: false }
}

// pnpm 11 reads overrides only from pnpm-workspace.yaml (package.json's "pnpm"
// field is ignored). Update or insert an override entry in-place without
// disturbing comments or neighbouring keys.
const CONTROL_CHARS = /[\x00-\x1f\x7f]/

function yamlSingleQuote(value) {
  return `'${String(value).replaceAll("'", "''")}'`
}

function parseYamlScalarValue(raw) {
  const rest = raw.trim()
  if (!rest || rest.startsWith('#')) return null
  let m = /^'((?:[^']|'')*)'(?:[ \t]*(?:#.*)?)?$/.exec(rest)
  if (m) return m[1].replaceAll("''", "'")
  m = /^"((?:[^"\\]|\\.)*)"(?:[ \t]*(?:#.*)?)?$/.exec(rest)
  if (m) {
    try {
      return JSON.parse(`"${m[1]}"`)
    } catch {
      return null
    }
  }
  const withoutComment = rest.replace(/[ \t]+#.*$/, '').trim()
  return withoutComment || null
}

function parseWorkspaceMappingEntry(line) {
  const trimmed = line.trim()
  if (!trimmed || trimmed.startsWith('#')) return null
  let m = /^([ \t]+)'((?:[^']|'')*)'[ \t]*:(?:[ \t]+(.*)|[ \t]*)$/.exec(line)
  if (m) {
    return {
      indent: m[1],
      key: m[2].replaceAll("''", "'"),
      value: parseYamlScalarValue(m[3] ?? ''),
    }
  }
  m = /^([ \t]+)"((?:[^"\\]|\\.)*)"[ \t]*:(?:[ \t]+(.*)|[ \t]*)$/.exec(line)
  if (m) {
    try {
      return {
        indent: m[1],
        key: JSON.parse(`"${m[2]}"`),
        value: parseYamlScalarValue(m[3] ?? ''),
      }
    } catch {
      return null
    }
  }
  m = /^([ \t]+)([^#\s'":][^:#]*?)[ \t]*:(?:[ \t]+(.*)|[ \t]*)$/.exec(line)
  if (m) {
    return { indent: m[1], key: m[2].trim(), value: parseYamlScalarValue(m[3] ?? '') }
  }
  return null
}

function parseOverrideVersion(raw) {
  if (typeof raw !== 'string') return null
  const m =
    /^(?:>=|>|\^|~|=)?[ \t]*(v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)$/.exec(
      raw.trim(),
    )
  return m ? parseSemver(m[1]) : null
}

export function setWorkspaceOverride(yamlText, pkg, version) {
  if (typeof pkg !== 'string' || !pkg.trim() || CONTROL_CHARS.test(pkg)) {
    throw new Error(`invalid package name for override: ${JSON.stringify(pkg)}`)
  }
  if (typeof version !== 'string' || !version.trim() || CONTROL_CHARS.test(version)) {
    throw new Error(`invalid version for override: ${JSON.stringify(version)}`)
  }
  const text = String(yamlText ?? '')
  const eol = text.includes('\r\n') ? '\r\n' : '\n'
  const lines = text.length === 0 ? [] : text.replace(/\r?\n$/, '').split(/\r?\n/)
  const targetVer = parseOverrideVersion(version)
  // Scope plain package names to the target major (`pkg@^N`) so patching one major
  // never forces other major consumers in a multi-major lockfile onto FIXED.
  const isSelector = pkg.includes('>') || pkg.indexOf('@', 1) !== -1
  const scopedKey = !isSelector && targetVer ? `${pkg}@^${targetVer.major}` : pkg
  const formatEntry = (key) => `${yamlSingleQuote(key)}: ${yamlSingleQuote(version)}`

  const overridesIdx = lines.findIndex((line) => /^overrides[ \t]*:(?:[ \t]*.*)?$/.test(line))
  if (overridesIdx === -1) {
    if (lines.length > 0 && lines[lines.length - 1].trim() !== '') lines.push('')
    lines.push('overrides:', `  ${formatEntry(scopedKey)}`)
    return lines.join(eol) + eol
  }

  const headerRest = lines[overridesIdx]
    .replace(/^overrides[ \t]*:/, '')
    .replace(/[ \t]*#.*$/, '')
    .trim()
  if (headerRest === '{}') {
    lines.splice(overridesIdx, 1, 'overrides:', `  ${formatEntry(scopedKey)}`)
    return lines.join(eol) + eol
  }
  if (headerRest !== '') {
    throw new Error(`unsupported inline overrides value in pnpm-workspace.yaml: ${headerRest}`)
  }

  let indent = null
  let lastEntryIdx = null
  /** @type {{ idx: number, indent: string, key: string, value: string | null } | null} */
  let unscopedMatch = null
  for (let i = overridesIdx + 1; i < lines.length; i += 1) {
    const line = lines[i]
    if (line.trim() !== '' && !/^[ \t]/.test(line) && !line.startsWith('#')) break
    const parsed = parseWorkspaceMappingEntry(line)
    if (!parsed) continue
    indent ??= parsed.indent
    lastEntryIdx = i
    if (parsed.key === scopedKey) {
      if (parsed.value === version) return text
      const existingVer = parseOverrideVersion(parsed.value)
      if (!existingVer || !targetVer) {
        throw new Error(
          `refusing to overwrite uncomparable override for ${scopedKey}: ${JSON.stringify(parsed.value)} with ${JSON.stringify(version)}`,
        )
      }
      if (compareSemver(existingVer, targetVer) >= 0) {
        return text
      }
      lines[i] = `${parsed.indent}${formatEntry(scopedKey)}`
      return lines.join(eol) + eol
    }
    if (scopedKey !== pkg && parsed.key === pkg) {
      unscopedMatch = { idx: i, ...parsed }
    }
  }

  if (unscopedMatch) {
    if (unscopedMatch.value === version) return text
    const existingVer = parseOverrideVersion(unscopedMatch.value)
    if (!existingVer || !targetVer) {
      throw new Error(
        `refusing to overwrite uncomparable override for ${pkg}: ${JSON.stringify(unscopedMatch.value)} with ${JSON.stringify(version)}`,
      )
    }
    if (compareSemver(existingVer, targetVer) >= 0) {
      return text
    }
    if (existingVer.major === targetVer.major) {
      lines[unscopedMatch.idx] = `${unscopedMatch.indent}${formatEntry(pkg)}`
      return lines.join(eol) + eol
    }
    lines.splice(unscopedMatch.idx, 0, `${unscopedMatch.indent}${formatEntry(scopedKey)}`)
    return lines.join(eol) + eol
  }

  lines.splice((lastEntryIdx ?? overridesIdx) + 1, 0, `${indent ?? '  '}${formatEntry(scopedKey)}`)
  return lines.join(eol) + eol
}

function parseSemver(version) {
  const m = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/.exec(
    String(version ?? '').trim(),
  )
  if (!m) return null
  return {
    major: Number(m[1]),
    minor: Number(m[2]),
    patch: Number(m[3]),
    prerelease: m[4] ? m[4].split('.') : null,
  }
}

function compareSemver(a, b) {
  if (a.major !== b.major) return a.major - b.major
  if (a.minor !== b.minor) return a.minor - b.minor
  if (a.patch !== b.patch) return a.patch - b.patch
  if (a.prerelease === null && b.prerelease === null) return 0
  if (a.prerelease === null) return 1
  if (b.prerelease === null) return -1
  const len = Math.max(a.prerelease.length, b.prerelease.length)
  for (let i = 0; i < len; i += 1) {
    const ai = a.prerelease[i]
    const bi = b.prerelease[i]
    if (ai === undefined) return -1
    if (bi === undefined) return 1
    if (ai === bi) continue
    const aNum = /^\d+$/.test(ai)
    const bNum = /^\d+$/.test(bi)
    if (aNum && bNum) return Number(ai) - Number(bi)
    if (aNum !== bNum) return aNum ? -1 : 1
    return ai < bi ? -1 : 1
  }
  return 0
}

export function isLockfilePatched(lockfileText, pkg, fixedVersion) {
  if (!pkg || !fixedVersion) return false
  const lines = String(lockfileText ?? '').split(/\r?\n/)
  const packagesIdx = lines.findIndex((line) => /^packages[ \t]*:[ \t]*$/.test(line))
  if (packagesIdx === -1) return false

  const versions = []
  for (let i = packagesIdx + 1; i < lines.length; i += 1) {
    const line = lines[i]
    if (line.trim() !== '' && !/^[ \t]/.test(line) && !line.startsWith('#')) break
    const m = /^  (?:'((?:[^']|'')+)'|"((?:[^"\\]|\\.)+)"|([^ \t:#][^:#]*)):[ \t]*$/.exec(line)
    if (!m) continue
    const spec =
      m[1] !== undefined
        ? m[1].replaceAll("''", "'")
        : m[2] !== undefined
          ? JSON.parse(`"${m[2]}"`)
          : m[3].trim()
    const at = spec.lastIndexOf('@')
    if (at <= 0) continue
    const name = spec.slice(0, at)
    if (name !== pkg) continue
    const ver = spec.slice(at + 1).split('(')[0]
    if (ver) versions.push(ver)
  }

  if (versions.length === 0) return false
  const fixed = parseSemver(fixedVersion)
  if (!fixed) return versions.includes(fixedVersion)
  const parsed = versions.map(parseSemver).filter((p) => p !== null)
  const sameMajor = parsed.filter((p) => p.major === fixed.major)
  if (sameMajor.length > 0) return sameMajor.every((p) => compareSemver(p, fixed) >= 0)
  return parsed.length === versions.length && parsed.every((p) => p.major > fixed.major)
}

// append to scripts/sweeps/sweep-security-gate.mjs
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'

function parseWorkspacePackages(yamlText) {
  const lines = String(yamlText ?? '').split(/\r?\n/)
  const packagesIdx = lines.findIndex((line) => /^packages[ \t]*:[ \t]*$/.test(line))
  if (packagesIdx === -1) return []
  const dirs = []
  for (let i = packagesIdx + 1; i < lines.length; i += 1) {
    const line = lines[i]
    if (line.trim() !== '' && !/^[ \t]/.test(line) && !line.startsWith('#')) break
    const m = /^[ \t]+-[ \t]+(.+)$/.exec(line)
    if (!m) continue
    let raw = m[1].trim()
    if (raw.startsWith("'")) {
      const end = raw.indexOf("'", 1)
      if (end === -1) continue
      raw = raw.slice(1, end).replaceAll("''", "'")
    } else if (raw.startsWith('"')) {
      const end = raw.indexOf('"', 1)
      if (end === -1) continue
      raw = raw.slice(1, end)
    } else {
      raw = raw.replace(/[ \t]*#.*$/, '').trim()
    }
    if (!raw || raw.startsWith('!') || /[*?[\]]/.test(raw)) continue
    dirs.push(raw)
  }
  return dirs
}

export function listWorkspacePackageJsons(
  manifestDir,
  { readFile = (f) => readFileSync(f, 'utf8'), exists = (f) => existsSync(f) } = {},
) {
  if (typeof manifestDir !== 'string' || !manifestDir.trim()) {
    throw new Error('manifestDir must be a non-empty path')
  }
  const resolvedRoot = path.resolve(manifestDir)
  const results = []
  const seen = new Set()
  const addIfPresent = (relPath, required = false) => {
    const abs = path.resolve(relPath)
    if (seen.has(abs)) return
    if (!required && !exists(abs)) return
    seen.add(abs)
    results.push(relPath.split(path.sep).join('/'))
  }

  addIfPresent(path.join(manifestDir, 'package.json'), true)

  const workspaceYamlPath = path.join(resolvedRoot, 'pnpm-workspace.yaml')
  if (exists(workspaceYamlPath)) {
    for (const member of parseWorkspacePackages(readFile(workspaceYamlPath))) {
      addIfPresent(path.join(manifestDir, member, 'package.json'))
    }
  }
  return results
}

function parseDeclaredRange(raw) {
  if (typeof raw !== 'string') return null
  const trimmed = raw.trim()
  const full = /^(?:\^|~|=)?[ \t]*(v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)$/.exec(
    trimmed,
  )
  if (full) {
    const ver = parseSemver(full[1])
    return ver ? { major: ver.major, minVer: ver } : null
  }
  const partial = /^(?:\^|~|=)?[ \t]*v?(\d+)(?:\.(\d+|x|X|\*)(?:\.(?:x|X|\*))?)?$/.exec(trimmed)
  if (partial) {
    const major = Number(partial[1])
    const minor = partial[2] && /^\d+$/.test(partial[2]) ? Number(partial[2]) : null
    return {
      major,
      minVer: minor !== null ? { major, minor, patch: 0, prerelease: null } : null,
    }
  }
  return null
}

/**
 * @param {string} manifestDir
 * @param {string} pkg
 * @param {{ fixedVersion?: string, readFile?: (f: string) => string, exists?: (f: string) => boolean }} [opts]
 */
export function isDirectDependency(
  manifestDir,
  pkg,
  { fixedVersion, readFile = (f) => readFileSync(f, 'utf8'), exists = (f) => existsSync(f) } = {},
) {
  if (!pkg) return false
  const fixed = fixedVersion !== undefined ? parseSemver(fixedVersion) : null
  if (fixedVersion !== undefined && !fixed) return false
  const pkgJsonPaths = listWorkspacePackageJsons(manifestDir, { readFile, exists })
  let found = false
  for (const relPath of pkgJsonPaths) {
    const parsed = JSON.parse(readFile(path.resolve(relPath)))
    for (const section of [
      parsed.dependencies,
      parsed.devDependencies,
      parsed.optionalDependencies,
    ]) {
      if (!section || !Object.hasOwn(section, pkg)) continue
      found = true
      if (fixed) {
        const declared = parseDeclaredRange(section[pkg])
        if (!declared || declared.major !== fixed.major) return false
        if (declared.minVer && compareSemver(fixed, declared.minVer) < 0) return false
      }
    }
  }
  return found
}

/**
 * @param {string} lockfileText
 * @param {string} manifestDir
 * @param {string} pkg
 * @param {string} fixedVersion
 * @param {{ readFile?: (f: string) => string, exists?: (f: string) => boolean }} [opts]
 * @returns {'skip' | 'direct' | 'override'}
 */
export function decideBumpAction(
  lockfileText,
  manifestDir,
  pkg,
  fixedVersion,
  { readFile = (f) => readFileSync(f, 'utf8'), exists = (f) => existsSync(f) } = {},
) {
  if (isLockfilePatched(lockfileText, pkg, fixedVersion)) return 'skip'
  if (isDirectDependency(manifestDir, pkg, { fixedVersion, readFile, exists })) return 'direct'
  return 'override'
}

export function runCli(
  argv,
  {
    readFile = (f) => readFileSync(f, 'utf8'),
    writeFile = (f, content) => writeFileSync(f, content, 'utf8'),
    exists = (f) => existsSync(f),
  } = {},
) {
  const [cmd, ...rest] = argv
  const json = (f) => JSON.parse(readFile(f))
  switch (cmd) {
    case 'score':
      return JSON.stringify(json(rest[0]).map((a) => ({ number: a.number, score: scoreAlert(a) })))
    case 'select-batch':
      return JSON.stringify(
        selectBatch(json(rest[0]), json(rest[1]), { maxBatch: rest[2] ? Number(rest[2]) : 10 }),
      )
    case 'dedupe':
      return JSON.stringify(dedupeAgainstPRs(json(rest[0]), json(rest[1])).map((a) => a.number))
    case 'classify':
      return JSON.stringify(classifyOutcome(rest[0], rest[1], rest[2] === 'null' ? null : rest[2]))
    case 'render-state':
      return renderState(JSON.parse(rest[0]))
    case 'parse-state':
      return JSON.stringify(parseState(readFile(rest[0])))
    case 'decide-action':
      return JSON.stringify(
        decideAction({
          state: parseState(readFile(rest[0])),
          currentSha: rest[1],
          maxAttempts: rest[2] ? Number(rest[2]) : 3,
        }),
      )
    case 'set-override': {
      const updated = setWorkspaceOverride(readFile(rest[0]), rest[1], rest[2])
      writeFile(rest[0], updated)
      return 'ok'
    }
    case 'lockfile-patched':
      return String(isLockfilePatched(readFile(rest[0]), rest[1], rest[2]))
    case 'is-direct':
      return isDirectDependency(rest[0], rest[1], {
        fixedVersion: rest[2],
        readFile,
        exists,
      })
        ? '1'
        : '0'
    case 'bump-action':
      return decideBumpAction(readFile(rest[0]), rest[1], rest[2], rest[3], { readFile, exists })
    case 'workspace-package-jsons':
      return listWorkspacePackageJsons(rest[0], { readFile, exists }).join('\n')
    default:
      throw new Error(`unknown subcommand: ${cmd}`)
  }
}

import { isMainModule } from '../../skills-toolbox/main-module.mjs'

if (isMainModule(import.meta.url)) {
  try {
    process.stdout.write(runCli(process.argv.slice(2)))
    process.stdout.write('\n')
  } catch (err) {
    process.stderr.write(`sweep-security-gate: ${err.message}\n`)
    process.exit(1)
  }
}
