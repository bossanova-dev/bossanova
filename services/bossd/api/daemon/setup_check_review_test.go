package server

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/setupcheck"
)

func TestMarkSetupChecksReviewed_BossInit_AC275302(t *testing.T) {
	wantMachineIDs := slices.Clone(setupcheck.IDsInScope(true))
	slices.Sort(wantMachineIDs)
	wantRepoIDs := slices.Clone(setupcheck.IDsInScope(false))
	slices.Sort(wantRepoIDs)

	t.Run("machine-only mark records machine scope and preserves unrelated settings", func(t *testing.T) {
		repoDir := t.TempDir()
		srv, _, _ := newSetupCheckTestServer(t, repoDir)
		settingsPath, err := config.Path()
		if err != nil {
			t.Fatalf("config.Path: %v", err)
		}

		seed := config.Settings{DefaultAgent: "claude"}
		seed.SetupDecisions.Decline("gh-auth", "air-gapped host")
		if err := config.SaveTo(settingsPath, seed); err != nil {
			t.Fatalf("SaveTo seed: %v", err)
		}

		resp, err := srv.MarkSetupChecksReviewed(t.Context(), connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{}))
		if err != nil {
			t.Fatalf("MarkSetupChecksReviewed: %v", err)
		}
		if resp.Msg.GetRepoId() != "" {
			t.Fatalf("repo_id = %q, want empty", resp.Msg.GetRepoId())
		}
		if resp.Msg.GetReviewedCheckCount() != int32(len(wantMachineIDs)) {
			t.Fatalf("reviewed_check_count = %d, want %d", resp.Msg.GetReviewedCheckCount(), len(wantMachineIDs))
		}
		if resp.Msg.GetWrittenPath() != settingsPath {
			t.Fatalf("written_path = %q, want %q", resp.Msg.GetWrittenPath(), settingsPath)
		}
		if resp.Msg.GetReviewedAt() == nil || resp.Msg.GetReviewedAt().AsTime().IsZero() {
			t.Fatal("reviewed_at must be populated")
		}

		loaded, err := config.LoadFrom(settingsPath)
		if err != nil {
			t.Fatalf("LoadFrom: %v", err)
		}
		if loaded.DefaultAgent != "claude" {
			t.Fatalf("DefaultAgent = %q, want claude preserved", loaded.DefaultAgent)
		}
		if reason, ok := loaded.SetupDecisions.Declined("gh-auth"); !ok || reason != "air-gapped host" {
			t.Fatalf("declined gh-auth = (%q, %v), want preserved", reason, ok)
		}
		machineRev, ok := loaded.SetupDecisions.MachineReviewed()
		if !ok {
			t.Fatal("machine review record missing")
		}
		if !machineRev.ReviewedAt.Equal(resp.Msg.GetReviewedAt().AsTime()) {
			t.Fatalf("machine reviewed_at = %v, want %v", machineRev.ReviewedAt, resp.Msg.GetReviewedAt().AsTime())
		}
		if !slices.Equal(machineRev.CheckIDs, wantMachineIDs) {
			t.Fatalf("machine check_ids = %v, want %v", machineRev.CheckIDs, wantMachineIDs)
		}
		if len(loaded.SetupDecisions.RepoReviews) != 0 {
			t.Fatalf("repo_reviews = %+v, want empty", loaded.SetupDecisions.RepoReviews)
		}
	})

	t.Run("machine and repo mark by repo_id and by workspace_path", func(t *testing.T) {
		repoDir1 := t.TempDir()
		repoDir2 := t.TempDir()
		srv, repos, _ := newSetupCheckTestServer(t, repoDir1)
		repos.repos = append(repos.repos, &domain.Repo{ID: "repo-2", LocalPath: repoDir2})
		settingsPath, err := config.Path()
		if err != nil {
			t.Fatalf("config.Path: %v", err)
		}

		wantBothCount := int32(len(wantMachineIDs) + len(wantRepoIDs))

		byID, err := srv.MarkSetupChecksReviewed(t.Context(), connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{
			RepoId: "  repo-1  ",
		}))
		if err != nil {
			t.Fatalf("MarkSetupChecksReviewed by repo_id: %v", err)
		}
		if byID.Msg.GetRepoId() != "repo-1" {
			t.Fatalf("by repo_id: repo_id = %q, want repo-1", byID.Msg.GetRepoId())
		}
		if byID.Msg.GetReviewedCheckCount() != wantBothCount {
			t.Fatalf("by repo_id: reviewed_check_count = %d, want %d", byID.Msg.GetReviewedCheckCount(), wantBothCount)
		}
		if byID.Msg.GetWrittenPath() != settingsPath {
			t.Fatalf("by repo_id: written_path = %q, want %q", byID.Msg.GetWrittenPath(), settingsPath)
		}

		byPath, err := srv.MarkSetupChecksReviewed(t.Context(), connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{
			WorkspacePath: repoDir2,
		}))
		if err != nil {
			t.Fatalf("MarkSetupChecksReviewed by workspace_path: %v", err)
		}
		if byPath.Msg.GetRepoId() != "repo-2" {
			t.Fatalf("by workspace_path: repo_id = %q, want repo-2", byPath.Msg.GetRepoId())
		}
		if byPath.Msg.GetReviewedCheckCount() != wantBothCount {
			t.Fatalf("by workspace_path: reviewed_check_count = %d, want %d", byPath.Msg.GetReviewedCheckCount(), wantBothCount)
		}

		loaded, err := config.LoadFrom(settingsPath)
		if err != nil {
			t.Fatalf("LoadFrom: %v", err)
		}
		for _, id := range []string{"repo-1", "repo-2"} {
			rev, ok := loaded.SetupDecisions.RepoReviewed(id)
			if !ok {
				t.Fatalf("repo review for %q missing", id)
			}
			if !slices.Equal(rev.CheckIDs, wantRepoIDs) {
				t.Fatalf("repo %q check_ids = %v, want %v", id, rev.CheckIDs, wantRepoIDs)
			}
		}
	})

	t.Run("unregistered workspace path records machine only", func(t *testing.T) {
		registeredDir := t.TempDir()
		unregisteredDir := t.TempDir()
		srv, _, _ := newSetupCheckTestServer(t, registeredDir)
		settingsPath, err := config.Path()
		if err != nil {
			t.Fatalf("config.Path: %v", err)
		}

		resp, err := srv.MarkSetupChecksReviewed(t.Context(), connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{
			WorkspacePath: unregisteredDir,
		}))
		if err != nil {
			t.Fatalf("MarkSetupChecksReviewed unregistered: %v", err)
		}
		if resp.Msg.GetRepoId() != "" {
			t.Fatalf("repo_id = %q, want empty", resp.Msg.GetRepoId())
		}
		if resp.Msg.GetReviewedCheckCount() != int32(len(wantMachineIDs)) {
			t.Fatalf("reviewed_check_count = %d, want %d", resp.Msg.GetReviewedCheckCount(), len(wantMachineIDs))
		}
		if resp.Msg.GetWrittenPath() != settingsPath {
			t.Fatalf("written_path = %q, want %q", resp.Msg.GetWrittenPath(), settingsPath)
		}

		loaded, err := config.LoadFrom(settingsPath)
		if err != nil {
			t.Fatalf("LoadFrom: %v", err)
		}
		if _, ok := loaded.SetupDecisions.MachineReviewed(); !ok {
			t.Fatal("machine review record missing")
		}
		if len(loaded.SetupDecisions.RepoReviews) != 0 {
			t.Fatalf("repo_reviews = %+v, want empty", loaded.SetupDecisions.RepoReviews)
		}
	})

	t.Run("validation and error cases leave settings untouched", func(t *testing.T) {
		repoDir := t.TempDir()
		srv, _, _ := newSetupCheckTestServer(t, repoDir)
		settingsPath, err := config.Path()
		if err != nil {
			t.Fatalf("config.Path: %v", err)
		}
		if err := config.SaveTo(settingsPath, config.Settings{DefaultAgent: "claude"}); err != nil {
			t.Fatalf("SaveTo seed: %v", err)
		}
		beforeBytes, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("read before: %v", err)
		}

		if _, err := srv.MarkSetupChecksReviewed(t.Context(), connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{
			RepoId:        "repo-1",
			WorkspacePath: repoDir,
		})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("both selectors: code = %v (err=%v), want InvalidArgument", connect.CodeOf(err), err)
		}

		if _, err := srv.MarkSetupChecksReviewed(t.Context(), connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{
			RepoId: "unknown-repo",
		})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("unknown repo_id: code = %v (err=%v), want NotFound", connect.CodeOf(err), err)
		}

		afterBytes, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("read after: %v", err)
		}
		if !bytes.Equal(beforeBytes, afterBytes) {
			t.Fatal("settings.json changed on refused MarkSetupChecksReviewed calls")
		}
	})

	t.Run("corrupt settings file on ListSetupChecks does not error and marks actionable checks new", func(t *testing.T) {
		repoDir := t.TempDir()
		srv, _, _ := newSetupCheckTestServer(t, repoDir)
		srv.setupProbes.GHAuth = func(context.Context) *pb.RepairDoctorCheck {
			return &pb.RepairDoctorCheck{Name: "github auth", Ok: false, Detail: "not authenticated; run gh auth login"}
		}

		settingsPath, err := config.Path()
		if err != nil {
			t.Fatalf("config.Path: %v", err)
		}
		const corrupt = "{ not valid json"
		if err := os.WriteFile(settingsPath, []byte(corrupt), 0o600); err != nil {
			t.Fatalf("write corrupt settings: %v", err)
		}

		resp, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: repoDir}))
		if err != nil {
			t.Fatalf("ListSetupChecks on corrupt settings: %v", err)
		}
		if resp.Msg.GetMachineReviewedAt() != nil {
			t.Fatalf("machine_reviewed_at = %v, want nil", resp.Msg.GetMachineReviewedAt())
		}
		if resp.Msg.GetRepoReviewedAt() != nil {
			t.Fatalf("repo_reviewed_at = %v, want nil", resp.Msg.GetRepoReviewedAt())
		}
		gh := findProtoCheck(t, resp.Msg.GetChecks(), "gh-auth")
		if gh.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING || !gh.GetIsNew() {
			t.Fatalf("gh-auth = (status=%v, is_new=%v), want (MISSING, true)", gh.GetStatus(), gh.GetIsNew())
		}
		nodeCheck := findProtoCheck(t, resp.Msg.GetChecks(), "node-on-daemon-path")
		if nodeCheck.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK || nodeCheck.GetIsNew() {
			t.Fatalf("node-on-daemon-path = (status=%v, is_new=%v), want (OK, false)", nodeCheck.GetStatus(), nodeCheck.GetIsNew())
		}
	})

	t.Run("production read-path round trip with seeded review omitting one actionable check", func(t *testing.T) {
		repoDir := t.TempDir()
		srv, _, _ := newSetupCheckTestServer(t, repoDir)
		srv.setupProbes.GHAuth = func(context.Context) *pb.RepairDoctorCheck {
			return &pb.RepairDoctorCheck{Name: "github auth", Ok: false, Detail: "not authenticated; run gh auth login"}
		}
		origLookPath := srv.setupProbes.LookPath
		srv.setupProbes.LookPath = func(name string) (string, error) {
			if name == "node" {
				return "", &exec.Error{Name: "node", Err: exec.ErrNotFound}
			}
			return origLookPath(name)
		}

		settingsPath, err := config.Path()
		if err != nil {
			t.Fatalf("config.Path: %v", err)
		}
		seededMachineIDs := make([]string, 0, len(wantMachineIDs)-1)
		for _, id := range wantMachineIDs {
			if id == "gh-auth" {
				continue
			}
			seededMachineIDs = append(seededMachineIDs, id)
		}
		seededAt := time.Date(2026, 11, 20, 12, 30, 0, 0, time.UTC)
		var settings config.Settings
		settings.SetupDecisions.MarkMachineReviewed(seededMachineIDs, seededAt)
		settings.SetupDecisions.MarkRepoReviewed("repo-1", wantRepoIDs, seededAt)
		if err := config.SaveTo(settingsPath, settings); err != nil {
			t.Fatalf("SaveTo seeded review: %v", err)
		}

		before, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: repoDir}))
		if err != nil {
			t.Fatalf("ListSetupChecks before mark: %v", err)
		}
		if before.Msg.GetMachineReviewedAt() == nil || !before.Msg.GetMachineReviewedAt().AsTime().Equal(seededAt) {
			t.Fatalf("machine_reviewed_at = %v, want %v", before.Msg.GetMachineReviewedAt(), seededAt)
		}
		if before.Msg.GetRepoReviewedAt() == nil || !before.Msg.GetRepoReviewedAt().AsTime().Equal(seededAt) {
			t.Fatalf("repo_reviewed_at = %v, want %v", before.Msg.GetRepoReviewedAt(), seededAt)
		}

		var newIDs []string
		for _, c := range before.Msg.GetChecks() {
			if c.GetIsNew() {
				newIDs = append(newIDs, c.GetId())
			}
		}
		if !slices.Equal(newIDs, []string{"gh-auth"}) {
			t.Fatalf("is_new checks before mark = %v, want [gh-auth]", newIDs)
		}
		nodeBefore := findProtoCheck(t, before.Msg.GetChecks(), "node-on-daemon-path")
		if nodeBefore.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING || nodeBefore.GetIsNew() {
			t.Fatalf("node-on-daemon-path before mark = (status=%v, is_new=%v), want (MISSING, false)", nodeBefore.GetStatus(), nodeBefore.GetIsNew())
		}

		markResp, err := srv.MarkSetupChecksReviewed(t.Context(), connect.NewRequest(&pb.MarkSetupChecksReviewedRequest{
			WorkspacePath: repoDir,
		}))
		if err != nil {
			t.Fatalf("MarkSetupChecksReviewed: %v", err)
		}
		markedAt := markResp.Msg.GetReviewedAt().AsTime()

		after, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: repoDir}))
		if err != nil {
			t.Fatalf("ListSetupChecks after mark: %v", err)
		}
		if after.Msg.GetMachineReviewedAt() == nil || !after.Msg.GetMachineReviewedAt().AsTime().Equal(markedAt) {
			t.Fatalf("machine_reviewed_at after mark = %v, want %v", after.Msg.GetMachineReviewedAt(), markedAt)
		}
		if after.Msg.GetRepoReviewedAt() == nil || !after.Msg.GetRepoReviewedAt().AsTime().Equal(markedAt) {
			t.Fatalf("repo_reviewed_at after mark = %v, want %v", after.Msg.GetRepoReviewedAt(), markedAt)
		}
		for _, c := range after.Msg.GetChecks() {
			if c.GetIsNew() {
				t.Errorf("check %q still marked is_new after MarkSetupChecksReviewed", c.GetId())
			}
		}
	})

	t.Run("never-reviewed scope marks actionable checks new while OK and DECLINED are not new", func(t *testing.T) {
		registeredDir := t.TempDir()
		unregisteredDir := t.TempDir()
		srv, _, _ := newSetupCheckTestServer(t, registeredDir)
		srv.setupProbes.GHAuth = func(context.Context) *pb.RepairDoctorCheck {
			return &pb.RepairDoctorCheck{Name: "github auth", Ok: false, Detail: "not authenticated; run gh auth login"}
		}
		origLookPath := srv.setupProbes.LookPath
		srv.setupProbes.LookPath = func(name string) (string, error) {
			if name == "node" {
				return "", &exec.Error{Name: "node", Err: exec.ErrNotFound}
			}
			return origLookPath(name)
		}

		settingsPath, err := config.Path()
		if err != nil {
			t.Fatalf("config.Path: %v", err)
		}
		var settings config.Settings
		settings.SetupDecisions.Decline("node-on-daemon-path", "not needed on this host")
		if err := config.SaveTo(settingsPath, settings); err != nil {
			t.Fatalf("SaveTo: %v", err)
		}

		resp, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: unregisteredDir}))
		if err != nil {
			t.Fatalf("ListSetupChecks: %v", err)
		}
		if resp.Msg.GetMachineReviewedAt() != nil || resp.Msg.GetRepoReviewedAt() != nil {
			t.Fatalf("reviewed_at = (%v, %v), want both nil", resp.Msg.GetMachineReviewedAt(), resp.Msg.GetRepoReviewedAt())
		}
		if gh := findProtoCheck(t, resp.Msg.GetChecks(), "gh-auth"); gh.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING || !gh.GetIsNew() {
			t.Fatalf("gh-auth = (status=%v, is_new=%v), want (MISSING, true)", gh.GetStatus(), gh.GetIsNew())
		}
		if repoCheck := findProtoCheck(t, resp.Msg.GetChecks(), "repo-registered"); repoCheck.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING || !repoCheck.GetIsNew() {
			t.Fatalf("repo-registered = (status=%v, is_new=%v), want (MISSING, true)", repoCheck.GetStatus(), repoCheck.GetIsNew())
		}
		if nodeCheck := findProtoCheck(t, resp.Msg.GetChecks(), "node-on-daemon-path"); nodeCheck.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_DECLINED || nodeCheck.GetIsNew() {
			t.Fatalf("node-on-daemon-path = (status=%v, is_new=%v), want (DECLINED, false)", nodeCheck.GetStatus(), nodeCheck.GetIsNew())
		}
		if tmuxCheck := findProtoCheck(t, resp.Msg.GetChecks(), "tmux-on-daemon-path"); tmuxCheck.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK || tmuxCheck.GetIsNew() {
			t.Fatalf("tmux-on-daemon-path = (status=%v, is_new=%v), want (OK, false)", tmuxCheck.GetStatus(), tmuxCheck.GetIsNew())
		}
	})
}
