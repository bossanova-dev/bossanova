import { test } from 'node:test'
import { readRootMakefile } from '../dev/root-makefile-lib.mjs'
import { buildLinearOperationMap } from '../../skills-toolbox/tracker/linear.mjs'
import assert from 'node:assert/strict'
import {
  VENDOR_MAP,
  expandImportClosure,
  vendorToolbox,
  withSkillSourceRewriteLock,
} from './vendor-toolbox.mjs'
import {
  SKILL_SOURCE_REWRITE_GENERATION,
  SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX,
} from './skill-source-rewrite-lock.mjs'
import {
  mkdtempSync,
  mkdirSync,
  writeFileSync,
  readFileSync,
  rmSync,
  chmodSync,
  statSync,
  existsSync,
  utimesSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { fileURLToPath, pathToFileURL } from 'node:url'

const REPO_ROOT = join(dirname(fileURLToPath(import.meta.url)), '../..')

const VENDORED_FILES = Object.fromEntries(
  Object.entries(VENDOR_MAP).map(([skill, roots]) => [
    skill,
    expandImportClosure(join(REPO_ROOT, 'skills-toolbox'), roots),
  ]),
)

test('each drift gate consumer ships both verdict and fallback helpers', () => {
  for (const core of ['boss-build', 'boss-plan', 'boss-repair', 'boss-finalize', 'boss-verify']) {
    for (const helper of ['skill-drift-verdict.mjs', 'toolbox-drift.mjs']) {
      assert.ok(VENDORED_FILES[core].includes(helper), `${core} lacks ${helper}`)
    }
  }
})

const LOAD_TOLERANT_WAIT_MS = 30_000

async function waitFor(predicate, timeoutMs = LOAD_TOLERANT_WAIT_MS) {
  const deadline = Date.now() + timeoutMs
  while (!predicate()) {
    if (Date.now() >= deadline) throw new Error('timed out waiting for condition')
    await new Promise((resolve) => setTimeout(resolve, 10))
  }
}

test('withSkillSourceRewriteLock guards canonical source rewrites', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const generationPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', SKILL_SOURCE_REWRITE_GENERATION], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )

  withSkillSourceRewriteLock(root, () => {
    assert.ok(existsSync(lockPath), 'source rewrite lock must cover the write')
  })
  assert.ok(!existsSync(lockPath), 'source rewrite lock must be removed after the write')
  assert.ok(existsSync(generationPath), 'completed rewrites must leave a persistent generation')
  rmSync(root, { recursive: true, force: true })
})

test('withSkillSourceRewriteLock keeps dirty generations until a payload repair succeeds', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const generationPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', SKILL_SOURCE_REWRITE_GENERATION], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const dirty = `${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}interrupted`
  writeFileSync(generationPath, `${dirty}\n`)

  withSkillSourceRewriteLock(root, () => {})
  assert.equal(
    readFileSync(generationPath, 'utf8'),
    `${dirty}\n`,
    'an unrelated subset rewrite must not clear a dirty payload marker',
  )

  assert.throws(() =>
    withSkillSourceRewriteLock(root, () => {
      throw new Error('partial rewrite')
    }),
  )
  assert.match(
    readFileSync(generationPath, 'utf8'),
    new RegExp(`^${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}`),
    'a failed rewrite must leave the payload dirty',
  )

  withSkillSourceRewriteLock(root, () => {}, { repairsPayload: true })
  assert.doesNotMatch(
    readFileSync(generationPath, 'utf8'),
    new RegExp(`^${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}`),
    'only a successful whole-payload repair may clear the dirty marker',
  )
  rmSync(root, { recursive: true, force: true })
})

test('skill-source-rewrite-lock CLI clears a dirty generation only after a successful payload repair', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const generationPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', SKILL_SOURCE_REWRITE_GENERATION], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const lockScript = join(process.cwd(), 'scripts', 'skills', 'skill-source-rewrite-lock.mjs')
  writeFileSync(generationPath, `${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}interrupted\n`)

  execFileSync(
    process.execPath,
    [lockScript, '--repo-root', root, '--repairs-payload', '--', process.execPath, '-e', ''],
    { stdio: 'ignore' },
  )
  assert.doesNotMatch(
    readFileSync(generationPath, 'utf8'),
    new RegExp(`^${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}`),
    'a successful explicit payload repair must clear the dirty marker',
  )

  writeFileSync(generationPath, `${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}interrupted\n`)
  assert.throws(() =>
    execFileSync(
      process.execPath,
      [
        lockScript,
        '--repo-root',
        root,
        '--repairs-payload',
        '--',
        process.execPath,
        '-e',
        'process.exit(1)',
      ],
      { stdio: 'ignore' },
    ),
  )
  assert.match(
    readFileSync(generationPath, 'utf8'),
    new RegExp(`^${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}`),
    'a failed repair command must retain an incomplete payload marker',
  )
  rmSync(root, { recursive: true, force: true })
})

test('withSkillSourceRewriteLock marks a reclaimed abandoned rewrite dirty', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const generationPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', SKILL_SOURCE_REWRITE_GENERATION], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  writeFileSync(lockPath, '')

  withSkillSourceRewriteLock(root, () => {})
  assert.match(
    readFileSync(generationPath, 'utf8'),
    new RegExp(`^${SKILL_SOURCE_REWRITE_GENERATION_DIRTY_PREFIX}`),
    'a replacement writer must not hide an abandoned predecessor',
  )
  rmSync(root, { recursive: true, force: true })
})

test('withSkillSourceRewriteLock publishes ownership before a contender can reclaim it', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  let attemptedContention = false

  withSkillSourceRewriteLock(
    root,
    () => {
      assert.ok(existsSync(lockPath), 'owner must retain a published lock while writing')
    },
    {
      onBeforePublish: () => {
        attemptedContention = true
        withSkillSourceRewriteLock(root, () => {})
      },
    },
  )

  assert.equal(attemptedContention, true, 'test seam must exercise pre-publication contention')
  assert.ok(!existsSync(lockPath), 'source rewrite lock must be removed after the write')
  rmSync(root, { recursive: true, force: true })
})

