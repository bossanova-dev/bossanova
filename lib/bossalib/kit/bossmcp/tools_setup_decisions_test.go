package bossmcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type setupDecisionFakeBackend struct {
	*fakeBackend
	setSetupCheckDecision   func(ctx context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error)
	markSetupChecksReviewed func(ctx context.Context, repoID, workspacePath string) (*pb.MarkSetupChecksReviewedResponse, error)
}

func (s *setupDecisionFakeBackend) SetSetupCheckDecision(ctx context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
	return s.setSetupCheckDecision(ctx, req)
}

func (s *setupDecisionFakeBackend) MarkSetupChecksReviewed(ctx context.Context, repoID, workspacePath string) (*pb.MarkSetupChecksReviewedResponse, error) {
	return s.markSetupChecksReviewed(ctx, repoID, workspacePath)
}

func TestDeclineSetupCheckTool_McpServer_AC272401(t *testing.T) {
	t.Parallel()

	t.Run("registered as non-destructive and idempotent, omitted in read-only mode", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{})
		res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		var found *mcp.Tool
		for _, tool := range res.Tools {
			if tool.Name == "decline_setup_check" {
				found = tool
				break
			}
		}
		if found == nil {
			t.Fatal("decline_setup_check not registered under Options{}")
		}
		if found.Annotations == nil {
			t.Fatal("decline_setup_check has nil annotations")
		}
		if found.Annotations.ReadOnlyHint {
			t.Fatalf("decline_setup_check ReadOnlyHint = true, want false")
		}
		if found.Annotations.DestructiveHint == nil || *found.Annotations.DestructiveHint {
			t.Fatalf("decline_setup_check DestructiveHint = %v, want false", found.Annotations.DestructiveHint)
		}
		if !found.Annotations.IdempotentHint {
			t.Fatalf("decline_setup_check IdempotentHint = false, want true")
		}

		roClient := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		roRes, err := roClient.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools(ReadOnly): %v", err)
		}
		for _, tool := range roRes.Tools {
			if tool.Name == "decline_setup_check" {
				t.Fatal("decline_setup_check must not register under Options{ReadOnly: true}")
			}
		}
	})

	t.Run("decline trims reason, forwards args, and returns proto JSON", func(t *testing.T) {
		var gotReq *pb.SetSetupCheckDecisionRequest
		backend := &setupDecisionFakeBackend{
			fakeBackend: &fakeBackend{},
			setSetupCheckDecision: func(_ context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
				gotReq = req
				return &pb.SetSetupCheckDecisionResponse{
					Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
					WrittenPath: "/tmp/repo/.boss-project.json",
					IsChanged:   true,
				}, nil
			},
		}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "decline_setup_check",
			Arguments: map[string]any{
				"check_id":       "repo-registered",
				"reason":         "  managed elsewhere  ",
				"workspace_path": "/tmp/repo",
			},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}
		if gotReq == nil {
			t.Fatal("backend was not called")
		}
		if gotReq.GetCheckId() != "repo-registered" ||
			gotReq.GetAction() != pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE ||
			gotReq.GetReason() != "managed elsewhere" ||
			gotReq.GetWorkspacePath() != "/tmp/repo" ||
			gotReq.GetRepoId() != "" {
			t.Fatalf("unexpected request: %+v", gotReq)
		}

		var payload map[string]any
		if err := json.Unmarshal([]byte(textOf(t, res)), &payload); err != nil {
			t.Fatalf("unmarshal result: %v\n%s", err, textOf(t, res))
		}
		if payload["scope"] != "SETUP_CHECK_DECISION_SCOPE_REPO" ||
			payload["written_path"] != "/tmp/repo/.boss-project.json" ||
			payload["is_changed"] != true {
			t.Fatalf("unexpected payload: %+v", payload)
		}
	})

	t.Run("undo sends CLEAR with empty reason and emits is_changed false on no-op", func(t *testing.T) {
		var gotReq *pb.SetSetupCheckDecisionRequest
		backend := &setupDecisionFakeBackend{
			fakeBackend: &fakeBackend{},
			setSetupCheckDecision: func(_ context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
				gotReq = req
				return &pb.SetSetupCheckDecisionResponse{
					Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE,
					WrittenPath: "",
					IsChanged:   false,
				}, nil
			},
		}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "decline_setup_check",
			Arguments: map[string]any{
				"check_id": "gh-auth",
				"undo":     true,
				"repo_id":  "repo-1",
			},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}
		if gotReq.GetAction() != pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR ||
			gotReq.GetReason() != "" ||
			gotReq.GetRepoId() != "repo-1" {
			t.Fatalf("unexpected request: %+v", gotReq)
		}

		var payload map[string]any
		if err := json.Unmarshal([]byte(textOf(t, res)), &payload); err != nil {
			t.Fatalf("unmarshal result: %v\n%s", err, textOf(t, res))
		}
		if payload["scope"] != "SETUP_CHECK_DECISION_SCOPE_MACHINE" ||
			payload["written_path"] != "" ||
			payload["is_changed"] != false {
			t.Fatalf("unexpected payload: %+v", payload)
		}
	})

	t.Run("backend error returns IsError", func(t *testing.T) {
		backend := &setupDecisionFakeBackend{
			fakeBackend: &fakeBackend{},
			setSetupCheckDecision: func(_ context.Context, _ *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
				return nil, errors.New("unknown or non-declinable setup check")
			},
		}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "decline_setup_check",
			Arguments: map[string]any{"check_id": "unknown", "reason": "nope"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), "unknown or non-declinable setup check") {
			t.Fatalf("result = (isError=%v, text=%q), want backend error", res.IsError, textOf(t, res))
		}
	})

	t.Run("unsupported backend returns IsError", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "decline_setup_check",
			Arguments: map[string]any{"check_id": "gh-auth", "reason": "no github"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), errSetupDecisionsUnsupported.Error()) {
			t.Fatalf("result = (isError=%v, text=%q), want unsupported error", res.IsError, textOf(t, res))
		}
	})
}

