package accounts

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/recurser/boss/internal/domain/rpc"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/display"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/telemetry"
)

// emptyAccountsMessage is the exact empty-state sentence for the accounts list.
// Kept as a constant so a test can assert the wording verbatim (BOS-265).
const emptyAccountsMessage = "No managed accounts yet. Add one to let Bossanova rotate credentials automatically."

// --- Messages ---

// AgentAccountsLoadedMsg carries the result of ListAgentAccounts.
type AgentAccountsLoadedMsg struct {
	Accounts []*pb.AgentAccount
	Err      error

	// refresh marks this result as the answer to a manual [r] usage refresh
	// (refreshAccountsCmd) rather than the Init load or a post-action
	// re-fetch. Provenance has to ride ON the message: m.refreshing is shared
	// model state, and several commands produce this same message type, so an
	// unrelated load landing while [r] is in flight would otherwise consume
	// the flag — reporting that load as account_refreshed (with its status,
	// not the refresh's) and leaving the real refresh result silent.
	Refresh bool
}

// accountTestedMsg carries the result of a live TestAgentAccount RPC.
type accountTestedMsg struct {
	id     string
	detail string
	err    error
}

// --- Accounts List Model ---

// AgentAccountsListModel lists the managed provider accounts used by credential
// rotation (BOS-157). It is the entry point of the TUI account-management epic
// (BOS-265): read-only list + navigation, with row actions owned by sibling
// tickets degrading to a "coming soon" status line. `[t]est` is wired live
// against the existing TestAgentAccount RPC.
//
// Structurally it mirrors CronListModel (a daemon-backed ui.Table view with
// a returnView, loading/empty/error states, and a confirm prompt) minus the
// poll loop: accounts change only via explicit user action, so it fetches once
// in Init and re-fetches after a live test completes.
type AgentAccountsListModel struct {
	client    ListClient
	ctx       context.Context
	telemetry telemetry.Client

	accounts []*pb.AgentAccount

	table  ui.Table
	err    error
	cancel bool

	returnView ui.View
	// highlightAgentAccountID is the account the caret lands on when accounts next
	// load, so a return from an account's edit or reauthentication keeps that
	// row selected; cleared after the first load.
	highlightAgentAccountID string

	loading bool
	spinner spinner.Model

	// refreshing is set while a manual usage refresh (ListAgentAccounts with
	// refresh=true, which re-probes every account's utilization on the daemon)
	// is in flight. Set on 'r' press, cleared on the resulting AgentAccountsLoadedMsg.
	refreshing bool

	// testing tracks account IDs whose TestAgentAccount RPC is in flight so the
	// row can show a spinner. Set on 't' press, cleared on accountTestedMsg.
	testing map[string]bool

	// disabling / removing track account IDs whose disable-or-enable
	// (UpdateAgentAccount) / remove (RemoveAgentAccount) RPC is in flight so the row shows
	// a per-row pending status (BOS-268). Mirrors cron_list's deleting map.
	disabling map[string]bool
	removing  map[string]bool

	// reauthing tracks account IDs whose in-place reauthentication has been
	// dispatched. The dispatch is a view switch rather than an RPC, and the
	// switch is delivered as a message, so a second keypress in the same frame
	// would otherwise start a second isolated device login against the same
	// account. This model is rebuilt when the flow returns, so the flag never
	// has to be cleared.
	reauthing map[string]bool

	// confirm gates the destructive/semi-destructive disable+remove prompts
	// through the shared value-safe confirmPrompt (BOS-268), mirroring
	// cron_list.go. Polling is not used here, but the confirm still suppresses
	// normal key handling while active.
	confirm ui.ConfirmPrompt
	// confirmAccountID / confirmRemoving record which account and operation the
	// active confirm targets so the per-row pending flip (disabling vs removing)
	// can be set on the confirm keystroke — the confirmPrompt itself holds no
	// model state (mirrors cron_list re-deriving the id on confirm).
	confirmAccountID string
	confirmRemoving  bool

	choice          ui.ChoicePrompt
	choiceAccountID string

	// sessions is a best-effort snapshot loaded once in Init (batched alongside
	// fetchAccounts) so disable/remove prompts can state how many live chats are
	// bound to the target account. sessionsKnown gates the count: when false
	// (never loaded or errored) the prompt copy degrades to a generic warning
	// rather than claiming zero.
	sessions      []*pb.Session
	sessionsKnown bool

	// sync is the hosted synced-registry snapshot the SYNC column and the
	// link-suggestion footer are built from (BOS-2256). It is loaded beside
	// the accounts and again on [r]; without a client it stays unknown.
	sync syncRegistry

	// transient status toast
	status    string
	statusErr bool
	statusAt  time.Time

	width  int
	height int
}

