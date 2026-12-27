package session

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/rotation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// --- rotation adapter fakes ---

type fakeRotationDecider struct {
	outcome rotation.Outcome
	err     error
	calls   int
	lastSig rotation.Signal
}

func (f *fakeRotationDecider) Decide(_ context.Context, sig rotation.Signal) (rotation.Outcome, error) {
	f.calls++
	f.lastSig = sig
	return f.outcome, f.err
}

type fakeAccountMaterializer struct {
	env               map[string]string
	profile           *agentcred.UpstreamProfile // non-nil ⇒ UpstreamAuth answers with this third-party profile
	err               error
	failUntil         int // return err for the first failUntil calls, then succeed (0 ⇒ honor err on every call)
	blockUntilContext bool
	calls             int
	lastAccount       *domain.AgentAccount
}

func (f *fakeAccountMaterializer) Materialize(ctx context.Context, account *domain.AgentAccount) (map[string]string, error) {
	f.calls++
	f.lastAccount = account
	if f.blockUntilContext {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.failUntil > 0 && f.calls <= f.failUntil {
		return nil, f.err
	}
	if f.failUntil > 0 {
		return f.env, nil
	}
	return f.env, f.err
}

func (f *fakeAccountMaterializer) UpstreamAuth(ctx context.Context, account *domain.AgentAccount) (domain.UpstreamAuth, error) {
	env, err := f.Materialize(ctx, account)
	if err != nil {
		return domain.UpstreamAuth{}, err
	}
	if f.profile != nil {
		return domain.ProfileUpstream(f.profile), nil
	}
	return domain.OAuthUpstream(env[claudeOAuthTokenEnvKey]), nil
}

type fakeRotationBinding struct {
	binding     RotationBinding
	bound       bool
	err         error
	lastSession *models.Session
}

func (f *fakeRotationBinding) CurrentBinding(_ context.Context, sess *models.Session) (RotationBinding, bool, error) {
	f.lastSession = sess
	return f.binding, f.bound, f.err
}

type fakeRateLimitProbe struct {
	snap  domain.UsageSnapshot
	err   error
	calls int
}

func (f *fakeRateLimitProbe) Probe(_ context.Context, _ string) (domain.UsageSnapshot, error) {
	f.calls++
	if f.err != nil {
		return domain.UsageSnapshot{}, f.err
	}
	return f.snap, nil
}

type adapterShapeMaterializer struct {
	supports       bool
	supportsCalls  int
	lastProvider   string
	env            map[string]string
	materializeID  string
	materializeErr error
}

func (m *adapterShapeMaterializer) SupportsRotation(_ context.Context, provider string) (bool, error) {
	m.supportsCalls++
	m.lastProvider = provider
	return m.supports, nil
}

func (m *adapterShapeMaterializer) MaterializeAgentAccount(_ context.Context, accountID string) (map[string]string, error) {
	m.materializeID = accountID
	return m.env, m.materializeErr
}

type adapterShapeAccountMaterializer struct{ mat *adapterShapeMaterializer }

func (m adapterShapeAccountMaterializer) Materialize(ctx context.Context, acct *domain.AgentAccount) (map[string]string, error) {
	if acct == nil {
		return nil, nil
	}
	return m.mat.MaterializeAgentAccount(ctx, acct.ID)
}

func (m adapterShapeAccountMaterializer) UpstreamAuth(ctx context.Context, acct *domain.AgentAccount) (domain.UpstreamAuth, error) {
	env, err := m.Materialize(ctx, acct)
	return domain.OAuthUpstream(env[claudeOAuthTokenEnvKey]), err
}

type adapterShapeRotationBinding struct{ mat *adapterShapeMaterializer }

func (b adapterShapeRotationBinding) CurrentBinding(ctx context.Context, sess *models.Session) (RotationBinding, bool, error) {
	if sess == nil || sess.AccountID == nil || *sess.AccountID == "" {
		return RotationBinding{}, false, nil
	}
	capable, err := b.mat.SupportsRotation(ctx, sess.AgentName)
	if err != nil {
		return RotationBinding{}, false, err
	}
	return RotationBinding{
		CappedAccountID: *sess.AccountID,
		Provider:        sess.AgentName,
		RotationCapable: capable,
	}, true, nil
}

// rotationFixture wires a Lifecycle in ImplementingPlan with a rotatable repo
// and the three rotation adapters, returning the pieces a test asserts on.
type rotationFixture struct {
	lc           *Lifecycle
	sessions     *mockSessionStore
	runner       *mockAgentRunner
	decider      *fakeRotationDecider
	binding      *fakeRotationBinding
	materializer *fakeAccountMaterializer
	probe        *fakeRateLimitProbe
	sessionID    string
}

func newRotationFixture(t *testing.T) *rotationFixture {
	t.Helper()
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	repos.repos["repo-1"] = &models.Repo{ID: "repo-1", CanAutoRotate: true, IsTrusted: true}

	oldID := "agent-old"
	sessions.sessions["sess-1"] = &models.Session{
		ID:             "sess-1",
		RepoID:         "repo-1",
		AgentName:      "claude",
		Model:          "opus",
		Plan:           "ORIGINAL PLAN BODY",
		WorktreePath:   t.TempDir(),
		AgentSessionID: &oldID,
		State:          machine.ImplementingPlan,
	}

	runner := newMockAgentRunner()
	runner.nextID = "agent-new"

	lc := &Lifecycle{
		sessions:    sessions,
		repos:       repos,
		agentRunner: runner,
		logger:      zerolog.Nop(),
	}
	lc.SetProofEnvResolver(fakeProofEnvResolver{env: map[string]string{"PROOF_ANTHROPIC_API_KEY": "proof-val"}})

	decider := &fakeRotationDecider{}
	binding := &fakeRotationBinding{
		binding: RotationBinding{CappedAccountID: "acct-capped", Provider: "claude", RotationCapable: true},
		bound:   true,
	}
	materializer := &fakeAccountMaterializer{env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "next-token"}}
	reset := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Millisecond)
	fetched := time.Now().UTC().Truncate(time.Millisecond)
	probe := &fakeRateLimitProbe{snap: domain.UsageSnapshot{
		Util5h:    1,
		Reset5h:   &reset,
		Status:    "RATE_LIMIT_PLAN_STATUS_RATE_LIMITED",
		FetchedAt: &fetched,
	}}
	lc.SetRotationDecider(decider.Decide)
	lc.SetRotationBinding(binding)
	lc.SetAgentAccountMaterializer(materializer)
	lc.SetRateLimitProbe(probe.Probe)

	return &rotationFixture{
		lc: lc, sessions: sessions, runner: runner,
		decider: decider, binding: binding, materializer: materializer, probe: probe,
		sessionID: "sess-1",
	}
}

