package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

var (
	keyAllRepos = tea.KeyPressMsg{Code: 'r', Text: "r"}
	keyOwner    = tea.KeyPressMsg{Code: 'o', Text: "o"}
	keyPublic   = tea.KeyPressMsg{Code: 'p', Text: "p"}
	keyYes      = tea.KeyPressMsg{Code: 'y', Text: "y"}
	keyNo       = tea.KeyPressMsg{Code: 'n', Text: "n"}
)

// testRepos lists two github.com/acme repos and one github.com/else repo,
// which the screen sorts as oss, secret, other.
func testRepos(t *testing.T) []*pb.RepoCloudControl {
	t.Helper()
	return []*pb.RepoCloudControl{
		{DisplayName: "oss", Host: "github.com", Name: "acme/oss", Checkout: t.TempDir(), ProviderRepoId: 11, IsIdVerified: true},
		{DisplayName: "secret", Host: "github.com", Name: "acme/secret", Checkout: t.TempDir(), ProviderRepoId: 12, IsIdVerified: true},
		{DisplayName: "other", Host: "github.com", Name: "else/other", Checkout: t.TempDir(), ProviderRepoId: 13, IsIdVerified: true},
	}
}

func choices(m SecurityModel) []string {
	out := make([]string, len(m.repos))
	for i := range m.repos {
		out[i] = m.repoChoice(i)
	}
	return out
}

func assertChoices(t *testing.T, m SecurityModel, want ...string) {
	t.Helper()
	if got := choices(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("repo choices = %v, want %v", got, want)
	}
	saved := m
	saved.settings = savedSettings(t)
	if got := choices(saved); !reflect.DeepEqual(got, want) {
		t.Fatalf("saved repo choices = %v, want %v", got, want)
	}
}

func Test_Settings_AC237902_RepoAndOwnerEditing(t *testing.T) {
	m := newSecurityModel(t, config.Settings{}, testRepos(t)...)
	m = press(m, keyAllRepos, keyEnter)
	if m.state != securityPickRepo || m.picker.Choices[0].Mode != ui.CloudAccessInherit || m.picker.Current != ui.CloudAccessInherit {
		t.Fatalf("enter on a repo opened state %d, want a picker starting on Same as this computer", m.state)
	}
	m = pickMode(t, m, "private")
	assertChoices(t, m, "private", "default", "default")
	if m.state != securityRepos {
		t.Fatalf("saving a repo left state %d, want the repo list", m.state)
	}

	m = press(m, keyDown, keyOwner)
	if m.picker.Current != "" {
		t.Fatalf("owner picker with mixed levels marks %q current", m.picker.Current)
	}
	m = pickMode(t, m, "read-only")
	assertChoices(t, m, "read-only", "read-only", "default")

	before := slices.Clone(m.settings.CloudControlRepos)
	m = pickMode(t, press(m, keyOwner), "full")
	if m.state != securityConfirmFull || !reflect.DeepEqual(before, m.settings.CloudControlRepos) {
		t.Fatal("full owner grant did not wait for confirmation")
	}
	m = press(m, keyNo)
	if m.state != securityRepos || !reflect.DeepEqual(before, m.settings.CloudControlRepos) {
		t.Fatal("cancel changed grants or left the repo list")
	}
	m = press(pickMode(t, press(m, keyOwner), "full"), keyYes)
	assertChoices(t, m, "full", "full", "default")
	for _, g := range m.settings.CloudControlRepos {
		if g.RepoID == 0 || g.Host != "github.com" || g.Checkout == "" {
			t.Fatalf("grant not bound to the repo identity: %+v", g)
		}
	}

	// This computer has Full access, so following it is confirmed too.
	m = press(pickMode(t, press(m, keyOwner), ui.CloudAccessInherit), keyYes)
	assertChoices(t, m, "default", "default", "default")
	if len(m.settings.CloudControlRepos) != 0 {
		t.Fatalf("Same as this computer left grants: %+v", m.settings.CloudControlRepos)
	}
}

func Test_Settings_AC237902_SaveFailureRollsBack(t *testing.T) {
	m := newSecurityModel(t, config.Settings{}, testRepos(t)...)
	breakSettingsPath(t)
	m = pickMode(t, press(m, keyAllRepos, keyOwner), "private")
	if m.err == nil || len(m.settings.CloudControlRepos) != 0 {
		t.Fatalf("failed save kept grants %+v err %v", m.settings.CloudControlRepos, m.err)
	}
}

func Test_Settings_AC243001_UnverifiedOwnerEditNamesRepo(t *testing.T) {
	repos := testRepos(t)
	repos[1].IsIdVerified = false
	m := newSecurityModel(t, config.Settings{}, repos...)
	m = press(pickMode(t, press(m, keyAllRepos, keyOwner), "full"), keyYes)
	if m.err == nil {
		t.Fatal("unverified full grant accepted")
	}
	for _, want := range []string{"secret", repos[1].Checkout} {
		if !strings.Contains(m.err.Error(), want) {
			t.Errorf("error %q does not name %q", m.err, want)
		}
	}
	if len(m.settings.CloudControlRepos) != 0 || len(savedSettings(t).CloudControlRepos) != 0 {
		t.Fatalf("failed owner edit wrote grants: %+v", m.settings.CloudControlRepos)
	}
}

