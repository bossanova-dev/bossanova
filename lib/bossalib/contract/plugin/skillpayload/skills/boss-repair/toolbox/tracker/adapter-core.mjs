// skills-toolbox/tracker/adapter-core.mjs
// The tracker-AGNOSTIC half of the tracker-adapter seam: the contract every
// adapter conforms to (typedefs, capability/operation manifests, state roles,
// assertConforms) plus the registry-parameterized resolver. Zero imports —
// node builtins only, and not even those.
//
// Why this is its own module. The sibling `adapter.mjs` binds this contract to
// the Linear reference implementation, and that binding is a STATIC import: it
// pulls tracker/linear.mjs and its transitive helpers (linear-gate-lib,
// linear-deps-lib, linear-claim, bs-epic-lib, dag-scheduler, skill-config) into
// the import closure. A consumer that wants only the contract — to vendor the
// interface, to write a non-Linear adapter, to read the manifests in a lint gate —
// cannot take `adapter.mjs` without also taking every one of those. Splitting the
// contract out makes the interface independently vendorable, which is what the
// header of `adapter.mjs` always claimed ("so a future tracker (GitHub Issues,
// Jira, ...) can slot in behind resolveTrackerAdapter") but the static import
// defeated. Its own test asserts this file's transitive closure is exactly
// itself; keep it import-free.
//
// It also breaks a genuine cycle: tracker/linear.mjs needs TRACKER_STATE_ROLES,
// and importing it from `adapter.mjs` made adapter -> linear -> adapter circular.
// linear.mjs reads it from here instead.
//
// A TrackerAdapter has two kinds of member:
//   - executable methods for the capabilities the skills already own in code
//     (gates, dependency reading, claim resolution, ticket normalization); and
//   - operationMap, a declarative description of the agent-driven capabilities
//     the skills perform through MCP tools or toolbox command helpers (select/list, move
//     state, read/write/update comments, read/merge labels, set
//     priority/estimate, append dependency edge) — the single source of truth
//     later extraction tickets consume.
// A command operation names a toolbox-relative .mjs helper, its verb and fixed argv.
// Logical arguments arrive as one JSON object in a file passed through --args-file.
// Helpers exit 0 and print exactly one JSON value on stdout; any other exit is a
// failure with a stderr diagnostic; explicit indeterminate provenance must survive on its last line. Each operation declares either tool or command.
//
// updateComment — {id, body} — updates an EXISTING comment in place
// (as opposed to writeComment, which always creates a new one). Together with
// readComments + writeComment this is exactly the three-op surface the
// single-comment progress protocol (boss-epic: one comment, edited in place,
// with a hidden marker as the resume anchor) needs — the whole protocol must
// be expressible entirely through the adapter, with no raw GraphQL in
// drivers. CLI-based vendored adapters expose it as
// `update-comment --id <commentId> --body-file <path>` (GraphQL
// `commentUpdate` for Linear-backed CLIs). This requires readComments to
// surface each comment's **id**, not just its body/createdAt — without the
// id, updateComment has nothing to target and the protocol falls back to
// create-only (unbounded duplicate comments).
//
// `commentId` is this capability's logical argument name at the adapter-contract
// layer; each adapter maps it onto its own tracker's comment-id argument name when
// it actually invokes the operation — the reference Linear implementation
// (linear.mjs) and the CLI descriptor (cli.mjs) both pass it through as `id`. Both
// names are correct at their own layer: `commentId` here, `id` one layer down.
//
// states — the OPTIONAL capability by which an adapter that already knows its own
// tracker's workflow-state names becomes the PRIMARY authority for them, so a repo
// wired through a vendored adapter never has to restate them in
// `.boss-skills.json`. It is deliberately NOT in TRACKER_CAPABILITIES: assertConforms
// requires every entry there, so listing it would break conforming adapters that
// legitimately omit it. Consumers resolve adapter-first with the config as fallback
// (see resolveStateRole in the skills toolbox) and fail closed only when NEITHER
// source yields a name.
//
// **MUST-populate rule for adapters WITHOUT `states`:** an adapter that omits the
// capability shifts the whole burden onto configuration —
// `trackerConfig.<tracker>.states` becomes REQUIRED for every repo using it, because
// the fallback is then the only source and an empty one BLOCKs the caller.
//
// selectPlanned — the OPTIONAL executable, query-backed candidate read. The
// `operationMap.selectPlanned` DESCRIPTOR stays required: it names an MCP tool that cannot
// express include/exclude selection, so it is the path only for a run with no selection in
// effect (no `trackerConfig.<tracker>.selection` block and no selection flags). A repo that narrows must select through this
// capability (the tracker CLI's `list-planned` verb), and a run whose adapter omits it stops
// rather than falling back to the unfiltered descriptor — that fallback would hand the worker a
// strict superset of what the narrowed gate saw.

