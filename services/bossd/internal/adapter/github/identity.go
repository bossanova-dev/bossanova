package github

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/recurser/bossd/internal/ghusage"
)

// InstallationTokenSource is what the adapter needs from bossd's per-repo
// GitHub credential source.
type InstallationTokenSource interface {
	// Token returns the repo's installation token, or ok=false meaning "use
	// the user's gh login".
	Token(ctx context.Context, nwo string) (InstallationToken, bool)
	// Invalidate drops a token GitHub rejected so the next Token call mints
	// afresh.
	Invalidate(nwo string, token string)
}

// InstallationToken is one repo's GitHub App installation token. Its String
// and GoString omit the token.
type InstallationToken struct {
	Value          string
	InstallationID int64
	// Permissions is GitHub's granted permissions, e.g. "statuses": "write".
	Permissions map[string]string
}

// String renders the token's metadata without the token.
func (t InstallationToken) String() string {
	return "github.InstallationToken{InstallationID:" + strconv.FormatInt(t.InstallationID, 10) + "}"
}

// GoString renders the token's metadata without the token, for %#v.
func (t InstallationToken) GoString() string { return t.String() }

// route says which identity a Provider method's gh calls may use.
type route int

const (
	// routeOperator always uses the user's gh login, so GitHub attributes the
	// action to the operator. It is the zero value: an unrouted call is a
	// user call, which is the pre-BOS-2265 behaviour.
	routeOperator route = iota
	routeRead
	// routeStatusWrite uses the installation token only when it was granted
	// statuses: write.
	routeStatusWrite
	// routeNone marks a method that makes no gh call.
	routeNone
)

type methodRoute struct {
	kind  route
	perms []string
}

func readRoute(perms ...string) methodRoute {
	return methodRoute{kind: routeRead, perms: perms}
}

// Endpoint-to-permission mapping (verified against GitHub REST/GraphQL docs):
//   - GET /repos/{owner}/{repo}                                       -> metadata
//   - GET /repos/{owner}/{repo}/pulls/{pr}, /reviews,
//     /reviews/{id}/comments; GraphQL repository.pullRequest,
//     repository.pullRequests, reviewThreads, mergeCommit; gh pr list -> pull_requests
//   - GET /repos/{owner}/{repo}/commits/{sha}/check-runs;
//     GraphQL CheckRun, checkSuites, checkRuns                        -> checks
//   - GET /repos/{owner}/{repo}/commits/{sha}/status;
//     GraphQL StatusContext                                           -> statuses
//   - GET /repos/{owner}/{repo}/actions/runs,
//     /actions/jobs/{id}/logs; GraphQL workflowRun.workflow           -> actions
//   - GET /repos/{owner}/{repo}/git/ref/heads/{branch};
//     GraphQL repository.object(oid:)                                 -> contents
//   - GET /repos/{owner}/{repo}/issues/{number}                       -> issues
var methodRoutes = map[string]methodRoute{
	"GetRepositoryIdentity":     readRoute("metadata"),
	"GetPRStatus":               readRoute("pull_requests"),
	"GetCheckResults":           readRoute("pull_requests", "checks", "statuses", "actions"),
	"GetCheckSet":               readRoute("pull_requests", "checks", "statuses", "actions"),
	"PRChanged":                 readRoute("pull_requests", "checks", "statuses"),
	"ListDispatchedChecks":      readRoute("contents", "checks", "actions"),
	"VerifyPassedAtHead":        readRoute("statuses"),
	"GetReviewComments":         readRoute("pull_requests"),
	"GetReviewObservation":      readRoute("pull_requests"),
	"GetReviewInlineComments":   readRoute("pull_requests"),
	"FindPRCommentsWithMarker":  {kind: routeOperator}, // repo-scoped installation tokens omit org members: read, hiding private org membership in author_association; conditional ETags keep unchanged polls free of user core quota
	"IsReviewed":                {kind: routeOperator}, // as FindPRCommentsWithMarker: author_association
	"ListOpenPRs":               readRoute("pull_requests"),
	"ListClosedPRs":             readRoute("pull_requests"),
	"SearchPRsByTitleTag":       readRoute("pull_requests"),
	"GetBranchHeadSHA":          readRoute("contents"),
	"ListWorkflowRuns":          readRoute("actions"),
	"GetFailedCheckLogs":        readRoute("actions"),
	"GetPRMergeCommit":          readRoute("pull_requests"),
	"GetAllowedMergeStrategies": {kind: routeOperator}, // merge settings need contents: write; the installation token is read-only
	"OpenIssueURL":              readRoute("issues"),
	"ParentIssueNumber":         readRoute("issues"),

	"PostCommitStatus": {kind: routeStatusWrite},
	"PostPRComment":    {kind: routeOperator},

	"CreateDraftPR":      {kind: routeOperator},
	"MarkReadyForReview": {kind: routeOperator},
	"MergePR":            {kind: routeOperator},
	"UpdatePRTitle":      {kind: routeOperator},
	"UpdatePRBody":       {kind: routeOperator},
	"SetPRBase":          {kind: routeOperator},
	"JoinStack":          {kind: routeOperator},
	// QuotaStatus reports the user's quotas, which the crons and gates spend.
	"QuotaStatus": {kind: routeOperator},
	"MyLogin":     {kind: routeOperator},

	"InvalidatePR":          {kind: routeNone},
	"InvalidateRepo":        {kind: routeNone},
	"SetWebhookHealth":      {kind: routeNone},
	"SetInstallationTokens": {kind: routeNone},
}

