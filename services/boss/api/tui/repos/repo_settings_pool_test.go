package repos

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// poolRepoClient is a daemon that can list vendor pools.
type poolRepoClient struct {
	*stubRepoClient
	pools     []string
	supported bool
	listErr   error
}

func (c poolRepoClient) ListAgentAccounts(context.Context, string, bool) ([]*pb.AgentAccount, error) {
	var out []*pb.AgentAccount
	for _, name := range c.pools {
		out = append(out, &pb.AgentAccount{
			Id: "key-" + name, Provider: "claude", Status: "active", Health: "ok",
			UpstreamName: name, UpstreamBaseUrl: "https://" + name + ".example/anthropic",
		})
	}
	return out, c.listErr
}

func (c poolRepoClient) SupportsUpstreamPool(context.Context) (bool, error) {
	return c.supported, nil
}

// poolSettings opens repo settings for a repo holding current as its default
// subagent pool, on a daemon with the named pools, and loads the pools.
func poolSettings(t *testing.T, current string, pools ...string) (RepoSettingsModel, *stubRepoClient) {
	t.Helper()
	stub := &stubRepoClient{repos: []*pb.Repo{{Id: "repo-1", DisplayName: "Test Repo", DefaultSubagentPool: current}}}
	c := poolRepoClient{stubRepoClient: stub, pools: pools, supported: true}
	m := NewRepoSettingsModel(c, context.Background(), "repo-1")
	updated, _ := m.Update(m.Init()())
	m = updated.(RepoSettingsModel)
	cmd := m.loadSubagentPools()
	if cmd == nil {
		t.Fatal("a daemon that lists pools did not start a pool load")
	}
	updated, _ = m.Update(cmd())
	return updated.(RepoSettingsModel), stub
}

func openSubagentPool(t *testing.T, m RepoSettingsModel) RepoSettingsModel {
	t.Helper()
	cursorToRow(t, &m, repoSettingsRowSubagentPool)
	m = pressRepo(m, enterKeyPress())
	if !m.subagentPool.open {
		t.Fatal("enter on Default subagent pool did not open the picker")
	}
	return m
}

func downKey() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyDown} }

// chooseSubagentPool moves the picker to the named row, confirms it and applies
// the daemon's reply.
func chooseSubagentPool(t *testing.T, m RepoSettingsModel, label string) RepoSettingsModel {
	t.Helper()
	for i, o := range m.subagentPoolOptions() {
		if o.Label == label {
			for m.subagentPool.table.Cursor() < i {
				m = pressRepo(m, downKey())
			}
			updated, cmd := m.Update(enterKeyPress())
			m = updated.(RepoSettingsModel)
			if cmd != nil {
				updated, _ = m.Update(cmd())
				m = updated.(RepoSettingsModel)
			}
			return m
		}
	}
	t.Fatalf("picker offers no %q", label)
	return m
}

func TestRepoSettingsSubagentPool_RowNeedsPoolsOrAValue(t *testing.T) {
	plain := initSettings(t, &stubRepoClient{repos: []*pb.Repo{{Id: "repo-1"}}})
	if plain.loadSubagentPools() != nil || slices.Contains(plain.visibleRows(), repoSettingsRowSubagentPool) {
		t.Fatal("row offered by a client that cannot list pools")
	}

	none, _ := poolSettings(t, "")
	if slices.Contains(none.visibleRows(), repoSettingsRowSubagentPool) || strings.Contains(none.View().Content, "Default subagent pool") {
		t.Fatal("row offered on a daemon with no vendor pool")
	}

	has, _ := poolSettings(t, "", "zai")
	if !slices.Contains(has.visibleRows(), repoSettingsRowSubagentPool) {
		t.Fatal("row hidden on a daemon with a vendor pool")
	}

	failing := &stubRepoClient{repos: []*pb.Repo{{Id: "repo-1", DefaultSubagentPool: "zai"}}}
	m := NewRepoSettingsModel(poolRepoClient{stubRepoClient: failing, supported: true, listErr: errors.New("boom")}, context.Background(), "repo-1")
	updated, _ := m.Update(m.Init()())
	updated, _ = updated.Update(updated.(RepoSettingsModel).loadSubagentPools()())
	m = updated.(RepoSettingsModel)
	if !slices.Contains(m.visibleRows(), repoSettingsRowSubagentPool) || !strings.Contains(m.View().Content, "zai") {
		t.Fatal("a repo holding a pool must show it even when pools cannot be listed")
	}
}

func TestRepoSettingsSubagentPool_ShowsCurrentValue(t *testing.T) {
	m, _ := poolSettings(t, "", "zai")
	view := stripANSI(m.View().Content)
	if !strings.Contains(view, "Default subagent pool") || !strings.Contains(view, "None · same as main agent") {
		t.Fatalf("unset value not shown as None:\n%s", view)
	}

	m, _ = poolSettings(t, "zai", "zai", "glm")
	view = stripANSI(m.View().Content)
	if !strings.Contains(view, "Default subagent pool") || !strings.Contains(view, "zai") || strings.Contains(view, "no such pool") {
		t.Fatalf("current pool not shown:\n%s", view)
	}

	m, _ = poolSettings(t, "gone", "zai")
	if view = stripANSI(m.View().Content); !strings.Contains(view, "gone · no such pool") {
		t.Fatalf("a pool the daemon no longer has is not flagged:\n%s", view)
	}
}

