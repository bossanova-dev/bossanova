// scripts/skills/vendor-toolbox.mjs — copy the canonical skills-toolbox/ helpers into
// each consuming skill's toolbox/ subdir, or verify no drift (--check).
// Mirrors the sync-codex-skills drift-gate idiom. Node builtins only.
import {
  existsSync,
  mkdirSync,
  readFileSync,
  statSync,
  writeFileSync,
  chmodSync,
  readdirSync,
  rmSync,
} from 'node:fs'
import { join, dirname, relative } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { parseArgs } from 'node:util'
import { withSkillSourceRewriteLock } from './skill-source-rewrite-lock.mjs'

export { withSkillSourceRewriteLock } from './skill-source-rewrite-lock.mjs'

// Each skill declares file or trailing-slash directory roots (including shell/dynamic loads).
// Relative ESM dependencies are discovered by expandImportClosure before copying.
export const VENDOR_MAP = {
  'boss-retro': [
    'skill-pin.mjs',
    'verify/verify-escapes-trace.mjs',
    // runDescribers runs here too, so describers need the kit (see boss-verify).
    'verify/describer-kit.mjs',
    'verify/verify-ci-media.mjs',
    'verify/verify-area-caps-sync.mjs',
    'boss-binary.mjs',
    'bs-dispatch-await.mjs',
    'bs-run-sentinel.mjs',
    'cron-gates/boss-retro.mjs',
    'retro/guidance-audit.mjs',
    'retro/retro-escape-config-pr.mjs',
    'plan-attachment.mjs',
    'retro/retro-classes.mjs',
    'retro/retro-notes.mjs',
    'retro/retro-outcomes-report.mjs',
    'retro/retro-run.mjs',
    'retro/retro-signals.mjs',
    'retro/retro-write.mjs',
    'skill-extensions.mjs',
    'tracker/cli.mjs',
    'tracker/linear-operations.mjs',
  ],
  'boss-release': [
    'skill-pin.mjs',
    'cron-gates/boss-release.mjs',
    'release/release-gate.mjs',
    'skill-extensions.mjs',
    'stage-chain.mjs',
  ],
  'boss-review': [
    'skill-pin.mjs',
    'skill-models.mjs',
    'review/dispatch-waves.mjs',
    'verification-receipt.mjs',
    'build/acceptance-retry.mjs',
    'review/antigravity-review.mjs',
    'review/claude-review.mjs',
    'review/codex-review.mjs',
    'review/second-model.mjs',
    'review/second-model-health.mjs',
    'review-verdict.mjs',
    'skill-config.mjs',
  ],
  'boss-build': [
    'verify/verify-ci-media.mjs',
    'skill-pin.mjs',
    'skill-models.mjs',
    'verification-receipt.mjs',
    'issue-lease.mjs',
    'ci/ci-request.mjs',
    'build/blocker-verdict.mjs',
    'build/base-branch.mjs',
    'build/acceptance-retry.mjs',
    'build/no-change-disposition.mjs',
    'base-drift.mjs',
    'boss-binary.mjs',
    'bossd-present.mjs',
    'bs-record-notes.mjs',
    'callback/adapter.mjs',
    'callback/boss.mjs',
    'callback/ci-watch.mjs',
    'ci-wait.mjs',
    'commit-status.mjs',
    // finalize's tag injector loads this helper by path.
    'commit-work-predicate.mjs',
    'build/completion-gate.mjs',
    // runDescribers runs here too, so describers need the kit (see boss-verify).
    'verify/describer-kit.mjs',
    'cron-gates/boss-build.mjs',
    'finalize/cli.mjs',
    'finalize/push-branch.mjs',
    'finalize/route-contract.mjs',
    'build/followup-route.mjs',
    'build/implementer-ladder.mjs',
    'linear-deps-lib.mjs',
    'linear-gate-lib.mjs',
    'build/named-admission.mjs',
    'build/open-pr-overlap.mjs',
    'notes-record.mjs',
    'build/open-pr-limit.mjs',
    'plan-attachment.mjs',
    'plan-recheck.mjs',
    'post-rebase-audit.mjs',
    'build/pr-body.mjs',
    'pr-check-state.mjs',
    'pr-state.mjs',
    'build/pr-ownership.mjs',
    'build/ready-gate.mjs',
    'remove-bossd-stop-hooks.mjs',
    'rename-symbol.mjs',
    'scratch-remove.mjs',
    'review/second-model-health.mjs',
    'review-verdict.mjs',
    'selection.mjs',
    'session/boss.mjs',
    'skill-config.mjs',
    'skill-drift-verdict.mjs',
    'skill-extensions.mjs',
    'stage-chain.mjs',
    'toolbox-drift.mjs',
    'tracker/adapter.mjs',
    'tracker/cli.mjs',
    'tracker/linear-operations.mjs',
    'tracker/preflight.mjs',
    'verify/verify-gate.mjs',
    'verify/verify-session.mjs',
    'worktree-lock.sh',
    'worktree-state.mjs',
  ],
  'boss-epic': [
    'skill-pin.mjs',
    'skill-models.mjs',
    'boss-binary.mjs',
    // Compatibility roots retain the existing epic toolbox entrypoints.
    'bs-dispatch-await.mjs',
    'epic/bs-epic-lib.mjs',
    'bs-record-notes.mjs',
    'notes-record.mjs',
    'callback/adapter.mjs',
    'callback/boss.mjs',
    'callback/ci-watch.mjs',
    'callback/epic-target.mjs',
    'epic/dag-scheduler.mjs',
    'epic/epic-driver.mjs',
    'epic/merge-eligibility.mjs',
    'pr-check-state.mjs',
    'epic/progress-comment.mjs',
    'epic/epic-cli.mjs',
    'epic/epic-io.mjs',
    'epic/epic-run.mjs',
    'session/adapter.mjs',
    'session/boss.mjs',
    'skill-config.mjs',
    'skill-extensions.mjs',
    'tracker/adapter.mjs',
    'tracker/cli.mjs',
    'tracker/linear-operations.mjs',
    'tracker/preflight.mjs',
  ],
  'boss-plan': [
    'skill-pin.mjs',
    'skill-models.mjs',
    'plan/plan-checkout-freshness.mjs',
    'plan/plan-draft-tier.mjs',
    'session/claim-owner-status.mjs',
    'plan/plan-open-prs.mjs',
    'issue-lease.mjs',
    'plan/boss-plan-run.sh',
    'plan/run-steps/',
    'bs-dispatch-await.mjs',
    'bs-record-notes.mjs',
    'bs-run-sentinel.mjs',
    'cron-gates/boss-plan.mjs',
    'notes-record.mjs',
    'plan-attachment.mjs',
    'plan/plan-child-fanout.mjs',
    'plan/plan-contract-guard.mjs',
    'plan/plan-deps-lib.mjs',
    'plan/plan-deps-notes.mjs',
    'plan/plan-draft-manifest.mjs',
    'plan/plan-epic-lib.mjs',
    'plan/plan-epic-phase25.mjs',
    'plan/plan-extension-leg.mjs',
    'plan/plan-image-guard.mjs',
    'plan/plan-label-merge.mjs',
    'plan/plan-original-notes.mjs',
    'plan/plan-park-prediction.mjs',
    'plan/plan-fold-section.mjs',
    'plan/plan-run-guards.mjs',
    'plan/plan-blocker-graph.mjs',
    'plan/plan-issue-guards.mjs',
    'plan/plan-scratch-paths.mjs',
    'plan/plan-claim.mjs',
    'plan/plan-scratch-reap.mjs',
    'plan/plan-secret-scan.mjs',
    'plan/plan-sibling-split.mjs',
    'plan/plan-slug.mjs',
    'plan/plan-writeback-verify.mjs',
    'tracker/reference-forms.mjs',
    'plan/plan-section-append.mjs',
    'selection.mjs',
    'session/session-self-archive.mjs',
    'skill-config.mjs',
    'skill-drift-verdict.mjs',
    'skill-extensions.mjs',
    'stage-chain.mjs',
    'toolbox-drift.mjs',
    'tracker/cli.mjs',
    'tracker/linear-operations.mjs',
  ],
  'boss-repair': [
    'verify/verify-ci-media.mjs',
    'skill-drift-verdict.mjs',
    'toolbox-drift.mjs',
    'skill-pin.mjs',
    'skill-models.mjs',
    'ci/ci-request.mjs',
    'bs-dispatch-await.mjs',
    'bs-record-notes.mjs',
    'repair/bs-repair-derivations.mjs',
    'callback/adapter.mjs',
    'callback/ci-watch.mjs',
    'ci-wait.mjs',
    'commit-status.mjs',
    'notes-record.mjs',
    'post-rebase-audit.mjs',
    'pr-check-state.mjs',
    'pr-state.mjs',
    'rename-symbol.mjs',
    'repair/receipt-carry.mjs',
    'repair/repair-blockers.mjs',
    'verify/verify-draft.mjs',
    'verify/verify-findings.mjs',
    'verify/verify-gate.mjs',
    'skill-config.mjs',
    // runDescribers runs here too, so describers need the kit (see boss-verify).
    'verify/describer-kit.mjs',
    'skill-extensions.mjs',
    'stage-chain.mjs',
    'worktree-state.mjs',
    'worktree-sync.mjs',
  ],
  'boss-finalize': [
    'skill-drift-verdict.mjs',
    'toolbox-drift.mjs',
    'skill-pin.mjs',
    'ci/ci-request.mjs',
    'finalize/draft-guard.mjs',
    'bs-dispatch-await.mjs',
    'ci-wait.mjs',
    'commit-work-predicate.mjs',
    'pr-check-state.mjs',
    'pr-state.mjs',
    'worktree-state.mjs',
  ],
  'boss-verify': [
    'skill-drift-verdict.mjs',
    'toolbox-drift.mjs',
    'skill-pin.mjs',
    'skill-models.mjs',
    'cron-gates/boss-verify.mjs',
    'selection.mjs',
    'skill-extensions.mjs',
    'stage-chain.mjs',
    'verify/verify-draft.mjs',
    'verify/verify-gate.mjs',
    'verify/verify-extension-leg.mjs',
    'verify/verify-trusted-tree.mjs',
    'verify/verify-await.mjs',
    'verify/verify-followups.mjs',
    'verify/verify-session.mjs',
    'verify/verify-review.mjs',
    'verify/verify-route.mjs',
    'verify/verify-run-dir.mjs',
    'verify/verify-area-caps-sync.mjs',
    'verify/verify-confidence.mjs',
    'verify/verify-areas.mjs',
    'verify/verify-claims.mjs',
    'verify/verify-describe.mjs',
    // Describers import the kit through BOSS_VERIFY_TOOLBOX, which runDescribers points at this
    // payload; no toolbox module imports it.
    'verify/describer-kit.mjs',
    // The built-in proof-describe extensions run these directly; no toolbox module imports them.
    'verify/verify-describe-dependencies.mjs',
    'verify/verify-describe-deletions.mjs',
    'verify/verify-describe-moves.mjs',
    // Built-in CI media is invoked by its extension, not a toolbox import.
    'verify/verify-ci-media.mjs',
    'verify/verify-ui-recording.mjs',
    // export copies these into adopting repos; no toolbox module imports them.
    'verify/verify-proof-capture.mjs',
    'verify/verify-proof-steps.mjs',
    'verify/verify-describe-protos.mjs',
    'verify/verify-describe-go.mjs',
    'verify/verify-describe-graphql.mjs',
    'verify/verify-describe-tests.mjs',

    'verify/verify-describe-dbt.mjs',
    'verify/verify-describe-terraform.mjs',
    'verify/verify-describe-workflows.mjs',
    'verify/verify-intent.mjs',
    'verify/verify-proof.mjs',
    'verify/verify-proof-page.mjs',
    'verify/verify-publish-hook.mjs',
    // The merge-policy replay is a CLI an operator runs; no toolbox module imports it.
    'verify/verify-replay.mjs',
    // bossd runs this one, and the sessions it starts to change a rule.
    'verify/verify-merge-rules.mjs',
    'verify/verify-second-judge.mjs',
    'worktree-sync.mjs',
  ],
  'bs-sweep-debt': ['bs-run-sentinel.mjs'],
  'bs-sweep-dependabot': ['bs-run-sentinel.mjs'],
}