/**
 * @typedef {Object} TrackerAdapter
 * @property {string} tracker           Stable adapter id (e.g. "linear").
 * @property {boolean} [planClaimSelection] Whether selectPlanned accepts planClaims and returns planClaimComments on each row and on its `parent` (null there when the tracker cannot claim that parent), whose `labels.nodes` it also returns.
 * @property {readonly string[]} [referenceRewrites] Description transform ids for bare references the tracker rewrites; absence means no reference filtering.
 * @property {(opts: SelectionQuery | LegacyGateQuery) => Promise<boolean>} hasWork
 *           Existence gate: does at least one matching issue exist? (select capability)
 *           The selection shape (`stageSelectionQuery`) is resolved, rendered and sent as one
 *           filter; an unresolvable user/label/project throws. The legacy shape is kept for
 *           callers that never adopted selection: `label` is a display name or an array matched as
 *           a DISJUNCTION, and the identity selectors contribute no clause when unset. Mixing the
 *           two shapes throws. Linear selection queries default to `trackerConfig.linear.team`
 *           when configured, taking precedence over a passed query team.
 * @property {(opts: SelectionQuery | LegacyGateQuery, options?: {prLookup?: Function, inReviewState?: string, confirmSoftCleared?: (id: string) => Promise<boolean> | boolean}) => Promise<boolean>} hasUnblockedWork
 *           Existence gate restricted to issues with no uncleared blocker. Same argument shapes
 *           as `hasWork`; optional PR lookup supplies merge facts for build selection, and soft
 *           clearance of review-clearable blockers requires `confirmSoftCleared` to return true.
 * @property {(ids: string[], options?: {mode?: string}) => Promise<{id: string, description?: string, blockers: object[]}[]>} [readBlockers]
 *           OPTIONAL hydrated blockers with state and attachments for each requested id.
 * @property {(issue: object) => object[]} readDependencies
 *           Blocker issues of a raw tracker issue payload. (read dependency edges)
 * @property {(issue: object) => boolean} isUnblocked
 *           True iff every blocker of the issue is in a cleared state.
 * @property {(issue: object) => 'blocked' | 'unblocked' | 'unknown'} [blockerVerdict]
 *           OPTIONAL list-candidate blocker verdict. Missing relation data returns unknown.
 * @property {string[]} [claimScopes] Optional supported claim scopes; absence means build only.
 * @property {(token: string, sessionId?: string | null, options?: {scope?: string}) => string} formatClaimComment
 *           The claim-comment body for a run token. (claim capability)
 * @property {(comments: object[], myToken: string, options?: object) => boolean | null} resolveClaim
 *           Did myToken win the claim over these comments? Null means no claim survived
 *           forfeiture. Implementations may use the optional third argument to forfeit claims whose
 *           owners are provably inactive.
 * @property {(issue: object) => object} normalizeTicket
 *           Flatten a raw tracker issue into the shared ticket shape.
 * @property {Record<string, TrackerOperation>} operationMap
 *           Declarative map of agent-driven capability -> tracker operation.
 *           Must include every key in REQUIRED_TRACKER_OPERATIONS (readComments,
 *           writeComment, updateComment, ...) — see assertConforms.
 * @property {(opts: SelectionQuery & {limit?: number, team?: string}) => Promise<object[]>} [selectPlanned]
 *           OPTIONAL (OPTIONAL_TRACKER_CAPABILITIES). The executable candidate read behind the
 *           `operationMap.selectPlanned` descriptor, able to express every filter the gates apply.
 *           Resolves to the matching issues with the fields the worker ranks and walks on
 *           (identifier, title, priority, estimate, createdAt, state, label names, and attachments
 *           as a plain array). Must fail closed — throw — rather than widen: a missing state or
 *           team, or a payload it cannot read, is never answered with a broader or empty list.
 * @property {(query: SelectionQuery) => Promise<object>} [resolveSelection]
 *           OPTIONAL (OPTIONAL_TRACKER_CAPABILITIES). The query's selection with every user,
 *           label and project resolved to the tracker's ids / canonical names, for an in-memory
 *           `matchIssue` over issues the caller already fetched. Throws naming any unresolved ref.
 * @property {(issueId: string) => Promise<{id: string, identifier: string, comments: {id: string, body: string, createdAt: string}[]}>} [readClaimComments]
 * @property {(issueId: string) => Promise<{id: string, identifier: string, state: {name: string, type: string}}>} [readIssueState]
 * @property {(issueId: string) => Promise<{id: string, identifier: string, description: string, descriptionUpdatedAt?: string|null}>} [readDescription]
 * @property {(query: {ids: string[], maxNodes?: number}) => Promise<{seeds: string[], maxNodes: number, complete: boolean, nodes: object[]}>} [readBlockerGraph]
 * @property {(issueId: string) => Promise<Record<string, any>>} [readIssueSnapshot]
 *           OPTIONAL (OPTIONAL_TRACKER_CAPABILITIES). The executable read of an issue's STORED
 *           description, accepting a UUID or a human identifier. Resolves to the resolved issue's
 *           `id` and `identifier` plus the description exactly as stored — no trailing newline
 *           added or stripped, `''` for an empty one. Optional `descriptionUpdatedAt` is the ISO
 *           time of the latest description edit the tracker itself logged, never a
 *           caller-settable time such as the issue's creation; `null` or absent when the
 *           tracker logged none (never a throw). Must fail closed — throw — on a blank id, a
 *           missing issue, a description it cannot read as a string, or a missing credential,
 *           never answer with bytes it did not read. A missing credential's error carries
 *           `code: TRACKER_CREDENTIALS_MISSING`.
 * @property {(query: {states: string[], ids?: string[], limit?: number}) => Promise<object[]>} [selectCandidates]
 *           OPTIONAL full dependency candidates, including explicit ids regardless of state.
 *           Returns id, identifier, title, priority, createdAt, description, stateName,
 *           stateType, parentId (identifier or null), labels (string[]), and source ('state' or 'id').
 *           Paginates the state selection; unreadable or incomplete results must throw.
 * @property {() => Record<string, string|null>} [states]
 *           OPTIONAL (OPTIONAL_TRACKER_CAPABILITIES). Synchronous — every caller on
 *           this path is. Returns a plain object mapping every role in
 *           TRACKER_STATE_ROLES to its resolved non-empty state name, or null when
 *           the adapter cannot resolve that role; extra roles beyond that set are
 *           allowed. Must never throw: an adapter that cannot read its own source
 *           returns all-null so the caller falls back to configuration.
 * @property {(query: {markerPrefix: string, updatedAfter?: string, maxPages?: number})
 *           => Promise<{identifier: string, title: string, description: string, createdAt: string|null, resolution: "done"|"canceled"|null, resolvedAt: string|null}[]>} [selectMarked]
 *           OPTIONAL executable read of complete descriptions containing the marker prefix,
 *           including archived issues. Pagination must finish or throw; callers match exact
 *           marker lines locally, never using truncated MCP list descriptions.
 * @property {(writes: {issueId: string, addBlockedBy?: string[], addLabels?: string[],
 *           removeLabels?: string[], comment?: string, mentionCreator?: boolean, marker?: string,
 *           stateName?: string})
 *           => Promise<{ok: boolean, applied: object[], outcome: 'ok'|'failed'|'indeterminate',
 *           issue?: {id: string, identifier: string, labels: string[], assigneeId?: string|null,
 *           creatorId?: string|null, projectId?: string|null},
 *           reason?: string, permanent?: true}>} [applyIssueWrites]
 *           OPTIONAL (OPTIONAL_TRACKER_CAPABILITIES). Applies append-only blocking relations
 *           (`addBlockedBy` names the blockers; existing edges are skipped), label adds/removes, one comment
 *           (optionally @mentioning the issue's creator) and a state move, resolving every name
 *           before writing anything. A write that may have applied is `indeterminate` and is
 *           never re-sent; a `marker` makes the comment idempotent. A `failed` write that
 *           another attempt would only repeat (a label or state name the tracker does not
 *           have) carries `permanent: true`. `issue` is the issue as read before any write; a
 *           relation id is `null` when empty and absent when the tracker cannot read it.
 * @property {(input: {title: string, description: string, stateName: string, labels?: string[], marker?: string})
 *           => Promise<{ok: boolean, outcome: 'ok'|'failed'|'indeterminate',
 *           issue?: {id: string, identifier: string, url: string}, existing?: true, reason?: string, permanent?: true}>} [applyIssueCreate]
 *           OPTIONAL executable issue creation. Resolves every name before writing and uses a
 *           marker to reuse an existing issue or settle an uncertain write without resending it.
 */

