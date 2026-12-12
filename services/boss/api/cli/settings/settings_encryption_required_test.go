package settings

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/recurser/bossalib/kit/config"
)

func TestSettingsEncryptionRequiredFlags_Settings_AC295602(t *testing.T) {
	t.Run("summary shows On by default", func(t *testing.T) {
		seedDaemonNameSettings(t)
		cmd := newTestGroup().SettingsCmd()
		cmd.SetArgs([]string{})
		out := captureStdout(t, func() {
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(out, "Encryption required: On") {
			t.Fatalf("summary missing default On:\n%s", out)
		}
	})

	t.Run("--no-encryption-required persists false, prints warning, and updates summary", func(t *testing.T) {
		path := seedDaemonNameSettings(t)
		seed, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		seed.DaemonName = "keep-me"
		if err := config.Save(seed); err != nil {
			t.Fatal(err)
		}

		cmd := newTestGroup().SettingsCmd()
		cmd.SetArgs([]string{"--no-encryption-required"})
		var executeErr error
		out := captureStdout(t, func() { executeErr = cmd.Execute() })
		if executeErr != nil {
			t.Fatalf("execute: %v", executeErr)
		}

		stored, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if stored.DaemonName != "keep-me" {
			t.Fatalf("unrelated setting changed: daemon name %q", stored.DaemonName)
		}
		if stored.EncryptionRequired == nil || *stored.EncryptionRequired {
			t.Fatalf("EncryptionRequired = %v, want explicit false", stored.EncryptionRequired)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte(`"encryption_required": false`)) {
			t.Fatalf("settings.json missing explicit false:\n%s", raw)
		}
		if !strings.Contains(out, "cloud clients without") || !strings.Contains(out, "terminals") {
			t.Fatalf("expected warning about cloud clients reading/typing into terminals, got:\n%s", out)
		}

		read := newTestGroup().SettingsCmd()
		read.SetArgs([]string{})
		summary := captureStdout(t, func() {
			if err := read.Execute(); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(summary, "Encryption required: Off") {
			t.Fatalf("summary missing Off:\n%s", summary)
		}
	})

	t.Run("--encryption-required clears key and prints no off warning", func(t *testing.T) {
		path := seedDaemonNameSettings(t)
		seed, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		config.SetEncryptionRequired(&seed, false)
		if err := config.Save(seed); err != nil {
			t.Fatal(err)
		}

		cmd := newTestGroup().SettingsCmd()
		cmd.SetArgs([]string{"--encryption-required"})
		var executeErr error
		out := captureStdout(t, func() { executeErr = cmd.Execute() })
		if executeErr != nil {
			t.Fatalf("execute: %v", executeErr)
		}

		stored, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if stored.EncryptionRequired != nil {
			t.Fatalf("EncryptionRequired = %v, want nil (default cleared)", *stored.EncryptionRequired)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(`"encryption_required"`)) {
			t.Fatalf("settings.json should omit encryption_required when true:\n%s", raw)
		}
		if strings.Contains(out, "cloud clients without") {
			t.Fatalf("unexpected off-warning when turning encryption required on:\n%s", out)
		}

		read := newTestGroup().SettingsCmd()
		read.SetArgs([]string{})
		summary := captureStdout(t, func() {
			if err := read.Execute(); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(summary, "Encryption required: On") {
			t.Fatalf("summary missing On:\n%s", summary)
		}
	})

	t.Run("--encryption-required=false persists false and prints warning", func(t *testing.T) {
		seedDaemonNameSettings(t)
		cmd := newTestGroup().SettingsCmd()
		cmd.SetArgs([]string{"--encryption-required=false"})
		var executeErr error
		out := captureStdout(t, func() { executeErr = cmd.Execute() })
		if executeErr != nil {
			t.Fatalf("execute: %v", executeErr)
		}

		stored, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if stored.EncryptionRequired == nil || *stored.EncryptionRequired {
			t.Fatalf("EncryptionRequired = %v, want explicit false", stored.EncryptionRequired)
		}
		if !strings.Contains(out, encryptionOffWarning) {
			t.Fatalf("expected off-warning when setting --encryption-required=false, got:\n%s", out)
		}
	})

	t.Run("--no-encryption-required=false clears key and prints no off warning", func(t *testing.T) {
		seedDaemonNameSettings(t)
		seed, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		config.SetEncryptionRequired(&seed, false)
		if err := config.Save(seed); err != nil {
			t.Fatal(err)
		}

		cmd := newTestGroup().SettingsCmd()
		cmd.SetArgs([]string{"--no-encryption-required=false"})
		var executeErr error
		out := captureStdout(t, func() { executeErr = cmd.Execute() })
		if executeErr != nil {
			t.Fatalf("execute: %v", executeErr)
		}

		stored, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if stored.EncryptionRequired != nil {
			t.Fatalf("EncryptionRequired = %v, want nil (default cleared)", *stored.EncryptionRequired)
		}
		if strings.Contains(out, encryptionOffWarning) {
			t.Fatalf("unexpected off-warning when setting --no-encryption-required=false:\n%s", out)
		}
	})

	t.Run("passing both flags fails with usage and leaves settings unchanged", func(t *testing.T) {
		seedDaemonNameSettings(t)
		cmd := newTestGroup().SettingsCmd()
		cmd.SetArgs([]string{"--encryption-required", "--no-encryption-required"})
		var stderr bytes.Buffer
		cmd.SetErr(&stderr)
		cmd.SetOut(&stderr)
		var executeErr error
		out := captureStdout(t, func() { executeErr = cmd.Execute() })
		if executeErr == nil {
			t.Fatal("want error when both --encryption-required and --no-encryption-required are set")
		}
		if !strings.Contains(out+stderr.String(), "Usage:") {
			t.Fatalf("want usage output on mutual exclusion error, got err=%v output=%q", executeErr, out+stderr.String())
		}
		stored, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if stored.EncryptionRequired != nil {
			t.Fatalf("settings changed on error: EncryptionRequired = %v", *stored.EncryptionRequired)
		}
	})
}
