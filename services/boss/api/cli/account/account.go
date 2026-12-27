package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/recurser/boss/api/cli/cliutil"

	"charm.land/bubbles/v2/table"
	"github.com/recurser/boss/internal/domain/display"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// accountJSON is the stable, documented schema emitted by `boss account ls
// --json` and `boss account test --json`. Field names are part of the machine
// contract that scripts depend on: renames are breaking changes, and fields are
// only ever added, never renamed. Timestamps are RFC3339 strings, empty when the
// underlying timestamp is nil/zero. There is NO credential field — the secret
// blob never crosses this boundary.
type accountJSON struct {
	ID                        string `json:"id"`
	Provider                  string `json:"provider"`
	Label                     string `json:"label"`
	Status                    string `json:"status"`
	Priority                  int32  `json:"priority"`
	Health                    string `json:"health"`
	CredentialSyncBlockReason string `json:"credential_sync_block_reason"`
	// Why a third-party account is not yet on the user's other machines, with
	// the fix; empty when nothing holds it. Additive.
	CredentialSyncHoldReason string   `json:"credential_sync_hold_reason"`
	Tier                     string   `json:"tier"`
	AllowedModels            []string `json:"allowed_models"`
	CooldownUntil            string   `json:"cooldown_until"`
	LastUsedAt               string   `json:"last_used_at"`
	LastTestOkAt             string   `json:"last_test_ok_at"`
	LastTestError            string   `json:"last_test_error"`
	CreatedAt                string   `json:"created_at"`
	UpdatedAt                string   `json:"updated_at"`
	Util5h                   float64  `json:"util_5h"`
	Reset5h                  string   `json:"reset_5h"`
	Util7d                   float64  `json:"util_7d"`
	Reset7d                  string   `json:"reset_7d"`
	UsageStatus              string   `json:"usage_status"`
	PlanTier                 string   `json:"plan_tier"`
	UsageFetchedAt           string   `json:"usage_fetched_at"`
	// Credential-check state (BOS-1141/BOS-1142). These are deliberately three
	// separate fields rather than one rolled-up string: "never checked" and
	// "checked, found nothing wrong" are opposite facts, and a consumer that
	// only sees an empty diagnostic cannot tell them apart. AuthCheckedAt
	// empty means the check never ran.
	AuthCheckOutcome      string `json:"auth_check_outcome"`
	AuthCheckFailureClass string `json:"auth_check_failure_class"`
	AuthCheckedAt         string `json:"auth_checked_at"`
	// Sync membership (BOS-2256), additive. SyncState is local_only, synced
	// or unknown; only `ls --json` reads the hosted registry, so other
	// commands report unknown for an account with a synced id.
	// SyncedMemberCount is 0 unless the registry row is known, and
	// LinkSuggestionIDs is never null.
	SyncedAgentAccountID    string   `json:"synced_agent_account_id"`
	SyncVersion             int64    `json:"sync_version"`
	SyncedCredentialVersion int64    `json:"synced_credential_version"`
	SyncState               string   `json:"sync_state"`
	SyncedMemberCount       int      `json:"synced_member_count"`
	LinkSuggestionIDs       []string `json:"link_suggestion_ids"`
	// Third-party upstream pool and endpoint, additive; both empty for an
	// Anthropic account.
	UpstreamName    string `json:"upstream_name"`
	UpstreamBaseURL string `json:"upstream_base_url"`
}

// accountToJSON maps a proto Account to the stable JSON schema.
func accountToJSON(a *pb.AgentAccount) accountJSON {
	out := accountJSON{
		ID:                        a.GetId(),
		SyncVersion:               a.GetSyncVersion(),
		SyncedCredentialVersion:   a.GetSyncedCredentialVersion(),
		Provider:                  a.GetProvider(),
		Label:                     a.GetLabel(),
		Status:                    a.GetStatus(),
		Priority:                  a.GetPriority(),
		Health:                    a.GetHealth(),
		CredentialSyncBlockReason: a.GetCredentialSyncBlockReason(),
		CredentialSyncHoldReason:  display.SyncHoldReason(a),
		Tier:                      a.GetTier(),
		AllowedModels:             a.GetAllowedModels(),
		CooldownUntil:             cliutil.Rfc3339OrEmpty(a.GetCooldownUntil()),
		LastUsedAt:                cliutil.Rfc3339OrEmpty(a.GetLastUsedAt()),
		LastTestOkAt:              cliutil.Rfc3339OrEmpty(a.GetLastTestOkAt()),
		LastTestError:             a.GetLastTestError(),
		CreatedAt:                 cliutil.Rfc3339OrEmpty(a.GetCreatedAt()),
		UpdatedAt:                 cliutil.Rfc3339OrEmpty(a.GetUpdatedAt()),

		AuthCheckOutcome:      a.GetAuthCheck().GetOutcome(),
		AuthCheckFailureClass: a.GetAuthCheck().GetFailureClass(),
		AuthCheckedAt:         cliutil.Rfc3339OrEmpty(a.GetAuthCheck().GetCheckedAt()),
		UpstreamName:          a.GetUpstreamName(),
		UpstreamBaseURL:       a.GetUpstreamBaseUrl(),
	}
	if u := a.GetUsage(); u != nil {
		out.Util5h = u.GetUtil_5H()
		out.Reset5h = cliutil.Rfc3339OrEmpty(u.GetReset_5H())
		out.Util7d = u.GetUtil_7D()
		out.Reset7d = cliutil.Rfc3339OrEmpty(u.GetReset_7D())
		out.UsageStatus = u.GetStatus()
		out.PlanTier = u.GetPlanTier()
		out.UsageFetchedAt = cliutil.Rfc3339OrEmpty(u.GetFetchedAt())
	}
	applyAccountSync(&out, a, nil, false)
	return out
}

