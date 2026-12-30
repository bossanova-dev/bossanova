package settings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/recurser/boss/internal/adapter/cloudrpc"

	"github.com/recurser/boss/api/cli/cliutil"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/spf13/cobra"

	"github.com/recurser/boss/internal/auth"
	"github.com/recurser/boss/internal/recoveryflow"
	"github.com/recurser/bossalib/contract/cloud/cloudorigin"
	"github.com/recurser/bossalib/contract/cloud/freetier"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/telemetry"
)

func (g *Group) LoginCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "login",
		Short: "Log in to Bossanova cloud (WorkOS)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runLogin(cmd)
		},
	}
}

func (g *Group) LogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Log out and remove stored credentials",
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runLogout(cmd)
		},
	}
}

func (g *Group) AuthStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "auth-status",
		Short: "Show authentication status",
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runAuthStatus(cmd)
		},
	}
}

// defaultWorkOSClientID is the production WorkOS device-code client that
// `boss login` uses when BOSS_WORKOS_CLIENT_ID is unset. WorkOS client IDs
// are public; the secret is held by WorkOS. Override for staging.
const defaultWorkOSClientID = "client_01KP805YXXAMZSN2YB4NGXS9XB"

const cloudGateMessage = "Bossanova Cloud requires an active subscription.\nLocal sessions are still available."

type cloudAccessClient interface {
	GetCloudAccessStatus(ctx context.Context) (*pb.CloudAccessStatus, error)
	CreateCheckoutSession(ctx context.Context, returnURL, cancelURL string) (string, error)
	RefreshCloudEntitlements(ctx context.Context) (*pb.CloudAccessStatus, error)
	// ListOrganizations translates the WorkOS organization id a refused status
	// carries into the bosso-local mirror id the web subscribe route is keyed on.
	// It is declared here rather than reached for with a type assertion on the
	// concrete client: a client that cannot answer should fail to compile, not
	// silently send every refused login to the unscoped subscribe page.
	ListOrganizations(ctx context.Context) ([]*pb.Organization, error)
}

type appCloudAccessClient interface {
	cloudAccessClient
	CreateBillingPortalSession(ctx context.Context, returnURL string) (string, error)
}

type cloudGateError struct {
	status *pb.CloudAccessStatus
	err    error
}

func (e *cloudGateError) Error() string {
	if e != nil && e.err != nil {
		return fmt.Sprintf("Bossanova Cloud status unavailable: %v\nLocal sessions are still available.", e.err)
	}
	if e != nil && e.status.GetMessage() != "" {
		return cloudGateMessage + "\n" + e.status.GetMessage()
	}
	return cloudGateMessage
}

func IsCloudGateError(err error) bool {
	var gateErr *cloudGateError
	return errors.As(err, &gateErr)
}

