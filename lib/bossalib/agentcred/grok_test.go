package agentcred

import (
	"errors"
	"testing"
)

func TestParseGrokAuth(t *testing.T) {
	auth, err := ParseGrokAuth([]byte(`{"https://accounts.x.ai/sign-in":{},"https://auth.x.ai::client":{"key":"fake-key","auth_mode":"oidc","user_id":"user-1","team_id":"team-1","refresh_token":"fake-refresh"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := (GrokAuth{Key: "fake-key", RefreshToken: "fake-refresh", UserID: "user-1", TeamID: "team-1"}); auth != want {
		t.Errorf("auth = %+v; want %+v", auth, want)
	}
	for _, blob := range []string{"", "not json", "{}", `{"a":{"user_id":"user-1"}}`} {
		if _, err := ParseGrokAuth([]byte(blob)); !errors.Is(err, ErrGrokAuthInvalid) {
			t.Errorf("ParseGrokAuth(%q) = %v; want ErrGrokAuthInvalid", blob, err)
		}
	}
}