// validAccountProviders is the set of providers `boss account add` accepts. It
// mirrors the agent-runner providers the daemon knows about (claude, codex, antigravity, grok).
var validAccountProviders = map[string]bool{"claude": true, "codex": true, "antigravity": true, "grok": true}

func (g *group) runAccountLS(cmd *cobra.Command) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return accountLS(cmd, c, g.syncedRegistry)
}

type accountLister interface {
	ListAgentAccounts(ctx context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error)
}

// accountLS lists accounts. Only --json reads the hosted sync registry, best
// effort: an unavailable registry reports sync_state unknown and never fails
// the command.
func accountLS(cmd *cobra.Command, c accountLister, registry SyncedRegistryFactory) error {
	ctx := cmd.Context()

	provider, _ := cmd.Flags().GetString("provider")
	refresh, _ := cmd.Flags().GetBool("refresh")
	accounts, err := c.ListAgentAccounts(ctx, provider, refresh)
	if err != nil {
		return fmt.Errorf("list accounts: %w", err)
	}

	asJSON, _ := cmd.Flags().GetBool("json")
	if asJSON {
		reg, known := loadSyncedRegistry(cmd, registry)
		out := make([]accountJSON, len(accounts))
		for i, a := range accounts {
			out[i] = accountToJSON(a)
			applyAccountSync(&out[i], a, reg, known)
		}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal accounts: %w", err)
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
		return nil
	}

	if len(accounts) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No accounts.")
		return nil
	}

	ids := make([]string, len(accounts))
	providers := make([]string, len(accounts))
	upstreams := make([]string, len(accounts))
	labels := make([]string, len(accounts))
	statuses := make([]string, len(accounts))
	healths := make([]string, len(accounts))
	util5hs := make([]string, len(accounts))
	util7ds := make([]string, len(accounts))
	usageStatuses := make([]string, len(accounts))
	usageAges := make([]string, len(accounts))
	cooldowns := make([]string, len(accounts))
	checks := make([]string, len(accounts))
	checkAges := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = a.GetId()
		providers[i] = cliutil.OrDash(a.GetProvider())
		upstreams[i] = cliutil.OrDash(a.GetUpstreamName())
		labels[i] = cliutil.OrDash(a.GetLabel())
		statuses[i] = cliutil.OrDash(a.GetStatus())
		healths[i] = fmtAccountHealth(a)
		util5hs[i] = fmtUtil(a.GetUsage(), a.GetUsage().GetUtil_5H(), a.GetUsage().GetReset_5H())
		util7ds[i] = fmtUtil(a.GetUsage(), a.GetUsage().GetUtil_7D(), a.GetUsage().GetReset_7D())
		usageStatuses[i] = fmtUsageStatus(a.GetUsage())
		usageAges[i] = fmtUsageAge(a.GetUsage())
		cooldowns[i] = fmtCooldown(a.GetCooldownUntil())
		checks[i] = fmtAuthCheck(a.GetAuthCheck())
		checkAges[i] = fmtAuthCheckAge(a.GetAuthCheck())
	}

	cols := []table.Column{
		{Title: "ID", Width: display.MaxColWidth("ID", ids, 0)},
		{Title: "PROVIDER", Width: display.MaxColWidth("PROVIDER", providers, 8)},
		{Title: "UPSTREAM", Width: display.MaxColWidth("UPSTREAM", upstreams, 12)},
		{Title: "LABEL", Width: display.MaxColWidth("LABEL", labels, 24)},
		{Title: "STATUS", Width: display.MaxColWidth("STATUS", statuses, 10)},
		{Title: "HEALTH", Width: display.MaxColWidth("HEALTH", healths, 8)},
		{Title: "UTIL5H", Width: display.MaxColWidth("UTIL5H", util5hs, 12)},
		{Title: "UTIL7D", Width: display.MaxColWidth("UTIL7D", util7ds, 12)},
		{Title: "USAGE", Width: display.MaxColWidth("USAGE", usageStatuses, 8)},
		{Title: "AGE", Width: display.MaxColWidth("AGE", usageAges, 6)},
		{Title: "COOLDOWN", Width: display.MaxColWidth("COOLDOWN", cooldowns, 10)},
		// 24 fits the longest "failed:<class>" the daemon emits; truncating the
		// class would make two different diagnoses render identically.
		{Title: "CHECK", Width: display.MaxColWidth("CHECK", checks, 24)},
		{Title: "CHECKED", Width: display.MaxColWidth("CHECKED", checkAges, 8)},
	}

	rows := make([]table.Row, len(accounts))
	for i := range accounts {
		rows[i] = table.Row{ids[i], providers[i], upstreams[i], labels[i], statuses[i], healths[i], util5hs[i], util7ds[i], usageStatuses[i], usageAges[i], cooldowns[i], checks[i], checkAges[i]}
	}

	_, _ = fmt.Fprintln(cmd.OutOrStdout(), display.RenderCLITable(cols, rows))

	// The mark on a vetoed HEALTH cell is deliberately one rune wide — HEALTH is
	// early in a ~110-column fixed table and CHECK is at the far right, so on an
	// 80-column terminal the contradicting evidence is scrolled off screen and
	// the mark is all that is left of it. One legend line, printed only when a
	// mark is actually on the table, spells it back out.
	if legend := accountHealthLegend(healths); legend != "" {
		_, _ = fmt.Fprintln(cmd.OutOrStdout())
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), legend)
	}

	writeSyncHolds(cmd.OutOrStdout(), accounts)
	writeAccountPools(cmd.OutOrStdout(), accounts)

	// BOS-327: steer the operator to the real remedy when a provider has accounts
	// but none ELIGIBLE — rotation cannot switch onto a disabled or unhealthy
	// account, and the rotation history's "no eligible account — status only" line
	// points here. The JSON path returns above, so this never pollutes the pure
	// array.
	if hints := noEligibleAccountHints(accounts); len(hints) > 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout()) // blank line separates the hint from the table
		for _, hint := range hints {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), hint)
		}
	}
	return nil
}

