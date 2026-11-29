package bossmcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errSetupDecisionsUnsupported = fmt.Errorf("setup check decisions are not supported by this backend")

type DeclineSetupCheckArgs struct {
	CheckID       string `json:"check_id" jsonschema:"setup check id"`
	Reason        string `json:"reason,omitempty" jsonschema:"why declined (required unless undo)"`
	Undo          bool   `json:"undo,omitempty" jsonschema:"clear an existing decline"`
	RepoID        string `json:"repo_id,omitempty" jsonschema:"registered repo id"`
	WorkspacePath string `json:"workspace_path,omitempty" jsonschema:"repository checkout path"`
}

type MarkSetupChecksReviewedArgs struct {
	RepoID        string `json:"repo_id,omitempty" jsonschema:"registered repo id"`
	WorkspacePath string `json:"workspace_path,omitempty" jsonschema:"repository checkout path"`
}

func registerSetupDecisionTools(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "decline_setup_check",
		Description: "Decline a setup check or clear a decline (undo:true). Machine checks write settings; repo checks write .boss-project.json.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), IdempotentHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args DeclineSetupCheckArgs) (*mcp.CallToolResult, any, error) {
		return declineSetupCheck(ctx, backend, args)
	})

	addTool(server, opts, &mcp.Tool{
		Name:        "mark_setup_checks_reviewed",
		Description: "Mark setup checks reviewed for the machine and optional repo; clears is_new until new checks are added.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args MarkSetupChecksReviewedArgs) (*mcp.CallToolResult, any, error) {
		return markSetupChecksReviewed(ctx, backend, args)
	})
}

func declineSetupCheck(ctx context.Context, backend Backend, args DeclineSetupCheckArgs) (*mcp.CallToolResult, any, error) {
	sb, ok := backend.(SetupDecisionBackend)
	if !ok {
		return errorResult(errSetupDecisionsUnsupported), nil, nil
	}
	action := pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE
	reason := strings.TrimSpace(args.Reason)
	if args.Undo {
		action = pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR
		reason = ""
	}
	resp, err := sb.SetSetupCheckDecision(ctx, &pb.SetSetupCheckDecisionRequest{
		CheckId:       strings.TrimSpace(args.CheckID),
		Action:        action,
		Reason:        reason,
		RepoId:        strings.TrimSpace(args.RepoID),
		WorkspacePath: strings.TrimSpace(args.WorkspacePath),
	})
	if err != nil {
		return errorResult(err), nil, nil
	}
	if resp == nil {
		resp = &pb.SetSetupCheckDecisionResponse{}
	}
	return hostedResult(hostedMessageJSON(resp))
}

func markSetupChecksReviewed(ctx context.Context, backend Backend, args MarkSetupChecksReviewedArgs) (*mcp.CallToolResult, any, error) {
	sb, ok := backend.(SetupDecisionBackend)
	if !ok {
		return errorResult(errSetupDecisionsUnsupported), nil, nil
	}
	resp, err := sb.MarkSetupChecksReviewed(ctx, strings.TrimSpace(args.RepoID), strings.TrimSpace(args.WorkspacePath))
	if err != nil {
		return errorResult(err), nil, nil
	}
	if resp == nil {
		resp = &pb.MarkSetupChecksReviewedResponse{}
	}
	return hostedResult(hostedMessageJSON(resp))
}