// --- A. classifier table ---

func TestClassifyUsageLimit(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		wantOK    bool
		wantReset bool
	}{
		{"usage plain", "usage_limit_reached: try later", true, false},
		{"usage with reset", "You have reached your 5-hour limit", true, true},
		{"rate limited sentinel", "agent rate limit reached (429)", true, false},
		{"rate limited banner", "API Error: Request rejected (429) · This request would exceed your account's rate limit.", true, false},
		{"auth", "Please sign in again to continue", false, false},
		{"transient timeout", "the request timed out", false, false},
		{"transient 500", "server responded 500", false, false},
		{"empty", "", false, false},
		{"ambiguous limit prose", "the sky is the limit for this team", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reset, ok := classifyUsageLimit(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("classifyUsageLimit(%q) ok = %v, want %v", tc.in, ok, tc.wantOK)
			}
			if tc.wantReset && reset.IsZero() {
				t.Fatalf("classifyUsageLimit(%q) reset zero, want non-zero", tc.in)
			}
			if !tc.wantReset && !reset.IsZero() {
				t.Fatalf("classifyUsageLimit(%q) reset = %v, want zero", tc.in, reset)
			}
		})
	}
}

// --- C/D. rotate happy path + steering prefix (NAMED criterion) ---

func TestAttemptUsageLimitRotation_RotateHappyPath_SteeringPrefix(t *testing.T) {
	f := newRotationFixture(t)
	f.decider.outcome = rotation.Outcome{
		Kind:            rotation.OutcomeRotate,
		NextAccount:     &domain.AgentAccount{ID: "acct-next"},
		CooldownApplied: true,
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached: try later")
	if !handled {
		t.Fatal("expected handled=true on rotate")
	}
	if len(f.runner.started) != 1 {
		t.Fatalf("expected exactly 1 StartByAgent, got %d", len(f.runner.started))
	}
	call := f.runner.started[0]

	// NAMED acceptance criterion: the restarted prompt starts with the exact
	// steering notice, followed by the original plan.
	wantPrefix := "You were interrupted mid-task by an account switch. Verify current workspace/git/PR state before repeating any action (commits, pushes, comments may already exist)."
	if !strings.HasPrefix(call.plan, wantPrefix) {
		t.Fatalf("restarted prompt does not start with steering notice.\n got: %q", call.plan)
	}
	if call.plan != wantPrefix+"\n\nORIGINAL PLAN BODY" {
		t.Fatalf("restarted prompt = %q, want steering + \\n\\n + plan", call.plan)
	}
	// Resume points at the old agent session id.
	if call.resume == nil || *call.resume != "agent-old" {
		t.Fatalf("resume = %v, want agent-old", call.resume)
	}
	// Account overlay present and proof env preserved.
	if call.env["CLAUDE_CODE_OAUTH_TOKEN"] != "next-token" {
		t.Errorf("account overlay missing: env=%v", call.env)
	}
	if call.env["PROOF_ANTHROPIC_API_KEY"] != "proof-val" {
		t.Errorf("proof env not preserved: env=%v", call.env)
	}
	// Persisted state: new agent session id, incremented count, ImplementingPlan.
	s := f.sessions.sessions[f.sessionID]
	if s.AgentSessionID == nil || *s.AgentSessionID != "agent-new" {
		t.Errorf("AgentSessionID = %v, want agent-new", s.AgentSessionID)
	}
	if s.RotationAttemptCount != 1 {
		t.Errorf("RotationAttemptCount = %d, want 1", s.RotationAttemptCount)
	}
	if s.AccountID == nil || *s.AccountID != "acct-next" {
		t.Errorf("AccountID = %v, want acct-next", s.AccountID)
	}
	if s.State != machine.ImplementingPlan {
		t.Errorf("State = %v, want ImplementingPlan", s.State)
	}
	if f.materializer.lastAccount == nil || f.materializer.lastAccount.ID != "acct-next" {
		t.Errorf("materializer called with wrong account: %v", f.materializer.lastAccount)
	}
}

// TestAttemptUsageLimitRotation_AuditsResolvedAccountLabels ensures the
// headless usage-limit path stores the same human-readable account labels as
// chat, manual-switch, and failover rotation paths.
func TestAttemptUsageLimitRotation_AuditsResolvedAccountLabels(t *testing.T) {
	f := newRotationFixture(t)
	store := &capturingAuditStore{}
	f.lc.SetRotationRecorder(rotation.NewRecorder(store, zerolog.Nop()))
	f.lc.accountSwitchRegistry = mapSwitchRegistry{
		"acct-capped": {ID: "acct-capped", Label: "yuki@kamik.ai", Status: AgentAccountActive},
		"acct-next":   {ID: "acct-next", Label: "dave@kamik.ai", Status: AgentAccountActive},
	}
	f.decider.outcome = rotation.Outcome{
		Kind:            rotation.OutcomeRotate,
		NextAccount:     &domain.AgentAccount{ID: "acct-next"},
		CooldownApplied: true,
	}

	if !f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("expected handled=true on rotate")
	}
	if len(store.inserted) != 1 {
		t.Fatalf("want exactly one audit event, got %d", len(store.inserted))
	}
	if got, want := store.inserted[0].FromAccount, "yuki@kamik.ai"; got != want {
		t.Errorf("audit FromAccount = %q, want %q", got, want)
	}
	if got, want := store.inserted[0].ToAccount, "dave@kamik.ai"; got != want {
		t.Errorf("audit ToAccount = %q, want %q", got, want)
	}
}

