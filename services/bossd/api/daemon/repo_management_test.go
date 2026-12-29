package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"

	"google.golang.org/protobuf/proto"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
)

// repoMgmtRepoStore is a recording fake db.RepoStore for the repo-management
// RPC handler tests. Only the methods those handlers exercise are implemented;
// the embedded interface is nil so any unexpected call panics and fails loudly.
type repoMgmtRepoStore struct {
	db.RepoStore

	createParams db.CreateRepoParams
	createCalls  int
	createErr    error

	listRepos []*models.Repo
	listErr   error

	deleteID    string
	deleteCalls int
	deleteErr   error

	updateID     string
	updateParams db.UpdateRepoParams
	updateCalls  int
	updateErr    error
	updated      *models.Repo
}

func (f *repoMgmtRepoStore) Create(_ context.Context, params db.CreateRepoParams) (*models.Repo, error) {
	f.createCalls++
	f.createParams = params
	if f.createErr != nil {
		return nil, f.createErr
	}
	return &models.Repo{
		ID:          "repo-created",
		LocalPath:   params.LocalPath,
		OriginURL:   params.OriginURL,
		SetupScript: params.SetupScript,
		IsTrusted:   params.IsTrusted,
	}, nil
}

func (f *repoMgmtRepoStore) List(context.Context) ([]*models.Repo, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listRepos, nil
}

func (f *repoMgmtRepoStore) Delete(_ context.Context, id string) error {
	f.deleteCalls++
	f.deleteID = id
	return f.deleteErr
}

func (f *repoMgmtRepoStore) Update(_ context.Context, id string, params db.UpdateRepoParams) (*models.Repo, error) {
	f.updateCalls++
	f.updateID = id
	f.updateParams = params
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	if f.updated != nil {
		return f.updated, nil
	}
	return &models.Repo{ID: id}, nil
}

// repoMgmtWorktree is a configurable fake worktree manager for the
// repo-management handler tests; it builds on setupStreamWorktree's no-op
// defaults and records whether Clone was called.
type repoMgmtWorktree struct {
	setupStreamWorktree

	isGitRepo  bool
	originURL  string
	cloneErr   error
	cloneCalls int
	branch     string
}

func (w *repoMgmtWorktree) DetectDefaultBranch(context.Context, string) (string, error) {
	return w.branch, nil
}

func (w *repoMgmtWorktree) IsGitRepo(context.Context, string) bool { return w.isGitRepo }

func (w *repoMgmtWorktree) DetectOriginURL(context.Context, string) (string, error) {
	return w.originURL, nil
}

func (w *repoMgmtWorktree) Clone(context.Context, string, string) error {
	w.cloneCalls++
	return w.cloneErr
}

// seededWorktreeBase is the global settings.worktree_base_dir the repo
// registration tests seed through BOSS_SETTINGS_PATH, so the daemon default
// path never reads the developer's real settings file.
const seededWorktreeBase = "/seeded/global/worktrees"

func seedWorktreeBaseSettings(t *testing.T) {
	t.Helper()
	seed := config.DefaultSettings()
	seed.WorktreeBaseDir = seededWorktreeBase
	seedSettings(t, seed)
}

