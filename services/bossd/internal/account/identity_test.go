package account

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func TestDeriveIdentity(t *testing.T) {
	token := func(workspace, user, email string) string {
		payload := fmt.Sprintf(`{"email":%q,"https://api.openai.com/auth":{"chatgpt_account_id":%q,"chatgpt_user_id":%q}}`, email, workspace, user)
		return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
	}
	for _, tc := range []struct{ name, provider, credential, identity string }{
		{"store", "codex", fmt.Sprintf(`{"id_token":%q}`, token("workspace", "user", "ignored")), "codex\x00workspace\x00user"},
		{"auth file", "codex", fmt.Sprintf(`{"tokens":{"id_token":%q}}`, token("workspace", "user", "ignored")), "codex\x00workspace\x00user"},
		{"email fallback", "codex", fmt.Sprintf(`{"id_token":%q}`, token("workspace", "", "USER@Example.com")), "codex\x00workspace\x00user@example.com"},
		{"other workspace", "codex", fmt.Sprintf(`{"id_token":%q}`, token("other", "user", "ignored")), "codex\x00other\x00user"},
		{"missing user", "codex", fmt.Sprintf(`{"id_token":%q}`, token("workspace", "", "")), ""},
		{"missing workspace", "codex", fmt.Sprintf(`{"id_token":%q}`, token("", "user", "")), ""},
		{"claude", "claude", "setup-token", ""},
		{"garbage", "codex", "garbage", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := DeriveIdentity(context.Background(), tc.provider, "label", []byte(tc.credential), nil)
			want := domain.AgentAccountIdentity{Kind: domain.AgentAccountIdentityKindNone}
			if tc.identity != "" {
				digest := sha256.Sum256([]byte(tc.identity))
				want = domain.AgentAccountIdentity{Kind: domain.AgentAccountIdentityKindCodexUser, Digest: hex.EncodeToString(digest[:])}
			}
			if got != want || got.IsConfident() != (tc.identity != "") {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestDeriveGrokIdentity(t *testing.T) {
	derive := func(key, user, team string) domain.AgentAccountIdentity {
		blob := fmt.Sprintf(`{"https://auth.x.ai::client":{"key":%q,"refresh_token":"r","user_id":%q,"team_id":%q}}`, key, user, team)
		return DeriveIdentity(t.Context(), "grok", "label", []byte(blob), nil)
	}
	first := derive("key-1", "user-1", "team-1")
	if !first.IsConfident() || first.Kind != domain.AgentAccountIdentityKindGrokUser {
		t.Fatalf("identity = %+v, want a Grok user", first)
	}
	if again := derive("key-2", "user-1", "team-1"); again != first {
		t.Error("signing in again reads as another account")
	}
	if team := derive("key-1", "user-1", "team-2"); team == first {
		t.Error("the same person's other team reads as the same account")
	}
}

// stubbedOrganizations maps tokens to organizations; an unknown token fails.
type stubbedOrganizations struct {
	orgs  map[string]string
	calls []string
}

func (f *stubbedOrganizations) OrganizationID(_ context.Context, token string) (string, error) {
	f.calls = append(f.calls, token)
	org, ok := f.orgs[token]
	if !ok {
		return "", errors.New("lookup failed")
	}
	return org, nil
}

func TestDeriveClaudeIdentity_Accounts_AC225501_AC225502(t *testing.T) {
	orgs := &stubbedOrganizations{orgs: map[string]string{"token-a": "org-1", "token-b": "org-1", "token-c": "org-2", "blank": "  "}}
	derive := func(label, token string) domain.AgentAccountIdentity {
		return DeriveIdentity(context.Background(), "claude", label, []byte(token), orgs)
	}
	work := derive("Work", " token-a\n")
	if work.Kind != domain.AgentAccountIdentityKindClaudeOrganizationLabel || len(work.Digest) != 64 || !work.IsConfident() {
		t.Fatalf("confident identity: %+v", work)
	}
	digest := sha256.Sum256([]byte("claude\x00org-1\x00work"))
	if work.Digest != hex.EncodeToString(digest[:]) {
		t.Fatalf("digest = %s", work.Digest)
	}
	if orgs.calls[0] != "token-a" {
		t.Fatalf("token not trimmed: %q", orgs.calls[0])
	}
	if other := derive("  work ", "token-b"); other != work {
		t.Fatalf("same org and normalized label differ: %+v vs %+v", other, work)
	}
	if personal := derive("personal", "token-b"); personal.Digest == work.Digest || !personal.IsConfident() {
		t.Fatalf("different label linked: %+v", personal)
	}
	if otherOrg := derive("work", "token-c"); otherOrg.Digest == work.Digest {
		t.Fatal("different org linked")
	}
	none := domain.AgentAccountIdentity{Kind: domain.AgentAccountIdentityKindNone}
	for name, got := range map[string]domain.AgentAccountIdentity{
		"resolver error": derive("work", "unknown"),
		"empty org":      derive("work", "blank"),
		"empty label":    derive(" \t ", "token-a"),
		"empty token":    derive("work", "  "),
		"nil resolver":   DeriveIdentity(context.Background(), "claude", "work", []byte("token-a"), nil),
		"other provider": DeriveIdentity(context.Background(), "opencode", "work", []byte("token-a"), orgs),
	} {
		if got != none || got.IsConfident() {
			t.Errorf("%s: got %+v, want none", name, got)
		}
	}
}

func TestDeriveAntigravityIdentity(t *testing.T) {
	got := DeriveIdentity(context.Background(), "antigravity", "work", []byte(`{"id_token_email":"  USER@Example.com "}`), nil)
	digest := sha256.Sum256([]byte("antigravity\x00user@example.com"))
	want := domain.AgentAccountIdentity{
		Kind:   domain.AgentAccountIdentityKindAntigravityUser,
		Digest: hex.EncodeToString(digest[:]),
	}
	if got != want || !got.IsConfident() {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	none := domain.AgentAccountIdentity{Kind: domain.AgentAccountIdentityKindNone}
	for name, cred := range map[string]string{
		"missing email": `{"token":{"refresh_token":"r"}}`,
		"blank email":   `{"id_token_email":"  "}`,
		"garbage":       `not-json`,
	} {
		if got := DeriveIdentity(context.Background(), "antigravity", "work", []byte(cred), nil); got != none || got.IsConfident() {
			t.Errorf("%s: got %+v, want none", name, got)
		}
	}
}

func TestDeriveClaudeIdentity_neverSendsAProfileKeyToAnthropic(t *testing.T) {
	orgs := &stubbedOrganizations{orgs: map[string]string{}}
	blob := []byte(`{"kind":"anthropic_compatible","name":"deepseek","base_url":"https://api.deepseek.com/anthropic","auth_scheme":"bearer","api_key":"sk-vendor","models":{"default":"deepseek-chat"}}`)

	got := DeriveIdentity(context.Background(), "claude", "ds", blob, orgs)

	if got != (domain.AgentAccountIdentity{Kind: domain.AgentAccountIdentityKindNone}) {
		t.Fatalf("identity = %+v, want none", got)
	}
	if len(orgs.calls) != 0 {
		t.Fatalf("organization lookup called %d times, want 0", len(orgs.calls))
	}
}
