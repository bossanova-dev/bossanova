// Package views implements the Bubbletea TUI for the boss CLI.
package tui

import (
	"context"
	"time"

	"github.com/recurser/boss/api/tui/home"
	"github.com/recurser/boss/internal/homeprocess"

	"github.com/recurser/boss/api/tui/attach"
	"github.com/recurser/boss/internal/attachprocess"

	"github.com/recurser/boss/api/tui/chatpicker"
	"github.com/recurser/boss/api/tui/chattrash"
	"github.com/recurser/boss/api/tui/devicejoin"
	"github.com/recurser/boss/api/tui/recoveryprompt"

	"github.com/recurser/boss/api/tui/newsession"

	"github.com/recurser/boss/api/tui/settings"

	"github.com/recurser/boss/api/tui/repos"

	"github.com/recurser/boss/api/tui/accounts"

	"github.com/recurser/boss/api/tui/ui"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/internal/auth"

	bosspty "github.com/recurser/boss/internal/pty"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/telemetry"
)

// App is the root Bubbletea model that manages view routing and shared state.
type App struct {
	focused           bool
	client            Client
	homeRuntime       home.Runtime
	authChanges       *authChangeQueue
	auth              *auth.Manager
	telemetry         telemetry.Client
	afterAuth         loginCompleteHook
	cloudAccess       CloudAccessClient
	checkoutReturnURL string
	checkoutCancelURL string
	subscriptionURL   string
	userSettings      config.Settings
	startedAt         time.Time
	ctx               context.Context
	ptyManager        *bosspty.Manager
	// supervisionProbe is copied into every rebuilt Home (newHomeModel).
	supervisionProbe DaemonSupervisionProbe
	// committedConfig is copied into every RepoAddModel (newRepoAddModel).
	committedConfig   repos.CommittedConfigApplier
	localLinearLabels bool
	activeView        ui.View
	// isLive says that the daemon reports changes, so views read on those.
	isLive                bool
	home                  HomeModel
	newSession            newsession.Model
	chatPicker            chatpicker.Model
	repoAdd               repos.RepoAddModel
	repoAddCompleting     bool
	repoList              repos.RepoListModel
	repoSetup             repos.RepoSetupModel
	repoSettings          repos.RepoSettingsModel
	sessionSettings       settings.SessionSettingsModel
	reviewQueue           ReviewQueueModel
	reviewQueueSort       pb.ReviewQueueSort
	trash                 TrashModel
	chatTrash             chattrash.Model
	settings              settings.Model
	generalSettings       settings.GeneralSettingsModel
	securityAccess        settings.SecurityModel
	addAgent              settings.AddAgentModel
	attach                attach.Model
	login                 LoginModel
	bugReport             BugReportModel
	deviceJoin            devicejoin.Model
	shownDeviceJoins      map[string]bool
	deviceJoinPollStopped bool
	recoveryPrompt        recoveryprompt.Model
	// recoveryPromptShown latches the recovery-phrase pop-up to once per run:
	// Later means "not now", and the next TUI start asks again.
	recoveryPromptShown bool
	cronList            CronListModel
	cronForm            CronFormModel
	accountsList        accounts.AgentAccountsListModel
	accountEdit         accounts.AgentAccountEditModel
	accountRegister     accounts.AgentAccountRegisterModel
	onboarding          OnboardingModel
	// toast is a single-slot, non-blocking notice line rendered under the
	// banner (currently: automatic account rotations, BOS-176).
	toast ui.ToastModel
	// approvalWait is the local daemon's sanitised sentence about its own
	// request to join the device roster; "" when it reports none.
	approvalWait            string
	approvalWaitPollStopped bool
	// rotationSeen tracks the newest rotation-event id per session so a new
	// rotation decision can be detected across refreshes and surfaced as a
	// toast. nil until the first session list is observed (seed pass).
	rotationSeen map[string]string
	// guestOfferCaptured latches the cloud_guest_offer_shown impression to one
	// per TUI session. It lives on App, not HomeModel, because Home is rebuilt
	// by newHomeModel every time the user navigates back to it — a latch there
	// would re-arm, and a session that visited Settings and returned would
	// report two impressions of the same offer (BOS-1260).
	guestOfferCaptured bool
	width              int
	height             int
	quitting           bool
}

// WithTelemetry installs a telemetry client for action-level view events.
func (a *App) WithTelemetry(client telemetry.Client) *App {
	a.telemetry = client
	return a
}