// writeSyncHolds prints, under the table, why each held third-party account is
// not on the user's other machines, so the reason and its fix sit next to the
// row they explain. Accounts nothing holds add no line.
func writeSyncHolds(w io.Writer, accounts []*pb.AgentAccount) {
	var lines []string
	for _, a := range accounts {
		if reason := display.SyncHoldReason(a); reason != "" {
			lines = append(lines, fmt.Sprintf("%s: %s", cliutil.OrDash(a.GetLabel()), reason))
		}
	}
	if len(lines) == 0 {
		return
	}
	_, _ = fmt.Fprintln(w)
	for _, line := range lines {
		_, _ = fmt.Fprintln(w, line)
	}
}

// noEligibleAccountHints returns one hint line per provider that has ≥1 account
// but ZERO eligible to rotate to — where eligible means STATUS=="active" AND
// HEALTH=="ok", with no auth-invalid check or credential-sync block, mirroring
// the engine's isSelectable predicate
// (services/bossd/internal/rotation/engine.go). Computed client-side from the
// already-listed accounts (no daemon-config plumbing); providers are emitted in
// first-seen order for deterministic output. Rotation cannot switch onto a
// disabled or unhealthy account, so this surfaces the remedy where the operator
// already looks (BOS-327).
//
// Gating on eligibility (not merely status) keeps the hint consistent with the
// rotation audit: an account that is active but health=="failed" is NOT eligible,
// so the engine still reports "no eligible account" — the hint must fire there
// too rather than staying silent because a nominally-active row exists.
//
// The "active"/"ok" literals mirror lib/bossalib/models.AgentAccountStatusActive and
// AgentAccountHealthOK, which this module cannot import across the boundary (same
// mirror the TUI keeps in api/tui/accounts/account_actions.go); the daemon
// validates the same values in services/bossd/internal/server/account.go.
func noEligibleAccountHints(accounts []*pb.AgentAccount) []string {
	const (
		accountStatusActive = "active"
		accountHealthOK     = "ok"
	)
	order := make([]string, 0, len(accounts))
	hasEligible := make(map[string]bool)
	hasCredentialOnlyBlock := make(map[string]bool)
	seen := make(map[string]bool)
	for _, a := range accounts {
		p := a.GetProvider()
		if !seen[p] {
			seen[p] = true
			order = append(order, p)
		}
		if a.GetStatus() == accountStatusActive && a.GetHealth() == accountHealthOK && a.GetAuthCheck().GetOutcome() != "auth_invalid" {
			if a.GetCredentialSyncBlockReason() == "" {
				hasEligible[p] = true
			} else {
				hasCredentialOnlyBlock[p] = true
			}
		}
	}
	hints := make([]string, 0, len(order))
	for _, p := range order {
		if hasEligible[p] {
			continue
		}
		if hasCredentialOnlyBlock[p] {
			hints = append(hints, fmt.Sprintf("Hint: provider %q has no eligible account — credential sharing is not ready on this machine. It asks to join the device roster by itself; approve it in Devices on a device you already use (TUI, Mac app or web). boss devices list shows membership", p))
			continue
		}
		hints = append(hints, fmt.Sprintf(
			"Hint: provider %q has no eligible account — rotation cannot switch. Enable one with boss account update <id> --status active, or replace rejected credentials with boss account reauth <id>",
			p))
	}
	return hints
}