test('withSkillSourceRewriteLock waits for a live lock to be released', async () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const lockScript = join(process.cwd(), 'scripts', 'skills', 'skill-source-rewrite-lock.mjs')
  const holder = spawn(
    process.execPath,
    [
      lockScript,
      '--repo-root',
      root,
      '--',
      process.execPath,
      '-e',
      'setTimeout(() => process.exit(0), 100)',
    ],
    { stdio: 'ignore' },
  )

  try {
    // A fresh Node process occasionally needs longer than the generic one-second
    // polling allowance to load the lock helper on a busy CI worker. The lock's
    // correctness assertion is unchanged; this only avoids racing its startup.
    await waitFor(() => existsSync(lockPath), LOAD_TOLERANT_WAIT_MS)
    let actionRan = false
    withSkillSourceRewriteLock(root, () => {
      actionRan = true
    })
    assert.equal(actionRan, true)
    const [code] = await once(holder, 'exit')
    assert.equal(code, 0)
  } finally {
    holder.kill()
    rmSync(root, { recursive: true, force: true })
  }
})

test('withSkillSourceRewriteLock keeps an expired lock while its writer is live', async () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const releasedPath = join(root, 'released')
  const holder = spawn(
    process.execPath,
    [
      '-e',
      'setTimeout(() => { require("node:fs").writeFileSync(process.argv[2], "released"); require("node:fs").rmSync(process.argv[1], { force: true }) }, 200)',
      lockPath,
      releasedPath,
    ],
    { stdio: 'ignore' },
  )

  try {
    writeFileSync(lockPath, JSON.stringify({ createdAt: 0, pid: holder.pid, token: 'live-writer' }))
    withSkillSourceRewriteLock(root, () => {
      assert.ok(
        existsSync(releasedPath),
        'action must wait for the live writer to release its expired lock',
      )
    })
    const [code] = await once(holder, 'exit')
    assert.equal(code, 0)
  } finally {
    holder.kill()
    rmSync(root, { recursive: true, force: true })
  }
})

test('withSkillSourceRewriteLock reclaims an expired lock whose PID was reused', async () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const lockScript = join(process.cwd(), 'scripts', 'skills', 'skill-source-rewrite-lock.mjs')
  const releasedPath = join(root, 'reclaimed')
  writeFileSync(
    lockPath,
    JSON.stringify({
      createdAt: 0,
      pid: process.pid,
      ownerStartTime: 'a different process start time',
      token: 'dead-writer',
    }),
  )
  const child = spawn(
    process.execPath,
    [
      '--input-type=module',
      '-e',
      `import { writeFileSync } from 'node:fs'; import { withSkillSourceRewriteLock } from ${JSON.stringify(lockScript)}; withSkillSourceRewriteLock(process.argv[1], () => writeFileSync(process.argv[2], 'reclaimed'))`,
      root,
      releasedPath,
    ],
    { stdio: 'ignore' },
  )
  let timeout

  try {
    await Promise.race([
      once(child, 'exit').then(([code]) =>
        assert.equal(code, 0, 'reused PID lock must be reclaimed'),
      ),
      new Promise(
        (_, reject) =>
          (timeout = setTimeout(
            () => reject(new Error('reused PID lock blocked the writer')),
            LOAD_TOLERANT_WAIT_MS,
          )),
      ),
    ])
    assert.ok(existsSync(releasedPath), 'writer must run after reclaiming the reused PID lock')
  } finally {
    clearTimeout(timeout)
    child.kill()
    rmSync(root, { recursive: true, force: true })
  }
})

test('withSkillSourceRewriteLock propagates pending-file collisions instead of retrying them', async () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockScript = join(process.cwd(), 'scripts', 'skills', 'skill-source-rewrite-lock.mjs')
  const childScript = join(root, 'pending-file-collision.mjs')
  writeFileSync(
    childScript,
    `
      import { writeFileSync } from 'node:fs'
      import { execFileSync } from 'node:child_process'
      import { resolve } from 'node:path'
      import { withSkillSourceRewriteLock } from ${JSON.stringify(lockScript)}

      const root = process.argv[2]
      Date.now = () => 1
      Math.random = () => 0
      const gitPath = execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
        cwd: root,
        encoding: 'utf8',
      }).trim()
      const lockPath = resolve(root, gitPath)
      writeFileSync(\`${'${lockPath}'}.\${process.pid}-1-0.pending\`, '')
      withSkillSourceRewriteLock(root, () => {})
    `,
  )
  const child = spawn(process.execPath, [childScript, root], { stdio: 'ignore' })
  let timeout

  try {
    await Promise.race([
      once(child, 'exit').then(([code]) => {
        assert.notEqual(code, 0, 'pending-file failure must surface to the caller')
      }),
      new Promise(
        (_, reject) =>
          (timeout = setTimeout(
            () => reject(new Error('non-contention errors must not retry indefinitely')),
            LOAD_TOLERANT_WAIT_MS,
          )),
      ),
    ])
  } finally {
    clearTimeout(timeout)
    child.kill()
    rmSync(root, { recursive: true, force: true })
  }
})

test('make gen-skill runs the multi-file generator under the shared rewrite lock', () => {
  const makefile = readRootMakefile(process.cwd())
  assert.match(
    makefile,
    /gen-skill:\n\tnode scripts\/skills\/skill-source-rewrite-lock\.mjs --repo-root "\$\(CURDIR\)" -- sh -c 'cd services\/boss && go run \.\/cmd\/boss gen-skill'/,
  )
})

test('services/boss format locks its complete canonical toolbox rewrite as a payload repair', () => {
  const makefile = readFileSync(join(process.cwd(), 'services', 'boss', 'Makefile'), 'utf8')
  assert.match(
    makefile,
    /format:\n\t@if \[ -n "\$\$\{BOSS_SKILL_SOURCE_REWRITE_LOCK_HELD:-\}" \]; then \\\n\t\t\$\(MAKE\) format-unlocked; \\\n\telse \\\n\t\tnode \.\.\/\.\.\/scripts\/skills\/skill-source-rewrite-lock\.mjs --repo-root "\.\.\/\.\." --repairs-payload -- \$\(MAKE\) -C services\/boss format-unlocked;/,
  )
  assert.match(makefile, /format-unlocked:\n\tgofmt -w \./)
})

test('withSkillSourceRewriteLock reclaims an abandoned legacy sentinel', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  writeFileSync(lockPath, '')

  withSkillSourceRewriteLock(root, () => {
    assert.ok(existsSync(lockPath), 'reclaimed lock must cover the write')
  })
  assert.ok(!existsSync(lockPath), 'reclaimed lock must be removed after the write')
  rmSync(root, { recursive: true, force: true })
})