func Test_Settings_AC243003_RenamedAndSymlinkedGrantsStartThePicker(t *testing.T) {
	repos := testRepos(t)
	link := filepath.Join(t.TempDir(), "checkout-link")
	if err := os.Symlink(repos[1].Checkout, link); err != nil {
		t.Fatal(err)
	}
	seed := config.Settings{CloudControlRepos: []config.CloudControlRepoGrant{
		{Host: "github.com", Name: "acme/old", Checkout: repos[0].Checkout, RepoID: 11, Mode: "full"},
		{Host: "github.com", Name: "acme/secret", Checkout: link, RepoID: 12, Mode: "full"},
	}}
	m := newSecurityModel(t, seed, repos...)
	m = press(m, keyAllRepos)
	for _, step := range []struct {
		name string
		keys []tea.KeyPressMsg
	}{
		{"renamed", []tea.KeyPressMsg{keyEnter}},
		{"symlinked", []tea.KeyPressMsg{keyDown, keyEnter}},
		{"owner", []tea.KeyPressMsg{keyOwner}},
	} {
		t.Run(step.name, func(t *testing.T) {
			opened := press(m, step.keys...)
			if opened.picker.Current != "full" {
				t.Fatalf("picker current = %q, want the stored full", opened.picker.Current)
			}
			narrowed := pickMode(t, opened, "read-only")
			for _, index := range narrowed.edit.repos {
				if got := narrowed.repoChoice(index); got != "read-only" {
					t.Fatalf("narrowed choice = %q", got)
				}
			}
		})
	}
	if m.repoNeedsFixing(0) || m.repoNeedsFixing(1) {
		t.Fatal("renamed or symlinked strict grants read as needing a fix")
	}
}

func Test_Settings_AC238302_RestrictsOnlyUnrestrictedPublicRepos(t *testing.T) {
	repos := testRepos(t)
	for _, repo := range repos {
		repo.Visibility = "public"
	}
	seed := config.Settings{CloudControlRepos: []config.CloudControlRepoGrant{
		{Host: "github.com", Name: "acme/secret", Checkout: repos[1].Checkout, RepoID: 12, Mode: "private"},
	}}
	m := newSecurityModel(t, seed, repos...)
	m = press(m, keyAllRepos, keyPublic)
	if m.state != securityConfirmPublic {
		t.Fatalf("p opened state %d, want the confirmation", m.state)
	}
	var targets []string
	for _, index := range m.edit.repos {
		targets = append(targets, repoName(m.repos[index]))
	}
	if !reflect.DeepEqual(targets, []string{"oss", "other"}) {
		t.Fatalf("restriction targets = %v, want only the public repos that follow this computer", targets)
	}
	cancelled := press(m, keyNo)
	if cancelled.state != securityRepos {
		t.Fatal("cancel did not return to the repo list")
	}
	assertChoices(t, cancelled, "default", "private", "default")
	m = press(m, keyYes)
	assertChoices(t, m, "read-only", "private", "read-only")
	if got := press(m, keyPublic); got.state != securityRepos {
		t.Fatal("p acted with no unrestricted public repos left")
	}
}

func TestSecurityRepos_InheritingAFullComputerNeedsConfirmation(t *testing.T) {
	repos := testRepos(t)
	seed := config.Settings{CloudControlRepos: []config.CloudControlRepoGrant{
		{Host: "github.com", Name: "acme/oss", Checkout: repos[0].Checkout, RepoID: 11, Mode: "private"},
		{Host: "github.com", Name: "acme/secret", Checkout: repos[1].Checkout, RepoID: 12, Mode: "private"},
	}}
	for _, tc := range []struct {
		name string
		open tea.KeyPressMsg
	}{{"one repo", keyEnter}, {"owner", keyOwner}} {
		t.Run(tc.name, func(t *testing.T) {
			m := newSecurityModel(t, seed, repos...)
			m = pickMode(t, press(m, keyAllRepos, tc.open), ui.CloudAccessInherit)
			if m.state != securityConfirmFull {
				t.Fatalf("inheriting Full access opened state %d, want the confirmation", m.state)
			}
			assertChoices(t, m, "private", "private", "default")
			cancelled := press(m, keyNo)
			assertChoices(t, cancelled, "private", "private", "default")
			m = press(m, keyYes)
			want := []string{"default", "private", "default"}
			if tc.open == keyOwner {
				want = []string{"default", "default", "default"}
			}
			assertChoices(t, m, want...)
		})
	}
}

func TestSecurityRepos_InheritingANarrowerComputerSavesDirectly(t *testing.T) {
	repos := testRepos(t)
	seed := config.Settings{CloudControl: "read-only", CloudControlRepos: []config.CloudControlRepoGrant{
		{Host: "github.com", Name: "acme/oss", Checkout: repos[0].Checkout, RepoID: 11, Mode: "private"},
	}}
	m := newSecurityModel(t, seed, repos...)
	m = pickMode(t, press(m, keyAllRepos, keyEnter), ui.CloudAccessInherit)
	if m.state != securityRepos {
		t.Fatalf("inheriting a read-only computer opened state %d, want a direct save", m.state)
	}
	assertChoices(t, m, "default", "default", "default")
}

func Test_Settings_AC238302_PublicReposAreNotTargetedWhereViewOnlyWidens(t *testing.T) {
	for _, machine := range []string{"read-only", "private"} {
		t.Run(machine, func(t *testing.T) {
			repos := testRepos(t)
			for _, repo := range repos {
				repo.Visibility = "public"
			}
			m := newSecurityModel(t, config.Settings{CloudControl: machine}, repos...)
			if targets := m.publicRepoTargets(); len(targets) != 0 {
				t.Fatalf("public repo targets = %v under a %s computer, want none", targets, machine)
			}
			m = press(m, keyAllRepos, keyPublic)
			if m.state != securityRepos {
				t.Fatalf("p opened state %d under a %s computer, want nothing", m.state, machine)
			}
			assertChoices(t, m, "default", "default", "default")
		})
	}
}