// fmtDurationShort renders a non-negative duration as a single s/m/h/d bucket.
// Shared by AGE (elapsed), UTIL reset countdowns, and COOLDOWN (remaining).
func fmtDurationShort(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// fmtCooldown renders the time remaining before a benched account becomes
// selectable again, e.g. "in 47m". "-" means not cooling (nil or already past).
func fmtCooldown(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return "-"
	}
	if d := time.Until(ts.AsTime()); d > 0 {
		return "in " + fmtDurationShort(d)
	}
	return "-"
}

// fmtUtil renders a utilization percentage, appending the window's reset
// countdown when known, e.g. "93% (5d)". Returns "-" when the probe carries no
// usable signal (nil, never probed, or unsupported/unspecified status).
func fmtUtil(u *pb.UsageSnapshot, pct float64, reset *timestamppb.Timestamp) string {
	if u == nil || u.GetFetchedAt() == nil || usageSnapshotUnsupported(u.GetStatus()) {
		return "-"
	}
	s := fmt.Sprintf("%.0f%%", pct*100)
	if reset != nil {
		if d := time.Until(reset.AsTime()); d > 0 {
			s += " (" + fmtDurationShort(d) + ")"
		}
	}
	return s
}

// fmtUsageStatus maps the rate-limit status (the RateLimitPlanStatus enum name
// from the probe, or an already-short token) to a compact display token.
func fmtUsageStatus(u *pb.UsageSnapshot) string {
	if u == nil || u.GetFetchedAt() == nil {
		return "-"
	}
	s := strings.ToLower(strings.TrimSpace(u.GetStatus()))
	s = strings.TrimPrefix(s, "rate_limit_plan_status_")
	switch s {
	case "rate_limited", "limited":
		return "limited"
	case "warning", "warn":
		return "warn"
	case "active", "ok":
		return "ok"
	default:
		return "-"
	}
}

// usageSnapshotUnsupported reports whether a probe could not authoritatively
// determine utilization, so the CLI should render "-" instead of a fabricated
// number. It mirrors rotation.UsageSnapshotProbeUnavailable (which this package
// cannot import across the module boundary): both UNSUPPORTED and UNSPECIFIED
// mean "no usable signal".
func usageSnapshotUnsupported(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "unsupported", "rate_limit_plan_status_unsupported",
		"unspecified", "rate_limit_plan_status_unspecified":
		return true
	default:
		return false
	}
}

func fmtUsageAge(u *pb.UsageSnapshot) string {
	if u == nil || u.GetFetchedAt() == nil {
		return "-"
	}
	return fmtDurationShort(time.Since(u.GetFetchedAt().AsTime()))
}