func TestRegisterRepo(t *testing.T) {
	password := "s3cret-pass"
	seedWorktreeBaseSettings(t)
	dir := t.TempDir()
	filePath := filepath.Join(dir, "file")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	setup := "echo hi"

	tests := []struct {
		name       string
		req        *pb.RegisterRepoRequest
		worktrees  *repoMgmtWorktree
		createErr  error
		wantErrSub string
		wantCode   connect.Code
		wantSetup  *string
		wantBase   string
		wantOrigin string
	}{
		{
			name:       "empty local path",
			req:        &pb.RegisterRepoRequest{},
			wantErrSub: "local_path is required",
		},
		{
			name:       "path does not exist",
			req:        &pb.RegisterRepoRequest{LocalPath: filepath.Join(dir, "missing")},
			wantErrSub: "path does not exist",
		},
		{
			name:       "path is a file",
			req:        &pb.RegisterRepoRequest{LocalPath: filePath},
			wantErrSub: "path is not a directory",
		},
		{
			name:       "not a git repo",
			req:        &pb.RegisterRepoRequest{LocalPath: dir},
			worktrees:  &repoMgmtWorktree{isGitRepo: false},
			wantErrSub: "not a git repository",
		},
		{
			name:       "credentialed origin",
			req:        &pb.RegisterRepoRequest{LocalPath: dir},
			worktrees:  &repoMgmtWorktree{isGitRepo: true, originURL: "https://alice:" + password + "@github.com/o/r.git"},
			wantOrigin: "https://github.com/o/r.git",
		},
		{
			name:       "credentialed origin create fails",
			req:        &pb.RegisterRepoRequest{LocalPath: dir},
			worktrees:  &repoMgmtWorktree{isGitRepo: true, originURL: "https://alice:" + password + "@github.com/o/r.git"},
			createErr:  errors.New("boom"),
			wantErrSub: "create repo",
			wantOrigin: "https://github.com/o/r.git",
		},
		{
			name:      "valid with setup script",
			req:       &pb.RegisterRepoRequest{LocalPath: dir, SetupScript: &setup},
			worktrees: &repoMgmtWorktree{isGitRepo: true, originURL: "git@github.com:o/r.git"},
			wantSetup: &setup,
		},
		{
			name:      "valid without setup script",
			req:       &pb.RegisterRepoRequest{LocalPath: dir},
			worktrees: &repoMgmtWorktree{isGitRepo: true},
			wantSetup: nil,
			wantBase:  seededWorktreeBase,
		},
		{
			name:      "whitespace base defaults to global setting",
			req:       &pb.RegisterRepoRequest{LocalPath: dir, WorktreeBaseDir: "   "},
			worktrees: &repoMgmtWorktree{isGitRepo: true},
			wantBase:  seededWorktreeBase,
		},
		{
			name:      "explicit base is preserved and cleaned",
			req:       &pb.RegisterRepoRequest{LocalPath: dir, WorktreeBaseDir: "/explicit/wt/"},
			worktrees: &repoMgmtWorktree{isGitRepo: true},
			wantBase:  "/explicit/wt",
		},
		{
			name:       "relative base is rejected",
			req:        &pb.RegisterRepoRequest{LocalPath: dir, WorktreeBaseDir: "rel/wt"},
			worktrees:  &repoMgmtWorktree{isGitRepo: true},
			wantErrSub: "absolute",
			wantCode:   connect.CodeInvalidArgument,
		},
		{
			name:       "tilde base is rejected",
			req:        &pb.RegisterRepoRequest{LocalPath: dir, WorktreeBaseDir: "~/wt"},
			worktrees:  &repoMgmtWorktree{isGitRepo: true},
			wantErrSub: "absolute",
			wantCode:   connect.CodeInvalidArgument,
		},
		{
			name:       "create fails",
			req:        &pb.RegisterRepoRequest{LocalPath: dir},
			worktrees:  &repoMgmtWorktree{isGitRepo: true},
			createErr:  errors.New("boom"),
			wantErrSub: "create repo",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repos := &repoMgmtRepoStore{createErr: tc.createErr}
			wt := tc.worktrees
			if wt == nil {
				wt = &repoMgmtWorktree{}
			}
			s := New(Config{Repos: repos, Worktrees: wt})

			resp, err := s.RegisterRepo(context.Background(), connect.NewRequest(tc.req))
			if tc.wantOrigin != "" && repos.createParams.OriginURL != tc.wantOrigin {
				t.Errorf("Create OriginURL = %q, want %q", repos.createParams.OriginURL, tc.wantOrigin)
			}
			if strings.Contains(repos.createParams.OriginURL, password) || (err != nil && strings.Contains(err.Error(), password)) {
				t.Error("RegisterRepo leaked origin password")
			}
			if resp != nil && strings.Contains(resp.Msg.GetRepo().GetOriginUrl(), password) {
				t.Error("RegisterRepo response leaked origin password")
			}
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("RegisterRepo() error = nil, want substring %q", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("RegisterRepo() error = %v, want substring %q", err, tc.wantErrSub)
				}
				if tc.wantCode != 0 {
					if got := connect.CodeOf(err); got != tc.wantCode {
						t.Fatalf("RegisterRepo() code = %v, want %v", got, tc.wantCode)
					}
					if repos.createCalls != 0 {
						t.Fatalf("Create called %d times, want 0", repos.createCalls)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("RegisterRepo() error = %v", err)
			}
			if resp.Msg.Repo == nil {
				t.Fatal("RegisterRepo() returned nil repo")
			}
			if (tc.wantSetup == nil) != (repos.createParams.SetupScript == nil) {
				t.Fatalf("Create SetupScript = %v, want nil=%v", repos.createParams.SetupScript, tc.wantSetup == nil)
			}
			if tc.wantSetup != nil && *repos.createParams.SetupScript != *tc.wantSetup {
				t.Fatalf("Create SetupScript = %q, want %q", *repos.createParams.SetupScript, *tc.wantSetup)
			}
			if tc.wantBase != "" && repos.createParams.WorktreeBaseDir != tc.wantBase {
				t.Fatalf("Create WorktreeBaseDir = %q, want %q", repos.createParams.WorktreeBaseDir, tc.wantBase)
			}
		})
	}
}