// TestAttemptUsageLimitRotation_ExhaustedAuditsResolvedFromLabel ensures the
// all-accounts-exhausted audit resolves its from-side to the same human label
// every other rotation audit path stores, not the raw capped account id.
func TestAttemptUsageLimitRotation_ExhaustedAuditsResolvedFromLabel(t *testing.T) {
	f := newRotationFixture(t)
	store := &capturingAuditStore{}
	f.lc.SetRotationRecorder(rotation.NewRecorder(store, zerolog.Nop()))
	f.lc.accountSwitchRegistry = mapSwitchRegistry{
		"acct-capped": {ID: "acct-capped", Label: "yuki@kamik.ai", Status: AgentAccountActive},
	}
	resumeAt := time.Now().Add(90 * time.Minute)
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeAllExhausted, ResumeAt: resumeAt}

	if !f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("expected handled=true on all-exhausted park")
	}
	if len(store.inserted) != 1 {
		t.Fatalf("want exactly one audit event, got %d", len(store.inserted))
	}
	if got, want := store.inserted[0].FromAccount, "yuki@kamik.ai"; got != want {
		t.Errorf("exhausted audit FromAccount = %q, want resolved label %q", got, want)
	}
	if got, want := store.inserted[0].Outcome, "ROTATION_OUTCOME_EXHAUSTED"; got != want {
		t.Errorf("exhausted audit Outcome = %q, want %q", got, want)
	}
}

// TestRecordRotation_KeepsEmptyTargetForStatusOnly ensures a no-target outcome
// remains distinguishable from an explicit switch to unmanaged credentials.
func TestRecordRotation_KeepsEmptyTargetForStatusOnly(t *testing.T) {
	f := newRotationFixture(t)
	store := &capturingAuditStore{}
	f.lc.SetRotationRecorder(rotation.NewRecorder(store, zerolog.Nop()))
	f.lc.accountSwitchRegistry = mapSwitchRegistry{
		"": {ID: "", Label: "Unmanaged local credentials", Status: AgentAccountActive},
	}

	f.lc.recordRotation(context.Background(), f.sessions.sessions[f.sessionID], f.binding.binding,
		"ROTATION_OUTCOME_STATUS_ONLY_NO_CAPABILITY", "", "agent cannot rotate", nil)

	if len(store.inserted) != 1 {
		t.Fatalf("want exactly one audit event, got %d", len(store.inserted))
	}
	if got := store.inserted[0].ToAccount; got != "" {
		t.Errorf("audit ToAccount = %q, want empty for a no-target outcome", got)
	}
}

func TestAttemptUsageLimitRotation_RotatesThroughAdapterShapes(t *testing.T) {
	f := newRotationFixture(t)
	cappedID := "acct-capped"
	f.sessions.sessions[f.sessionID].AccountID = &cappedID

	mat := &adapterShapeMaterializer{
		supports: true,
		env:      map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "next-token"},
	}
	f.lc.SetRotationBinding(adapterShapeRotationBinding{mat: mat})
	f.lc.SetAgentAccountMaterializer(adapterShapeAccountMaterializer{mat: mat})
	f.decider.outcome = rotation.Outcome{
		Kind:            rotation.OutcomeRotate,
		NextAccount:     &domain.AgentAccount{ID: "acct-next"},
		CooldownApplied: true,
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached: try later")
	if !handled {
		t.Fatal("expected handled=true on rotate")
	}
	if mat.supportsCalls != 1 || mat.lastProvider != "claude" {
		t.Fatalf("SupportsRotation calls/provider = %d/%q, want 1/claude", mat.supportsCalls, mat.lastProvider)
	}
	if f.decider.lastSig.Provider != "claude" ||
		f.decider.lastSig.CappedAccountID != "acct-capped" ||
		!f.decider.lastSig.RotationCapable {
		t.Fatalf("rotation signal = %+v, want provider claude capped acct-capped capable true", f.decider.lastSig)
	}
	if mat.materializeID != "acct-next" {
		t.Fatalf("MaterializeAgentAccount called with %q, want acct-next", mat.materializeID)
	}
	if len(f.runner.started) != 1 {
		t.Fatalf("expected exactly 1 StartByAgent, got %d", len(f.runner.started))
	}
	call := f.runner.started[0]
	if !strings.HasPrefix(call.plan, steeringNotice+"\n\n") {
		t.Fatalf("restarted prompt missing steering notice prefix: %q", call.plan)
	}
	if call.env["CLAUDE_CODE_OAUTH_TOKEN"] != "next-token" {
		t.Fatalf("account env overlay missing: env=%v", call.env)
	}
	s := f.sessions.sessions[f.sessionID]
	if s.RotationAttemptCount != 1 {
		t.Fatalf("RotationAttemptCount = %d, want 1", s.RotationAttemptCount)
	}
	if s.State != machine.ImplementingPlan {
		t.Fatalf("State = %v, want ImplementingPlan", s.State)
	}
}

