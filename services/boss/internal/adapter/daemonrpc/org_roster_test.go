package daemonrpc

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestOrganizationRosterPinsPersistAcrossClients(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	socket := filepath.Join(t.TempDir(), "bossd.sock")
	first := &LocalClient{socketPath: socket}
	for _, raw := range []string{"first", "second", "first"} {
		if err := first.AppendOrganizationRosterPin(t.Context(), "cloud/owner/org", []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	second := &LocalClient{socketPath: socket}
	rows, err := second.ListOrganizationRosterPins(t.Context(), "cloud/owner/org")
	if err != nil || len(rows) != 2 {
		t.Fatalf("persistent immutable pins: %q %v", rows, err)
	}
	rows, err = second.ListOrganizationRosterPins(t.Context(), "other/owner/org")
	if err != nil || len(rows) != 0 {
		t.Fatalf("scope isolation: %q %v", rows, err)
	}
}

func TestOrganizationRosterPinsIgnoreSharedSocketDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	shared := t.TempDir()
	client := &LocalClient{socketPath: filepath.Join(shared, "bossd.sock")}
	scope := "cloud/owner/org"
	hash := sha256.Sum256([]byte(scope))
	untrusted := filepath.Join(shared, "org-roster-pins", hex.EncodeToString(hash[:]))
	if err := os.MkdirAll(untrusted, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(untrusted, "planted.json"), []byte("untrusted"), 0o666); err != nil {
		t.Fatal(err)
	}
	rows, err := client.ListOrganizationRosterPins(t.Context(), scope)
	if err != nil || len(rows) != 0 {
		t.Fatalf("read socket-neighbor pins: %q %v", rows, err)
	}
	if err = client.AppendOrganizationRosterPin(t.Context(), scope, []byte("trusted")); err != nil {
		t.Fatal(err)
	}
	rows, err = client.ListOrganizationRosterPins(t.Context(), scope)
	if err != nil || len(rows) != 1 || string(rows[0]) != "trusted" {
		t.Fatalf("private pins: %q %v", rows, err)
	}
	files, err := os.ReadDir(untrusted)
	if err != nil || len(files) != 1 {
		t.Fatalf("wrote into untrusted directory: %v %v", files, err)
	}
	other := &LocalClient{socketPath: filepath.Join(t.TempDir(), "other.sock")}
	rows, err = other.ListOrganizationRosterPins(t.Context(), scope)
	if err != nil || len(rows) != 1 || string(rows[0]) != "trusted" {
		t.Fatalf("socket override lost trust state: %q %v", rows, err)
	}
}