// TestRegisterRepoWorktreeBaseSettingsFailures drives the default path through
// a real config.Load against a seeded settings file: an unreadable file is
// Internal and a blank global base is FailedPrecondition, and neither creates a
// repo row.
func TestRegisterRepoWorktreeBaseSettingsFailures(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		wantCode connect.Code
	}{
		{name: "malformed settings file is internal", contents: "{not json", wantCode: connect.CodeInternal},
		{name: "blank global base is failed precondition", contents: `{"worktree_base_dir": ""}`, wantCode: connect.CodeFailedPrecondition},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			settingsPath := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(settingsPath, []byte(tc.contents), 0o600); err != nil {
				t.Fatalf("write settings: %v", err)
			}
			t.Setenv("BOSS_SETTINGS_PATH", settingsPath)

			repos := &repoMgmtRepoStore{}
			s := New(Config{Repos: repos, Worktrees: &repoMgmtWorktree{isGitRepo: true}})
			_, err := s.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{LocalPath: t.TempDir()}))
			if got := connect.CodeOf(err); got != tc.wantCode {
				t.Fatalf("RegisterRepo() code = %v, want %v (err=%v)", got, tc.wantCode, err)
			}
			if tc.wantCode == connect.CodeFailedPrecondition && !strings.Contains(err.Error(), "worktree_base_dir") {
				t.Fatalf("RegisterRepo() error = %v, want it to name worktree_base_dir", err)
			}
			if repos.createCalls != 0 {
				t.Fatalf("Create called %d times, want 0", repos.createCalls)
			}
		})
	}
}