func TestAttemptUsageLimitRotation_ProbeGate(t *testing.T) {
	limitedReset := time.Date(2026, 7, 7, 17, 0, 0, 0, time.UTC)
	fetched := time.Date(2026, 7, 7, 15, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		snap        domain.UsageSnapshot
		probeErr    error
		wantHandled bool
		wantDecide  bool
		wantReset   *time.Time
	}{
		{
			name: "limited uses probe reset",
			snap: domain.UsageSnapshot{
				Util5h:    1,
				Reset5h:   &limitedReset,
				Status:    "RATE_LIMIT_PLAN_STATUS_RATE_LIMITED",
				FetchedAt: &fetched,
			},
			wantHandled: true,
			wantDecide:  true,
			wantReset:   &limitedReset,
		},
		{
			name: "healthy falls through",
			snap: domain.UsageSnapshot{
				Util5h:    0.08,
				Status:    "RATE_LIMIT_PLAN_STATUS_ACTIVE",
				FetchedAt: &fetched,
			},
		},
		{name: "probe error falls through", probeErr: context.Canceled},
		{name: "auth failure falls through", probeErr: status.Error(codes.Unauthenticated, "auth invalidated")},
		{
			name: "unsupported falls through",
			snap: domain.UsageSnapshot{
				Status:    "RATE_LIMIT_PLAN_STATUS_UNSUPPORTED",
				FetchedAt: &fetched,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRotationFixture(t)
			f.probe.snap = tt.snap
			f.probe.err = tt.probeErr
			f.decider.outcome = rotation.Outcome{
				Kind:            rotation.OutcomeRotate,
				NextAccount:     &domain.AgentAccount{ID: "acct-next"},
				CooldownApplied: true,
			}

			handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "You have reached your 5-hour limit")
			if handled != tt.wantHandled {
				t.Fatalf("handled = %v, want %v", handled, tt.wantHandled)
			}
			if (f.decider.calls > 0) != tt.wantDecide {
				t.Fatalf("decider calls = %d, want called=%v", f.decider.calls, tt.wantDecide)
			}
			if tt.wantReset != nil {
				if f.decider.lastSig.ResetAt == nil || !f.decider.lastSig.ResetAt.Equal(*tt.wantReset) {
					t.Fatalf("ResetAt = %v, want %v", f.decider.lastSig.ResetAt, *tt.wantReset)
				}
			}
			if !tt.wantDecide && len(f.runner.started) != 0 {
				t.Fatalf("starts = %d, want 0", len(f.runner.started))
			}
		})
	}
}

// Re-arm: rotated headless run arms the poll fallback with the new id.
func TestAttemptUsageLimitRotation_RearmsPollFallback(t *testing.T) {
	f := newRotationFixture(t)
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeRotate, NextAccount: &domain.AgentAccount{ID: "acct-next"}, CooldownApplied: true}

	armer := &fakePollArmer{}
	f.lc.pollArmer = armer
	f.lc.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"claude": newFakeAgent()}))

	if !f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("expected handled=true")
	}
	if !armer.armCalled || armer.armedID != "agent-new" {
		t.Fatalf("poll fallback not re-armed for rotated run: armed=%v id=%q", armer.armCalled, armer.armedID)
	}
}

// --- BOS-406: 429 / rate-limit routes through the SAME rotation machinery ---

// rateLimitExit is the flattened exit-error string a headless 429 surfaces
// (agenterr.ErrRateLimited{}.Error()), which re-classifies as KindRateLimited.
const rateLimitExit = "agent rate limit reached (429)"

