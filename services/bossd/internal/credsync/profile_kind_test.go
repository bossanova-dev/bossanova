package credsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
)

const (
	profileTestKey = "sk-vendor-sync-test-key"
	profileTestURL = "api.vendor-sync.example"
)

var profileTestBlob = []byte(`{"kind":"anthropic_compatible","name":"vendor","base_url":"https://` + profileTestURL + `/anthropic","auth_scheme":"bearer","api_key":"` + profileTestKey + `","models":{"default":"vendor-1"}}`)

func publishProfile(t *testing.T) *syncFixture {
	t.Helper()
	f := newSyncFixture(t)
	f.la.secrets["original"] = bytes.Clone(profileTestBlob)
	f.cloud.caller = "a"
	f.cloud.profileReaders = map[string]bool{"a": true, "b": true}
	if err := f.a.Publish(context.Background(), "account", "original"); err != nil {
		t.Fatal(err)
	}
	return f
}

// What bosso stores and relays must never carry the profile in clear: not the
// key, the endpoint, nor the pool name.
func TestPublishedProfileNeverReachesBossoInPlaintext_Accounts_AC301505(t *testing.T) {
	f := publishProfile(t)
	relayed := [][]byte{f.cloud.blobs["account"].Ciphertext}
	for _, seal := range f.cloud.seals {
		relayed = append(relayed, seal)
	}
	devices, err := json.Marshal(f.cloud.devices)
	if err != nil {
		t.Fatal(err)
	}
	relayed = append(relayed, devices)
	rows, err := json.Marshal(f.cloud.rows)
	if err != nil {
		t.Fatal(err)
	}
	relayed = append(relayed, rows)
	for _, secret := range []string{profileTestKey, profileTestURL, `"name":"vendor"`, "anthropic_compatible"} {
		for _, data := range relayed {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatalf("bosso-visible bytes contain %q", secret)
			}
		}
	}
}

// A daemon that predates profiles opens blobs under the plain context. It must
// not be able to open a profile, whatever bosso delivers to it.
func TestProfileBlobIsUnreadableToDaemonsWithoutProfileKind_Accounts_AC301505(t *testing.T) {
	f := publishProfile(t)
	f.cloud.caller = "b"
	if err := f.b.Receive(context.Background(), "account"); err != nil {
		t.Fatalf("a daemon that knows profiles could not receive: %v", err)
	}
	blob := f.cloud.blobs["account"]
	if _, err := DecryptCredential(f.b.key, blob.Ciphertext, f.b.aad(blob)); err == nil {
		t.Fatal("a daemon using the plain credential context opened a profile blob")
	}
	if !bytes.Equal(f.lb.secrets["received-account"], profileTestBlob) {
		t.Fatal("the receiving daemon did not get the exact profile")
	}
}

func TestRollKeepsAProfileUnreadableToPlainDaemons_Accounts_AC301505(t *testing.T) {
	f := publishProfile(t)
	f.cloud.devices[1].Status = "revoked"
	if err := f.a.Roll(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	blob := f.cloud.blobs["account"]
	if _, err := DecryptCredential(f.a.key, blob.Ciphertext, f.a.aad(blob)); err == nil {
		t.Fatal("rotation re-encrypted a profile under the plain credential context")
	}
	plain, err := f.a.open(blob)
	if err != nil || !bytes.Equal(plain, profileTestBlob) {
		t.Fatalf("survivor lost the profile after rotation: %v", err)
	}
}

// A profile under the plain context, or plain bytes under the profile one, was
// not produced by this protocol; nothing installs it.
func TestReceiveRefusesKindContentMismatch_Accounts_AC301505(t *testing.T) {
	for name, kind := range map[string]CredentialKind{"profile under plain context": "", "plain under profile context": CredentialKindUpstreamProfile} {
		t.Run(name, func(t *testing.T) {
			f := newSyncFixture(t)
			f.cloud.caller = "a"
			if err := f.a.Publish(context.Background(), "account", "original"); err != nil {
				t.Fatal(err)
			}
			plain := profileTestBlob
			if kind != "" {
				plain = []byte("oauth-secret")
			}
			blob := f.cloud.blobs["account"]
			var err error
			blob.Ciphertext, err = EncryptCredential(f.a.key, plain, f.a.aadFor(blob, kind))
			if err != nil {
				t.Fatal(err)
			}
			f.cloud.blobs["account"] = blob
			f.cloud.caller = "b"
			if err := f.b.Receive(context.Background(), "account"); !errors.Is(err, ErrCredentialKindMismatch) {
				t.Fatalf("Receive = %v, want a kind mismatch", err)
			}
			if len(f.lb.rows) != 0 || len(f.lb.secrets) != 0 {
				t.Fatal("a mismatched credential was installed")
			}
		})
	}
}

func TestIndependentProfileNeverMergesWithPublishedOne_Accounts_AC301505(t *testing.T) {
	f := newSyncFixture(t)
	f.cloud.caller = "a"
	if err := f.a.Publish(context.Background(), "account", "original"); err != nil {
		t.Fatal(err)
	}
	f.cloud.caller = "b"
	f.lb.rows["account"] = LocalCredential{LocalID: "mine"}
	f.lb.secrets["mine"] = bytes.Clone(profileTestBlob)
	if err := f.b.Publish(context.Background(), "account", "mine"); !errors.Is(err, ErrProfileNotConverged) {
		t.Fatalf("Publish = %v, want a refusal to merge", err)
	}
	if got := f.cloud.blobs["account"].CredentialVersion; got != 1 {
		t.Fatalf("published version = %d, want the original 1", got)
	}
}
