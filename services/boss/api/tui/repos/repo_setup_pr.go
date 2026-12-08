package repos

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type setupPRMsg struct {
	generation *setupGeneration
	result     *pb.OpenSetupPRResponse
	err        error
}

func (m RepoSetupModel) confirmSetupPR() (RepoSetupModel, tea.Cmd) {
	m.setupPRConfirm = ui.NewConfirmPrompt("Push bossanova/setup to origin and open a PR with .boss-project.json and .boss-skills.json?", func() tea.Msg {
		result, err := m.client.OpenSetupPR(m.ctx, m.repo.GetId(), nil)
		return setupPRMsg{generation: m.generation, result: result, err: err}
	})
	return m, nil
}
func setupPRStatus(r *pb.OpenSetupPRResponse) string {
	switch r.GetOutcome() {
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED:
		return "Opened " + r.GetPrUrl()
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_UPDATED:
		return "Updated " + r.GetPrUrl()
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_CURRENT:
		return r.GetPrUrl() + " already carries this setup"
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_UP_TO_DATE:
		return "Nothing to commit: the base branch already has this setup"
	case pb.SetupPROutcome_SETUP_PR_OUTCOME_NEEDS_INCLUDES:
		return "Not updated: the setup PR also carries " + strings.Join(r.GetCarriedPaths(), ", ") + "; keep them with boss init --setup-pr --include, or remove them from the checkout to drop them. Nothing was pushed."
	default:
		return fmt.Sprintf("Setup PR: %s", r.GetPrUrl())
	}
}

func (m RepoSetupModel) updateSetupPRConfirm(msg tea.KeyPressMsg) (RepoSetupModel, tea.Cmd) {
	var cmd tea.Cmd
	m.setupPRConfirm, cmd = m.setupPRConfirm.Update(msg)
	if cmd != nil {
		m.saving = true
	}
	return m, cmd
}
