package settings

import (
	"testing"

	"github.com/recurser/bossalib/kit/config"
)

// chooseTerminals opens the Cloud terminals picker from the overview and
// chooses mode.
func chooseTerminals(t *testing.T, m SecurityModel, mode config.CloudTerminalsMode) SecurityModel {
	t.Helper()
	for m.rows[m.cursor].kind != securityRowTerminals {
		if m.cursor == len(m.rows)-1 {
			t.Fatal("the overview has no Cloud terminals row")
		}
		m = press(m, keyDown)
	}
	m = press(m, keyEnter)
	if m.state != securityPickTerminals {
		t.Fatalf("enter on Cloud terminals opened state %d, want its picker", m.state)
	}
	for range terminalsChoices {
		m = press(m, keyUp)
	}
	for terminalsChoices[m.terminalsCursor].mode != mode {
		m = press(m, keyDown)
	}
	return press(m, keyEnter)
}

func Test_Settings_AC291903_CloudTerminalsChoiceWritesTheStoredValue(t *testing.T) {
	for _, tc := range []struct {
		name, seed string
		choose     config.CloudTerminalsMode
		want       string
	}{
		{"approved from unset", "", config.CloudTerminalsApproved, "approved"},
		{"any clears approved", "approved", config.CloudTerminalsAny, ""},
		{"any clears an unrecognised value", "anyone", config.CloudTerminalsAny, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newSecurityModel(t, config.Settings{CloudTerminals: tc.seed})
			m = chooseTerminals(t, m, tc.choose)
			if m.state != securityOverview || m.err != nil {
				t.Fatalf("after choosing: state %d err %v, want the overview", m.state, m.err)
			}
			if m.settings.CloudTerminals != tc.want || savedSettings(t).CloudTerminals != tc.want {
				t.Fatalf("cloud_terminals in memory %q on disk %q, want %q", m.settings.CloudTerminals, savedSettings(t).CloudTerminals, tc.want)
			}
		})
	}
}

func Test_Settings_AC291903_CloudTerminalsFailedSaveKeepsTheOldValue(t *testing.T) {
	m := newSecurityModel(t, config.Settings{CloudTerminals: "approved"})
	breakSettingsPath(t)
	m = chooseTerminals(t, m, config.CloudTerminalsAny)
	if m.err == nil || m.settings.CloudTerminals != "approved" {
		t.Fatalf("failed save left cloud_terminals %q err %v, want approved kept and the error shown", m.settings.CloudTerminals, m.err)
	}
}

func Test_Settings_AC291903_CloudTerminalsEscChangesNothing(t *testing.T) {
	m := newSecurityModel(t, config.Settings{CloudTerminals: "approved"})
	for m.rows[m.cursor].kind != securityRowTerminals {
		m = press(m, keyDown)
	}
	m = press(m, keyEnter, keyUp, keyEsc)
	if m.state != securityOverview || savedSettings(t).CloudTerminals != "approved" {
		t.Fatalf("esc left state %d and cloud_terminals %q", m.state, savedSettings(t).CloudTerminals)
	}
}
