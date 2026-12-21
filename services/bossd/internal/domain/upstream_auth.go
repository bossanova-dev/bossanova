package domain

import (
	"errors"

	"github.com/recurser/bossalib/agentcred"
)

// ErrUpstreamKeyRejected means a third-party endpoint refused a profile's key
// (401 or 403), as opposed to being unreachable or failing for another reason.
var ErrUpstreamKeyRejected = errors.New("upstream endpoint rejected the API key")

// UpstreamAuth is how the failover proxy authenticates one forwarded Claude
// request: an Anthropic subscription bearer, or a third-party profile whose
// endpoint, header scheme, key and model ids replace Anthropic's. The zero value
// means unbound, and the proxy forwards the client's own header to Anthropic.
// Both variants carry a secret, so it formats without either.
type UpstreamAuth struct {
	oauthToken string
	profile    *agentcred.UpstreamProfile
}

// OAuthUpstream authenticates to Anthropic with a subscription bearer. An empty
// token yields the zero (unbound) value.
func OAuthUpstream(token string) UpstreamAuth { return UpstreamAuth{oauthToken: token} }

// ProfileUpstream authenticates to the profile's own endpoint.
func ProfileUpstream(p *agentcred.UpstreamProfile) UpstreamAuth { return UpstreamAuth{profile: p} }

// IsZero reports the unbound value.
func (a UpstreamAuth) IsZero() bool { return a.oauthToken == "" && a.profile == nil }

// OAuthToken is the Anthropic bearer, or "" for a profile or the zero value.
func (a UpstreamAuth) OAuthToken() string { return a.oauthToken }

// Profile is the third-party profile, or nil for Anthropic.
func (a UpstreamAuth) Profile() *agentcred.UpstreamProfile { return a.profile }

func (a UpstreamAuth) String() string {
	switch {
	case a.profile != nil:
		return "upstream(" + a.profile.Name + ")"
	case a.oauthToken != "":
		return "upstream(anthropic)"
	default:
		return "upstream(unbound)"
	}
}

func (a UpstreamAuth) GoString() string { return a.String() }

// UpstreamProfileEnvKey marks a spawn env materialized for a third-party
// profile account. The env carries the profile's model aliases but no key: the
// failover proxy overlay replaces the marker with its URL and sentinel, and a
// spawn whose env still carries the marker must be refused, never started on
// the machine's own Claude login. Its value is the pool name, not a secret.
const UpstreamProfileEnvKey = "BOSS_UPSTREAM_PROFILE"

// UpstreamModelEnv is the part of a profile account's spawn env that makes
// Claude Code's model aliases resolve to the profile's ids. It is shared by a
// main agent on the pool and by the Claude children of a non-Claude agent, so
// both send ids the vendor serves. It never carries the key.
func UpstreamModelEnv(profile *agentcred.UpstreamProfile) map[string]string {
	return map[string]string{
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   profile.Models.For("opus"),
		"ANTHROPIC_DEFAULT_SONNET_MODEL": profile.Models.For("sonnet"),
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  profile.Models.For("haiku"),
	}
}
