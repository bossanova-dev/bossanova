package repo

import (
	"context"
	"errors"
	"os"

	"github.com/recurser/boss/internal/adapter/cloudrpc"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/api/cli/skills"
	daemonrpc "github.com/recurser/boss/internal/adapter/daemonrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/spf13/cobra"
)

// Client is the daemon surface consumed by repository and project commands.
type Client interface {
	skills.Client
	projectconfig.LocalReader
	projectconfig.LocalWriter
	RemoveRepo(ctx context.Context, id string, shouldDiscardFiles bool) error
	RefreshRepoOrigin(context.Context, string) (*pb.RefreshRepoOriginResponse, error)
	MoveRepo(context.Context, string, string) (*pb.MoveRepoResponse, error)
	GetRepoFactory(context.Context, string) (*pb.GetRepoFactoryResponse, error)
	GetMergeOrder(context.Context, string) (*pb.GetMergeOrderResponse, error)
	RunMergeOrder(context.Context, *pb.RunMergeOrderRequest) (*pb.MergeOrder, error)
}

// DaemonProfile identifies the local daemon's persisted state and socket.
type DaemonProfile struct{ SettingsPath, AppDataDir, SocketPath string }

// Options connects command groups to process-owned dependencies.
type Options struct {
	Profile       func() (DaemonProfile, error)
	CloudRemote   func(*cobra.Command, error) (*cloudrpc.RemoteClient, error)
	LaunchRepoAdd func(*cobra.Command, string) error
	// Getenv defaults to os.Getenv.
	Getenv func(string) string
}

// Group owns independent repository and project command trees.
type Group struct {
	newClient           cliutil.ClientFactory[Client]
	options             Options
	newProjectExportEnv func() projectExportEnv
	newProjectApplyEnv  func() projectApplyEnv
}

// New constructs repository and project commands with caller-owned factories.
func New(factory cliutil.ClientFactory[Client], options Options) *Group {
	if options.Getenv == nil {
		options.Getenv = os.Getenv
	}
	g := &Group{newClient: factory, options: options}
	g.newProjectExportEnv = g.defaultProjectExportEnv
	g.newProjectApplyEnv = g.defaultProjectApplyEnv
	return g
}

// ExitStatus reads the project command's explicit status without treating arbitrary process errors as project statuses.
func ExitStatus(err error) int {
	var coded *projectExitError
	if errors.As(err, &coded) {
		return coded.code
	}
	return 1
}

func remoteURL(cmd *cobra.Command) string {
	if cmd == nil || cmd.Root() == nil {
		return ""
	}
	v, _ := cmd.Root().Flags().GetString("remote")
	return v
}
func hostDestination(cmd *cobra.Command) string {
	if cmd == nil || cmd.Root() == nil {
		return ""
	}
	v, _ := cmd.Root().Flags().GetString("host")
	return v
}

var _ Client = (*daemonrpc.LocalClient)(nil)
