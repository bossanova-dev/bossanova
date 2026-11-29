package server

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/ghlabel"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

type recordingTrackerLabelSeeder struct {
	mu          sync.Mutex
	paths       []string
	ctxHadDL    []bool
	ctxCanceled []bool
	reportFn    func(ctx context.Context, repoPath string) domain.TrackerLabelReport
	started     chan struct{}
	release     chan struct{}
}

func (r *recordingTrackerLabelSeeder) Seed(ctx context.Context, repoPath string) domain.TrackerLabelReport {
	if r.started != nil {
		select {
		case r.started <- struct{}{}:
		default:
		}
	}
	if r.release != nil {
		<-r.release
	}
	_, hasDL := ctx.Deadline()
	r.mu.Lock()
	r.paths = append(r.paths, repoPath)
	r.ctxHadDL = append(r.ctxHadDL, hasDL)
	r.ctxCanceled = append(r.ctxCanceled, ctx.Err() != nil)
	fn := r.reportFn
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, repoPath)
	}
	return domain.TrackerLabelReport{}
}

func (r *recordingTrackerLabelSeeder) snapshot() (paths []string, hadDL, canceled []bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.paths...),
		append([]bool(nil), r.ctxHadDL...),
		append([]bool(nil), r.ctxCanceled...)
}

func newTrackerLabelTestServer(t *testing.T, seeder trackerLabelSeeder, repos repoStore, logBuf *bytes.Buffer) (*Server, chan (<-chan struct{})) {
	t.Helper()
	seedWorktreeBaseSettings(t)

	logger := zerolog.Nop()
	if logBuf != nil {
		logger = zerolog.New(logBuf).Level(zerolog.DebugLevel)
	}
	if repos == nil {
		repos = &repoMgmtRepoStore{}
	}

	srv := New(Config{
		Repos:         repos,
		Worktrees:     &repoMgmtWorktree{isGitRepo: true, originURL: "git@github.com:acme/app.git"},
		TrackerLabels: seeder,
		Logger:        logger,
	})
	doneCh := make(chan (<-chan struct{}), 4)
	srv.SetTrackerLabelSeedHookForTest(func(done <-chan struct{}) {
		doneCh <- done
	})
	return srv, doneCh
}