func TestCloneAndRegisterRepo(t *testing.T) {
	seedWorktreeBaseSettings(t)
	baseDir := t.TempDir()
	existingDir := filepath.Join(baseDir, "exists")
	if err := os.Mkdir(existingDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	missingDir := filepath.Join(baseDir, "missing")
	setup := "echo hi"
	credMarker := "s3cret-pass"

	tests := []struct {
		name        string
		req         *pb.CloneAndRegisterRepoRequest
		worktrees   *repoMgmtWorktree
		createErr   error
		wantErrSub  string
		wantCode    connect.Code
		wantClone   bool
		wantSetup   *string
		wantBase    string
		wantBranch  string
		wantOrigin  string
		wantTrusted bool
	}{
		{
			name:       "empty clone url",
			req:        &pb.CloneAndRegisterRepoRequest{LocalPath: missingDir},
			wantErrSub: "clone_url is required",
		},
		{
			name:       "empty local path",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git"},
			wantErrSub: "local_path is required",
		},
		{
			name:       "option-shaped clone url is rejected before cloning",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "--upload-pack=touch /tmp/pwned", LocalPath: missingDir},
			worktrees:  &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantErrSub: "unsafe clone URL",
			wantCode:   connect.CodeInvalidArgument,
		},
		{
			name:       "ext transport clone url is rejected before cloning",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "ext::sh -c touch% /tmp/pwned", LocalPath: missingDir},
			worktrees:  &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantErrSub: "unsafe clone URL",
			wantCode:   connect.CodeInvalidArgument,
		},
		{
			name:       "relative local path is rejected before cloning",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: "relative/repo"},
			worktrees:  &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantErrSub: "local_path must be absolute",
			wantCode:   connect.CodeInvalidArgument,
		},
		{
			name:       "existing path not a git repo",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: existingDir},
			worktrees:  &repoMgmtWorktree{originURL: ""},
			wantErrSub: "not a git repository",
		},
		{
			name:       "existing path different origin",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: existingDir},
			worktrees:  &repoMgmtWorktree{originURL: "git@github.com:other/x.git"},
			wantErrSub: "different origin",
		},
		{
			name:       "existing credentialed origin matches",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "https://alice:" + credMarker + "@github.com/o/r.git", LocalPath: existingDir},
			worktrees:  &repoMgmtWorktree{originURL: "https://alice:" + credMarker + "@github.com/o/r.git"},
			wantOrigin: "https://github.com/o/r.git",
		},
		{
			name:       "existing credentialed origin differs",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "https://github.com/other/r.git", LocalPath: existingDir},
			worktrees:  &repoMgmtWorktree{originURL: "https://alice:" + credMarker + "@github.com/o/r.git"},
			wantErrSub: "different origin",
			wantCode:   connect.CodeAlreadyExists,
		},
		{
			name:      "existing path matching origin skips clone",
			req:       &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: existingDir},
			worktrees: &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantClone: false,
		},
		{
			name:      "existing clone retried with credentialed url skips clone",
			req:       &pb.CloneAndRegisterRepoRequest{CloneUrl: "https://alice:" + credMarker + "@github.com/o/r.git", LocalPath: existingDir},
			worktrees: &repoMgmtWorktree{originURL: "https://github.com/o/r.git"},
			wantClone: false,
		},
		{
			name:       "credentialed url does not match a different stripped origin",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "https://alice:" + credMarker + "@github.com/o/r.git", LocalPath: existingDir},
			worktrees:  &repoMgmtWorktree{originURL: "https://github.com/other/x.git"},
			wantErrSub: "different origin",
		},
		{
			name:      "missing path clones and registers",
			req:       &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: missingDir, SetupScript: &setup},
			worktrees: &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantClone: true,
			wantSetup: &setup,
			wantBase:  seededWorktreeBase,
		},
		{
			name:       "an unnamed default branch is read from the clone",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "https://github.com/o/r", LocalPath: missingDir},
			worktrees:  &repoMgmtWorktree{originURL: "https://github.com/o/r", branch: "trunk"},
			wantClone:  true,
			wantBranch: "trunk",
		},
		{
			name:        "explicit trust is preserved",
			req:         &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: missingDir, IsTrusted: proto.Bool(true)},
			worktrees:   &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantClone:   true,
			wantTrusted: true,
		},
		{
			name:      "explicit base is preserved",
			req:       &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: missingDir, WorktreeBaseDir: "/explicit/wt"},
			worktrees: &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantClone: true,
			wantBase:  "/explicit/wt",
		},
		{
			name:       "relative base is rejected before cloning",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: missingDir, WorktreeBaseDir: "rel/wt"},
			worktrees:  &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			wantErrSub: "absolute",
			wantCode:   connect.CodeInvalidArgument,
		},
		{
			name:       "clone fails",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: missingDir},
			worktrees:  &repoMgmtWorktree{cloneErr: errors.New("network")},
			wantErrSub: "clone",
		},
		{
			name:       "create fails",
			req:        &pb.CloneAndRegisterRepoRequest{CloneUrl: "git@github.com:o/r.git", LocalPath: missingDir},
			worktrees:  &repoMgmtWorktree{originURL: "git@github.com:o/r.git"},
			createErr:  errors.New("boom"),
			wantErrSub: "create repo",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repos := &repoMgmtRepoStore{createErr: tc.createErr}
			wt := tc.worktrees
			if wt == nil {
				wt = &repoMgmtWorktree{}
			}
			s := New(Config{Repos: repos, Worktrees: wt})

			resp, err := s.CloneAndRegisterRepo(context.Background(), connect.NewRequest(tc.req))
			if tc.wantOrigin != "" && repos.createParams.OriginURL != tc.wantOrigin {
				t.Errorf("Create OriginURL = %q, want %q", repos.createParams.OriginURL, tc.wantOrigin)
			}
			if strings.Contains(repos.createParams.OriginURL, credMarker) || (err != nil && strings.Contains(err.Error(), credMarker)) {
				t.Error("CloneAndRegisterRepo leaked origin password")
			}
			if resp != nil && strings.Contains(resp.Msg.GetRepo().GetOriginUrl(), credMarker) {
				t.Error("CloneAndRegisterRepo response leaked origin password")
			}
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("CloneAndRegisterRepo() error = nil, want substring %q", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("CloneAndRegisterRepo() error = %v, want substring %q", err, tc.wantErrSub)
				}
				if tc.wantCode != 0 {
					if got := connect.CodeOf(err); got != tc.wantCode {
						t.Fatalf("CloneAndRegisterRepo() code = %v, want %v", got, tc.wantCode)
					}
					if wt.cloneCalls != 0 || repos.createCalls != 0 {
						t.Fatalf("cloneCalls=%d createCalls=%d, want 0 and 0", wt.cloneCalls, repos.createCalls)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("CloneAndRegisterRepo() error = %v", err)
			}
			if resp.Msg.Repo == nil {
				t.Fatal("CloneAndRegisterRepo() returned nil repo")
			}
			if repos.createParams.IsTrusted != tc.wantTrusted {
				t.Fatalf("Create IsTrusted = %v, want %v", repos.createParams.IsTrusted, tc.wantTrusted)
			}
			if gotClone := wt.cloneCalls > 0; gotClone != tc.wantClone {
				t.Fatalf("Clone called = %v, want %v", gotClone, tc.wantClone)
			}
			if (tc.wantSetup == nil) != (repos.createParams.SetupScript == nil) {
				t.Fatalf("Create SetupScript = %v, want nil=%v", repos.createParams.SetupScript, tc.wantSetup == nil)
			}
			if tc.wantSetup != nil && *repos.createParams.SetupScript != *tc.wantSetup {
				t.Fatalf("Create SetupScript = %q, want %q", *repos.createParams.SetupScript, *tc.wantSetup)
			}
			if tc.wantBase != "" && repos.createParams.WorktreeBaseDir != tc.wantBase {
				t.Fatalf("Create WorktreeBaseDir = %q, want %q", repos.createParams.WorktreeBaseDir, tc.wantBase)
			}
			if tc.wantBranch != "" && repos.createParams.DefaultBaseBranch != tc.wantBranch {
				t.Fatalf("Create DefaultBaseBranch = %q, want %q", repos.createParams.DefaultBaseBranch, tc.wantBranch)
			}
		})
	}
}