func (a *App) WithLoginCompleteHook(hook func(context.Context)) *App {
	a.afterAuth = hook
	return a
}

func (a *App) WithCloudAccessClient(c CloudAccessClient) *App {
	a.cloudAccess = c
	a.home.SetCloudSubscription(c, a.checkoutReturnURL, a.checkoutCancelURL)
	return a
}

// WithCheckoutURLs configures the CLI-tagged Stripe checkout return/cancel URLs
// that the login model passes into the cloud subscription flow.
func (a *App) WithCheckoutURLs(returnURL, cancelURL string) *App {
	a.checkoutReturnURL = returnURL
	a.checkoutCancelURL = cancelURL
	a.home.SetCloudSubscription(a.cloudAccess, returnURL, cancelURL)
	return a
}

// WithSubscriptionURL configures the CLI-tagged web subscription landing page.
func (a *App) WithSubscriptionURL(rawURL string) *App {
	a.subscriptionURL = rawURL
	return a
}

func (a *App) WithSettings(settings config.Settings) *App {
	a.userSettings = settings
	a.home.SetSettings(settings)
	return a
}

// WithDaemonSupervisionProbe registers the local daemon's supervision probe,
// which drives Home's unsupervised-daemon health line. Leave it unset (nil)
// when the TUI is driving another machine's daemon.
func (a *App) WithDaemonSupervisionProbe(probe DaemonSupervisionProbe) *App {
	a.supervisionProbe = probe
	a.home.SetDaemonSupervisionProbe(probe)
	return a
}

// WithCommittedConfigApplier installs the local committed-config applier used
// by the add-repository wizard after registration. Leave it unset (nil) when
// the TUI is driving a remote or SSH-host daemon.
func (a *App) WithCommittedConfigApplier(applier repos.CommittedConfigApplier) *App {
	a.committedConfig = applier
	return a
}

// WithLocalLinearLabels enables local-checkout Linear label resolution in the
// add-repository wizard. Leave disabled when driving a remote or SSH-host daemon.
func (a *App) WithLocalLinearLabels() *App {
	a.localLinearLabels = true
	return a
}

// NewApp creates a new App wired to the daemon client.
//
// Provider setup runs before the daemon is auto-started so plugin settings
// are current by the time bossd reads them.
func NewApp(c Client, authMgr *auth.Manager) App {
	ctx := context.Background()
	settings := config.DefaultSettings()
	runtime := homeprocess.System{}
	home := NewHomeModel(c, ctx, authMgr, runtime)
	authChanges := newAuthChangeQueue()
	home.AuthChanges = authChanges
	app := App{
		focused:      true,
		client:       c,
		homeRuntime:  runtime,
		authChanges:  authChanges,
		auth:         authMgr,
		ctx:          ctx,
		ptyManager:   bosspty.NewManager(),
		activeView:   ui.ViewHome,
		home:         home,
		userSettings: settings,
		// startedAt is the process-lifetime session epoch for the guest cloud
		// offer fatigue timer. It is captured once here and copied into every
		// Home model so navigating back to Home does not reset the clock.
		startedAt: home.StartedAt,
	}
	app.home.SetSettings(settings)
	return app
}

// SetInitialView overrides the default initial view before running the program.
func (a *App) SetInitialView(v ui.View) {
	a.activeView = v
	switch v {
	case ui.ViewNewSession:
		a.newSession = a.newSessionModel()
	case ui.ViewRepoAdd:
		a.repoAdd = a.newRepoAddModel()
	case ui.ViewRepoList:
		a.repoList = repos.NewRepoListModel(a.client, a.ctx)
	default:
	}
}

// SetAttachSession sets the session ID to attach to. Must be called after SetInitialView(ViewAttach).
func (a *App) SetAttachSession(sessionID, resumeID string) {
	a.attach = attach.NewModel(a.client, a.ctx, a.ptyManager, sessionID, resumeID, attachprocess.OS{})
	a.attach.SetTelemetry(a.telemetry)
}

// SetInitialRepoPath seeds the add-repository wizard with a checkout path to
// validate immediately on Init. Must be called after SetInitialView(ui.ViewRepoAdd).
func (a *App) SetInitialRepoPath(path string) {
	a.repoAdd.SetInitialPath(path)
}

// SetInitialAgent overrides the agent for new sessions created via the
// NewSession view. Empty means "use Settings.DefaultAgent" (the daemon
// falls back automatically).
func (a *App) SetInitialAgent(name string) {
	a.newSession.SetInitialAgent(name)
}