func authConfig() auth.Config {
	return auth.Config{
		ClientID: envOr("BOSS_WORKOS_CLIENT_ID", defaultWorkOSClientID),
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func NewAuthManager(cmd *cobra.Command) (*auth.Manager, error) {
	var store auth.TokenStore
	explicitStore := false
	if override := resolveE2ETokenStore(); override != nil {
		// Only reachable under the `e2e` build tag; see authstore_e2e.go.
		store = override
		explicitStore = true
	} else {
		ks, err := auth.NewKeychainStore(AllowInsecureKeyring(cmd))
		if err != nil {
			return nil, fmt.Errorf("open keychain: %w", err)
		}
		store = ks
	}

	cfg := authConfig()
	if cfg.ClientID == "" {
		return nil, fmt.Errorf("BOSS_WORKOS_CLIENT_ID must be set for cloud authentication")
	}

	mgr := auth.NewManager(store, cfg)
	if explicitStore {
		mgr.MarkExplicitCredential()
	}
	if email := ResolveE2ELoginEmail(); email != "" {
		mgr.SetE2ELogin(email)
	}
	return mgr, nil
}

// AllowInsecureKeyring reads the --allow-insecure-keyring persistent flag if
// present. Returns false if the flag isn't registered (e.g. in tests).
func AllowInsecureKeyring(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	v, err := cmd.Flags().GetBool("allow-insecure-keyring")
	if err != nil {
		return false
	}
	return v
}

// NewOptionalAuthManager returns an auth manager if BOSS_WORKOS_CLIENT_ID is set,
// or nil otherwise. Errors are swallowed so the TUI works without auth configured.
func NewOptionalAuthManager(cmd *cobra.Command) *auth.Manager {
	mgr, err := NewAuthManager(cmd)
	if err != nil {
		return nil
	}
	return mgr
}

func (g *Group) runLogin(cmd *cobra.Command) error {
	mgr, err := NewAuthManager(cmd)
	if err != nil {
		return err
	}

	ctx := context.Background()

	verdict, err := mgr.Login(ctx)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}

	// The cloud gate needs a usable access token, so it only runs once the
	// write has been verified. A denied gate still counts as a successful
	// login for telemetry and for the daemon, exactly as it did before.
	if verdict.Verified() {
		if cloudURL := cliutil.CloudURL(cmd); cloudURL != "" {
			cloudAccess := ResolveE2ECloudAccessClient()
			if cloudAccess == nil {
				token, err := cliutil.CloudToken(ctx, mgr, cloudURL)
				if err != nil {
					if errors.Is(err, cloudorigin.ErrUnknownOrchestrator) || errors.Is(err, cloudorigin.ErrEnvironmentMismatch) {
						_, _ = fmt.Fprintln(cmd.ErrOrStderr(), err)
					} else {
						return fmt.Errorf("access token: %w", err)
					}
				} else {
					cloudAccess = cloudrpc.NewLocalRemote(cloudURL, token)
				}
			}
			if cloudAccess != nil {
				active := g.checkLoginCloudGateWithTelemetry(ctx, cloudAccess, cmd.OutOrStdout(), g.options.TelemetryClient(cmd))
				if !active {
					daemonNote := g.announceLoginSuccess(cmd, verdict.Email, g.notifyDaemonAuthChange)
					writeDaemonLoginNote(cmd, daemonNote)
					return nil
				}
			}
		}
	}

	return g.renderLoginVerdict(cmd, verdict, verdict.Email, g.notifyDaemonAuthChange)
}

// g.announceLoginSuccess records the login for telemetry and nudges the daemon
// so it can connect upstream immediately. Both are best-effort side effects
// that only fire once the credential write has been verified.
//
// It returns the operator-facing note for whatever the daemon reported about
// the credentials it reloaded, or "" when there is nothing to say. The note is
// returned rather than printed here so each caller can emit it AFTER its own
// success line: the login did succeed, and a warning printed above "Logged in
// as ..." would read as though it had not.
func (g *Group) announceLoginSuccess(cmd *cobra.Command, email string, notify func(string) *pb.NotifyAuthChangeResponse) string {
	g.options.CaptureAuthChangedWithEmail(cmd.Context(), g.options.TelemetryClient(cmd), "login", email)
	if notify == nil {
		return ""
	}
	return renderDaemonLoginVerdict(notify("login"))
}

// renderDaemonLoginVerdict turns the daemon's post-login verdict into one line
// of operator-facing text, or "" when there is nothing worth saying.
//
// It is deliberately pure and total. Silence is the answer for nil (no daemon
// running, remote mode, or the RPC failed) and for OUTCOME_UNSPECIFIED (an
// older daemon, or one with no orchestrator configured) — an unknown verdict
// must never be rendered as a reassurance the daemon did not give. It is also
// the answer for OUTCOME_OK, which needs no commentary beyond the success line
// the caller already printed.
//
// Nothing here interpolates credential material: the only value that reaches
// the output is reloginReason, an enumerated persisted marker, and it is
// funnelled through auth.ReloginReasonDescription rather than printed raw.
func renderDaemonLoginVerdict(resp *pb.NotifyAuthChangeResponse) string {
	if resp == nil {
		return ""
	}
	switch resp.GetOutcome() {
	case pb.NotifyAuthChangeResponse_OUTCOME_CREDENTIALS_FLAGGED:
		// The reason arrives over the wire from a daemon this CLI does not
		// version-lock, so it is matched against the reasons THIS binary
		// knows and anything else renders without a cause. Handing an
		// unrecognised (or empty) value to auth.ReloginReasonDescription
		// would print "the stored refresh token was rejected" for it: that
		// helper is total by design for in-process callers, whose input is
		// always one of the two constants, and it must stay that way for
		// them — so the narrowing belongs here, at the trust boundary, not
		// in the helper. Reporting a specific cause the daemon never named
		// is exactly the "unknown verdict rendered as a claim" this
		// function's contract forbids.
		switch resp.GetReloginReason() {
		case auth.ReloginReasonRefreshOutcomeUnknown, auth.ReloginReasonRefreshTokenRejected:
			return fmt.Sprintf(
				"Warning: the daemon reloaded your credentials but they are still marked for re-login (%s), so background sync stays paused. Run `boss auth-status` for detail.",
				auth.ReloginReasonDescription(resp.GetReloginReason()),
			)
		default:
			return "Warning: the daemon reloaded your credentials but they are still marked for re-login, so background sync stays paused. Run `boss auth-status` for detail."
		}

	case pb.NotifyAuthChangeResponse_OUTCOME_CREDENTIALS_MISSING:
		return "Warning: the daemon found no usable credentials after this login, so background sync stays paused. This usually means the daemon reads a different keyring backend than this CLI wrote to."

	case pb.NotifyAuthChangeResponse_OUTCOME_DAEMON_LIMIT_REACHED:
		return freetier.RefusedMessage(resp.GetMaxDaemonCount(), resp.GetPlaceHolderHostname())

	case pb.NotifyAuthChangeResponse_OUTCOME_REGISTER_FAILED:
		// Deliberately says nothing about the credentials. This outcome also
		// arrives when the daemon could not re-read the record at all and then
		// failed to register with the stale cache, and "the daemon accepted
		// your credentials" would be an assertion nothing verified. What the
		// operator needs either way is the same: the register failed, and it
		// retries on its own.
		return "Note: the daemon could not reach the orchestrator to re-register after this login; it will retry in the background."

	case pb.NotifyAuthChangeResponse_OUTCOME_REMOVED_BY_ANOTHER_USER:
		return "Warning: this machine was removed from Bossanova by the account that owned it, so this account cannot add it back. " +
			"That account can run `boss login` on this machine to add it back, or give the daemon a new id " +
			"(delete the daemon-id file in its data directory, or change BOSSD_DAEMON_ID when that is set) and restart it to add it as a new machine."

	default:
		return ""
	}
}

// offerRecoveryPhrase asks the person to set up a recovery phrase when their
// verified roster has none, which is right after this login created it. Login
// already succeeded, so a failure here is reported on stderr and never changes
// the exit status; the next login asks again.
func (g *Group) offerRecoveryPhrase(cmd *cobra.Command) {
	socketPath, err := g.options.DaemonAuthSocketPath()
	if err != nil {
		return
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	in, out := cmd.InOrStdin(), cmd.OutOrStdout()
	err = recoveryflow.Offer(ctx, out, recoveryflow.TerminalReader(in, out), g.options.IsInteractive(in), g.options.NewRecoveryClient(socketPath))
	if err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Recovery phrase not set up: %v\n%s\n", err, recoveryflow.Reminder)
	}
}

// writeDaemonLoginNote emits a non-empty daemon note on stderr, leaving stdout
// to carry only the login result itself so a caller piping stdout still gets a
// clean answer.
func writeDaemonLoginNote(cmd *cobra.Command, note string) {
	if note == "" {
		return
	}
	_, _ = fmt.Fprintln(cmd.ErrOrStderr(), note)
}

// g.renderLoginVerdict turns a verification verdict into operator-facing output
// and an exit code. It is the single seam the CLI's login reporting is tested
// through: `notify` is injected so a test can drive daemon notifications and
// their verdicts without a daemon, the login result prints to
// cmd.OutOrStdout(), and the daemon's note prints to cmd.ErrOrStderr() — both
// capturable. Only the enumerated outcome and reason are rendered — the
// verdict's Err is never printed, because it may wrap a keyring error whose
// text embeds record bytes.
func (g *Group) renderLoginVerdict(cmd *cobra.Command, verdict auth.LoginVerification, email string, notify func(string) *pb.NotifyAuthChangeResponse) error {
	out := cmd.OutOrStdout()

	switch verdict.Outcome {
	case auth.LoginVerified:
		daemonNote := g.announceLoginSuccess(cmd, email, notify)
		if email != "" {
			_, _ = fmt.Fprintf(out, "Logged in as %s\n", email)
		} else {
			_, _ = fmt.Fprintln(out, "Login successful!")
		}
		// After the success line: the credential write DID land, and the
		// daemon's complaint is about what it could then do with it.
		writeDaemonLoginNote(cmd, daemonNote)
		g.offerRecoveryPhrase(cmd)
		return nil

	case auth.LoginVerifyInconclusive:
		// The write may well have landed, so this still counts as a login for
		// telemetry — but nothing downstream may assume a usable credential,
		// so the daemon is not notified and no success line is printed.
		g.options.CaptureAuthChangedWithEmail(cmd.Context(), g.options.TelemetryClient(cmd), "login", email)
		_, _ = fmt.Fprintf(out, "%s\n", verdict.Note())
		return nil

	case auth.LoginVerifyRecordNotUpdated:
		// Nothing was stored. No telemetry, no daemon notification, non-zero exit.
		return fmt.Errorf("login: %s", verdict.Note())

	default:
		// A verdict that was never filled in means verification did not run.
		// Report it rather than reporting a success nobody checked.
		return fmt.Errorf("login: %s", verdict.Note())
	}
}

type authCloudAccessClient struct {
	mgr *auth.Manager
	url string
}

func NewAuthCloudAccessClient(mgr *auth.Manager, url string) appCloudAccessClient {
	if cloudAccess := ResolveE2ECloudAccessClient(); cloudAccess != nil {
		if appCloudAccess, ok := cloudAccess.(appCloudAccessClient); ok {
			return appCloudAccess
		}
	}
	return &authCloudAccessClient{mgr: mgr, url: url}
}

func (c *authCloudAccessClient) remote(ctx context.Context) (*cloudrpc.RemoteClient, error) {
	token, err := cliutil.CloudToken(ctx, c.mgr, c.url)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("not logged in")
	}
	return cloudrpc.NewLocalRemote(c.url, token), nil
}

