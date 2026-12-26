package settings

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

var (
	keyEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	keyEsc   = tea.KeyPressMsg{Code: tea.KeyEscape}
	keyDown  = tea.KeyPressMsg{Code: tea.KeyDown}
	keyUp    = tea.KeyPressMsg{Code: tea.KeyUp}
)

type securityRepoClient struct{ repos []*pb.RepoCloudControl }

func (c securityRepoClient) ListRepoCloudControls(context.Context) ([]*pb.RepoCloudControl, error) {
	return c.repos, nil
}

func (securityRepoClient) ListRepos(context.Context) ([]*pb.Repo, error) { return nil, nil }

// newSecurityModel saves seed to an isolated settings file and opens Security
// & access over repos.
func newSecurityModel(t *testing.T, seed config.Settings, repos ...*pb.RepoCloudControl) SecurityModel {
	t.Helper()
	withTempConfigHome(t)
	seed.DaemonName = "my-machine"
	if err := config.Save(seed); err != nil {
		t.Fatal(err)
	}
	m := NewSecurityModel(securityRepoClient{repos}, context.Background())
	if m.err != nil {
		t.Fatal(m.err)
	}
	return m
}

func press(m SecurityModel, keys ...tea.KeyPressMsg) SecurityModel {
	for _, key := range keys {
		updated, _ := m.Update(key)
		m = updated.(SecurityModel)
	}
	return m
}

// pickMode moves the open picker's cursor to mode and presses enter.
func pickMode(t *testing.T, m SecurityModel, mode string) SecurityModel {
	t.Helper()
	if !m.picker.Open {
		t.Fatal("picker is not open")
	}
	for range m.picker.Choices {
		m = press(m, keyUp)
	}
	for m.picker.Choices[m.picker.Cursor].Mode != mode {
		if m.picker.Cursor == len(m.picker.Choices)-1 {
			t.Fatalf("picker offers no %q", mode)
		}
		m = press(m, keyDown)
	}
	return press(m, keyEnter)
}

func savedSettings(t *testing.T) config.Settings {
	t.Helper()
	s, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.DaemonName != "my-machine" {
		t.Fatalf("unrelated setting changed: daemon name %q", s.DaemonName)
	}
	return s
}

func assertMachineMode(t *testing.T, m SecurityModel, want string) {
	t.Helper()
	if m.settings.CloudControl != want {
		t.Fatalf("in-memory mode = %q, want %q", m.settings.CloudControl, want)
	}
	if got := savedSettings(t).CloudControl; got != want {
		t.Fatalf("saved mode = %q, want %q", got, want)
	}
}

func openMachinePicker(t *testing.T, m SecurityModel) SecurityModel {
	t.Helper()
	if m.rows[m.cursor].kind != securityRowMachine {
		t.Fatalf("cursor on %+v, want the This computer row", m.rows[m.cursor])
	}
	m = press(m, keyEnter)
	if m.state != securityPickMachine {
		t.Fatalf("enter on This computer opened state %d, want the machine picker", m.state)
	}
	return m
}

func breakSettingsPath(t *testing.T) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "settings-dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOSS_SETTINGS_PATH", dir)
}

func Test_Settings_AC295807_FullAccessNeedsConfirmation(t *testing.T) {
	for _, confirm := range []tea.KeyPressMsg{{Code: 'y', Text: "y"}, {Code: 'Y', Text: "Y"}, keyEnter} {
		t.Run(confirm.String(), func(t *testing.T) {
			m := newSecurityModel(t, config.Settings{CloudControl: "signed"})
			m = pickMode(t, openMachinePicker(t, m), "full")
			if m.state != securityConfirmFull {
				t.Fatalf("choosing Full access opened state %d, want the confirmation", m.state)
			}
			assertMachineMode(t, m, "signed")
			m = press(m, confirm)
			assertMachineMode(t, m, "full")
			if m.state != securityOverview {
				t.Fatalf("confirmed save left state %d, want the overview", m.state)
			}
		})
	}
}

func Test_Settings_AC295807_CancelPreservesTheFile(t *testing.T) {
	for _, cancel := range []tea.KeyPressMsg{{Code: 'n', Text: "n"}, {Code: 'N', Text: "N"}, keyEsc} {
		t.Run(cancel.String(), func(t *testing.T) {
			m := newSecurityModel(t, config.Settings{CloudControl: "signed"})
			path, err := config.Path()
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			m = press(pickMode(t, openMachinePicker(t, m), "full"), cancel)
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) || m.settings.CloudControl != "signed" {
				t.Fatal("cancelling Full access changed the settings")
			}
			if m.Cancelled() || m.state != securityOverview {
				t.Fatalf("cancel left state %d cancelled=%v, want the overview", m.state, m.Cancelled())
			}
		})
	}
}

