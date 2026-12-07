package repos

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRepoSetupProjectionLabelsAndSources(t *testing.T) {
	labels := []struct{ key, label string }{
		{"tracker", "Tracker"}, {"tracker_team", "Tracker team"}, {"command_build", "Build command"}, {"command_test", "Test command"}, {"command_lint", "Lint command"}, {"proof_publisher", "Proof publisher"}, {"setup_script", "Setup command"}, {"serve_script", "Serve command"}, {"stages", "Stages"}, {"merge_strategy", "Merge strategy"}, {"can_auto_merge", "Mark passing PRs ready"}, {"can_auto_merge_dependabot", "Dependabot auto-merge"}, {"can_auto_repair", "Automatic repair"}, {"is_trusted", "Trust repository"}, {"future_key", "future_key"},
	}
	for _, tc := range labels {
		t.Run(tc.key, func(t *testing.T) {
			m := NewRepoSetupModel(&setupScreenClient{}, context.Background(), &pb.Repo{Id: "r"})
			m.SetSize(80, 24)
			value, wantValue := "example", "example"
			if tc.key == "merge_strategy" {
				value, wantValue = "squash", "Squash"
			}
			m, _ = setupStep(m, setupFieldsMsg{fields: []*pb.RepoSetupField{{Key: tc.key, Value: value, Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT}}})
			v := m.View().Content
			if !strings.Contains(v, tc.label) || !strings.Contains(v, wantValue) || !strings.Contains(v, "default") {
				t.Fatal(v)
			}
		})
	}
	for _, tc := range []struct {
		source pb.RepoSetupSource
		label  string
	}{{pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT, "default"}, {pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED, "detected"}, {pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG, ".boss-skills.json"}, {pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS, "repo settings"}, {pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS, "cron jobs"}, {pb.RepoSetupSource(99), "unknown"}} {
		m := NewRepoSetupModel(&setupScreenClient{}, context.Background(), &pb.Repo{Id: "r"})
		m.SetSize(80, 24)
		m, _ = setupStep(m, setupFieldsMsg{fields: []*pb.RepoSetupField{{Key: "command_test", Value: "example", Source: tc.source}}})
		if !strings.Contains(m.View().Content, tc.label) {
			t.Fatalf("source %v absent: %s", tc.source, m.View().Content)
		}
	}
}

func TestRepoSetupPolicyUsesRepoFlagAndOpensGuide(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		m := NewRepoSetupModel(&setupScreenClient{}, context.Background(), &pb.Repo{Id: "r", CanAutoMerge: enabled})
		m.SetSize(80, 24)
		m, _ = setupStep(m, setupFieldsMsg{fields: []*pb.RepoSetupField{{Key: "can_auto_merge", Value: "opposite display value"}}})
		v := m.View().Content
		if enabled && !strings.Contains(v, "automatically") || !enabled && !strings.Contains(v, "wait for you") {
			t.Fatal(v)
		}
		var opened string
		m.SetGitHubActions(fakeGitHubActions{open: func(s string) error { opened = s; return nil }})
		_, cmd := setupStep(m, setupKey("m"))
		cmd()
		if opened != "https://docs.bossanova.dev/guides/pr-lifecycle" {
			t.Fatal(opened)
		}
	}
}

func TestRepoSetupSavingFitsAndLoadErrorsCanContinue(t *testing.T) {
	c := &setupScreenClient{}
	m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
	m.SetSize(80, 24)
	var fields []*pb.RepoSetupField
	for i := 0; i < 14; i++ {
		fields = append(fields, &pb.RepoSetupField{Key: "command_test", Value: "example"})
	}
	m, _ = setupStep(m, setupFieldsMsg{fields: fields})
	if strings.Contains(m.View().Content, ui.CursorChevron) {
		t.Fatal("table has focus before the primary action")
	}
	m, _ = setupStep(m, setupKey("tab"))
	if !strings.Contains(m.View().Content, ui.CursorChevron) {
		t.Fatal("table focus is invisible")
	}
	m, _ = m.save(&pb.UpdateRepoRequest{Id: "r"})
	if lipgloss.Height(m.View().Content)+ui.BannerOverhead > 24 {
		t.Fatal("saving line overflows terminal")
	}
	m = NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
	m.SetSize(80, 24)
	m, _ = setupStep(m, setupFieldsMsg{err: errors.New("projection unavailable")})
	if !strings.Contains(m.View().Content, "projection unavailable") {
		t.Fatal(m.View().Content)
	}
	m, _ = setupStep(m, setupKey("enter"))
	if !m.Done() || len(c.writes) != 0 {
		t.Fatal("load error could not continue safely")
	}
}

