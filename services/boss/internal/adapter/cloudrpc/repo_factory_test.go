package cloudrpc

import (
	"strings"
	"testing"

	"connectrpc.com/connect"
)

func TestRemoteGetRepoFactoryIsLocalOnly(t *testing.T) {
	t.Parallel()
	got, err := (&RemoteClient{}).GetRepoFactory(t.Context(), "repo-1")
	if got != nil || connect.CodeOf(err) != connect.CodeUnimplemented || !strings.Contains(err.Error(), "only available on a local daemon") {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
