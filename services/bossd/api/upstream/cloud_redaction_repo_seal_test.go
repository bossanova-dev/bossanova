package upstream

import (
	"bytes"
	"context"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

const (
	sealedSetupScript = "make secret-setup"
	sealedServeScript = "make secret-serve"
	sealedLocalPath   = "/Users/someone/code/a"
	sealedWorktreeDir = "/Users/someone/worktrees"
	sealedSetupError  = "skills config at /Users/someone/code/a is invalid"
)

type repoSetupFakeHandler struct {
	*fakeCommandHandler
	setup *pb.GetRepoSetupResponse
}

func (h *repoSetupFakeHandler) GetRepoSetup(context.Context, string) (*pb.GetRepoSetupResponse, error) {
	return proto.CloneOf(h.setup), nil
}

func sealedRepoFixture(id string) *pb.Repo {
	return &pb.Repo{
		Id:              id,
		DisplayName:     "repo-" + id,
		OriginUrl:       "https://github.com/acme/" + id,
		LocalPath:       sealedLocalPath,
		WorktreeBaseDir: sealedWorktreeDir,
		SetupScript:     proto.String(sealedSetupScript),
		ServeScript:     proto.String(sealedServeScript),
		SentryOrg:       "acme-org",
	}
}

func wantSealedRepoBody(t *testing.T, label string, repo *pb.Repo) {
	t.Helper()
	if repo.GetSetupScript() != "" || repo.GetServeScript() != "" || repo.GetLocalPath() != "" || repo.GetWorktreeBaseDir() != "" {
		t.Fatalf("%s: body fields left bossd in plaintext: %v", label, repo)
	}
	if repo.GetDisplayName() != "repo-"+repo.GetId() || repo.GetOriginUrl() == "" || repo.GetSentryOrg() != "acme-org" {
		t.Fatalf("%s: header fields altered: %v", label, repo)
	}
	body := repo.GetSealedBody()
	if body.GetSealedType() != "bossanova.v1.Repo" || body.GetKeyRef().GetScopeId() != "org-a" {
		t.Fatalf("%s: sealed_body = %v, want an org-a bossanova.v1.Repo body", label, body)
	}
	opened, err := envelope.Open(repo, repoIdentityFields, cloudBodySealer{key: sealKeyA})
	if err != nil {
		t.Fatalf("%s: open: %v", label, err)
	}
	if opened.GetSetupScript() != sealedSetupScript || opened.GetServeScript() != sealedServeScript || opened.GetLocalPath() != sealedLocalPath || opened.GetWorktreeBaseDir() != sealedWorktreeDir {
		t.Fatalf("%s: opened body = %v", label, opened)
	}
}

func signedUpdateRepo(t *testing.T, c *StreamClient, now time.Time) *pb.OrchestratorCommand {
	t.Helper()
	ownerPub, ownerKey := viewerCommandTestKeyPair(0x72)
	c.daemonID = "daemon"
	c.deviceRoster = stubEnrolledRoster{hasOther: true}
	c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
		"owner": {ViewerDeviceID: "owner", SigningPublicKey: ownerPub},
	}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
	cmd := &pb.OrchestratorCommand{CommandId: "cmd-update-repo", Cmd: &pb.OrchestratorCommand_UpdateRepo{UpdateRepo: &pb.UpdateRepoCommand{RepoId: "a"}}}
	signed := proto.CloneOf(cmd)
	signed.CommandId = ""
	return signTestViewerCommand(t, ownerKey, "daemon", "owner", bytes.Repeat([]byte{0x22}, streamseal.ViewerCommandNonceSize), now, signed, cmd)
}