func TestListRepos(t *testing.T) {
	t.Run("list error surfaces", func(t *testing.T) {
		repos := &repoMgmtRepoStore{listErr: errors.New("db down")}
		s := New(Config{Repos: repos})

		_, err := s.ListRepos(context.Background(), connect.NewRequest(&pb.ListReposRequest{}))
		if err == nil || !strings.Contains(err.Error(), "list repos") {
			t.Fatalf("ListRepos() error = %v, want list repos error", err)
		}
	})

	t.Run("success returns all repos", func(t *testing.T) {
		repos := &repoMgmtRepoStore{listRepos: []*models.Repo{{ID: "a"}, {ID: "b"}}}
		s := New(Config{Repos: repos})

		resp, err := s.ListRepos(context.Background(), connect.NewRequest(&pb.ListReposRequest{}))
		if err != nil {
			t.Fatalf("ListRepos() error = %v", err)
		}
		if len(resp.Msg.Repos) != 2 {
			t.Fatalf("ListRepos() returned %d repos, want 2", len(resp.Msg.Repos))
		}
	})
}

type missingWebhooksEvidence map[string]bool

func (m missingWebhooksEvidence) WebhooksMissing(repo string) bool { return m[repo] }

func TestListReposMissingWebhooks(t *testing.T) {
	repos := &repoMgmtRepoStore{listRepos: []*models.Repo{
		{ID: "no-app", OriginURL: "https://github.com/acme/no-app.git"},
		{ID: "has-app", OriginURL: "https://github.com/acme/has-app.git"},
	}}
	evidence := missingWebhooksEvidence{"https://github.com/acme/no-app.git": true}

	list := func(cfg Config) map[string]bool {
		t.Helper()
		resp, err := New(cfg).ListRepos(context.Background(), connect.NewRequest(&pb.ListReposRequest{}))
		if err != nil {
			t.Fatalf("ListRepos() error = %v", err)
		}
		got := map[string]bool{}
		for _, r := range resp.Msg.GetRepos() {
			got[r.GetId()] = r.GetIsMissingWebhooks()
		}
		return got
	}

	got := list(Config{Repos: repos, WebhookEvidence: evidence})
	want := map[string]bool{"no-app": true, "has-app": false}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("repo %s IsMissingWebhooks = %v, want %v", id, got[id], w)
		}
	}

	for id, flagged := range list(Config{Repos: repos}) {
		if flagged {
			t.Errorf("repo %s flagged with no webhook evidence wired (local-only daemon)", id)
		}
	}
}