// TestAttemptRateLimitRotation_RotateBranch: a probe-confirmed 429 with a
// candidate account available rotates-and-restarts, exactly like a usage cap.
func TestAttemptRateLimitRotation_RotateBranch(t *testing.T) {
	f := newRotationFixture(t)
	f.decider.outcome = rotation.Outcome{
		Kind:            rotation.OutcomeRotate,
		NextAccount:     &domain.AgentAccount{ID: "acct-next"},
		CooldownApplied: true,
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", rateLimitExit)
	if !handled {
		t.Fatal("expected handled=true on rate-limit rotate")
	}
	if len(f.runner.started) != 1 {
		t.Fatalf("expected exactly 1 StartByAgent, got %d", len(f.runner.started))
	}
	s := f.sessions.sessions[f.sessionID]
	if s.RotationAttemptCount != 1 || s.State != machine.ImplementingPlan {
		t.Fatalf("after rotate: count=%d state=%v, want 1/ImplementingPlan", s.RotationAttemptCount, s.State)
	}
}

// TestAttemptRateLimitRotation_ParkAllExhausted: a 429 with all accounts cooling
// parks the session until the earliest recovery time (OutcomeAllExhausted).
func TestAttemptRateLimitRotation_ParkAllExhausted(t *testing.T) {
	f := newRotationFixture(t)
	resumeAt := time.Date(2026, 7, 5, 15, 4, 0, 0, time.UTC)
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeAllExhausted, ResumeAt: resumeAt}

	var captured db.UpdateSessionParams
	f.sessions.updateHook = func(_ string, p db.UpdateSessionParams) error {
		if p.BlockedReason != nil {
			captured = p
		}
		return nil
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", rateLimitExit)
	if !handled {
		t.Fatal("expected handled=true on all-cooling park")
	}
	if len(f.runner.started) != 0 {
		t.Errorf("no restart expected on all-cooling, got %d", len(f.runner.started))
	}
	if f.sessions.sessions[f.sessionID].State != machine.Blocked {
		t.Errorf("session not parked to Blocked")
	}
	if captured.RotationResumeAt == nil || *captured.RotationResumeAt == nil {
		t.Fatalf("resume_at must be set on all-cooling park")
	}
	if **captured.RotationResumeAt != resumeAt.Format(time.RFC3339) {
		t.Errorf("resume_at = %q, want %q", **captured.RotationResumeAt, resumeAt.Format(time.RFC3339))
	}
}

// TestAttemptRateLimitRotation_NoEligibleAccount: a 429 where rotation is capable
// but no account is eligible falls through to Block AND records the distinct
// no-eligible outcome with the actionable NoEligibleAgentAccountDetail reason.
func TestAttemptRateLimitRotation_NoEligibleAccount(t *testing.T) {
	f := newRotationFixture(t)
	store := &capturingAuditStore{}
	f.lc.SetRotationRecorder(rotation.NewRecorder(store, zerolog.Nop()))
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeNoEligibleAgentAccount}

	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", rateLimitExit) {
		t.Fatal("no-eligible-account must return handled=false (today's Block)")
	}
	if len(store.inserted) != 1 {
		t.Fatalf("want exactly one audit event recorded, got %d", len(store.inserted))
	}
	ev := store.inserted[0]
	if ev.Outcome != "ROTATION_OUTCOME_STATUS_ONLY_NO_ELIGIBLE_ACCOUNT" {
		t.Fatalf("outcome = %q, want ROTATION_OUTCOME_STATUS_ONLY_NO_ELIGIBLE_ACCOUNT", ev.Outcome)
	}
	if ev.Detail != rotation.NoEligibleAgentAccountDetail {
		t.Fatalf("detail = %q, want NoEligibleAgentAccountDetail", ev.Detail)
	}
}

// TestAttemptRateLimitRotation_ProbeNegativeFallsThrough: a burst 429 whose probe
// says the account is NOT limited falls straight through to today's Block path
// with no rotation bookkeeping — the probe is the authority, the 429 is only the
// loose trigger.
func TestAttemptRateLimitRotation_ProbeNegativeFallsThrough(t *testing.T) {
	f := newRotationFixture(t)
	fetched := time.Date(2026, 7, 7, 15, 0, 0, 0, time.UTC)
	f.probe.snap = domain.UsageSnapshot{
		Util5h:    0.08,
		Status:    "RATE_LIMIT_PLAN_STATUS_ACTIVE",
		FetchedAt: &fetched,
	}
	f.decider.outcome = rotation.Outcome{
		Kind:            rotation.OutcomeRotate,
		NextAccount:     &domain.AgentAccount{ID: "acct-next"},
		CooldownApplied: true,
	}

	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", rateLimitExit) {
		t.Fatal("probe-negative 429 must return handled=false (today's Block)")
	}
	if f.decider.calls != 0 {
		t.Errorf("decider must not be called when probe says not-limited, got %d", f.decider.calls)
	}
	if len(f.runner.started) != 0 {
		t.Errorf("no restart on probe-negative 429, got %d", len(f.runner.started))
	}
}

// --- Bounded-attempts exhaustion park ---

