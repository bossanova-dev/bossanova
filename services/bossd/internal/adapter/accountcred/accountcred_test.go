package accountcred

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/99designs/keyring"
)

// fakeKeyring is an in-memory credKeyring for tests: it never touches a real
// keyring. When failAll is set every operation returns a generic (non
// ErrKeyNotFound) error, modeling a keyring op failure.
type fakeKeyring struct {
	data    map[string][]byte
	failAll bool
}

func newFakeKeyring() *fakeKeyring {
	return &fakeKeyring{data: map[string][]byte{}}
}

func (f *fakeKeyring) Get(key string) (keyring.Item, error) {
	if f.failAll {
		return keyring.Item{}, errors.New("keyring op failed")
	}
	v, ok := f.data[key]
	if !ok {
		return keyring.Item{}, keyring.ErrKeyNotFound
	}
	return keyring.Item{Key: key, Data: v}, nil
}

func (f *fakeKeyring) Set(item keyring.Item) error {
	if f.failAll {
		return errors.New("keyring op failed")
	}
	f.data[item.Key] = item.Data
	return nil
}

func (f *fakeKeyring) Remove(key string) error {
	if f.failAll {
		return errors.New("keyring op failed")
	}
	if _, ok := f.data[key]; !ok {
		return keyring.ErrKeyNotFound
	}
	delete(f.data, key)
	return nil
}

// storeOver builds a Store over the given fake keyring.
func storeOver(f *fakeKeyring) *Store {
	return &Store{open: func() (credKeyring, error) { return f, nil }}
}

// storeOpenErr builds a Store whose keyring open always fails.
func storeOpenErr(err error) *Store {
	return &Store{open: func() (credKeyring, error) { return nil, err }}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	s := storeOver(newFakeKeyring())
	blob := []byte("sk-ant-SECRET-should-round-trip")

	if err := s.Save("acct-1", blob); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := s.Load("acct-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if string(got) != string(blob) {
		t.Errorf("Load = %q, want %q", got, blob)
	}
}

func TestLoadMissing(t *testing.T) {
	s := storeOver(newFakeKeyring())
	_, err := s.Load("no-such-account")
	if !errors.Is(err, ErrCredentialNotFound) {
		t.Errorf("Load(missing) err = %v, want ErrCredentialNotFound", err)
	}
}