// SetInitialAgentAccount overrides the account for new sessions created via the
// NewSession view. Empty means "system default" (the daemon applies its
// default-account policy).
func (a *App) SetInitialAgentAccount(account string) {
	a.newSession.SetInitialAgentAccount(account)
}

func (a App) Init() tea.Cmd {
	var viewCmd tea.Cmd
	switch a.activeView {
	case ui.ViewNewSession:
		viewCmd = a.newSession.Init()
	case ui.ViewChatPicker:
		viewCmd = a.chatPicker.Init()
	case ui.ViewRepoAdd:
		viewCmd = a.repoAdd.Init()
	case ui.ViewRepoList:
		viewCmd = a.repoList.Init()
	case ui.ViewAttach:
		viewCmd = a.attach.Init()
	case ui.ViewOnboarding:
		viewCmd = a.onboarding.Init()
	default:
		viewCmd = a.home.Init()
	}
	cmds := []tea.Cmd{viewCmd, heartbeatTickCmd(), a.openLiveCmd()}
	if pollCmd := a.startDeviceJoinPoll(); pollCmd != nil {
		cmds = append(cmds, pollCmd)
	}
	if checkCmd := a.checkRecoveryPhraseCmd(); checkCmd != nil {
		cmds = append(cmds, checkCmd)
	}
	return tea.Batch(cmds...)
}

// Update is the root dispatcher's entry point: it runs updateRouted below and
// then makes the one App-level *observation* that must not live in a render
// function — the guest cloud offer impression.
//
// The wrapper exists because updateRouted returns from many separate arms. A
// capture appended to its fall-through tail would silently miss every message
// an early-returning arm consumes, and the session-list poll — one of exactly
// the messages that make the offer appear — is such an arm. Wrapping is the
// only shape that covers every return path without adding a nineteenth place
// to forget.
func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := a.updateRouted(msg)
	next, isApp := model.(App)
	if !isApp {
		return model, cmd
	}
	next.captureGuestCloudOffer()
	return next, cmd
}

// captureGuestCloudOffer emits cloud_guest_offer_shown at most once per TUI
// session, the first time Home's guest offer is genuinely on screen.
//
// The latch is set whether or not the capture reaches PostHog, because it
// records that the impression HAPPENED, not that it was reported: tracing is
// opt-in and the client is chosen once at launch, so a gated-off capture is
// not an impression waiting to be retried.
func (a *App) captureGuestCloudOffer() {
	if a.guestOfferCaptured || a.activeView != ui.ViewHome {
		return
	}
	if !a.home.GuestCloudOfferOnScreen() {
		return
	}
	a.guestOfferCaptured = true
	captureCloudConversionStep(a.ctx, a.telemetry, telemetry.EventCloudGuestOfferShown, tuiEntryPointHome)
}