func TestAttemptUsageLimitRotation_BoundedExhaustionPark(t *testing.T) {
	f := newRotationFixture(t)
	f.sessions.sessions[f.sessionID].RotationAttemptCount = 3 // == default MaxRotations

	var captured db.UpdateSessionParams
	f.sessions.updateHook = func(_ string, p db.UpdateSessionParams) error {
		if p.BlockedReason != nil {
			captured = p
		}
		return nil
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached")
	if !handled {
		t.Fatal("expected handled=true on bounded-exhaustion park")
	}
	if f.decider.calls != 0 {
		t.Errorf("decider should NOT be called on bounded exhaustion, got %d calls", f.decider.calls)
	}
	if len(f.runner.started) != 0 {
		t.Errorf("no restart expected, got %d", len(f.runner.started))
	}
	if f.sessions.sessions[f.sessionID].State != machine.Blocked {
		t.Errorf("session not parked to Blocked")
	}
	if captured.BlockedReason == nil || *captured.BlockedReason == nil || !strings.Contains(**captured.BlockedReason, "max rotations") {
		t.Errorf("reason should mention max rotations, got %v", captured.BlockedReason)
	}
	if captured.RotationResumeAt != nil {
		t.Errorf("resume_at should be NULL on bounded exhaustion, got %v", captured.RotationResumeAt)
	}
}

func TestAttemptUsageLimitRotation_BoundedExhaustionRequiresConfirmedProbe(t *testing.T) {
	f := newRotationFixture(t)
	f.sessions.sessions[f.sessionID].RotationAttemptCount = 3 // == default MaxRotations
	fetched := time.Date(2026, 7, 7, 15, 0, 0, 0, time.UTC)
	f.probe.snap = domain.UsageSnapshot{
		Util5h:    0.08,
		Status:    "RATE_LIMIT_PLAN_STATUS_ACTIVE",
		FetchedAt: &fetched,
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached")
	if handled {
		t.Fatal("healthy probe must fall through even when max rotations is reached")
	}
	if f.decider.calls != 0 {
		t.Fatalf("decider calls = %d, want 0", f.decider.calls)
	}
	if f.sessions.sessions[f.sessionID].State == machine.Blocked {
		t.Fatal("healthy probe must not park the session as bounded exhaustion")
	}
}

func TestAttemptUsageLimitRotation_UsesLiveMaxRotations(t *testing.T) {
	f := newRotationFixture(t)
	enabled := true
	f.lc.SetRotationConfig(config.ManagedAgentAccountsConfig{MaxRotationsPerRun: 1})
	f.lc.SetRotationConfigLoader(func() (config.ManagedAgentAccountsConfig, error) {
		return config.ManagedAgentAccountsConfig{
			Enabled:            &enabled,
			MaxRotationsPerRun: 5,
		}, nil
	})
	f.sessions.sessions[f.sessionID].RotationAttemptCount = 1
	f.decider.outcome = rotation.Outcome{
		Kind:            rotation.OutcomeRotate,
		NextAccount:     &domain.AgentAccount{ID: "acct-next"},
		CooldownApplied: true,
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached")
	if !handled {
		t.Fatal("expected handled=true")
	}
	if f.decider.calls != 1 {
		t.Fatalf("decider calls = %d, want 1 (live max should allow rotation)", f.decider.calls)
	}
	if len(f.runner.started) != 1 {
		t.Fatalf("started runs = %d, want 1", len(f.runner.started))
	}
}

// --- All-cooling park ---

func TestAttemptUsageLimitRotation_AllCoolingPark(t *testing.T) {
	f := newRotationFixture(t)
	resumeAt := time.Date(2026, 7, 5, 15, 4, 0, 0, time.UTC)
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeAllExhausted, ResumeAt: resumeAt}

	var captured db.UpdateSessionParams
	f.sessions.updateHook = func(_ string, p db.UpdateSessionParams) error {
		if p.BlockedReason != nil {
			captured = p
		}
		return nil
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached")
	if !handled {
		t.Fatal("expected handled=true on all-cooling park")
	}
	if len(f.runner.started) != 0 {
		t.Errorf("no restart expected on all-cooling, got %d", len(f.runner.started))
	}
	if f.sessions.sessions[f.sessionID].State != machine.Blocked {
		t.Errorf("session not parked to Blocked")
	}
	if captured.RotationResumeAt == nil || *captured.RotationResumeAt == nil {
		t.Fatalf("resume_at must be set on all-cooling park")
	}
	if **captured.RotationResumeAt != resumeAt.Format(time.RFC3339) {
		t.Errorf("resume_at = %q, want %q", **captured.RotationResumeAt, resumeAt.Format(time.RFC3339))
	}
	if captured.BlockedReason == nil || *captured.BlockedReason == nil || !strings.Contains(**captured.BlockedReason, "15:04") {
		t.Errorf("reason should mention cooling time 15:04, got %v", captured.BlockedReason)
	}
}

// --- Kill switch + per-repo opt-out ---

func TestAttemptUsageLimitRotation_KillSwitch(t *testing.T) {
	f := newRotationFixture(t)
	disabled := false
	f.lc.SetRotationConfig(config.ManagedAgentAccountsConfig{Enabled: &disabled})
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeRotate, NextAccount: &domain.AgentAccount{ID: "x"}, CooldownApplied: true}

	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("kill switch must return handled=false")
	}
	if f.decider.calls != 0 || len(f.runner.started) != 0 {
		t.Error("no rotation work should happen with kill switch")
	}
}

func TestAttemptUsageLimitRotation_RepoOptOut(t *testing.T) {
	f := newRotationFixture(t)
	f.lc.repos.(*mockRepoStore).repos["repo-1"].CanAutoRotate = false
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeRotate, NextAccount: &domain.AgentAccount{ID: "x"}, CooldownApplied: true}

	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("repo opt-out must return handled=false")
	}
	if len(f.runner.started) != 0 {
		t.Error("no restart with repo opt-out")
	}
}

// --- Regression: generic crash is not intercepted ---

func TestAttemptUsageLimitRotation_GenericCrashNotIntercepted(t *testing.T) {
	f := newRotationFixture(t)
	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "panic: nil pointer dereference") {
		t.Fatal("generic crash must not be handled by rotation")
	}
	if f.decider.calls != 0 || len(f.runner.started) != 0 {
		t.Error("generic crash must not trigger rotation work")
	}
}

// --- Duplicate signals -> single rotation ---

