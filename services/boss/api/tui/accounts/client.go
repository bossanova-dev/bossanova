package accounts

import (
	"context"
	"errors"

	"github.com/recurser/boss/internal/domain/rpc"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type ActionClient interface {
	UpdateAgentAccount(context.Context, *pb.UpdateAgentAccountRequest) (*pb.AgentAccount, error)
	RemoveAgentAccount(context.Context, string, pb.SyncedAgentAccountRemovalScope) error
}
type EditClient interface {
	ActionClient
	TestAgentAccount(context.Context, string) (*pb.TestAgentAccountResponse, error)
}
type ListClient interface {
	EditClient
	ListAgentAccounts(context.Context, string, bool) ([]*pb.AgentAccount, error)
	ListSessions(context.Context, *pb.ListSessionsRequest, rpc.SessionReadOptions) ([]*pb.Session, error)
}
type RegisterClient interface {
	ListAgentAccounts(context.Context, string, bool) ([]*pb.AgentAccount, error)
	AddAgentAccount(context.Context, *pb.AddAgentAccountRequest) (*pb.AgentAccount, error)
	RefreshAgentAccount(context.Context, *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error)
	TestAgentAccount(context.Context, string) (*pb.TestAgentAccountResponse, error)
	RemoveAgentAccount(context.Context, string, pb.SyncedAgentAccountRemovalScope) error
}

// VendorClient is what the add-a-vendor-key flow needs: the account list (to
// show the pools and their key counts), the add itself, and a probe that says
// whether the running daemon can add a key to a pool by name, so the flow can
// refuse before it asks for a key.
type VendorClient interface {
	ListAgentAccounts(context.Context, string, bool) ([]*pb.AgentAccount, error)
	AddAgentAccount(context.Context, *pb.AddAgentAccountRequest) (*pb.AgentAccount, error)
	SupportsUpstreamPool(context.Context) (bool, error)
}

// errVendorUnavailable is shown when the host's client cannot add vendor keys.
var errVendorUnavailable = errors.New("this connection cannot add a vendor key")