func TestMarkSetupChecksReviewedTool_McpServer_AC275301(t *testing.T) {
	t.Parallel()

	t.Run("registered as non-destructive and idempotent, omitted in read-only mode", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{})
		res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		var found *mcp.Tool
		for _, tool := range res.Tools {
			if tool.Name == "mark_setup_checks_reviewed" {
				found = tool
				break
			}
		}
		if found == nil {
			t.Fatal("mark_setup_checks_reviewed not registered under Options{}")
		}
		if found.Annotations == nil {
			t.Fatal("mark_setup_checks_reviewed has nil annotations")
		}
		if found.Annotations.ReadOnlyHint {
			t.Fatalf("mark_setup_checks_reviewed ReadOnlyHint = true, want false")
		}
		if found.Annotations.DestructiveHint == nil || *found.Annotations.DestructiveHint {
			t.Fatalf("mark_setup_checks_reviewed DestructiveHint = %v, want false", found.Annotations.DestructiveHint)
		}
		if !found.Annotations.IdempotentHint {
			t.Fatalf("mark_setup_checks_reviewed IdempotentHint = false, want true")
		}

		roClient := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		roRes, err := roClient.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools(ReadOnly): %v", err)
		}
		for _, tool := range roRes.Tools {
			if tool.Name == "mark_setup_checks_reviewed" {
				t.Fatal("mark_setup_checks_reviewed must not register under Options{ReadOnly: true}")
			}
		}
	})

	t.Run("forwards trimmed repo_id and workspace_path and returns proto JSON", func(t *testing.T) {
		reviewedAt := time.Date(2026, 11, 28, 4, 0, 0, 0, time.UTC)
		var gotRepoID, gotWorkspacePath string
		backend := &setupDecisionFakeBackend{
			fakeBackend: &fakeBackend{},
			markSetupChecksReviewed: func(_ context.Context, repoID, workspacePath string) (*pb.MarkSetupChecksReviewedResponse, error) {
				gotRepoID = repoID
				gotWorkspacePath = workspacePath
				return &pb.MarkSetupChecksReviewedResponse{
					ReviewedAt:         timestamppb.New(reviewedAt),
					RepoId:             "repo-1",
					ReviewedCheckCount: 7,
					WrittenPath:        "/tmp/settings.json",
				}, nil
			},
		}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "mark_setup_checks_reviewed",
			Arguments: map[string]any{
				"repo_id":        "  repo-1  ",
				"workspace_path": "  /tmp/repo  ",
			},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}
		if gotRepoID != "repo-1" || gotWorkspacePath != "/tmp/repo" {
			t.Fatalf("forwarded = (%q, %q), want (%q, %q)", gotRepoID, gotWorkspacePath, "repo-1", "/tmp/repo")
		}

		var payload map[string]any
		if err := json.Unmarshal([]byte(textOf(t, res)), &payload); err != nil {
			t.Fatalf("unmarshal result: %v\n%s", err, textOf(t, res))
		}
		if payload["reviewed_at"] != reviewedAt.Format(time.RFC3339) ||
			payload["repo_id"] != "repo-1" ||
			payload["reviewed_check_count"] != float64(7) ||
			payload["written_path"] != "/tmp/settings.json" {
			t.Fatalf("unexpected payload: %+v", payload)
		}
	})

	t.Run("list_setup_checks carries is_new true and false", func(t *testing.T) {
		machineAt := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
		backend := &setupCheckFakeBackend{
			fakeBackend: &fakeBackend{},
			listSetupChecks: func(_ context.Context, _, _ string) (*pb.ListSetupChecksResponse, error) {
				return &pb.ListSetupChecksResponse{
					Checks: []*pb.SetupCheck{
						{
							Id:     "gh-auth",
							Area:   pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE,
							Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING,
							Title:  "GitHub CLI authenticated",
							IsNew:  true,
						},
						{
							Id:     "node-on-daemon-path",
							Area:   pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE,
							Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK,
							Title:  "Node.js on daemon PATH",
							IsNew:  false,
						},
					},
					MachineReviewedAt: timestamppb.New(machineAt),
				}, nil
			},
		}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "list_setup_checks",
			Arguments: map[string]any{},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}

		var payload struct {
			Checks            []map[string]any `json:"checks"`
			MachineReviewedAt string           `json:"machine_reviewed_at"`
		}
		if err := json.Unmarshal([]byte(textOf(t, res)), &payload); err != nil {
			t.Fatalf("unmarshal result: %v\n%s", err, textOf(t, res))
		}
		if len(payload.Checks) != 2 {
			t.Fatalf("checks count = %d, want 2", len(payload.Checks))
		}
		if got, ok := payload.Checks[0]["is_new"]; !ok || got != true {
			t.Fatalf("check[0] is_new = (%v, present=%v), want (true, true)", got, ok)
		}
		if got, ok := payload.Checks[1]["is_new"]; !ok || got != false {
			t.Fatalf("check[1] is_new = (%v, present=%v), want (false, true) (EmitDefaultValues)", got, ok)
		}
		if payload.MachineReviewedAt != machineAt.Format(time.RFC3339) {
			t.Fatalf("machine_reviewed_at = %q, want %q", payload.MachineReviewedAt, machineAt.Format(time.RFC3339))
		}
	})

	t.Run("backend error returns IsError", func(t *testing.T) {
		backend := &setupDecisionFakeBackend{
			fakeBackend: &fakeBackend{},
			markSetupChecksReviewed: func(_ context.Context, _, _ string) (*pb.MarkSetupChecksReviewedResponse, error) {
				return nil, errors.New("set at most one of repo_id or workspace_path")
			},
		}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "mark_setup_checks_reviewed",
			Arguments: map[string]any{
				"repo_id":        "repo-1",
				"workspace_path": "/tmp/repo",
			},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), "set at most one of repo_id or workspace_path") {
			t.Fatalf("result = (isError=%v, text=%q), want backend error", res.IsError, textOf(t, res))
		}
	})

	t.Run("unsupported backend returns IsError", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "mark_setup_checks_reviewed",
			Arguments: map[string]any{},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), errSetupDecisionsUnsupported.Error()) {
			t.Fatalf("result = (isError=%v, text=%q), want unsupported error", res.IsError, textOf(t, res))
		}
	})
}
