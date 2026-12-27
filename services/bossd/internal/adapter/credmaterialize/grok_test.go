package credmaterialize

import (
	"bytes"
	"os"
	"testing"

	"github.com/rs/zerolog"
)

// Grok renews its login in place, so what it wrote must go back to the store:
// the refresh token it replaced no longer works.
func TestMaterializeGrokIsolatesAndSavesARenewedLogin(t *testing.T) {
	login := func(key string) []byte {
		return []byte(`{"https://auth.x.ai::client":{"key":"` + key + `","refresh_token":"` + key + `-refresh","user_id":"user-1","team_id":"team-1"}}`)
	}
	store := &fakeStore{blob: login("first")}
	m, err := New(store, zerolog.Nop(), WithBaseDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	mat, persist, err := m.MaterializeGrok(t.Context(), "acct-1")
	if err != nil {
		t.Fatal(err)
	}
	path := mat.Env["GROK_AUTH_PATH"]
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, store.blob) {
		t.Fatalf("login file = %q, %v; want the stored login", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("login file mode = %v, %v; want 0600", info, err)
	}

	renewed := login("second")
	if err := os.WriteFile(path, renewed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := persist(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(store.blob, renewed) {
		t.Errorf("stored login = %q, want the renewed one", store.blob)
	}
}

func TestMaterializeGrokRefusesALoginItCannotRead(t *testing.T) {
	m, err := New(&fakeStore{blob: []byte("not a login")}, zerolog.Nop(), WithBaseDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.MaterializeGrok(t.Context(), "acct-1"); err == nil {
		t.Error("an unreadable login was written for Grok to use")
	}
}