// cliutil.DialCloudRemote dials bosso with mgr's access token. Any failure (no stored
// login, an expired one, a re-login demand) is wrapped in notLoggedIn with the
// underlying reason kept in the message, before any request is sent.

// NewCloudRemote builds the cloud client from the keychain login, wrapping any
// failure in notLoggedIn. Shared by the cloud-only command groups.
func NewCloudRemote(cmd *cobra.Command, notLoggedIn error) (*cloudrpc.RemoteClient, error) {
	mgr, err := NewAuthManager(cmd)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", notLoggedIn, err)
	}
	return cliutil.DialCloudRemote(cmd.Context(), mgr, cliutil.CloudURL(cmd), notLoggedIn)
}

func (c *authCloudAccessClient) GetCloudAccessStatus(ctx context.Context) (*pb.CloudAccessStatus, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.GetCloudAccessStatus(ctx)
}

func (c *authCloudAccessClient) CreateCheckoutSession(ctx context.Context, returnURL, cancelURL string) (string, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return "", err
	}
	return remote.CreateCheckoutSession(ctx, returnURL, cancelURL)
}

func (c *authCloudAccessClient) CreateBillingPortalSession(ctx context.Context, returnURL string) (string, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return "", err
	}
	return remote.CreateBillingPortalSession(ctx, returnURL)
}

