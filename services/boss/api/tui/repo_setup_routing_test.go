package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/repos"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRepoSetupAfterAddAndCompletion(t *testing.T) {
	c := &stubClient{repos: []*pb.Repo{{Id: "r", DisplayName: "repo"}}}
	a := NewApp(c, nil)
	a.ctx = context.Background()
	a.activeView = ui.ViewRepoAdd
	a.repoAdd = repos.NewRepoAddModel(c, a.ctx)
	next, cmd := a.updateRepoAdd(repos.RepoRegisteredMsg{Repo: c.repos[0]})
	got := next.(App)
	if got.activeView != ui.ViewRepoSetup || got.repoSetup.Repo().GetId() != "r" || cmd == nil {
		t.Fatalf("did not enter setup: %v", got.activeView)
	}
	next, cmd = got.updateRepoSetup(tea.KeyPressMsg{Code: tea.KeyEscape})
	got = next.(App)
	if !got.repoAddCompleting || cmd == nil {
		t.Fatal("setup completion did not re-fetch repos")
	}
	next, _ = got.Update(cmd())
	got = next.(App)
	if got.activeView != ui.ViewHome {
		t.Fatalf("completion route = %v", got.activeView)
	}
}

type setupRoutingClient struct {
	stubClient
	writes, lists int
	updates       []*pb.UpdateRepoRequest
	fieldsByRepo  map[string][]*pb.RepoSetupField
	checksByRepo  map[string][]*pb.SetupCheck
}

func (c *setupRoutingClient) UpdateRepo(_ context.Context, r *pb.UpdateRepoRequest) (*pb.Repo, error) {
	c.writes++
	c.updates = append(c.updates, r)
	return &pb.Repo{Id: r.GetId()}, nil
}
func (c *setupRoutingClient) ListRepos(ctx context.Context) ([]*pb.Repo, error) {
	c.lists++
	return c.stubClient.ListRepos(ctx)
}