func TestRegisterRepoSeedsTrackerLabelsAsync_Repos_AC270801(t *testing.T) {
	cases := []struct {
		name     string
		register func(t *testing.T, srv *Server) (repoID, repoPath string)
	}{
		{
			name: "RegisterRepo seeds asynchronously with repo local path",
			register: func(t *testing.T, srv *Server) (string, string) {
				t.Helper()
				dir := t.TempDir()
				reqCtx, cancel := context.WithCancel(context.Background())
				resp, err := srv.RegisterRepo(reqCtx, connect.NewRequest(&pb.RegisterRepoRequest{
					LocalPath: dir,
					IsTrusted: proto.Bool(true),
				}))
				cancel()
				if err != nil {
					t.Fatalf("RegisterRepo: %v", err)
				}
				return resp.Msg.GetRepo().GetId(), dir
			},
		},
		{
			name: "CloneAndRegisterRepo seeds asynchronously with repo local path",
			register: func(t *testing.T, srv *Server) (string, string) {
				t.Helper()
				target := filepath.Join(t.TempDir(), "cloned")
				reqCtx, cancel := context.WithCancel(context.Background())
				resp, err := srv.CloneAndRegisterRepo(reqCtx, connect.NewRequest(&pb.CloneAndRegisterRepoRequest{
					CloneUrl:  "git@github.com:acme/app.git",
					LocalPath: target,
					IsTrusted: proto.Bool(true),
				}))
				cancel()
				if err != nil {
					t.Fatalf("CloneAndRegisterRepo: %v", err)
				}
				return resp.Msg.GetRepo().GetId(), target
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			release := make(chan struct{})
			seeder := &recordingTrackerLabelSeeder{
				started: make(chan struct{}, 1),
				release: release,
				reportFn: func(context.Context, string) domain.TrackerLabelReport {
					return domain.TrackerLabelReport{
						Tracker:    "github",
						Repository: "acme/app",
						Created:    []string{"agent-build", "boss:priority-1"},
					}
				},
			}
			srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

			repoID, repoPath := tc.register(t, srv)

			select {
			case done := <-doneCh:
				select {
				case <-done:
					t.Fatal("background seed finished before release channel closed")
				default:
				}
				close(release)
				<-done
			case <-t.Context().Done():
				t.Fatal("timed out waiting for seed hook")
			}

			paths, hadDL, canceled := seeder.snapshot()
			if !reflect.DeepEqual(paths, []string{repoPath}) {
				t.Fatalf("Seed paths = %v, want [%s]", paths, repoPath)
			}
			if !reflect.DeepEqual(hadDL, []bool{true}) {
				t.Fatalf("Seed ctx had deadline = %v, want [true]", hadDL)
			}
			if !reflect.DeepEqual(canceled, []bool{false}) {
				t.Fatalf("Seed ctx canceled after RPC cancel = %v, want [false]", canceled)
			}

			entries := parseJSONLogLines(t, &logBuf)
			if len(entries) != 1 {
				t.Fatalf("log entries = %d, want 1; logs:\n%s", len(entries), logBuf.String())
			}
			if entries[0]["level"] != "info" {
				t.Errorf("log level = %v, want info", entries[0]["level"])
			}
			if entries[0]["repo_id"] != repoID {
				t.Errorf("log repo_id = %v, want %q", entries[0]["repo_id"], repoID)
			}
			if entries[0]["repository"] != "acme/app" {
				t.Errorf("log repository = %v, want acme/app", entries[0]["repository"])
			}
			created, _ := entries[0]["created"].([]any)
			if len(created) != 2 || created[0] != "agent-build" || created[1] != "boss:priority-1" {
				t.Errorf("log created = %v, want [agent-build boss:priority-1]", entries[0]["created"])
			}
		})
	}

	t.Run("re-registering when labels already exist logs debug and no mutation", func(t *testing.T) {
		var logBuf bytes.Buffer
		seeder := &recordingTrackerLabelSeeder{
			reportFn: func(context.Context, string) domain.TrackerLabelReport {
				return domain.TrackerLabelReport{
					Tracker:    "github",
					Repository: "acme/app",
				}
			},
		}
		srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

		resp, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
			LocalPath: t.TempDir(),
			IsTrusted: proto.Bool(true),
		}))
		if err != nil {
			t.Fatalf("RegisterRepo: %v", err)
		}
		<-<-doneCh

		entries := parseJSONLogLines(t, &logBuf)
		if len(entries) != 1 {
			t.Fatalf("log entries = %d, want 1; logs:\n%s", len(entries), logBuf.String())
		}
		if entries[0]["level"] != "debug" {
			t.Errorf("log level = %v, want debug", entries[0]["level"])
		}
		if entries[0]["repo_id"] != resp.Msg.GetRepo().GetId() {
			t.Errorf("log repo_id = %v, want %q", entries[0]["repo_id"], resp.Msg.GetRepo().GetId())
		}
	})

	t.Run("UpdateRepo and failed registrations do not seed", func(t *testing.T) {
		seeder := &recordingTrackerLabelSeeder{}
		repos := &repoMgmtRepoStore{createErr: errors.New("db down")}
		srv, doneCh := newTrackerLabelTestServer(t, seeder, repos, nil)

		if _, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
			LocalPath: t.TempDir(),
			IsTrusted: proto.Bool(true),
		})); err == nil {
			t.Fatal("RegisterRepo error = nil, want error on store failure")
		}

		name := "renamed"
		if _, err := srv.UpdateRepo(context.Background(), connect.NewRequest(&pb.UpdateRepoRequest{
			Id:          "repo-1",
			DisplayName: &name,
		})); err != nil {
			t.Fatalf("UpdateRepo: %v", err)
		}

		select {
		case <-doneCh:
			t.Fatal("unexpected seed hook call for failed registration or UpdateRepo")
		default:
		}
		paths, _, _ := seeder.snapshot()
		if len(paths) != 0 {
			t.Fatalf("Seed calls = %v, want none", paths)
		}
	})
}

