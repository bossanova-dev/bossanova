package credsync

import (
	"bytes"
	"context"
	"testing"
)

// legacyAAD is the authenticated context every bossd before third-party
// profiles computed for a credential blob: user, account, versions and no kind.
// A daemon running that code, with the right credential key, opens a blob with
// exactly these bytes and installs whatever plaintext comes out as the
// account's Claude OAuth credential.
func legacyAAD(blob Blob) CredentialAAD {
	return CredentialAAD{UserID: "u", SyncedAgentAccountID: blob.SyncedAgentAccountID, CredentialVersion: blob.CredentialVersion, KeyGeneration: blob.KeyGeneration}
}

// A bossd released before third-party profiles gets nothing from a profile
// blob: holding the right credential key, its plain context still cannot open
// the ciphertext, so it never reaches Install. The same daemon opens a plain
// OAuth blob from the same publisher, so the profile is the only thing it
// cannot read.
func TestLegacyDaemonWithoutProfileKindGetsNothing_Accounts_AC301505(t *testing.T) {
	f := publishProfile(t)
	f.cloud.rows = append(f.cloud.rows, AgentAccountMetadata{SyncedAgentAccountID: "oauth", Provider: "claude", Label: "work", DesiredStatus: "enabled", IsInScope: true})
	f.la.rows["oauth"] = LocalCredential{LocalID: "oauth-local"}
	f.la.secrets["oauth-local"] = []byte(`{"tokens":{"refresh_token":"rt"}}`)
	f.cloud.caller = "a"
	if err := f.a.Publish(context.Background(), "oauth", "oauth-local"); err != nil {
		t.Fatal(err)
	}

	// Daemon b opens its seal, so it holds the same credential key as a.
	f.cloud.caller = "b"
	if err := f.b.EnsureCredentialKey(context.Background()); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"profile": "account", "oauth": "oauth"} {
		blob := f.cloud.blobs[id]
		_, err := DecryptCredential(f.b.key, blob.Ciphertext, legacyAAD(blob))
		if name == "profile" && err == nil {
			t.Fatal("the pre-profile context opened the profile blob")
		}
		if name == "oauth" && err != nil {
			t.Fatalf("the pre-profile context could not open a plain OAuth blob: %v", err)
		}
	}
	if plain, err := f.b.open(f.cloud.blobs["account"]); err != nil || !bytes.Equal(plain, profileTestBlob) {
		t.Fatalf("a daemon that knows the kind lost the profile: %v", err)
	}
}
