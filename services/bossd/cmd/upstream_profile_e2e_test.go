package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/99designs/keyring"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/agentcred"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"

	"github.com/recurser/bossd/api/proxy"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/adapter/accountcred"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
	"github.com/recurser/bossd/internal/session"
)

// e2eClaudeRunner is the Claude plugin as far as rotation needs it: an OAuth
// blob materializes as the bearer the real plugin would export.
type e2eClaudeRunner struct{ agent.RunnerClient }

func (e2eClaudeRunner) RotationCapability(context.Context, *bossanovav1.RotationCapabilityRequest) (*bossanovav1.RotationCapabilityResponse, error) {
	return &bossanovav1.RotationCapabilityResponse{SupportsRotation: true}, nil
}

func (e2eClaudeRunner) MaterializeAgentAccount(_ context.Context, req *bossanovav1.MaterializeAgentAccountRequest) (*bossanovav1.MaterializeAgentAccountResponse, error) {
	return &bossanovav1.MaterializeAgentAccountResponse{
		Env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": strings.TrimSpace(string(req.GetCredentialBlob()))},
	}, nil
}

type e2eHit struct{ host, path, auth, apiKey, model string }

// e2eUpstreams records what each upstream saw. The vendor answers 429 for
// each limited key (key-one unless a test adds more) and 200 for every other
// key; Anthropic answers 200 to anything.
type e2eUpstreams struct {
	mu        sync.Mutex
	vendor    []e2eHit
	anthropic []e2eHit
	limited   map[string]bool
	// onHit, when set, runs for every request before it is answered.
	onHit func(e2eHit)
}

func (u *e2eUpstreams) limit(key string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.limited[key] = true
}