/**
 * @typedef {Object} SelectionQuery  `stageSelectionQuery`'s shape (skill-config.mjs).
 * @property {string} state
 * @property {Record<string, {include: string[], exclude: string[]}>} selection  effective, unresolved
 * @property {string[]} requireLabels  stage labels the core ANDs in
 * @property {string[]} excludeLabels  labels the core always excludes (needs-human)
 */

/**
 * @typedef {Object} LegacyGateQuery
 * @property {string} state
 * @property {string|string[]} [label]
 * @property {string} [assignee]
 * @property {string} [creator]
 * @property {string} [assigneeOrCreator]
 */

/**
 * @typedef {Object} TrackerOperation
 * Exactly one of `tool` or `command` must be declared. A command helper receives logical
 * arguments as one JSON object in the file passed through `--args-file <path>`, after its verb
 * and fixed args. Its contract: exit 0 and print exactly one JSON value on stdout; any other
 * exit is a failure with a stderr diagnostic; explicit indeterminate provenance must survive on its last line.
 * @property {string} [tool] MCP tool name the agent invokes for this capability.
 * @property {{helper: string, verb: string, args?: string[]}} [command]
 *           Toolbox-relative POSIX `.mjs` helper path (no absolute path, empty or `..` segment,
 *           or backslash), a non-empty verb, and optional non-empty fixed argv strings.
 * @property {string} summary  One line describing the argument/response shape.
 *           updateComment's summary describes {id, body} updating an
 *           existing comment in place (never creating a new one).
 *           writeDescription's summary describes {id, description} replacing an
 *           issue's whole description, and names the argument key the descriptor
 *           emitter puts the file's bytes under.
 */

