package settings

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/bossalib/kit/config"
)

func TestGeneralSettings_HomeDisplayChoicesCycleAndPersist_Sessions_AC306328(t *testing.T) {
	withTempConfigHome(t)
	m := NewGeneralSettingsModel(&settingsAgentStub{}, context.Background(), nil)
	enter := func(kind settingsRowKind, times int) {
		t.Helper()
		for i, row := range m.rows {
			if row.Kind != kind {
				continue
			}
			m.cursor = i
			for range times {
				updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				m = updated.(GeneralSettingsModel)
			}
			return
		}
		t.Fatalf("no row of kind %d", kind)
	}
	saved := func() config.Settings {
		t.Helper()
		settings, err := config.Load()
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		return settings
	}

	start := saved()
	if start.SubSessionsMode() != config.SubSessionsNested || start.HomeGrouping() != config.GroupByStatus {
		t.Fatalf("defaults = %q, %q", start.SubSessionsMode(), start.HomeGrouping())
	}
	for i, want := range append(config.SubSessionsModes()[1:], config.SubSessionsNested) {
		enter(settingsRowKindSubSessions, 1)
		settings := saved()
		if got := settings.SubSessionsMode(); got != want {
			t.Fatalf("sub-sessions after %d presses = %q, want %q", i+1, got, want)
		}
	}
	for i, want := range append(config.HomeGroupings()[1:], config.GroupByStatus) {
		enter(settingsRowKindGroupSessions, 1)
		settings := saved()
		if got := settings.HomeGrouping(); got != want {
			t.Fatalf("grouping after %d presses = %q, want %q", i+1, got, want)
		}
	}
}
