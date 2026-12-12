package trigger

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/adapter/cloudrpc"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"
)

func TestTriggerCLI_ClientSideValidation(t *testing.T) {
	baseAdd := []string{
		"add", "--type", "http", "--name", "deploy", "--repo-url", "https://github.com/acme/repo",
		"--first-available",
	}
	cases := map[string][]string{
		"undeclared payload placeholder": append(append([]string{}, baseAdd...), "--prompt", "Inspect {{payload.body.missing}}"),
		"bad skill name":                 append(append([]string{}, baseAdd...), "--prompt", "Run", "--skill", "INVALID!"),
		"unsafe gate path":               append(append([]string{}, baseAdd...), "--prompt", "Run", "--gate-script", "../escape.sh"),
		"absolute gate path":             append(append([]string{}, baseAdd...), "--prompt", "Run", "--gate-script", "/bin/true"),
		"control char in name":           {"add", "--type", "http", "--name", "bad\nname", "--repo-url", "https://github.com/acme/repo", "--first-available", "--prompt", "Run"},
		"update unsafe gate path":        {"update", "tr-1", "--gate-script", "../escape.sh", "--gate-timeout", "30"},
		"update undeclared placeholder":  {"update", "tr-1", "--prompt", "Inspect {{payload.body.missing}}"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newSampleFake()
			if _, err := runTriggerCLI(t, fake, "", args...); err == nil {
				t.Fatalf("%s: succeeded, want validation error", name)
			}
			if fake.createReq != nil || fake.updateReq != nil {
				t.Fatalf("%s: sent RPC despite invalid input", name)
			}
		})
	}
}

func TestTriggerCLI_DisplaysUnopenedSealedTrigger(t *testing.T) {
	fake := newSampleFake()
	fake.trigger = &pb.Trigger{
		Id:             "tr-enc",
		OrganizationId: "org-1",
		TriggerType:    "http",
		IsEnabled:      true,
		RepoOriginUrl:  "https://github.com/acme/repo",
		Placement:      &pb.TriggerPlacement{Mode: pb.TriggerPlacementMode_TRIGGER_PLACEMENT_MODE_FIRST_AVAILABLE},
		Launch:         &pb.TriggerLaunchSettings{AgentName: "claude"},
		Gate:           &pb.TriggerGate{TimeoutSeconds: 30},
		SealedBody:     &pb.SealedBody{SealedType: "bossanova.v1.Trigger", Ciphertext: []byte("opaque")},
	}
	fake.triggers = []*pb.Trigger{fake.trigger}

	out, err := runTriggerCLI(t, fake, "", "ls")
	if err != nil {
		t.Fatalf("ls: %v", err)
	}
	if !strings.Contains(out, "(encrypted)") {
		t.Errorf("ls output missing (encrypted):\n%s", out)
	}

	out, err = runTriggerCLI(t, fake, "", "show", "tr-enc")
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	for _, want := range []string{"Name:        (encrypted)", "Gate:        (encrypted) (timeout 30s)", "\nPrompt:\n(encrypted)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("show output missing %q:\n%s", want, out)
		}
	}
}

type sealedCLIOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	wraps     []*pb.ContentKeyWrap
	createReq *pb.CreateTriggerRequest
	stored    *pb.Trigger
}

func (s *sealedCLIOrchestrator) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationsResponse{
		Organizations: []*pb.Organization{{Id: "org-1", Name: "Acme"}},
	}), nil
}

func (s *sealedCLIOrchestrator) ListContentKeyWraps(context.Context, *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	return connect.NewResponse(&pb.ListContentKeyWrapsResponse{Wraps: s.wraps}), nil
}

func (s *sealedCLIOrchestrator) GetContentKeyRotationState(context.Context, *connect.Request[pb.GetContentKeyRotationStateRequest]) (*connect.Response[pb.GetContentKeyRotationStateResponse], error) {
	return connect.NewResponse(&pb.GetContentKeyRotationStateResponse{LatestKeyVersion: 1}), nil
}

