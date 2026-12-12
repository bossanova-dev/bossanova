package settings

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/bossalib/kit/config"
)

func boolPtr(v bool) *bool { return &v }

func plainView(m SecurityModel) string {
	return ansi.Strip(m.View().Content)
}

func openEncryptionRow(t *testing.T, m SecurityModel) SecurityModel {
	t.Helper()
	if len(m.rows) < 2 {
		t.Fatalf("overview has %d rows, want at least 2", len(m.rows))
	}
	for m.cursor > 0 {
		m = press(m, keyUp)
	}
	m = press(m, keyDown, keyEnter)
	return m
}

func TestSecurityEncryptionRequiredPicker_Settings_AC295601(t *testing.T) {
	t.Run("overview shows On by default without warning", func(t *testing.T) {
		m := newSecurityModel(t, config.Settings{})
		view := plainView(m)
		if !strings.Contains(view, "Encryption required") {
			t.Fatalf("overview missing Encryption required row:\n%s", view)
		}
		if strings.Contains(view, "Cloud terminals") {
			t.Fatalf("overview still shows Cloud terminals:\n%s", view)
		}
		if !strings.Contains(view, "On") {
			t.Fatalf("overview missing On value:\n%s", view)
		}
		if strings.Contains(view, "cloud clients without") {
			t.Fatalf("overview should not show off-warning when On:\n%s", view)
		}
	})

	t.Run("choosing Off writes explicit false and shows warning", func(t *testing.T) {
		m := newSecurityModel(t, config.Settings{})
		m = openEncryptionRow(t, m)
		pickerTitle := plainView(m)
		if !strings.Contains(pickerTitle, "Encryption required") {
			t.Fatalf("picker missing Encryption required title:\n%s", pickerTitle)
		}
		m = press(m, keyDown)
		pickerOffView := plainView(m)
		if !strings.Contains(strings.ToLower(pickerOffView), "cloud clients without") || !strings.Contains(strings.ToLower(pickerOffView), "terminals") {
			t.Fatalf("picker on Off missing warning:\n%s", pickerOffView)
		}
		m = press(m, keyEnter)
		if m.state != securityOverview || m.err != nil {
			t.Fatalf("after choosing Off: state %d err %v, want overview", m.state, m.err)
		}
		saved := savedSettings(t)
		if m.settings.EncryptionRequired == nil || *m.settings.EncryptionRequired {
			t.Fatalf("in-memory EncryptionRequired = %v, want explicit false", m.settings.EncryptionRequired)
		}
		if saved.EncryptionRequired == nil || *saved.EncryptionRequired {
			t.Fatalf("saved EncryptionRequired = %v, want explicit false", saved.EncryptionRequired)
		}
		if saved.CloudTerminals != "" {
			t.Fatalf("TUI wrote cloud_terminals = %q, want untouched empty", saved.CloudTerminals)
		}
		overview := plainView(m)
		if !strings.Contains(overview, "Off") {
			t.Fatalf("overview missing Off value:\n%s", overview)
		}
		if !strings.Contains(strings.ToLower(overview), "cloud clients without") || !strings.Contains(strings.ToLower(overview), "terminals") {
			t.Fatalf("overview missing off-warning:\n%s", overview)
		}
	})

	t.Run("choosing On from Off clears key and hides warning", func(t *testing.T) {
		m := newSecurityModel(t, config.Settings{EncryptionRequired: boolPtr(false)})
		m = openEncryptionRow(t, m)
		m = press(m, keyUp, keyEnter)
		if m.state != securityOverview || m.err != nil {
			t.Fatalf("after choosing On: state %d err %v, want overview", m.state, m.err)
		}
		saved := savedSettings(t)
		if m.settings.EncryptionRequired != nil || saved.EncryptionRequired != nil {
			t.Fatalf("EncryptionRequired in memory %v on disk %v, want nil", m.settings.EncryptionRequired, saved.EncryptionRequired)
		}
		overview := plainView(m)
		if !strings.Contains(overview, "On") {
			t.Fatalf("overview missing On value:\n%s", overview)
		}
		if strings.Contains(strings.ToLower(overview), "cloud clients without") {
			t.Fatalf("overview still shows off-warning after turning On:\n%s", overview)
		}
	})

	t.Run("failed save keeps old value", func(t *testing.T) {
		m := newSecurityModel(t, config.Settings{EncryptionRequired: boolPtr(false)})
		breakSettingsPath(t)
		m = openEncryptionRow(t, m)
		m = press(m, keyUp, keyEnter)
		if m.err == nil || m.settings.EncryptionRequired == nil || *m.settings.EncryptionRequired {
			t.Fatalf("failed save left EncryptionRequired=%v err=%v, want false kept and error shown", m.settings.EncryptionRequired, m.err)
		}
	})

	t.Run("esc changes nothing", func(t *testing.T) {
		m := newSecurityModel(t, config.Settings{EncryptionRequired: boolPtr(false)})
		m = openEncryptionRow(t, m)
		m = press(m, keyUp, keyEsc)
		if m.state != securityOverview {
			t.Fatalf("esc left state %d, want overview", m.state)
		}
		saved := savedSettings(t)
		if saved.EncryptionRequired == nil || *saved.EncryptionRequired {
			t.Fatalf("esc changed saved EncryptionRequired to %v", saved.EncryptionRequired)
		}
	})
}