test('withSkillSourceRewriteLock atomically publishes reclaim claim ownership', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  writeFileSync(lockPath, '')
  let published = false

  try {
    withSkillSourceRewriteLock(root, () => {}, {
      onClaimPublished: (claimPath) => {
        published = true
        assert.equal(claimPath, `${lockPath}.reclaim`)
        assert.equal(
          JSON.parse(readFileSync(join(claimPath, 'owner.json'), 'utf8')).pid,
          process.pid,
        )
      },
    })
    assert.equal(published, true, 'reclaim claim must be published with its owner')
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('withSkillSourceRewriteLock reclaims an abandoned reclaim sidecar', async () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const claimPath = `${lockPath}.reclaim`
  const lockScript = join(process.cwd(), 'scripts', 'skills', 'skill-source-rewrite-lock.mjs')
  writeFileSync(lockPath, '')
  mkdirSync(claimPath)
  utimesSync(claimPath, new Date(0), new Date(0))
  const child = spawn(
    process.execPath,
    [
      '--input-type=module',
      '-e',
      `import { withSkillSourceRewriteLock } from ${JSON.stringify(lockScript)}; withSkillSourceRewriteLock(process.argv[1], () => {})`,
      root,
    ],
    { stdio: 'ignore' },
  )
  let timeout

  try {
    await Promise.race([
      once(child, 'exit').then(([code]) => {
        assert.equal(code, 0, 'abandoned reclaim sidecar must not block writers')
      }),
      new Promise(
        (_, reject) =>
          (timeout = setTimeout(
            () => reject(new Error('abandoned reclaim sidecar blocked the writer')),
            LOAD_TOLERANT_WAIT_MS,
          )),
      ),
    ])
  } finally {
    clearTimeout(timeout)
    child.kill()
    rmSync(root, { recursive: true, force: true })
  }
})

test('withSkillSourceRewriteLock keeps a successor recovery marker', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const claimPath = `${lockPath}.reclaim`
  const recoveryPath = join(claimPath, '.recovering')
  const successor = JSON.stringify({ createdAt: Date.now(), pid: process.pid, token: 'successor' })
  writeFileSync(lockPath, '')
  mkdirSync(claimPath)
  utimesSync(claimPath, new Date(0), new Date(0))
  writeFileSync(recoveryPath, '')
  utimesSync(recoveryPath, new Date(0), new Date(0))
  utimesSync(claimPath, new Date(0), new Date(0))
  let successorActive = false

  try {
    withSkillSourceRewriteLock(root, () => {}, {
      onBeforeReclaim: () => {
        if (!successorActive) return
        assert.equal(
          readFileSync(recoveryPath, 'utf8'),
          successor,
          'successor recovery marker is retained while the contender waits',
        )
        // A reclaimer owns the enclosing sidecar for the lifetime of its
        // recovery marker, so its normal release removes both together.
        rmSync(claimPath, { recursive: true, force: true })
        successorActive = false
      },
      onBeforeReclaimRecovery: () => {
        // A successor can reuse the same filesystem entry (or be rewritten in
        // place), so its owner token must fence reclamation as well as inode.
        writeFileSync(recoveryPath, successor)
        successorActive = true
      },
    })
    assert.equal(successorActive, false, 'successor recovery marker is released before entry')
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('withSkillSourceRewriteLock never reclaims a successor sidecar', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  const claimPath = `${lockPath}.reclaim`
  const activePath = join(root, 'successor-active')
  const releasedPath = join(root, 'successor-released')
  writeFileSync(lockPath, '')
  mkdirSync(claimPath)
  writeFileSync(join(claimPath, 'stale'), '')
  utimesSync(claimPath, new Date(0), new Date(0))
  let successorActive = false

  try {
    withSkillSourceRewriteLock(
      root,
      () => {
        assert.ok(existsSync(releasedPath), 'writer must wait for the successor sidecar to release')
        assert.ok(!existsSync(activePath), 'writer overlapped the successor sidecar')
      },
      {
        onBeforeReclaim: () => {
          if (!successorActive) return
          rmSync(claimPath, { recursive: true, force: true })
          rmSync(activePath, { force: true })
          writeFileSync(releasedPath, '')
        },
        onBeforeReclaimClaim: () => {
          rmSync(claimPath, { recursive: true, force: true })
          mkdirSync(claimPath)
          writeFileSync(
            join(claimPath, 'owner.json'),
            JSON.stringify({ createdAt: Date.now(), pid: process.pid }),
          )
          writeFileSync(activePath, '')
          successorActive = true
        },
      },
    )
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('withSkillSourceRewriteLock waits for a successor to the stale sentinel', async () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-lock-'))
  execFileSync('git', ['init', '--quiet'], { cwd: root })
  const lockPath = join(
    root,
    execFileSync('git', ['rev-parse', '--git-path', 'boss-skill-snapshot.lock'], {
      cwd: root,
      encoding: 'utf8',
    }).trim(),
  )
  writeFileSync(lockPath, '')
  const successor = JSON.stringify({ createdAt: Date.now(), pid: 1, token: 'successor' })
  let releaseSuccessor
  let successorInstalled = false

  try {
    withSkillSourceRewriteLock(root, () => {}, {
      onBeforeReclaim: () => {
        if (successorInstalled) return
        successorInstalled = true
        rmSync(lockPath)
        writeFileSync(lockPath, successor)
        releaseSuccessor = spawn(
          process.execPath,
          [
            '-e',
            'setTimeout(() => require("node:fs").rmSync(process.argv[1], { force: true }), 100)',
            lockPath,
          ],
          { stdio: 'ignore' },
        )
      },
    })
    assert.ok(!existsSync(lockPath), 'successor must be released before this contender enters')
    const [code] = await once(releaseSuccessor, 'exit')
    assert.equal(code, 0)
  } finally {
    releaseSuccessor?.kill()
    rmSync(root, { recursive: true, force: true })
  }
})

test('every toolbox with the tracker CLI ships the helpers its operations run', () => {
  const helpers = Object.values(buildLinearOperationMap('fixture')).flatMap((op) =>
    op.command ? [op.command.helper] : [],
  )
  assert.ok(helpers.length > 0)
  for (const [core, files] of Object.entries(VENDORED_FILES)) {
    if (!files.includes('tracker/cli.mjs')) continue
    for (const helper of helpers) assert.ok(files.includes(helper), `${core} lacks ${helper}`)
  }
})

test('VENDORED_FILES routes each helper to the right skills', () => {
  assert.deepEqual(
    VENDORED_FILES['boss-epic'].sort(),
    [
      // callback/adapter.mjs ships its executable check, boss-binary.mjs.
      'boss-binary.mjs',
      'bossd-present.mjs',
      'bs-dispatch-await.mjs',
      'epic/bs-epic-lib.mjs',
      // bs-record-notes.mjs backs the built-in notes extension (extensions/boss-epic-notes).
      'bs-record-notes.mjs',
      'bs-run-sentinel.mjs',
      'callback/adapter.mjs',
      'callback/boss.mjs',
      'callback/ci-watch.mjs',
      'callback/epic-target.mjs',
      'check-command-shell.mjs',
      // ci/pr-state-envelope.mjs is imported by pr-check-state.mjs for `classify --pr-state`.
      'ci/pr-state-envelope.mjs',
      'ci/required-checks.mjs',
      'epic/dag-scheduler.mjs',
      'epic/epic-coverage.mjs',
      // epic-driver.mjs (BOS-1271) is the executable lifecycle authority the SKILL body calls by
      // path. An installed tree without it is a terminal guard that cannot RUN rather than one that
      // decides wrongly — the exact shape of the bug it closes, since the invariant was previously
      // prose nothing ever read.
      'epic/epic-driver.mjs',
      'epic/epic-io.mjs',
      'epic/epic-run.mjs',
      'epic/epic-subscription.mjs',
      'label-identity.mjs',
      'linear-claim.mjs',
      'linear-deps-lib.mjs',
      'linear-gate-lib.mjs',
      'linear-hosts.mjs',
      'main-module.mjs',
      'markdown-prose.mjs',
      'notes-record.mjs',
      'epic/merge-eligibility.mjs',
      'plan-attachment.mjs',
      'pr-check-state.mjs',
      'epic/progress-comment.mjs',
      // rank-work.mjs orders tracker/linear.mjs and tracker/github.mjs candidates.
      'rank-work.mjs',
      'epic/epic-cli.mjs',
      'epic/epic-teams.mjs',
      'second-model-order.mjs',
      // selection.mjs (BOS-1378) is imported by skill-config.mjs, linear-gate-lib.mjs and
      // tracker/cli.mjs, so it ships wherever they do or the installed toolbox cannot load.
      'selection.mjs',
      'session/adapter.mjs',
      'session/boss.mjs',
      // skill-extensions.mjs imports the orchestrate roles' result contract and script marker.
      'session/orchestrate-contract.mjs',
      'skill-config-validate.generated.mjs',
      'skill-config.mjs',
      'skill-extensions.mjs',
      // skill-frontmatter.mjs is the frontmatter reader skill-extensions.mjs discovers with.
      'skill-frontmatter.mjs',
      // skill-models.mjs resolves the configured epicChild model for each child session.
      'skill-models.mjs',
      'skill-pin.mjs',
      'toolbox-drift.mjs',
      'tracker/adapter-core.mjs',
      'tracker/adapter.mjs',
      'tracker/blocker-clearance.mjs',
      'tracker/blocker-graph.mjs',
      'tracker/blocker-graph-verb.mjs',
      'tracker/cli.mjs',
      'tracker/dependency-link.mjs',
      'tracker/description-patch.mjs',
      'tracker/detect-tracker.mjs',
      'tracker/github-comment.mjs',
      'tracker/fetch-candidates.mjs',
      'tracker/github-config.mjs',
      'tracker/github-description.mjs',
      'tracker/github-gh.mjs',
      'tracker/github-issue-create.mjs',
      'tracker/github-issue-writes.mjs',
      'tracker/github-marked.mjs',
      'tracker/github-plan-verbs.mjs',
      'tracker/github-plan.mjs',
      'tracker/github-rank-facts.mjs',
      'tracker/github-relations-preflight.mjs',
      'tracker/github-relations.mjs',
      'tracker/github-verbs.mjs',
      'tracker/github.mjs',
      'tracker/linear-blocker-graph.mjs',
      'tracker/linear-children.mjs',
      'tracker/linear-endpoint.mjs',
      'tracker/linear-issue-create.mjs',
      // linear.mjs re-exports applyIssueWrites from linear-issue-writes.mjs.
      'tracker/linear-issue-writes.mjs',
      'tracker/linear-operations.mjs',
      'tracker/linear-planned-query.mjs',
      'tracker/linear-rank-facts.mjs',
      'tracker/linear-routed.mjs',
      'tracker/linear-settle-reads.mjs',
      'tracker/linear-team-binding.mjs',
      'tracker/linear-team-scan.mjs',
      'tracker/linear-team-scope.mjs',
      'tracker/linear-teams-preflight.mjs',
      'tracker/linear-teams.mjs',
      'tracker/linear.mjs',
      'tracker/list-stage.mjs',
      'tracker/operation-runner.mjs',
      // tracker/outcome.mjs (BOS-1282) is imported by linear-gate-lib.mjs, which this core already
      // vendors. An installed tree carrying the gate without it is an import that cannot RESOLVE.
      'tracker/outcome.mjs',
      'tracker/plan-candidates.mjs',
      'tracker/preflight.mjs',
      'tracker/premise-states.mjs',
      'tracker/read-description.mjs',
      'tracker/read-issue.mjs',
      'tracker/reference-forms.mjs',
      'tracker/issue-snapshot.mjs',
      'tracker/linear-issue-snapshot.mjs',
      'tracker/settle-read.mjs',
      'tracker/settle-verbs.mjs',
      'tracker/use-team.mjs',
      'tracker/write-description.mjs',
      'verify/verify-contract.mjs',
      // verify-area-ids.mjs is the one area id verify-describe.mjs exempts from a breaking ask.
      'verify/verify-area-ids.mjs',
      'verify/verify-describe.mjs',
      // verify-describe-blocks.mjs validates the typed facts verify-describe.mjs accepts.
      'verify/verify-describe-blocks.mjs',
      // skill-extensions.mjs parses the verify leg keys (timeout, writes) through it.
      'verify/verify-leg-marker.mjs',
      'verify/verify-proof.mjs',
      'verify/verify-review-policy.mjs',
      // skill-extensions.mjs imports the proof-publish marker parser and result validator.
      'verify/verify-publish-hook.mjs',
      // skill-extensions.mjs imports the proof-section marker parser.
      'verify/verify-proof-sections.mjs',
    ].sort(),
  )
  for (const core of [
    'boss-build',
    'boss-repair',
    'boss-finalize',
    'boss-verify',
    'boss-review',
    'boss-epic',
    'boss-release',
    'boss-retro',
  ]) {
    assert.ok(VENDORED_FILES[core].includes('skill-pin.mjs'), `${core} must vendor skill-pin.mjs`)
  }
  assert.ok(VENDORED_FILES['boss-plan'].includes('bs-run-sentinel.mjs'))
  // Asserted BY NAME: every core that vendors skill-config.mjs must vendor its selection.mjs import,
  // and boss-plan ships its own canonical cron gate (BOS-1378) as boss-build does.
  for (const [core, files] of Object.entries(VENDORED_FILES)) {
    if (files.includes('skill-config.mjs')) {
      assert.ok(
        files.includes('skill-config-validate.generated.mjs'),
        `${core} must vendor skill-config-validate.generated.mjs beside skill-config.mjs`,
      )
      assert.ok(
        files.includes('verify/verify-review-policy.mjs'),
        `${core} must vendor the review policy imported by skill-config.mjs`,
      )
      assert.ok(
        files.includes('selection.mjs'),
        `${core} must vendor selection.mjs beside skill-config.mjs`,
      )
      assert.ok(
        files.includes('ci/required-checks.mjs'),
        `${core} must vendor the ci.required parser imported by skill-config.mjs`,
      )
      assert.ok(
        files.includes('label-identity.mjs'),
        `${core} must vendor label-identity.mjs beside skill-config.mjs`,
      )
      assert.ok(
        files.includes('second-model-order.mjs'),
        `${core} must vendor second-model-order.mjs beside skill-config.mjs`,
      )
      assert.ok(
        files.includes('tracker/detect-tracker.mjs'),
        `${core} must vendor tracker/detect-tracker.mjs beside skill-config.mjs`,
      )
    }
  }
  assert.ok(VENDORED_FILES['boss-plan'].includes('plan/plan-label-merge.mjs'))
  assert.ok(VENDORED_FILES['boss-plan'].includes('cron-gates/boss-plan.mjs'))
  // Every core that ships a built-in notes extension must ship the helper it runs.
  for (const core of ['boss-build', 'boss-epic', 'boss-plan', 'boss-repair']) {
    assert.ok(
      VENDORED_FILES[core].includes('bs-record-notes.mjs'),
      `${core} must vendor bs-record-notes.mjs`,
    )
  }
  // Mechanical trigger recording ships beside its sibling imports in every consuming core.
  for (const core of ['boss-plan', 'boss-build', 'boss-repair', 'boss-epic']) {
    for (const helper of ['notes-record.mjs', 'bs-record-notes.mjs', 'boss-binary.mjs']) {
      assert.ok(VENDORED_FILES[core].includes(helper), `${core} must vendor ${helper}`)
    }
  }
  // Asserted BY NAME, not by count: the planning core's finalize phase invokes the write-back
  // verification by path, so an installed tree without it is a gate that cannot RUN rather than a
  // gate that fails, and a count assertion would stay green while the wrong helper was listed.
  assert.ok(VENDORED_FILES['boss-plan'].includes('plan/plan-writeback-verify.mjs'))
  assert.ok(VENDORED_FILES['boss-build'].includes('worktree-lock.sh'))
  // Asserted BY NAME for each consuming core: linear-gate-lib.mjs imports tracker/outcome.mjs, so
  // a core vendoring the gate without it ships an import that cannot resolve — a helper the
  // installed toolbox fails to LOAD, which degrades silently. That is the failure class BOS-1282
  // removes, so it must not be reintroduced by the vendoring of its own fix.
  for (const core of ['boss-plan', 'boss-build', 'boss-epic']) {
    assert.ok(
      VENDORED_FILES[core].includes('linear-gate-lib.mjs') &&
        VENDORED_FILES[core].includes('tracker/outcome.mjs'),
      `${core} must vendor tracker/outcome.mjs beside linear-gate-lib.mjs`,
    )
  }
  // Asserted BY NAME for each consuming core: pr-check-state.mjs is the single agent-callable
  // check-state verdict the routed skill bodies invoke by path, so an installed tree without it is
  // a rule that cannot RUN rather than a rule that disagrees.
  for (const core of ['boss-repair', 'boss-build', 'boss-epic', 'boss-finalize']) {
    assert.ok(
      VENDORED_FILES[core].includes('pr-check-state.mjs'),
      `${core} must vendor pr-check-state.mjs`,
    )
  }
  assert.ok(
    VENDORED_FILES['boss-finalize'].includes('finalize/draft-guard.mjs'),
    'boss-finalize must vendor finalize/draft-guard.mjs',
  )
  // Asserted BY NAME for each consuming core: commit-status.mjs posts and reads the boss/build
  // receipt (BOS-1385), and both bodies invoke it by path from their own installed toolbox.
  for (const core of ['boss-build', 'boss-repair']) {
    assert.ok(
      VENDORED_FILES[core].includes('commit-status.mjs'),
      `${core} must vendor commit-status.mjs`,
    )
  }
  // commit-status.mjs imports ready-gate.mjs, so every core shipping the one ships the other.
  const receiptCores = Object.keys(VENDORED_FILES).filter((core) =>
    VENDORED_FILES[core].includes('commit-status.mjs'),
  )
  assert.ok(receiptCores.length >= 2, receiptCores.join(', '))
  for (const core of receiptCores) {
    assert.ok(
      VENDORED_FILES[core].includes('build/ready-gate.mjs'),
      `${core} must vendor ready-gate.mjs beside commit-status.mjs`,
    )
  }
  // Asserted BY NAME for each consuming core: ci-wait.mjs is the bounded fallback CI wait the
  // routed skill bodies run by path, and it imports pr-check-state.mjs, so both must ship together.
  for (const core of ['boss-build', 'boss-repair']) {
    assert.ok(
      VENDORED_FILES[core].includes('ci-wait.mjs') &&
        VENDORED_FILES[core].includes('pr-check-state.mjs'),
      `${core} must vendor ci-wait.mjs beside pr-check-state.mjs`,
    )
  }
  // Asserted BY NAME for each consuming core, and exclusively: ci-watch.mjs is the verdict the
  // terminal/exit gate reads before a run may stop observing a PR. An installed tree without it is
  // a gate that cannot RUN rather than one that decides wrongly — which is the exact shape of the
  // bug it exists to close, since arming was previously prose nothing ever checked. It stays out of
  // the cores that never arm a watch, so none of them grows a gate it has no wait to guard.
  for (const core of ['boss-build', 'boss-repair', 'boss-epic']) {
    assert.ok(
      VENDORED_FILES[core].includes('callback/ci-watch.mjs'),
      `${core} must vendor callback/ci-watch.mjs`,
    )
  }
  // Asserted BY NAME, and only for boss-epic: the epic driver is that core's lifecycle authority
  // and nothing else invokes it, so it stays out of every other core rather than being carried as
  // dead payload. Its whole import closure must ship with it or the vendored copy cannot resolve.
  assert.ok(VENDORED_FILES['boss-epic'].includes('epic/epic-driver.mjs'))
  for (const dependency of [
    'epic/dag-scheduler.mjs',
    'epic/bs-epic-lib.mjs',
    'callback/boss.mjs',
    'main-module.mjs',
  ]) {
    assert.ok(
      VENDORED_FILES['boss-epic'].includes(dependency),
      `boss-epic must vendor ${dependency} — epic-driver.mjs imports it`,
    )
  }
  for (const core of ['boss-build', 'boss-plan', 'boss-repair', 'boss-finalize']) {
    assert.ok(
      !VENDORED_FILES[core].includes('epic/epic-driver.mjs'),
      `${core} has no epic lifecycle to drive and must not carry epic-driver.mjs`,
    )
  }
  for (const [skill, files] of Object.entries(VENDORED_FILES)) {
    if (['boss-build', 'boss-repair', 'boss-epic'].includes(skill)) continue
    assert.ok(
      !files.includes('callback/ci-watch.mjs'),
      `${skill} must not vendor callback/ci-watch.mjs`,
    )
  }
  // Asserted BY NAME for boss-verify: the verify stage's entry points — the gate verbs, the leg hold,
  // sweep/router, and the dispatching cron gate — are invoked by path from its installed toolbox
  // (the cron job runs the gate from there), so a tree missing one is a stage that cannot RUN.
  for (const entry of [
    'verify/verify-gate.mjs',
    'verify/verify-route.mjs',
    'verify/verify-extension-leg.mjs',
    'cron-gates/boss-verify.mjs',
  ]) {
    assert.ok(VENDORED_FILES['boss-verify'].includes(entry), `boss-verify must vendor ${entry}`)
  }
})

test('expandImportClosure follows relative ESM imports transitively and terminates cycles', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-closure-'))
  try {
    mkdirSync(join(root, 'nested'))
    writeFileSync(
      join(root, 'root.mjs'),
      `
      import {
        value,
      } from './nested/static.mjs'
      import './effect.mjs'
      const dynamic = import('./dynamic.mjs')
      import fs from 'node:fs'
    `,
    )
    writeFileSync(join(root, 'nested/static.mjs'), "export { value } from '../leaf.mjs'\n")
    writeFileSync(join(root, 'effect.mjs'), "import './leaf.mjs'\n")
    writeFileSync(join(root, 'dynamic.mjs'), "import './root.mjs'\n")
    writeFileSync(join(root, 'leaf.mjs'), 'export const value = 1\n')
    writeFileSync(join(root, 'run.sh'), "node './not-an-import.mjs'\n")
    assert.deepEqual(expandImportClosure(root, ['root.mjs', 'run.sh', 'root.mjs']), [
      'dynamic.mjs',
      'effect.mjs',
      'leaf.mjs',
      'nested/static.mjs',
      'root.mjs',
      'run.sh',
    ])
  } finally {
    rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('directory roots expand sorted files before following their imports', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'vt-directory-closure-'))
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 3 }))
  mkdirSync(join(root, 'steps/nested'), { recursive: true })
  writeFileSync(join(root, 'steps/z.sh'), 'echo z\n')
  writeFileSync(join(root, 'steps/nested/a.mjs'), "import '../../dependency.mjs'\n")
  writeFileSync(join(root, 'steps/data.json'), '{}\n')
  writeFileSync(join(root, 'dependency.mjs'), 'export const value = 1\n')
  assert.deepEqual(expandImportClosure(root, ['steps/', 'steps/z.sh']), [
    'dependency.mjs',
    'steps/data.json',
    'steps/nested/a.mjs',
    'steps/z.sh',
  ])
})