func (c *setupRoutingClient) GetRepoSetup(_ context.Context, id string) (*pb.GetRepoSetupResponse, error) {
	if fields, ok := c.fieldsByRepo[id]; ok {
		return &pb.GetRepoSetupResponse{Fields: fields}, nil
	}
	return &pb.GetRepoSetupResponse{Fields: []*pb.RepoSetupField{{Key: "can_auto_repair", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}, nil
}
func (c *setupRoutingClient) ListSetupChecks(_ context.Context, r *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error) {
	return &pb.ListSetupChecksResponse{Checks: c.checksByRepo[r.GetRepoId()]}, nil
}

func TestRepoSetupCompletionIgnoresQueuedInput(t *testing.T) {
	for _, finish := range []tea.KeyPressMsg{{Code: tea.KeyEnter}, {Code: tea.KeyEscape}} {
		t.Run(finish.String(), func(t *testing.T) {
			c := &setupRoutingClient{stubClient: stubClient{repos: []*pb.Repo{{Id: "r"}}}}
			a := NewApp(c, nil)
			a.ctx = context.Background()
			next, cmd := a.handleSwitchView(ui.SwitchViewMsg{View: ui.ViewRepoSetup, RepoID: "r"})
			a = next.(App)
			for _, fetch := range cmd().(tea.BatchMsg) {
				next, _ = a.delegateToActiveView(fetch())
				a = next.(App)
			}
			listsBeforeCompletion := c.lists
			if finish.Code == tea.KeyEscape {
				next, _ = a.delegateToActiveView(tea.KeyPressMsg{Code: tea.KeyTab})
				a = next.(App)
			}
			next, completion := a.delegateToActiveView(finish)
			a = next.(App)
			if !a.repoSetup.Done() || !a.repoAddCompleting || completion == nil || a.activeView != ui.ViewRepoSetup {
				t.Fatal("missing pending setup completion")
			}
			for _, queued := range []tea.Msg{tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyTab}, tea.KeyPressMsg{Code: tea.KeyEnter}, tea.PasteMsg{Content: "replacement"}} {
				next, cmd = a.delegateToActiveView(queued)
				a = next.(App)
				if cmd != nil {
					cmd()
					t.Fatalf("completed setup emitted a command for %T: writes=%d lists=%d", queued, c.writes, c.lists)
				}
			}
			next, _ = a.Update(completion())
			a = next.(App)
			if a.activeView != ui.ViewHome || c.lists != listsBeforeCompletion+1 || c.writes != 0 {
				t.Fatalf("completion view=%v lists=%d writes=%d", a.activeView, c.lists, c.writes)
			}
		})
	}
}
func TestRepoSetupSaveKeepsGlobalBugReportFromDroppingResult(t *testing.T) {
	a := NewApp(&setupRoutingClient{stubClient: stubClient{repos: []*pb.Repo{{Id: "r"}}}}, nil)
	a.ctx = context.Background()
	next, cmd := a.handleSwitchView(ui.SwitchViewMsg{View: ui.ViewRepoSetup, RepoID: "r"})
	a = next.(App)
	for _, fetch := range cmd().(tea.BatchMsg) {
		next, _ = a.delegateToActiveView(fetch())
		a = next.(App)
	}
	next, _ = a.delegateToActiveView(tea.KeyPressMsg{Code: tea.KeyTab})
	a = next.(App)
	next, cmd = a.delegateToActiveView(tea.KeyPressMsg{Code: tea.KeyEnter})
	a = next.(App)
	if !a.repoSetup.Saving() || cmd == nil {
		t.Fatal("save did not start")
	}
	_, handled := a.handleGlobalKey(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if !handled || a.activeView != ui.ViewRepoSetup {
		t.Fatal("global bug-report chord abandoned the pending save")
	}
}

func TestRepoSetupLoadKeepsGlobalBugReportFromDroppingResults(t *testing.T) {
	for _, key := range []rune{'g', 'b'} {
		for _, first := range []int{0, 1} {
			a := NewApp(&setupRoutingClient{stubClient: stubClient{repos: []*pb.Repo{{Id: "r"}}}}, nil)
			a.ctx = context.Background()
			next, cmd := a.handleSwitchView(ui.SwitchViewMsg{View: ui.ViewRepoSetup, RepoID: "r"})
			a = next.(App)
			fetches := cmd().(tea.BatchMsg)
			chord := tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl}
			_, handled := a.handleGlobalKey(chord)
			if !handled || a.activeView != ui.ViewRepoSetup {
				t.Fatal("bug-report chord abandoned initial setup reads")
			}
			next, _ = a.delegateToActiveView(fetches[first]())
			a = next.(App)
			_, handled = a.handleGlobalKey(chord)
			if !handled || a.activeView != ui.ViewRepoSetup {
				t.Fatal("bug-report chord abandoned a remaining setup read")
			}
			next, _ = a.delegateToActiveView(fetches[1-first]())
			a = next.(App)
			_, handled = a.handleGlobalKey(chord)
			if !handled || a.activeView != ui.ViewBugReport {
				t.Fatal("bug-report chord stayed blocked after setup loaded")
			}
		}
	}
}

func TestRepoSetupRejectsPreviousRepositoryResults(t *testing.T) {
	c := &setupRoutingClient{
		stubClient: stubClient{repos: []*pb.Repo{{Id: "a"}, {Id: "b"}}},
		fieldsByRepo: map[string][]*pb.RepoSetupField{
			"a": {{Key: "setup_script", Value: "script-a", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}},
			"b": {{Key: "setup_script", Value: "script-b", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}},
		},
		checksByRepo: map[string][]*pb.SetupCheck{
			"a": {{Title: "Question A", IsAnswerRequired: true, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING}},
			"b": {{Title: "Question B", IsAnswerRequired: true, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING}},
		},
	}
	a := NewApp(c, nil)
	a.ctx = context.Background()
	a.width, a.height = 100, 30
	next, cmd := a.handleSwitchView(ui.SwitchViewMsg{View: ui.ViewRepoSetup, RepoID: "a"})
	a = next.(App)
	pending := cmd().(tea.BatchMsg)
	next, completion := a.delegateToActiveView(tea.KeyPressMsg{Code: tea.KeyEscape})
	a = next.(App)
	next, _ = a.Update(completion())
	a = next.(App)
	if a.activeView != ui.ViewRepoList {
		t.Fatal("skip did not return through the repository list")
	}
	next, cmd = a.handleSwitchView(ui.SwitchViewMsg{View: ui.ViewRepoSetup, RepoID: "b"})
	a = next.(App)
	for _, fetch := range cmd().(tea.BatchMsg) {
		next, _ = a.Update(fetch())
		a = next.(App)
	}
	for _, fetch := range pending {
		next, _ = a.Update(fetch())
		a = next.(App)
	}
	view := a.repoSetup.View().Content
	if !strings.Contains(view, "script-b") || strings.Contains(view, "script-a") {
		t.Error("previous repository replaced the current fields", view)
	}
	if !strings.Contains(view, "Question B") || strings.Contains(view, "Question A") {
		t.Error("previous repository replaced the current questions", view)
	}
	next, _ = a.delegateToActiveView(tea.KeyPressMsg{Code: tea.KeyTab})
	a = next.(App)
	next, _ = a.delegateToActiveView(tea.KeyPressMsg{Code: tea.KeyEnter})
	a = next.(App)
	_, cmd = a.delegateToActiveView(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("current script edit did not save")
	}
	cmd()
	if len(c.updates) != 1 || c.updates[0].GetId() != "b" || c.updates[0].GetSetupScript() != "script-b" {
		t.Fatal("current repository edit used a stale script", c.updates)
	}
}