func TestRepoSettingsSubagentPool_PickerListsNoneAndVendorPools(t *testing.T) {
	m, _ := poolSettings(t, "", "zai", "glm")
	m = openSubagentPool(t, m)
	view := stripANSI(m.View().Content)
	for _, want := range []string{"Default subagent pool", "None (same as main agent)", "glm", "zai"} {
		if !strings.Contains(view, want) {
			t.Fatalf("picker lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Anthropic") {
		t.Fatalf("picker lists Anthropic; None already covers it:\n%s", view)
	}
	var labels []string
	for _, o := range m.subagentPoolOptions() {
		labels = append(labels, o.Label)
	}
	if want := []string{"None (same as main agent)", "glm", "zai"}; !slices.Equal(labels, want) {
		t.Fatalf("options = %v, want %v", labels, want)
	}
}

func TestRepoSettingsSubagentPool_SelectingAPoolSavesIt(t *testing.T) {
	m, stub := poolSettings(t, "", "zai", "glm")
	stub.updated = &pb.Repo{Id: "repo-1", DisplayName: "Test Repo", DefaultSubagentPool: "zai"}
	m = openSubagentPool(t, m)
	m = chooseSubagentPool(t, m, "zai")

	if stub.updateReq == nil || stub.updateReq.Id != "repo-1" || stub.updateReq.DefaultSubagentPool == nil || *stub.updateReq.DefaultSubagentPool != "zai" {
		t.Fatalf("UpdateRepo request = %v, want default_subagent_pool zai", stub.updateReq)
	}
	if m.subagentPool.open || m.repo.GetDefaultSubagentPool() != "zai" {
		t.Fatalf("picker open = %v, repo pool = %q", m.subagentPool.open, m.repo.GetDefaultSubagentPool())
	}
	if view := stripANSI(m.View().Content); !strings.Contains(view, "Default subagent pool") || strings.Contains(view, "same as main agent") {
		t.Fatalf("saved pool not shown:\n%s", view)
	}
}

func TestRepoSettingsSubagentPool_NoneClearsIt(t *testing.T) {
	m, stub := poolSettings(t, "zai", "zai", "glm")
	stub.updated = &pb.Repo{Id: "repo-1", DisplayName: "Test Repo"}
	m = openSubagentPool(t, m)
	if got := m.subagentPool.table.Cursor(); m.subagentPoolOptions()[got].Value != "zai" {
		t.Fatalf("picker opened on %q, want the current pool", m.subagentPoolOptions()[got].Label)
	}
	m = pressRepo(m, tea.KeyPressMsg{Code: tea.KeyUp}, tea.KeyPressMsg{Code: tea.KeyUp})
	updated, cmd := m.Update(enterKeyPress())
	m = updated.(RepoSettingsModel)
	if cmd == nil {
		t.Fatal("choosing None did not save")
	}
	updated, _ = m.Update(cmd())
	m = updated.(RepoSettingsModel)

	if stub.updateReq == nil || stub.updateReq.DefaultSubagentPool == nil || *stub.updateReq.DefaultSubagentPool != "" {
		t.Fatalf("UpdateRepo request = %v, want an explicit empty default_subagent_pool", stub.updateReq)
	}
	if m.repo.GetDefaultSubagentPool() != "" || !strings.Contains(stripANSI(m.View().Content), "None · same as main agent") {
		t.Fatalf("cleared pool still shown:\n%s", m.View().Content)
	}
}

func TestRepoSettingsSubagentPool_UnchangedAndCancelledWriteNothing(t *testing.T) {
	m, stub := poolSettings(t, "zai", "zai")
	m = openSubagentPool(t, m)
	updated, cmd := m.Update(enterKeyPress())
	m = updated.(RepoSettingsModel)
	if cmd != nil || stub.updateReq != nil || m.subagentPool.open {
		t.Fatalf("choosing the current pool wrote: cmd=%v req=%v open=%v", cmd != nil, stub.updateReq, m.subagentPool.open)
	}

	m = openSubagentPool(t, m)
	m = pressRepo(m, downKey(), tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.subagentPool.open || stub.updateReq != nil {
		t.Fatalf("esc did not leave the picker untouched: open=%v req=%v", m.subagentPool.open, stub.updateReq)
	}
	if m.Cancelled() {
		t.Fatal("esc in the picker left the settings screen")
	}
}

func TestRepoSettingsSubagentPool_RefusedSaveKeepsValueAndShowsError(t *testing.T) {
	m, stub := poolSettings(t, "", "zai")
	stub.updateErr = errors.New("unknown pool")
	m = openSubagentPool(t, m)
	m = chooseSubagentPool(t, m, "zai")
	if m.repo.GetDefaultSubagentPool() != "" || m.err == nil {
		t.Fatalf("refused save: repo pool = %q, err = %v", m.repo.GetDefaultSubagentPool(), m.err)
	}
	if !strings.Contains(stripANSI(m.View().Content), "unknown pool") {
		t.Fatal("refusal not shown")
	}
}

func TestRepoSettingsSubagentPool_PickerIsModal(t *testing.T) {
	m, _ := poolSettings(t, "", "zai")
	if m.ModalOrBusy() {
		t.Fatal("modal before the picker opened")
	}
	if !openSubagentPool(t, m).ModalOrBusy() {
		t.Fatal("open picker is not modal, so a global shortcut could leave the screen over it")
	}
}