test('expandImportClosure ignores non-specifier text after "from" in string literals', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'vt-from-literal-'))
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 5 }))
  writeFileSync(
    join(root, 'diff.mjs'),
    [
      "import { helper } from './helper.mjs'",
      'export const parse = (line) => {',
      "  if (line.startsWith('rename from ')) return helper(line.slice('rename from '.length))",
      "  if (line.startsWith('rename to ')) return helper(line.slice('rename to '.length))",
      "  return ''",
      '}',
    ].join('\n'),
  )
  writeFileSync(join(root, 'helper.mjs'), 'export const helper = (s) => s\n')
  assert.deepEqual(expandImportClosure(root, ['diff.mjs']), ['diff.mjs', 'helper.mjs'])
})

test('each notes-consuming core vendors the extension helper', () => {
  for (const core of ['boss-build', 'boss-plan', 'boss-epic', 'boss-repair']) {
    assert.ok(VENDORED_FILES[core].includes('skill-extensions.mjs'), core)
  }
})

test('the review-specific helpers route only to their intended consumers (BOS-196, BOS-2804)', () => {
  const consumersByHelper = {
    'review/antigravity-review.mjs': new Set(['boss-review']),
    'review/codex-review.mjs': new Set(['boss-review']),
    'review/claude-review.mjs': new Set(['boss-review']),
    'review/second-model.mjs': new Set(['boss-review']),
    'review/cross-review-lib.mjs': new Set(['boss-review', 'boss-verify']),
  }
  for (const [helper, consumers] of Object.entries(consumersByHelper)) {
    for (const [skill, files] of Object.entries(VENDORED_FILES)) {
      if (consumers.has(skill)) {
        assert.ok(files.includes(helper), `${skill} must vendor ${helper}`)
      } else {
        assert.ok(!files.includes(helper), `${helper} must not leak into ${skill}`)
      }
    }
  }
  assert.ok(
    VENDORED_FILES['boss-verify'].includes('verify/verify-second-judge.mjs'),
    'boss-verify must vendor verify/verify-second-judge.mjs',
  )
  // skill-config.mjs (BOS-192) is NOT review-exclusive: boss-review vendors it as a
  // transitive dep of cross-review-lib.mjs, boss-build vendors it as a direct
  // dep of the Step 4 plan-contract check (validatePlanDescription, BOS-204), and every
  // core that runs a post-terminal notes phase vendors it for notesSampleRate (BOS-1099)
  // — boss-repair included, which reads the knob to take its per-run sampling roll — and
  // boss-verify imports it directly from verify-gate.mjs for the tracker role names, the verify
  // selection query and the always-human paths; boss-finalize ships it with ci-wait.mjs, which
  // reads `ci.required`. It must still not leak into any skill that consumes none of those.
  const skillConfigConsumers = new Set([
    'boss-retro',
    'boss-review',
    'boss-build',
    'boss-epic',
    'boss-finalize',
    'boss-plan',
    'boss-repair',
    'boss-verify',
  ])
  for (const [skill, files] of Object.entries(VENDORED_FILES)) {
    if (skillConfigConsumers.has(skill)) {
      assert.ok(files.includes('skill-config.mjs'), `${skill} must vendor skill-config.mjs`)
      assert.ok(
        files.includes('second-model-order.mjs'),
        `${skill} must vendor second-model-order.mjs alongside skill-config.mjs`,
      )
    } else {
      assert.ok(!files.includes('skill-config.mjs'), `skill-config.mjs must not leak into ${skill}`)
      assert.ok(
        !files.includes('second-model-order.mjs'),
        `second-model-order.mjs must not leak into ${skill}`,
      )
    }
  }
  // All load-bearing review helpers are present in boss-review's toolbox, and boss-build reads
  // every review's verdict through the same contract helper.
  assert.ok(
    VENDORED_FILES['boss-build'].includes('review-verdict.mjs'),
    'boss-build reads verdicts',
  )
  for (const helper of [
    'review-verdict.mjs',
    'skill-config.mjs',
    ...Object.keys(consumersByHelper),
  ]) {
    assert.ok(VENDORED_FILES['boss-review'].includes(helper), `boss-review missing ${helper}`)
  }
})

