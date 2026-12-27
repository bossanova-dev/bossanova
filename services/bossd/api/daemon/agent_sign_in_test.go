package server

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/agentsignin"
	"github.com/recurser/bossd/internal/domain"
)

func codexSignIn(user, refresh string) []byte {
	claims := `{"email":"` + user + `@example.com","https://api.openai.com/auth":{"chatgpt_account_id":"team","chatgpt_user_id":"` + user + `"}}`
	idToken := "h." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".s"
	return []byte(`{"access":"a","refresh":"` + refresh + `","id_token":"` + idToken + `"}`)
}

func TestSigningInAddsAnAccountAndThenRenewsIt(t *testing.T) {
	creds := newFakeCredStore()
	srv, store := newAccountServer(t, creds, &fakeSmoke{})
	ctx := context.Background()
	first, err := srv.storeSignIn(ctx, "codex", "", codexSignIn("ada", "r1"))
	if err != nil {
		t.Fatal(err)
	}
	added, err := store.Get(ctx, first)
	if err != nil || added.Label != "ada@example.com" {
		t.Fatalf("added %+v, %v", added, err)
	}
	again, err := srv.storeSignIn(ctx, "codex", "", codexSignIn("ada", "r2"))
	if err != nil || again != first {
		t.Fatalf("signing in again gave account %q, %v, want %q", again, err, first)
	}
	if blob, _ := creds.Load(first); !strings.Contains(string(blob), "r2") {
		t.Fatal("the account kept its old login")
	}
	if other, err := srv.storeSignIn(ctx, "codex", "", codexSignIn("grace", "r3")); err != nil || other == first {
		t.Fatalf("another person's sign-in gave account %q, %v", other, err)
	}
}

func TestASignInTheAgentRefusesLeavesNoAccount(t *testing.T) {
	srv, store := newAccountServer(t, newFakeCredStore(), &fakeSmoke{err: errors.New("no plan")})
	_, err := srv.storeSignIn(context.Background(), "claude", "", []byte("sk-ant-oat01-0123456789abcdefghij"))
	var refusal *agentsignin.Refusal
	if !errors.As(err, &refusal) || strings.Contains(err.Error(), "no plan") {
		t.Fatalf("err = %v", err)
	}
	if left, err := store.List(context.Background()); err != nil || len(left) != 0 {
		t.Fatalf("left %v, %v", left, err)
	}
}

func TestSignInLabelsAreNotRepeated(t *testing.T) {
	accounts := []*domain.AgentAccount{{Label: "claude"}, {Label: "Claude 2"}}
	if got := signInLabel("claude", []byte("sk-ant-oat01-x"), accounts); got != "Claude 3" {
		t.Fatalf("label = %q", got)
	}
}

func TestAnAgentThatIsNotInstalledSaysSo(t *testing.T) {
	srv := New(Config{LookAgentProgram: func(string) (string, error) { return "", errors.New("not found") }})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	_, err := srv.StartAgentSignIn(t.Context(), connect.NewRequest(&pb.StartAgentSignInRequest{Provider: "codex"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Codex isn’t installed on this computer yet") {
		t.Fatalf("err = %v", err)
	}
}
