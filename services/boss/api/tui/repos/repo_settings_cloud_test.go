package repos

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// withTempConfigHome points config.Path() at a per-test settings file, so no
// test reaches the developer's real settings.json.
func withTempConfigHome(t *testing.T) {
	t.Helper()
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	if runtime.GOOS != "darwin" {
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(tempHome, ".config"))
	}
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(tempHome, "settings.json"))
	t.Setenv("BOSS_KEYRING_BACKEND", "file")
}

type cloudRepoClient struct {
	*stubRepoClient
	entries []*pb.RepoCloudControl
}

func (c cloudRepoClient) ListRepoCloudControls(context.Context) ([]*pb.RepoCloudControl, error) {
	return c.entries, nil
}

// cloudSettingsModel opens repo settings for a repo whose local identity the
// client reports, over empty local settings.
func cloudSettingsModel(t *testing.T) (RepoSettingsModel, *stubRepoClient, config.RepoIdentity) {
	t.Helper()
	withTempConfigHome(t)
	if err := config.Save(config.Settings{}); err != nil {
		t.Fatal(err)
	}
	checkout := t.TempDir()
	stub := &stubRepoClient{repos: []*pb.Repo{{Id: "repo-1", DisplayName: "bossanova", LocalPath: checkout}}}
	entry := &pb.RepoCloudControl{DisplayName: "bossanova", Host: "github.com", Name: "recurser/bossanova", Checkout: checkout, ProviderRepoId: 7, IsIdVerified: true}
	other := &pb.RepoCloudControl{DisplayName: "other", Host: "github.com", Name: "recurser/other", Checkout: t.TempDir(), ProviderRepoId: 8, IsIdVerified: true}
	m := NewRepoSettingsModel(cloudRepoClient{stub, []*pb.RepoCloudControl{other, entry}}, context.Background(), "repo-1")
	updated, _ := m.Update(m.Init()())
	m = updated.(RepoSettingsModel)
	updated, _ = m.Update(m.loadCloudAccess()())
	m = updated.(RepoSettingsModel)
	id := config.RepoIdentity{Host: "github.com", ProviderRepoID: 7, IsIDVerified: true, LocalPath: checkout, Name: "recurser/bossanova"}
	return m, stub, id
}

func pressRepo(m RepoSettingsModel, keys ...tea.KeyPressMsg) RepoSettingsModel {
	for _, key := range keys {
		updated, _ := m.Update(key)
		m = updated.(RepoSettingsModel)
	}
	return m
}

func openCloudAccess(t *testing.T, m RepoSettingsModel) RepoSettingsModel {
	t.Helper()
	cursorToRow(t, &m, repoSettingsRowCloudAccess)
	m = pressRepo(m, enterKeyPress())
	if !m.cloud.picker.Open {
		t.Fatal("enter on Cloud access did not open the picker")
	}
	return m
}

func pickCloud(t *testing.T, m RepoSettingsModel, mode string) RepoSettingsModel {
	t.Helper()
	for i, c := range m.cloud.picker.Choices {
		if c.Mode == mode {
			m.cloud.picker.Cursor = i
			return pressRepo(m, enterKeyPress())
		}
	}
	t.Fatalf("picker offers no %q", mode)
	return m
}

func savedGrants(t *testing.T) []config.CloudControlRepoGrant {
	t.Helper()
	s, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return s.CloudControlRepos
}

func TestRepoSettingsCloud_RowNeedsTheLocalIdentity(t *testing.T) {
	withTempConfigHome(t)
	plain := initSettings(t, &stubRepoClient{repos: []*pb.Repo{{Id: "repo-1", LocalPath: t.TempDir()}}})
	if slices.Contains(plain.visibleRows(), repoSettingsRowCloudAccess) || plain.loadCloudAccess() != nil {
		t.Fatal("Cloud access row offered without a local identity reader")
	}

	m, _, _ := cloudSettingsModel(t)
	if !slices.Contains(m.visibleRows(), repoSettingsRowCloudAccess) {
		t.Fatal("Cloud access row hidden for a repo the daemon identifies")
	}
	unmatched := m
	updated, _ := unmatched.Update(repoSettingsCloudMsg{repos: []*pb.RepoCloudControl{{Checkout: t.TempDir()}}})
	if slices.Contains(updated.(RepoSettingsModel).visibleRows(), repoSettingsRowCloudAccess) {
		t.Fatal("Cloud access row shown with no matching identity")
	}
}