// NewAgentAccountsListModel constructs an AgentAccountsListModel wired to the daemon
// client. It starts in the loading state; Init fetches the account list.
func NewAgentAccountsListModel(c ListClient, ctx context.Context) AgentAccountsListModel {
	return AgentAccountsListModel{
		client:    c,
		ctx:       ctx,
		testing:   make(map[string]bool),
		disabling: make(map[string]bool),
		removing:  make(map[string]bool),
		reauthing: make(map[string]bool),
		spinner:   ui.NewStatusSpinner(),
		table:     ui.NewBossTable(nil, nil, 0),
		loading:   true,
	}
}

// SetTelemetry installs a telemetry client for completed account actions.
func (m *AgentAccountsListModel) SetTelemetry(client telemetry.Client) {
	m.telemetry = client
}

// Cancelled reports whether the user dismissed the accounts view.
func (m AgentAccountsListModel) Cancelled() bool { return m.cancel }

func (m AgentAccountsListModel) Init() tea.Cmd {
	// Batch a one-shot ListSessions alongside the account fetch so the
	// disable/remove prompts (BOS-268) can state how many live chats are bound
	// to the target account. The session snapshot is advisory; a failed fetch
	// degrades the prompt to a generic warning (see sessionsLoadedMsg).
	return tea.Batch(m.fetchAccounts(), m.fetchSessions(), m.sync.fetchCmd(m.ctx), m.spinner.Tick)
}

// --- Commands ---

func (m AgentAccountsListModel) fetchAccounts() tea.Cmd {
	return func() tea.Msg {
		accounts, err := m.client.ListAgentAccounts(m.ctx, "", false)
		return AgentAccountsLoadedMsg{Accounts: accounts, Err: err}
	}
}

// fetchSessions loads the daemon's current sessions once so bound-session
// counts can be computed client-side (no dedicated RPC exists). Errors are
// non-fatal: sessionsKnown stays false and prompt copy degrades to generic.
func (m AgentAccountsListModel) fetchSessions() tea.Cmd {
	return func() tea.Msg {
		sessions, err := m.client.ListSessions(m.ctx, &pb.ListSessionsRequest{}, rpc.SessionReadOptions{})
		return sessionsLoadedMsg{sessions: sessions, err: err}
	}
}

// refreshAccountsCmd re-lists with refresh=true so the daemon re-probes every
// account's usage snapshot before returning, then reloads via AgentAccountsLoadedMsg.
func (m AgentAccountsListModel) refreshAccountsCmd() tea.Cmd {
	return func() tea.Msg {
		accounts, err := m.client.ListAgentAccounts(m.ctx, "", true)
		return AgentAccountsLoadedMsg{Accounts: accounts, Err: err, Refresh: true}
	}
}

func (m AgentAccountsListModel) testAccountCmd(id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := m.client.TestAgentAccount(m.ctx, id)
		if err != nil {
			return accountTestedMsg{id: id, err: err}
		}
		return accountTestedMsg{id: id, detail: resp.GetDetail()}
	}
}

// --- Update ---