func TestDeleteThenLoad(t *testing.T) {
	s := storeOver(newFakeKeyring())
	if err := s.Save("acct-1", []byte("blob")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := s.Delete("acct-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Load("acct-1"); !errors.Is(err, ErrCredentialNotFound) {
		t.Errorf("Load after Delete err = %v, want ErrCredentialNotFound", err)
	}
}

func TestDeleteWaitsForCredentialLock(t *testing.T) {
	s := storeOver(newFakeKeyring())
	if err := s.Save("acct-1", []byte("blob")); err != nil {
		t.Fatalf("Save: %v", err)
	}

	locked := make(chan struct{})
	release := make(chan struct{})
	lockDone := make(chan error, 1)
	go func() {
		lockDone <- s.WithCredentialLock("acct-1", func() error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked

	deleteDone := make(chan error, 1)
	go func() { deleteDone <- s.Delete("acct-1") }()
	select {
	case err := <-deleteDone:
		t.Fatalf("Delete completed while credential lock was held: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(release)
	if err := <-lockDone; err != nil {
		t.Fatalf("WithCredentialLock: %v", err)
	}
	if err := <-deleteDone; err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestDeleteMissing(t *testing.T) {
	s := storeOver(newFakeKeyring())
	err := s.Delete("no-such-account")
	if !errors.Is(err, ErrCredentialNotFound) {
		t.Errorf("Delete(missing) err = %v, want ErrCredentialNotFound", err)
	}
}

func TestDeleteAdvancesCredentialGenerationOnlyAfterSuccessfulRemove(t *testing.T) {
	t.Run("successful remove", func(t *testing.T) {
		s := storeOver(newFakeKeyring())
		if err := s.Save("acct-1", []byte("opaque-credential")); err != nil {
			t.Fatalf("Save: %v", err)
		}
		before := s.CredentialGeneration("acct-1")

		if err := s.Delete("acct-1"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if got := s.CredentialGeneration("acct-1"); got != before+1 {
			t.Errorf("CredentialGeneration after successful Delete = %d, want %d", got, before+1)
		}
	})

	t.Run("missing credential", func(t *testing.T) {
		s := storeOver(newFakeKeyring())
		before := s.CredentialGeneration("acct-1")

		err := s.Delete("acct-1")
		if !errors.Is(err, ErrCredentialNotFound) {
			t.Fatalf("Delete(missing) error = %v, want ErrCredentialNotFound", err)
		}
		if got := s.CredentialGeneration("acct-1"); got != before {
			t.Errorf("CredentialGeneration after missing Delete = %d, want %d", got, before)
		}
	})

	t.Run("remove failure", func(t *testing.T) {
		f := newFakeKeyring()
		s := storeOver(f)
		if err := s.Save("acct-1", []byte("opaque-credential")); err != nil {
			t.Fatalf("Save: %v", err)
		}
		before := s.CredentialGeneration("acct-1")
		f.failAll = true

		if err := s.Delete("acct-1"); err == nil {
			t.Fatal("Delete(remove failure) error = nil, want error")
		}
		if got := s.CredentialGeneration("acct-1"); got != before {
			t.Errorf("CredentialGeneration after failed Delete = %d, want %d", got, before)
		}
	})
}

func TestSaveOverwrites(t *testing.T) {
	s := storeOver(newFakeKeyring())
	if err := s.Save("acct-1", []byte("first")); err != nil {
		t.Fatalf("Save first: %v", err)
	}
	if err := s.Save("acct-1", []byte("second")); err != nil {
		t.Fatalf("Save second: %v", err)
	}
	got, err := s.Load("acct-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if string(got) != "second" {
		t.Errorf("Load = %q, want %q", got, "second")
	}
}

func TestKeyringOpenFailure(t *testing.T) {
	s := storeOpenErr(errors.New("keyring locked"))

	if err := s.Save("acct-1", []byte("blob")); err == nil {
		t.Error("Save with open failure: expected error, got nil")
	}
	if _, err := s.Load("acct-1"); err == nil {
		t.Error("Load with open failure: expected error, got nil")
	}
	if err := s.Delete("acct-1"); err == nil {
		t.Error("Delete with open failure: expected error, got nil")
	}
}

func TestKeyringOpError(t *testing.T) {
	f := newFakeKeyring()
	f.failAll = true
	s := storeOver(f)

	if err := s.Save("acct-1", []byte("blob")); err == nil {
		t.Error("Save with op error: expected error, got nil")
	}
	if _, err := s.Load("acct-1"); err == nil {
		t.Error("Load with op error: expected error, got nil")
	}
	if err := s.Delete("acct-1"); err == nil {
		t.Error("Delete with op error: expected error, got nil")
	}
}

// TestSaveErrorNeverLeaksBlob asserts a returned error string never contains the
// credential blob bytes — the core confidentiality gate for this store.
func TestSaveErrorNeverLeaksBlob(t *testing.T) {
	const secret = "sk-ant-TOPSECRET-should-never-be-in-an-error"
	f := newFakeKeyring()
	f.failAll = true
	s := storeOver(f)

	err := s.Save("acct-1", []byte(secret))
	if err == nil {
		t.Fatal("Save with op error: expected error, got nil")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("blob leaked into error string: %q", err.Error())
	}
}

func TestRefreshJournalIsSeparateDurableKeyringItem(t *testing.T) {
	ring := newFakeKeyring()
	s := storeOver(ring)
	if raw, err := s.LoadRefreshState("shared"); err != nil || raw != nil {
		t.Fatal("missing journal must be distinguishable from an unreadable keyring")
	}
	if err := s.Save("shared", []byte("provider-credential")); err != nil {
		t.Fatal(err)
	}
	journal := []byte("pending-result-secret")
	if err := s.SaveRefreshState("shared", journal); err != nil {
		t.Fatal(err)
	}
	journal[0] = 'x'
	restarted := storeOver(ring)
	raw, err := restarted.LoadRefreshState("shared")
	if err != nil || string(raw) != "pending-result-secret" {
		t.Fatal("journal did not survive store restart")
	}
	raw[0] = 'x'
	raw, _ = restarted.LoadRefreshState("shared")
	if string(raw) != "pending-result-secret" {
		t.Fatal("journal retained caller buffer")
	}
	credential, err := restarted.Load("shared")
	if err != nil || string(credential) != "provider-credential" {
		t.Fatal("journal overwrote distributed credential")
	}
	ring.failAll = true
	if _, err := restarted.LoadRefreshState("shared"); err == nil {
		t.Fatal("unreadable keyring treated as no pending exchange")
	}
}

func TestDeleteRemovesRefreshJournalEvenWhenCredentialMissing(t *testing.T) {
	for _, hasCredential := range []bool{false, true} {
		t.Run(fmt.Sprint(hasCredential), func(t *testing.T) {
			s := storeOver(newFakeKeyring())
			if hasCredential {
				if err := s.Save("shared", []byte("credential")); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.SaveRefreshState("shared", []byte("pending-provider-secret")); err != nil {
				t.Fatal(err)
			}
			err := s.Delete("shared")
			if hasCredential && err != nil {
				t.Fatal(err)
			}
			if !hasCredential && !errors.Is(err, ErrCredentialNotFound) {
				t.Fatal("missing credential result changed")
			}
			raw, err := s.LoadRefreshState("shared")
			if err != nil || raw != nil {
				t.Fatal("deleted account retained refresh journal")
			}
		})
	}
}

func TestRefreshBrokerEndpointIsDaemonWideKeyringItem_Accounts_AC223601(t *testing.T) {
	ring := newFakeKeyring()
	s := storeOver(ring)
	if raw, err := s.LoadRefreshBrokerEndpoint(); err != nil || raw != nil {
		t.Fatal("missing endpoint must be distinguishable from an unreadable keyring")
	}
	endpoint := []byte(`{"broker_id":"fixture-id","port":41234}`)
	if err := s.SaveRefreshBrokerEndpoint(endpoint); err != nil {
		t.Fatal(err)
	}
	endpoint[0] = 'x'
	if err := s.Save("shared", []byte("credential")); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRefreshState("shared", []byte("journal")); err != nil {
		t.Fatal(err)
	}
	restarted := storeOver(ring)
	if err := restarted.Delete("shared"); err != nil {
		t.Fatal(err)
	}
	raw, err := restarted.LoadRefreshBrokerEndpoint()
	if err != nil || string(raw) != `{"broker_id":"fixture-id","port":41234}` {
		t.Fatalf("endpoint did not survive restart and account delete: %q", raw)
	}
	ring.failAll = true
	if _, err := restarted.LoadRefreshBrokerEndpoint(); err == nil {
		t.Fatal("unreadable keyring treated as missing endpoint")
	}
	if err := restarted.SaveRefreshBrokerEndpoint(raw); err == nil || strings.Contains(err.Error(), "fixture-id") {
		t.Fatal("save failure was hidden or leaked data")
	}
}

func TestNewWithKeyringUsesTheInjectedKeyring(t *testing.T) {
	ring := keyring.NewArrayKeyring(nil)
	if err := NewWithKeyring(ring).SaveRefreshBrokerEndpoint([]byte("endpoint")); err != nil {
		t.Fatal(err)
	}
	if item, err := ring.Get(refreshBrokerEndpointKey); err != nil || string(item.Data) != "endpoint" {
		t.Fatal("store did not write through the injected keyring")
	}
}

// The file backend reports a missing item from Remove as a raw not-exist error,
// not keyring.ErrKeyNotFound, so an account without a refresh journal must still
// delete cleanly there.
func TestDeleteOnFileKeyringToleratesMissingItems(t *testing.T) {
	ring, err := keyring.Open(keyring.Config{
		AllowedBackends:  []keyring.BackendType{keyring.FileBackend},
		FileDir:          t.TempDir(),
		FilePasswordFunc: keyring.FixedStringPrompt("test"),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := NewWithKeyring(ring)
	if err := s.Save("no-journal", []byte("credential")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("no-journal"); err != nil {
		t.Fatalf("Delete(credential without journal) = %v, want nil", err)
	}
	if _, err := s.Load("no-journal"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("Load after Delete = %v, want ErrCredentialNotFound", err)
	}
	if err := s.Delete("no-journal"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("Delete(already removed) = %v, want ErrCredentialNotFound", err)
	}
}

// A daemon that predates third-party profiles reads only the
// account-credential item. After a rollback it must find no credential for a
// profile account, or it would send the vendor key to Anthropic as an OAuth
// token.
func TestSave_KeepsAProfileWhereAnOlderDaemonCannotReadIt_Accounts_AC301501(t *testing.T) {
	ring := newFakeKeyring()
	s := storeOver(ring)
	ring.data["account-credential-acct-1"] = []byte("sk-ant-oat01-old")
	profile := []byte(`{"kind":"anthropic_compatible","name":"deepseek","api_key":"sk-vendor"}`)

	if err := s.Save("acct-1", profile); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := ring.Get("account-credential-acct-1"); !errors.Is(err, keyring.ErrKeyNotFound) {
		t.Fatalf("an older daemon's credential item still exists (err %v), want it absent", err)
	}
	got, err := s.Load("acct-1")
	if err != nil || string(got) != string(profile) {
		t.Fatalf("Load = %q, %v, want the profile", got, err)
	}
	if err := s.Delete("acct-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(ring.data) != 0 {
		t.Fatalf("keyring still holds %d items after Delete", len(ring.data))
	}
	if _, err := s.Load("acct-1"); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("Load after Delete err = %v, want ErrCredentialNotFound", err)
	}
}