func (u *e2eUpstreams) handler(into *[]e2eHit, limits bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var parsed struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &parsed)
		hit := e2eHit{host: r.Host, path: r.URL.Path, auth: r.Header.Get("Authorization"), apiKey: r.Header.Get("x-api-key"), model: parsed.Model}
		u.mu.Lock()
		*into = append(*into, hit)
		limited := limits && u.limited[strings.TrimPrefix(hit.auth, "Bearer ")]
		onHit := u.onHit
		u.mu.Unlock()
		if onHit != nil {
			onHit(hit)
		}
		if limited {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"limited"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"type":"message","content":[{"type":"text","text":"ok"}]}`)
	}
}

func (u *e2eUpstreams) snapshot() (vendor, anthropic []e2eHit) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]e2eHit(nil), u.vendor...), append([]e2eHit(nil), u.anthropic...)
}

type e2eDaemon struct {
	ctx      context.Context
	upstream *e2eUpstreams
	vendor   *httptest.Server
	accounts *db.SQLiteAgentAccountStore
	creds    *accountcred.Store
	sessions *db.SQLiteSessionStore
	chats    *db.SQLiteAgentChatStore
	repoID   string
	proxy    *proxy.ProxyServer
	base     string
	lc       *session.Lifecycle
}

// newE2EDaemon wires the production failover chain: the SQLite account store,
// a keyring-backed credential store, the real materializer, binding resolver
// and rotation engine, the session lifecycle and the loopback proxy. Only the
// two upstreams and the Claude plugin are stand-ins.
func newE2EDaemon(t *testing.T) *e2eDaemon {
	t.Helper()
	ctx := t.Context()
	up := &e2eUpstreams{limited: map[string]bool{"key-one": true}}
	vendor := httptest.NewTLSServer(up.handler(&up.vendor, true))
	t.Cleanup(vendor.Close)
	anthropic := httptest.NewServer(up.handler(&up.anthropic, false))
	t.Cleanup(anthropic.Close)

	database := dbtest.New(t)
	accounts := db.NewAgentAccountStore(database)
	sessions := db.NewSessionStore(database)
	repos := db.NewRepoStore(database)
	creds := accountcred.NewWithKeyring(keyring.NewArrayKeyring(nil))
	materializer := accountwiring.NewMaterializer(
		agent.NewClients(map[string]agent.RunnerClient{"claude": e2eClaudeRunner{}}), accounts, creds, zerolog.Nop())

	chats := db.NewAgentChatStore(database)
	lc := session.NewLifecycle(sessions, repos, chats, db.NewCronJobStore(database),
		nil, nil, nil, nil, zerolog.Nop())
	on := true
	lc.SetRotationConfig(config.ManagedAgentAccountsConfig{Enabled: &on, FailoverProxy: &on})
	lc.SetRotationDecider(rotation.NewEngine(accounts).Decide)
	lc.SetAgentAccountMaterializer(accountwiring.NewLifecycleMaterializer(materializer))
	lc.SetRotationBinding(accountwiring.NewRotationBindingResolver(accountwiring.NewRegistry(accounts), materializer))
	lc.SetAgentAccountGetter(accounts.Get)

	ps, err := proxy.NewProxyServer(proxy.ProxyServerConfig{
		Failover: lc, Logger: zerolog.Nop(), Upstream: anthropic.URL, Transport: vendor.Client().Transport,
	})
	if err != nil {
		t.Fatalf("NewProxyServer: %v", err)
	}
	if err := ps.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- ps.Serve() }()
	t.Cleanup(func() {
		_, _ = ps.Shutdown(context.Background())
		<-served
	})
	lc.SetProxyPort(ps.Port())
	lc.SetProxyRegistrar(ps)

	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "repo", LocalPath: t.TempDir(), OriginURL: "git@github.com:acme/repo.git",
		DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	return &e2eDaemon{
		ctx: ctx, upstream: up, vendor: vendor, accounts: accounts, creds: creds, sessions: sessions, chats: chats,
		repoID: repo.ID, proxy: ps, base: "http://127.0.0.1:" + strconv.Itoa(ps.Port()), lc: lc,
	}
}

func (d *e2eDaemon) addProfileAccount(t *testing.T, label, key string) string {
	t.Helper()
	profile, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "deepseek", BaseURL: d.vendor.URL + "/anthropic", AuthScheme: agentcred.AuthSchemeBearer, APIKey: key,
		Models: agentcred.ModelMap{Default: "deepseek-chat", Opus: "deepseek-reasoner"},
	})
	if err != nil {
		t.Fatalf("NewUpstreamProfile: %v", err)
	}
	blob, err := profile.Blob()
	if err != nil {
		t.Fatalf("Blob: %v", err)
	}
	return d.addAccount(t, label, "deepseek", profile.BaseURL.String(), blob)
}

func (d *e2eDaemon) addAccount(t *testing.T, label, pool, baseURL string, blob []byte) string {
	t.Helper()
	a, err := d.accounts.Create(d.ctx, domain.CreateAgentAccountParams{
		Provider: domain.AgentAccountProviderClaude, Label: label, Priority: 1, UpstreamName: pool, UpstreamBaseURL: baseURL,
	})
	if err != nil {
		t.Fatalf("create account %s: %v", label, err)
	}
	if err := d.creds.Save(a.ID, blob); err != nil {
		t.Fatalf("save credential %s: %v", label, err)
	}
	return a.ID
}

func (d *e2eDaemon) boundSession(t *testing.T, accountID string) string {
	t.Helper()
	s, err := d.sessions.Create(d.ctx, db.CreateSessionParams{
		RepoID: d.repoID, Title: "e2e", WorktreePath: t.TempDir(), BranchName: "feat/e2e", BaseBranch: "main",
		AgentName: "claude", AccountID: &accountID,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return s.ID
}

// send posts a Messages request the way a proxied Claude child does: the
// managed sentinel key and an Anthropic model id.
func (d *e2eDaemon) send(t *testing.T, sessionID string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, d.base+"/s/"+d.proxy.TokenForSession(sessionID)+"/v1/messages",
		strings.NewReader(`{"model":"claude-opus-4-1","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-api-key", domain.SentinelAPIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST through proxy: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (d *e2eDaemon) boundAccount(t *testing.T, sessionID string) string {
	t.Helper()
	s, err := d.sessions.Get(d.ctx, sessionID)
	if err != nil || s.AccountID == nil {
		t.Fatalf("read session binding: %v", err)
	}
	return *s.AccountID
}

func TestUpstreamProfileE2E_rateLimitedKeyRotatesWithinItsPool_Accounts_AC301501_AC301502(t *testing.T) {
	d := newE2EDaemon(t)
	ds1 := d.addProfileAccount(t, "ds-1", "key-one")
	d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-anthropic"))
	ds2 := d.addProfileAccount(t, "ds-2", "key-two")
	sess := d.boundSession(t, ds1)

	status := d.send(t, sess)

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("client status %d", status)
	for _, h := range vendor {
		t.Logf("vendor    %s %s auth=%q x-api-key=%q model=%s", h.host, h.path, h.auth, h.apiKey, h.model)
	}
	t.Logf("anthropic requests %d", len(anthropic))
	t.Logf("session bound to %s (ds-1=%s ds-2=%s)", d.boundAccount(t, sess), ds1, ds2)

	if status != http.StatusOK {
		t.Fatalf("client status = %d, want the replay's 200", status)
	}
	want := []e2eHit{
		{path: "/anthropic/v1/messages", auth: "Bearer key-one", model: "deepseek-reasoner"},
		{path: "/anthropic/v1/messages", auth: "Bearer key-two", model: "deepseek-reasoner"},
	}
	if len(vendor) != len(want) {
		t.Fatalf("vendor saw %d requests, want %d", len(vendor), len(want))
	}
	for i := range want {
		vendor[i].host = ""
		if vendor[i] != want[i] {
			t.Fatalf("vendor request %d = %+v, want %+v", i, vendor[i], want[i])
		}
	}
	if len(anthropic) != 0 {
		t.Fatalf("Anthropic saw %d requests, want 0", len(anthropic))
	}
	if got := d.boundAccount(t, sess); got != ds2 {
		t.Fatalf("session bound to %s after the swap, want ds-2 %s", got, ds2)
	}
}

func TestUpstreamProfileE2E_rateLimitWithNoPoolPeerNeverFallsBackToAnthropic_Accounts_AC301502(t *testing.T) {
	d := newE2EDaemon(t)
	ds1 := d.addProfileAccount(t, "ds-1", "key-one")
	d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-anthropic"))
	sess := d.boundSession(t, ds1)

	status := d.send(t, sess)

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("client status %d, vendor requests %d, anthropic requests %d", status, len(vendor), len(anthropic))
	if status != http.StatusTooManyRequests {
		t.Fatalf("client status = %d, want the vendor's 429", status)
	}
	if len(vendor) != 1 || len(anthropic) != 0 {
		t.Fatalf("vendor saw %d and Anthropic %d requests, want 1 and 0", len(vendor), len(anthropic))
	}
	if got := d.boundAccount(t, sess); got != ds1 {
		t.Fatalf("session bound to %s, want it left on ds-1 %s", got, ds1)
	}
}

// An account that is gone, as a row or as a keyring credential, leaves its
// session bound to nothing it can use. The proxy cannot tell which pool the
// session belongs to, so nothing reaches either upstream, and it answers with
// its own 401 so Claude Code shows its login prompt instead of retrying forever.
func TestUpstreamProfileE2E_removedAccountNeverFallsBackToAnthropic_Accounts_AC301502(t *testing.T) {
	for name, tc := range map[string]struct {
		profile bool
		remove  func(d *e2eDaemon, id string) error
	}{
		"profile account row removed":   {profile: true, remove: func(d *e2eDaemon, id string) error { return d.accounts.Delete(d.ctx, id) }},
		"profile key missing":           {profile: true, remove: func(d *e2eDaemon, id string) error { return d.creds.Delete(id) }},
		"Anthropic account row removed": {remove: func(d *e2eDaemon, id string) error { return d.accounts.Delete(d.ctx, id) }},
		"Anthropic token missing":       {remove: func(d *e2eDaemon, id string) error { return d.creds.Delete(id) }},
	} {
		t.Run(name, func(t *testing.T) {
			d := newE2EDaemon(t)
			bound := d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-anthropic"))
			if tc.profile {
				bound = d.addProfileAccount(t, "ds-2", "key-two")
			}
			sess := d.boundSession(t, bound)
			if err := tc.remove(d, bound); err != nil {
				t.Fatalf("remove: %v", err)
			}

			status := d.send(t, sess)

			vendor, anthropic := d.upstream.snapshot()
			t.Logf("client status %d, vendor requests %d, anthropic requests %d", status, len(vendor), len(anthropic))
			if status != http.StatusUnauthorized {
				t.Fatalf("client status = %d, want the proxy's own 401", status)
			}
			if len(vendor) != 0 || len(anthropic) != 0 {
				t.Fatalf("vendor saw %d and Anthropic %d requests, want 0 and 0", len(vendor), len(anthropic))
			}
		})
	}
}

// After a swap the proxy keeps the new account's auth for the session. When
// that account is then removed and its key is limited too, rotation has no
// pool to choose from and must not pick an Anthropic account.
func TestUpstreamProfileE2E_removedSwapTargetNeverRotatesToAnthropic_Accounts_AC301502(t *testing.T) {
	d := newE2EDaemon(t)
	ds1 := d.addProfileAccount(t, "ds-1", "key-one")
	d.addAccount(t, "work", "", "", []byte("sk-ant-oat01-anthropic"))
	ds2 := d.addProfileAccount(t, "ds-2", "key-two")
	sess := d.boundSession(t, ds1)
	if status := d.send(t, sess); status != http.StatusOK {
		t.Fatalf("first request status = %d, want the swap's 200", status)
	}
	if err := d.accounts.Delete(d.ctx, ds2); err != nil {
		t.Fatalf("delete ds-2: %v", err)
	}
	d.upstream.limit("key-two")

	status := d.send(t, sess)

	vendor, anthropic := d.upstream.snapshot()
	t.Logf("client status %d, vendor requests %d, anthropic requests %d", status, len(vendor), len(anthropic))
	if status != http.StatusTooManyRequests {
		t.Fatalf("client status = %d, want the vendor's 429", status)
	}
	if len(anthropic) != 0 {
		t.Fatalf("Anthropic saw %d requests, want 0", len(anthropic))
	}
}
