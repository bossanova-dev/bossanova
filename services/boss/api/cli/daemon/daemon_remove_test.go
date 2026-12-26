package daemon

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type removeCloud struct {
	removed                 []string
	statusErr, connectedErr error
}

func (c *removeCloud) GetCloudAccessStatus(context.Context) (*pb.CloudAccessStatus, error) {
	if c.statusErr != nil {
		return nil, c.statusErr
	}
	return &pb.CloudAccessStatus{Daemons: []*pb.OrganizationDaemon{{DaemonId: "d-offline", Hostname: "attic"}}}, nil
}

func (c *removeCloud) ListDaemons(context.Context, string) ([]*pb.DaemonInfo, error) {
	if c.connectedErr != nil {
		return nil, c.connectedErr
	}
	return []*pb.DaemonInfo{{DaemonId: "d-live", Hostname: "desk"}}, nil
}

func (c *removeCloud) RemoveDaemon(_ context.Context, id string) error {
	c.removed = append(c.removed, id)
	return nil
}

var errCloudDown = errors.New("cloud down")

func TestDaemonRemove(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		args        []string
		stdin       string
		isTerminal  bool
		wantRemoved string
		wantOut     string
		wantErr     string
		statusErr   error
		liveErr     error
	}{
		{name: "offline machine by name with --yes", args: []string{"attic", "--yes"}, wantRemoved: "d-offline", wantOut: "Removed attic."},
		{name: "confirmed at the prompt", args: []string{"desk"}, stdin: "y\n", isTerminal: true, wantRemoved: "d-live", wantOut: "Remove desk (d-live)?"},
		{name: "declined at the prompt", args: []string{"desk"}, stdin: "\n", isTerminal: true, wantOut: "Cancelled."},
		{name: "no terminal and no --yes", args: []string{"desk"}, stdin: "y\n", wantErr: "pass --yes"},
		{name: "unknown machine", args: []string{"laptop", "--yes"}, wantErr: `no machine "laptop"`},
		{name: "connected machine without the cloud status", args: []string{"desk", "--yes"}, statusErr: errCloudDown, wantRemoved: "d-live", wantOut: "offline machines"},
		{name: "offline machine without the connected list", args: []string{"attic", "--yes"}, liveErr: errCloudDown, wantRemoved: "d-offline", wantOut: "connected machines"},
		{name: "not found in the part that was read", args: []string{"attic", "--yes"}, statusErr: errCloudDown, wantErr: "could not be read"},
		{name: "neither list can be read", args: []string{"desk", "--yes"}, statusErr: errCloudDown, liveErr: errCloudDown, wantErr: "list your machines"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cloud := &removeCloud{statusErr: tc.statusErr, connectedErr: tc.liveErr}
			deps := New(nil,
				func(*cobra.Command) (CloudClient, error) { return cloud, nil },
				func() bool { return tc.isTerminal })
			cmd := deps.Command()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetIn(strings.NewReader(tc.stdin))
			cmd.SetArgs(append([]string{"remove"}, tc.args...))

			err := cmd.ExecuteContext(t.Context())

			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("error = %v", err)
			}
			if got := strings.Join(cloud.removed, ","); got != tc.wantRemoved {
				t.Errorf("removed %q, want %q", got, tc.wantRemoved)
			}
			if !strings.Contains(out.String(), tc.wantOut) {
				t.Errorf("output %q, want it to contain %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestDaemonRemoveWithoutALogin(t *testing.T) {
	t.Parallel()

	deps := New(nil,
		func(*cobra.Command) (CloudClient, error) { return nil, ErrNotLoggedIn },
		func() bool { return false })
	cmd := deps.Command()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"remove", "desk", "--yes"})

	if err := cmd.ExecuteContext(t.Context()); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("error = %v, want %v", err, ErrNotLoggedIn)
	}
}