func TestRegisterRepoTrackerLabelGapLogsWarningAndSucceeds_Repos_AC270802(t *testing.T) {
	t.Run("RegisterRepo logs warn with missing labels and fix command", func(t *testing.T) {
		var logBuf bytes.Buffer
		missing := []string{"agent-build", "boss:priority-1"}
		seeder := &recordingTrackerLabelSeeder{
			reportFn: func(context.Context, string) domain.TrackerLabelReport {
				return domain.TrackerLabelReport{
					Tracker:    "github",
					Repository: "acme/app",
					Created:    []string{"agent-plan"},
					Missing:    missing,
					Gap:        `create GitHub label "agent-build" failed; check gh repository write access`,
				}
			},
		}
		srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

		resp, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
			LocalPath: t.TempDir(),
			IsTrusted: proto.Bool(true),
		}))
		if err != nil {
			t.Fatalf("RegisterRepo must succeed even on label seed gap: %v", err)
		}
		<-<-doneCh

		entries := parseJSONLogLines(t, &logBuf)
		if len(entries) != 1 {
			t.Fatalf("log entries = %d, want 1; logs:\n%s", len(entries), logBuf.String())
		}
		e := entries[0]
		if e["level"] != "warn" {
			t.Errorf("log level = %v, want warn", e["level"])
		}
		if e["repo_id"] != resp.Msg.GetRepo().GetId() {
			t.Errorf("log repo_id = %v, want %q", e["repo_id"], resp.Msg.GetRepo().GetId())
		}
		if e["tracker"] != "github" {
			t.Errorf("log tracker = %v, want github", e["tracker"])
		}
		if gap, _ := e["gap"].(string); !strings.Contains(gap, "write access") {
			t.Errorf("log gap = %q, want write access error", gap)
		}
		remedy, _ := e["remedy"].(string)
		wantRemedy := ghlabel.MissingRemedy(missing)
		if remedy != wantRemedy {
			t.Errorf("log remedy = %q, want %q", remedy, wantRemedy)
		}
		if !strings.Contains(remedy, "boss init --merge --create-labels") {
			t.Errorf("log remedy = %q, want boss init --merge --create-labels", remedy)
		}
		for _, label := range missing {
			if !strings.Contains(remedy, label) {
				t.Errorf("log remedy = %q, want missing label %q", remedy, label)
			}
		}
	})

	t.Run("gap without missing list still names fix command", func(t *testing.T) {
		var logBuf bytes.Buffer
		seeder := &recordingTrackerLabelSeeder{
			reportFn: func(context.Context, string) domain.TrackerLabelReport {
				return domain.TrackerLabelReport{
					Tracker: "github",
					Gap:     "no GitHub repository configured",
				}
			},
		}
		srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

		if _, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
			LocalPath: t.TempDir(),
			IsTrusted: proto.Bool(true),
		})); err != nil {
			t.Fatalf("RegisterRepo: %v", err)
		}
		<-<-doneCh

		entries := parseJSONLogLines(t, &logBuf)
		if len(entries) != 1 || entries[0]["level"] != "warn" {
			t.Fatalf("expected 1 warn log, got:\n%s", logBuf.String())
		}
		remedy, _ := entries[0]["remedy"].(string)
		if !strings.Contains(remedy, "boss init --merge --create-labels") {
			t.Errorf("log remedy = %q, want boss init --merge --create-labels", remedy)
		}
	})

	t.Run("CloneAndRegisterRepo gap logs warn and succeeds", func(t *testing.T) {
		var logBuf bytes.Buffer
		missing := []string{"agent-plan"}
		seeder := &recordingTrackerLabelSeeder{
			reportFn: func(context.Context, string) domain.TrackerLabelReport {
				return domain.TrackerLabelReport{
					Tracker:    "github",
					Repository: "acme/app",
					Missing:    missing,
					Gap:        "list GitHub labels failed; check gh repository access",
				}
			},
		}
		srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

		target := filepath.Join(t.TempDir(), "cloned")
		if _, err := srv.CloneAndRegisterRepo(context.Background(), connect.NewRequest(&pb.CloneAndRegisterRepoRequest{
			CloneUrl:  "git@github.com:acme/app.git",
			LocalPath: target,
			IsTrusted: proto.Bool(true),
		})); err != nil {
			t.Fatalf("CloneAndRegisterRepo must succeed on label seed gap: %v", err)
		}
		<-<-doneCh

		entries := parseJSONLogLines(t, &logBuf)
		if len(entries) != 1 || entries[0]["level"] != "warn" {
			t.Fatalf("expected 1 warn log, got:\n%s", logBuf.String())
		}
		if entries[0]["remedy"] != ghlabel.MissingRemedy(missing) {
			t.Errorf("log remedy = %v, want %q", entries[0]["remedy"], ghlabel.MissingRemedy(missing))
		}
	})
}

func TestRegisterRepoNonGitHubTrackerLogsDebug_Repos_AC270803(t *testing.T) {
	var logBuf bytes.Buffer
	seeder := &recordingTrackerLabelSeeder{
		reportFn: func(context.Context, string) domain.TrackerLabelReport {
			return domain.TrackerLabelReport{Tracker: "linear"}
		},
	}
	srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

	resp, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
		LocalPath: t.TempDir(),
		IsTrusted: proto.Bool(true),
	}))
	if err != nil {
		t.Fatalf("RegisterRepo: %v", err)
	}
	<-<-doneCh

	entries := parseJSONLogLines(t, &logBuf)
	if len(entries) != 1 {
		t.Fatalf("log entries = %d, want 1; logs:\n%s", len(entries), logBuf.String())
	}
	if entries[0]["level"] != "debug" {
		t.Errorf("log level = %v, want debug", entries[0]["level"])
	}
	if entries[0]["repo_id"] != resp.Msg.GetRepo().GetId() {
		t.Errorf("log repo_id = %v, want %q", entries[0]["repo_id"], resp.Msg.GetRepo().GetId())
	}
	if entries[0]["tracker"] != "linear" {
		t.Errorf("log tracker = %v, want linear", entries[0]["tracker"])
	}
}

