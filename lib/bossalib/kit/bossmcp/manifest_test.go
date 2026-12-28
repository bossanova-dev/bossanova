package bossmcp

import (
	"context"
	"encoding/json"
	"sort"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestToolNamesMatchesRegisteredSet asserts the static, server-free inventory
// returned by ToolNames() equals the set RegisterTools actually installs. This
// is the drift gate that lets `boss env` enumerate MCP tools without booting a
// server. It is distinct from TestFullToolSetRegistered, which pins the COUNT
// via a live fake server; this test pins NAME parity between the static list
// and the live registry.
func TestToolNamesMatchesRegisteredSet(t *testing.T) {
	registered := listedToolNames(t, Options{}) // map[string]bool from a booted fake server

	static := ToolNames()
	if len(static) != len(registered) {
		t.Fatalf("ToolNames() = %d tools, registered = %d", len(static), len(registered))
	}

	seen := map[string]bool{}
	for _, name := range static {
		if seen[name] {
			t.Errorf("ToolNames() contains duplicate %q", name)
		}
		seen[name] = true
		if !registered[name] {
			t.Errorf("ToolNames() lists %q but it is not registered", name)
		}
	}
	for name := range registered {
		if !seen[name] {
			t.Errorf("registered tool %q is missing from ToolNames()", name)
		}
	}

	// Read-only subset is exactly the tools registered under Options{ReadOnly}.
	registeredRO := listedToolNames(t, Options{ReadOnly: true})
	ro := ReadOnlyToolNames()
	if len(ro) != len(registeredRO) {
		t.Fatalf("ReadOnlyToolNames() = %d, registered read-only = %d", len(ro), len(registeredRO))
	}
	for _, name := range ro {
		if !registeredRO[name] {
			t.Errorf("ReadOnlyToolNames() lists %q but it is not registered read-only", name)
		}
	}

	// ToolNames() == ReadOnly ∪ Write, with no overlap.
	combined := append(append([]string{}, ReadOnlyToolNames()...), WriteToolNames()...)
	sortedStatic := append([]string{}, static...)
	sort.Strings(sortedStatic)
	sort.Strings(combined)
	if len(sortedStatic) != len(combined) {
		t.Fatalf("ToolNames() (%d) != ReadOnly+Write (%d)", len(sortedStatic), len(combined))
	}
	for i := range sortedStatic {
		if sortedStatic[i] != combined[i] {
			t.Errorf("ToolNames() vs ReadOnly+Write diverge at %d: %q vs %q", i, sortedStatic[i], combined[i])
		}
	}
}

// listedToolDefinitions returns the FULL tool definitions — name, description
// and resolved input schema — that this package registers under opts: the same
// tools a tools/list response carries, re-marshaled client-side. (No tool in
// this package has an output schema today: every registration goes through
// addTool[In, Out] with Out = any, and the SDK only infers one when Out is a
// concrete type. Structured output would add bytes with no tool added.) Not
// byte-identical to the wire form — the client SDK round-trips each schema into
// a map[string]any, so key order is re-sorted and Go re-applies HTML escaping —
// see the METHOD note on TestToolSurfaceSizeRatchet for what that costs.
//
// It is a thin wrapper over the exported ToolDefinitions, so the size ratchet
// below measures exactly the surface that export hands other hosts. That runs
// entirely in-process over mcp.NewInMemoryTransports() (a net.Pipe pair): no
// daemon, no unix socket, no TCP listener and no `bin/mcp` subprocess — which
// is what lets the size ratchet run in CI, where none of those exist. No
// handler is ever invoked, only the schemas the SDK generates from their
// argument types are read. ToolDefinitions refuses a paginated tools/list,
// because a truncated page would shrink the measured surface without shrinking
// the real one.
func listedToolDefinitions(t *testing.T, opts Options) []*mcp.Tool {
	t.Helper()
	tools, err := ToolDefinitions(context.Background(), opts)
	if err != nil {
		t.Fatalf("tool definitions: %v", err)
	}
	return tools
}

// TestToolDefinitionsMatchToolNames pins the exported definitions to the
// static inventory: exactly ToolNames(), in order, each with a non-empty input
// schema. Renderers that ship these definitions to another host (the Hermes
// plugin) rely on both the order and the schemas.
func TestToolDefinitionsMatchToolNames(t *testing.T) {
	tools, err := ToolDefinitions(context.Background(), Options{})
	if err != nil {
		t.Fatalf("ToolDefinitions: %v", err)
	}
	names := ToolNames()
	if len(tools) != len(names) {
		t.Fatalf("ToolDefinitions() = %d tools, ToolNames() = %d", len(tools), len(names))
	}
	for i, tool := range tools {
		if tool.Name != names[i] {
			t.Errorf("ToolDefinitions()[%d] = %q, ToolNames()[%d] = %q", i, tool.Name, i, names[i])
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok || len(schema) == 0 {
			t.Errorf("tool %q has an empty input schema (%T)", tool.Name, tool.InputSchema)
		}
	}

	ro, err := ToolDefinitions(context.Background(), Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("ToolDefinitions(ReadOnly): %v", err)
	}
	roNames := ReadOnlyToolNames()
	if len(ro) != len(roNames) {
		t.Fatalf("ToolDefinitions(ReadOnly) = %d tools, ReadOnlyToolNames() = %d", len(ro), len(roNames))
	}
	for i, tool := range ro {
		if tool.Name != roNames[i] {
			t.Errorf("ToolDefinitions(ReadOnly)[%d] = %q, ReadOnlyToolNames()[%d] = %q", i, tool.Name, i, roNames[i])
		}
	}
}

// TestToolSurfaceSizeRatchet is a DOWNWARD-ONLY ceiling on how big the boss MCP
// tool surface is allowed to be.
//
// Why it exists: tool definitions are resident in the cached prompt prefix, so
// every tool's name, description and input schema is re-read on every turn of
// every session, on both providers — and Codex cannot shed that cost to a
// subagent at all. The BOS-325 spike (2026-07-09) measured 51 tools /
// 27,698 chars; a live tools/list on 2026-08-03 returned 69 tools /
// 56,089 bytes. That is +18 tools but 2.02x the bytes in three and a half
// weeks, with nothing in the repo gating either number.
//
// Both numbers are gated because they fail differently. The count catches a
// tool appearing without anyone costing it; the bytes catch the regression that
// actually happened, since bytes doubled while the count rose only 35% — a
// count-only gate would have missed most of it.
//
// The ceilings only ever move DOWN. If a change needs more room, the change is
// wrong: shorten a description, or retire a tool. Raising a number here to make
// the build green re-spends a saving that was banked deliberately.
//
// The comparison is EXACT in both directions, not a one-sided "at most". A
// measurement UNDER a ceiling fails too, because an unbanked reduction is just
// headroom: the de-duplication work this ratchet protects could halve the bytes
// and, under a `>` test, the surface could then regrow almost 2x before anything
// went red — a ratchet that ratchets nothing. So every reduction must be banked
// by re-pinning the constant down to the new measurement in the same change that
// earns it. Down is the only direction either number moves; it just has to move.
func TestToolSurfaceSizeRatchet(t *testing.T) {
	t.Parallel()

	tools := listedToolDefinitions(t, Options{})
	serialized, err := json.Marshal(tools)
	if err != nil {
		t.Fatalf("marshal tool definitions: %v", err)
	}

	// MEASURED 2026-08-19 (BOS-768 re-measurement): 69 tools / 58,491 bytes.
	//
	// Every companion figure in this comment was re-derived from that same run,
	// by the METHOD below, and several moved: the prose had been left quoting
	// the superseded 58,537 measurement after the BOS-800 re-pin took the
	// constant down to 58,491, so the constant was right and the explanation
	// around it was stale. The constants are unchanged by that repair — the
	// test passes at 58,491, which makes the constant the measured truth and
	// the prose the thing that drifted. See scripts/test-infra/size-ratchet-lib.mjs for
	// the JS statement of the same two-sided rule this test pioneered.
	//
	// METHOD — exactly what this test does, so the ceilings can be re-derived:
	// listedToolDefinitions(t, Options{}) lists the tools over an in-process
	// net.Pipe session, then json.Marshal of the resulting []*mcp.Tool (compact
	// JSON: no indentation, no JSON-RPC envelope, no pagination cursor). Both
	// ceilings are pinned AT the measured values, so the surface cannot grow by
	// a single tool or a single byte without an explicit decision here — and,
	// because the comparison is exact, cannot shrink by one either without that
	// saving being banked into the constant below.
	//
	// 58,491 is NOT the 56,089 bytes from the 2026-08-03 live tools/list, and
	// the difference is not drift: that figure was measured a different way.
	// The sibling measurement child re-measured the same surface at 58,326 by
	// JSON.stringify over a live stdio ./bin/mcp session
	// (docs/solutions/performance/2026-08-03-session-launch-context-baseline.md).
	// Those two runs are not reconciled here and are not expected to be: they
	// were different binaries on different branches, Go HTML-escapes <, > and &
	// in JSON where JS does not, and JS and Go do not agree byte-for-byte on key
	// order or number formatting anyway. Several near-but-unequal numbers,
	// several methods. Compare like for like, or not at all: re-run the method
	// above rather than reconciling figures across languages.
	//
	// SCOPE: Options{} is the FULL tool set. Options{ReadOnly} and Options{Only}
	// register strictly fewer tools — read-only measures 24 tools / 14,859 bytes
	// by the same method — so a filtered deployment pays less than
	// the numbers below. Do not read them as any one profile's resident cost.
	// RE-PINNED DOWN 2026-08-19 (BOS-800): 69 tools / 58,491 bytes, same method.
	// BOS-800 had to spend bytes on the three status tools, whose one-line
	// descriptions were being read as signals they do not carry. Rather than
	// raise this ceiling — which is not a thing that happens — the growth was
	// funded out of list_notes and get_note, whose descriptions were restating
	// what their own jsonschema argument tags already say to the same caller in
	// the same definition. That de-duplication paid for the caveats outright.
	//
	// BOS-806 intentionally adds one mutating refresh_session_pr tool because a
	// live reconcile operation is not meaningfully foldable into a read path or
	// an existing mutator without hiding provider fetch failures. Its prompt
	// surface was kept to a short description plus two terse selector fields.
	//
	// RE-PINNED DOWN 2026-08-22 (BOS-937): 70 tools / 58,968 bytes, same
	// method. The turn-start caveat on send_chat_message and create_session was
	// funded out of create_session prose that duplicated argument tags already
	// shown in the same tool definition.
	//
	// RE-PINNED DOWN 2026-08-25 (BOS-998): 70 tools / 58,947 bytes, same
	// method. The get_session stale-check caveat kept the existing re-poll
	// warning while trimming duplicated state/provenance wording.
	//
	// RE-PINNED DOWN 2026-09-17: 70 tools / 58,862 bytes, same method. The
	// callback expiry doc dropped `30m` from its example list. That example was
	// not neutral: it led every list an improvising agent reads, it coincided
	// exactly with the bounded CI poll's own 30-minute budget, and a hand-written
	// `--expires-in 30m` against a longer CI run expired mid-wait and delivered
	// no wake at all. The invariant it was replaced by — a watch must outlast the
	// wait it backs — lives in the consuming skills' prose, not here: this
	// surface is re-paid every turn, so it carries the argument's shape and the
	// skill carries the rule.
	// RE-PINNED DOWN 2026-09-17 (BOS-1268): 70 tools / 58,856 bytes, same
	// method, schema-share self-check green in the same run. register_github_callback
	// gained an `independent_watch` argument and PAID for it out of its own
	// prose rather than out of this ceiling: the `message` and `expires_in`
	// argument docs were restating the secret rule and the expiry bounds that
	// the tool description already states, `pr` spelled out a whole example
	// URL, and the description said in three clauses what it now says in one.
	// Duplication between a tool description and its own argument docs is rent
	// charged twice every turn, which is what made room for a new field while
	// the surface still shrank.
	// RE-PINNED DOWN 2026-09-19 (BOS-1270): 70 tools / 58,831 bytes, same
	// method, schema-share self-check green in the same run. send_chat_message
	// changed its submit default from prefill to send, and stating the new
	// contract cost 336 bytes on the first pass. It was paid back out of the
	// tool's own duplication rather than out of this ceiling: the `submit`
	// argument doc had been saying "instead of only prefilling the composer"
	// and "pass false to stage a message instead of sending it" — the same
	// opposition twice in one sentence — and carried a single-vs-multi-line
	// caveat that BOS-488 had already made a non-distinction, so it was
	// spending bytes to say there is no difference. The description now states
	// the default in one clause and the argument doc states the action, the
	// default and the opt-out with no clause repeated between them.
	// RE-PINNED DOWN 2026-10-01 (BOS-1344): 70 tools / 58,826 bytes, same
	// method, schema-share self-check green in the same run. update_repo gained
	// a `worktree_base_dir` argument (the in-place repair for a repo stored with
	// an empty base) and PAID for it out of its own argument docs: can_auto_repair
	// named the plugin that the tool already implies, should_keep_branches_current
	// said "proactively" and "whenever a merge advances it" for "when the base
	// advances", both secret keys followed "write-only" with the restatement "by
	// any read tool", and merge_strategy's "e.g." list was in fact the complete
	// set of values. register_repo and clone_and_register_repo gained nothing:
	// the daemon now defaults an omitted base from global settings.
	// RE-PINNED DOWN 2026-10-05: 70 tools / 58,822 bytes, same method,
	// schema-share self-check green in the same run. create_session now states
	// that a prompt-carrying create runs unattended (BOSS_UNATTENDED=true), the
	// fact agents kept missing before inventing an env flag. It paid for that by
	// dropping "so the work can run" and "the result reports", which restated
	// what agent_launched=true already says.
	// RE-PINNED DOWN 2026-10-06 (BOS-1381): 70 tools / 58,750 bytes, same
	// method. merge_session gained a `match_head` argument (refuse unless the PR
	// head is the pinned SHA), +92 bytes, and stopped sharing ConfirmIDArgs. It
	// was paid for, with 72 bytes to spare, out of create_session's `attended`
	// doc, which restated the tool description's own "by default a prompt runs
	// unattended; pass attended:true to idle for boss attach" paragraph almost
	// clause for clause. The doc now states only what the flag does.
	// RE-PINNED DOWN 2026-10-08 (BOS-1443): 70 tools / 58,645 bytes, same
	// method, schema-share self-check green in the same run. create_cron_job and
	// update_cron_job gained a `concurrency_policy` argument (+270 bytes with
	// the docs cut to naming the three values). It was paid for, with 105 bytes
	// to spare, out of the repo_id field doc shared by get_note, update_note and
	// delete_note, which repeated the tool description's own "daemon-local repo
	// id, NOT a git origin URL" sentence on all three tools. The field still
	// says it is required and that it routes but does not scope.
	// RAISED 2026-10-08 (BOS-1433): 76 tools / 63,752 bytes, same method,
	// schema-share self-check green in the same run. This is the one deliberate
	// exception to "only moves down", taken by the planned decision to give
	// organization notes their OWN six tools rather than overloading the
	// daemon-local *_note tools, whose repo_id routing contract the organization
	// store does not share (it is keyed by organization_id, paginated, and
	// quota-bound). Folding them behind an argument would have made every
	// existing note tool's schema describe two incompatible stores. The new
	// tools were written to the minimum: one short shared organization_id
	// doc, and descriptions that state only what no argument doc can.
	// RAISED 2026-10-12 (BOS-1502): 79 tools / 66,388 bytes (+3 tools,
	// +2,636 bytes), same method. The second deliberate exception: the
	// planned decision to put export_project_config, diff_project_config and
	// apply_project_config on the default surface, so an agent in a local
	// session converges .boss-project.json through the same engine as
	// `boss project` (managed marker, adoption, the disable-on-drop rule,
	// trust checks) instead of shelling out or hand-rolling create_cron_job
	// sequences that skip them. Three tools rather than one with a mode keep
	// read-only mode useful (export and diff register there, apply does not).
	// The argument docs were cut to scope tags ("local:", "gateway:") and the
	// descriptions to what no argument doc can say.
	// RAISED 2026-11-23: 83 tools / 68,006 bytes (+4 tools, +1,619 bytes),
	// adding the session labels family (list_session_labels, save_session_label,
	// set_session_labels, delete_session_label). Create and update are folded
	// into save_session_label to keep the surface minimal.
	// RE-PINNED DOWN 2026-11-25: 83 tools / 68,001 bytes, same method,
	// schema-share self-check green in the same run. create_session gained a
	// `verify_only` argument (+139 bytes) and paid for it out of its own
	// pr_number doc, which restated the description's DEDUP paragraph.
	// RE-PINNED DOWN 2026-11-25 (BOS-2774): 83 tools / 67,963 bytes, same
	// method. list_sessions gained order_by, direction and limit, and paid for
	// them out of its own docs (a shorter description, trimmed filter docs)
	// and the note repo_id doc repeated across four note tools.
	// RE-PINNED DOWN 2026-11-26 (BOS-2780): 83 tools / 67,950 bytes, same
	// method. list_sessions gained pr_authors and pr_target_branches, and paid
	// for them out of its own description and labels doc and out of
	// list_notes' argument docs, which restated that an optional filter can be
	// omitted, where the repo id comes from, and that the session may be gone.
	// RAISED 2026-11-26 (BOS-2769): 84 tools / 68,338 bytes (+1 tool, +388
	// bytes), same method. get_proof_view_link is the only way an agent outside
	// the browser can open a session's hosted proof page; it takes the session
	// id alone and its description is one sentence plus the sign-in need.
	// RAISED 2026-11-26 (BOS-2768): 84 tools / 68,809 bytes (+471), same
	// method. The planned decision gives list_repo_prs five filter arguments
	// and asks its description to say what the new row fields mean. Its docs
	// are cut to the minimum and list_tracker_issues dropped its repeated
	// "optionally filtered by" clause; the MCP guide carries the field detail.
	// LOWERED 2026-11-26: 84 tools / 68,803 bytes (-6), same method.
	// get_proof_view_link says "review page" and names its head in fewer words.
	// RAISED 2026-11-26 (BOS-2683): 85 tools / 69,196 bytes (+1 tool, +393 bytes),
	// adding the read-only list_setup_checks tool so agents read the same setup
	// check registry as `boss init check --json` without shelling out.
	// RE-PINNED DOWN 2026-11-27: 85 tools / 69,180 bytes (-16), same method.
	// create_session gained `policy_ref` and paid for it out of its
	// branch_name doc (DEDUP again) and verify_only's attach sentence, which
	// the attach Note already states.
	// RAISED 2026-11-27 (BOS-2724): 86 tools / 69,879 bytes (+1 tool, +699 bytes
	// resident per-turn prompt prefix cost), adding the mutating
	// decline_setup_check tool (covering both decline and undo:true clear in one
	// schema) so agents record or clear remembered setup-check decisions through
	// the same daemon RPC as `boss init decline`.
	// RAISED 2026-11-27 (BOS-2790): 89 tools / 71,186 bytes (+3 tools, +1,307
	// bytes), same method. The epic's decision 10 names get_proof_hosting,
	// set_proof_hosting and open_proof_page as the agent surface for
	// `boss proof hosting` and `boss proof open`; each carries one short
	// sentence and the fewest arguments its RPC takes.
	// RAISED 2026-11-30 (BOS-2679): 92 tools / 72,507 bytes (+1 tool, +402
	// bytes), same method. Adds the read-only local-only get_repo_setup tool
	// so agents inspect a repository's effective setup projection (matching
	// `boss init --show --json`) without shelling out.
	// RAISED 2026-12-02 (BOS-2726): 93 tools / 73,013 bytes (+1 tool, +506 bytes),
	// adding the planned local-only idempotent apply_setup_check tool.
	// RAISED 2026-12-05 (BOS-2718): 96 tools / 74,277 bytes (+1 tool, +363 bytes); local setup PR publication.
	// RAISED 2026-12-08 (BOS-2684): 96 tools / 74,398 bytes (+121 bytes): open_setup_pr's
	// include_paths argument for parity with `boss init --setup-pr --include`; the tool
	// description was shortened to offset part of it.
	// RAISED 2026-12-11 (BOS-2984): 97 tools / 74,638 bytes (+1 tool, +469 bytes), same
	// method. Adds the local-only move_repo tool, the agent surface for
	// `boss repo update --path`; it takes only the two arguments its RPC needs.
	// RAISED 2026-12-15 (PR 5114): 98 tools / 75,775 bytes (+1 tool, +1,137 bytes),
	// same method. Adds the read-only local-only get_run_cost tool, the agent
	// surface for `boss cost` under the rule that every CLI flag is reachable
	// over MCP; its ten arguments are the command's filters, --by and --limit,
	// each documented in a few words. limit exists because an unlimited report
	// measured 454 runs / 397 KB on a busy daemon, far past an MCP client's
	// output cap.
	// LOWERED 2026-12-15 (BOS-3015): 98 tools / 75,769 bytes (-6 bytes). add_account
	// gains the upstream, base_url, auth_scheme and model_map arguments of `boss
	// account add --upstream`; shorter account tool descriptions pay for them.
	// RE-PINNED DOWN 2026-12-15: 98 tools / 75,766 bytes (-3 bytes), same method.
	// create_cron_job and update_cron_job gained `effort`, and start_chat gained
	// `model` and `effort`, for parity with the CLI flags. They were paid for out
	// of the start_chat and record_chat descriptions, which restated each other.
	// RE-PINNED DOWN 2026-12-18 (PR 5178): 98 tools / 75,595 bytes (-4 bytes),
	// same method. register_github_callback says a merged wait also hears its
	// blocked PR; a terser description pays for it.
	// RE-PINNED DOWN 2026-12-21: 98 tools / 75,576 bytes (-19 bytes), same
	// method. add_account gains the preset and new_pool arguments of `boss
	// account add --preset/--new-pool`; account tool descriptions and argument
	// docs that restated each other pay for them.
	// RE-PINNED DOWN 2026-12-21: 98 tools / 75,500 bytes (-76 bytes), same
	// method. create_session, start_chat and switch_account gain pool and
	// subagent_pool arguments (boss new --pool/--subagent-pool); create_session's
	// and update_note's prose and argument docs, and get_note's description,
	// shed words that restated the argument names to pay for them.
	// RE-PINNED DOWN 2026-12-21: 98 tools / 75,484 bytes (-16 bytes), same
	// method. add_account gains the model argument of `boss account add
	// --model`, and model_map becomes an advanced alternative; argument docs
	// that restated each other pay for it.
	// RE-PINNED DOWN 2026-12-21: 98 tools / 75,460 bytes (-10 bytes), same
	// method. update_repo gains default_subagent_pool (boss repo update
	// --subagent-pool); its own argument docs that restated the argument names
	// pay for it.
	// RE-PINNED DOWN 2026-12-21: 98 tools / 75,447 bytes (-13 bytes), same
	// method. create_session's subagent_pool says an omitted value follows the
	// repo's default pool; the detach argument doc that restated its purpose
	// pays for it.
	// RE-PINNED DOWN 2026-12-25: 98 tools / 75,445 bytes (-2 bytes), same
	// method. The cron tools gain target_chat_id (boss cron --chat); cron and
	// model argument docs that restated the argument names pay for it.
	// RE-PINNED DOWN 2026-12-25: 98 tools / 75,362 bytes (-30 bytes), same
	// method. update_repo gains the two automatic archiving rules (boss repo
	// update --[no-]archive-closed-pr/--[no-]archive-idle); a shorter
	// cross_daemon broadcast argument doc pays for them.
	// RE-PINNED DOWN 2026-12-25: 98 tools / 75,350 bytes (-12 bytes), same
	// method. list_sessions gains tree (boss ls --tree); its own argument docs
	// that restated the argument names pay for it.
	// RE-PINNED DOWN 2026-12-25 (BOS-3090): 98 tools / 75,338 bytes (-12 bytes),
	// same method. archive_session gains discard_files (boss archive
	// --discard-files); the confirm docs that spelled out "to actually" do the
	// action, and two other argument docs, pay for it.
	// RE-PINNED DOWN 2026-12-25 (BOS-3091): 98 tools / 75,281 bytes (-57 bytes),
	// same method. remove_session and remove_repo gain discard_files (boss repo
	// remove --discard-files); "Permanently" in their descriptions and argument
	// docs that restated the argument names pay for it.
	// RE-PINNED DOWN 2026-12-27: 98 tools / 75,134 bytes (-2 bytes), same method.
	// The account tools accept grok; shorter subagent_pool and credential docs pay
	// for it.
	// RAISED 2026-12-27: 102 tools / 77,039 bytes (+4 tools, +1,905 bytes), same
	// method. Human tasks: list_human_tasks, create_human_task, answer_human_task
	// and cancel_human_task. Answer and cancel stay separate so that an answer
	// left out by mistake can never cancel what an agent asked a person.
	// RAISED 2026-12-27: 103 tools / 77519 bytes (+1 tool, +480 bytes), same
	// method. assign_human_task hands a task to another member, and
	// create_human_task can name one. It is its own tool because the task it
	// changes stays open, unlike with every other write to a task.
	// RE-PINNED DOWN 2026-12-28: 103 tools / 77,483 bytes (-36 bytes), same
	// method. update_repo gains should_copy_env_files (boss repo update
	// --copy-env-files); register_repo and clone_and_register_repo argument docs
	// that restated the argument names pay for it.
	// RE-PINNED DOWN 2026-12-28: 103 tools / 77,475 bytes (-8 bytes), same
	// method. The cron tools gain max_concurrent_runs and respect_system_load;
	// shorter broadcast selector and note repo_id docs pay for them.
	const (
		maxToolCount   = 103
		maxSchemaBytes = 77475
	)

	const perTurnCost = "Every tool's name, description and input schema is resident in the cached prompt prefix and is re-paid on EVERY turn of EVERY session, on both providers — Codex cannot even shed it to a subagent."

	// A CEILING passes trivially when the MEASUREMENT collapses instead of the
	// surface. mcp.Tool.InputSchema is typed `any`, and client-side it holds
	// whatever the SDK round-tripped into a map[string]any; if an SDK bump or a
	// schema-inference regression ever left those empty, the byte count would
	// fall from 58,491 to 26,712 — 31,779 bytes of headroom handed back
	// silently, with both ceilings below still green. (26,712 is the floor,
	// measured by setting every InputSchema to an empty map; leaving them nil
	// gives 26,850 and a bare {"type":"object"} gives 27,747. The names and
	// descriptions are what remains.) That is the exact
	// failure this ratchet exists to prevent, so self-check the shape of what
	// was just measured before trusting its size.
	//
	// The self-check is deliberately SCALE-FREE rather than a byte floor. The
	// de-duplication work this ratchet protects is expected to shrink the
	// surface substantially, and a floor pinned anywhere near today's bytes
	// would go red on precisely the change it is meant to bank.
	//
	// It gates the SHARE of the measured bytes that is schema content, because
	// schema inference is per-argument-type: a regression can hit some argument
	// shapes and not others, so counting how many tools still have a schema lets
	// a handful of survivors vouch for the rest. Measured today: schemas are
	// 31,779 of 58,491 bytes, 54.3%. Emptying the 27 largest schemas leaves
	// 22.8% and the 34 largest leaves 17.5%, so a 30% floor catches a partial
	// collapse that a "most tools still have one" rule waves through. It also
	// survives a legitimate shrink: the read-only profile, whose no-argument
	// listers are the largest share of any registered subset, still measures
	// 46.5%.
	//
	// KNOWN RESIDUAL, stated so it is not mistaken for coverage this does not
	// have. The share is a threshold, so it bounds a collapse rather than
	// detecting one: the 18 largest schemas can empty and still measure 30.9%.
	// It is also blind to a UNIFORM intra-schema degradation — stripping every
	// argument doc from every schema hands back 18,626 bytes and still measures
	// 33.0%, because the total falls too. A per-turn cost that dropped that way
	// would be real, so the byte ceiling is the gate that matters there; this
	// check exists for the shape of the measurement, not its size.
	//
	// 33.0% is also why the message below must not assert a collapse: trimming
	// argument docs is the very remedy the byte ceiling prescribes, and it moves
	// the share DOWN. A doc-light surface and a broken measurement look alike
	// from here, so name both and let the reader decide.
	if len(tools) == 0 {
		t.Fatal("tools/list returned no tools at all: the ceilings below would pass vacuously")
	}
	for _, tool := range tools {
		if tool.Description == "" {
			t.Errorf("tool %q has an empty description: descriptions are about a third of the bytes gated below, so the ceiling is measuring the wrong thing", tool.Name)
		}
		if _, ok := tool.InputSchema.(map[string]any); !ok {
			t.Errorf("tool %q input schema is %T, not the map[string]any the client SDK round-trips: the measurement below no longer reflects the tool surface", tool.Name, tool.InputSchema)
		}
	}

	// Re-list and blank every schema; the difference is the schema contribution.
	// Differencing two real listings avoids having to know which schema keys
	// carry the weight, so it keeps measuring the right thing across SDK bumps.
	blanked := listedToolDefinitions(t, Options{})
	for _, tool := range blanked {
		tool.InputSchema = map[string]any{}
	}
	withoutSchemas, err := json.Marshal(blanked)
	if err != nil {
		t.Fatalf("marshal schema-blanked definitions: %v", err)
	}
	schemaBytes := len(serialized) - len(withoutSchemas)
	if schemaBytes*10 < len(serialized)*3 {
		t.Errorf("input schemas are only %d of %d measured bytes (%.1f%%, floor 30%%). Either the MEASUREMENT has collapsed rather than the surface — in which case the byte ceiling below is now vacuous and must not be re-pinned until it is fixed — or the schemas genuinely got this doc-light, which is the remedy the byte ceiling prescribes and means this floor wants lowering with the ceilings. Decide which before touching either number.",
			schemaBytes, len(serialized), 100*float64(schemaBytes)/float64(len(serialized)))
	}

	for _, tc := range []struct {
		metric string
		got    int
		// ceiling is compared EXACTLY: over is a regression, under is an
		// unbanked saving. constName names the constant to re-pin in the under
		// case, so the failure says where to go, not just what happened.
		ceiling   int
		constName string
		remedy    string
		// bank is the under-ceiling half of the remedy — what re-pinning this
		// particular number does and does not commit the reader to.
		bank string
	}{
		{
			metric:    "tool count",
			got:       len(tools),
			ceiling:   maxToolCount,
			constName: "maxToolCount",
			remedy:    "Cost the tool before adding it: fold it into an existing tool behind an argument, or retire one — do not raise this ceiling.",
			bank:      "Retiring or folding away a tool is exactly what this ratchet is for, so the only thing left to do is bank it: the tools that remain are the ones the surface is now allowed to have.",
		},
		{
			metric:    "serialized definition bytes",
			got:       len(serialized),
			ceiling:   maxSchemaBytes,
			constName: "maxSchemaBytes",
			remedy:    "A verbose description is not free documentation, it is rent charged every turn. The fix is a SHORTER description or a trimmed argument doc, or moving situational detail out of the description entirely — for scale, create_session's definition alone is 5,319 of these bytes. Raising the ceiling is not the fix.",
			bank:      "Before banking a byte reduction, confirm it is the SURFACE that shrank and not the MEASUREMENT. A collapsed measurement — an SDK bump or schema-inference regression leaving InputSchema empty — reads from here exactly like a genuine saving, and hands back over 31,000 bytes on today's numbers. The schema-share self-check above is what tells the two apart, so require it green in this same run: a ceiling standing over a broken measurement is vacuous and must not be re-pinned until the measurement is fixed. Re-derive the number by the METHOD note above rather than copying one from a different tool, branch or language.",
		},
	} {
		switch {
		case tc.got > tc.ceiling:
			t.Errorf("MCP %s = %d, ceiling %d (over by %d). This ratchet only moves DOWN. %s %s",
				tc.metric, tc.got, tc.ceiling, tc.got-tc.ceiling, perTurnCost, tc.remedy)
		case tc.got < tc.ceiling:
			t.Errorf("MCP %s = %d, ceiling %d (under by %d): the surface shrank but the reduction was never banked. Left unpinned it is silent headroom — the surface could regrow all %d back, and every intermediate value, without this test going red, which is not a ratchet. Re-pin %s to %d in the same change that earned the reduction. %s",
				tc.metric, tc.got, tc.ceiling, tc.ceiling-tc.got, tc.ceiling-tc.got, tc.constName, tc.got, tc.bank)
		}
	}
}

// TestHostedToolSurfaceSizeRatchet pins the hosted-only tier (HostedToolNames)
// the way TestToolSurfaceSizeRatchet pins the default surface, and by the same
// METHOD: listedToolDefinitions under Options{IncludeHostedTools}, keep only
// the hosted tools, json.Marshal the slice. Only the hosted gateway pays these
// bytes, but it pays them on every turn of every hosted session, so they are
// rent too and get the same exact two-sided rule: over is a regression (shorten
// a description or an argument doc; do not raise the number), under is an
// unbanked saving (re-pin the constant down in the change that earned it).
//
// MEASURED 2026-10-09 (BOS-1424): 6 tools / 5,752 bytes. save_trigger is most
// of it, because it folds create, update and rotate into one schema rather
// than spending three tools' names and descriptions on them.
//
// RAISED 2026-10-09 (BOS-1455), deliberately: the session webhook family adds
// seven tools, measured at 13 tools / 10,319 bytes in total. It follows the
// same folding rule — save_session_webhook covers create, update and rotate —
// so three write RPCs cost one schema. This is a new family's first pin, not
// headroom: the exact two-sided rule below still applies from here.
//
// LOWERED 2026-10-09: save_trigger's repo_origin_url description was trimmed
// to fit the cancel_in_progress concurrency wording, banking 5 bytes (10,314).
//
// LOWERED 2026-10-10 (BOS-1472): save_session_webhook gained format, paid for
// by shortening the session webhook tools' organization_id doc (10,292).
//
// RAISED 2026-10-11 (BOS-1478), deliberately: save_trigger's launch gained
// run_setup_command and zero_output, the cron tools' launch options. Two
// nullable booleans cost ~90 bytes before any doc; their docs are cut to the
// default, the launch/placement/gate docs were shortened to pay part of it,
// and the remaining 192 bytes are the new surface (10,484).
//
// RAISED 2026-12-25 (BOS-3065), deliberately: the free plan refuses a third
// machine and tells the user to remove one, so the hosted server needs
// remove_daemon. One tool with a one-line description (14 tools / 10,882).
//
// RE-PINNED DOWN 2026-12-25 (BOS-3091): 14 tools / 10,757 bytes. The trigger
// tools' id docs restated the argument names.
func TestHostedToolSurfaceSizeRatchet(t *testing.T) {
	t.Parallel()

	const (
		maxHostedToolCount   = 14
		maxHostedSchemaBytes = 10757
	)

	hosted := map[string]bool{}
	for _, name := range HostedToolNames() {
		hosted[name] = true
	}
	var tools []*mcp.Tool
	for _, tool := range listedToolDefinitions(t, Options{IncludeHostedTools: true}) {
		if !hosted[tool.Name] {
			continue
		}
		// Same measurement self-check as the default ratchet: an empty
		// description or a collapsed schema would shrink the bytes without
		// shrinking the surface.
		if tool.Description == "" {
			t.Errorf("hosted tool %q has an empty description", tool.Name)
		}
		if schema, ok := tool.InputSchema.(map[string]any); !ok || len(schema) == 0 {
			t.Errorf("hosted tool %q input schema is %T (%v): the measurement no longer reflects the surface", tool.Name, tool.InputSchema, tool.InputSchema)
		}
		tools = append(tools, tool)
	}
	serialized, err := json.Marshal(tools)
	if err != nil {
		t.Fatalf("marshal hosted tool definitions: %v", err)
	}

	for _, tc := range []struct {
		metric, constName string
		got, ceiling      int
	}{
		{"hosted tool count", "maxHostedToolCount", len(tools), maxHostedToolCount},
		{"hosted serialized definition bytes", "maxHostedSchemaBytes", len(serialized), maxHostedSchemaBytes},
	} {
		switch {
		case tc.got > tc.ceiling:
			t.Errorf("MCP %s = %d, ceiling %d (over by %d). This ratchet only moves DOWN: shorten a description or argument doc, or fold a tool, rather than raising %s.",
				tc.metric, tc.got, tc.ceiling, tc.got-tc.ceiling, tc.constName)
		case tc.got < tc.ceiling:
			t.Errorf("MCP %s = %d, ceiling %d (under by %d): bank the reduction by re-pinning %s to %d in the same change, after confirming the surface shrank and not the measurement.",
				tc.metric, tc.got, tc.ceiling, tc.ceiling-tc.got, tc.constName, tc.got)
		}
	}
}