export const TRACKER_CAPABILITIES = [
  'hasWork',
  'hasUnblockedWork',
  'readDependencies',
  'isUnblocked',
  'formatClaimComment',
  'resolveClaim',
  'normalizeTicket',
  'operationMap',
]

// Capabilities an adapter MAY expose: `states` (workflow-state names), `selectPlanned`
// (the executable filtered candidate read), `resolveSelection` (selection refs -> ids) and
// `readDescription` and `readIssueSnapshot` (executable issue reads), plus `selectCandidates` (full dependency candidates) and
// `selectMarked` (complete marked descriptions) and `applyIssueWrites` (the verify stage's label/comment/state writes).
// Never fold these into TRACKER_CAPABILITIES —
// assertConforms requires every entry there, so promoting one would fail every
// conforming adapter that legitimately omits it. assertConforms validates the SHAPE
// of an optional capability (including blockerVerdict) when present, and ignores it when absent.
export const OPTIONAL_TRACKER_CAPABILITIES = [
  'readBlockers',
  'states',
  'selectPlanned',
  'blockerVerdict',
  'resolveSelection',
  'readDescription',
  'readIssueSnapshot',
  'readClaimComments',
  'readIssueState',
  'readBlockerGraph',
  'selectMarked',
  'selectCandidates',
  'applyIssueWrites',
  'applyIssueCreate',
]