// fmtAuthCheck renders the credential-check verdict for the ls table.
//
// The critical case is the empty one: an account nobody has ever checked and an
// account checked five minutes ago with nothing wrong are opposite facts, and
// collapsing both to "-" is the BOS-892 defect. "never" says the observation
// did not happen; "ok" says it happened and found nothing.
func fmtAuthCheck(ac *pb.AuthCheck) string {
	switch ac.GetOutcome() {
	case "":
		return "never"
	case "healthy":
		// credential_superseded is the one class that qualifies a HEALTHY
		// verdict rather than a failing one: the provider accepted the stored
		// credential, but the ambient codex login holds the SAME refresh token,
		// so the two share one chain and the next refresh by either signs the
		// other out (BOS-1175, BOS-2239). "ok" keeps its head because eligibility genuinely is
		// unaffected; dropping the class would render a superseded credential
		// identically to a clean one, which is the state the daemon's
		// credcheck.go comment says both client mirrors render.
		//
		// Matched by EXACT value, mirroring views.accountCheckLabel: an
		// unrecognised class on a healthy outcome stays a bare "ok" so a newer
		// daemon cannot make this build render a warning it cannot explain.
		if ac.GetFailureClass() == display.AuthCheckClassSuperseded {
			return "ok:" + display.AuthCheckClassSuperseded
		}
		return "ok"
	case "auth_invalid":
		// The failure class is already a short redacted token, never a raw
		// provider message, so it is safe to render verbatim.
		if fc := ac.GetFailureClass(); fc != "" {
			return "failed:" + fc
		}
		return "failed"
	case "refresh_chain_unproven":
		// The outcome token is the whole message: "refresh_not_observed"
		// restates it rather than naming a different remedy, and the pair is 43
		// columns against the 24-column CHECK budget below, so appending the
		// class would spend the truncation on the identifying half. Mirrors the
		// TUI's accountCheckLabel (api/tui/accounts/account_health.go).
		return ac.GetOutcome()
	default:
		if fc := ac.GetFailureClass(); fc != "" {
			return ac.GetOutcome() + ":" + fc
		}
		return ac.GetOutcome()
	}
}

// Marks a vetoed HEALTH cell wears in `boss account ls`. They mirror the TUI's
// healthVetoInvalidMark / healthVetoUnprovenMark (api/tui/accounts/account_health.go)
// and, like them, are one rune because the HEALTH column is sized from its own
// values — a word would only be truncated back off.
const (
	healthVetoInvalidMark  = "!"
	healthVetoUnprovenMark = "?"
	// healthVetoCredentialSyncMark will also be used by the TUI readiness sibling.
	healthVetoCredentialSyncMark = "#"
	// healthSupersededMark mirrors views.healthSupersededMark. Distinct from the
	// two veto marks because it is not a veto: the check PASSED and the account
	// is still eligible. It marks HEALTH as well as CHECK because CHECK sits at
	// the far right of a ~110-column table and scrolls off at 80 (see
	// fmtAccountHealth) — a state only that column carries is one an operator on
	// a narrow terminal never sees.
	healthSupersededMark = "~"
)

// fmtAccountHealth renders the HEALTH cell with the same never-green veto both
// richer surfaces apply: the TUI's accountHealthCellFor and the web's
// accountHealthStatus. `boss account ls` prints a fixed ~110-column table with
// no colour and no responsive fold, and it appends CHECK/CHECKED at the FAR
// RIGHT — so at 80 columns a row that reads a bare "ok" has its contradicting
// evidence scrolled off screen entirely, which is the one place the "green
// while broken" state survived. Marking HEALTH itself puts the honest state in
// a column that is actually visible.
//
// A confirmed-invalid check and an undetermined one get DIFFERENT marks: the
// first indicts the credential and names a remedy, the second only says nothing
// verified it. A never-checked account keeps its unmarked health, exactly as on
// the other two surfaces — it is the normal state of a freshly registered
// account, and marking it would spend the signal until it meant nothing.
func fmtAccountHealth(a *pb.AgentAccount) string {
	health := cliutil.OrDash(a.GetHealth())
	if a.GetCredentialSyncBlockReason() != "" {
		return health + healthVetoCredentialSyncMark
	}
	if health != "ok" {
		return health
	}
	switch a.GetAuthCheck().GetOutcome() {
	case "healthy":
		// Matched by EXACT class value, and only on a HEALTHY outcome: a class is
		// an answer only where the daemon actually asked, and an unrecognised
		// class keeps the plain health so a newer daemon cannot make this CLI
		// mark a row it cannot explain.
		if a.GetAuthCheck().GetFailureClass() == display.AuthCheckClassSuperseded {
			return health + healthSupersededMark
		}
		return health
	case "":
		// Never checked: nothing was asked, so no class this row happens to
		// carry describes an answer.
		return health
	case "auth_invalid":
		return health + healthVetoInvalidMark
	default:
		// transient, unavailable, and any outcome a newer daemon adds: the check
		// reached no verdict, so it cannot vouch for the credential. Unknown
		// folds here rather than into the accusation above — a newer daemon must
		// not be able to make an older CLI indict a credential it cannot
		// classify.
		return health + healthVetoUnprovenMark
	}
}

