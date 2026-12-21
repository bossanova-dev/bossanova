package daemonrpc

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

var errAccountWriteReached = errors.New("account write reached the daemon")

type accountCapabilityRPC struct {
	capabilityRPC
	writes int
}

func (f *accountCapabilityRPC) AddAgentAccount(context.Context, *connect.Request[pb.AddAgentAccountRequest]) (*connect.Response[pb.AddAgentAccountResponse], error) {
	f.writes++
	return nil, errAccountWriteReached
}

func (f *accountCapabilityRPC) RefreshAgentAccount(context.Context, *connect.Request[pb.RefreshAgentAccountRequest]) (*connect.Response[pb.RefreshAgentAccountResponse], error) {
	f.writes++
	return nil, errAccountWriteReached
}

// A daemon that only stores profiles would reject an add-a-key request as an
// unreadable credential, so the request never reaches one.
func TestLocalClient_AccountWritesRefuseAnAddRequestTheDaemonCannotFill(t *testing.T) {
	add := []byte(`{"kind":"anthropic_compatible_add","name":"deepseek","api_key":"sk-vendor"}`)
	for name, rpc := range map[string]*accountCapabilityRPC{
		"profiles only": {capabilityRPC: capabilityRPC{capabilities: []string{daemoncaps.AgentAccountUpstreamProfile}}},
		"missing":       {capabilityRPC: capabilityRPC{capabilities: []string{daemoncaps.CreateSessionPolicyRef}}},
		"legacy":        {capabilityRPC: capabilityRPC{probeErr: connect.NewError(connect.CodeUnimplemented, errors.New("unknown method"))}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := (&LocalClient{rpc: rpc}).AddAgentAccount(context.Background(), &pb.AddAgentAccountRequest{Provider: "claude", Label: "ds1", Credential: add})
			if connect.CodeOf(err) != connect.CodeUnimplemented || rpc.writes != 0 {
				t.Fatalf("err = %v, writes = %d, want Unimplemented before the write", err, rpc.writes)
			}
		})
	}
	capable := &accountCapabilityRPC{capabilityRPC: capabilityRPC{capabilities: []string{daemoncaps.AgentAccountUpstreamProfile, daemoncaps.AgentAccountUpstreamPool}}}
	if err := writeAdd(&LocalClient{rpc: capable}, add); !errors.Is(err, errAccountWriteReached) {
		t.Fatalf("capable daemon: err = %v, want the write to reach it", err)
	}
}

func writeAdd(c *LocalClient, cred []byte) error {
	_, err := c.AddAgentAccount(context.Background(), &pb.AddAgentAccountRequest{Provider: "claude", Label: "ds1", Credential: cred})
	return err
}

// An older daemon stores a third-party profile as a Claude OAuth token and
// sends the vendor key to Anthropic, so the profile is never sent to one.
func TestLocalClient_AccountWritesRefuseAProfileTheDaemonCannotCarry_Accounts_AC301501(t *testing.T) {
	profile := []byte(`{"kind":"anthropic_compatible","name":"deepseek","api_key":"sk-vendor"}`)
	writes := map[string]func(*LocalClient, []byte) error{
		"add": func(c *LocalClient, cred []byte) error {
			_, err := c.AddAgentAccount(context.Background(), &pb.AddAgentAccountRequest{Provider: "claude", Label: "ds1", Credential: cred})
			return err
		},
		"refresh": func(c *LocalClient, cred []byte) error {
			_, err := c.RefreshAgentAccount(context.Background(), &pb.RefreshAgentAccountRequest{Id: "acct-1", Credential: cred})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			for _, rpc := range []*accountCapabilityRPC{
				{capabilityRPC: capabilityRPC{probeErr: connect.NewError(connect.CodeUnimplemented, errors.New("unknown method"))}},
				{capabilityRPC: capabilityRPC{capabilities: []string{daemoncaps.CreateSessionPolicyRef}}},
			} {
				if err := write(&LocalClient{rpc: rpc}, profile); err == nil || errors.Is(err, errAccountWriteReached) {
					t.Fatalf("err = %v, want a refusal before the write", err)
				}
				if rpc.writes != 0 {
					t.Fatalf("the profile reached a daemon that does not advertise %s", daemoncaps.AgentAccountUpstreamProfile)
				}
			}

			capable := &accountCapabilityRPC{capabilityRPC: capabilityRPC{capabilities: []string{daemoncaps.AgentAccountUpstreamProfile}}}
			if err := write(&LocalClient{rpc: capable}, profile); !errors.Is(err, errAccountWriteReached) {
				t.Fatalf("capable daemon: err = %v, want the write to reach it", err)
			}

			legacy := &accountCapabilityRPC{capabilityRPC: capabilityRPC{probeErr: connect.NewError(connect.CodeUnimplemented, errors.New("unknown method"))}}
			if err := write(&LocalClient{rpc: legacy}, []byte("sk-ant-oat01-token")); !errors.Is(err, errAccountWriteReached) {
				t.Fatalf("OAuth token on a legacy daemon: err = %v, want the write to reach it", err)
			}
			if legacy.probes != 0 {
				t.Fatalf("an OAuth token write probed capabilities %d times", legacy.probes)
			}
		})
	}
}