type routeCtxKey struct{}

// routeInfo is the route the outermost Provider method put on a call's ctx.
type routeInfo struct {
	method string
	route  methodRoute
	// nwo is the repo's owner/name, "" when it is not on github.com.
	nwo string
}

// withRoute marks ctx with method's route for the repo nwo. The outermost
// method wins, so an operator action's internal reads keep its user login.
func withRoute(ctx context.Context, method, nwo string) context.Context {
	if _, ok := ctx.Value(routeCtxKey{}).(routeInfo); ok {
		return ctx
	}
	return context.WithValue(ctx, routeCtxKey{}, routeInfo{method: method, route: methodRoutes[method], nwo: nwo})
}

// ghIdentity is the credential one gh call runs as.
type ghIdentity struct {
	// key is ghusage.IdentityUser or ghusage.InstallationIdentity; it keys the
	// breaker, the quota readings and the ledger.
	key   string
	token string
	nwo   string
}

var userIdentity = ghIdentity{key: ghusage.IdentityUser}

func (id ghIdentity) isUser() bool { return id.token == "" }

type identityKey struct{}

func withIdentity(ctx context.Context, id ghIdentity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// identityFrom returns the identity the gh funnel resolved for ctx, the user
// login when none was.
func identityFrom(ctx context.Context) ghIdentity {
	if id, ok := ctx.Value(identityKey{}).(ghIdentity); ok {
		return id
	}
	return userIdentity
}

// ghTokenFrom is the installation token a gh call under ctx must run with, ""
// for the user login. defaultRunGH and in-package test fakes read it.
func ghTokenFrom(ctx context.Context) string { return identityFrom(ctx).token }

// tokenSourceBox lets an interface value sit in an atomic.Pointer.
type tokenSourceBox struct{ src InstallationTokenSource }

// SetInstallationTokens attaches the per-repo installation token source. It is
// safe to call after construction and concurrently with calls; nil detaches
// it, so every call uses the user's login.
func (p *Provider) SetInstallationTokens(src InstallationTokenSource) {
	if src == nil {
		p.tokens.Store(nil)
		return
	}
	p.tokens.Store(&tokenSourceBox{src: src})
}

// refusedRoutes holds, per repo and method, the installation token GitHub
// last refused as not accessible. One entry per repo and method keeps it
// bounded; a token minted afresh, perhaps with the permission it lacked, is
// tried again.
type refusedRoutes struct {
	mu     sync.Mutex
	tokens map[refusedRoute]string
}

type refusedRoute struct{ nwo, method string }

func (r *refusedRoutes) has(nwo, method, token string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	refused, ok := r.tokens[refusedRoute{nwo, method}]
	return ok && refused == token
}

func (r *refusedRoutes) record(nwo, method, token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tokens == nil {
		r.tokens = make(map[refusedRoute]string)
	}
	r.tokens[refusedRoute{nwo, method}] = token
}

func hasReadPermissions(granted map[string]string, required []string) bool {
	if len(required) == 0 {
		return false
	}
	for _, perm := range required {
		switch granted[perm] {
		case "read", "write", "admin":
		default:
			return false
		}
	}
	return true
}

// resolveIdentity picks the identity for one gh call from the route on ctx.
func (p *Provider) resolveIdentity(ctx context.Context) ghIdentity {
	info, ok := ctx.Value(routeCtxKey{}).(routeInfo)
	box := p.tokens.Load()
	if !ok || box == nil || info.nwo == "" || (info.route.kind != routeRead && info.route.kind != routeStatusWrite) {
		return userIdentity
	}
	tok, ok := box.src.Token(ctx, info.nwo)
	if !ok || tok.Value == "" {
		return userIdentity
	}
	if info.route.kind == routeRead && !hasReadPermissions(tok.Permissions, info.route.perms) {
		return userIdentity
	}
	if info.route.kind == routeStatusWrite && tok.Permissions["statuses"] != "write" {
		return userIdentity
	}
	if p.refused.has(info.nwo, info.method, tok.Value) {
		return userIdentity
	}
	return ghIdentity{key: ghusage.InstallationIdentity(tok.InstallationID), token: tok.Value, nwo: info.nwo}
}

// gh runs one gh invocation as the identity the call's route allows. An
// installation token GitHub refuses (bad credentials, or a permission the
// token lacks) is retried once on the user login; see retryAsUser.
func (p *Provider) gh(ctx context.Context, args ...string) (string, error) {
	id := p.resolveIdentity(ctx)
	out, err := p.ghAs(withIdentity(ctx, id), id, args...)
	if id.isUser() || !isInstallationRefusal(err) {
		return out, err
	}
	return p.retryAsUser(ctx, id, err, args)
}

// retryAsUser re-runs a call GitHub refused for installation id once on the
// user login, through the user's breaker. A bad-credentials refusal also
// invalidates the token. A not-accessible refusal sends the method's later
// calls on that repo straight to the user until the token changes: retrying
// each one would double their traffic, all of it on the user's quota. It
// never logs the token or GitHub's response.
func (p *Provider) retryAsUser(ctx context.Context, id ghIdentity, refusal error, args []string) (string, error) {
	info, _ := ctx.Value(routeCtxKey{}).(routeInfo)
	shape := "not_accessible_by_integration"
	if isBadCredentials(refusal) {
		shape = "bad_credentials"
		if box := p.tokens.Load(); box != nil {
			box.src.Invalidate(id.nwo, id.token)
		}
	} else {
		p.refused.record(id.nwo, info.method, id.token)
	}
	p.logger.Warn().Str("method", info.method).Str("repo", id.nwo).Str("identity", id.key).Str("refusal", shape).
		Msg("github installation token refused; retrying once on the user login")
	return p.ghAs(withIdentity(ctx, userIdentity), userIdentity, args...)
}

// isInstallationRefusal reports whether an installation-token call failed
// because GitHub refused the token: HTTP 401 / bad credentials, or 403
// "resource not accessible by integration". A rate-limit refusal is not one.
func isInstallationRefusal(err error) bool {
	var limited *rateLimitedError
	if err == nil || errors.As(err, &limited) {
		return false
	}
	return isBadCredentials(err) || strings.Contains(strings.ToLower(ghResponseText(err)), "resource not accessible by integration")
}

func isBadCredentials(err error) bool {
	msg := strings.ToLower(ghResponseText(err))
	return strings.Contains(msg, "http 401") || strings.Contains(msg, "bad credentials")
}

// tokenEnvVars are every variable gh reads a token from.
var tokenEnvVars = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

// ghEnv is the environment for a gh process under ctx: nil (inherit the
// daemon's) for the user login, otherwise the daemon's environment with every
// inherited token removed and GH_TOKEN set to the installation token. The
// token is set only on that process, never on the daemon.
func ghEnv(ctx context.Context) []string {
	token := ghTokenFrom(ctx)
	if token == "" {
		return nil
	}
	environ := os.Environ()
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !isTokenEnvVar(name) {
			env = append(env, kv)
		}
	}
	return append(env, "GH_TOKEN="+token)
}

func isTokenEnvVar(name string) bool {
	for _, v := range tokenEnvVars {
		if name == v {
			return true
		}
	}
	return false
}
