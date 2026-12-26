// The rows that choose how the home board draws sessions.

package settings

import (
	"strings"

	"github.com/recurser/bossalib/kit/config"
)

// displayValue is a stored choice as its row shows it.
func displayValue(value string) string {
	return strings.ToUpper(value[:1]) + value[1:]
}

// cycleDisplayRow moves a home display row to its next choice and saves it.
func (m GeneralSettingsModel) cycleDisplayRow(kind settingsRowKind) GeneralSettingsModel {
	return m.persistSettingsWithRollback(func(settings *config.Settings) error {
		if kind == settingsRowKindSubSessions {
			settings.HomeSubSessions = nextEnumValue(config.SubSessionsModes(), settings.SubSessionsMode())
		} else {
			settings.HomeGroupBy = nextEnumValue(config.HomeGroupings(), settings.HomeGrouping())
		}
		return nil
	})
}