test('shipped Codex review helpers fail closed without Tier A read confinement', async () => {
  const copies = [
    'lib/bossalib/contract/plugin/skillpayload/skills/boss-review/toolbox/review/codex-review.mjs',
  ]
  for (const copy of copies) {
    const { buildCodexArgs } = await import(pathToFileURL(join(REPO_ROOT, copy)).href)
    const args = buildCodexArgs({
      base: 'abc',
      head: 'def',
      repo: '/tmp/reviewed-checkout',
      falsificationReference: '/opt/skills/boss-review/references/falsification.md',
      tierAProbeRoot: '/Users/tester/.cache/boss-review/tier-a-private',
    })
    const sandboxIndex = args.indexOf('-s')
    const workspaceIndex = args.indexOf('-C')
    assert.equal(args[sandboxIndex + 1], 'read-only', `${copy} must disable Tier A`)
    assert.equal(args[workspaceIndex + 1], '/tmp/reviewed-checkout')
    assert.ok(!args.includes('--skip-git-repo-check'))
    assert.ok(!args.some((arg) => arg.startsWith('sandbox_workspace_write.')))
  }
})

// Every distinct filename any VENDOR_MAP skill needs — the engine reads each
// canonical source, so all must exist for a full run.
const ALL_SOURCES = [...new Set(Object.values(VENDORED_FILES).flat())]

