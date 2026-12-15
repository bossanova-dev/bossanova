package server

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/account"
	"github.com/recurser/bossd/internal/accountwiring"
	"github.com/recurser/bossd/internal/adapter/dotenv"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

type fakePinger struct {
	err   error
	calls int
}

func (f *fakePinger) Ping(context.Context, *agentcred.UpstreamProfile) error {
	f.calls++
	return f.err
}

func (*fakePinger) Smoke(context.Context, string, string, []byte) error { return nil }

func profileBlob(t *testing.T, name, baseURL, key string) []byte {
	t.Helper()
	return profileBlobWithModels(t, name, baseURL, key, agentcred.ModelMap{Default: "deepseek-chat"})
}

func profileBlobWithModels(t *testing.T, name, baseURL, key string, models agentcred.ModelMap) []byte {
	t.Helper()
	p, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name: name, BaseURL: baseURL, AuthScheme: agentcred.AuthSchemeBearer, APIKey: key,
		Models: models,
	})
	if err != nil {
		t.Fatalf("NewUpstreamProfile: %v", err)
	}
	blob, err := p.Blob()
	if err != nil {
		t.Fatalf("Blob: %v", err)
	}
	return blob
}

func addClaude(srv *Server, label string, cred []byte) (*pb.AgentAccount, error) {
	resp, err := srv.AddAgentAccount(context.Background(), connect.NewRequest(&pb.AddAgentAccountRequest{
		Provider: "claude", Label: label, Priority: 3, Credential: cred,
	}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.Account, nil
}

const deepseekURL = "https://api.deepseek.com/anthropic"

func TestAddUpstreamAccount_recordsThePoolAndKeepsTheKeyInTheKeyring(t *testing.T) {
	creds := newFakeCredStore()
	srv, _ := newAccountServer(t, creds, nil)
	srv.accountSmoke = &fakePinger{}
	blob := profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one")

	acct, err := addClaude(srv, "ds-1", blob)
	if err != nil {
		t.Fatalf("AddAgentAccount: %v", err)
	}

	if acct.GetUpstreamName() != "deepseek" || acct.GetUpstreamBaseUrl() != deepseekURL {
		t.Fatalf("upstream = %q %q, want deepseek %s", acct.GetUpstreamName(), acct.GetUpstreamBaseUrl(), deepseekURL)
	}
	if !bytes.Equal(creds.blobs[acct.GetId()], blob) {
		t.Fatalf("keyring holds %q, want the profile blob", creds.blobs[acct.GetId()])
	}
	raw, err := proto.Marshal(acct)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if bytes.Contains(raw, []byte("sk-vendor-one")) {
		t.Fatal("the account's wire form carries the vendor key")
	}
}

func TestAddUpstreamAccount_storesNothingUnlessTheVendorAcceptsTheKey_Accounts_AC301503(t *testing.T) {
	cases := []struct {
		name     string
		pingErr  error
		noPinger bool
		wantCode connect.Code
	}{
		{name: "key rejected", pingErr: fmt.Errorf("401: %w", domain.ErrUpstreamKeyRejected), wantCode: connect.CodeInvalidArgument},
		{name: "endpoint unreachable", pingErr: fmt.Errorf("dial tcp: refused"), wantCode: connect.CodeUnavailable},
		{name: "no pinger wired", noPinger: true, wantCode: connect.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			creds := newFakeCredStore()
			srv, accts := newAccountServer(t, creds, nil)
			if !tc.noPinger {
				srv.accountSmoke = &fakePinger{err: tc.pingErr}
			}

			_, err := addClaude(srv, "ds-1", profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one"))

			if connect.CodeOf(err) != tc.wantCode {
				t.Fatalf("AddAgentAccount err = %v, want code %v", err, tc.wantCode)
			}
			listed, lerr := accts.ListByProvider(context.Background(), domain.AgentAccountProviderClaude)
			if lerr != nil {
				t.Fatalf("ListByProvider: %v", lerr)
			}
			if len(listed) != 0 || len(creds.blobs) != 0 {
				t.Fatalf("stored %d accounts and %d credentials, want none", len(listed), len(creds.blobs))
			}
		})
	}
}

func TestAddUpstreamAccount_refusesAPoolOnAnotherEndpoint_Accounts_AC301503(t *testing.T) {
	creds := newFakeCredStore()
	srv, accts := newAccountServer(t, creds, nil)
	srv.accountSmoke = &fakePinger{}
	if _, err := addClaude(srv, "ds-1", profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one")); err != nil {
		t.Fatalf("first add: %v", err)
	}

	_, err := addClaude(srv, "ds-2", profileBlob(t, "deepseek", "https://proxy.example.com/anthropic", "sk-vendor-two"))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second add err = %v, want FailedPrecondition", err)
	}
	listed, _ := accts.ListByProvider(context.Background(), domain.AgentAccountProviderClaude)
	if len(listed) != 1 || len(creds.blobs) != 1 {
		t.Fatalf("stored %d accounts and %d credentials, want only the first", len(listed), len(creds.blobs))
	}
}

// A child keeps the model ids of the account it spawned on, so a swap to a
// pool peer with other ids would send it models the peer does not serve.
func TestUpstreamPool_sharesOneModelMap_Accounts_AC301503(t *testing.T) {
	creds := newFakeCredStore()
	srv, accts := newAccountServer(t, creds, nil)
	srv.accountSmoke = &fakePinger{}
	first, err := addClaude(srv, "ds-1", profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one"))
	if err != nil {
		t.Fatalf("first add: %v", err)
	}
	other := agentcred.ModelMap{Default: "deepseek-v4-flash", Opus: "deepseek-v4-pro"}

	_, err = addClaude(srv, "ds-2", profileBlobWithModels(t, "deepseek", deepseekURL, "sk-vendor-two", other))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("add with another model map err = %v, want FailedPrecondition", err)
	}
	if listed, _ := accts.ListByProvider(context.Background(), domain.AgentAccountProviderClaude); len(listed) != 1 {
		t.Fatalf("stored %d accounts, want only the first", len(listed))
	}

	// The pool's only account may change its own map.
	if _, err := srv.RefreshAgentAccount(context.Background(), connect.NewRequest(&pb.RefreshAgentAccountRequest{
		Id: first.GetId(), Credential: profileBlobWithModels(t, "deepseek", deepseekURL, "sk-vendor-one", other),
	})); err != nil {
		t.Fatalf("refresh of the only pool member: %v", err)
	}
	if _, err := addClaude(srv, "ds-2", profileBlobWithModels(t, "deepseek", deepseekURL, "sk-vendor-two", other)); err != nil {
		t.Fatalf("add matching the refreshed map: %v", err)
	}
}

// Pool peers must send each Claude name to the same id, not spell their maps
// the same way: a family left out falls back to default.
func TestUpstreamPool_comparesWhatEachNameResolvesTo_Accounts_AC301503(t *testing.T) {
	creds := newFakeCredStore()
	srv, accts := newAccountServer(t, creds, nil)
	srv.accountSmoke = &fakePinger{}
	if _, err := addClaude(srv, "ds-1", profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one")); err != nil {
		t.Fatalf("first add: %v", err)
	}
	spelledOut := agentcred.ModelMap{Default: "deepseek-chat", Opus: "deepseek-chat", Haiku: "deepseek-chat"}

	if _, err := addClaude(srv, "ds-2", profileBlobWithModels(t, "deepseek", deepseekURL, "sk-vendor-two", spelledOut)); err != nil {
		t.Fatalf("add with the same resolved map: %v", err)
	}
	if listed, _ := accts.ListByProvider(context.Background(), domain.AgentAccountProviderClaude); len(listed) != 2 {
		t.Fatalf("stored %d accounts, want both", len(listed))
	}
}

func TestRefreshAccount_cannotMoveAnAccountBetweenPools_Accounts_AC301503(t *testing.T) {
	cases := []struct {
		name     string
		original func(t *testing.T) []byte
		next     func(t *testing.T) []byte
	}{
		{
			name:     "profile to another upstream",
			original: func(t *testing.T) []byte { return profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one") },
			next: func(t *testing.T) []byte {
				return profileBlob(t, "kimi", "https://api.moonshot.ai/anthropic", "sk-kimi")
			},
		},
		{
			name:     "profile to an Anthropic token",
			original: func(t *testing.T) []byte { return profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one") },
			next:     func(*testing.T) []byte { return []byte("sk-ant-oat01-token") },
		},
		{
			name:     "Anthropic token to a profile",
			original: func(*testing.T) []byte { return []byte("sk-ant-oat01-token") },
			next:     func(t *testing.T) []byte { return profileBlob(t, "deepseek", deepseekURL, "sk-vendor-one") },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			creds := newFakeCredStore()
			srv, _ := newAccountServer(t, creds, nil)
			srv.accountSmoke = &fakePinger{}
			original := tc.original(t)
			acct, err := addClaude(srv, "acct", original)
			if err != nil {
				t.Fatalf("add: %v", err)
			}

			_, err = srv.RefreshAgentAccount(context.Background(), connect.NewRequest(&pb.RefreshAgentAccountRequest{
				Id: acct.GetId(), Credential: tc.next(t),
			}))

			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("refresh err = %v, want FailedPrecondition", err)
			}
			if !bytes.Equal(creds.blobs[acct.GetId()], original) {
				t.Fatal("the refused refresh replaced the stored credential")
			}
		})
	}
}

func TestBossSwitchWithoutTarget_staysInTheVendorPool_Accounts_AC301502(t *testing.T) {
	for _, chatBound := range []bool{false, true} {
		t.Run(fmt.Sprintf("chat binding=%v", chatBound), func(t *testing.T) {
			ctx := context.Background()
			accts := db.NewAgentAccountStore(setupServerTestDB(t))
			ds, err := accts.Create(ctx, domain.CreateAgentAccountParams{
				Provider: domain.AgentAccountProviderClaude, Label: "ds-1", UpstreamName: "deepseek", UpstreamBaseURL: deepseekURL,
			})
			if err != nil {
				t.Fatal(err)
			}
			work, err := accts.Create(ctx, domain.CreateAgentAccountParams{Provider: domain.AgentAccountProviderClaude, Label: "work"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := accts.Create(ctx, domain.CreateAgentAccountParams{Provider: domain.AgentAccountProviderClaude, Label: "work-2"}); err != nil {
				t.Fatal(err)
			}
			chat := &domain.AgentChat{ID: "c1", AgentSessionID: "agent-1", SessionID: "s1", AgentName: "claude"}
			sess := &models.Session{ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "claude", AccountID: &ds.ID}
			if chatBound {
				// The session runs on Anthropic; only this chat is on the vendor pool.
				chat.AccountID = &ds.ID
				sess.AccountID = &work.ID
			}
			switcher := &fakeAccountSwitcher{}
			s := &Server{environmentOverlay: dotenv.OverlayWithRepo,
				agentChats:      &chatStoreFake{chat: chat},
				sessions:        &sessionStoreFake{sess: sess},
				accounts:        accts,
				resolver:        account.NewResolver(accountwiring.NewRegistry(accts), nil, zerolog.Nop()),
				wakeHook:        wakeHook{spawner: &fakeTmuxClient{available: true, hasSession: true}},
				switchAccountFn: switcher.switchFn,
				logger:          zerolog.Nop(),
			}

			resp, err := s.SendChatMessage(ctx, connect.NewRequest(&pb.SendChatMessageRequest{
				AgentSessionId: "agent-1", Message: "/boss switch", Submit: true,
			}))
			if err != nil {
				t.Fatalf("SendChatMessage: %v", err)
			}
			if resp.Msg.GetDelivered() || switcher.callCount() != 0 {
				t.Fatalf("delivered=%v switches=%d, want an undelivered notice and no switch", resp.Msg.GetDelivered(), switcher.callCount())
			}
		})
	}
}