func (c *authCloudAccessClient) RefreshCloudEntitlements(ctx context.Context) (*pb.CloudAccessStatus, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.RefreshCloudEntitlements(ctx)
}

// The organization surface below mirrors the GitHub App methods: the TUI reaches
// it by type-asserting App.cloudAccess, so these have to hang off the same
// client rather than off the daemon-local BossClient. Each dials a fresh remote
// the same way its neighbours do, so a token refresh is picked up per call.

func (c *authCloudAccessClient) ListOrganizations(ctx context.Context) ([]*pb.Organization, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.ListOrganizations(ctx)
}

// DialSyncedRegistry returns a read of the hosted synced-account registry for
// the TUI accounts screens, which reach it by type-asserting App.cloudAccess.
// Fetching the token here, apart from the read, lets the caller bound only
// the request: the fetch may refresh an expired login, and cancelling that
// after the provider rotates the single-use refresh token forces `boss login`.
func (c *authCloudAccessClient) DialSyncedRegistry(ctx context.Context) (func(context.Context) (*pb.ListSyncedAgentAccountsResponse, error), error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.ListSyncedAgentAccounts, nil
}

func (c *authCloudAccessClient) GetRepoOrganization(ctx context.Context, repoOriginURL string) (*pb.RepoOrganizationMapping, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.GetRepoOrganization(ctx, repoOriginURL)
}

