package upstream

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
)

type countingRoundTripper struct{ sent int }

func (c *countingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	c.sent++
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
}

// TestSignInTransportSendsOnlyWithACredential covers a daemon that was signed
// out when it started: a command that reaches for the orchestrator has no token
// to put in the header.
func TestSignInTransportSendsOnlyWithACredential(t *testing.T) {
	next := &countingRoundTripper{}
	transport := NewSignInTransport(NewSessionTokenHolder(""), next)
	for _, header := range []string{"", "Bearer ", "Bearer"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://orchestrator.invalid", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", header)
		resp, err := transport.RoundTrip(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrSignedOut) || connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("Authorization %q: err = %v, want an unauthenticated ErrSignedOut", header, err)
		}
	}
	if next.sent != 0 {
		t.Fatalf("sent %d requests without a credential", next.sent)
	}
}

// TestTokenFromAnEndedSignInIsNotStored covers a registration that outlives a
// logout and the login after it: its token belongs to the old sign-in.
func TestTokenFromAnEndedSignInIsNotStored(t *testing.T) {
	tokens := NewSessionTokenHolder("first")
	old := tokens.Session()

	tokens.SignOut()
	tokens.Set("late")
	if tokens.CompareAndSwap("", "late") {
		t.Error("a signed-out holder swapped a token in")
	}
	if got := tokens.Get(); got != "" {
		t.Fatalf("token while signed out = %q, want none", got)
	}

	tokens.SignIn()
	if tokens.SetForSession(old, "stale") {
		t.Error("stored a token obtained under the ended sign-in")
	}
	if !tokens.SetForSession(tokens.Session(), "second") || tokens.Get() != "second" {
		t.Fatalf("token after signing in = %q, want second", tokens.Get())
	}
}
