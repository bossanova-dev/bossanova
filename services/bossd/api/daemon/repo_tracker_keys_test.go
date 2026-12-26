package server

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/reposecrets"
	"github.com/recurser/bossd/internal/adapter/reposecrets/reposecretstest"
	"github.com/recurser/bossd/internal/adapter/verifybridge"
	"github.com/recurser/bossd/internal/db"
)

const namedKeyValue = "fake-named-key-value"

func setTrackerKey(name, value string) *pb.TrackerKeyUpdate {
	return &pb.TrackerKeyUpdate{Name: name, Key: &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_SET, Value: &value}}
}

func clearTrackerKey(name string) *pb.TrackerKeyUpdate {
	return &pb.TrackerKeyUpdate{Name: name, Key: &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_CLEAR}}
}

func TestUpdateRepo_TrackerKeysAreWriteOnly_Repos_AC309204(t *testing.T) {
	ctx := context.Background()
	store := db.NewRepoStore(setupServerTestDB(t), db.WithRepoSecrets(reposecretstest.NewStore(reposecretstest.NewRing())))
	var logs bytes.Buffer
	s := New(Config{Repos: store, Logger: zerolog.New(&logs)})
	id := newRepoWithLinear(t, store, "")

	updated, err := s.UpdateRepo(ctx, connect.NewRequest(&pb.UpdateRepoRequest{Id: id, TrackerKeyUpdates: []*pb.TrackerKeyUpdate{
		setTrackerKey("ISSUES_LINEAR_API_KEY", namedKeyValue), setTrackerKey("GROWS_LINEAR_API_KEY", namedKeyValue),
	}}))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if stored.TrackerKeys["ISSUES_LINEAR_API_KEY"] != namedKeyValue {
		t.Fatal("the key was not stored")
	}
	if want := []string{"GROWS_LINEAR_API_KEY", "ISSUES_LINEAR_API_KEY"}; !slices.Equal(updated.Msg.GetRepo().GetTrackerKeyNames(), want) {
		t.Fatalf("names = %v, want %v", updated.Msg.GetRepo().GetTrackerKeyNames(), want)
	}
	listed, err := s.ListRepos(ctx, connect.NewRequest(&pb.ListReposRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := s.GetRepoSettings(ctx, connect.NewRequest(&pb.GetRepoSettingsRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := projectconfig.Export(projectconfig.ExportInput{Repo: listed.Msg.GetRepos()[0], CheckoutPath: "/tmp/r"})
	if err != nil {
		t.Fatal(err)
	}
	exported, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{"log": logs.String(), "project export": string(exported)}
	for label, msg := range map[string]proto.Message{"UpdateRepo": updated.Msg, "ListRepos": listed.Msg, "GetRepoSettings": settings.Msg} {
		data, err := protojson.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		outputs[label] = string(data)
	}
	for label, out := range outputs {
		if strings.Contains(out, namedKeyValue) {
			t.Errorf("%s carries the key's value", label)
		}
	}

	cleared, err := s.UpdateRepo(ctx, connect.NewRequest(&pb.UpdateRepoRequest{Id: id, TrackerKeyUpdates: []*pb.TrackerKeyUpdate{clearTrackerKey("GROWS_LINEAR_API_KEY")}}))
	if err != nil {
		t.Fatal(err)
	}
	if got := cleared.Msg.GetRepo().GetTrackerKeyNames(); !slices.Equal(got, []string{"ISSUES_LINEAR_API_KEY"}) {
		t.Fatalf("names after clearing one = %v", got)
	}
}

func TestUpdateRepo_RefusesBadTrackerKeyUpdates(t *testing.T) {
	ctx := context.Background()
	const pasted = "lin_api_fake_pasted"
	for _, tc := range []struct {
		name    string
		updates []*pb.TrackerKeyUpdate
	}{
		{"pasted key as name", []*pb.TrackerKeyUpdate{setTrackerKey(pasted, namedKeyValue)}},
		{"another credential", []*pb.TrackerKeyUpdate{setTrackerKey("ANTHROPIC_API_KEY", namedKeyValue)}},
		{"the default key", []*pb.TrackerKeyUpdate{clearTrackerKey("LINEAR_API_KEY")}},
		{"empty value", []*pb.TrackerKeyUpdate{setTrackerKey("ISSUES_LINEAR_API_KEY", " ")}},
		{"value with a line break", []*pb.TrackerKeyUpdate{setTrackerKey("ISSUES_LINEAR_API_KEY", namedKeyValue+"\nx")}},
		{"one name twice", []*pb.TrackerKeyUpdate{setTrackerKey("ISSUES_LINEAR_API_KEY", namedKeyValue), clearTrackerKey("ISSUES_LINEAR_API_KEY")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := db.NewRepoStore(setupServerTestDB(t), db.WithRepoSecrets(reposecretstest.NewStore(reposecretstest.NewRing())))
			id := newRepoWithLinear(t, store, "")
			_, err := New(Config{Repos: store}).UpdateRepo(ctx, connect.NewRequest(&pb.UpdateRepoRequest{Id: id, TrackerKeyUpdates: tc.updates}))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want INVALID_ARGUMENT", err)
			}
			if strings.Contains(err.Error(), pasted) || strings.Contains(err.Error(), namedKeyValue) {
				t.Fatal("the error quotes key material")
			}
			if repo, _ := store.Get(ctx, id); len(repo.TrackerKeys) != 0 {
				t.Fatal("a refused update stored a key")
			}
		})
	}
}

func TestUpdateRepo_TrackerKeyWithoutKeyringIsFailedPrecondition(t *testing.T) {
	store := db.NewRepoStore(setupServerTestDB(t), db.WithRepoSecrets(reposecrets.NewUnavailable()))
	id := newRepoWithLinear(t, store, "")
	_, err := New(Config{Repos: store}).UpdateRepo(context.Background(), connect.NewRequest(&pb.UpdateRepoRequest{Id: id, TrackerKeyUpdates: []*pb.TrackerKeyUpdate{setTrackerKey("ISSUES_LINEAR_API_KEY", namedKeyValue)}}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "keyring") {
		t.Fatalf("err = %v, want FAILED_PRECONDITION naming the keyring", err)
	}
}

func TestApproveSessionPR_PassesTheReposTrackerKeys(t *testing.T) {
	t.Setenv("ISSUES_LINEAR_API_KEY", "ambient-issues")
	t.Setenv("OTHER_LINEAR_API_KEY", "ambient-other")
	verbs := &verifyVerbsFake{approve: verifybridge.ApproveResult{Reason: "no-standing-park"}}
	srv := newVerifyTestServer(verifyTestSession(t), &models.Repo{ID: "r1", OriginURL: "https://github.com/acme/app", TrackerKeys: map[string]string{"ISSUES_LINEAR_API_KEY": namedKeyValue}}, verbs)
	if _, err := srv.ApproveSessionPR(context.Background(), connect.NewRequest(&pb.ApproveSessionPRRequest{Id: "s1"})); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"ISSUES_LINEAR_API_KEY": namedKeyValue, "OTHER_LINEAR_API_KEY": "ambient-other"} {
		if got, ok := envValue(verbs.env, name); !ok || got != want {
			t.Errorf("%s = %q (set %v), want %q", name, got, ok, want)
		}
	}
}