func (c *authCloudAccessClient) SetRepoOrganization(ctx context.Context, repoOriginURL, organizationID string) (*pb.RepoOrganizationMapping, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.SetRepoOrganization(ctx, repoOriginURL, organizationID)
}

func (c *authCloudAccessClient) ClearRepoOrganization(ctx context.Context, repoOriginURL, organizationID string) error {
	remote, err := c.remote(ctx)
	if err != nil {
		return err
	}
	return remote.ClearRepoOrganization(ctx, repoOriginURL, organizationID)
}

func (c *authCloudAccessClient) GetGitHubAppInstallURL(ctx context.Context, returnURL string) (string, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return "", err
	}
	return remote.GetGitHubAppInstallURL(ctx, returnURL)
}

func (c *authCloudAccessClient) ListGitHubAppRepos(ctx context.Context) (*pb.ListGitHubAppReposResponse, error) {
	remote, err := c.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.ListGitHubAppRepos(ctx)
}

func (g *Group) runLoginCloudGate(ctx context.Context, c cloudAccessClient, out io.Writer) {
	g.checkLoginCloudGate(ctx, c, out)
}

func (g *Group) checkLoginCloudGate(ctx context.Context, c cloudAccessClient, out io.Writer) bool {
	return g.checkLoginCloudGateWithTelemetry(ctx, c, out, nil)
}

func (g *Group) checkLoginCloudGateWithTelemetry(
	ctx context.Context,
	c cloudAccessClient,
	out io.Writer,
	telemetryClient telemetry.Client,
) bool {
	status, err := c.GetCloudAccessStatus(ctx)
	if err != nil {
		if rpcerr.KindOf(err) == rpcerr.Unavailable {
			return true
		}
		g.captureLoginCloudBillingEvent(
			ctx,
			telemetryClient,
			telemetry.EventCloudAccessDenied,
			nil,
			"cli_login",
			"billing_unavailable",
		)
		_, _ = fmt.Fprintf(out, "Cloud access status unavailable: %v\n", err)
		_, _ = fmt.Fprintln(out, cloudGateMessage)
		return false
	}
	if cloudAccessOpen(status) {
		return true
	}

	denialReason := cloudAccessDenialReason(status)
	g.captureLoginCloudBillingEvent(
		ctx,
		telemetryClient,
		telemetry.EventCloudAccessDenied,
		status,
		"cli_login",
		denialReason,
	)
	if status.GetState() == pb.CloudAccessState_CLOUD_ACCESS_STATE_PENDING_ENTITLEMENT_REFRESH {
		_, _ = fmt.Fprintln(out, cloudGateMessage)
		return false
	}
	subscribeURL := CloudSubscribeURL(resolveSubscribeOrganizationID(ctx, c, status))
	if subscribeURL != "" {
		// Emit on the ATTEMPT, before the browser call returns: the fallback
		// below still puts the subscribe URL in front of the user, so a failed
		// open is a hand-off with a different transport, not a hand-off that
		// did not happen (BOS-1260).
		g.captureCLICloudConversionStep(
			ctx,
			telemetryClient,
			telemetry.EventCloudSubscribePageOpened,
			cliCloudEntryPointLogin,
		)
		if err := g.options.OpenCloudCheckoutURL(subscribeURL); err != nil {
			_, _ = fmt.Fprintf(out, "Open subscription page: %s\n", subscribeURL)
		}
	}
	_, _ = fmt.Fprintln(out, cloudGateMessage)
	return false
}

// cliCloudEntryPoint bounds the entry_point value the CLI gate emits for the
// conversion-funnel steps, mirroring the views package's tuiEntryPoint guard
// rail: an untyped string constant is the only thing that converts implicitly,
// so an email, an account label or a URL cannot reach the property by accident.
type cliCloudEntryPoint string

// cliCloudEntryPointLogin is the CLI cloud gate — the hand-off that happens
// when `boss login` (or a command behind the gate) finds no subscription. It is
// the same literal the gate's cloud_access_denied events already carry, so the
// denial and the hand-off line up on one entry_point in PostHog.
const cliCloudEntryPointLogin cliCloudEntryPoint = "cli_login"