// Operations an adapter MAY declare, grouped by the callers that need them:
//
//   1. The native plan-attachment operations, which only plan-storage-aware skills use.
//      Keeping them optional preserves unrelated adapters that implement no plan storage.
//   2. extractImages and createLabel, which are left to adapter discretion because that
//      is how every caller already treats them: the single extractImages call site is
//      documented best-effort, and createLabel has no caller at all. Requiring them at
//      LOAD time rejected otherwise-usable adapters over capabilities nothing depends on
//      at CALL time.
//   3. appendRelatedTo, the non-blocking counterpart to appendDependency. It is optional
//      rather than required because a tracker may model only blocking links; a caller
//      that wants a related edge and finds this op absent degrades to a note instead of
//      failing the run, so requiring it would reject adapters over a capability whose
//      absence is already handled at CALL time.
//   4. writeDescription, the file-based description write. It replaces an issue's whole
//      description with bytes read from disk (the already-gated body). It pins WHICH bytes
//      are sent, not that they stay out of the caller's context: an inline-only save re-emits
//      them, so what landed is read back. It is optional because no control flow depends on it
//      yet: a caller that finds it absent falls back to sending the description inline on
//      the existing moveState/setPriorityEstimate save, exactly as every caller does today.
//      Its summary is where the argument shape lives, since TrackerOperation has no
//      argument-shape field — the record must name the description argument key, because
//      the descriptor emitter builds `args` from it and a wrong key writes nothing.
//   5. listTeams, the zero-config team listing (D11). Optional because a tracker may have no team
//      concept or no listing tool; a caller that finds it absent passes no listing to
//      resolveTrackerTeam, which then trusts an explicit --team or self-disables cleanly.
//   6. createIssue, the issue creation write used only by notes consumers.
//   8. patchDescription, optional anchored description deltas; absence falls back to replace.
//   7. listChildren, tracker-neutral hydrated parent and live-child enumeration.
//      Both reference adapters declare it; boss-plan requires it before any write.
//
// The invariant for every entry here: an ABSENT optional op conforms, while a DECLARED
// one is validated exactly as strictly as a required op (one usable transport and summary) —
// an adapter that names an op still owes a usable tool or command. Only the meaning of absence
// differs from REQUIRED_TRACKER_OPERATIONS. Moving an op here is therefore a widening of
// what conforms, never a weakening of how a declared op is checked.
// Single-record storage declares writePlan + readPlanAttachment instead of the four attachment ops.
export const OPTIONAL_TRACKER_OPERATIONS = [
  'writePlan',
  'preparePlanAttachment',
  'finalizePlanAttachment',
  'readPlanAttachment',
  'deletePlanAttachment',
  'deleteComment',
  'extractImages',
  'createLabel',
  'appendRelatedTo',
  'writeDescription',
  'patchDescription',
  'listTeams',
  'createIssue',
  'writeSourceNotes', // Optional write-once source-note evidence record.
  'writeEpicSpec', // Optional append-only single-record epic specification.
  'listChildren',
  'preflight', // Self-check for command-only adapters that use no MCP server.
]

// The stable, tracker-agnostic state roles the skills consume by name: the state a
// ticket must sit in to be eligible for scheduling (`planned`), the state a claimed
// ticket moves to (`inProgress`), and the state the merge gate requires (`inReview`).
// An adapter's states() must answer for every role here — with null where it cannot —
// and MAY answer for more.
export const TRACKER_STATE_ROLES = ['planned', 'inProgress', 'inReview']

// The tracker-neutral `code` an executable capability sets on the error it throws when its
// credential is absent, so a caller can name a fallback without matching tracker-specific text.
export const TRACKER_CREDENTIALS_MISSING = 'TRACKER_CREDENTIALS_MISSING'

// The operationMap keys every adapter must populate. This is the required
// surface for the agent-driven capabilities the skills perform through the
// tracker's MCP tools — in particular readComments + writeComment +
// updateComment are the exact three ops the single-comment progress protocol
// needs, with no raw GraphQL required in any driver.
//
// An op earns a place here only when a skill's control flow DEPENDS on it — where an
// adapter that cannot perform it cannot run the protocol at all. An op every caller
// already treats as best-effort, or that no caller invokes, belongs in
// OPTIONAL_TRACKER_OPERATIONS instead: requiring it here rejects an otherwise-usable
// adapter at load time over a capability nothing depends on at call time.
export const REQUIRED_TRACKER_OPERATIONS = [
  'selectPlanned',
  'getIssue',
  'moveState',
  'readComments',
  'writeComment',
  'updateComment',
  'readLabels',
  'setPriorityEstimate',
  'appendDependency',
]

