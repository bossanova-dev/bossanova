package settings

import (
	"testing"

	"github.com/recurser/bossalib/kit/config"
)

// movedGrantModel opens Security & access with oss's setting saved for an
// earlier checkout path, and the cursor on oss's overview row.
func movedGrantModel(t *testing.T, mode string) SecurityModel {
	t.Helper()
	repos := testRepos(t)
	seed := config.Settings{CloudControlRepos: []config.CloudControlRepoGrant{
		{Host: "github.com", Name: "acme/oss", Checkout: t.TempDir(), RepoID: 11, Mode: mode},
	}}
	m := newSecurityModel(t, seed, repos...)
	if !m.repoNeedsFixing(0) {
		t.Fatal("precondition: the moved grant does not need fixing")
	}
	for m.rows[m.cursor].kind != securityRowRepo && m.cursor < len(m.rows)-1 {
		m = press(m, keyDown)
	}
	if row := m.rows[m.cursor]; row.kind != securityRowRepo || row.repo != 0 {
		t.Fatalf("first overview repo row = %+v, want oss", row)
	}
	m = press(m, keyEnter)
	if m.state != securityFix || m.fixRepo != 0 {
		t.Fatalf("enter on a needs-fixing repo opened state %d, want the fix screen", m.state)
	}
	return m
}

func assertVerified(t *testing.T, m SecurityModel, want string) {
	t.Helper()
	if m.repoNeedsFixing(0) {
		t.Fatalf("oss still needs fixing: %+v", m.settings.CloudControlRepos)
	}
	saved := m
	saved.settings = savedSettings(t)
	if saved.repoNeedsFixing(0) || saved.repoChoice(0) != want {
		t.Fatalf("saved oss choice %q needs fixing=%v, want %q verified", saved.repoChoice(0), saved.repoNeedsFixing(0), want)
	}
}

func TestSecurityFix_SaveForThisCopyRebindsTheSetting(t *testing.T) {
	m := movedGrantModel(t, "private")
	m = press(m, keyEnter)
	assertVerified(t, m, "private")
	if len(m.settings.CloudControlRepos) != 1 || m.settings.CloudControlRepos[0].Checkout != m.repos[0].Checkout {
		t.Fatalf("grants = %+v, want one bound to this copy", m.settings.CloudControlRepos)
	}
	if m.state != securityOverview {
		t.Fatalf("fix left state %d, want the overview", m.state)
	}
}

func TestSecurityFix_SavingFullAccessNeedsConfirmation(t *testing.T) {
	m := movedGrantModel(t, "full")
	m = press(m, keyEnter)
	if m.state != securityConfirmFull || !m.repoNeedsFixing(0) {
		t.Fatalf("re-saving Full access opened state %d, want the confirmation", m.state)
	}
	m = press(m, keyYes)
	assertVerified(t, m, "full")
}

func TestSecurityFix_RemoveFollowsThisComputer(t *testing.T) {
	m := movedGrantModel(t, "private")
	// This computer has Full access, so following it is confirmed first.
	m = press(m, keyDown, keyDown, keyEnter, keyYes)
	assertVerified(t, m, "default")
	if len(m.settings.CloudControlRepos) != 0 {
		t.Fatalf("grants = %+v, want none", m.settings.CloudControlRepos)
	}
}

func TestSecurityFix_ChooseADifferentLevel(t *testing.T) {
	m := movedGrantModel(t, "private")
	m = press(m, keyDown, keyEnter)
	if m.state != securityPickRepo {
		t.Fatalf("Choose a different level opened state %d, want the repo picker", m.state)
	}
	m = pickMode(t, m, "read-only")
	assertVerified(t, m, "read-only")
}

func TestSecurityFix_KeepsAnotherRegisteredCopysSetting(t *testing.T) {
	repos := testRepos(t)
	repos[2].Name, repos[2].ProviderRepoId = "acme/oss", 11
	clone := config.CloudControlRepoGrant{Host: "github.com", Name: "acme/oss", Checkout: repos[2].Checkout, RepoID: 11, Mode: "private"}
	m := newSecurityModel(t, config.Settings{CloudControlRepos: []config.CloudControlRepoGrant{clone}}, repos...)
	index := -1
	for i, repo := range m.repos {
		if repo.Checkout == repos[0].Checkout {
			index = i
		}
	}
	m = m.openFix(index)
	m = press(m, keyDown, keyDown, keyEnter)
	for _, g := range savedSettings(t).CloudControlRepos {
		if g == clone {
			return
		}
	}
	t.Fatal("fixing one copy removed the other registered copy's setting")
}

func TestSecurityFix_FollowingAFullComputerNeedsConfirmation(t *testing.T) {
	m := movedGrantModel(t, "private")
	m = press(m, keyDown, keyDown, keyEnter)
	if m.state != securityConfirmFull || !m.repoNeedsFixing(0) {
		t.Fatalf("following a Full access computer opened state %d, want the confirmation", m.state)
	}
	if len(savedSettings(t).CloudControlRepos) != 1 {
		t.Fatal("the setting was removed before confirmation")
	}
	m = press(m, keyYes)
	assertVerified(t, m, "default")
}

func TestSecurityFix_SavesTheNarrowestOfSeveralStaleSettings(t *testing.T) {
	repos := testRepos(t)
	seed := config.Settings{CloudControlRepos: []config.CloudControlRepoGrant{
		{Host: "github.com", Name: "acme/oss", Checkout: t.TempDir(), RepoID: 11, Mode: "full"},
		{Host: "github.com", Name: "acme/oss", Checkout: t.TempDir(), RepoID: 11, Mode: "read-only"},
	}}
	m := newSecurityModel(t, seed, repos...)
	before := m.repoMode(0)
	m = press(m.openFix(0), keyEnter)
	assertVerified(t, m, "read-only")
	if after := m.repoMode(0); after != before {
		t.Fatalf("fixing widened oss from %s to %s", before, after)
	}
	if len(m.settings.CloudControlRepos) != 1 {
		t.Fatalf("grants = %+v, want the one narrowest setting bound to this copy", m.settings.CloudControlRepos)
	}
}