// accountHealthLegend returns the legend for whichever veto marks the rendered
// HEALTH column actually carries, or "" when it carries none.
func accountHealthLegend(healths []string) string {
	var invalid, unproven, superseded, credentialSync bool
	for _, h := range healths {
		switch {
		case strings.HasSuffix(h, healthVetoCredentialSyncMark):
			credentialSync = true
		case strings.HasSuffix(h, healthVetoInvalidMark):
			invalid = true
		case strings.HasSuffix(h, healthVetoUnprovenMark):
			unproven = true
		case strings.HasSuffix(h, healthSupersededMark):
			superseded = true
		}
	}
	var parts []string
	if credentialSync {
		parts = append(parts, healthVetoCredentialSyncMark+" credential sharing is not ready on this machine — approve it in Devices on a device you already use (TUI, Mac app or web); `boss devices list` shows membership")
	}
	if invalid {
		parts = append(parts, healthVetoInvalidMark+" health says ok, but the last credential check found the credential rejected — see CHECK, then `boss account reauth <id>`")
	}
	if unproven {
		parts = append(parts, healthVetoUnprovenMark+" health says ok, but the last credential check did not establish it — see CHECK for what it did or did not conclude")
	}
	if superseded {
		parts = append(parts, healthSupersededMark+" health says ok and the credential works, but the ambient `codex login` shares bossd's refresh chain, so the next refresh by either side will sign the other out — run `boss account reauth <id>` to give bossd its own login")
	}
	return strings.Join(parts, "\n")
}

// fmtAuthCheckAge renders how long ago the credential check ran. A check that
// never ran has no age, and rendering one would be a fabrication.
func fmtAuthCheckAge(ac *pb.AuthCheck) string {
	if ac.GetCheckedAt() == nil {
		return "-"
	}
	return fmtDurationShort(time.Since(ac.GetCheckedAt().AsTime()))
}

// resolveAddProvider resolves the account provider from the positional arg
// (preferred) or the --provider flag, and validates it against the known set.
func resolveAddProvider(cmd *cobra.Command, args []string) (string, error) {
	provider, _ := cmd.Flags().GetString("provider")
	if len(args) > 0 {
		provider = args[0]
	}
	if provider == "" {
		return "", fmt.Errorf("provider is required: one of %s (positional arg or --provider)", trimmedProviderList())
	}
	if !validAccountProviders[provider] {
		return "", fmt.Errorf("unknown provider %q: must be one of %s", provider, trimmedProviderList())
	}
	return provider, nil
}

// runAccountAddDispatch routes `boss account add` between the non-interactive
// flag path (--token / --credential-file, from BOS-160) and the interactive
// registration walkthroughs. Provider validation runs first so unknown or
// missing providers error before any RPC or subprocess.
func (g *group) runAccountAddDispatch(cmd *cobra.Command, args []string) error {
	provider, err := resolveAddProvider(cmd, args)
	if err != nil {
		return err
	}
	if provider == "claude" && cmd.Flags().Changed("codex-bin") {
		return errors.New("--codex-bin is codex only; use it with boss account add codex")
	}
	if cmd.Flags().Changed("upstream") || cmd.Flags().Changed("preset") {
		return g.runAccountAddUpstream(cmd, provider)
	}
	for _, flag := range []string{"base-url", "auth-scheme", "model", "model-map", "new-pool"} {
		if cmd.Flags().Changed(flag) {
			// Without --upstream or --preset the key would be stored as a
			// Claude token and sent to Anthropic.
			return fmt.Errorf("--%s needs --upstream or --preset", flag)
		}
	}
	// Non-interactive path: a credential source pins the BOS-160 flag behavior.
	if cmd.Flags().Changed("token") || cmd.Flags().Changed("credential-file") {
		return g.runAccountAdd(cmd, provider)
	}
	// Interactive path: drive the provider's registration flow.
	switch provider {
	case "claude":
		return g.runAccountAddClaude(cmd)
	case "codex", "antigravity", "grok":
		return g.runAccountAddInteractive(cmd, provider)
	default:
		// Unreachable: resolveAddProvider already rejected unknown providers.
		return fmt.Errorf("unknown provider %q", provider)
	}
}

func (g *group) runAccountAdd(cmd *cobra.Command, provider string) error {
	label, _ := cmd.Flags().GetString("label")
	if label == "" {
		return fmt.Errorf("--label is required")
	}

	credential, err := readCredentialFlag(cmd)
	if err != nil {
		return err
	}

	priority, _ := cmd.Flags().GetInt32("priority")

	req := &pb.AddAgentAccountRequest{
		Provider:   provider,
		Label:      label,
		Priority:   priority,
		Credential: credential,
	}

	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	account, err := c.AddAgentAccount(cmd.Context(), req)
	if err != nil {
		return fmt.Errorf("add account: %w", err)
	}
	// Never echo the credential — only the server-assigned metadata id.
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Added account %s\n", account.GetId())
	return nil
}

// accountRefresher is the narrow client surface `boss account refresh` needs.
// The real client satisfies it; tests inject a fake.
type accountRefresher interface {
	RefreshAgentAccount(ctx context.Context, req *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error)
}