func (m AgentAccountsListModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case AgentAccountsLoadedMsg:
		m.applyAccountsLoaded(msg)
		return m, nil

	case accountTestedMsg:
		delete(m.testing, msg.id)
		// CREDENTIAL SAFETY: on a failed live smoke test the daemon returns
		// Detail byte-identical to last_test_error (recordAndRespond →
		// err.Error()), which can carry secret-shaped material. Both the Detail
		// and the RPC-error text pass through maskTestError before the transient
		// status line, mirroring the account-detail screen — so maskTestError is
		// genuinely the ONLY path a last-test error reaches the screen.
		if msg.err != nil {
			m.setStatus("Test failed: "+maskTestError(ui.RPCStatusDetail(msg.err)), true)
		} else {
			detail := maskTestError(msg.detail)
			if detail == "" {
				detail = "Test complete."
			}
			m.setStatus(detail, false)
		}
		m.rebuildTable()
		// Re-fetch so health / last-test cells reflect the test outcome.
		return m, m.fetchAccounts()

	case sessionsLoadedMsg:
		// Advisory bound-session snapshot for the disable/remove prompts. On
		// error, leave sessionsKnown false so prompt copy stays generic.
		if msg.err != nil {
			m.sessionsKnown = false
			m.sessions = nil
		} else {
			m.sessions = msg.sessions
			m.sessionsKnown = true
		}
		return m, nil

	case syncedRegistryLoadedMsg:
		m.sync.apply(msg)
		m.rebuildTable()
		return m, nil

	case AgentAccountStatusUpdatedMsg:
		// Clear the in-flight disable/enable pending and reconcile from a fresh
		// ListAgentAccounts so the STATUS cell reflects the persisted status.
		delete(m.disabling, msg.ID)
		// account_enabled / account_disabled is captured at the app root
		// (App.handleAccountStatusResult), not here: [esc] is accepted while
		// the flip is in flight, and once App routes away this handler never
		// runs. See the note above the root handlers in app_handlers.go.
		if msg.Err != nil {
			m.setStatus(ui.RPCStatusMessage("Status update failed", msg.Err), true)
			m.rebuildTable()
			return m, nil
		}
		if msg.Status == AgentAccountStatusDisabled {
			m.setStatus("Account disabled.", false)
		} else {
			m.setStatus("Account enabled.", false)
		}
		m.rebuildTable()
		return m, m.fetchAccounts()

	case AgentAccountRemovedMsg:
		delete(m.removing, msg.ID)
		// account_removed is captured at the app root
		// (App.handleAccountRemoveResult) for the same reason as the status
		// flip above, and so the list and the edit screen — which both handle
		// this message — cannot double-count it.
		if msg.Err != nil {
			m.setStatus(ui.RPCStatusMessage("Remove failed", msg.Err), true)
			m.rebuildTable()
			return m, nil
		}
		m.setStatus("Account removed.", false)
		m.rebuildTable()
		return m, m.fetchAccounts()

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		// Keep animating while the initial load, a manual refresh, or any
		// per-row test / disable / remove is active.
		if m.loading || m.refreshing || len(m.testing) > 0 || len(m.disabling) > 0 || len(m.removing) > 0 {
			m.rebuildTable()
		}
		return m, cmd

	case tea.KeyMsg:
		if m.confirm.Active {
			return m.updateConfirm(msg)
		}
		if m.choice.Active {
			return m.updateChoice(msg)
		}
		return m.updateNormal(msg)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.rebuildTable()
		return m, nil
	}

	// Forward non-key messages (mouse, resize, focus, …) to the table.
	updated, cmd := m.table.Update(msg)
	m.table = updated
	return m, cmd
}