// updateRouted is the root dispatcher: app-global message handling, then
// delegation to the active view.
//
// The three arm shapes below are load-bearing, and the difference between them
// is the whole reason this function is easy to break:
//
//   - Arms that `return` handle the message completely; the active view never
//     sees it. Their handlers return a value Update can return directly, so the
//     shape makes the consumption visible at the call site.
//   - Arms that call a `(tea.Cmd, bool)` handler return only when the handler
//     reports handled==true. A false means the message is app-relevant AND
//     view-relevant, so it must go on to delegateToActiveView.
//   - Arms that call a handler returning NOTHING ALWAYS fall through — such a
//     handler only does bookkeeping (a pointer receiver, mutating App state) or
//     observes (a value receiver, e.g. a telemetry capture), never consumption.
//     These FOURTEEN are the ONLY handlers with that shape; keeping it that way
//     is what lets a reader infer routing from the signature. They are: window
//     size; the picker's merge / switch-account / archive results; and the
//     long-running action results whose originating view accepts Esc while the
//     RPC is in flight — accounts load (manual refresh only), account status,
//     account remove, account-edit save, cron delete / update / run-now,
//     session restore / delete / delete-batch progress. Every one of that
//     second group is a telemetry capture rooted here precisely so escaping
//     mid-RPC cannot lose the event (BOS-683).
//
// Turning a fall-through arm into an unconditional return — or an always-returns
// arm into a fall-through — is a silent routing regression, not a compile error.
//
// Eighteen arms fall through in total — the fourteen never-returns ones above
// plus focus and blur bookkeeping and the two `(tea.Cmd, bool)` ones when
// they report handled==false.
// app_fallthrough_test.go pins the fall-through direction for every one of them,
// and it pins
// the consumption direction for the four that do not re-route (toastExpireMsg,
// heartbeatTickMsg, ctrl+c, and the stale-generation rejection);
// startSubscriptionFlowMsg is pinned by its own test in app_test.go. Three
// remain uncovered in the consumption direction — repoAddCompletedMsg,
// switchViewMsg and ctrl+g — because each re-routes activeView, which destroys
// the witness those tests rely on. Flipping one of those three to fall through
// is currently invisible.
func (a App) updateRouted(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Ctrl+X is an alias for Esc wherever the TUI treats Esc as "back one
	// level" (BOS-660). Rewriting the message here — before the toast, the
	// global chords and the active view — is what lets every existing Esc
	// branch inherit the alias without gaining a duplicate "ctrl+x" case.
	//
	// Narrowed to key presses at the call site so the alias reads as key
	// routing rather than a per-message hook; aliasCtrlXToEsc takes a pointer
	// receiver so this is a readability choice, not a load-bearing perf guard.
	if key, isKey := msg.(tea.KeyPressMsg); isKey {
		msg = a.aliasCtrlXToEsc(key)
	}

	// Route keys through the rotation toast first. It only consumes Esc while a
	// toast is visible, letting the operator dismiss the notice without also
	// triggering the active view's back action.
	if _, ok := msg.(tea.KeyPressMsg); ok {
		var consumed bool
		if a.toast, consumed = a.toast.Update(msg); consumed {
			return a, nil
		}
	}

	switch msg := msg.(type) {
	case tea.FocusMsg:
		a.focused = true
	case tea.BlurMsg:
		a.focused = false
	case ui.ToastExpireMsg:
		return a.handleToastExpire(msg)
	case sessionListMsg:
		if cmd, handled := a.handleSessionList(msg); handled {
			return a, cmd
		}
	case tea.WindowSizeMsg:
		a.handleWindowSize(msg)
	case daemonSupervisionMsg:
		// A probe Home issued can finish after the user has left Home. Route
		// it to the retained Home model so the answer is recorded (and its
		// in-flight mark cleared) and survives the next newHomeModel rebuild.
		return a.updateHome(msg)
	case logoutMsg:
		// Logout actions originate in Home but can finish while a modal is
		// active. Route the result to the retained Home model so a failed
		// logout clears logoutPending and remains visible after returning.
		return a.updateHome(msg)
	case ui.SessionTokenUnrevokedMsg:
		// Follows logoutMsg, once bossd has answered; keep it on the board.
		return a.updateHome(msg)
	case sessionRenamedMsg:
		// Same shape as logoutMsg: commitRename closes the editor before the
		// RPC returns, so the very next enter can switch to the chat picker
		// while the write is still in flight. Routing to the retained Home
		// model keeps the outcome — above all a "Rename failed", which is the
		// only report a failed rename ever gets — waiting on the board instead
		// of being dropped by whichever view happened to be active.
		return a.updateHome(msg)
	case setupCheckCountMsg:
		// Setup-check counts are fetched by Home but can finish while a modal
		// (such as ViewBugReport) is active. Route the result to the retained
		// Home model so the count updates and setupChecksFetching clears for
		// future polls.
		return a.updateHome(msg)
	case signOffBatchTickMsg:
		// A sign-off batch tick armed by Home can fire while another view is
		// active. Route it to the retained Home model so the pending batch
		// delivers and disarms instead of leaving future batches wedged,
		// without mutating Home's focus state or recording a stale
		// PendingAttentionSessionID that an off-Home FocusMsg would never clear.
		if a.activeView != ui.ViewHome {
			prevFocused := a.home.Focused
			a.home.Focused = true
			cmd := updateSub(&a.home, msg)
			a.home.Focused = prevFocused
			return a, cmd
		}
		return a.updateHome(msg)
	case tea.KeyMsg:
		if cmd, handled := a.handleGlobalKey(msg); handled {
			return a, cmd
		}
	case heartbeatTickMsg:
		return a, a.handleHeartbeat()
	case liveChangeMsg:
		return a.handleLiveChange(msg)
	case liveEndedMsg:
		return a.handleLiveEnded(msg)
	case liveRetryMsg:
		return a, a.openLiveCmd()
	case deviceJoinPollTickMsg:
		return a.handleDeviceJoinPollTick()
	case deviceJoinPollResultMsg:
		return a.handleDeviceJoinPollResult(msg)
	case ui.DeviceJoinClosedMsg:
		return a.handleDeviceJoinClosed(msg)
	case recoveryCheckResultMsg:
		return a.handleRecoveryCheckResult(msg)
	case recoveryPromptRetryMsg:
		return a.openRecoveryPrompt()
	case ui.RecoveryPromptClosedMsg:
		return a.handleRecoveryPromptClosed(msg)
	case ui.RepoAddCompletedMsg:
		return a.handleRepoAddCompleted(msg)
	case chatpicker.MergeResultMsg:
		a.handleMergeResult(msg)
	case chatpicker.SwitchAgentAccountResultMsg:
		a.handleSwitchAccountResult(msg)
	case chatpicker.ArchiveResultMsg:
		a.handleArchiveResult(msg)
	case ui.AttentionActionResultMsg:
		a.handleAttentionActionResult(msg)
	case accounts.AgentAccountsLoadedMsg:
		a.handleAccountsLoadedResult(msg)
	case accounts.AgentAccountStatusUpdatedMsg:
		a.handleAccountStatusResult(msg)
	case accounts.AgentAccountRemovedMsg:
		a.handleAccountRemoveResult(msg)
	case accounts.AgentAccountEditSavedMsg:
		a.handleAccountEditSavedResult(msg)
	case cronJobDeletedMsg:
		a.handleCronJobDeletedResult(msg)
	case cronJobUpdatedMsg:
		a.handleCronJobUpdatedResult(msg)
	case cronRunNowMsg:
		a.handleCronRunNowResult(msg)
	case sessionRestoredMsg:
		a.handleSessionRestoredResult(msg)
	case sessionDeletedMsg:
		a.handleSessionDeletedResult(msg)
	case deleteProgressMsg:
		a.handleDeleteProgressResult(msg)
	case ui.SwitchViewMsg:
		return a.handleSwitchView(msg)
	case startSubscriptionFlowMsg, repos.StartCloudMsg:
		return a.handleStartSubscriptionFlow()
	}

	// Mouse coordinates arrive in absolute screen space. The active view composes
	// its layout without knowing about the banner/toast chrome View prepends, so
	// translate into its content space here — App is the only place that knows
	// the chrome's height (BOS-512).
	//
	// Gated on the message type because Go evaluates arguments eagerly:
	// chromeHeight renders the banner (a per-character gradient) and the toast,
	// and every spinner tick, poll result and keypress would pay for it.
	if _, isMouse := msg.(tea.MouseMsg); isMouse {
		msg = translateMouseY(msg, a.chromeHeight())
	}

	return a.delegateToActiveView(msg)
}