test('vendorToolbox copies bytes and --check detects drift', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-'))
  const sourceRoot = join(root, 'skills-toolbox')
  const skillsRoot = join(root, 'skills')
  mkdirSync(sourceRoot, { recursive: true })
  for (const file of ALL_SOURCES) {
    mkdirSync(dirname(join(sourceRoot, file)), { recursive: true })
    writeFileSync(join(sourceRoot, file), `export const x = '${file}'\n`)
  }
  writeFileSync(join(sourceRoot, 'bs-run-sentinel.mjs'), 'export const x = 1\n')
  const write = vendorToolbox({ sourceRoot, skillsRoot, check: false })
  assert.equal(write.changed, true)
  const copied = readFileSync(
    join(skillsRoot, 'boss-plan', 'toolbox', 'bs-run-sentinel.mjs'),
    'utf8',
  )
  assert.equal(copied, 'export const x = 1\n')
  const clean = vendorToolbox({ sourceRoot, skillsRoot, check: true })
  assert.equal(clean.changed, false)
  writeFileSync(join(skillsRoot, 'boss-plan', 'toolbox', 'bs-run-sentinel.mjs'), 'tampered\n')
  const drift = vendorToolbox({ sourceRoot, skillsRoot, check: true })
  assert.equal(drift.changed, true)
  assert.ok(drift.differences.length > 0)

  // A moved helper must disappear from the generated tree, including nested copies.
  const obsolete = join(skillsRoot, 'boss-plan', 'toolbox', 'obsolete', 'old.mjs')
  mkdirSync(dirname(obsolete), { recursive: true })
  writeFileSync(obsolete, 'export const retired = true\n')
  const extra = vendorToolbox({ sourceRoot, skillsRoot, check: true })
  assert.ok(extra.differences.includes('unexpected: boss-plan/toolbox/obsolete/old.mjs'))
  assert.ok(existsSync(obsolete), '--check must remain read-only')
  vendorToolbox({ sourceRoot, skillsRoot, check: false })
  assert.equal(existsSync(obsolete), false)
  assert.equal(vendorToolbox({ sourceRoot, skillsRoot, check: true }).changed, false)
  rmSync(root, { recursive: true, force: true })
})

