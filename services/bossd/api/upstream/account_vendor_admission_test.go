package upstream

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

// vendorKeyMarker is a distinctive fake vendor key: any place it shows up
// outside the sealed body and the daemon's own add handler is a leak.
const vendorKeyMarker = "sk-VENDOR-KEY-MARKER-7f3a9c"

func vendorAddCredential() []byte {
	return []byte(`{"kind":"anthropic_compatible_add","preset":"zai","model":"glm-5.4","api_key":"` + vendorKeyMarker + `"}`)
}

// sealedVendorAdd is the command bosso relays for the web's sealed add: headers
// only, the label and key inside a body sealed under the user's key.
func sealedVendorAdd(t *testing.T) *pb.OrchestratorCommand {
	t.Helper()
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "user-1", KeyVersion: 1}
	sealed, err := envelope.Seal(&pb.ProxyAddAgentAccountRequest{Provider: "claude", Label: "work key", Credential: vendorAddCredential()},
		ref, []string{"provider"}, cloudBodySealer{key: sealKeyUser})
	if err != nil {
		t.Fatal(err)
	}
	return &pb.OrchestratorCommand{CommandId: "c-vendor-add", Cmd: &pb.OrchestratorCommand_AddAccount{AddAccount: &pb.AddAgentAccountCommand{
		Provider: "claude", Priority: 1, SealedBody: sealed.GetSealedBody(),
	}}}
}

func unsealedVendorAdd() *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{CommandId: "c-vendor-plain", Cmd: &pb.OrchestratorCommand_AddAccount{AddAccount: &pb.AddAgentAccountCommand{
		Provider: "claude", Label: "work key", Credential: vendorAddCredential(),
	}}}
}

func vendorClient(encryption bool) (*StreamClient, *fakeCommandHandler) {
	c, handler, _ := sealingClient()
	handler.addAccountResult = &pb.AddAgentAccountResponse{Account: &pb.AgentAccount{Id: "acct-1", Provider: "claude", UpstreamName: "zai"}}
	c.hostname = "mac-mini"
	c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: encryption}
	return c, handler
}

// errorText is a refusal's text whether the daemon sent it plain or sealed.
func errorText(t *testing.T, res *pb.CommandResult) string {
	t.Helper()
	if res.GetSealedError() != nil {
		opened, err := envelope.Open(res.GetSealedError(), commandErrorIdentityFields, cloudBodySealer{key: sealKeyUser})
		if err != nil {
			t.Fatalf("open the sealed refusal under the user's key: %v", err)
		}
		return opened.GetError()
	}
	return res.GetError()
}

func assertNoKey(t *testing.T, what string, msg proto.Message) {
	t.Helper()
	raw, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(vendorKeyMarker)) {
		t.Fatalf("%s carries the vendor key", what)
	}
}

