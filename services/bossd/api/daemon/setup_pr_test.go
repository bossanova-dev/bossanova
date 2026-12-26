package server

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/setuppr"
)

type captureSetupPR struct{ input setuppr.Input }

func (c *captureSetupPR) Open(_ context.Context, in setuppr.Input) (setuppr.Result, error) {
	c.input = in
	return setuppr.Result{Outcome: setuppr.Created, PRURL: "https://github.com/acme/widgets/pull/42"}, nil
}
func TestOpenSetupPRExport_BossInit_AC271803(t *testing.T) {
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	repo, err := repos.Create(t.Context(), db.CreateRepoParams{DisplayName: "widgets", LocalPath: t.TempDir(), OriginURL: "https://github.com/acme/widgets.git", DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	linear, sentry := "synthetic-linear-2718", "synthetic-sentry-2718"
	srvKeys := New(Config{Repos: repos})
	if _, err := srvKeys.UpdateRepo(t.Context(), connect.NewRequest(&pb.UpdateRepoRequest{Id: repo.ID, LinearKey: &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_SET, Value: proto.String(linear)}, SentryKey: &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_SET, Value: proto.String(sentry)}})); err != nil {
		t.Fatal(err)
	}
	repo, err = repos.Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	capture := &captureSetupPR{}
	srv := New(Config{Repos: repos, SetupPR: capture, SetupPRHost: SetupPRHost{FallbackName: "test"}})
	for _, tc := range []struct {
		id   string
		code connect.Code
	}{{"", connect.CodeInvalidArgument}, {"absent", connect.CodeNotFound}} {
		_, err := srv.OpenSetupPR(t.Context(), connect.NewRequest(&pb.OpenSetupPRRequest{RepoId: tc.id}))
		if connect.CodeOf(err) != tc.code {
			t.Fatalf("id=%q error=%v", tc.id, err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo.LocalPath, projectconfig.FileName), []byte("{\"version\":1,\"project\":\"custom\"}"), 0600); err != nil {
		t.Fatal(err)
	}
	include := []string{"scripts/setup.sh", "docs/serve.md"}
	_, err = srv.OpenSetupPR(t.Context(), connect.NewRequest(&pb.OpenSetupPRRequest{RepoId: repo.ID, IncludePaths: include}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(capture.input.IncludePaths, include) {
		t.Fatalf("include paths=%v", capture.input.IncludePaths)
	}
	slug, setup, _, _ := projectconfig.ReadCarryOver(filepath.Join(repo.LocalPath, projectconfig.FileName))
	home, _ := os.UserHomeDir()
	checkout, err := filepath.EvalSymlinks(repo.LocalPath)
	if err != nil {
		t.Fatal(err)
	}
	expected, _, err := projectconfig.Export(projectconfig.ExportInput{ExistingProject: slug, Setup: setup, Repo: repoToProto(repo), Daemon: projectconfig.DaemonIdentity{DisplayName: "test"}, CheckoutPath: checkout, HomeDir: home, Classifier: projectconfig.DefaultFactoryStages()})
	if err != nil {
		t.Fatal(err)
	}
	data, err := projectconfig.Encode(expected)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{linear, sentry} {
		if strings.Contains(string(capture.input.Project), secret) {
			t.Fatal("stored key exported")
		}
	}
	if !bytes.Equal(data, capture.input.Project) {
		t.Fatalf("export differs:\n%s\n%s", data, capture.input.Project)
	}
}