// g.captureCLICloudConversionStep emits one terminal-side conversion-funnel step
// from the CLI. It is the counterpart of the views package's
// captureCloudConversionStep and builds the same narrow property map, so the
// CLI and TUI hand-offs are one funnel step separated only by entry_point.
//
// Kept separate from g.captureLoginCloudBillingEvent because that one builds the
// WIDE billing map (cloud_access_state, denial_reason, workos_org_id), and
// cloud_subscribe_page_opened registers neither — FilterProperties would drop
// them silently, leaving call sites paying for properties the event never
// carries.
func (g *Group) captureCLICloudConversionStep(
	ctx context.Context,
	client telemetry.Client,
	event telemetry.Event,
	entryPoint cliCloudEntryPoint,
) {
	// Gate before building the map, as g.captureLoginCloudBillingEvent does.
	if client == nil || !g.options.TelemetryEnabled() {
		return
	}
	client.Capture(ctx, event, g.options.DistinctID(), map[string]any{
		"product_area": "billing",
		"entry_point":  string(entryPoint),
		"source":       "cli",
	})
}

func (g *Group) captureLoginCloudBillingEvent(
	ctx context.Context,
	client telemetry.Client,
	event telemetry.Event,
	status *pb.CloudAccessStatus,
	entryPoint string,
	denialReason string,
) {
	if client == nil {
		return
	}
	if !g.options.TelemetryEnabled() {
		return
	}
	props := map[string]any{
		"product_area":       "billing",
		"cloud_access_state": cloudAccessStateAnalyticsName(status),
		"entry_point":        entryPoint,
		"denial_reason":      denialReason,
	}
	if status.GetWorkosOrgId() != "" {
		props["workos_org_id"] = status.GetWorkosOrgId()
	}
	client.Capture(ctx, event, g.options.DistinctID(), props)
}

func cloudAccessStateAnalyticsName(status *pb.CloudAccessStatus) string {
	switch status.GetState() {
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_ACTIVE:
		return "active"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_NEEDS_SUBSCRIPTION:
		return "needs_subscription"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_PENDING_ENTITLEMENT_REFRESH:
		return "pending_entitlement_refresh"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_PAST_DUE:
		return "past_due"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_CANCELED:
		return "canceled"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_BILLING_UNAVAILABLE:
		return "billing_unavailable"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_UNSPECIFIED:
		return "unspecified"
	default:
		return "unknown"
	}
}

func cloudAccessDenialReason(status *pb.CloudAccessStatus) string {
	switch status.GetState() {
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_NEEDS_SUBSCRIPTION:
		return "subscription_required"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_PAST_DUE:
		return "past_due"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_CANCELED:
		return "subscription_canceled"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_BILLING_UNAVAILABLE:
		return "billing_unavailable"
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_PENDING_ENTITLEMENT_REFRESH:
		return "entitlement_pending"
	default:
		return "access_unavailable"
	}
}

func RequireActiveCloudAccess(ctx context.Context, c cloudAccessClient) error {
	status, err := c.GetCloudAccessStatus(ctx)
	if err != nil {
		if rpcerr.KindOf(err) == rpcerr.Unavailable {
			return nil
		}
		return &cloudGateError{err: err}
	}
	if cloudAccessOpen(status) {
		return nil
	}
	return &cloudGateError{status: status}
}

// cloudAccessOpen reports whether the account may use Cloud: paid, unknowable
// because billing is down, or covered by the free plan. bosso enforces what each
// call actually allows.
func cloudAccessOpen(status *pb.CloudAccessStatus) bool {
	switch status.GetState() {
	case pb.CloudAccessState_CLOUD_ACCESS_STATE_ACTIVE,
		pb.CloudAccessState_CLOUD_ACCESS_STATE_BILLING_UNAVAILABLE:
		return true
	default:
		return status.GetIsFreeTier()
	}
}

func CloudReturnURL() string {
	return cloudURLWithSource(envOr("BOSS_CLOUD_RETURN_URL", "https://app.bossanova.dev/subscribe/success"), "cli")
}

func CloudCancelURL() string {
	return cloudURLWithSource(envOr("BOSS_CLOUD_CANCEL_URL", "https://app.bossanova.dev/subscribe/canceled"), "cli")
}