/**
 * The single home of the "usable op tool" rule: an operationMap entry names an MCP tool only
 * when its `tool` is a non-empty trimmed string. A whitespace-only `tool` is as unusable as an
 * absent one. Used by assertConforms and by `tracker/cli.mjs operations`, so the probe verdict
 * and the conformance check cannot drift.
 * @param {unknown} op
 * @returns {boolean}
 */
export function operationHasTool(op) {
  return Boolean(op) && typeof op.tool === 'string' && op.tool.trim() !== ''
}

/** @param {unknown} op @returns {boolean} */
export function operationHasCommand(op) {
  if (!op || typeof op !== 'object' || !('command' in op)) return false
  return invalidCommandField(op.command) === null
}

/**
 * Identify the sole usable transport. Declaring both fields is ambiguous even if one is invalid.
 * @param {unknown} op
 * @returns {'mcp' | 'command' | null}
 */
export function operationTransport(op) {
  if (!op || typeof op !== 'object') return null
  const hasTool = 'tool' in op
  const hasCommand = 'command' in op
  if (hasTool && hasCommand) return null
  if (hasTool && operationHasTool(op)) return 'mcp'
  if (hasCommand && operationHasCommand(op)) return 'command'
  return null
}

/** @param {unknown} value @returns {'command' | 'helper' | 'verb' | 'args' | null} */
function invalidCommandField(value) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return 'command'
  const command = /** @type {{helper?: unknown, verb?: unknown, args?: unknown}} */ (value)
  if (
    typeof command.helper !== 'string' ||
    !command.helper.endsWith('.mjs') ||
    command.helper.includes('\\') ||
    command.helper.split('/').some((segment) => segment === '' || segment === '..')
  )
    return 'helper'
  if (typeof command.verb !== 'string' || command.verb.trim() === '') return 'verb'
  if ('args' in command) {
    if (!Array.isArray(command.args)) return 'args'
    for (const arg of command.args) {
      if (typeof arg !== 'string' || arg.trim() === '') return 'args'
    }
  }
  return null
}

/** @param {string} key @param {TrackerOperation} op */
function assertOperation(key, op) {
  if (operationTransport(op) === null) {
    if (op && typeof op === 'object' && 'tool' in op && 'command' in op) {
      throw new Error(`tracker adapter operation ${key} declares both tool and command`)
    }
    if (op && typeof op === 'object' && 'command' in op) {
      throw new Error(
        `tracker adapter operation ${key} invalid command field ${invalidCommandField(op.command)}`,
      )
    }
    throw new Error(`tracker adapter operation ${key} missing tool or command`)
  }
  if (typeof op.summary !== 'string' || op.summary.trim() === '') {
    throw new Error(`tracker adapter operation ${key} missing summary`)
  }
}

/**
 * Throw if `adapter` is missing any capability in TRACKER_CAPABILITIES, or if
 * its operationMap is missing any REQUIRED_TRACKER_OPERATIONS entry (or that
 * entry lacks one usable transport and a non-empty summary). Every adapter's own test
 * calls this to prove conformance.
 *
 * OPTIONAL_TRACKER_CAPABILITIES are never *required* — omitting one conforms — but a
 * present one must be callable. A `states`, `selectPlanned`, `readDescription` or `selectCandidates` that is, say,
 * a plain object rather than a function would otherwise pass here and blow up at the call site
 * as a raw TypeError, defeating the fallback (or the fail-closed stop) the caller wrote.
 * @param {TrackerAdapter} adapter
 */
