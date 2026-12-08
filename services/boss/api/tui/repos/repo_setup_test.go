package repos

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type setupScreenClient struct {
	setupPRCalls   int
	setupPRErr     error
	setupPRInclude []string
	setupPRResult  *pb.OpenSetupPRResponse
	writes         []*pb.UpdateRepoRequest
	reads          int
	fields         []*pb.RepoSetupField
	updateErr      error
}

func (*setupScreenClient) ListRepos(context.Context) ([]*pb.Repo, error) {
	return []*pb.Repo{{Id: "r"}}, nil
}

func (c *setupScreenClient) GetRepoSetup(context.Context, string) (*pb.GetRepoSetupResponse, error) {
	c.reads++
	return &pb.GetRepoSetupResponse{Fields: c.fields}, nil
}
func (c *setupScreenClient) ListSetupChecks(context.Context, *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error) {
	return &pb.ListSetupChecksResponse{}, nil
}
func (c *setupScreenClient) UpdateRepo(_ context.Context, r *pb.UpdateRepoRequest) (*pb.Repo, error) {
	c.writes = append(c.writes, r)
	if c.updateErr != nil {
		return nil, c.updateErr
	}
	return &pb.Repo{Id: r.Id, CanAutoRepair: r.GetCanAutoRepair()}, nil
}
func setupKey(s string) tea.KeyPressMsg {
	if s == "enter" {
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	}
	if s == "esc" {
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	}
	if s == "tab" {
		return tea.KeyPressMsg{Code: tea.KeyTab}
	}
	return tea.KeyPressMsg{Code: []rune(s)[0], Text: s}
}
func setupStep(m RepoSetupModel, msg tea.Msg) (RepoSetupModel, tea.Cmd) {
	switch fixture := msg.(type) {
	case setupFieldsMsg:
		if fixture.generation == nil {
			fixture.generation = m.generation
		}
		msg = fixture
	case setupChecksMsg:
		if fixture.generation == nil {
			fixture.generation = m.generation
		}
		msg = fixture
	}
	n, c := m.Update(msg)
	return n.(RepoSetupModel), c
}
func TestRepoSetup_RepoSettings_AC271501_AcceptAndSkipWriteNothing(t *testing.T) {
	for _, key := range []string{"enter", "esc"} {
		t.Run(key, func(t *testing.T) {
			c := &setupScreenClient{fields: []*pb.RepoSetupField{{Key: "can_auto_repair", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}, {Key: "is_trusted", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}
			m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
			m, _ = setupStep(m, setupFieldsMsg{fields: c.fields})
			m, _ = setupStep(m, setupChecksMsg{})
			if key == "esc" {
				m, _ = setupStep(m, setupKey("tab"))
			}
			m, _ = setupStep(m, setupKey(key))
			if !m.Done() || len(c.writes) != 0 {
				t.Fatal("accept/skip must finish without writes")
			}
			for _, queued := range []tea.Msg{setupKey("enter"), setupKey("tab"), setupKey("enter"), setupKey("t"), setupKey("y"), tea.PasteMsg{Content: "replacement"}} {
				var cmd tea.Cmd
				m, cmd = setupStep(m, queued)
				if cmd != nil {
					cmd()
					t.Fatalf("completed setup accepted queued input %T: writes=%d reads=%d", queued, len(c.writes), c.reads)
				}
				if !m.Done() || m.TextEntryActive() || m.trustConfirm || len(c.writes) != 0 || c.reads != 0 {
					t.Fatal("completed setup accepted an edit", c.writes)
				}
			}
		})
	}
}
func TestRepoSetup_RepoSettings_AC271502_EditRefetches(t *testing.T) {
	c := &setupScreenClient{fields: []*pb.RepoSetupField{{Key: "can_auto_repair", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}
	m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
	m, _ = setupStep(m, setupFieldsMsg{fields: c.fields})
	m, _ = setupStep(m, setupKey("tab"))
	_, cmd := setupStep(m, setupKey("enter"))
	msg := cmd()
	m, cmd = setupStep(m, msg)
	if len(c.writes) != 1 || !c.writes[0].GetCanAutoRepair() || c.writes[0].CanAutoMerge != nil {
		t.Fatal("wrong update", c.writes)
	}
	if cmd == nil {
		t.Fatal("missing re-fetch")
	}

	c.fields = []*pb.RepoSetupField{{Key: "can_auto_repair", Value: "daemon enabled", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}
	for _, fetch := range cmd().(tea.BatchMsg) {
		m, _ = setupStep(m, fetch())
	}
	if c.reads != 1 || !strings.Contains(m.View().Content, "daemon enabled") {
		t.Fatal("daemon projection was not re-read")
	}
}
func TestRepoSetup_RepoSettings_AC271503_OnlyFlaggedQuestions(t *testing.T) {
	m := NewRepoSetupModel(&setupScreenClient{}, context.Background(), &pb.Repo{Id: "r"})
	m.SetSize(80, 24)
	m, _ = setupStep(m, setupFieldsMsg{})
	m, _ = setupStep(m, setupChecksMsg{checks: []*pb.SetupCheck{{Title: "Ask trust", IsAnswerRequired: true, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_RECOMMENDED, Recommendation: "Trust this repo?"}, {Title: "Do not ask", Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING}}})
	v := m.View().Content
	if !strings.Contains(v, "Ask trust") || strings.Contains(v, "Do not ask") {
		t.Fatal(v)
	}
}

func TestRepoSetupScriptTrustAndReadOnly(t *testing.T) {
	for _, key := range []string{"setup_script", "serve_script", "is_trusted", "command_test"} {
		t.Run(key, func(t *testing.T) {
			source := pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS
			if key == "command_test" {
				source = pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG
			}
			c := &setupScreenClient{}
			m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
			m.SetSize(80, 24)
			m, _ = setupStep(m, setupFieldsMsg{fields: []*pb.RepoSetupField{{Key: key, Value: "old", Source: source}}})
			m, _ = setupStep(m, setupKey("tab"))
			m, _ = setupStep(m, setupKey("enter"))
			if len(c.writes) != 0 {
				t.Fatal("edit wrote before input/confirmation")
			}
			switch key {
			case "is_trusted":
				if !m.trustConfirm {
					t.Fatal("trust not confirmed")
				}
				m, _ = setupStep(m, setupKey("n"))
				if len(c.writes) != 0 {
					t.Fatal("cancel wrote")
				}
				m, _ = setupStep(m, setupKey("t"))
				_, cmd := setupStep(m, setupKey("y"))
				cmd()
				if len(c.writes) != 1 || !c.writes[0].GetIsTrusted() {
					t.Fatal("missing confirmed trust write")
				}
			case "command_test":
				if m.TextEntryActive() || len(c.writes) != 0 || !strings.Contains(m.View().Content, "boss init") {
					t.Fatal("read-only row editable")
				}
			default:
				if !m.TextEntryActive() {
					t.Fatal("script input inactive")
				}
				m.input.SetValue("")
				_, cmd := setupStep(m, setupKey("enter"))
				cmd()
				r := c.writes[0]
				if key == "setup_script" && r.SetupScript == nil || key == "serve_script" && r.ServeScript == nil {
					t.Fatal("script clear not sent")
				}
			}
		})
	}
}
func TestRepoSetupScriptPaste(t *testing.T) {
	for _, field := range []string{"setup_script", "serve_script"} {
		for _, finish := range []string{"enter", "esc"} {
			t.Run(field+"/"+finish, func(t *testing.T) {
				c := &setupScreenClient{}
				m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
				m.SetSize(80, 24)
				m, _ = setupStep(m, setupFieldsMsg{fields: []*pb.RepoSetupField{{Key: field, Value: "old command", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}})
				m, _ = setupStep(m, setupKey("tab"))
				m, _ = setupStep(m, setupKey("enter"))
				m, _ = setupStep(m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
				m, _ = setupStep(m, tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
				if m.input.Value() != "" {
					t.Fatal("previous script was not cleared")
				}
				const replacement = "pnpm run setup --filter app"
				m, _ = setupStep(m, tea.PasteMsg{Content: replacement})
				m, cmd := setupStep(m, setupKey(finish))
				if m.TextEntryActive() {
					t.Fatal("script editor stayed active")
				}
				if finish == "esc" {
					if cmd != nil || len(c.writes) != 0 {
						t.Fatal("cancel wrote pasted script")
					}
					return
				}
				if cmd == nil {
					t.Fatal("missing script save")
				}
				cmd()
				if len(c.writes) != 1 {
					t.Fatal("expected one script update", c.writes)
				}
				r := c.writes[0]
				if field == "setup_script" && (r.GetSetupScript() != replacement || r.ServeScript != nil) || field == "serve_script" && (r.GetServeScript() != replacement || r.SetupScript != nil) {
					t.Fatal("pasted replacement was not saved to its field", r)
				}
			})
		}
	}
}

func TestRepoSetupErrorsAndDimensions(t *testing.T) {
	m := NewRepoSetupModel(&setupScreenClient{}, context.Background(), &pb.Repo{Id: "r", DisplayName: "repo"})
	m.SetSize(80, 24)
	var fields []*pb.RepoSetupField
	for key := range setupLabels {
		fields = append(fields, &pb.RepoSetupField{Key: key, Value: "value", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS})
	}
	fields = append(fields, &pb.RepoSetupField{Key: "unknown", Value: "hidden", ErrorMessage: "resolver failed", Source: pb.RepoSetupSource(99)})
	m, _ = setupStep(m, setupFieldsMsg{fields: fields})
	for _, size := range []struct{ w, h int }{{80, 24}, {120, 30}, {80, 24}} {
		m.SetSize(size.w, size.h)
		v := m.View().Content
		for _, line := range strings.Split(v, "\n") {
			if lipgloss.Width(line) > size.w {
				t.Fatalf("overflow %d: %q", lipgloss.Width(line), line)
			}
		}
		if lipgloss.Height(v) > size.h {
			t.Fatalf("height %d > %d: %s", lipgloss.Height(v), size.h, v)
		}
	}
	m.table.SetCursor(len(fields) - 1)
	m.focused = true
	m.buildTable()
	v := m.View().Content
	if !strings.Contains(v, "resolver failed") || strings.Contains(v, "hidden") || !strings.Contains(v, "unknown") {
		t.Fatal(v)
	}
	m, _ = setupStep(m, setupFieldsMsg{err: rpcerr.New(rpcerr.Unimplemented, errors.New("remote"))})
	if !m.Done() {
		t.Fatal("remote did not skip")
	}
}

func TestRepoSetupRecoverableErrorsKeepFieldsEditable(t *testing.T) {
	for _, operation := range []string{"save", "browser"} {
		t.Run(operation, func(t *testing.T) {
			c := &setupScreenClient{fields: []*pb.RepoSetupField{{Key: "can_auto_repair", Value: "false", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}
			m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
			m.SetSize(80, 24)
			m, _ = setupStep(m, setupFieldsMsg{fields: c.fields})
			m, _ = setupStep(m, setupKey("tab"))
			var cmd tea.Cmd
			if operation == "save" {
				c.updateErr = errors.New("save rejected")
				m, cmd = setupStep(m, setupKey("enter"))
			} else {
				m.SetGitHubActions(fakeGitHubActions{open: func(string) error { return errors.New("browser unavailable") }})
				m, cmd = setupStep(m, setupKey("m"))
			}
			m, _ = setupStep(m, cmd())
			v := m.View().Content
			if !strings.Contains(v, "Setting") || !strings.Contains(v, "Automatic repair") || !strings.Contains(v, "[enter] edit") || !strings.Contains(v, "false") {
				t.Fatalf("recoverable error hid editable values: %s", v)
			}
			if operation == "save" && !strings.Contains(v, "save rejected") || operation == "browser" && !strings.Contains(v, "browser unavailable") {
				t.Fatal("recoverable error was not displayed", v)
			}
			if lipgloss.Height(v)+ui.BannerOverhead > 24 {
				t.Fatal("recoverable error overflows terminal", v)
			}
			c.updateErr = nil
			m, cmd = setupStep(m, setupKey("enter"))
			if m.Done() || cmd == nil {
				t.Fatal("could not retry editing after recoverable error")
			}
			m, cmd = setupStep(m, cmd())
			for _, fetch := range cmd().(tea.BatchMsg) {
				m, _ = setupStep(m, fetch())
			}
			if m.err != nil || m.Done() || m.Saving() {
				t.Fatal("retry did not restore a usable setup screen")
			}
		})
	}
}

func (c *setupScreenClient) OpenSetupPR(_ context.Context, _ string, include []string) (*pb.OpenSetupPRResponse, error) {
	c.setupPRCalls++
	c.setupPRInclude = include
	if c.setupPRResult != nil {
		return c.setupPRResult, c.setupPRErr
	}
	return &pb.OpenSetupPRResponse{Outcome: pb.SetupPROutcome_SETUP_PR_OUTCOME_CREATED, PrUrl: "https://github.com/acme/widgets/pull/42"}, c.setupPRErr
}
func TestSetupPR_RepoSettings_AC271801(t *testing.T) {
	for _, key := range []string{"y", "n", "esc"} {
		t.Run(key, func(t *testing.T) {
			c := &setupScreenClient{}
			m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
			m.loaded = true
			m.hasProjection = true
			m.SetSize(100, 35)
			m, _ = setupStep(m, setupKey("p"))
			if !strings.Contains(m.View().Content, "bossanova/setup") {
				t.Fatal("confirmation missing")
			}
			m, cmd := setupStep(m, setupKey(key))
			if key == "y" {
				if cmd == nil {
					t.Fatal("no action")
				}
				m, _ = setupStep(m, cmd())
				if c.setupPRCalls != 1 || !strings.Contains(m.View().Content, "https://github.com/acme/widgets/pull/42") {
					t.Fatal("missing outcome")
				}
			} else if cmd != nil || c.setupPRCalls != 0 {
				t.Fatal("decline wrote")
			}
		})
	}
}

func TestSetupPRConfigOnly_RepoSettings_AC268401(t *testing.T) {
	c := &setupScreenClient{setupPRInclude: []string{"sentinel"}}
	m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
	m.loaded = true
	m.hasProjection = true
	m.SetSize(100, 35)
	m, _ = setupStep(m, setupKey("p"))
	m, cmd := setupStep(m, setupKey("y"))
	if cmd == nil {
		t.Fatal("no action")
	}
	m, _ = setupStep(m, cmd())
	if c.setupPRCalls != 1 || c.setupPRInclude != nil {
		t.Fatalf("calls=%d include=%v", c.setupPRCalls, c.setupPRInclude)
	}
	if !strings.Contains(m.View().Content, "https://github.com/acme/widgets/pull/42") {
		t.Fatal("missing outcome")
	}
}

func TestSetupPRNeedsIncludes_RepoSettings_AC268402(t *testing.T) {
	c := &setupScreenClient{setupPRResult: &pb.OpenSetupPRResponse{Outcome: pb.SetupPROutcome_SETUP_PR_OUTCOME_NEEDS_INCLUDES, BranchName: "bossanova/setup", CarriedPaths: []string{"scripts/serve.sh"}}}
	m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
	m.loaded = true
	m.hasProjection = true
	m.SetSize(100, 35)
	m, _ = setupStep(m, setupKey("p"))
	m, cmd := setupStep(m, setupKey("y"))
	if cmd == nil {
		t.Fatal("no action")
	}
	m, _ = setupStep(m, cmd())
	if c.setupPRCalls != 1 || !strings.Contains(m.View().Content, "scripts/serve.sh") {
		t.Fatalf("calls=%d view=%s", c.setupPRCalls, m.View().Content)
	}
	if status := setupPRStatus(c.setupPRResult); status == setupPRStatus(&pb.OpenSetupPRResponse{Outcome: pb.SetupPROutcome(99)}) {
		t.Fatalf("needs-includes fell into the unknown-outcome status: %q", status)
	}
}