func (s *sealedCLIOrchestrator) CreateTrigger(_ context.Context, req *connect.Request[pb.CreateTriggerRequest]) (*connect.Response[pb.CreateTriggerResponse], error) {
	s.createReq = proto.CloneOf(req.Msg)
	tr := &pb.Trigger{
		Id:             "tr-sealed",
		OrganizationId: req.Msg.GetOrganizationId(),
		TriggerType:    req.Msg.GetTriggerType(),
		IsEnabled:      req.Msg.GetIsEnabled(),
		RepoOriginUrl:  req.Msg.GetRepoOriginUrl(),
		Placement:      proto.CloneOf(req.Msg.GetPlacement()),
		Launch:         proto.CloneOf(req.Msg.GetLaunch()),
		Gate:           proto.CloneOf(req.Msg.GetGate()),
		PayloadFields:  slices.Clone(req.Msg.GetPayloadFields()),
		SealedBody:     proto.CloneOf(req.Msg.GetSealedBody()),
	}
	s.stored = proto.CloneOf(tr)
	return connect.NewResponse(&pb.CreateTriggerResponse{Trigger: tr, Secret: "whsec-sealed"}), nil
}

func (s *sealedCLIOrchestrator) GetTrigger(context.Context, *connect.Request[pb.GetTriggerRequest]) (*connect.Response[pb.GetTriggerResponse], error) {
	return connect.NewResponse(&pb.GetTriggerResponse{Trigger: proto.CloneOf(s.stored)}), nil
}

func (s *sealedCLIOrchestrator) ListTriggerInvocations(context.Context, *connect.Request[pb.ListTriggerInvocationsRequest]) (*connect.Response[pb.ListTriggerInvocationsResponse], error) {
	return connect.NewResponse(&pb.ListTriggerInvocationsResponse{}), nil
}

