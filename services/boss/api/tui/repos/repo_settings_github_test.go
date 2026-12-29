package repos

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func githubUpdatesModel(t *testing.T, missing bool, client GitHubAppClient) RepoSettingsModel {
	t.Helper()
	m := initSettings(t, &stubRepoClient{repos: []*pb.Repo{{Id: "repo-1", DisplayName: "widgets", OriginUrl: "https://github.com/acme/widgets.git", IsMissingWebhooks: missing}}})
	m.width = 100
	if client != nil {
		m.SetGitHubAppInstall(client)
	}
	return m
}

func answered(t *testing.T, m RepoSettingsModel) RepoSettingsModel {
	t.Helper()
	updated, _ := m.Update(m.loadGitHubAppStatus()())
	return updated.(RepoSettingsModel)
}

var installedWidgets = []*pb.GitHubAppRepoStatus{{Owner: "acme", Name: "widgets", Installed: true, InstallationId: 7}}

func TestGitHubUpdates_RepoSettings_AC558601(t *testing.T) {
	installed := &fakeRepoSettingsGitHubAppClient{repos: installedWidgets}
	free := githubUpdatesModel(t, false, &fakeRepoSettingsGitHubAppClient{})
	free.SetFreePlan(true)
	for name, tc := range map[string]struct {
		model  RepoSettingsModel
		speed  string
		action string
	}{
		"installed":              {answered(t, githubUpdatesModel(t, false, installed)), githubUpdatesInstant, "[g]ithub app"},
		"installed, none arrive": {answered(t, githubUpdatesModel(t, true, installed)), githubUpdatesSlow, "[g]ithub app"},
		"not installed":          {answered(t, githubUpdatesModel(t, false, &fakeRepoSettingsGitHubAppClient{})), githubUpdatesSlow, githubMakeInstant},
		"signed out":             {githubUpdatesModel(t, false, nil), githubUpdatesSlow, githubMakeInstant},
		"free plan":              {free, githubUpdatesSlow, githubMakeInstant},
		"not read yet":           {githubUpdatesModel(t, false, installed), "Checking…", githubMakeInstant},
	} {
		t.Run(name, func(t *testing.T) {
			out := stripANSI(tc.model.View().Content)
			if !strings.Contains(out, githubUpdatesLabel) || !strings.Contains(out, tc.speed) || !strings.Contains(out, tc.action) {
				t.Fatalf("want %q and %q:\n%s", tc.speed, tc.action, out)
			}
		})
	}
}

func TestInstantUpdatesNeedCloud_RepoSettings_AC558602(t *testing.T) {
	gh := &fakeRepoSettingsGitHubAppClient{installErr: errors.New("must not be asked")}
	m := githubUpdatesModel(t, false, gh)
	m.SetFreePlan(true)
	cursorToRow(t, &m, repoSettingsRowGitHubUpdates)
	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(RepoSettingsModel)
	if out := stripANSI(m.View().Content); !strings.Contains(out, "Instant updates need Cloud") {
		t.Fatalf("want the Cloud question:\n%s", out)
	}
	updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, ok := cmd().(StartCloudMsg); !ok || gh.installURLCalls != 0 {
		t.Fatalf("enter should start Cloud and not ask for an install URL (%d calls)", gh.installURLCalls)
	}
	if updated.(RepoSettingsModel).githubAppMode != repoSettingsGitHubModeNone {
		t.Fatal("the question should close")
	}
}

// Installing happens in the browser, so the row has to notice it by itself.
func TestNoticesTheInstall_RepoSettings_AC558601(t *testing.T) {
	gh := &fakeRepoSettingsGitHubAppClient{}
	m := answered(t, githubUpdatesModel(t, false, gh))
	m.githubAppMode = repoSettingsGitHubModeOpening
	updated, poll := m.Update(repoSettingsGitHubOpenedMsg{})
	m = updated.(RepoSettingsModel)
	if poll == nil {
		t.Fatal("opening the browser should start asking")
	}
	gh.repos = installedWidgets
	batch, ok := m.handleGitHubPoll(repoSettingsGitHubPollMsg{polls: 1})().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("a poll should ask and schedule the next: %v", batch)
	}
	updated, _ = m.Update(batch[0]())
	m = updated.(RepoSettingsModel)
	if speed, _ := m.githubUpdates(); speed != githubUpdatesInstant {
		t.Fatalf("speed = %q after the install", speed)
	}
	if m.handleGitHubPoll(repoSettingsGitHubPollMsg{polls: 2}) != nil {
		t.Fatal("asking should stop once it is instant")
	}
}