// CloudSubscribeURL builds the subscribe page URL for a refused login. When
// orgID names an organization the path is scoped to it, so the browser opens the
// subscribe page for the organization that was actually refused rather than for
// whichever one the web app happens to have active. An empty orgID yields the
// unscoped URL unchanged.
func CloudSubscribeURL(orgID string) string {
	base := envOr("BOSS_CLOUD_SUBSCRIBE_URL", defaultCloudSubscribeURL())
	return cloudURLWithSource(scopeSubscribeURL(base, orgID), "cli")
}

// resolveSubscribeOrganizationID maps the WorkOS organization id on a refused
// status onto the bosso-local mirror id the web routes use. Every failure path
// returns "": the unscoped subscribe page still works, so a list that errors, a
// status with no organization, or an organization this caller cannot see must
// degrade to the unscoped URL rather than keep the browser closed.
// A var rather than a const so a test can shrink it: the bound is only
// observable through a lookup slow enough to hit it, and a five-second test is
// not one worth having.
var subscribeOrgLookupTimeout = 5 * time.Second

func resolveSubscribeOrganizationID(ctx context.Context, c cloudAccessClient, status *pb.CloudAccessStatus) string {
	workosOrgID := status.GetWorkosOrgId()
	if workosOrgID == "" {
		return ""
	}
	// Bounded on purpose: this lookup only decides which organization the
	// subscribe page is scoped to, so a slow orchestrator must lose the race
	// rather than hold the browser shut. A deadline error degrades through the
	// same unscoped path as any other list failure.
	lookupCtx, cancel := context.WithTimeout(ctx, subscribeOrgLookupTimeout)
	defer cancel()
	orgs, err := c.ListOrganizations(lookupCtx)
	if err != nil {
		return ""
	}
	for _, org := range orgs {
		if org.GetWorkosOrgId() == workosOrgID {
			return org.GetId()
		}
	}
	return ""
}