func TestRepoSetupLongQuestionsFitAndScroll(t *testing.T) {
	m := NewRepoSetupModel(&setupScreenClient{}, context.Background(), &pb.Repo{Id: "r", DisplayName: "repo"})
	m.SetSize(80, 24)
	m, _ = setupStep(m, setupFieldsMsg{fields: []*pb.RepoSetupField{
		{Key: "is_trusted", Value: "false", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{Key: "tracker", Value: "linear", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
	}})
	m, _ = setupStep(m, setupChecksMsg{checks: []*pb.SetupCheck{
		{Id: "repo-trusted", Title: "Repository trust", IsAnswerRequired: true, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_RECOMMENDED,
			Recommendation: "Trust only repositories whose project configuration you allow to run commands and access proof secrets."},
		{Id: "tracker-labels", Title: "Tracker labels", IsAnswerRequired: true, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING,
			Recommendation: "Align configured tracker roles with the available names.",
			Fix:            &pb.SetupCheckFix{AgentTask: "Set trackerConfig.linear.labels.<role> in .boss-skills.json to the real label name with exact case, then commit and merge to main. Create any remaining missing labels with boss init --merge --tracker linear --create-labels and LINEAR_API_KEY set to the repo's key in the environment."}},
	}})
	for _, size := range []struct{ width, height int }{{80, 24}, {120, 30}, {80, 24}} {
		m.SetSize(size.width, size.height)
		for _, key := range []string{"", "pgdown", "pgdown", "pgup"} {
			if key != "" {
				m, _ = setupStep(m, setupKey(key))
			}
			v := m.View().Content
			if lipgloss.Height(v)+ui.BannerOverhead > size.height {
				t.Fatalf("questions overflow %dx%d: %s", size.width, size.height, v)
			}
			if !strings.Contains(v, "[esc] skip") || !strings.Contains(v, "looks good") {
				t.Fatalf("actions hidden: %s", v)
			}
		}
	}
	m, _ = setupStep(m, setupKey("pgdown"))
	m, _ = setupStep(m, setupKey("pgdown"))
	if !strings.Contains(m.View().Content, "environment.") {
		t.Fatalf("last question lines inaccessible: %s", m.View().Content)
	}
	m, _ = setupStep(m, setupKey("pgup"))
	m, _ = setupStep(m, setupKey("pgup"))
	if !strings.Contains(m.View().Content, "Trust only") {
		t.Fatalf("first question lines inaccessible: %s", m.View().Content)
	}
}

func TestRepoSetupAcceptanceWaitsForBothLoads(t *testing.T) {
	fields := setupFieldsMsg{fields: []*pb.RepoSetupField{{Key: "tracker", Value: "linear"}}}
	checks := setupChecksMsg{checks: []*pb.SetupCheck{{Title: "Choose tracker team", IsAnswerRequired: true, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING}}}
	for _, checksFirst := range []bool{false, true} {
		for _, skip := range []bool{false, true} {
			c := &setupScreenClient{}
			m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
			m.SetSize(80, 24)
			first, second := tea.Msg(fields), tea.Msg(checks)
			if checksFirst {
				first, second = second, first
			}
			m, _ = setupStep(m, first)
			m, cmd := setupStep(m, setupKey("enter"))
			if m.Done() || cmd != nil || !m.Loading() || strings.Contains(m.View().Content, "looks good") {
				t.Fatalf("accepted before both responses: checksFirst=%v", checksFirst)
			}
			if skip {
				m, cmd = setupStep(m, setupKey("esc"))
				if !m.Done() || cmd != nil || len(c.writes) != 0 {
					t.Fatal("explicit skip must remain available while loading")
				}
				continue
			}
			m, _ = setupStep(m, second)
			if m.Loading() || !strings.Contains(m.View().Content, checks.checks[0].GetTitle()) {
				t.Fatal("questions were not available for review", m.View().Content)
			}
			m, cmd = setupStep(m, setupKey("enter"))
			if !m.Done() || cmd != nil || len(c.writes) != 0 {
				t.Fatal("acceptance after both responses must finish without writes")
			}
		}
	}
}
