package bossmcp

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type RequestDeviceApprovalArgs struct {
	RequestID string `json:"request_id,omitempty" jsonschema:"existing request id to read status instead of starting a join"`
	Label     string `json:"label,omitempty" jsonschema:"label for this daemon when starting a join"`
}

type deviceApprovalResult struct {
	RequestID  string `json:"request_id"`
	ExpiresAt  string `json:"expires_at"`
	ApproveURL string `json:"approve_url"`
	State      string `json:"state"`
	Code       string `json:"code,omitempty"`
}

var errDeviceBackendUnsupported = errors.New("device tools require a local daemon backend")

func registerDeviceReadTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "list_devices",
		Description: "List this daemon's verified roster, fingerprints, membership and recovery-key status. A person approves device trust on a trusted device.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ NoArgs) (*mcp.CallToolResult, any, error) {
		return handleListDevices(ctx, backend)
	})
}

func handleListDevices(ctx context.Context, backend Backend) (*mcp.CallToolResult, any, error) {
	devices, ok := backend.(DeviceBackend)
	if !ok {
		return errorResult(errDeviceBackendUnsupported), nil, nil
	}
	out, err := devices.ListRosterDevices(ctx)
	if err != nil {
		return errorResult(err), nil, nil
	}
	r, err := jsonResult(out)
	return r, nil, err
}

func registerDeviceRequestTool(server *mcp.Server, backend Backend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "request_device_approval",
		Description: "Request approval for this daemon or read status with request_id. Returns an approval URL and comparison code when available. A person must approve on a trusted device; this tool never grants trust.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args RequestDeviceApprovalArgs) (*mcp.CallToolResult, any, error) {
		devices, ok := backend.(DeviceBackend)
		if !ok {
			return errorResult(errDeviceBackendUnsupported), nil, nil
		}
		origin, err := devices.DeviceApprovalOrigin(ctx)
		if err != nil {
			return errorResult(err), nil, nil
		}
		var join *pb.LocalDeviceJoinRequest
		id := strings.TrimSpace(args.RequestID)
		if id != "" {
			res, err := devices.GetDeviceJoinRequest(ctx, &pb.GetLocalDeviceJoinRequestRequest{Id: id})
			if err != nil {
				return errorResult(err), nil, nil
			}
			join = res.GetJoinRequest()
		} else {
			res, err := devices.RequestDeviceJoin(ctx, &pb.RequestDeviceJoinRequest{Label: args.Label})
			if err != nil {
				return errorResult(err), nil, nil
			}
			join = res.GetJoinRequest()
		}
		if join.GetId() == "" || join.GetRequesterPayload() == "" || join.GetExpiresAt() == nil || (id != "" && join.GetId() != id) {
			return errorResult(errors.New("daemon returned an incomplete or mismatched join request")), nil, nil
		}
		link, err := deviceApprovalURL(origin, join.GetRequesterPayload())
		if err != nil {
			return errorResult(err), nil, nil
		}
		r, err := jsonResult(deviceApprovalResult{RequestID: join.Id, ExpiresAt: join.ExpiresAt.AsTime().UTC().Format(time.RFC3339), ApproveURL: link, State: join.State, Code: join.Code})
		return r, nil, err
	})
}

func deviceApprovalURL(origin, payload string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("device approval origin must be an absolute HTTP(S) URL")
	}
	u.Path, u.RawPath, u.RawQuery, u.User, u.Fragment, u.RawFragment = "/devices/approve", "", "", nil, payload, ""
	return u.String(), nil
}