// TestUpdateRepoKeepsMissingWebhooks pins that toggling a setting does not
// clear the hint: the settings view adopts UpdateRepo's repo as its own.
func TestUpdateRepoKeepsMissingWebhooks(t *testing.T) {
	repos := &repoMgmtRepoStore{updated: &models.Repo{ID: "no-app", OriginURL: "https://github.com/acme/no-app.git"}}
	s := New(Config{Repos: repos, WebhookEvidence: missingWebhooksEvidence{"https://github.com/acme/no-app.git": true}})
	off := false
	resp, err := s.UpdateRepo(context.Background(), connect.NewRequest(&pb.UpdateRepoRequest{Id: "no-app", ShouldArchiveSessionsAfterMerge: &off}))
	if err != nil {
		t.Fatalf("UpdateRepo() error = %v", err)
	}
	if !resp.Msg.GetRepo().GetIsMissingWebhooks() {
		t.Fatal("UpdateRepo dropped IsMissingWebhooks, so a settings toggle hides the hint")
	}
}

type stubOutsidePRs struct {
	waiting []vcs.PRSummary
	wakes   int
}

func (s *stubOutsidePRs) Waiting(string) []vcs.PRSummary { return s.waiting }
func (s *stubOutsidePRs) Wake()                          { s.wakes++ }

func TestUpdateRepoLookAfterPRs_Sessions_AC561905(t *testing.T) {
	repos := &repoMgmtRepoStore{updated: &models.Repo{ID: "web", OriginURL: "https://github.com/acme/web.git"}}
	outside := &stubOutsidePRs{waiting: []vcs.PRSummary{{Number: 9, Title: "Round the cart total"}}}
	s := New(Config{Repos: repos})
	s.SetOutsidePRs(outside)

	resp, err := s.UpdateRepo(context.Background(), connect.NewRequest(&pb.UpdateRepoRequest{Id: "web", LookAfterPrs: &pb.LookAfterPRs{
		Choice: pb.LookAfterChoice_LOOK_AFTER_CHOICE_CHOSEN, ChosenPrNumbers: []int32{9, 4}, ShouldFix: true,
	}}))
	if err != nil {
		t.Fatal(err)
	}
	want := &models.LookAfterPRs{Choice: models.LookAfterChosen, Chosen: []int{4, 9}, ShouldFix: true}
	if !reflect.DeepEqual(repos.updateParams.LookAfterPRs, want) || outside.wakes != 1 {
		t.Errorf("stored %+v and woke %d times, want %+v and once", repos.updateParams.LookAfterPRs, outside.wakes, want)
	}
	if got := resp.Msg.GetRepo().GetLookAfterPrs().GetWaitingCount(); got != 1 {
		t.Errorf("waiting count = %d, want 1", got)
	}
}

func TestRemoveRepo(t *testing.T) {
	t.Run("empty id", func(t *testing.T) {
		repos := &repoMgmtRepoStore{}
		s := New(Config{Repos: repos})

		_, err := s.RemoveRepo(context.Background(), connect.NewRequest(&pb.RemoveRepoRequest{}))
		if err == nil || !strings.Contains(err.Error(), "id is required") {
			t.Fatalf("RemoveRepo() error = %v, want id required error", err)
		}
		if repos.deleteCalls != 0 {
			t.Fatalf("Delete called %d times, want 0", repos.deleteCalls)
		}
	})

	t.Run("delete error surfaces", func(t *testing.T) {
		repos := &repoMgmtRepoStore{deleteErr: errors.New("db down")}
		s := New(Config{Repos: repos})

		_, err := s.RemoveRepo(context.Background(), connect.NewRequest(&pb.RemoveRepoRequest{Id: "r1"}))
		if err == nil || !strings.Contains(err.Error(), "remove repo") {
			t.Fatalf("RemoveRepo() error = %v, want remove repo error", err)
		}
	})

	t.Run("missing repo returns not found", func(t *testing.T) {
		repos := &repoMgmtRepoStore{deleteErr: domain.ErrNotFound}
		s := New(Config{Repos: repos})

		_, err := s.RemoveRepo(context.Background(), connect.NewRequest(&pb.RemoveRepoRequest{Id: "missing"}))
		if got := connect.CodeOf(err); got != connect.CodeNotFound {
			t.Fatalf("code = %v, want NotFound (err=%v)", got, err)
		}
	})

	t.Run("success deletes by id", func(t *testing.T) {
		repos := &repoMgmtRepoStore{}
		s := New(Config{Repos: repos})

		if _, err := s.RemoveRepo(context.Background(), connect.NewRequest(&pb.RemoveRepoRequest{Id: "r1"})); err != nil {
			t.Fatalf("RemoveRepo() error = %v", err)
		}
		if repos.deleteCalls != 1 || repos.deleteID != "r1" {
			t.Fatalf("Delete calls=%d id=%q, want 1 r1", repos.deleteCalls, repos.deleteID)
		}
	})
}