export function assertConforms(adapter) {
  for (const name of TRACKER_CAPABILITIES) {
    if (adapter?.[name] === undefined) {
      throw new Error(`tracker adapter missing capability: ${name}`)
    }
  }
  for (const name of OPTIONAL_TRACKER_CAPABILITIES) {
    const value = adapter?.[name]
    if (value !== undefined && value !== null && typeof value !== 'function') {
      throw new Error(`tracker adapter optional capability ${name} must be a function`)
    }
  }
  if (
    adapter.claimScopes !== undefined &&
    (!Array.isArray(adapter.claimScopes) ||
      adapter.claimScopes.some((scope) => typeof scope !== 'string' || !scope.trim()))
  ) {
    throw new Error('tracker adapter optional claimScopes must be an array of non-empty strings')
  }
  // The capability loop above only proves operationMap is not `undefined`, so a
  // null/array/primitive operationMap would otherwise reach the indexing below and
  // surface as a raw TypeError instead of this contract's own error message.
  if (
    adapter.operationMap === null ||
    typeof adapter.operationMap !== 'object' ||
    Array.isArray(adapter.operationMap)
  ) {
    throw new Error('tracker adapter operationMap must be an object')
  }
  for (const key of REQUIRED_TRACKER_OPERATIONS) {
    const op = adapter.operationMap[key]
    if (!op) {
      throw new Error(`tracker adapter operationMap missing operation: ${key}`)
    }
    assertOperation(key, op)
  }
  for (const key of OPTIONAL_TRACKER_OPERATIONS) {
    if (!(key in adapter.operationMap)) continue
    const op = adapter.operationMap[key]
    assertOperation(key, op)
  }
}

/**
 * Resolve a tracker adapter out of the builder registry `builders`. `env.TRACKER`
 * selects the builder (default "linear"); unknown values throw. Taking the registry
 * as an argument is what keeps this module free of any concrete-tracker import —
 * `adapter.mjs` supplies the Linear-bound registry, a foreign repo supplies its own.
 *
 * SYNCHRONOUS, and it must stay that way: no caller awaits the resolver — the cron
 * gates and tracker/cli.mjs all use its return value directly — so lazily
 * `await import()`-ing a builder here instead of splitting the module would hand
 * every one of them a Promise.
 *
 * `??` not `||`: an explicitly-empty TRACKER='' is a misconfiguration, and coercing
 * it to the default hides that instead of failing on the unknown-tracker path.
 * `Object.hasOwn` not a truthiness check on `builders[name]`: the registry is a plain
 * object literal, so `TRACKER=constructor` would otherwise resolve to `Object` —
 * truthy — and `Object({env, fetchImpl})` would return a plain object that silently
 * impersonates an adapter.
 *
 * A MISSING registry is refused before the name lookup, by its own message. `adapter.mjs`
 * exports a resolver of the same name that takes `{env, fetchImpl}` and supplies the registry
 * itself; handing that shape (or a loaded config) to THIS export used to throw
 * `unknown tracker: linear`, which reads as "the tracker is not registered" when the fault is the
 * wrong module. `unknown tracker: <name>` is reserved for a registry that lacks the name.
 * @param {{builders: Record<string, (opts: {env: object, fetchImpl: typeof fetch}) => TrackerAdapter>,
 *   env?: object, fetchImpl?: typeof fetch}} opts
 * @returns {TrackerAdapter}
 */
export function resolveTrackerAdapter({ builders, env = process.env, fetchImpl = fetch } = {}) {
  if (!isBuilderRegistry(builders)) {
    throw new Error(
      'resolveTrackerAdapter (tracker/adapter-core.mjs) needs a {builders} registry of tracker ' +
        'builder functions; to resolve the configured tracker, import resolveTrackerAdapter from ' +
        'tracker/adapter.mjs, which supplies the registry and takes {env, fetchImpl}',
    )
  }
  const name = env.TRACKER ?? 'linear'
  if (!Object.hasOwn(builders, name)) throw new Error(`unknown tracker: ${name}`)
  return builders[name]({ env, fetchImpl })
}

// A registry is a plain (non-array) object carrying at least one builder FUNCTION. A loaded config
// (`{tracker: {...}}`) or an empty object is not one, and must not reach the name lookup.
function isBuilderRegistry(builders) {
  if (!builders || typeof builders !== 'object' || Array.isArray(builders)) return false
  return Object.values(builders).some((builder) => typeof builder === 'function')
}
