package accountwiring

import (
	"context"
	"errors"
	"fmt"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/adapter/credmaterialize"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

// authFailureThirdPartyUpstream marks a third-party profile account, which has
// no headless OAuth run to verify with; the add-time ping checks its key, so
// the account stays eligible.
const authFailureThirdPartyUpstream = "third_party_upstream"

// unverifiableClass names why verification could not run at all, if it could not.
func unverifiableClass(err error) (string, bool) {
	switch {
	case errors.Is(err, agent.ErrAgentRunnerNotLoaded):
		return authFailureRunnerUnavailable, true
	case errors.Is(err, credmaterialize.ErrUpstreamProfile):
		return authFailureThirdPartyUpstream, true
	}
	return "", false
}

// isUpstreamProfileAccount reports whether a Claude account is a third-party
// profile account, by its row or by its stored blob, so either alone keeps it
// off every OAuth path.
func isUpstreamProfileAccount(acct *domain.AgentAccount, blob []byte) bool {
	return acct.Provider == domain.AgentAccountProviderClaude && (acct.UpstreamName != "" || agentcred.IsUpstreamProfileBlob(blob))
}

// profileSpawnEnv parses a third-party account's profile and returns its spawn
// env. The blob and the account row must name the same pool: a profile on an
// Anthropic row, or a token on a vendor row, would let selection and rotation,
// which read the row, route a session somewhere its credential does not go.
func profileSpawnEnv(acct *domain.AgentAccount, blob []byte) (map[string]string, error) {
	profile, err := agentcred.ParseUpstreamProfile(blob)
	if err != nil {
		return nil, fmt.Errorf("parse upstream profile: %w", err)
	}
	if profile.Name != acct.UpstreamName {
		return nil, fmt.Errorf("account %s is in upstream pool %q but its credential names %q", acct.ID, acct.UpstreamName, profile.Name)
	}
	return upstreamSpawnEnv(profile), nil
}

// upstreamSpawnEnv is a profile account's spawn env: Claude Code's model
// aliases resolve to the profile's ids, and the marker tells the failover proxy
// overlay to take over auth. It never carries the key.
func upstreamSpawnEnv(profile *agentcred.UpstreamProfile) map[string]string {
	return map[string]string{
		domain.UpstreamProfileEnvKey:     profile.Name,
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   profile.Models.For("opus"),
		"ANTHROPIC_DEFAULT_SONNET_MODEL": profile.Models.For("sonnet"),
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  profile.Models.For("haiku"),
	}
}

// UpstreamAuth resolves the credential the failover proxy presents for a
// Claude account: its third-party profile, or the OAuth bearer the plugin
// materializes. A profile is read straight from the keyring, so its key stays
// in bossd memory and never passes through a spawn env.
func (m *materializerAdapter) UpstreamAuth(ctx context.Context, accountID string) (domain.UpstreamAuth, error) {
	if m.creds == nil {
		return domain.UpstreamAuth{}, fmt.Errorf("upstream auth: %w: the daemon is wired without a credential store",
			account.ErrInjectionUndetermined)
	}
	env, err := m.MaterializeAgentAccount(ctx, accountID)
	if err != nil {
		return domain.UpstreamAuth{}, err
	}
	if env[domain.UpstreamProfileEnvKey] == "" {
		return domain.OAuthUpstream(env[claudeOAuthTokenEnv]), nil
	}
	blob, err := m.creds.Load(accountID)
	if err != nil {
		return domain.UpstreamAuth{}, fmt.Errorf("load upstream profile: %w", err)
	}
	profile, err := agentcred.ParseUpstreamProfile(blob)
	if err != nil {
		return domain.UpstreamAuth{}, fmt.Errorf("parse upstream profile: %w", err)
	}
	return domain.ProfileUpstream(profile), nil
}

const claudeOAuthTokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"

// upstreamAuthMaterializer is the proxy-auth capability of the production
// materializer adapter.
type upstreamAuthMaterializer interface {
	UpstreamAuth(ctx context.Context, accountID string) (domain.UpstreamAuth, error)
}

// UpstreamAuth returns the credential the failover proxy presents for account.
// A materializer without the capability yields the plugin's OAuth bearer, the
// only credential it can produce. It never logs the returned secret.
func (m *LifecycleMaterializer) UpstreamAuth(ctx context.Context, account *domain.AgentAccount) (domain.UpstreamAuth, error) {
	if m == nil || m.materializer == nil || account == nil {
		return domain.UpstreamAuth{}, nil
	}
	if src, ok := m.materializer.(upstreamAuthMaterializer); ok {
		return src.UpstreamAuth(ctx, account.ID)
	}
	env, err := m.materializer.MaterializeAgentAccount(ctx, account.ID)
	if err != nil {
		return domain.UpstreamAuth{}, err
	}
	return domain.OAuthUpstream(env[claudeOAuthTokenEnv]), nil
}
