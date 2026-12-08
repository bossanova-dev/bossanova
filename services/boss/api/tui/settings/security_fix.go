package settings

import (
	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/kit/config"
)

// fixOption is one choice on the screen that repairs a repo setting saved
// for another copy of the repo.
type fixOption int

const (
	fixSaveForThisCopy fixOption = iota
	fixChooseLevel
	fixFollowComputer
	fixOptionCount
)

func (m SecurityModel) openFix(index int) SecurityModel {
	m.fixRepo, m.fixCursor = index, 0
	m.state = securityFix
	return m
}

// staleGrants lists the settings saved for other copies of the repo.
func (m SecurityModel) staleGrants() []config.CloudControlRepoGrant {
	return config.UnverifiedRepoGrants(m.settings, repoCloudIdentity(m.repos[m.fixRepo]))
}

// staleMode is the level the fix screen offers to save for this copy: the
// narrowest of the settings saved for other copies, so dropping the rest on
// save cannot widen the repo.
func (m SecurityModel) staleMode() (config.CloudControlMode, bool) {
	return config.NarrowestGrantMode(m.staleGrants())
}

func (m SecurityModel) updateFix(msg tea.KeyMsg) SecurityModel {
	switch msg.String() {
	case "esc":
		m.state = securityOverview
	case "up", "k":
		m.fixCursor = max(0, m.fixCursor-1)
	case "down", "j":
		m.fixCursor = min(int(fixOptionCount)-1, m.fixCursor+1)
	case "enter":
		edit := securityEdit{repos: []int{m.fixRepo}, back: securityOverview}
		switch fixOption(m.fixCursor) {
		case fixChooseLevel:
			return m.openRepoPicker(edit.repos, securityOverview)
		case fixSaveForThisCopy:
			mode, ok := m.staleMode()
			if !ok {
				m.state = securityOverview
				return m
			}
			edit.mode = string(mode)
		default: // fixFollowComputer
			edit.mode = ui.CloudAccessInherit
		}
		return m.saveOrConfirm(edit)
	}
	return m
}
