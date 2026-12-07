package cloudrpc

import (
	"context"
	"net/http"
	"os"

	"github.com/recurser/boss/internal/adapter/rpcerror"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/auth"
	"github.com/recurser/bossalib/apiversion"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

// defaultReportURL is the production bosso instance that ctrl+g submissions
// reach when BOSS_REPORT_URL is unset. Override for local testing.
const defaultReportURL = "https://orchestrator.bossanova.dev"

// NewReportClient builds a Connect client for the ReportBug RPC on the bosso
// instance named by $BOSS_REPORT_URL, or defaultReportURL when unset.
//
// Auth is opportunistic and scoped to known Bossanova Cloud orchestrators:
// when mgr is non-nil and mgr.AccessTokenFor succeeds for baseURL, the token
// is attached as a Bearer header via the existing authInterceptor so bosso
// can record the caller's WorkOS identity. Other BOSS_REPORT_URL values and
// any auth failure (no tokens, expired + unrefreshable, keyring decrypt
// error, or environment mismatch) submit anonymously — ReportBug is
// unauthenticated by design.
func NewReportClient(ctx context.Context, mgr *auth.Manager) (bossanovav1connect.OrchestratorServiceClient, error) {
	baseURL := os.Getenv("BOSS_REPORT_URL")
	if baseURL == "" {
		baseURL = defaultReportURL
	}

	// Always stamp the API version this client was built against, even for
	// anonymous ReportBug submissions, so the server negotiates compatibly.
	opts := []connect.ClientOption{
		connect.WithProtoJSON(),
		connect.WithInterceptors(apiversion.ClientInterceptor(apiversion.DefaultRegistry().Current())),
	}
	if mgr != nil {
		if token, err := mgr.AccessTokenFor(ctx, baseURL); err == nil && token != "" {
			opts = append(opts, connect.WithInterceptors(newAuthInterceptor(token)))
		}
	}

	return bossanovav1connect.NewOrchestratorServiceClient(&http.Client{Transport: LocalDeviceSigningTransport(baseURL)}, baseURL, opts...), nil
}

// ReportBug submits a report without exposing transport request wrappers.
func ReportBug(ctx context.Context, c bossanovav1connect.OrchestratorServiceClient, req *pb.ReportBugRequest) (*pb.ReportBugResponse, error) {
	resp, err := c.ReportBug(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg, nil
}
