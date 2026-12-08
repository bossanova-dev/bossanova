package config

import (
	"path/filepath"
	"testing"
)

func TestResolveCloudTerminalsFailsClosed(t *testing.T) {
	for raw, want := range map[string]CloudTerminalsMode{
		"":          CloudTerminalsAny,
		"  ":        CloudTerminalsAny,
		"any":       CloudTerminalsAny,
		" any ":     CloudTerminalsAny,
		"approved":  CloudTerminalsApproved,
		"APPROVED":  CloudTerminalsApproved,
		"Any":       CloudTerminalsApproved,
		"anything":  CloudTerminalsApproved,
		"plaintext": CloudTerminalsApproved,
	} {
		if got := ResolveCloudTerminals(raw); got != want {
			t.Errorf("ResolveCloudTerminals(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestCloudTerminalsUnknownValueRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	for _, raw := range []string{"approved", "future-mode", " any "} {
		if err := SaveTo(path, Settings{CloudTerminals: raw}); err != nil {
			t.Fatal(err)
		}
		out, err := LoadFrom(path)
		if err != nil {
			t.Fatal(err)
		}
		if out.CloudTerminals != raw {
			t.Fatalf("cloud_terminals %q came back as %q", raw, out.CloudTerminals)
		}
		if err := SaveTo(path, out); err != nil {
			t.Fatal(err)
		}
		again, err := LoadFrom(path)
		if err != nil {
			t.Fatal(err)
		}
		if again.CloudTerminals != raw {
			t.Fatalf("cloud_terminals %q changed on a re-save to %q", raw, again.CloudTerminals)
		}
	}
}