// The published core skills whose canonical committed home is the embedded
// skillpayload tree (BOS-271, BOS-1722), not .claude/skills. Their toolbox/ vendors into
// lib/bossalib/contract/plugin/skillpayload/skills/<s>/toolbox/; every other VENDOR_MAP
// entry (the repo-local bs-sweep-*) still vendors into .claude/skills/<s>/toolbox/.
export const PUBLISHED_SKILLS = new Set([
  'boss-retro',
  'boss-release',
  'boss-review',
  'boss-build',
  'boss-epic',
  'boss-plan',
  'boss-repair',
  'boss-finalize',
  'boss-verify',
])

// Follow the same relative import forms used by the canonical Node helpers. Shell
// helpers and non-literal dynamic loads remain explicit roots in VENDOR_MAP.
export function expandImportClosure(sourceRoot, roots) {
  const seen = new Set()
  const walk = (file) => {
    if (seen.has(file)) return
    seen.add(file)
    const absolute = join(sourceRoot, file)
    if (!file.endsWith('.mjs') || !existsSync(absolute)) return
    const src = readFileSync(absolute, 'utf8')
    // Match `from` independently of line-leading import/export so multiline
    // specifier lists work too. Over-inclusion keeps the installed copy closed.
    const specs = [
      ...src.matchAll(/\bfrom\s*(['"])(\.\.?\/[^'"\r\n]+)\1/g),
      ...src.matchAll(/(?:^|\n)\s*import\s*(['"])(\.\.?\/[^'"\r\n]+)\1/g),
      ...src.matchAll(/\bimport\(\s*(['"])(\.\.?\/[^'"\r\n]+)\1\s*\)/g),
    ]
    for (const [, , spec] of specs) {
      walk(relative(sourceRoot, join(dirname(absolute), spec)))
    }
  }
  const files = roots.flatMap((root) =>
    root.endsWith('/') ? copiedFiles(join(sourceRoot, root), root) : [root],
  )
  for (const file of files.sort()) walk(file)
  return [...seen].sort()
}

function copiedFiles(root, prefix = '') {
  if (!existsSync(root)) return []
  return readdirSync(root, { withFileTypes: true }).flatMap((entry) => {
    const name = prefix + entry.name
    return entry.isDirectory() ? copiedFiles(join(root, entry.name), name + '/') : [name]
  })
}

export function vendorToolbox({ sourceRoot, skillsRoot, publishedRoot, check }) {
  // Each skill resolves to its own destination root: a published core → publishedRoot
  // (the skillpayload tree), everything else → skillsRoot (.claude/skills). When
  // publishedRoot is omitted every skill falls back to skillsRoot, preserving the
  // single-root unit-test contract.
  const rootFor = (skill) =>
    PUBLISHED_SKILLS.has(skill) && publishedRoot ? publishedRoot : skillsRoot
  const differences = []
  let changed = false
  let anyChecked = false
  for (const [skill, roots] of Object.entries(VENDOR_MAP)) {
    const destRoot = rootFor(skill)
    // Public-mirror checkouts strip .claude/skills entirely (mirror-public.yml) but
    // keep the skillpayload tree, so --check skips only the skills whose own
    // destination root is absent rather than bailing on the whole run — a public
    // checkout still verifies the skillpayload-homed cores while skipping the
    // stripped .claude-local skills. Only relevant to --check: write mode runs in a
    // full checkout where both roots exist.
    if (check && !existsSync(destRoot)) continue
    anyChecked = true
    const files = expandImportClosure(sourceRoot, roots)
    const expected = new Set(files)
    const toolboxRoot = join(destRoot, skill, 'toolbox')
    for (const file of copiedFiles(toolboxRoot)) {
      if (expected.has(file)) continue
      changed = true
      if (check) differences.push(`unexpected: ${skill}/toolbox/${file}`)
      else rmSync(join(toolboxRoot, file))
    }
    for (const file of files) {
      const src = join(sourceRoot, file)
      const dest = join(destRoot, skill, 'toolbox', file)
      const srcBuf = readFileSync(src)
      const srcMode = statSync(src).mode & 0o777
      let destBuf = null
      let destMode = null
      try {
        destBuf = readFileSync(dest)
        destMode = statSync(dest).mode & 0o777
      } catch {
        /* missing */
      }
      const contentMatch = destBuf && destBuf.equals(srcBuf)
      // Compare the executable bit too: worktree-lock.sh is invoked directly as $LOCK, so a
      // 0644 vendored copy fails at runtime with permission denied even with matching bytes.
      const modeMatch = destMode === srcMode
      const match = contentMatch && modeMatch
      if (check) {
        if (!match) {
          changed = true
          let reason
          if (!destBuf) {
            reason = 'missing'
          } else if (!contentMatch) {
            reason = 'content mismatch'
          } else {
            reason = 'mode mismatch'
          }
          differences.push(`${reason}: ${skill}/toolbox/${file}`)
        }
        continue
      }
      if (!match) {
        changed = true
        mkdirSync(dirname(dest), { recursive: true })
        writeFileSync(dest, srcBuf)
      }
      chmodSync(dest, srcMode) // preserve the +x bit on worktree-lock.sh
    }
  }
  // Inline verify runs from a pinned consumer core, which cannot resolve sibling skills.
  const extension = 'extensions/boss-verify-ci-media'
  const extensionRoot = join(rootFor('boss-verify'), 'boss-verify', extension)
  for (const file of copiedFiles(extensionRoot)) {
    const source = join(extensionRoot, file)
    for (const skill of ['boss-build', 'boss-repair', 'boss-retro']) {
      const destRoot = rootFor(skill)
      if (check && !existsSync(destRoot)) continue
      const dest = join(destRoot, skill, extension, file)
      const content = readFileSync(source)
      const mode = statSync(source).mode & 0o777
      const matches =
        existsSync(dest) &&
        readFileSync(dest).equals(content) &&
        (statSync(dest).mode & 0o777) === mode
      if (matches) continue
      changed = true
      if (check) differences.push(`extension mismatch: ${skill}/${extension}/${file}`)
      else {
        mkdirSync(dirname(dest), { recursive: true })
        writeFileSync(dest, content)
        chmodSync(dest, mode)
      }
    }
  }
  // Nothing verified (every destination root stripped, e.g. a public mirror missing
  // both .claude/skills and the skillpayload tree): report a skip, not success.
  if (check && !anyChecked) {
    return { changed: false, differences: [], skipped: true }
  }
  return { changed, differences }
}

import { isMainModule } from '../../skills-toolbox/main-module.mjs'

const USAGE = 'usage: vendor-toolbox.mjs [--check | --repairs-payload]\n'

/**
 * Runs the vendor-toolbox CLI and returns its exit code.
 *
 * --repairs-payload declares the run a whole-payload repair: it rewrites every
 * vendored toolbox from its canonical source, so on success it may clear the
 * dirty marker an interrupted skill rewrite left (the abandoned-lock recovery
 * `boss skills check --gate` refuses). A plain run cannot, because it might be
 * one of several writers of a payload that is still incomplete.
 */
export function vendorToolboxMain(
  argv,
  {
    repoRoot = join(dirname(fileURLToPath(import.meta.url)), '../..'),
    vendor = vendorToolbox,
    stdout = process.stdout,
    stderr = process.stderr,
  } = {},
) {
  let values
  try {
    ;({ values } = parseArgs({
      args: argv,
      options: { check: { type: 'boolean' }, 'repairs-payload': { type: 'boolean' } },
      strict: true,
      allowPositionals: false,
    }))
  } catch (err) {
    stderr.write(`${err.message}\n${USAGE}`)
    return 2
  }
  const check = values.check === true
  const repairsPayload = values['repairs-payload'] === true
  if (check && repairsPayload) {
    stderr.write(`--check never writes, so it cannot repair the payload\n${USAGE}`)
    return 2
  }
  const skillsRoot = join(repoRoot, '.claude', 'skills')
  const publishedRoot = join(
    repoRoot,
    'lib',
    'bossalib',
    'contract',
    'plugin',
    'skillpayload',
    'skills',
  )
  const run = () =>
    vendor({
      sourceRoot: join(repoRoot, 'skills-toolbox'),
      skillsRoot,
      publishedRoot,
      check,
    })
  const res = check ? run() : withSkillSourceRewriteLock(repoRoot, run, { repairsPayload })
  if (res.skipped) {
    stdout.write(
      `Skipped vendored toolbox check: ${skillsRoot} and ${publishedRoot} are absent (skills stripped)\n`,
    )
  } else if (check && res.changed) {
    stderr.write('Vendored skill toolboxes are stale. Run `make vendor-toolbox`.\n')
    stderr.write(res.differences.join('\n') + '\n')
    return 1
  } else {
    stdout.write(`${check ? 'Verified' : 'Vendored'} skill toolboxes\n`)
  }
  return 0
}

if (isMainModule(import.meta.url)) {
  process.exitCode = vendorToolboxMain(process.argv.slice(2))
}