func (m AgentAccountsListModel) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "e", "enter":
		// Open the per-account inline-edit form (BOS-266), handing off the
		// selected account and asking it to return here on esc. e and enter are
		// combined into a single edit action (mirroring the cron list), so there
		// is no separate read-only detail screen.
		acct := m.selectedAccount()
		if acct == nil {
			return m, nil
		}
		return m, func() tea.Msg {
			return ui.SwitchViewMsg{
				View:       ui.ViewAgentAccountEdit,
				Account:    acct,
				ReturnView: ui.ViewAgentAccounts,
			}
		}

	case "a":
		// Launch the native add-account flow (BOS-267): a provider chooser
		// (claude | codex) then the reused accountflow walkthrough. On completion
		// the app returns to a refreshed accounts list so the new account appears.
		return m, func() tea.Msg {
			return ui.SwitchViewMsg{
				View:       ui.ViewAgentAccountRegister,
				ReturnView: ui.ViewAgentAccounts,
			}
		}

	case "t":
		// Wired live: the TestAgentAccount RPC and its result data already exist,
		// so this action is demonstrably functional (BOS-265 default).
		acct := m.selectedAccount()
		if acct == nil {
			return m, nil
		}
		id := acct.GetId()
		m.testing[id] = true
		m.rebuildTable()
		return m, m.testAccountCmd(id)

	case "R":
		// [R]eauth — replace this account's stored credential in place through a
		// fresh isolated device login (BOS-1142). Deliberately shift-R, kept
		// distinct from the lowercase [r]efresh-usage key: refresh re-probes
		// usage read-only and touches no credential, while this one reauthenticates.
		// Collapsing the two would make a routine usage probe capable of
		// replacing a credential.
		acct := m.selectedAccount()
		if acct == nil {
			return m, nil
		}
		id := acct.GetId()
		// One dispatch per row. The action leaves this view, so a second press
		// before the switch lands would open a second device login.
		if m.reauthing[id] {
			return m, nil
		}
		// The device login is provider-specific and only Codex is implemented.
		// Refuse in place with the alternative named, rather than opening a flow
		// that would fail after the operator has already been sent to a browser.
		if !accountReauthSupported(acct) {
			m.setStatus(accountReauthUnsupportedStatus(acct.GetProvider()), true)
			return m, nil
		}
		provider := acct.GetProvider()
		m.reauthing[id] = true
		return m, func() tea.Msg {
			return ui.SwitchViewMsg{
				View:            ui.ViewAgentAccountRegister,
				ReauthAccountID: id,
				ReauthProvider:  provider,
				ReturnView:      ui.ViewAgentAccounts,
			}
		}

	case "space":
		// [space] toggle disable/enable (BOS-392 unifies this with the cron
		// list's [space] toggle; behavior unchanged since BOS-268). Enabling
		// (active-ward) is a bare metadata flip with no warning. Disabling an
		// account bound to live sessions (or when the bound count is unknown)
		// goes through a confirm prompt; a known-unbound disable flips
		// immediately.
		acct := m.selectedAccount()
		if acct == nil {
			return m, nil
		}
		id := acct.GetId()
		// Ignore the key while a status flip or remove for this row is already
		// in flight, so a rapid second press can't dispatch a duplicate RPC
		// (the row is only refetched after the RPC returns). Mirrors the
		// m.refreshing guard on [r].
		if m.disabling[id] || m.removing[id] {
			return m, nil
		}
		if accountStatusLabel(acct) == AgentAccountStatusDisabled {
			m.disabling[id] = true
			m.setStatus("Enabling…", false)
			m.rebuildTable()
			return m, updateAccountStatusCmd(m.client, m.ctx, id, AgentAccountStatusActive)
		}
		count, known := boundSessionCount(m.sessions, m.sessionsKnown, id)
		if known && count == 0 {
			m.disabling[id] = true
			m.setStatus("Disabling…", false)
			m.rebuildTable()
			return m, updateAccountStatusCmd(m.client, m.ctx, id, AgentAccountStatusDisabled)
		}
		m.confirmAccountID = id
		m.confirmRemoving = false
		m.confirm = ui.NewConfirmPrompt(
			accountDisablePromptText(acct, count, known),
			updateAccountStatusCmd(m.client, m.ctx, id, AgentAccountStatusDisabled),
		)
		return m, nil

	case "d":
		// Remove account (BOS-268) — always behind a confirm because removal
		// purges the keyring credential and is irreversible. The prompt copy
		// escalates and recommends disable over remove when the account is bound
		// to live sessions.
		acct := m.selectedAccount()
		if acct == nil {
			return m, nil
		}
		id := acct.GetId()
		// Ignore the key while a status flip or remove for this row is already
		// in flight (see [space]); prevents a second confirm firing a duplicate
		// RemoveAgentAccount and the misleading post-removal error toast.
		if m.disabling[id] || m.removing[id] {
			return m, nil
		}
		count, known := boundSessionCount(m.sessions, m.sessionsKnown, id)
		if isSyncedAccount(acct) {
			m.choiceAccountID = id
			m.choice = newAccountRemoveChoicePrompt(m.client, m.ctx, acct, count, known)
			return m, nil
		}
		m.confirmAccountID = id
		m.confirmRemoving = true
		m.confirm = ui.NewConfirmPrompt(
			accountRemovePromptText(acct, count, known),
			removeAccountCmd(m.client, m.ctx, id, pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_UNSPECIFIED),
		)
		return m, nil

	case "r":
		// Manually refresh utilization: re-list with refresh=true so the daemon
		// re-probes every account's usage snapshot (distinct from [t]est, which
		// only runs a per-account credential smoke test). No-op while a refresh
		// is already in flight.
		if m.refreshing {
			return m, nil
		}
		m.refreshing = true
		m.setStatus("Refreshing usage…", false)
		m.rebuildTable()
		// The spinner is already ticking (started in Init and self-perpetuating
		// via the TickMsg handler), so only the refresh RPCs need to fire here.
		return m, tea.Batch(m.refreshAccountsCmd(), m.sync.fetchCmd(m.ctx))

	case "esc":
		m.cancel = true
		return m, nil
	}

	// Forward to the table for navigation.
	updated, cmd := m.table.Update(msg)
	m.table = updated
	return m, cmd
}