func Test_Settings_AC295807_NarrowerLevelsSaveImmediatelyAndRollBack(t *testing.T) {
	for _, mode := range []string{"private", "read-only"} {
		t.Run(mode, func(t *testing.T) {
			m := newSecurityModel(t, config.Settings{CloudControl: "full"})
			breakSettingsPath(t)
			m = pickMode(t, openMachinePicker(t, m), mode)
			if m.err == nil || m.settings.CloudControl != "full" {
				t.Fatalf("failed save kept mode %q err %v, want rollback to full", m.settings.CloudControl, m.err)
			}
			t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
			if err := config.Save(config.Settings{CloudControl: "full", DaemonName: "my-machine"}); err != nil {
				t.Fatal(err)
			}
			m = pickMode(t, openMachinePicker(t, m), mode)
			assertMachineMode(t, m, mode)
			if m.err != nil {
				t.Fatalf("successful save kept the error: %v", m.err)
			}
		})
	}
}

func Test_Settings_AC295805_PickerOrderAndDirectNarrowing(t *testing.T) {
	m := newSecurityModel(t, config.Settings{CloudControl: "read-only"})
	m = openMachinePicker(t, m)
	var modes []string
	for _, c := range m.picker.Choices {
		modes = append(modes, c.Mode)
	}
	want := []string{"full", "read-only", "private"}
	if len(modes) != len(want) {
		t.Fatalf("machine picker modes = %v, want %v", modes, want)
	}
	for i := range want {
		if modes[i] != want[i] {
			t.Fatalf("machine picker modes = %v, want %v", modes, want)
		}
	}
	if m.picker.Choices[m.picker.Cursor].Mode != "read-only" {
		t.Fatal("picker does not start on the saved level")
	}
	m = press(m, keyDown, keyEnter)
	assertMachineMode(t, m, "private")
	if m.state != securityOverview {
		t.Fatal("narrowing asked for confirmation")
	}
	m = pickMode(t, openMachinePicker(t, m), "full")
	m = press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	assertMachineMode(t, m, "private")
	m = press(pickMode(t, openMachinePicker(t, m), "full"), tea.KeyPressMsg{Code: 'y', Text: "y"})
	assertMachineMode(t, m, "full")
}

func Test_Settings_AC295806_NarrowingSavesAndFullConfirms(t *testing.T) {
	m := newSecurityModel(t, config.Settings{CloudControl: "private"})
	m = pickMode(t, openMachinePicker(t, m), "read-only")
	assertMachineMode(t, m, "read-only")
	if m.state != securityOverview {
		t.Fatalf("read-only opened state %d, want a direct save", m.state)
	}
	m = pickMode(t, openMachinePicker(t, m), "full")
	if m.state != securityConfirmFull {
		t.Fatal("full did not ask for confirmation")
	}
	assertMachineMode(t, m, "read-only")
}

func Test_Settings_AC237903_UnsetLevelIsFullAccess(t *testing.T) {
	m := newSecurityModel(t, config.Settings{})
	m = openMachinePicker(t, m)
	for _, c := range m.picker.Choices {
		if c.Mode == ui.CloudAccessInherit {
			t.Fatal("the machine picker offers an inherit row")
		}
	}
	if m.picker.Current != "full" || m.picker.Choices[m.picker.Cursor].Mode != "full" {
		t.Fatalf("unset level marks %q current, want full", m.picker.Current)
	}
	m = press(m, keyEnter)
	if m.state != securityConfirmFull {
		t.Fatal("choosing Full access over an unset level skipped confirmation")
	}
	m = press(m, keyEsc)
	assertMachineMode(t, m, "")
}

func TestSecurity_PickerEscReturnsToOverviewAndEscLeaves(t *testing.T) {
	m := newSecurityModel(t, config.Settings{})
	m = press(openMachinePicker(t, m), keyEsc)
	if m.state != securityOverview || m.Cancelled() {
		t.Fatalf("esc in the picker left state %d cancelled=%v", m.state, m.Cancelled())
	}
	if !press(m, keyEsc).Cancelled() {
		t.Fatal("esc on the overview did not leave Security & access")
	}
}

