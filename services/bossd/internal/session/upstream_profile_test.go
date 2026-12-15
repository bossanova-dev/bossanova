package session

import (
	"context"
	"errors"
	"testing"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/rotation"
)

func TestPrepareFailover_profileTargetHandsTheProxyItsProfile(t *testing.T) {
	profile, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: "deepseek", BaseURL: "https://api.deepseek.com/anthropic", AuthScheme: agentcred.AuthSchemeBearer,
		APIKey: "sk-vendor-two", Models: agentcred.ModelMap{Default: "deepseek-chat"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := newRotationFixture(t)
	enableFailoverProxy(f.lc)
	f.decider.outcome = rotation.Outcome{
		Kind:        rotation.OutcomeRotate,
		NextAccount: &domain.AgentAccount{ID: "ds-2", Provider: domain.AgentAccountProviderClaude, UpstreamName: "deepseek"},
	}
	f.materializer.env = map[string]string{domain.UpstreamProfileEnvKey: "deepseek"}
	f.materializer.profile = profile

	res, err := f.lc.PrepareFailover(context.Background(), f.sessionID, 429)
	if err != nil {
		t.Fatalf("PrepareFailover: %v", err)
	}

	if !res.Rotate || res.NextAccountID != "ds-2" || res.Auth.Profile() != profile || res.Auth.OAuthToken() != "" {
		t.Fatalf("result = rotate %v next %q auth %v, want a rotate to ds-2 carrying its profile", res.Rotate, res.NextAccountID, res.Auth)
	}
}

// A third-party account whose profile cannot be resolved must answer with the
// retryable unavailable error: a zero auth or a plain error would let the proxy
// forward the request, prompt included, to Anthropic.
func TestCurrentUpstream_unresolvableProfileIsUnavailable_Accounts_AC301502(t *testing.T) {
	for name, configure := range map[string]func(m *fakeAccountMaterializer){
		"materialize refused": func(m *fakeAccountMaterializer) { m.err = errors.New("parse upstream profile: bad") },
		"resolved to an OAuth bearer": func(m *fakeAccountMaterializer) {
			m.env = map[string]string{claudeOAuthTokenEnvKey: "oauth"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRotationFixture(t)
			enableFailoverProxy(f.lc)
			configure(f.materializer)
			f.lc.SetAgentAccountGetter(func(context.Context, string) (*domain.AgentAccount, error) {
				return &domain.AgentAccount{ID: "acct-capped", Provider: domain.AgentAccountProviderClaude, UpstreamName: "deepseek"}, nil
			})

			auth, err := f.lc.CurrentUpstream(context.Background(), f.sessionID)

			if !errors.Is(err, domain.ErrBearerUnavailable) || !auth.IsZero() {
				t.Fatalf("CurrentUpstream = %v, %v; want zero auth and ErrBearerUnavailable", auth, err)
			}
		})
	}
}