// updateConfirm routes a key to the active disable/remove confirm prompt. On
// confirm it flips the matching per-row pending (disabling vs removing) before
// the action command runs; on dismiss (n/esc) no RPC fires. Mirrors
// cron_list.go's confirm handling.
func (m AgentAccountsListModel) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	confirmed := msg.String() == "y" || msg.String() == "enter"
	id := m.confirmAccountID
	removing := m.confirmRemoving

	var cmd tea.Cmd
	m.confirm, cmd = m.confirm.Update(msg)
	if cmd != nil && confirmed && id != "" {
		if removing {
			m.removing[id] = true
		} else {
			m.disabling[id] = true
		}
		m.rebuildTable()
	}
	return m, cmd
}

func (m *AgentAccountsListModel) applyAccountsLoaded(msg AgentAccountsLoadedMsg) {
	m.loading = false
	// Only a *manual* usage refresh is a user action worth an event; the
	// initial Init load and the post-action re-fetches are not. Which one
	// this is comes off msg.Refresh, never off m.refreshing: the flag is
	// shared, so keying on it would let an unrelated load that merely
	// happened to land first consume the in-flight refresh — clearing the
	// spinner early, attributing that load's status to account_refreshed,
	// and emitting nothing at all when the real refresh returned.
	// account_refreshed itself is captured at the app root
	// (App.handleAccountsLoadedResult), which keys off the same msg.Refresh
	// flag: [esc] is unguarded here too, so a refresh the operator walked
	// away from must still report. Clearing the in-flight flag stays here —
	// it is this model's own spinner state.
	if msg.Refresh {
		m.refreshing = false
	}
	if msg.Err != nil {
		m.err = msg.Err
		if msg.Refresh {
			m.setStatus(ui.RPCStatusMessage("Usage refresh failed", msg.Err), true)
		}
		return
	}
	m.err = nil
	m.accounts = msg.Accounts
	m.rebuildTable()
	m.applyHighlight()
	if msg.Refresh {
		m.setStatus("Usage refreshed.", false)
	}
}

func (m AgentAccountsListModel) updateChoice(msg tea.KeyMsg) (AgentAccountsListModel, tea.Cmd) {
	id := m.choiceAccountID

	var cmd tea.Cmd
	m.choice, cmd = m.choice.Update(msg)
	if !m.choice.Active {
		m.choiceAccountID = ""
	}
	if cmd != nil && id != "" {
		m.removing[id] = true
		m.rebuildTable()
	}
	return m, cmd
}

// --- Helpers ---

func (m *AgentAccountsListModel) setStatus(s string, isErr bool) {
	m.status = s
	m.statusErr = isErr
	m.statusAt = time.Now()
}

// applyHighlight puts the caret on the requested account once, if listed.
func (m *AgentAccountsListModel) applyHighlight() {
	if id := m.highlightAgentAccountID; id != "" {
		if i := slices.IndexFunc(m.accounts, func(a *pb.AgentAccount) bool { return a.GetId() == id }); i >= 0 {
			m.table.SetCursor(i)
		}
		m.highlightAgentAccountID = ""
	}
}

