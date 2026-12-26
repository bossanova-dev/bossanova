package upstream

import (
	"context"
	"crypto/ed25519"
	"time"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/apiversion"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

// revokeTimeout bounds the call a logout makes, dial included. It is under the
// time the CLI waits for the daemon's answer.
const revokeTimeout = 3 * time.Second

// RevokeSessionToken asks the orchestrator to refuse token from now on. It
// dials a connection of its own, because a logout has closed the shared one,
// and closes it afterwards. identityKey signs the request when there is one.
// A token the orchestrator already refuses counts as revoked; an orchestrator
// too old to know the call answers an error.
func RevokeSessionToken(ctx context.Context, orchestratorURL string, identityKey ed25519.PrivateKey, token string) error {
	httpClient := BuildUpstreamHTTPClient(orchestratorURL)
	defer closeTransportConnections(httpClient.Transport)
	if identityKey != nil {
		signing, err := NewDeviceSigningTransport(orchestratorURL, identityKey, httpClient.Transport)
		if err != nil {
			return err
		}
		httpClient.Transport = signing
	}
	client := bossanovav1connect.NewOrchestratorServiceClient(httpClient, orchestratorURL,
		connect.WithInterceptors(apiversion.ClientInterceptor(apiversion.DefaultRegistry().Current())))
	ctx, cancel := context.WithTimeout(ctx, revokeTimeout)
	defer cancel()
	req := connect.NewRequest(&pb.RevokeDaemonTokenRequest{})
	req.Header().Set("Authorization", "Bearer "+token)
	if _, err := client.RevokeDaemonToken(ctx, req); err != nil && connect.CodeOf(err) != connect.CodeUnauthenticated {
		return err
	}
	return nil
}