func TestRepoScriptsAreSealed(t *testing.T) {
	c, handler, _ := sealingClient()
	c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
	handler.listReposResult = &pb.ListReposResponse{Repos: []*pb.Repo{sealedRepoFixture("a"), sealedRepoFixture("unregistered")}}
	handler.repoSettings = &pb.GetRepoSettingsResponse{Settings: &pb.RepoSettings{
		Id: "a", DisplayName: "repo-a", SentryOrg: "acme-org", HasLinearKey: true,
		SetupScript: proto.String(sealedSetupScript), ServeScript: proto.String(sealedServeScript),
		MarkColor: "pink", MarkIcon: "key",
	}}
	handler.updatedRepo = &pb.UpdateRepoResponse{Repo: sealedRepoFixture("a")}
	c.commandHandler = &repoSetupFakeHandler{fakeCommandHandler: handler, setup: &pb.GetRepoSetupResponse{Fields: []*pb.RepoSetupField{
		{Key: "setup_script", Value: sealedSetupScript, Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{Key: "tracker", ErrorMessage: sealedSetupError, Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
	}}}
	update := signedUpdateRepo(t, c, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC))

	t.Run("list_repos", func(t *testing.T) {
		res := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "cmd-list", Cmd: &pb.OrchestratorCommand_ListRepos{ListRepos: &pb.ListReposCommand{}}})
		repos := res.GetListRepos().GetRepos()
		if !res.GetOk() || len(repos) != 2 {
			t.Fatalf("list_repos = %v", res)
		}
		wantSealedRepoBody(t, "list_repos[a]", repos[0])
		unscoped := repos[1]
		if unscoped.GetSealedBody() != nil || unscoped.GetSetupScript() != "" || unscoped.GetLocalPath() != "" || unscoped.GetDisplayName() != "repo-unregistered" {
			t.Fatalf("a repository with no content scope must keep headers and blank its body: %v", unscoped)
		}
	})

	t.Run("get_repo", func(t *testing.T) {
		res := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "cmd-get", Cmd: &pb.OrchestratorCommand_GetRepo{GetRepo: &pb.GetRepoCommand{RepoId: "a"}}})
		settings := res.GetGetRepo().GetSettings()
		if !res.GetOk() || settings.SetupScript != nil || settings.ServeScript != nil {
			t.Fatalf("get_repo scripts left bossd in plaintext: %v", res)
		}
		if settings.GetMarkColor() != "" || settings.GetMarkIcon() != "" {
			t.Fatalf("get_repo mark left bossd in plaintext: %v", settings)
		}
		if settings.GetDisplayName() != "repo-a" || !settings.GetHasLinearKey() || settings.GetSealedBody().GetSealedType() != "bossanova.v1.Repo" {
			t.Fatalf("get_repo settings = %v, want headers kept and a body sealed as Repo", settings)
		}
		opened := proto.CloneOf(settings)
		if err := envelope.OpenAs(opened, (&pb.Repo{}).ProtoReflect().Type(), repoIdentityFields, cloudBodySealer{key: sealKeyA}); err != nil {
			t.Fatalf("open get_repo settings as Repo: %v", err)
		}
		if opened.GetMarkColor() != "pink" || opened.GetMarkIcon() != "key" {
			t.Fatalf("opened settings mark = %q/%q, want pink/key", opened.GetMarkColor(), opened.GetMarkIcon())
		}
		if opened.GetSetupScript() != sealedSetupScript || opened.GetServeScript() != sealedServeScript || opened.GetSealedBody() != nil {
			t.Fatalf("opened settings = %v", opened)
		}
	})

	t.Run("update_repo", func(t *testing.T) {
		res := dispatchResult(t, c, update)
		if !res.GetOk() {
			t.Fatalf("update_repo = %v", res)
		}
		repo := res.GetUpdateRepo().GetRepo()
		if repo.GetSetupScript() != "" || repo.GetServeScript() != "" || repo.GetSealedBody().GetSealedType() != "bossanova.v1.Repo" {
			t.Fatalf("update_repo scripts left bossd in plaintext: %v", repo)
		}
		relayed := &pb.RepoSettings{Id: repo.GetId(), DisplayName: repo.GetDisplayName(), SealedBody: repo.GetSealedBody()}
		if err := envelope.OpenAs(relayed, (&pb.Repo{}).ProtoReflect().Type(), repoIdentityFields, cloudBodySealer{key: sealKeyA}); err != nil {
			t.Fatalf("open relayed update_repo body as Repo: %v", err)
		}
		if relayed.GetSetupScript() != sealedSetupScript || relayed.GetServeScript() != sealedServeScript {
			t.Fatalf("relayed settings opened to %v", relayed)
		}
	})

	t.Run("get_repo_setup", func(t *testing.T) {
		res := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "cmd-setup", Cmd: &pb.OrchestratorCommand_GetRepoSetup{GetRepoSetup: &pb.GetRepoSetupCommand{RepoId: "a"}}})
		fields := res.GetGetRepoSetup().GetFields()
		if !res.GetOk() || len(fields) != 2 {
			t.Fatalf("get_repo_setup = %v", res)
		}
		want := map[string][2]string{"setup_script": {sealedSetupScript, ""}, "tracker": {"", sealedSetupError}}
		for _, field := range fields {
			if field.GetValue() != "" || field.GetErrorMessage() != "" || field.GetSource() == pb.RepoSetupSource_REPO_SETUP_SOURCE_UNSPECIFIED {
				t.Fatalf("setup field %q left bossd in plaintext or lost its source: %v", field.GetKey(), field)
			}
			opened, err := envelope.Open(field, repoSetupFieldIdentityFields, cloudBodySealer{key: sealKeyA})
			if err != nil {
				t.Fatalf("open setup field %q: %v", field.GetKey(), err)
			}
			if got := [2]string{opened.GetValue(), opened.GetErrorMessage()}; got != want[field.GetKey()] {
				t.Fatalf("opened setup field %q = %v, want %v", field.GetKey(), got, want[field.GetKey()])
			}
		}
	})
}
