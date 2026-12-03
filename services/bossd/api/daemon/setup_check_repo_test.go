package server

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/proto"
)

func repoCheckResolverFields() []domain.RepoSetupField {
	return append(stubSkillConfigFields(),
		domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerReadiness, Value: "ready", Source: domain.RepoSetupSourceSkillsConfig},
		domain.RepoSetupField{Key: domain.RepoSetupKeyMergePolicy, Value: "rules", Source: domain.RepoSetupSourceSkillsConfig})
}

func TestListSetupChecksRepo_BossInit_AC272301(t *testing.T) {
	srv, repos, _ := newSetupCheckTestServer(t, t.TempDir())
	fields := repoCheckResolverFields()
	resolver := &stubRepoSetupResolver{fields: fields}
	srv.repoSetup = resolver
	request := connect.NewRequest(&pb.ListSetupChecksRequest{RepoId: "repo-1"})
	check := func(id string, want pb.SetupCheckStatus) *pb.SetupCheck {
		t.Helper()
		resp, err := srv.ListSetupChecks(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		c := findProtoCheck(t, resp.Msg.Checks, id)
		if c.Status != want {
			t.Errorf("%s status=%v want %v; %s", id, c.Status, want, c.Evidence)
		}
		return c
	}
	recommended := pb.SetupCheckStatus_SETUP_CHECK_STATUS_RECOMMENDED
	ok := pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK
	for _, id := range []string{"repo-trusted", "setup-script", "serve-script"} {
		c := check(id, recommended)
		if !strings.Contains(c.GetFix().GetCommand()+c.GetFix().GetAgentTask(), "repo-1") {
			t.Errorf("fix lacks repo ID: %v", c)
		}
	}
	repo := repos.repos[0]
	setup, serve := "pnpm install", "pnpm dev"
	repo.IsTrusted = true
	repo.SetupScript = &setup
	repo.ServeScript = &serve
	for _, id := range []string{"repo-trusted", "setup-script", "serve-script", "merge-policy"} {
		check(id, ok)
	}
	for _, policy := range []string{"default", "brake"} {
		resolver.fields[len(fields)-1].Value = policy
		repo.CanAutoMerge = true
		c := check("merge-policy", recommended)
		if policy == "brake" && !strings.Contains(c.GetFix().GetAgentTask(), "**") {
			t.Errorf("brake fix=%v", c.Fix)
		}
	}
	if len(resolver.lastReqs) == 0 || resolver.lastReqs[0].Dir != repo.LocalPath {
		t.Errorf("resolver requests=%v", resolver.lastReqs)
	}
}

func TestListSetupChecksRepoSources_BossInit_AC272302_BossInit_AC272304_BossInit_AC272305(t *testing.T) {
	srv, _, crons := newSetupCheckTestServer(t, t.TempDir())
	srv.repoSetup = &stubRepoSetupResolver{fields: repoCheckResolverFields()}
	crons.rows = []*domain.CronJob{
		{ID: "p", Name: "plan", Prompt: "/boss-plan", IsEnabled: true},
		{ID: "b", Name: "build", Prompt: "$boss-build headless", IsEnabled: true},
		{ID: "v", Name: "local proof", Prompt: "verify changes", GateCommand: `node "/skills/boss-verify/toolbox/cron-gates/boss-verify.mjs"`, IsEnabled: true},
		{ID: "r", Name: "disabled-retro", Prompt: "/boss-retro", IsEnabled: false},
	}
	request := connect.NewRequest(&pb.ListSetupChecksRequest{RepoId: "repo-1"})
	resp, err := srv.ListSetupChecks(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"cron-plan", "cron-build", "cron-verify", "command-build", "command-test", "tracker-chosen", "tracker-team"} {
		c := findProtoCheck(t, resp.Msg.Checks, id)
		if c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK {
			t.Errorf("%s: %v", id, c)
		}
	}
	if c := findProtoCheck(t, resp.Msg.Checks, "cron-retro"); c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_RECOMMENDED || !strings.Contains(c.Evidence, "disabled-retro") {
		t.Errorf("retro=%v", c)
	}
	srv.repoSetup = &stubRepoSetupResolver{fields: domain.SkillConfigSetupErrorFields("node unavailable")}
	resp, err = srv.ListSetupChecks(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"command-build", "command-test", "command-lint", "tracker-chosen", "tracker-team", "merge-policy"} {
		c := findProtoCheck(t, resp.Msg.Checks, id)
		if c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED || !strings.Contains(c.Evidence, "node unavailable") {
			t.Errorf("resolver failure %s=%v", id, c)
		}
	}
	if c := findProtoCheck(t, resp.Msg.Checks, "cron-plan"); c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK {
		t.Errorf("resolver blocked cron: %v", c)
	}
	srv.repoSetup = &stubRepoSetupResolver{fields: repoCheckResolverFields()}
	srv.cronJobs = &repoFactoryListErrStore{cronJobStore: crons, err: errors.New("cron read failed")}
	resp, err = srv.ListSetupChecks(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range resp.Msg.Checks {
		if strings.HasPrefix(c.Id, "cron-") && (c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED || !strings.Contains(c.Evidence, "cron read failed")) {
			t.Errorf("cron failure=%v", c)
		}
	}
	if c := findProtoCheck(t, resp.Msg.Checks, "command-build"); c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK {
		t.Errorf("cron blocked command: %v", c)
	}
	resp, err = srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range resp.Msg.Checks {
		if c.Id == "repo-registered" || c.Area == pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE {
			continue
		}
		if c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED || !strings.Contains(c.GetFix().GetCommand(), "boss init --register") {
			t.Errorf("unregistered=%v", c)
		}
	}
}

func TestListSetupChecksRepoReadOnly_BossInit_AC272306(t *testing.T) {
	srv, repos, crons := newSetupCheckTestServer(t, t.TempDir())
	srv.repoSetup = &stubRepoSetupResolver{fields: repoCheckResolverFields()}
	before, err := json.Marshal([]any{repos.repos, crons.rows})
	if err != nil {
		t.Fatal(err)
	}
	req := connect.NewRequest(&pb.ListSetupChecksRequest{RepoId: "repo-1"})
	first, err := srv.ListSetupChecks(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := srv.ListSetupChecks(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Msg.Checks) != len(second.Msg.Checks) {
		t.Fatal("checks length changed")
	}
	for i, c := range first.Msg.Checks {
		if !proto.Equal(c, second.Msg.Checks[i]) {
			t.Errorf("check %s changed", c.Id)
		}
	}
	after, err := json.Marshal([]any{repos.repos, crons.rows})
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("rows changed: before=%s after=%s", before, after)
	}
}