// aliasCtrlXToEsc rewrites a bare ctrl+x key press into an Esc key press when
// the active view is a non-text back/cancel screen, and returns key untouched
// otherwise (BOS-660).
//
// The chord is matched on its full String() so only the exact `ctrl+x` is
// aliased: cmd+x, ctrl+shift+x and every other decorated variant fall through
// to the active view unchanged, as does ctrl+c (handled by handleGlobalKey).
//
// Presses only. A ctrl+x tea.KeyReleaseMsg would reach the views unaliased, but
// the program enables no keyboard enhancements, so releases are never delivered
// and no view handles them.
//
// Pointer receiver purely to avoid copying the ~20-sub-model App on the key
// path: this reads App and mutates nothing, and is NOT one of the Update-arm
// handler shapes the doc comment above describes.
func (a *App) aliasCtrlXToEsc(key tea.KeyPressMsg) tea.KeyPressMsg {
	if key.String() != "ctrl+x" {
		return key
	}
	if !a.backKeyAliasEligible() {
		return key
	}
	return tea.KeyPressMsg{Code: tea.KeyEsc}
}

// backKeyAliasEligible reports whether the App's current state is a non-text
// back/cancel screen, i.e. one where Esc means "go back one level" and nothing
// on screen can legitimately consume a raw ctrl+x.
//
// The switch is EXHAUSTIVE over View on purpose — no `default`, so the
// `exhaustive` linter (enabled in .golangci.yml) turns a newly added View into
// a build-gate failure rather than a silent opt-in. Fail-open was the obvious
// shape and it is the wrong one: a view that quietly becomes eligible starts
// cancelling out from under the cursor with no compile error, no lint error and
// no failing test, because app_ctrl_x_test.go can only cover the views that
// exist today. Adding a text input to a listed view still needs its arm
// widened; that part the tests do guard.
//
// Every text-entry arm delegates to a textEntryActive() method on the model
// that owns the state, rather than re-encoding that model's "not editing"
// sentinel here. Two views are excluded outright instead (ViewAttach and
// ViewOnboarding): those are view-wide exclusions, not text-entry ones.
func (a *App) backKeyAliasEligible() bool {
	switch a.activeView {
	case ui.ViewAttach:
		// Forward ctrl+x unchanged so tmux — not this model — can own it: the
		// detach binding lives in tmux's own root key table, and once the PTY is
		// attached the chord is consumed there without ever reaching App.Update.
		// On the pre-exec launch screen nothing is listening for it, so leaving
		// it unaliased makes it intentionally inert rather than a second way to
		// trigger attach's Esc branch (which bails out of the launch screen).
		return false
	case ui.ViewOnboarding:
		// Onboarding's Esc quits the program outright rather than going back a
		// level, and `x` is a live binding on that screen — so a brushed Ctrl
		// must not turn it into an exit.
		return false
	case ui.ViewNewSession:
		return !a.newSession.TextEntryActive()
	case ui.ViewReviewQueue:
		return !a.reviewQueue.TextEntryActive()
	case ui.ViewTrash:
		return !a.trash.TextEntryActive()
	case ui.ViewChatTrash:
		// A pure list screen: Esc goes back to the chat picker.
		return true
	case ui.ViewRepoAdd:
		return !a.repoAdd.TextEntryActive()
	case ui.ViewCronForm:
		return !a.cronForm.TextEntryActive()
	case ui.ViewBugReport:
		return !a.bugReport.TextEntryActive()
	case ui.ViewRepoSetup:
		return !a.repoSetup.TextEntryActive()
	case ui.ViewRepoSettings:
		return !a.repoSettings.TextEntryActive()
	case ui.ViewSessionSettings:
		return !a.sessionSettings.TextEntryActive()
	case ui.ViewGeneralSettings:
		return !a.generalSettings.TextEntryActive()
	case ui.ViewAddAgent:
		return !a.addAgent.TextEntryActive()
	case ui.ViewAgentAccountEdit:
		return !a.accountEdit.TextEntryActive()
	case ui.ViewAgentAccountRegister:
		return !a.accountRegister.TextEntryActive()
	case ui.ViewChatPicker:
		// The chat list is a pure list screen except while the inline [r]ename
		// prompt is open (BOS-836), where Esc cancels the edit and ctrl+x is a
		// line-editing key.
		return !a.chatPicker.TextEntryActive()
	case ui.ViewHome:
		// The session board is likewise a pure list screen except while the
		// hidden rename prompt, attention note, or slash filter is accepting text.
		return !a.home.TextEntryActive()
	case ui.ViewDeviceJoinPrompt:
		return true
	case ui.ViewRecoveryPrompt:
		return !a.recoveryPrompt.TextEntryActive()
	case ui.ViewRepoList, ui.ViewSettings, ui.ViewSecurityAccess, ui.ViewLogin,
		ui.ViewCron, ui.ViewAgentAccounts:
		// Pure list/hub screens: no text input, and Esc already means "back one
		// level" on each of them.
		return true
	}
	// Unreachable while the switch stays exhaustive; fail closed if it ever
	// stops being.
	return false
}

func (a App) View() tea.View {
	if a.quitting {
		return tea.NewView("")
	}

	// Reserve the approval notice's and rotation toast's lines out of the height
	// each view sizes its table against, so neither pushes the action bar
	// off-screen.
	// Value receiver: this shrinks only the frame being rendered (BOS-506).
	a.reserveHeight(a.approvalNoticeHeight() + a.toast.Height(a.width))

	v := a.renderActiveView()

	// Prepend the banner to every screen except during tea.Exec (AttachModel
	// returns empty content while Claude Code owns the terminal).
	if v.Content != "" {
		v.Content = a.chromePrefix() + "\n" + v.Content
	}

	v.AltScreen = true
	// Enable terminal focus reporting so Home can auto-open a chat that started
	// waiting while boss was in the background, the moment the user clicks its
	// OS notification and the terminal regains focus (BOS-459).
	v.ReportFocus = true
	return v
}