func TestRegisterRepoNilTrackerLabelSeederNoOp(t *testing.T) {
	srv, doneCh := newTrackerLabelTestServer(t, nil, nil, nil)

	if _, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
		LocalPath: t.TempDir(),
		IsTrusted: proto.Bool(true),
	})); err != nil {
		t.Fatalf("RegisterRepo with nil seeder: %v", err)
	}
	if _, err := srv.CloneAndRegisterRepo(context.Background(), connect.NewRequest(&pb.CloneAndRegisterRepoRequest{
		CloneUrl:  "git@github.com:acme/app.git",
		LocalPath: filepath.Join(t.TempDir(), "cloned"),
		IsTrusted: proto.Bool(true),
	})); err != nil {
		t.Fatalf("CloneAndRegisterRepo with nil seeder: %v", err)
	}

	select {
	case <-doneCh:
		t.Fatal("nil seeder must not enqueue a background seed")
	default:
	}
}

func TestEnqueueTrackerLabelSeedSkipsUntrustedRepo(t *testing.T) {
	cases := []struct {
		name     string
		register func(t *testing.T, srv *Server) *pb.Repo
	}{
		{
			name: "RegisterRepo with omitted trust",
			register: func(t *testing.T, srv *Server) *pb.Repo {
				t.Helper()
				resp, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
					LocalPath: t.TempDir(),
				}))
				if err != nil {
					t.Fatalf("RegisterRepo: %v", err)
				}
				return resp.Msg.GetRepo()
			},
		},
		{
			name: "RegisterRepo with explicit untrusted",
			register: func(t *testing.T, srv *Server) *pb.Repo {
				t.Helper()
				resp, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
					LocalPath: t.TempDir(),
					IsTrusted: proto.Bool(false),
				}))
				if err != nil {
					t.Fatalf("RegisterRepo: %v", err)
				}
				return resp.Msg.GetRepo()
			},
		},
		{
			name: "CloneAndRegisterRepo with omitted trust",
			register: func(t *testing.T, srv *Server) *pb.Repo {
				t.Helper()
				resp, err := srv.CloneAndRegisterRepo(context.Background(), connect.NewRequest(&pb.CloneAndRegisterRepoRequest{
					CloneUrl:  "git@github.com:acme/app.git",
					LocalPath: filepath.Join(t.TempDir(), "cloned"),
				}))
				if err != nil {
					t.Fatalf("CloneAndRegisterRepo: %v", err)
				}
				return resp.Msg.GetRepo()
			},
		},
		{
			name: "CloneAndRegisterRepo with explicit untrusted",
			register: func(t *testing.T, srv *Server) *pb.Repo {
				t.Helper()
				resp, err := srv.CloneAndRegisterRepo(context.Background(), connect.NewRequest(&pb.CloneAndRegisterRepoRequest{
					CloneUrl:  "git@github.com:acme/app.git",
					LocalPath: filepath.Join(t.TempDir(), "cloned"),
					IsTrusted: proto.Bool(false),
				}))
				if err != nil {
					t.Fatalf("CloneAndRegisterRepo: %v", err)
				}
				return resp.Msg.GetRepo()
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			seeder := &recordingTrackerLabelSeeder{}
			srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

			repo := tc.register(t, srv)
			if repo.GetIsTrusted() {
				t.Fatal("registered repo IsTrusted = true, want false")
			}

			select {
			case <-doneCh:
				t.Fatal("untrusted repo must not enqueue tracker label seed")
			default:
			}
			if paths, _, _ := seeder.snapshot(); len(paths) != 0 {
				t.Fatalf("Seed calls = %v, want none", paths)
			}

			entries := parseJSONLogLines(t, &logBuf)
			if len(entries) != 1 || entries[0]["level"] != "info" || entries[0]["repo_id"] != repo.GetId() {
				t.Fatalf("expected 1 info skip log for repo_id=%q, got:\n%s", repo.GetId(), logBuf.String())
			}
		})
	}

	t.Run("nil repo fails closed without seeding", func(t *testing.T) {
		var logBuf bytes.Buffer
		seeder := &recordingTrackerLabelSeeder{}
		srv, doneCh := newTrackerLabelTestServer(t, seeder, nil, &logBuf)

		srv.enqueueTrackerLabelSeed(nil)

		select {
		case <-doneCh:
			t.Fatal("nil repo must not enqueue tracker label seed")
		default:
		}
		if paths, _, _ := seeder.snapshot(); len(paths) != 0 {
			t.Fatalf("Seed calls = %v, want none", paths)
		}

		entries := parseJSONLogLines(t, &logBuf)
		if len(entries) != 1 || entries[0]["level"] != "info" || entries[0]["repo_id"] != "" {
			t.Fatalf("expected 1 info skip log for empty repo_id, got:\n%s", logBuf.String())
		}
	})
}
