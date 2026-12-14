package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveEncryptionRequired(t *testing.T) {
	t.Run("nil resolves to true", func(t *testing.T) {
		if !ResolveEncryptionRequired(Settings{}) {
			t.Fatal("ResolveEncryptionRequired(nil) = false, want true")
		}
	})

	t.Run("explicit true resolves to true", func(t *testing.T) {
		v := true
		if !ResolveEncryptionRequired(Settings{EncryptionRequired: &v}) {
			t.Fatal("ResolveEncryptionRequired(&true) = false, want true")
		}
	})

	t.Run("explicit false resolves to false", func(t *testing.T) {
		v := false
		if ResolveEncryptionRequired(Settings{EncryptionRequired: &v}) {
			t.Fatal("ResolveEncryptionRequired(&false) = true, want false")
		}
	})

	t.Run("stored signed mode keeps encryption required on", func(t *testing.T) {
		off := false
		for name, s := range map[string]Settings{
			"machine":    {EncryptionRequired: &off, CloudControl: " signed "},
			"repo grant": {EncryptionRequired: &off, CloudControlRepos: []CloudControlRepoGrant{{Mode: "read-only"}, {Mode: "signed"}}},
		} {
			if !ResolveEncryptionRequired(s) {
				t.Errorf("%s: ResolveEncryptionRequired(off, signed) = false, want true", name)
			}
		}
		if ResolveEncryptionRequired(Settings{EncryptionRequired: &off, CloudControl: "full", CloudControlRepos: []CloudControlRepoGrant{{Mode: "full"}}}) {
			t.Error("full mode with the switch off resolved encryption required on")
		}
	})

	t.Run("settings.json without key round-trips unchanged", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := SaveTo(path, Settings{DefaultAgent: "claude"}); err != nil {
			t.Fatal(err)
		}
		rawBefore, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(rawBefore), "encryption_required") {
			t.Fatalf("unexpected encryption_required key in %s", rawBefore)
		}
		loaded, err := LoadFrom(path)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.EncryptionRequired != nil {
			t.Fatalf("loaded.EncryptionRequired = %v, want nil", *loaded.EncryptionRequired)
		}
		if !ResolveEncryptionRequired(loaded) {
			t.Fatal("loaded settings should resolve EncryptionRequired to true")
		}
		if err := SaveTo(path, loaded); err != nil {
			t.Fatal(err)
		}
		rawAfter, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(rawAfter) != string(rawBefore) {
			t.Fatalf("round-trip changed settings.json:\nbefore:\n%s\nafter:\n%s", rawBefore, rawAfter)
		}
	})

	t.Run("SetEncryptionRequired false persists and true clears key", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		var s Settings
		SetEncryptionRequired(&s, false)
		if s.EncryptionRequired == nil || *s.EncryptionRequired {
			t.Fatalf("after SetEncryptionRequired(false), field = %v, want &false", s.EncryptionRequired)
		}
		if ResolveEncryptionRequired(s) {
			t.Fatal("after SetEncryptionRequired(false), ResolveEncryptionRequired = true, want false")
		}
		if err := SaveTo(path, s); err != nil {
			t.Fatal(err)
		}
		rawOff, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(rawOff), `"encryption_required": false`) {
			t.Fatalf("expected explicit false in JSON, got:\n%s", rawOff)
		}
		loadedOff, err := LoadFrom(path)
		if err != nil {
			t.Fatal(err)
		}
		if ResolveEncryptionRequired(loadedOff) {
			t.Fatal("loaded explicit false resolved to true")
		}

		SetEncryptionRequired(&loadedOff, true)
		if loadedOff.EncryptionRequired != nil {
			t.Fatalf("after SetEncryptionRequired(true), field = %v, want nil", *loadedOff.EncryptionRequired)
		}
		if !ResolveEncryptionRequired(loadedOff) {
			t.Fatal("after SetEncryptionRequired(true), ResolveEncryptionRequired = false, want true")
		}
		if err := SaveTo(path, loadedOff); err != nil {
			t.Fatal(err)
		}
		rawOn, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(rawOn), "encryption_required") {
			t.Fatalf("SetEncryptionRequired(true) should omit encryption_required from JSON, got:\n%s", rawOn)
		}
	})

	t.Run("SetEncryptionRequired false retires a stored signed mode so off takes effect", func(t *testing.T) {
		s := Settings{
			CloudControl: " signed ",
			CloudControlRepos: []CloudControlRepoGrant{
				{Mode: "signed"},
				{Mode: "read-only"},
				{Mode: "private"},
			},
		}
		SetEncryptionRequired(&s, false)
		if ResolveEncryptionRequired(s) {
			t.Fatal("after SetEncryptionRequired(false) with a stored signed mode, ResolveEncryptionRequired = true, want false")
		}
		if s.CloudControl != string(CloudControlFull) {
			t.Errorf("CloudControl = %q, want %q", s.CloudControl, CloudControlFull)
		}
		want := []string{string(CloudControlFull), "read-only", "private"}
		for i, g := range s.CloudControlRepos {
			if g.Mode != want[i] {
				t.Errorf("CloudControlRepos[%d].Mode = %q, want %q", i, g.Mode, want[i])
			}
		}
	})

	t.Run("SetEncryptionRequired true keeps a stored signed mode", func(t *testing.T) {
		s := Settings{CloudControl: "signed", CloudControlRepos: []CloudControlRepoGrant{{Mode: "signed"}}}
		SetEncryptionRequired(&s, true)
		if s.CloudControl != "signed" || s.CloudControlRepos[0].Mode != "signed" {
			t.Fatalf("SetEncryptionRequired(true) rewrote stored signed modes: %+v", s)
		}
	})

	t.Run("SetEncryptionRequired nil receiver is safe", func(t *testing.T) {
		SetEncryptionRequired(nil, true)
		SetEncryptionRequired(nil, false)
	})
}

func TestLegacyTerminalsKeyIgnoredAndDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{\n  \"default_agent\": \"claude\",\n  \"cloud_terminals\": \"approved\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom with legacy cloud_terminals failed: %v", err)
	}
	if err := SaveTo(path, loaded); err != nil {
		t.Fatalf("SaveTo after loading legacy cloud_terminals failed: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "cloud_terminals") {
		t.Fatalf("legacy cloud_terminals survived save:\n%s", raw)
	}
}