test('vendorToolbox keeps CI media entry points beside every proof renderer', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'vt-media-'))
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 3 }))
  const sourceRoot = join(root, 'skills-toolbox')
  const skillsRoot = join(root, 'skills')
  for (const file of ALL_SOURCES) {
    mkdirSync(dirname(join(sourceRoot, file)), { recursive: true })
    writeFileSync(join(sourceRoot, file), '')
  }
  const extension = 'extensions/boss-verify-ci-media'
  const canonical = join(skillsRoot, 'boss-verify', extension)
  mkdirSync(canonical, { recursive: true })
  writeFileSync(join(canonical, 'EXTENSION.md'), 'fixture marker\n')
  writeFileSync(join(canonical, 'media.mjs'), 'export const media = true\n')
  vendorToolbox({ sourceRoot, skillsRoot, check: false })
  assert.equal(vendorToolbox({ sourceRoot, skillsRoot, check: true }).changed, false)
  for (const core of ['boss-build', 'boss-repair', 'boss-retro']) {
    const entry = join(skillsRoot, core, extension, 'media.mjs')
    assert.equal(readFileSync(entry, 'utf8'), 'export const media = true\n')
    writeFileSync(entry, 'tampered\n')
    assert.equal(vendorToolbox({ sourceRoot, skillsRoot, check: true }).changed, true)
    assert.equal(readFileSync(entry, 'utf8'), 'tampered\n')
    vendorToolbox({ sourceRoot, skillsRoot, check: false })
    assert.equal(readFileSync(entry, 'utf8'), 'export const media = true\n')
  }
})