func (g *group) runAccountRefresh(cmd *cobra.Command, id string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	// RefreshAgentAccount is on the client interface itself now (BOS-1142), so this
	// no longer needs a capability type-assertion.
	return accountRefresh(cmd, c, id)
}

func accountRefresh(cmd *cobra.Command, c accountRefresher, id string) error {
	credential, err := readCredentialFlag(cmd)
	if err != nil {
		return err
	}
	testAfterSave, _ := cmd.Flags().GetBool("test")
	resp, err := c.RefreshAgentAccount(cmd.Context(), &pb.RefreshAgentAccountRequest{
		Id:            id,
		Credential:    credential,
		TestAfterSave: testAfterSave,
	})
	if err != nil {
		return fmt.Errorf("refresh account: %w", err)
	}

	asJSON, _ := cmd.Flags().GetBool("json")
	if asJSON {
		out := struct {
			Account      accountJSON `json:"account"`
			LiveSmokeRan bool        `json:"live_smoke_ran"`
			Detail       string      `json:"detail"`
		}{
			Account:      accountToJSON(resp.GetAccount()),
			LiveSmokeRan: resp.GetLiveSmokeRan(),
			Detail:       resp.GetDetail(),
		}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal refresh result: %w", err)
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
		return nil
	}

	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Refreshed account %s\n", id)
	if testAfterSave && resp.GetDetail() != "" {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Detail: %s\n", resp.GetDetail())
	}
	return nil
}

func (g *group) runAccountUpdate(cmd *cobra.Command, id string) error {
	req := &pb.UpdateAgentAccountRequest{Id: id}
	anyChanged := false

	stringFlags := []struct {
		flag   string
		setter func(v string)
	}{
		{"label", func(v string) { req.Label = &v }},
		{"status", func(v string) { req.Status = &v }},
	}
	for _, sf := range stringFlags {
		if cmd.Flags().Changed(sf.flag) {
			v, _ := cmd.Flags().GetString(sf.flag)
			sf.setter(v)
			anyChanged = true
		}
	}

	if cmd.Flags().Changed("priority") {
		v, _ := cmd.Flags().GetInt32("priority")
		req.Priority = &v
		anyChanged = true
	}
	if cmd.Flags().Changed("allowed-models") {
		v, _ := cmd.Flags().GetStringSlice("allowed-models")
		req.AllowedModels = v
		anyChanged = true
	}

	if !anyChanged {
		return fmt.Errorf("no flags provided — use --label, --priority, --status, or --allowed-models")
	}

	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	if _, err := c.UpdateAgentAccount(cmd.Context(), req); err != nil {
		return fmt.Errorf("update account: %w", err)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Updated account %s\n", id)
	return nil
}

// accountSwitcher is the narrow client surface `boss account switch` needs. The
// real client (client) satisfies it; tests inject a fake.
type accountSwitcher interface {
	SwitchSessionAgentAccount(ctx context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error)
}

// switchTargetAccountID maps the `<account>` positional arg to the account_id
// the daemon expects. The daemon treats an empty account_id as the system
// default (account 0), so the friendly sentinels below all resolve to "".
// Any other value is passed through verbatim as the account id (or label the
// daemon resolves).
func switchTargetAccountID(arg string) string {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "", "system-default", "system", "default", "none", "0":
		return ""
	default:
		return arg
	}
}

// runAccountSwitch is the cobra RunE for `boss account switch <session> [<account>]`.
func (g *group) runAccountSwitch(cmd *cobra.Command, args []string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return accountSwitch(cmd, c, args[0], args[1:]...)
}

// accountSwitch stops the session's live chat, rebinds it to the chosen
// account, and respawns with resume. It is split from runAccountSwitch so tests
// can drive it with a fake accountSwitcher without a live daemon. accountArgs
// is the positional <account>: one value, or none when --subagent-pool stands in.
func accountSwitch(cmd *cobra.Command, c accountSwitcher, sessionArg string, accountArgs ...string) error {
	accountArg := ""
	if len(accountArgs) > 0 {
		accountArg = accountArgs[0]
	}
	req := &pb.SwitchSessionAgentAccountRequest{
		SessionId: sessionArg,
		AccountId: switchTargetAccountID(accountArg),
	}
	isPoolChange, err := subagentPoolRequest(cmd, req, accountArg, len(accountArgs) > 0)
	if err != nil {
		return err
	}
	if force, _ := cmd.Flags().GetBool("force"); force {
		req.Force = true
	}
	// Only pin a specific chat when --chat is given; otherwise leave nil so the
	// daemon targets the session's primary live chat.
	if cmd.Flags().Changed("chat") {
		chat, _ := cmd.Flags().GetString("chat")
		req.AgentSessionId = proto.String(chat)
	}

	resp, err := c.SwitchSessionAgentAccount(cmd.Context(), req)
	if err != nil {
		// The daemon's mid-turn rejection is FailedPrecondition and its message
		// already asks to confirm/--force; surface it cleanly. Add the --force
		// nudge when the caller has not already passed it.
		if force, _ := cmd.Flags().GetBool("force"); rpcerr.KindOf(err) == rpcerr.FailedPrecondition && !force {
			return fmt.Errorf("switch account: %w\nre-run with --force to interrupt a mid-turn (WORKING) chat", err)
		}
		return fmt.Errorf("switch account: %w", err)
	}
	notice := resp.GetNoticeText()
	if isPoolChange {
		notice = subagentSwitchNotice(notice)
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), notice)
	return nil
}

