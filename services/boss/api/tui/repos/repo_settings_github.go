package repos

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/recurser/boss/api/tui/ui"
)

const (
	githubUpdatesLabel     = "GitHub updates"
	githubUpdatesInstant   = "Instant"
	githubUpdatesSlow      = "Within a minute"
	githubMakeInstant      = "[g] make it instant"
	githubConfirm          = "[g] confirm on GitHub"
	githubUpdatesAskedHint = "Bossanova asks GitHub for changes every 20 to 60 seconds"
)

// StartCloudMsg asks the app to open the Cloud subscription flow.
type StartCloudMsg struct{}

// githubUpdatesRowVisible hides the row for a repository the GitHub App cannot
// reach because it is not on github.com.
func (m RepoSettingsModel) githubUpdatesRowVisible() bool { return m.githubRepoNWO() != "" }

// githubUpdates is how fast the repository's GitHub changes show, and why. The
// daemon's own evidence beats an installed App whose webhooks do not arrive.
func (m RepoSettingsModel) githubUpdates() (speed, hint string) {
	switch {
	case m.githubAppUnverifiedAccount != "":
		return githubUpdatesSlow, fmt.Sprintf("Instant updates are paused until an admin of %s confirms them on GitHub", m.githubAppUnverifiedAccount)
	case m.githubAppInstalled() && m.repo.GetIsMissingWebhooks():
		return githubUpdatesSlow, "GitHub’s own updates are not arriving, so Bossanova asks every 20 to 60 seconds"
	case m.githubAppInstalled():
		return githubUpdatesInstant, "GitHub tells Bossanova about each change as it happens"
	case m.githubAppClient == nil || m.isFreePlan || m.isGitHubAppRead || m.repo.GetIsMissingWebhooks():
		return githubUpdatesSlow, githubUpdatesAskedHint
	case m.githubAppStatusErr != nil:
		return "Couldn’t check", ""
	default:
		return "Checking…", ""
	}
}

func (m RepoSettingsModel) renderGitHubUpdatesRow(cur rowID, keyWidth, rowWidth int) string {
	if !m.githubUpdatesRowVisible() {
		return ""
	}
	speed, hint := m.githubUpdates()
	row := ui.RenderFieldRow(cur == repoSettingsRowGitHubUpdates, ui.KeyValueLine(githubUpdatesLabel, speed, keyWidth, rowWidth)) + "\n"
	if hint == "" {
		return row
	}
	return row + lipgloss.NewStyle().Faint(true).Padding(0, 4).Width(m.width).Render(hint) + "\n"
}

func (m RepoSettingsModel) githubAppActionLabel() string {
	switch {
	case m.githubRepoNWO() == "":
		return ""
	case m.githubAppInstalled():
		return "[g]ithub app"
	case m.githubAppUnverifiedAccount != "":
		return githubConfirm
	default:
		return githubMakeInstant
	}
}

func (m RepoSettingsModel) githubNeedsCloudView() string {
	return ui.StyleTitle.Render("Instant updates need Cloud") + "\n\n" +
		lipgloss.NewStyle().Padding(0, 2).Width(m.width).Render("Cloud is $9 a month per seat. Without it, changes still show within a minute.") + "\n" +
		ui.StyleActionBar.Render("[enter] start Cloud  [esc] back")
}

// repoSettingsGitHubPollMsg asks again whether the App opened in the browser is
// installed by now, polls times so far.
type repoSettingsGitHubPollMsg struct{ attempt, polls int }

// pollGitHubAppStatus schedules the next question, or none once the repository
// is instant or the user has had githubAppInstallMaxPolls questions' time.
func (m RepoSettingsModel) pollGitHubAppStatus(polls int) tea.Cmd {
	if m.githubAppClient == nil || m.githubAppInstalled() || polls >= githubAppInstallMaxPolls {
		return nil
	}
	attempt := m.githubAppAttempt
	return tea.Tick(githubAppPollIntervalValue(), func(time.Time) tea.Msg {
		return repoSettingsGitHubPollMsg{attempt: attempt, polls: polls + 1}
	})
}

func (m RepoSettingsModel) handleGitHubPoll(msg repoSettingsGitHubPollMsg) tea.Cmd {
	if msg.attempt != m.githubAppAttempt || m.githubAppInstalled() {
		return nil
	}
	return tea.Batch(m.loadGitHubAppStatus(), m.pollGitHubAppStatus(msg.polls))
}

func (m RepoSettingsModel) githubAppRepoLabel() string {
	label := m.githubRepoNWO()
	if label == "" && m.repo != nil {
		label = m.repo.DisplayName
	}
	if label == "" {
		label = "this repository"
	}
	return label
}

func (m RepoSettingsModel) githubAppSettingsPromptContent() string {
	padding := lipgloss.NewStyle().Padding(0, 2)
	body := "Open the Bossanova GitHub App settings for " + m.githubAppRepoLabel() + " in your browser?"
	return padding.Render(body) + "\n" +
		ui.StyleActionBar.Render("[enter] open  [esc] back")
}

func (m RepoSettingsModel) githubAppOpeningView() string {
	padding := lipgloss.NewStyle().Padding(0, 2)
	body := "Opening GitHub App installation page…"
	if m.githubAppInstallOpen {
		body = "GitHub App installation page opened for " + m.githubAppRepoLabel() + "."
	}
	if m.githubAppInstallErr != nil && m.githubAppInstallURL != "" {
		body += "\nOpen this GitHub App URL: " + m.githubAppInstallURL
	}
	if m.githubAppInstallErr != nil && m.githubAppInstallURL == "" {
		body = "Could not start GitHub App installation: " + m.githubAppInstallErr.Error()
	}
	return padding.Render(body) + "\n" +
		ui.StyleActionBar.Render("[enter] re-open  [esc] back")
}

func (m RepoSettingsModel) githubAppInstalled() bool {
	if m.githubAppStatus == nil || !m.githubAppStatus.GetInstalled() {
		return false
	}
	return strings.EqualFold(m.githubAppStatus.GetOwner()+"/"+m.githubAppStatus.GetName(), m.githubRepoNWO())
}

func (m RepoSettingsModel) loadGitHubAppStatus() tea.Cmd {
	if m.githubAppClient == nil || m.githubRepoNWO() == "" {
		return nil
	}
	return func() tea.Msg {
		repos, err := m.githubAppClient.ListGitHubAppRepos(m.ctx)
		return repoSettingsGitHubStatusMsg{repos: repos.GetRepos(), unverifiedInstallations: repos.GetUnverifiedInstallations(), err: err}
	}
}

// SetFreePlan says the account is on the free plan, which has no instant updates.
func (m *RepoSettingsModel) SetFreePlan(isFreePlan bool) { m.isFreePlan = isFreePlan }