func (m AgentAccountsListModel) selectedAccount() *pb.AgentAccount {
	i := m.table.Cursor()
	if i < 0 || i >= len(m.accounts) {
		return nil
	}
	return m.accounts[i]
}

func (m AgentAccountsListModel) tableHeight() int {
	actionLines := ui.ActionBarLineCount(m.width,
		[]string{"[e/enter]dit", "[a]dd", "[t]est", "[R]eauth", "[r]efresh", "[space] toggle", "[d] remove"},
		[]string{"[esc] back"},
	)
	footerLines := 0
	if footer := m.sync.renderSyncFooter(m.accounts, m.width); footer != "" {
		footerLines = lipgloss.Height(footer)
	}
	return ui.ClampedTableHeight(len(m.accounts), m.height, ui.BannerOverhead+1+ui.ActionBarPadY+actionLines+footerLines)
}

func (m *AgentAccountsListModel) rebuildTable() {
	if len(m.accounts) == 0 {
		m.table.SetRows(nil)
		m.table.SetColumns(nil)
		return
	}

	n := len(m.accounts)
	labels := make([]string, n)
	providers := make([]string, n)
	healths := make([]string, n)
	util5hs := make([]string, n)
	util7ds := make([]string, n)
	cooldowns := make([]string, n)
	syncs := make([]string, n)
	checks := make([]string, n)
	checkAges := make([]string, n)
	pendings := make([]string, n)

	now := time.Now()
	for i, a := range m.accounts {
		labels[i] = ui.AgentAccountRowLabel(a)
		syncs[i] = m.sync.cell(a)
		providers[i] = a.GetProvider()
		healths[i] = ui.AgentAccountHealthLabel(a)
		u := a.GetUsage()
		disabled := a.GetStatus() == "disabled"
		util5hs[i] = usageWindowBarCell(u, u.GetUtil_5H(), u.GetReset_5H(), now, disabled)
		util7ds[i] = usageWindowBarCell(u, u.GetUtil_7D(), u.GetReset_7D(), now, disabled)
		cooldowns[i] = accountCooldownCell(a, now)
		checks[i] = accountCheckMark(a)
		checkAges[i] = accountCheckAgeCell(a)
		if action := m.pendingAction(a); action != "" {
			pendings[i] = ui.RenderRowPendingStatus(m.spinner, action)
		}
	}

	// An in-flight action rides beside the label, so the column grows to fit it
	// rather than truncating the marker away.
	const labelCap = 30
	labelWidth := display.MaxColWidth("LABEL", labels, labelCap)
	for i, pending := range pendings {
		if pending != "" {
			labelWidth = max(labelWidth, min(lipgloss.Width(labels[i]), labelCap)+1+lipgloss.Width(pending))
		}
	}

	// Keep the account identity and actionable status at narrow widths. The
	// remaining diagnostics drop from the longest horizon to the shortest.
	rcols := []ui.ResponsiveColumn{
		{Col: ui.CursorColumn, Priority: 0, MinWidth: 1},
		{Col: table.Column{Title: "LABEL", Width: labelWidth + ui.TableColumnSep}, Priority: 0, MinWidth: 1},
		{Col: table.Column{Title: "PROVIDER", Width: display.MaxColWidth("PROVIDER", providers, 12) + ui.TableColumnSep}, Priority: 4, MinWidth: 1},
		{Col: table.Column{Title: "HEALTH", Width: display.MaxColWidth("HEALTH", healths, 10) + ui.TableColumnSep}, Priority: 1, MinWidth: 1},
		// CHECK drops just before HEALTH, never before it: the health fold
		// already refuses a dominant green once a check has failed, so the
		// narrowest terminals still carry the signal.
		{Col: table.Column{Title: "CHECK", Width: display.MaxColWidth("CHECK", checks, 5) + ui.TableColumnSep}, Priority: 4, MinWidth: 1},
		{Col: table.Column{Title: "CHECKED", Width: display.MaxColWidth("CHECKED", checkAges, 8) + ui.TableColumnSep}, Priority: 5, MinWidth: 1},
		{Col: table.Column{Title: "UTIL5H", Width: display.MaxColWidth("UTIL5H", util5hs, 24) + ui.TableColumnSep}, Priority: 1, MinWidth: 1},
		{Col: table.Column{Title: "UTIL7D", Width: display.MaxColWidth("UTIL7D", util7ds, 24) + ui.TableColumnSep}, Priority: 2, MinWidth: 1},
		{Col: table.Column{Title: "SYNC", Width: display.MaxColWidth("SYNC", syncs, 20) + ui.TableColumnSep}, Priority: 3, MinWidth: 1},
	}
	// COOLDOWN is declared last and only while some account is cooling down,
	// so leaving it out keeps every earlier column index aligned with the row.
	if slices.ContainsFunc(cooldowns, func(c string) bool { return c != "—" }) {
		rcols = append(rcols, ui.ResponsiveColumn{Col: table.Column{Title: "COOLDOWN", Width: display.MaxColWidth("COOLDOWN", cooldowns, 16) + ui.TableColumnSep}, Priority: 3, MinWidth: 1})
	}
	fitted := ui.FitColumnsIndexed(rcols, ui.FitAvailWidth(m.width, 1))
	cols := ui.FittedColumns(fitted)

	muted := lipgloss.NewStyle().Foreground(ui.ColorMuted)
	cursor := m.table.Cursor()
	rows := make([]table.Row, n)
	for i, a := range m.accounts {
		indicator := ""
		if i == cursor {
			indicator = ui.CursorChevron
		}

		// CREDENTIAL SAFETY: every cell below is derived solely from Account
		// metadata (label/provider/status/health/usage/cooldown). The
		// Account proto carries NO credential field — "NO credential field.
		// Ever." (proto/bossanova/v1/models.proto) — so this row-builder can
		// never render a secret, even accidentally.
		label, provider := labels[i], providers[i]
		health, cooldown := healths[i], cooldowns[i]
		check, checkAge := checks[i], checkAges[i]
		util5h, util7d := util5hs[i], util7ds[i]
		sync := syncs[i]

		disabled := a.GetStatus() == "disabled"
		if !disabled {
			// Colorize HEALTH only for enabled rows; a disabled row is muted
			// uniformly below (an inner color survives an outer muted style,
			// so pre-coloring a to-be-muted cell would leak the accent —
			// see cron_list BOS-313).
			health = accountHealthCellFor(a, health)
			check = accountCheckCell(check)
		}
		if disabled {
			label = muted.Render(label)
			provider = muted.Render(provider)
			health = muted.Render(health)
			check = muted.Render(check)
			checkAge = muted.Render(checkAge)
			// util5h / util7d arrive already muted (usageWindowBarCell).
			sync = muted.Render(sync)
			cooldown = muted.Render(cooldown)
		}
		// The muted row is the status signal, so an in-flight action rides on
		// the always-visible LABEL cell, after the mute so it stays highlighted.
		if pendings[i] != "" {
			label += " " + pendings[i]
		}

		rows[i] = ui.ProjectRow(fitted, table.Row{indicator, label, provider, health, check, checkAge, util5h, util7d, sync, cooldown})
	}

	ui.SetTableContent(&m.table, cols, rows)
	m.table.SetWidth(ui.ColumnsWidth(cols))
	m.table.SetHeight(m.tableHeight())

	// Clamp the cursor into range. SetRows lowers an out-of-range cursor but
	// leaves −1 (from a prior empty SetRows(nil)) untouched.
	newCursor := cursor
	if newCursor < 0 {
		newCursor = 0
	} else if newCursor >= n {
		newCursor = n - 1
	}
	m.table.SetCursor(newCursor)
}