test('vendorToolbox copies directory roots, detects drift and prunes retired source files', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'vt-directory-'))
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 3 }))
  const sourceRoot = join(root, 'skills-toolbox')
  const skillsRoot = join(root, 'skills')
  for (const file of ALL_SOURCES) {
    mkdirSync(dirname(join(sourceRoot, file)), { recursive: true })
    writeFileSync(join(sourceRoot, file), '')
  }
  const step = 'plan/run-steps/fixture.sh'
  const nested = 'plan/run-steps/nested/fixture.json'
  mkdirSync(dirname(join(sourceRoot, nested)), { recursive: true })
  writeFileSync(join(sourceRoot, step), 'echo fixture\n')
  chmodSync(join(sourceRoot, step), 0o755)
  writeFileSync(join(sourceRoot, nested), '{}\n')
  const options = { sourceRoot, skillsRoot }
  vendorToolbox({ ...options, check: false })
  const toolbox = join(skillsRoot, 'boss-plan/toolbox')
  assert.equal(readFileSync(join(toolbox, step), 'utf8'), 'echo fixture\n')
  assert.equal(statSync(join(toolbox, step)).mode & 0o777, 0o755)
  assert.equal(readFileSync(join(toolbox, nested), 'utf8'), '{}\n')
  assert.equal(vendorToolbox({ ...options, check: true }).changed, false)

  rmSync(join(toolbox, step))
  const extra = 'plan/run-steps/unexpected.sh'
  writeFileSync(join(toolbox, extra), 'extra\n')
  const drift = vendorToolbox({ ...options, check: true })
  assert.ok(drift.differences.includes(`missing: boss-plan/toolbox/${step}`))
  assert.ok(drift.differences.includes(`unexpected: boss-plan/toolbox/${extra}`))
  assert.equal(existsSync(join(toolbox, step)), false)
  assert.equal(existsSync(join(toolbox, extra)), true)
  vendorToolbox({ ...options, check: false })
  assert.equal(existsSync(join(toolbox, extra)), false)

  rmSync(join(sourceRoot, nested))
  assert.ok(
    vendorToolbox({ ...options, check: true }).differences.includes(
      `unexpected: boss-plan/toolbox/${nested}`,
    ),
  )
  vendorToolbox({ ...options, check: false })
  assert.equal(existsSync(join(toolbox, nested)), false)
  assert.equal(vendorToolbox({ ...options, check: true }).changed, false)
})

test('vendorToolbox picks up a root dependency’s new transitive import without a map edit', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-imports-'))
  const sourceRoot = join(root, 'skills-toolbox')
  const skillsRoot = join(root, 'skills')
  try {
    mkdirSync(sourceRoot, { recursive: true })
    for (const file of ALL_SOURCES) {
      mkdirSync(dirname(join(sourceRoot, file)), { recursive: true })
      writeFileSync(join(sourceRoot, file), '')
    }
    const rootsBefore = structuredClone(VENDOR_MAP)
    writeFileSync(
      join(sourceRoot, 'bs-run-sentinel.mjs'),
      "export { value } from './dependency.mjs'\n",
    )
    writeFileSync(join(sourceRoot, 'dependency.mjs'), 'export const value = 1\n')
    vendorToolbox({ sourceRoot, skillsRoot, check: false })
    const toolbox = join(skillsRoot, 'bs-sweep-debt', 'toolbox')
    assert.equal(readFileSync(join(toolbox, 'dependency.mjs'), 'utf8'), 'export const value = 1\n')

    writeFileSync(join(sourceRoot, 'dependency.mjs'), "export { value } from './new-leaf.mjs'\n")
    writeFileSync(join(sourceRoot, 'new-leaf.mjs'), 'export const value = 2\n')
    assert.equal(vendorToolbox({ sourceRoot, skillsRoot, check: true }).changed, true)
    vendorToolbox({ sourceRoot, skillsRoot, check: false })
    assert.equal(readFileSync(join(toolbox, 'new-leaf.mjs'), 'utf8'), 'export const value = 2\n')
    assert.equal(vendorToolbox({ sourceRoot, skillsRoot, check: true }).changed, false)
    assert.deepEqual(VENDOR_MAP, rootsBefore)
  } finally {
    rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('vendorToolbox --check skips when the skills root is stripped', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-'))
  const sourceRoot = join(root, 'skills-toolbox')
  const skillsRoot = join(root, 'skills') // deliberately never created (mirror strips .claude)
  mkdirSync(sourceRoot, { recursive: true })
  for (const file of ALL_SOURCES) {
    mkdirSync(dirname(join(sourceRoot, file)), { recursive: true })
    writeFileSync(join(sourceRoot, file), `export const x = '${file}'\n`)
  }
  const res = vendorToolbox({ sourceRoot, skillsRoot, check: true })
  assert.equal(res.skipped, true)
  assert.equal(res.changed, false)
  assert.deepEqual(res.differences, [])
  rmSync(root, { recursive: true, force: true })
})

test('vendorToolbox preserves and --check detects executable-mode drift', () => {
  const root = mkdtempSync(join(tmpdir(), 'vt-'))
  const sourceRoot = join(root, 'skills-toolbox')
  const skillsRoot = join(root, 'skills')
  mkdirSync(sourceRoot, { recursive: true })
  for (const file of ALL_SOURCES) {
    mkdirSync(dirname(join(sourceRoot, file)), { recursive: true })
    writeFileSync(join(sourceRoot, file), `export const x = '${file}'\n`)
  }
  // worktree-lock.sh is invoked directly, so it ships +x; vendoring must preserve that bit.
  chmodSync(join(sourceRoot, 'worktree-lock.sh'), 0o755)
  vendorToolbox({ sourceRoot, skillsRoot, check: false })
  const dest = join(skillsRoot, 'boss-build', 'toolbox', 'worktree-lock.sh')
  assert.equal(statSync(dest).mode & 0o777, 0o755)
  const clean = vendorToolbox({ sourceRoot, skillsRoot, check: true })
  assert.equal(clean.changed, false)

  // Content stays byte-identical, only the executable bit is lost.
  chmodSync(dest, 0o644)
  const drift = vendorToolbox({ sourceRoot, skillsRoot, check: true })
  assert.equal(drift.changed, true)
  assert.ok(drift.differences.some((d) => d.startsWith('mode mismatch')))
  rmSync(root, { recursive: true, force: true })
})

test('boss-retro vendors its mechanical entry points and gate', () => {
  for (const file of [
    'retro/retro-run.mjs',
    'retro/retro-notes.mjs',
    'retro/retro-write.mjs',
    'retro/retro-ladder.mjs',
    'retro/retro-signals.mjs',
    'retro/guidance-audit.mjs',
    'cron-gates/boss-retro.mjs',
  ])
    assert.ok(VENDORED_FILES['boss-retro'].includes(file))
})