func TestRepoSettingsCloud_MatchesByOriginWhenCheckoutDiffers(t *testing.T) {
	repo := &pb.Repo{LocalPath: "/nowhere", OriginUrl: "git@github.com:recurser/bossanova.git"}
	want := &pb.RepoCloudControl{Checkout: "/elsewhere", OriginUrl: repo.OriginUrl}
	if got := matchRepoCloudControl(repo, []*pb.RepoCloudControl{{Checkout: "/other"}, want}); got != want {
		t.Fatalf("matched %+v, want the origin match", got)
	}
}

func TestRepoSettingsCloud_WritesOnlyLocalSettings(t *testing.T) {
	m, stub, id := cloudSettingsModel(t)
	m = openCloudAccess(t, m)
	if m.cloud.picker.Choices[0].Mode != ui.CloudAccessInherit || m.cloud.picker.Current != ui.CloudAccessInherit {
		t.Fatal("picker does not start on Same as this computer")
	}
	m = pickCloud(t, m, "read-only")
	want := []config.CloudControlRepoGrant{{Host: id.Host, RepoID: id.ProviderRepoID, Name: id.Name, Checkout: id.LocalPath, Mode: "read-only"}}
	if got := savedGrants(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("saved grants = %+v, want %+v", got, want)
	}
	if m.cloudChoice() != "read-only" || m.cloud.picker.Open {
		t.Fatalf("row choice = %q open=%v after saving", m.cloudChoice(), m.cloud.picker.Open)
	}

	// This computer has Full access, so inheriting it is confirmed first.
	m = pressRepo(pickCloud(t, openCloudAccess(t, m), ui.CloudAccessInherit), keyPress('y'))
	if got := savedGrants(t); len(got) != 0 {
		t.Fatalf("Same as this computer left grants %+v", got)
	}
	if stub.updateReq != nil {
		t.Fatalf("cloud access called UpdateRepo: %+v", stub.updateReq)
	}
}

func TestRepoSettingsCloud_FullAccessNeedsConfirmation(t *testing.T) {
	m, stub, _ := cloudSettingsModel(t)
	m = pickCloud(t, openCloudAccess(t, m), "full")
	if m.cloud.confirm == "" || len(savedGrants(t)) != 0 {
		t.Fatal("Full access saved without confirmation")
	}
	m = pressRepo(m, keyPress('n'))
	if m.cloud.confirm != "" || len(savedGrants(t)) != 0 {
		t.Fatal("cancel wrote a grant")
	}
	m = pressRepo(pickCloud(t, openCloudAccess(t, m), "full"), keyPress('y'))
	if got := savedGrants(t); len(got) != 1 || got[0].Mode != "full" {
		t.Fatalf("confirmed grants = %+v", got)
	}
	if stub.updateReq != nil {
		t.Fatal("cloud access called UpdateRepo")
	}
}

func TestRepoSettingsCloud_SaveFailureKeepsTheShownSetting(t *testing.T) {
	m, _, _ := cloudSettingsModel(t)
	dir := filepath.Join(t.TempDir(), "settings-dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOSS_SETTINGS_PATH", dir)
	m = pickCloud(t, openCloudAccess(t, m), "private")
	if m.err == nil || m.cloudChoice() != ui.CloudAccessInherit {
		t.Fatalf("failed save shows choice %q err %v", m.cloudChoice(), m.err)
	}
}

func TestRepoSettingsCloud_InheritingAFullComputerNeedsConfirmation(t *testing.T) {
	m, _, _ := cloudSettingsModel(t)
	m = pickCloud(t, openCloudAccess(t, m), "private")
	if got := savedGrants(t); len(got) != 1 || got[0].Mode != "private" {
		t.Fatalf("precondition: grants = %+v", got)
	}
	m = pickCloud(t, openCloudAccess(t, m), ui.CloudAccessInherit)
	if m.cloud.confirm == "" || len(savedGrants(t)) != 1 {
		t.Fatal("inheriting a Full access computer saved without confirmation")
	}
	m = pressRepo(m, keyPress('n'))
	if m.cloud.confirm != "" || len(savedGrants(t)) != 1 {
		t.Fatal("cancel removed the setting")
	}
	m = pressRepo(pickCloud(t, openCloudAccess(t, m), ui.CloudAccessInherit), keyPress('y'))
	if got := savedGrants(t); len(got) != 0 || m.cloudChoice() != ui.CloudAccessInherit {
		t.Fatalf("confirmed inherit left grants %+v choice %q", got, m.cloudChoice())
	}
}