func TestAttemptUsageLimitRotation_DuplicateSignalSwallowed(t *testing.T) {
	f := newRotationFixture(t)
	f.decider.outcome = rotation.Outcome{
		Kind:            rotation.OutcomeRotate,
		NextAccount:     &domain.AgentAccount{ID: "acct-next"},
		CooldownApplied: false, // engine already applied cooldown for the original signal
	}

	handled := f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached")
	if !handled {
		t.Fatal("duplicate cap should be swallowed as handled=true")
	}
	if len(f.runner.started) != 0 {
		t.Fatalf("duplicate cap must NOT restart, got %d restarts", len(f.runner.started))
	}
}

// --- Status-only -> falls through to Block ---

func TestAttemptUsageLimitRotation_StatusOnlyFallsThrough(t *testing.T) {
	f := newRotationFixture(t)
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeStatusOnly}
	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("status-only must return handled=false (today's Block)")
	}
}

// capturingAuditStore records every inserted rotation audit event so a test can
// assert what outcome the headless usage-limit path persisted.
type capturingAuditStore struct{ inserted []rotation.AuditEvent }

func (s *capturingAuditStore) Create(_ context.Context, ev rotation.AuditEvent) error {
	s.inserted = append(s.inserted, ev)
	return nil
}

func (s *capturingAuditStore) ListBySession(_ context.Context, _ string, _ int) ([]rotation.AuditEvent, error) {
	return nil, nil
}

// TestAttemptUsageLimitRotation_NoEligibleAccountRecordsOutcome pins BOS-327: the
// engine's OutcomeNoEligibleAgentAccount (all disabled/failed) is a SECOND consumer of
// the engine outcome beyond the chat rotator. It must fall through to Block AND
// record the distinct ROTATION_OUTCOME_STATUS_ONLY_NO_ELIGIBLE_ACCOUNT with the
// single-sourced actionable detail — not silently drop into the default (which
// would record nothing, the pre-fix regression).
func TestAttemptUsageLimitRotation_NoEligibleAccountRecordsOutcome(t *testing.T) {
	f := newRotationFixture(t)
	store := &capturingAuditStore{}
	f.lc.SetRotationRecorder(rotation.NewRecorder(store, zerolog.Nop()))
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeNoEligibleAgentAccount}

	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("no-eligible-account must return handled=false (today's Block)")
	}
	if len(store.inserted) != 1 {
		t.Fatalf("want exactly one audit event recorded, got %d", len(store.inserted))
	}
	ev := store.inserted[0]
	if ev.Outcome != "ROTATION_OUTCOME_STATUS_ONLY_NO_ELIGIBLE_ACCOUNT" {
		t.Fatalf("outcome = %q, want ROTATION_OUTCOME_STATUS_ONLY_NO_ELIGIBLE_ACCOUNT", ev.Outcome)
	}
	if ev.Detail != rotation.NoEligibleAgentAccountDetail {
		t.Fatalf("detail = %q, want the single-sourced NoEligibleAgentAccountDetail %q", ev.Detail, rotation.NoEligibleAgentAccountDetail)
	}
}

// --- Unbound session -> falls through ---

func TestAttemptUsageLimitRotation_UnboundFallsThrough(t *testing.T) {
	f := newRotationFixture(t)
	f.binding.bound = false
	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("unbound session must return handled=false")
	}
	if f.decider.calls != 0 {
		t.Error("decider must not be called when unbound")
	}
}

// --- Wiring: SignalSessionRunComplete top-of-function intercept ---

// A handled usage-limit rotation returns before the finalize/block fan-out; a
// generic crash flows through to the normal fan-out (regression).
func TestSignalSessionRunComplete_RotationInterceptWiring(t *testing.T) {
	t.Run("usage-limit rotates and skips fan-out", func(t *testing.T) {
		f := newRotationFixture(t)
		f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeRotate, NextAccount: &domain.AgentAccount{ID: "acct-next"}, CooldownApplied: true}
		completer := &recordingPollCompleter{}
		f.lc.SetPollCompleter(completer)

		f.lc.SignalSessionRunComplete(f.sessionID, "agent-old", "usage_limit_reached")

		if len(f.runner.started) != 1 {
			t.Fatalf("expected rotation restart, got %d starts", len(f.runner.started))
		}
		if completer.count() != 0 {
			t.Errorf("handled rotation must skip the finalize fan-out, got %d completer calls", completer.count())
		}
	})

	t.Run("generic crash flows to fan-out and blocks", func(t *testing.T) {
		f := newRotationFixture(t)
		completer := &recordingPollCompleter{}
		f.lc.SetPollCompleter(completer)

		f.lc.SignalSessionRunComplete(f.sessionID, "agent-old", "panic: nil pointer dereference")

		if len(f.runner.started) != 0 {
			t.Errorf("generic crash must not restart, got %d starts", len(f.runner.started))
		}
		if completer.count() != 1 {
			t.Errorf("generic crash must run the fan-out, got %d completer calls", completer.count())
		}
		// finalizeHeadlessRunIfApplicable blocks the non-unattended headless run.
		if f.sessions.sessions[f.sessionID].State != machine.Blocked {
			t.Errorf("generic crash should Block the session, state=%v", f.sessions.sessions[f.sessionID].State)
		}
	})
}