// pendingAction names the row's in-flight action, or "" when none is. A status
// flip is named by its direction: a disabled account is being enabled.
func (m AgentAccountsListModel) pendingAction(a *pb.AgentAccount) string {
	id := a.GetId()
	switch {
	case m.removing[id]:
		return "removing"
	case m.disabling[id] && accountStatusLabel(a) == AgentAccountStatusDisabled:
		return "enabling"
	case m.disabling[id]:
		return "disabling"
	case m.testing[id]:
		return "testing"
	}
	return ""
}

// accountStatusLabel returns the display STATUS ("active" | "disabled"),
// defaulting to "active" when unset.
func accountStatusLabel(a *pb.AgentAccount) string {
	if a == nil || a.GetStatus() == "" {
		return "active"
	}
	return a.GetStatus()
}

// accountHealthCell colors a health label green ("ok") or red ("failed").
// Unknown values pass through uncolored.
func accountHealthCell(health string) string {
	switch health {
	case "ok":
		return ui.StyleStatusSuccess.Render(health)
	case "failed":
		return ui.StyleStatusDanger.Render(health)
	default:
		return health
	}
}

// usageSnapshotUnsupported reports whether a usage probe could not
// authoritatively determine utilization, so the cell renders an em dash instead
// of a fabricated number. It mirrors the CLI's usageSnapshotUnsupported
// (api/cli/account/account.go) and rotation.UsageSnapshotProbeUnavailable, which this
// package cannot import across the module boundary.
func usageSnapshotUnsupported(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "unsupported", "rate_limit_plan_status_unsupported",
		"unspecified", "rate_limit_plan_status_unspecified":
		return true
	default:
		return false
	}
}

