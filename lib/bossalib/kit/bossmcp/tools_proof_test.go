package bossmcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func callProofTool(t *testing.T, backend Backend, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := newConnectedClient(t, backend, Options{}).CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}

type coreOnly struct{ Backend }

func TestProofHostingTools_Organizations_AC279001(t *testing.T) {
	disabledAt := time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	t.Run("get reports the setting", func(t *testing.T) {
		var asked string
		res := callProofTool(t, &fakeBackend{getProofHosting: func(_ context.Context, req *pb.GetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error) {
			asked = req.GetOrganizationId()
			return &pb.OrganizationProofHosting{IsEnabled: false, DisabledAt: timestamppb.New(disabledAt), DisabledByUserId: "user-owner", IsLinkSharingEnabled: true}, nil
		}}, "get_proof_hosting", map[string]any{"organization_id": "org-1"})
		if res.IsError || asked != "org-1" {
			t.Fatalf("isError=%v asked=%q text=%s", res.IsError, asked, textOf(t, res))
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(textOf(t, res)), &got); err != nil {
			t.Fatal(err)
		}
		if got["is_enabled"] != false || got["disabled_by_user_id"] != "user-owner" || got["is_link_sharing_enabled"] != true || got["disabled_at"] != "2026-11-20T03:00:00Z" {
			t.Fatalf("result = %v", got)
		}
	})
	for _, enabled := range []bool{true, false} {
		t.Run("set never touches link sharing", func(t *testing.T) {
			var sent *pb.SetOrganizationProofHostingRequest
			res := callProofTool(t, &fakeBackend{setProofHosting: func(_ context.Context, req *pb.SetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error) {
				sent = req
				return &pb.OrganizationProofHosting{IsEnabled: req.GetIsEnabled()}, nil
			}}, "set_proof_hosting", map[string]any{"organization_id": "org-1", "is_enabled": enabled})
			if res.IsError || sent == nil {
				t.Fatalf("isError=%v text=%s", res.IsError, textOf(t, res))
			}
			if sent.GetOrganizationId() != "org-1" || sent.GetIsEnabled() != enabled || sent.IsLinkSharingEnabled != nil {
				t.Fatalf("sent %v; want org-1, is_enabled=%v and link sharing left unchanged", sent, enabled)
			}
		})
	}
	t.Run("a member's write is refused with bosso's error", func(t *testing.T) {
		res := callProofTool(t, &fakeBackend{setProofHosting: func(context.Context, *pb.SetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only an organization owner can change proof hosting"))
		}}, "set_proof_hosting", map[string]any{"organization_id": "org-1", "is_enabled": false})
		if !res.IsError || !strings.Contains(textOf(t, res), "only an organization owner") {
			t.Fatalf("isError=%v text=%s", res.IsError, textOf(t, res))
		}
	})
	t.Run("a backend without bosso access names the CLI", func(t *testing.T) {
		for name, args := range map[string]map[string]any{
			"get_proof_hosting": {"organization_id": "org-1"},
			"set_proof_hosting": {"organization_id": "org-1", "is_enabled": true},
		} {
			res := callProofTool(t, coreOnly{&fakeBackend{}}, name, args)
			if !res.IsError || !strings.Contains(textOf(t, res), "boss proof hosting") {
				t.Fatalf("%s: isError=%v text=%s", name, res.IsError, textOf(t, res))
			}
		}
	})
}

func TestProofTools_Organizations_AC279001_NoLinkSharingTool(t *testing.T) {
	tools, err := ToolDefinitions(context.Background(), Options{IncludeHostedTools: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "link_sharing") {
			t.Errorf("tool %s takes a link-sharing argument: %s", tool.Name, raw)
		}
	}
}

func TestOpenProofPage_Sessions_AC279001(t *testing.T) {
	published := time.Date(2026, 11, 27, 9, 30, 0, 0, time.UTC)
	const page = "https://app.example/review/acme/widgets/7?head=bbbb#k=secret-key"
	t.Run("returns the keyed URL", func(t *testing.T) {
		var asked *pb.GetProofPageLinkRequest
		res := callProofTool(t, &fakeBackend{getProofPageLink: func(_ context.Context, req *pb.GetProofPageLinkRequest) (*pb.GetProofPageLinkResponse, error) {
			asked = req
			return &pb.GetProofPageLinkResponse{PageUrl: page, HeadSha: "bbbb", PublishedAt: timestamppb.New(published)}, nil
		}}, "open_proof_page", map[string]any{"repo_id": "repo-1", "pr_number": 7})
		if res.IsError || asked.GetRepoId() != "repo-1" || asked.GetPrNumber() != 7 {
			t.Fatalf("isError=%v asked=%v text=%s", res.IsError, asked, textOf(t, res))
		}
		var got proofPageLinkResult
		if err := json.Unmarshal([]byte(textOf(t, res)), &got); err != nil {
			t.Fatal(err)
		}
		if got != (proofPageLinkResult{PageURL: page, HeadSHA: "bbbb", PublishedAt: "2026-11-27T09:30:00Z"}) {
			t.Fatalf("result = %+v", got)
		}
	})
	t.Run("an unpublished PR is a tool error", func(t *testing.T) {
		res := callProofTool(t, &fakeBackend{getProofPageLink: func(context.Context, *pb.GetProofPageLinkRequest) (*pb.GetProofPageLinkResponse, error) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("this daemon has published no hosted review page for that pull request"))
		}}, "open_proof_page", map[string]any{"repo_id": "repo-1", "pr_number": 7})
		if !res.IsError || !strings.Contains(textOf(t, res), "published no hosted review page") {
			t.Fatalf("isError=%v text=%s", res.IsError, textOf(t, res))
		}
	})
	t.Run("a backend without the key says where it lives", func(t *testing.T) {
		res := callProofTool(t, coreOnly{&fakeBackend{}}, "open_proof_page", map[string]any{"repo_id": "repo-1", "pr_number": 7})
		if !res.IsError || !strings.Contains(textOf(t, res), "boss proof open") {
			t.Fatalf("isError=%v text=%s", res.IsError, textOf(t, res))
		}
	})
}