func TestTriggerCLI_AddSealsAndShowOpens(t *testing.T) {
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize))
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := signing.Public().(ed25519.PublicKey)
	deviceID, err := deviceroster.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	userRec, err := deviceroster.Sign(deviceroster.Entry{
		UserScope: "user-1", Kind: deviceroster.KindGenesis,
		DeviceID: deviceID, DeviceKind: deviceroster.DeviceKindCLI,
		SigningPub: pub, SealingPub: sealing.PublicKey().Bytes(), Signer: deviceID,
	}, signing)
	if err != nil {
		t.Fatal(err)
	}
	userRoster, err := deviceroster.Verify("user-1", []deviceroster.Record{userRec}, nil)
	if err != nil {
		t.Fatal(err)
	}
	userRoot := userRoster.GenesisHash()
	orgRec, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-1", Kind: orgroster.KindFound,
		Subject:      orgroster.Subject{UserID: "user-1", Role: orgroster.RoleAdmin, RosterRoot: userRoot[:]},
		SignerUserID: "user-1", SignerDeviceID: deviceID,
	}, signing)
	if err != nil {
		t.Fatal(err)
	}
	orgRoster, err := orgroster.Verify("org-1", []orgroster.Record{orgRec}, nil, orgroster.UserRostersFunc(func(string, [32]byte) (*deviceroster.Roster, error) {
		return userRoster, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	orgKey := bytes.Repeat([]byte{5}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	wrap, err := contentkey.Wrap(orgKey, ref, deviceID, sealing.PublicKey().Bytes(), deviceID, signing)
	if err != nil {
		t.Fatal(err)
	}

	server := &sealedCLIOrchestrator{
		wraps: []*pb.ContentKeyWrap{{
			KeyRef:            &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(wrap.Ref.ScopeKind), ScopeId: wrap.Ref.ScopeID, KeyVersion: wrap.Ref.Version},
			RecipientDeviceId: wrap.RecipientDeviceID,
			SignerDeviceId:    wrap.SignerDeviceID,
			WrapBox:           bytes.Clone(wrap.Box),
			Signature:         bytes.Clone(wrap.Signature),
		}},
	}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(server)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	remote := cloudrpc.NewRemote(srv.URL, "tok", nil)
	cache, err := remote.NewContentKeys(
		cloudrpc.ContentKeyDevice{ID: deviceID, SealingKey: sealing},
		cloudrpc.ContentKeyRosters{
			User:          userRoster,
			Organizations: map[string]*orgroster.Roster{"org-1": orgRoster},
			Members:       map[string]*deviceroster.Roster{"user-1": userRoster},
		},
	)
	if err != nil {
		t.Fatalf("NewContentKeys: %v", err)
	}
	if err := cache.Refresh(context.Background()); err != nil {
		t.Fatalf("cache.Refresh: %v", err)
	}

	run := func(args ...string) string {
		t.Helper()
		root := &cobra.Command{Use: "boss", SilenceUsage: true, SilenceErrors: true}
		root.AddCommand(New(func(*cobra.Command) (Client, error) { return remote, nil }, func() bool { return false }))
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"trigger"}, args...))
		if err := root.Execute(); err != nil {
			t.Fatalf("boss trigger %v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}

	addOut := run(
		"add", "--type", "http", "--name", "Sealed Deploy",
		"--repo-url", "https://github.com/acme/repo",
		"--first-available",
		"--payload-field", "body.ref",
		"--prompt", "Inspect {{payload.body.ref}}",
		"--skill", "boss-review",
		"--gate-script", "ci/check.sh",
		"--gate-timeout", "45",
	)
	if !strings.Contains(addOut, "Created trigger tr-sealed (Sealed Deploy)") {
		t.Fatalf("add output missing opened name:\n%s", addOut)
	}
	if server.createReq.GetSealedBody() == nil {
		t.Fatal("CreateTrigger wire request missing sealed_body")
	}
	if server.createReq.GetName() != "" ||
		server.createReq.GetLaunch().GetPromptTemplate() != "" ||
		server.createReq.GetLaunch().GetSkillName() != "" ||
		server.createReq.GetGate().GetScriptPath() != "" {
		t.Fatalf("CreateTrigger wire request leaked plaintext: %+v", server.createReq)
	}

	showOut := run("show", "tr-sealed")
	for _, want := range []string{
		"Name:        Sealed Deploy",
		"Skill:       boss-review",
		"Gate:        ci/check.sh (timeout 45s)",
		"\nPrompt:\nInspect {{payload.body.ref}}\n",
	} {
		if !strings.Contains(showOut, want) {
			t.Errorf("show output missing %q:\n%s", want, showOut)
		}
	}
}

func TestTriggerCLI_UpdatePinsOrganization(t *testing.T) {
	t.Run("requires --org when user belongs to multiple organizations", func(t *testing.T) {
		fake := newSampleFake()
		fake.orgs = []*pb.Organization{{Id: "org-1", Name: "Private"}, {Id: "org-2", Name: "Shared"}}
		if _, err := runTriggerCLI(t, fake, "", "update", "tr-1", "--name", "renamed"); err == nil || !strings.Contains(err.Error(), "--org") {
			t.Fatalf("update without --org = %v, want error prompting for --org", err)
		}
		if fake.updateReq != nil {
			t.Fatalf("UpdateTrigger was called without resolved --org")
		}
	})

	t.Run("rejects mismatched GetTrigger organization before merging", func(t *testing.T) {
		fake := newSampleFake()
		fake.orgs = []*pb.Organization{{Id: "org-1", Name: "Private"}, {Id: "org-2", Name: "Shared"}}
		fake.trigger.OrganizationId = "org-2"
		if _, err := runTriggerCLI(t, fake, "", "update", "tr-1", "--org", "org-1", "--prompt", "Secret"); err == nil || !strings.Contains(err.Error(), "belongs to organization") {
			t.Fatalf("update with cross-org trigger = %v, want organization mismatch error", err)
		}
		if fake.updateReq != nil {
			t.Fatalf("UpdateTrigger was called despite cross-org trigger")
		}
	})

	t.Run("pins --org on UpdateTriggerRequest", func(t *testing.T) {
		fake := newSampleFake()
		fake.orgs = []*pb.Organization{{Id: "org-1", Name: "Private"}, {Id: "org-2", Name: "Shared"}}
		if _, err := runTriggerCLI(t, fake, "", "update", "tr-1", "--org", "org-1", "--name", "renamed"); err != nil {
			t.Fatalf("update with --org: %v", err)
		}
		if fake.updateReq.GetOrganizationId() != "org-1" {
			t.Fatalf("OrganizationId = %q, want org-1", fake.updateReq.GetOrganizationId())
		}
	})
}

func TestTriggerCLI_UpdateUnopenedSealedTrigger(t *testing.T) {
	unopened := func(gated bool) *pb.Trigger {
		tr := &pb.Trigger{
			Id:             "tr-enc",
			OrganizationId: "org-1",
			TriggerType:    "http",
			IsEnabled:      true,
			RepoOriginUrl:  "https://github.com/acme/repo",
			Placement:      &pb.TriggerPlacement{Mode: pb.TriggerPlacementMode_TRIGGER_PLACEMENT_MODE_FIRST_AVAILABLE},
			Launch:         &pb.TriggerLaunchSettings{AgentName: "claude"},
			SealedBody:     &pb.SealedBody{SealedType: "bossanova.v1.Trigger", Ciphertext: []byte("opaque")},
		}
		if gated {
			tr.Gate = &pb.TriggerGate{TimeoutSeconds: 30}
		}
		return tr
	}

	for _, tc := range []struct {
		name  string
		gated bool
		args  []string
	}{
		{name: "clear skill on unopened trigger", gated: false, args: []string{"update", "tr-enc", "--skill", ""}},
		{name: "clear prompt on unopened trigger", gated: false, args: []string{"update", "tr-enc", "--prompt", ""}},
		{name: "gate-timeout on unopened gated trigger", gated: true, args: []string{"update", "tr-enc", "--gate-timeout", "45"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newSampleFake()
			fake.trigger = unopened(tc.gated)
			_, err := runTriggerCLI(t, fake, "", tc.args...)
			if err == nil || !strings.Contains(err.Error(), "could not be opened") {
				t.Fatalf("update %v = %v, want unopened-trigger error", tc.args, err)
			}
			if got := cliutil.ErrorCodeFor(err); got != "FAILED_PRECONDITION" {
				t.Fatalf("error code = %q, want FAILED_PRECONDITION", got)
			}
			if fake.updateReq != nil {
				t.Fatalf("UpdateTrigger was called despite unopened trigger: %+v", fake.updateReq)
			}
		})
	}

	t.Run("gate-timeout on unopened ungated trigger reports missing gate", func(t *testing.T) {
		fake := newSampleFake()
		fake.trigger = unopened(false)
		_, err := runTriggerCLI(t, fake, "", "update", "tr-enc", "--gate-timeout", "45")
		if err == nil || !strings.Contains(err.Error(), "the trigger has no gate") {
			t.Fatalf("err = %v, want missing-gate error", err)
		}
		if got := cliutil.ErrorCodeFor(err); got != cliutil.CodeInvalidArgument {
			t.Fatalf("error code = %q, want %s", got, cliutil.CodeInvalidArgument)
		}
		if fake.updateReq != nil {
			t.Fatalf("UpdateTrigger was called unexpectedly")
		}
	})

	t.Run("header-only launch update still succeeds on unopened trigger", func(t *testing.T) {
		fake := newSampleFake()
		fake.trigger = unopened(true)
		if _, err := runTriggerCLI(t, fake, "", "update", "tr-enc", "--agent", "codex"); err != nil {
			t.Fatalf("header-only update failed: %v", err)
		}
		if fake.updateReq == nil || fake.updateReq.GetLaunch().GetAgentName() != "codex" {
			t.Fatalf("updateReq = %+v, want agent=codex", fake.updateReq)
		}
		if fake.updateReq.GetLaunch().GetPromptTemplate() != "" || fake.updateReq.GetLaunch().GetSkillName() != "" {
			t.Fatalf("unexpected sealed body fields on header-only update: %+v", fake.updateReq.GetLaunch())
		}
	})
}