// accountCooldownCell renders the COOLDOWN column: a relative future time while
// the account is cooling down, else an em dash.
func accountCooldownCell(a *pb.AgentAccount, now time.Time) string {
	ts := a.GetCooldownUntil()
	if ts == nil || !ts.AsTime().After(now) {
		return "—"
	}
	return ui.RelTimeFuture(ts.AsTime())
}

// --- View ---

func (m AgentAccountsListModel) View() tea.View {
	if m.err != nil {
		return tea.NewView(
			ui.RenderError(ui.RPCErrorMessage(m.err), m.width) + "\n" +
				ui.StyleActionBar.Render("[esc] back"),
		)
	}

	var b strings.Builder

	if m.loading {
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(
			strings.TrimRight(m.spinner.View(), " ") + " Loading accounts…",
		))
		b.WriteString("\n")
		b.WriteString(ui.StyleActionBar.Render("[esc] back"))
		return tea.NewView(b.String())
	}

	if len(m.accounts) == 0 {
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(emptyAccountsMessage))
		b.WriteString("\n")
		b.WriteString(ui.ActionBarWidth(m.width,
			[]string{"[a]dd"},
			[]string{"[esc] back"},
		))
		return tea.NewView(b.String())
	}

	b.WriteString(lipgloss.NewStyle().Padding(0, 1).Render(m.table.View()))
	b.WriteString("\n")

	if m.confirm.Active {
		b.WriteString("\n")
		b.WriteString(m.confirm.Footer(m.width))
		return tea.NewView(b.String())
	}
	if m.choice.Active {
		b.WriteString("\n")
		b.WriteString(m.choice.Footer(m.width))
		return tea.NewView(b.String())
	}

	// While a manual refresh is in flight, show a persistent spinner line (a
	// usage re-probe can outlast the 5s transient-status window). Otherwise show
	// the transient status toast.
	if m.refreshing {
		b.WriteString("\n")
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(
			strings.TrimRight(m.spinner.View(), " ") + " Refreshing usage…",
		))
		b.WriteString("\n")
	} else if m.status != "" && time.Since(m.statusAt) < 5*time.Second {
		b.WriteString("\n")
		style := ui.StyleStatusInfo
		if m.statusErr {
			style = ui.StyleStatusDanger
		}
		b.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(style.Render(m.status)))
		b.WriteString("\n")
	}
	// Link suggestions are resolved in the web app (BOS-2256), so the hint
	// names where rather than offering a key.
	if footer := m.sync.renderSyncFooter(m.accounts, m.width); footer != "" {
		b.WriteString(footer)
		b.WriteString("\n")
	}
	if footer := renderSyncHoldFooter(m.selectedAccount(), m.width); footer != "" {
		b.WriteString(footer)
		b.WriteString("\n")
	}
	b.WriteString(ui.ActionBarWidth(m.width,
		[]string{"[e/enter]dit", "[a]dd", "[t]est", "[R]eauth", "[r]efresh", "[space] toggle", "[d] remove"},
		[]string{"[esc] back"},
	))

	return tea.NewView(b.String())
}