func (g *group) runAccountTest(cmd *cobra.Command, id string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	resp, err := c.TestAgentAccount(cmd.Context(), id)
	if err != nil {
		return fmt.Errorf("test account: %w", err)
	}

	asJSON, _ := cmd.Flags().GetBool("json")
	if asJSON {
		out := struct {
			Account      accountJSON `json:"account"`
			LiveSmokeRan bool        `json:"live_smoke_ran"`
			Detail       string      `json:"detail"`
		}{
			Account:      accountToJSON(resp.GetAccount()),
			LiveSmokeRan: resp.GetLiveSmokeRan(),
			Detail:       resp.GetDetail(),
		}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal test result: %w", err)
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
		return nil
	}

	acct := resp.GetAccount()
	result := "ok"
	if acct.GetLastTestError() != "" {
		result = "error: " + acct.GetLastTestError()
	}
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "Account %s: %s\n", id, result)
	_, _ = fmt.Fprintf(out, "Provider check ran: %s\n", cliutil.BoolLabel(resp.GetLiveSmokeRan()))
	if detail := resp.GetDetail(); detail != "" {
		_, _ = fmt.Fprintf(out, "Detail: %s\n", detail)
	}
	if remedy, ok := display.RefreshFailureRemedy(acct.GetAuthCheck().GetFailureClass(), id); ok {
		_, _ = fmt.Fprintf(out, "Remedy: %s\n", remedy)
	}
	return nil
}

// readCredentialFlag resolves the credential blob for `account add`. The token
// is sourced ONLY from --token, --credential-file (a path, or "-" for stdin);
// it is never echoed. Exactly one source must be provided.
func readCredentialFlag(cmd *cobra.Command) ([]byte, error) {
	tokenSet := cmd.Flags().Changed("token")
	fileSet := cmd.Flags().Changed("credential-file")

	if tokenSet && fileSet {
		return nil, fmt.Errorf("cannot use both --token and --credential-file")
	}
	if !tokenSet && !fileSet {
		return nil, fmt.Errorf("a credential source is required: one of --token or --credential-file (use --credential-file - for stdin)")
	}

	if tokenSet {
		v, _ := cmd.Flags().GetString("token")
		if v == "" {
			return nil, fmt.Errorf("--token must not be empty")
		}
		return []byte(v), nil
	}

	path, _ := cmd.Flags().GetString("credential-file")
	if path == "-" {
		b, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("read credential from stdin: %w", err)
		}
		return b, nil
	}
	// #nosec G304 -- reads the operator-supplied --credential-file; reading the named file is the feature, operator/local-trust, secret-adjacent.
	// owner=@recurser review-by=2027-01-18 issue=BOS-28
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read credential file: %w", err)
	}
	return b, nil
}

// trimmedProviderList renders the accepted providers for help text.
func trimmedProviderList() string {
	return strings.Join([]string{"antigravity", "claude", "codex", "grok"}, "|")
}

// Client is the account command group's transport surface.
type Client interface {
	ListAgentAccounts(context.Context, string, bool) ([]*pb.AgentAccount, error)
	AddAgentAccount(context.Context, *pb.AddAgentAccountRequest) (*pb.AgentAccount, error)
	RefreshAgentAccount(context.Context, *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error)
	UpdateAgentAccount(context.Context, *pb.UpdateAgentAccountRequest) (*pb.AgentAccount, error)
	RemoveAgentAccount(context.Context, string, pb.SyncedAgentAccountRemovalScope) error
	TestAgentAccount(context.Context, string) (*pb.TestAgentAccountResponse, error)
	SwitchSessionAgentAccount(context.Context, *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error)
}
type group struct {
	servicePath     func() string
	newClient       cliutil.ClientFactory[Client]
	syncedRegistry  SyncedRegistryFactory
	remoteURL       func(*cobra.Command) string
	hostDestination func(*cobra.Command) string
}