// scopeSubscribeURL inserts orgID as the path segment ahead of the subscribe
// segment, so "/subscribe" becomes "/<org>/subscribe" while any prefix and query
// string BOSS_CLOUD_SUBSCRIBE_URL carries survive untouched. Splitting the parsed
// path rather than concatenating strings is what keeps that promise. A URL that
// will not parse, or one with no path segment to sit behind, is returned
// unchanged: an unscoped subscribe page loads, a malformed one does not.
func scopeSubscribeURL(rawURL, orgID string) string {
	if orgID == "" {
		return rawURL
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	decoded := strings.TrimRight(parsed.Path, "/")
	escaped := strings.TrimRight(parsed.EscapedPath(), "/")
	decodedCut := strings.LastIndex(decoded, "/")
	escapedCut := strings.LastIndex(escaped, "/")
	if decodedCut < 0 || escapedCut < 0 {
		return rawURL
	}
	// Both halves are set on purpose. Path carries the decoded id, RawPath the
	// escaped one, and String() prefers RawPath once it round-trips — which is
	// what keeps an id containing a slash a single path segment instead of two.
	parsed.Path = decoded[:decodedCut] + "/" + orgID + decoded[decodedCut:]
	parsed.RawPath = escaped[:escapedCut] + "/" + url.PathEscape(orgID) + escaped[escapedCut:]
	return parsed.String()
}

func defaultCloudSubscribeURL() string {
	if web := os.Getenv("BOSS_WEB_URL"); web != "" {
		return strings.TrimRight(web, "/") + "/subscribe"
	}
	// BOSS_WEB_PORT only moves the local web dev server off its default port;
	// it says nothing about which orchestrator this CLI talks to. Consult it
	// below, once the remote is known to be local.
	remote := envOr("BOSS_CLOUD_URL", envOr("BOSSD_ORCHESTRATOR_URL", ""))
	if strings.Contains(remote, "localhost") || strings.Contains(remote, "127.0.0.1") {
		port := os.Getenv("BOSS_WEB_PORT")
		if port == "" {
			port = "5151"
		}
		return "http://localhost:" + port + "/subscribe"
	}
	if strings.Contains(remote, "orchestrator-staging.bossanova.dev") {
		return "https://app-staging.bossanova.dev/subscribe"
	}
	return "https://app.bossanova.dev/subscribe"
}

func cloudURLWithSource(rawURL, source string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	values := parsed.Query()
	values.Set("source", source)
	parsed.RawQuery = values.Encode()
	return parsed.String()
}

func (g *Group) runLogout(cmd *cobra.Command) error {
	mgr, err := NewAuthManager(cmd)
	if err != nil {
		return err
	}
	status := mgr.Status()

	if err := mgr.Logout(cmd.Context()); err != nil {
		return fmt.Errorf("logout: %w", err)
	}
	g.options.CaptureAuthChangedWithEmail(cmd.Context(), g.options.TelemetryClient(cmd), "logout", status.Email)

	// Notify daemon so it can disconnect upstream and revoke its session token.
	resp := g.notifyDaemonAuthChange("logout")

	fmt.Println(renderLogout(resp))
	return nil
}

// renderLogout is what `boss logout` prints. The logout itself has happened by
// now; the second line says when the daemon could not revoke its session token.
// A nil response, from no daemon or a failed call, says nothing more.
func renderLogout(resp *pb.NotifyAuthChangeResponse) string {
	if !resp.GetHasUnrevokedSessionToken() {
		return "Logged out."
	}
	return "Logged out.\n" + auth.UnrevokedSessionTokenMessage
}

// g.notifyDaemonAuthChange is a best-effort notification to the daemon. Failures
// are ignored because the daemon may not be running — but the daemon's verdict
// on the credentials it reloaded is now returned rather than discarded, so a
// login that leaves the daemon unable to work can say so.
//
// Every failure path returns nil, which renderDaemonLoginVerdict renders as
// silence. That is the only safe default: "we could not ask" and "the daemon
// said it is fine" must not produce the same reassuring output.
func (g *Group) notifyDaemonAuthChange(action string) *pb.NotifyAuthChangeResponse {
	socketPath, err := g.options.DaemonAuthSocketPath()
	if err != nil {
		return nil
	}
	c := g.options.NewDaemonAuthNotifier(socketPath)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.NotifyAuthChange(ctx, action)
	if err != nil {
		return nil
	}
	return resp
}

// daemonAuthNotifier is the sliver of the daemon client g.notifyDaemonAuthChange
// actually uses. It exists so the two failure paths above — no socket path and
// a failing RPC — are testable without a daemon; both are load-bearing,
// because `boss login` must stay successful and silent when no daemon is
// listening.
type DaemonAuthNotifier interface {
	NotifyAuthChange(ctx context.Context, action string) (*pb.NotifyAuthChangeResponse, error)
}

func (g *Group) runAuthStatus(cmd *cobra.Command) error {
	mgr, err := NewAuthManager(cmd)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprint(cmd.OutOrStdout(), renderAuthStatus(mgr.Status()))
	return nil
}

// renderAuthStatus writes the three states `boss auth-status` can report:
// logged in, never logged in, and — since BOS-659 — credentials that are
// still stored but can no longer be used, so the user must sign in again.
//
// The retained state deliberately reads differently from both neighbours: it
// keeps the known identity on screen (that is the whole point of no longer
// deleting the keychain entry) while making clear the session is not usable.
// Only the enumerated, non-secret reason is rendered as prose — never a raw
// WorkOS payload, network error, or any token material.
func renderAuthStatus(status *auth.Status) string {
	var b strings.Builder
	if status.NeedsRelogin {
		b.WriteString("Sign in required.\n")
		if status.Email != "" {
			fmt.Fprintf(&b, "  Account: %s\n", status.Email)
		}
		fmt.Fprintf(&b, "  Reason: %s.\n", auth.ReloginReasonDescription(status.ReloginReason))
		b.WriteString("  Your stored credentials were kept, but they can no longer be used.\n")
		b.WriteString("Run 'boss login' to sign in again. Local sessions are still available.\n")
		return b.String()
	}

	if !status.LoggedIn {
		b.WriteString("Not logged in.\n")
		b.WriteString("Run 'boss login' to authenticate with Bossanova cloud.\n")
		return b.String()
	}

	b.WriteString("Logged in.\n")
	if status.Email != "" {
		fmt.Fprintf(&b, "  Email: %s\n", status.Email)
	}
	fmt.Fprintf(&b, "  Token expires: %s\n", status.ExpiresAt.Format(time.RFC3339))
	remaining := time.Until(status.ExpiresAt).Round(time.Second)
	if remaining > 0 {
		fmt.Fprintf(&b, "  Remaining: %s\n", remaining)
	} else {
		b.WriteString("  Token expired — will refresh on next request.\n")
	}
	return b.String()
}