func TestUpdateRepoSetupScript(t *testing.T) {
	empty := ""
	cmd := "echo hi"

	t.Run("empty setup script clears to NULL", func(t *testing.T) {
		repos := &repoMgmtRepoStore{}
		s := New(Config{Repos: repos})

		if _, err := s.UpdateRepo(context.Background(), connect.NewRequest(&pb.UpdateRepoRequest{Id: "r1", SetupScript: &empty})); err != nil {
			t.Fatalf("UpdateRepo() error = %v", err)
		}
		if repos.updateParams.SetupScript == nil {
			t.Fatal("UpdateRepo() left SetupScript directive nil, want clear directive")
		}
		if *repos.updateParams.SetupScript != nil {
			t.Fatalf("empty setup script should clear to NULL (inner nil), got inner %q", **repos.updateParams.SetupScript)
		}
	})

	t.Run("non-empty setup script sets value", func(t *testing.T) {
		repos := &repoMgmtRepoStore{}
		s := New(Config{Repos: repos})

		if _, err := s.UpdateRepo(context.Background(), connect.NewRequest(&pb.UpdateRepoRequest{Id: "r1", SetupScript: &cmd})); err != nil {
			t.Fatalf("UpdateRepo() error = %v", err)
		}
		if repos.updateParams.SetupScript == nil || *repos.updateParams.SetupScript == nil {
			t.Fatal("UpdateRepo() should set SetupScript to a non-nil value pointer")
		}
		if **repos.updateParams.SetupScript != cmd {
			t.Fatalf("SetupScript inner = %q, want %q", **repos.updateParams.SetupScript, cmd)
		}
	})
}

func TestUpdateRepoWorktreeBaseDir(t *testing.T) {
	t.Parallel()

	update := func(t *testing.T, req *pb.UpdateRepoRequest) (*repoMgmtRepoStore, error) {
		t.Helper()
		repos := &repoMgmtRepoStore{}
		s := New(Config{Repos: repos})
		_, err := s.UpdateRepo(context.Background(), connect.NewRequest(req))
		return repos, err
	}

	t.Run("absolute value is written cleaned", func(t *testing.T) {
		t.Parallel()
		dir := "/new/worktrees/"
		repos, err := update(t, &pb.UpdateRepoRequest{Id: "r1", WorktreeBaseDir: &dir})
		if err != nil {
			t.Fatalf("UpdateRepo() error = %v", err)
		}
		if repos.updateParams.WorktreeBaseDir == nil || *repos.updateParams.WorktreeBaseDir != "/new/worktrees" {
			t.Fatalf("UpdateRepoParams.WorktreeBaseDir = %v, want /new/worktrees", repos.updateParams.WorktreeBaseDir)
		}
	})

	for _, bad := range []string{"", "   ", "rel/dir", "~/wt"} {
		t.Run("rejects "+strconv.Quote(bad), func(t *testing.T) {
			t.Parallel()
			repos, err := update(t, &pb.UpdateRepoRequest{Id: "r1", WorktreeBaseDir: &bad})
			if got := connect.CodeOf(err); got != connect.CodeInvalidArgument {
				t.Fatalf("UpdateRepo() code = %v, want InvalidArgument (err=%v)", got, err)
			}
			if repos.updateCalls != 0 {
				t.Fatalf("Update called %d times, want 0", repos.updateCalls)
			}
		})
	}

	t.Run("omitted leaves the param nil", func(t *testing.T) {
		t.Parallel()
		name := "renamed"
		repos, err := update(t, &pb.UpdateRepoRequest{Id: "r1", DisplayName: &name})
		if err != nil {
			t.Fatalf("UpdateRepo() error = %v", err)
		}
		if repos.updateParams.WorktreeBaseDir != nil {
			t.Fatalf("UpdateRepoParams.WorktreeBaseDir = %q, want nil", *repos.updateParams.WorktreeBaseDir)
		}
	})
}