// TestSignalSessionRunComplete_ReleasesHookTokenBeforeRotationIntercept pins
// the ordering the BOS-486 release depends on: the rotation intercept RETURNS
// EARLY when it handles a usage-limited exit, so the question-hook token of the
// rotated-away agent session must be dropped ahead of it. Release it after the
// intercept and every rotated run strands a token in the registry for the
// daemon's lifetime.
func TestSignalSessionRunComplete_ReleasesHookTokenBeforeRotationIntercept(t *testing.T) {
	f := newRotationFixture(t)
	f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeRotate, NextAccount: &domain.AgentAccount{ID: "acct-next"}, CooldownApplied: true}
	reg := newFakeQuestionHookRegistrar()
	f.lc.SetQuestionHookRegistrar(reg)

	f.lc.SignalSessionRunComplete(f.sessionID, "agent-old", "usage_limit_reached")

	if len(f.runner.started) != 1 {
		t.Fatalf("precondition failed: expected the rotation restart, got %d starts", len(f.runner.started))
	}
	if got := reg.releasedIDs(); len(got) != 1 || got[0] != "agent-old" {
		t.Errorf("released = %v, want [agent-old] even though the rotation intercept returned early", got)
	}
}

// --- Not ImplementingPlan -> falls through ---

func TestAttemptUsageLimitRotation_WrongStateFallsThrough(t *testing.T) {
	f := newRotationFixture(t)
	f.sessions.sessions[f.sessionID].State = machine.Blocked
	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("non-ImplementingPlan session must return handled=false")
	}
}

// --- Nil adapters -> falls through ---

func TestAttemptUsageLimitRotation_NilAdaptersFallThrough(t *testing.T) {
	f := newRotationFixture(t)
	f.lc.rotationBinding = nil
	if f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("nil binding must return handled=false")
	}

	f2 := newRotationFixture(t)
	f2.lc.rotationDecider = nil
	if f2.lc.attemptUsageLimitRotation(context.Background(), f2.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("nil decider must return handled=false")
	}

	f3 := newRotationFixture(t)
	f3.lc.rateLimitProbe = nil
	if f3.lc.attemptUsageLimitRotation(context.Background(), f3.sessionID, "agent-old", "usage_limit_reached") {
		t.Fatal("nil rate-limit probe must return handled=false")
	}
}

func TestHasLiveRotationSeams(t *testing.T) {
	f := newRotationFixture(t)
	if !f.lc.HasLiveRotationSeams() {
		t.Fatal("HasLiveRotationSeams = false, want true when binding and materializer are wired")
	}

	f.lc.rotationBinding = nil
	if f.lc.HasLiveRotationSeams() {
		t.Fatal("HasLiveRotationSeams = true with nil binding, want false")
	}

	f = newRotationFixture(t)
	f.lc.accountMaterializer = nil
	if f.lc.HasLiveRotationSeams() {
		t.Fatal("HasLiveRotationSeams = true with nil materializer, want false")
	}

	f = newRotationFixture(t)
	f.lc.rateLimitProbe = nil
	if f.lc.HasLiveRotationSeams() {
		t.Fatal("HasLiveRotationSeams = true with nil probe, want false")
	}
}

// TestReplacementRunSites_SendRepoProjectTrust pins BOS-1562 at the rotation
// and orphan-resume sites: each passes its session's repo through to the
// headless replacement run, so an untrusted repo's run revokes any pre-trust of
// the worktree's own agent configuration and a trusted one grants.
func TestReplacementRunSites_SendRepoProjectTrust(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		want := pb.ProjectTrustDecision_PROJECT_TRUST_DECISION_REVOKE
		if trusted {
			want = pb.ProjectTrustDecision_PROJECT_TRUST_DECISION_GRANT
		}
		t.Run(fmt.Sprintf("rotation/trusted=%v", trusted), func(t *testing.T) {
			f := newRotationFixture(t)
			f.lc.repos.(*mockRepoStore).repos["repo-1"].IsTrusted = trusted
			f.decider.outcome = rotation.Outcome{Kind: rotation.OutcomeRotate, NextAccount: &domain.AgentAccount{ID: "acct-next"}, CooldownApplied: true}
			if !f.lc.attemptUsageLimitRotation(context.Background(), f.sessionID, "agent-old", "usage_limit_reached: try later") {
				t.Fatal("expected handled=true on rotate")
			}
			if len(f.runner.started) != 1 || f.runner.started[0].projectTrust != want {
				t.Fatalf("start calls = %+v, want one with project trust %v", f.runner.started, want)
			}
		})
		t.Run(fmt.Sprintf("orphan-resume/trusted=%v", trusted), func(t *testing.T) {
			f := newOrphanResumeFixture(t)
			f.lc.repos.(*mockRepoStore).repos["repo-1"].IsTrusted = trusted
			f.lc.SetAgents(agent.NewClients(map[string]agent.RunnerClient{"claude": newFakeAgent()}))
			f.lc.agentChats = &mockAgentChatStore{chatsBySession: map[string][]*domain.AgentChat{
				f.sessionID: {{ID: "chat-primary", SessionID: f.sessionID, AgentSessionID: "agent-old"}},
			}}
			if n := f.lc.ResumeOrphanedHeadlessRuns(context.Background()); n != 1 {
				t.Fatalf("resumed = %d, want 1", n)
			}
			if len(f.runner.started) != 1 || f.runner.started[0].projectTrust != want {
				t.Fatalf("start calls = %+v, want one with project trust %v", f.runner.started, want)
			}
		})
	}
}

// currentBearerForTest is CurrentUpstream's Anthropic bearer, for the tests
// written against the OAuth path.
func (l *Lifecycle) currentBearerForTest(ctx context.Context, target string) (string, error) {
	auth, err := l.CurrentUpstream(ctx, target)
	return auth.OAuthToken(), err
}