func TestSecurity_MachinePickerNoteNamesReposWithTheirOwnSetting(t *testing.T) {
	m := newSecurityModel(t, config.Settings{}, testRepos(t)...)
	if strings.Contains(m.machinePickerNote(), "oss") {
		t.Fatalf("note %q names a repo that follows this computer", m.machinePickerNote())
	}
	m = press(m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	m = pickMode(t, press(m, keyEnter), "private")
	if !strings.Contains(m.machinePickerNote(), "oss") {
		t.Fatalf("note %q does not name the repo with its own setting", m.machinePickerNote())
	}
	if newSecurityModel(t, config.Settings{}).machinePickerNote() != "" {
		t.Fatal("note shown with no registered repos")
	}
}

func TestSecurity_OverviewListsOnlyReposWithTheirOwnAccess(t *testing.T) {
	repos := testRepos(t)
	seed := config.Settings{CloudControlRepos: []config.CloudControlRepoGrant{
		{Host: "github.com", Name: "acme/secret", Checkout: repos[1].Checkout, RepoID: 12, Mode: "private"},
		{Host: "github.com", Name: "else/other", Checkout: t.TempDir(), RepoID: 13, Mode: "private"},
	}}
	m := newSecurityModel(t, seed, repos...)
	var listed []string
	for _, row := range m.rows {
		if row.kind == securityRowRepo {
			listed = append(listed, repoName(m.repos[row.repo]))
		}
	}
	if !reflect.DeepEqual(listed, []string{"secret", "other"}) {
		t.Fatalf("overview repo rows = %v, want the needs-fixing and own-setting repos", listed)
	}
	if m.rows[0].kind != securityRowMachine {
		t.Fatal("This computer is not the first row")
	}
}

func TestGeneralSettings_HasNoCloudControlRows(t *testing.T) {
	withTempConfigHome(t)
	m := NewGeneralSettingsModel(nil, context.Background(), nil)
	for _, row := range m.rows {
		if row.Key == "cloud_control" {
			t.Fatalf("General settings still has a cloud control row: %+v", row)
		}
	}
}

// corruptSettingsFile makes settings.json unparseable after the model opened,
// as a hand edit gone wrong would.
func corruptSettingsFile(t *testing.T) []byte {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	broken := []byte("{\"cloud_control\": ")
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	return broken
}

func settingsFileBytes(t *testing.T) []byte {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSecurity_UnreadableSettingsFileRefusesEverySave(t *testing.T) {
	seed := config.Settings{CloudControl: "read-only", CloudControlRepos: []config.CloudControlRepoGrant{}}
	for _, tc := range []struct {
		name string
		save func(*testing.T, SecurityModel) SecurityModel
	}{
		{"this computer", func(t *testing.T, m SecurityModel) SecurityModel {
			return pickMode(t, openMachinePicker(t, m), "private")
		}},
		{"cloud terminals", func(_ *testing.T, m SecurityModel) SecurityModel {
			return press(m, keyDown, keyEnter, keyDown, keyEnter)
		}},
		{"a repo", func(t *testing.T, m SecurityModel) SecurityModel {
			return pickMode(t, press(m, tea.KeyPressMsg{Code: 'r', Text: "r"}, keyEnter), "private")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newSecurityModel(t, seed, testRepos(t)...)
			broken := corruptSettingsFile(t)
			m = tc.save(t, m)
			if m.err == nil {
				t.Fatal("saving over an unreadable settings file reported no error")
			}
			if !bytes.Equal(settingsFileBytes(t), broken) {
				t.Fatalf("saving over an unreadable settings file rewrote it: %s", settingsFileBytes(t))
			}
			if m.settings.CloudControl != "read-only" {
				t.Fatalf("shown level = %q after a refused save, want read-only", m.settings.CloudControl)
			}
		})
	}
}

func TestSecurity_SaveKeepsAChangeMadeElsewhereSinceOpening(t *testing.T) {
	m := newSecurityModel(t, config.Settings{CloudControl: "full"}, testRepos(t)...)
	elsewhere := savedSettings(t)
	elsewhere.EncryptionRequired = boolPtr(false)
	elsewhere.CloudControlRepos = []config.CloudControlRepoGrant{{Host: "github.com", Name: "acme/secret", Checkout: m.repos[1].Checkout, RepoID: 12, Mode: "private"}}
	if err := config.Save(elsewhere); err != nil {
		t.Fatal(err)
	}
	m = pickMode(t, openMachinePicker(t, m), "read-only")
	saved := savedSettings(t)
	if saved.CloudControl != "read-only" || saved.EncryptionRequired == nil || *saved.EncryptionRequired || !reflect.DeepEqual(saved.CloudControlRepos, elsewhere.CloudControlRepos) {
		t.Fatalf("saved settings %+v reverted the change made elsewhere", saved)
	}
	if m.settings.EncryptionRequired == nil || *m.settings.EncryptionRequired {
		t.Fatal("the screen did not pick up the settings it just wrote")
	}
}
