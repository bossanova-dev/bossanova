package upstream

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// A profile credential needs only its kind to be refused; the rest of the blob
// is irrelevant to the cloud path.
var cloudProfileCredential = []byte(`{"kind":"anthropic_compatible","name":"deepseek","api_key":"sk-vendor"}`)

func TestCommandHandlerAdapter_cloudRefusesThirdPartyProfiles_Accounts_AC301501(t *testing.T) {
	t.Run("add", func(t *testing.T) {
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		_, err := adapter.AddAgentAccount(context.Background(), &pb.AddAgentAccountCommand{
			Provider: "claude", Label: "ds", Credential: cloudProfileCredential,
		})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("err = %v, want FailedPrecondition", err)
		}
		if fake.lastAddAccount != nil {
			t.Fatal("the profile reached the daemon's add handler")
		}
	})
	t.Run("refresh", func(t *testing.T) {
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		_, err := adapter.RefreshAgentAccount(context.Background(), &pb.RefreshAgentAccountCommand{
			Id: "acc-1", Credential: cloudProfileCredential,
		})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("err = %v, want FailedPrecondition", err)
		}
		if fake.lastRefreshAcct != nil {
			t.Fatal("the profile reached the daemon's refresh handler")
		}
	})
	t.Run("a profile with trailing bytes", func(t *testing.T) {
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		_, err := adapter.AddAgentAccount(context.Background(), &pb.AddAgentAccountCommand{
			Provider: "claude", Label: "ds", Credential: append(append([]byte(nil), cloudProfileCredential...), " x"...),
		})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.lastAddAccount != nil {
			t.Fatalf("err = %v, forwarded = %v; want FailedPrecondition and nothing forwarded", err, fake.lastAddAccount != nil)
		}
	})
	t.Run("an OAuth token still passes", func(t *testing.T) {
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		if _, err := adapter.AddAgentAccount(context.Background(), &pb.AddAgentAccountCommand{
			Provider: "claude", Label: "work", Credential: []byte("sk-ant-oat01-token"),
		}); err != nil {
			t.Fatalf("AddAgentAccount: %v", err)
		}
		if string(fake.lastAddAccount.GetCredential()) != "sk-ant-oat01-token" {
			t.Fatalf("forwarded credential = %q", fake.lastAddAccount.GetCredential())
		}
	})
}
