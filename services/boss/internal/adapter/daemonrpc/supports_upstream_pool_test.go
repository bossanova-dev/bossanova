package daemonrpc

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/kit/daemoncaps"
)

// A daemon that cannot add a key to a pool by name is an answer the screen
// shows before it asks for a key; only a failed probe is an error.
func TestLocalClient_SupportsUpstreamPool(t *testing.T) {
	cases := map[string]struct {
		rpc     *capabilityRPC
		want    bool
		wantErr bool
	}{
		"advertised":    {rpc: &capabilityRPC{capabilities: []string{daemoncaps.AgentAccountUpstreamPool}}, want: true},
		"profiles only": {rpc: &capabilityRPC{capabilities: []string{daemoncaps.AgentAccountUpstreamProfile}}},
		"legacy daemon": {rpc: &capabilityRPC{probeErr: connect.NewError(connect.CodeUnimplemented, errors.New("unknown method"))}},
		"probe fails":   {rpc: &capabilityRPC{probeErr: connect.NewError(connect.CodeUnavailable, errors.New("down"))}, wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := (&LocalClient{rpc: tc.rpc}).SupportsUpstreamPool(context.Background())
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("SupportsUpstreamPool() = %v, %v; want %v, error=%v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
