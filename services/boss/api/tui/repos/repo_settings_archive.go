package repos

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// autoArchiveHint says how a person keeps a session from the two rules.
const autoArchiveHint = "Kept: orchestrators, sessions you replied to in 30 days, and uncommitted work. " +
	"To keep a chat, mark it as an orchestrator or reply to it."

// autoArchiveHintAfter is the hint line that follows the second rule's row,
// and nothing after any other row.
func (m RepoSettingsModel) autoArchiveHintAfter(row rowID) string {
	if row != repoSettingsRowShouldArchiveIdleSessions {
		return ""
	}
	return lipgloss.NewStyle().Faint(true).Padding(0, 4).Width(m.width).Render(autoArchiveHint) + "\n"
}

// toggleSessionSetting flips the switch under the cursor, one about a session's
// private files, its stacking or its archiving, and saves it.
func (m RepoSettingsModel) toggleSessionSetting() (RepoSettingsModel, tea.Cmd) {
	req := &pb.UpdateRepoRequest{Id: m.repoID}
	switch m.currentRow() {
	case repoSettingsRowShouldCopyEnvFiles:
		v := !m.repo.ShouldCopyEnvFiles
		m.repo.ShouldCopyEnvFiles = v
		req.ShouldCopyEnvFiles = &v
	case repoSettingsRowShouldStackSameCode:
		v := !m.repo.GetShouldStackSameCode()
		m.repo.ShouldStackSameCode = &v
		req.ShouldStackSameCode = &v
	case repoSettingsRowShouldArchiveSessionsAfterMerge:
		v := !m.repo.ShouldArchiveSessionsAfterMerge
		m.repo.ShouldArchiveSessionsAfterMerge = v
		req.ShouldArchiveSessionsAfterMerge = &v
	case repoSettingsRowShouldArchiveSessionsAfterPRClose:
		v := !m.repo.ShouldArchiveSessionsAfterPrClose
		m.repo.ShouldArchiveSessionsAfterPrClose = v
		req.ShouldArchiveSessionsAfterPrClose = &v
	case repoSettingsRowShouldArchiveIdleSessions:
		v := !m.repo.ShouldArchiveIdleSessions
		m.repo.ShouldArchiveIdleSessions = v
		req.ShouldArchiveIdleSessions = &v
	case repoSettingsRowCanAutoDeleteBranches:
		v := !m.repo.CanAutoDeleteBranches
		m.repo.CanAutoDeleteBranches = v
		req.CanAutoDeleteBranches = &v
	default:
		return m, nil
	}
	return m, m.saveSettings(req)
}
