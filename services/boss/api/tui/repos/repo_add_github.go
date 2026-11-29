package repos

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
)

func (m RepoAddModel) updateGitHubAppMsg(msg tea.Msg) (RepoAddModel, tea.Cmd) {
	switch msg := msg.(type) {
	case githubAppInstallURLMsg:
		if msg.attempt != m.githubAppAttempt || m.phase != repoAddPhaseGitHubApp {
			return m, nil
		}
		if msg.err != nil {
			m.githubAppInstallErr = msg.err
			return m, nil
		}
		m.githubAppInstallURL = msg.url
		m.githubAppInstallOpen = true
		return m, tea.Batch(
			m.openGitHubAppInstall(msg.url, msg.attempt),
			m.githubAppPollTick(msg.attempt),
		)

	case githubAppBrowserOpenedMsg:
		if msg.attempt != m.githubAppAttempt || m.phase != repoAddPhaseGitHubApp {
			return m, nil
		}
		m.githubAppInstallURL = msg.url
		m.githubAppInstallErr = msg.err
		return m, nil

	case githubAppPollTickMsg:
		if msg.attempt != m.githubAppAttempt || m.phase != repoAddPhaseGitHubApp {
			return m, nil
		}
		return m, m.listGitHubAppRepos(msg.attempt)

	case githubAppReposMsg:
		if msg.attempt != m.githubAppAttempt || m.phase != repoAddPhaseGitHubApp {
			return m, nil
		}
		if msg.err != nil {
			m.githubAppInstallErr = msg.err
			cmd := m.nextGitHubAppPoll(msg.attempt)
			return m, cmd
		}
		if m.githubAppRepoInstalled(msg.repos) {
			m.githubAppInstallReady = true
			m.done = true
			return m, nil
		}
		cmd := m.nextGitHubAppPoll(msg.attempt)
		return m, cmd
	}
	return m, nil
}

func (m RepoAddModel) githubAppInstallPromptView() string {
	repoLabel := m.githubAppInstallNWO
	if repoLabel == "" && m.createdRepo != nil {
		repoLabel = m.createdRepo.DisplayName
	}
	if repoLabel == "" {
		repoLabel = "this repository"
	}

	return githubAppInstallPromptContent(repoLabel)
}

func githubAppInstallPromptContent(repoLabel string) string {
	padding := lipgloss.NewStyle().Padding(0, 2)
	body := "Install the Bossanova Github App on " + repoLabel + "?\n\n" +
		"This enables automated realtime response to conflicts, failing tests and code reviews.\n\n" +
		"You can always set this up later if you don't want to decide yet."
	return padding.Render(body) + "\n" +
		ui.StyleActionBar.Render("[enter] install  [esc] skip")
}

func (m RepoAddModel) githubAppInstallView() string {
	padding := lipgloss.NewStyle().Padding(0, 2)
	repoLabel := m.githubAppInstallNWO
	if repoLabel == "" && m.createdRepo != nil {
		repoLabel = m.createdRepo.DisplayName
	}
	if repoLabel == "" {
		repoLabel = "this repository"
	}

	if m.githubAppPollExhausted {
		body := "Still waiting for the GitHub App installation on " + repoLabel + ".\n" +
			"Automatic checking has paused."
		if m.githubAppInstallURL != "" {
			body += "\nInstall URL: " + m.githubAppInstallURL
		}
		return padding.Render(body) + "\n" +
			ui.StyleActionBar.Render("[enter] keep checking  [esc] skip")
	}

	body := m.spinner.View() + "Waiting for GitHub App installation on " + repoLabel + "…"
	if !m.githubAppInstallOpen {
		body = m.spinner.View() + "Opening GitHub App installation page…"
	}
	if m.githubAppInstallErr != nil && m.githubAppInstallURL != "" {
		body += "\nOpen this GitHub App URL: " + m.githubAppInstallURL
	}
	if m.githubAppInstallErr != nil && m.githubAppInstallURL == "" {
		body = "Could not start GitHub App installation: " + m.githubAppInstallErr.Error()
	}

	return padding.Render(body) + "\n" +
		ui.StyleActionBar.Render("[enter] re-open install page  [esc] skip")
}