// With encryption required, a signed add whose body is sealed reaches the add
// handler with the key inside, and nothing that leaves the daemon for bosso (the
// result, its error) carries it.
func TestVendorAddOverSealedPath_Accounts_AC301540(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ownerPub, ownerKey := viewerCommandTestKeyPair(0x61)
	c, handler := vendorClient(true)
	c.deviceRoster = stubEnrolledRoster{hasOther: true}
	c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
		"owner": {ViewerDeviceID: "owner", SigningPublicKey: ownerPub},
	}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))

	relayed := sealedVendorAdd(t)
	signed := proto.CloneOf(relayed)
	signed.CommandId = ""
	cmd := signTestViewerCommand(t, ownerKey, "daemon", "owner", bytes.Repeat([]byte{7}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
	assertNoKey(t, "the command bosso relays", cmd)

	res := dispatchResult(t, c, cmd)
	if !res.GetOk() {
		t.Fatalf("result = %+v, want a sealed vendor add to succeed", res)
	}
	got := handler.addAccountCmd
	if got == nil || !bytes.Equal(got.GetCredential(), vendorAddCredential()) || got.GetLabel() != "work key" {
		t.Fatalf("handler got %+v, want the opened key and label", got)
	}
	assertNoKey(t, "the result sent to bosso", res)
}

// A vendor add that did not arrive in a sealed body is refused before the add
// handler or the keyring sees it, with encryption required or off.
func TestVendorAddRefusesAnUnsealedKey_Accounts_AC301541(t *testing.T) {
	t.Run("encryption off", func(t *testing.T) {
		c, handler := vendorClient(false)
		res := dispatchResult(t, c, unsealedVendorAdd())
		if res.GetOk() || errorText(t, res) != daemoncaps.UpstreamAddUnsealedText {
			t.Fatalf("result = %+v, want the unsealed refusal", res)
		}
		if handler.addAccountCmd != nil {
			t.Fatal("an unsealed vendor key reached the add handler")
		}
		assertNoKey(t, "the refusal", res)
	})
	t.Run("encryption required", func(t *testing.T) {
		c, handler := vendorClient(true)
		c.deviceRoster = stubEnrolledRoster{hasOther: true}
		res := dispatchResult(t, c, unsealedVendorAdd())
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED {
			t.Fatalf("result = %+v, want admission to refuse an unsigned, unsealed add", res)
		}
		if handler.addAccountCmd != nil {
			t.Fatal("an unsealed vendor key reached the add handler")
		}
	})
	t.Run("directly past admission", func(t *testing.T) {
		c, handler := vendorClient(true)
		out := make(chan *pb.DaemonEvent, 1)
		ev := c.dispatchAddAccount(t.Context(), "c-direct", unsealedVendorAdd().GetAddAccount(), out)
		res := ev.GetResult()
		if res.GetOk() || errorText(t, res) != daemoncaps.UpstreamAddUnsealedText || handler.addAccountCmd != nil {
			t.Fatalf("result = %+v, handler got %+v; want the unsealed refusal and no add", res, handler.addAccountCmd)
		}
	})
}

// A machine whose Encryption required switch is off refuses a vendor key even
// in a sealed body, and says how to turn the switch on or to use the CLI/TUI.
func TestVendorAddNeedsEncryptionRequired_Accounts_AC301542(t *testing.T) {
	c, handler := vendorClient(false)
	res := dispatchResult(t, c, sealedVendorAdd(t))
	want := daemoncaps.UpstreamAddNeedsEncryptionText("mac-mini")
	if res.GetOk() || errorText(t, res) != want {
		t.Fatalf("result = %+v (error %q), want %q", res, errorText(t, res), want)
	}
	if !strings.Contains(want, "Encryption required") || !strings.Contains(want, "CLI or TUI") {
		t.Fatalf("refusal %q does not say how to turn encryption on or to use the CLI or TUI", want)
	}
	if handler.addAccountCmd != nil {
		t.Fatal("a vendor key reached the add handler on a machine with encryption off")
	}
	assertNoKey(t, "the refusal", res)
}

// The adapter is the second line: it forwards a vendor key only for a command
// the admission check let through, and never on refresh.
func TestVendorAddAdapterHonoursOnlyAdmission_Accounts_AC301543(t *testing.T) {
	allowed := context.WithValue(context.Background(), vendorCredentialAllowedKey{}, true)
	t.Run("add after admission", func(t *testing.T) {
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		if _, err := adapter.AddAgentAccount(allowed, &pb.AddAgentAccountCommand{Provider: "claude", Label: "k", Credential: vendorAddCredential()}); err != nil {
			t.Fatalf("AddAgentAccount: %v", err)
		}
		if !bytes.Equal(fake.lastAddAccount.GetCredential(), vendorAddCredential()) {
			t.Fatalf("forwarded %q", fake.lastAddAccount.GetCredential())
		}
	})
	t.Run("add without admission", func(t *testing.T) {
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		_, err := adapter.AddAgentAccount(context.Background(), &pb.AddAgentAccountCommand{Provider: "claude", Label: "k", Credential: vendorAddCredential()})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.lastAddAccount != nil {
			t.Fatalf("err = %v, forwarded = %v; want FailedPrecondition and nothing forwarded", err, fake.lastAddAccount != nil)
		}
		if strings.Contains(err.Error(), vendorKeyMarker) {
			t.Fatal("the refusal repeats the key")
		}
	})
	t.Run("refresh even after admission", func(t *testing.T) {
		fake := &fakeSessionCommandServer{}
		adapter := &CommandHandlerAdapter{Commands: fake}
		_, err := adapter.RefreshAgentAccount(allowed, &pb.RefreshAgentAccountCommand{Id: "acc-1", Credential: vendorAddCredential()})
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.lastRefreshAcct != nil {
			t.Fatalf("err = %v, forwarded = %v; want FailedPrecondition and nothing forwarded", err, fake.lastRefreshAcct != nil)
		}
	})
}

// With no cloud-control policy there is no proof the machine requires
// encryption, so a sealed vendor key is refused rather than admitted.
func TestVendorAddFailsClosedWithoutAPolicy_Accounts(t *testing.T) {
	c, handler := vendorClient(true)
	c.cloudControl = nil
	_, refusal := c.admitVendorCredential(context.WithValue(t.Context(), sealedCommandKey{}, true), vendorAddCredential())
	if refusal != daemoncaps.UpstreamAddNeedsEncryptionText("mac-mini") {
		t.Fatalf("refusal = %q, want the needs-encryption refusal", refusal)
	}
	if handler.addAccountCmd != nil {
		t.Fatal("a vendor key reached the add handler with no policy")
	}
}
