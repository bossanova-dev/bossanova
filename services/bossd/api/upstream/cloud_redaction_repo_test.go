package upstream

import (
	"bytes"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

func TestRepoEgressDropsAPIKeys(t *testing.T) {
	const (
		linearSecret = "lin_api_secret_do_not_egress"
		sentrySecret = "sntrys_secret_do_not_egress"
		setupScript  = "make setup"
		serveScript  = "make serve"
	)

	makeRepo := func(id, name, linearKey, sentryKey string, hasLinear, hasSentry bool) *pb.Repo {
		return &pb.Repo{
			Id:              id,
			DisplayName:     name,
			OriginUrl:       "https://github.com/acme/" + name,
			SentryOrg:       "acme-org",
			SetupScript:     proto.String(setupScript),
			ServeScript:     proto.String(serveScript),
			LinearApiKey:    linearKey,
			SentryApiKey:    sentryKey,
			HasLinearApiKey: hasLinear,
			HasSentryApiKey: hasSentry,
		}
	}

	assertRedactedRepo := func(t *testing.T, label string, got *pb.Repo, wantID, wantName string, wantLinear, wantSentry bool) {
		t.Helper()
		if got == nil {
			t.Fatalf("%s: repo is nil", label)
		}
		if got.GetLinearApiKey() != "" || got.GetSentryApiKey() != "" {
			t.Fatalf("%s: raw API keys leaked at egress: linear=%q sentry=%q", label, got.GetLinearApiKey(), got.GetSentryApiKey())
		}
		if got.GetHasLinearApiKey() != wantLinear || got.GetHasSentryApiKey() != wantSentry {
			t.Fatalf("%s: presence flags = (linear=%v, sentry=%v), want (%v, %v)", label, got.GetHasLinearApiKey(), got.GetHasSentryApiKey(), wantLinear, wantSentry)
		}
		if got.GetId() != wantID || got.GetDisplayName() != wantName || got.GetSentryOrg() != "acme-org" {
			t.Fatalf("%s: non-key fields altered: id=%q name=%q sentry_org=%q", label, got.GetId(), got.GetDisplayName(), got.GetSentryOrg())
		}
	}

	assertNoSecretBytes := func(t *testing.T, label string, msg proto.Message) {
		t.Helper()
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatalf("%s: marshal: %v", label, err)
		}
		for _, secret := range []string{linearSecret, sentrySecret} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("%s: serialized egress bytes contain raw secret %q", label, secret)
			}
		}
	}

	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	ownerPub, ownerKey := viewerCommandTestKeyPair(0x71)

	modes := []struct {
		name               string
		policy             CloudControlPolicy
		encryptionRequired bool
	}{
		{
			name:               "encryption_required",
			policy:             switchOnPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}}),
			encryptionRequired: true,
		},
		{
			name:               "encryption_off_full",
			policy:             switchOffPolicy(fixedCloudControl("full")),
			encryptionRequired: false,
		},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			c, handler, _ := sealingClient()
			c.daemonID = "daemon"
			c.cloudControl = mode.policy
			c.deviceRoster = stubEnrolledRoster{hasOther: true}
			c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
				"owner": {ViewerDeviceID: "owner", SigningPublicKey: ownerPub},
			}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))

			handler.listReposResult = &pb.ListReposResponse{
				Repos: []*pb.Repo{
					makeRepo("r-both", "both", linearSecret, sentrySecret, false, false),
					makeRepo("r-linear", "linear-only", linearSecret, "", false, false),
					makeRepo("r-sentry", "sentry-only", "", sentrySecret, false, false),
					makeRepo("r-none", "neither", "", "", false, false),
					makeRepo("r-preset", "preset-flags", "", "", true, true),
				},
			}
			handler.repoSettings = &pb.GetRepoSettingsResponse{
				Settings: &pb.RepoSettings{
					Id:           "a",
					DisplayName:  "repo-a",
					SentryOrg:    "acme-org",
					SetupScript:  proto.String(setupScript),
					ServeScript:  proto.String(serveScript),
					HasLinearKey: true,
					HasSentryKey: true,
				},
			}
			handler.updatedRepo = &pb.UpdateRepoResponse{
				Repo: makeRepo("a", "repo-a", linearSecret, sentrySecret, false, false),
			}

			listRes := dispatchResult(t, c, &pb.OrchestratorCommand{
				CommandId: "cmd-list-repos",
				Cmd:       &pb.OrchestratorCommand_ListRepos{ListRepos: &pb.ListReposCommand{}},
			})
			if !listRes.GetOk() {
				t.Fatalf("list_repos failed: %v", listRes)
			}
			assertNoSecretBytes(t, "list_repos", listRes)
			repos := listRes.GetListRepos().GetRepos()
			if len(repos) != 5 {
				t.Fatalf("list_repos returned %d repos, want 5", len(repos))
			}
			assertRedactedRepo(t, "list_repos[both]", repos[0], "r-both", "both", true, true)
			assertRedactedRepo(t, "list_repos[linear]", repos[1], "r-linear", "linear-only", true, false)
			assertRedactedRepo(t, "list_repos[sentry]", repos[2], "r-sentry", "sentry-only", false, true)
			assertRedactedRepo(t, "list_repos[neither]", repos[3], "r-none", "neither", false, false)
			assertRedactedRepo(t, "list_repos[preset]", repos[4], "r-preset", "preset-flags", true, true)

			getRes := dispatchResult(t, c, &pb.OrchestratorCommand{
				CommandId: "cmd-get-repo",
				Cmd:       &pb.OrchestratorCommand_GetRepo{GetRepo: &pb.GetRepoCommand{RepoId: "a"}},
			})
			if !getRes.GetOk() {
				t.Fatalf("get_repo failed: %v", getRes)
			}
			assertNoSecretBytes(t, "get_repo", getRes)
			settings := getRes.GetGetRepo().GetSettings()
			if settings.GetId() != "a" || !settings.GetHasLinearKey() || !settings.GetHasSentryKey() {
				t.Fatalf("get_repo settings altered: %v", settings)
			}

			updateCmd := &pb.OrchestratorCommand{
				CommandId: "cmd-update-repo",
				Cmd:       &pb.OrchestratorCommand_UpdateRepo{UpdateRepo: &pb.UpdateRepoCommand{RepoId: "a"}},
			}
			if mode.encryptionRequired {
				signed := proto.CloneOf(updateCmd)
				signed.CommandId = ""
				updateCmd = signTestViewerCommand(t, ownerKey, "daemon", "owner", bytes.Repeat([]byte{0x21}, streamseal.ViewerCommandNonceSize), now, signed, updateCmd)
			}
			updateRes := dispatchResult(t, c, updateCmd)
			if !updateRes.GetOk() {
				t.Fatalf("update_repo failed: %v", updateRes)
			}
			assertNoSecretBytes(t, "update_repo", updateRes)
			assertRedactedRepo(t, "update_repo", updateRes.GetUpdateRepo().GetRepo(), "a", "repo-a", true, true)

			bare := &pb.ListReposResponse{
				Repos: []*pb.Repo{
					makeRepo("b-both", "both", linearSecret, sentrySecret, false, false),
					makeRepo("b-linear", "linear-only", linearSecret, "", false, false),
					makeRepo("b-sentry", "sentry-only", "", sentrySecret, false, false),
					makeRepo("b-none", "neither", "", "", false, false),
					makeRepo("b-preset", "preset-flags", "", "", true, true),
				},
			}
			c.newCloudRedactor().redactForCloud(t.Context(), bare)
			assertNoSecretBytes(t, "bare ListReposResponse", bare)
			assertRedactedRepo(t, "bare[both]", bare.GetRepos()[0], "b-both", "both", true, true)
			assertRedactedRepo(t, "bare[linear]", bare.GetRepos()[1], "b-linear", "linear-only", true, false)
			assertRedactedRepo(t, "bare[sentry]", bare.GetRepos()[2], "b-sentry", "sentry-only", false, true)
			assertRedactedRepo(t, "bare[neither]", bare.GetRepos()[3], "b-none", "neither", false, false)
			assertRedactedRepo(t, "bare[preset]", bare.GetRepos()[4], "b-preset", "preset-flags", true, true)
		})
	}

	t.Run("bare_private_mode", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.cloudControl = switchOffPolicy(fixedCloudControl("private"))
		bare := &pb.ListReposResponse{
			Repos: []*pb.Repo{
				makeRepo("p-both", "both", linearSecret, sentrySecret, false, false),
				makeRepo("p-preset", "preset-flags", "", "", true, false),
			},
		}
		c.newCloudRedactor().redactForCloud(t.Context(), bare)
		assertNoSecretBytes(t, "bare private ListReposResponse", bare)
		assertRedactedRepo(t, "bare private[both]", bare.GetRepos()[0], "p-both", "both", true, true)
		assertRedactedRepo(t, "bare private[preset]", bare.GetRepos()[1], "p-preset", "preset-flags", true, false)
	})
}

func TestRepoEgressDropsAPIKeys_TerminalEncryption_AC299701(t *testing.T) {
	TestRepoEgressDropsAPIKeys(t)
}
