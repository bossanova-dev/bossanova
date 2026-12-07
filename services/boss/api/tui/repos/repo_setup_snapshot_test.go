package repos

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

type setupSnapshotClient struct {
	setupScreenClient
	repos   []*pb.Repo
	listErr error
}

func (c *setupSnapshotClient) ListRepos(context.Context) ([]*pb.Repo, error) {
	return c.repos, c.listErr
}

func TestRepoSetupEditsFreshRepositorySnapshot(t *testing.T) {
	for _, key := range []string{"can_auto_merge", "can_auto_merge_dependabot", "can_auto_repair", "is_trusted"} {
		for _, current := range []bool{false, true} {
			t.Run(key+"/"+strconv.FormatBool(current), func(t *testing.T) {
				stale := &pb.Repo{Id: "r", CanAutoMerge: !current, CanAutoMergeDependabot: !current, CanAutoRepair: !current, IsTrusted: !current}
				fresh := &pb.Repo{Id: "r", CanAutoMerge: current, CanAutoMergeDependabot: current, CanAutoRepair: current, IsTrusted: current}
				c := &setupSnapshotClient{setupScreenClient: setupScreenClient{fields: []*pb.RepoSetupField{{Key: key, Value: strconv.FormatBool(current), Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}, repos: []*pb.Repo{fresh}}
				m := NewRepoSetupModel(c, context.Background(), stale)
				m.SetSize(120, 30)
				m, _ = setupStep(m, m.loadFields()())
				m, _ = setupStep(m, setupKey("tab"))
				m, cmd := setupStep(m, setupKey("enter"))
				if key == "is_trusted" && !current {
					if !m.trustConfirm || cmd != nil {
						t.Fatal("trust-on skipped confirmation")
					}
					_, cmd = setupStep(m, setupKey("y"))
				} else if m.trustConfirm {
					t.Fatal("fresh trust state was ignored")
				}
				if cmd == nil {
					t.Fatal("toggle did not produce update")
				}
				cmd()
				want := &pb.UpdateRepoRequest{Id: "r"}
				switch key {
				case "can_auto_merge":
					want.CanAutoMerge = proto.Bool(!current)
				case "can_auto_merge_dependabot":
					want.CanAutoMergeDependabot = proto.Bool(!current)
				case "can_auto_repair":
					want.CanAutoRepair = proto.Bool(!current)
				case "is_trusted":
					want.IsTrusted = proto.Bool(!current)
				}
				if len(c.writes) != 1 || !proto.Equal(c.writes[0], want) {
					t.Fatal("toggle used the stale wizard snapshot", c.writes, want)
				}
				if stale.GetCanAutoMerge() != !current {
					t.Fatal("loading mutated the wizard snapshot")
				}
			})
		}
	}
}

func TestRepoSetupMergeAndPolicyUseFreshRepositorySnapshot(t *testing.T) {
	for _, tc := range []struct{ stale, current, next string }{{"rebase", "merge", "rebase"}, {"merge", "squash", "merge"}, {"squash", "rebase", "squash"}} {
		t.Run(tc.current, func(t *testing.T) {
			c := &setupSnapshotClient{setupScreenClient: setupScreenClient{fields: []*pb.RepoSetupField{{Key: "merge_strategy", Value: tc.current, Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}, repos: []*pb.Repo{{Id: "r", MergeStrategy: tc.current}}}
			m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r", MergeStrategy: tc.stale})
			m, _ = setupStep(m, m.loadFields()())
			m, _ = setupStep(m, setupKey("tab"))
			_, cmd := setupStep(m, setupKey("enter"))
			cmd()
			if len(c.writes) != 1 || c.writes[0].GetMergeStrategy() != tc.next {
				t.Fatal("merge cycle used stale wizard snapshot", c.writes)
			}
		})
	}
	for _, enabled := range []bool{false, true} {
		c := &setupSnapshotClient{setupScreenClient: setupScreenClient{fields: []*pb.RepoSetupField{{Key: "can_auto_merge", Value: strconv.FormatBool(enabled), Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}, repos: []*pb.Repo{{Id: "r", CanAutoMerge: enabled}}}
		m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r", CanAutoMerge: !enabled})
		m.SetSize(120, 30)
		m, _ = setupStep(m, m.loadFields()())
		view := m.View().Content
		if enabled && !strings.Contains(view, "automatically") || !enabled && !strings.Contains(view, "wait for you") {
			t.Fatal("policy used stale wizard snapshot", view)
		}
	}
}

func TestRepoSetupSnapshotFailureCanContinueWithoutEdits(t *testing.T) {
	for _, listErr := range []error{nil, errors.New("refresh failed")} {
		c := &setupSnapshotClient{listErr: listErr}
		m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
		m.SetSize(100, 24)
		m, _ = setupStep(m, m.loadFields()())
		if m.err == nil || m.hasProjection {
			t.Fatal("unavailable repository snapshot was accepted")
		}
		m, cmd := setupStep(m, setupKey("enter"))
		if !m.Done() || cmd != nil || len(c.writes) != 0 {
			t.Fatal("snapshot failure could not continue safely")
		}
	}
}

func TestRepoSetupSnapshotRefetchFailureDisablesStaleEdits(t *testing.T) {
	for _, missing := range []bool{false, true} {
		c := &setupSnapshotClient{setupScreenClient: setupScreenClient{fields: []*pb.RepoSetupField{{Key: "can_auto_repair", Value: "false", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}}}, repos: []*pb.Repo{{Id: "r"}}}
		m := NewRepoSetupModel(c, context.Background(), &pb.Repo{Id: "r"})
		m.SetSize(100, 24)
		m, _ = setupStep(m, m.loadFields()())
		m, _ = setupStep(m, m.loadChecks()())
		m, _ = setupStep(m, setupKey("tab"))
		m, cmd := setupStep(m, setupKey("enter"))
		m, refetch := setupStep(m, cmd())
		if missing {
			c.repos = nil
		} else {
			c.listErr = errors.New("refresh failed")
		}
		for _, load := range refetch().(tea.BatchMsg) {
			m, _ = setupStep(m, load())
		}
		if m.err == nil || m.hasProjection || len(m.fields) != 0 {
			t.Fatal("failed refresh left stale fields editable")
		}
		for _, key := range []string{"t", "tab", "enter"} {
			var cmd tea.Cmd
			m, cmd = setupStep(m, setupKey(key))
			if cmd != nil {
				cmd()
				t.Fatal("failed refresh accepted an edit")
			}
		}
		if !m.Done() || len(c.writes) != 1 {
			t.Fatal("failed refresh did not permit safe completion", c.writes)
		}
	}
}
