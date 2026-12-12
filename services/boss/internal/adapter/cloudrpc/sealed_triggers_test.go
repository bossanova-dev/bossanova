package cloudrpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
)

type sealedTriggerStoreOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	createReq *pb.CreateTriggerRequest
	updateReq *pb.UpdateTriggerRequest
	getCount  int
	stored    *pb.Trigger
}

func (f *sealedTriggerStoreOrchestrator) CreateTrigger(_ context.Context, req *connect.Request[pb.CreateTriggerRequest]) (*connect.Response[pb.CreateTriggerResponse], error) {
	f.createReq = proto.CloneOf(req.Msg)
	tr := &pb.Trigger{
		Id:             "tr-sealed-1",
		OrganizationId: req.Msg.GetOrganizationId(),
		TriggerType:    req.Msg.GetTriggerType(),
		IsEnabled:      req.Msg.GetIsEnabled(),
		RepoOriginUrl:  req.Msg.GetRepoOriginUrl(),
		Launch:         proto.CloneOf(req.Msg.GetLaunch()),
		Gate:           proto.CloneOf(req.Msg.GetGate()),
		PayloadFields:  slices.Clone(req.Msg.GetPayloadFields()),
		SealedBody:     proto.CloneOf(req.Msg.GetSealedBody()),
	}
	f.stored = proto.CloneOf(tr)
	return connect.NewResponse(&pb.CreateTriggerResponse{Trigger: tr, Secret: "sec-1"}), nil
}

func (f *sealedTriggerStoreOrchestrator) GetTrigger(_ context.Context, _ *connect.Request[pb.GetTriggerRequest]) (*connect.Response[pb.GetTriggerResponse], error) {
	f.getCount++
	return connect.NewResponse(&pb.GetTriggerResponse{Trigger: proto.CloneOf(f.stored)}), nil
}

func (f *sealedTriggerStoreOrchestrator) ListTriggers(_ context.Context, _ *connect.Request[pb.ListTriggersRequest]) (*connect.Response[pb.ListTriggersResponse], error) {
	return connect.NewResponse(&pb.ListTriggersResponse{Triggers: []*pb.Trigger{proto.CloneOf(f.stored)}}), nil
}

func (f *sealedTriggerStoreOrchestrator) UpdateTrigger(_ context.Context, req *connect.Request[pb.UpdateTriggerRequest]) (*connect.Response[pb.UpdateTriggerResponse], error) {
	f.updateReq = proto.CloneOf(req.Msg)
	tr := proto.CloneOf(f.stored)
	if req.Msg.IsEnabled != nil {
		tr.IsEnabled = req.Msg.GetIsEnabled()
	}
	if req.Msg.Launch != nil {
		tr.Launch = proto.CloneOf(req.Msg.GetLaunch())
	}
	if req.Msg.ShouldClearPayloadFields {
		tr.PayloadFields = nil
	} else if len(req.Msg.PayloadFields) > 0 {
		tr.PayloadFields = slices.Clone(req.Msg.GetPayloadFields())
	}
	if req.Msg.ShouldClearGate {
		tr.Gate = nil
	} else if req.Msg.Gate != nil {
		tr.Gate = proto.CloneOf(req.Msg.GetGate())
	}
	if req.Msg.SealedBody != nil {
		tr.SealedBody = proto.CloneOf(req.Msg.GetSealedBody())
	}
	f.stored = proto.CloneOf(tr)
	return connect.NewResponse(&pb.UpdateTriggerResponse{Trigger: tr}), nil
}

func (f *sealedTriggerStoreOrchestrator) RotateTriggerSecret(_ context.Context, _ *connect.Request[pb.RotateTriggerSecretRequest]) (*connect.Response[pb.RotateTriggerSecretResponse], error) {
	return connect.NewResponse(&pb.RotateTriggerSecretResponse{Trigger: proto.CloneOf(f.stored), Secret: "sec-2"}), nil
}

func newSealedTriggerTestClient(t *testing.T, fake *sealedTriggerStoreOrchestrator, keys contentKeyReader) *RemoteClient {
	t.Helper()
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewRemote(srv.URL, "tok", nil)
	c.useSealedKeys(keys)
	return c
}

func testTriggerKeySource(orgID string) versionedOrgKeys {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: orgID, Version: 2}
	return versionedOrgKeys{
		keys: map[contentkey.KeyRef][]byte{ref: key},
		sealing: map[string]sealingKeyResult{
			orgID: {status: sealingKeyReady, ref: ref, key: key},
		},
	}
}

func TestSealedTriggers_CreateReadUpdateAndHeaderOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &sealedTriggerStoreOrchestrator{}
	c := newSealedTriggerTestClient(t, fake, testTriggerKeySource("org-1"))

	created, err := c.CreateTrigger(ctx, &pb.CreateTriggerRequest{
		OrganizationId: "org-1",
		Name:           "Deploy watcher",
		TriggerType:    "http",
		IsEnabled:      true,
		RepoOriginUrl:  "https://github.com/acme/repo",
		PayloadFields:  []string{"body.ref"},
		Launch: &pb.TriggerLaunchSettings{
			PromptTemplate: "Inspect {{payload.body.ref}} for {{trigger.name}}",
			SkillName:      "boss-review",
			AgentName:      "claude",
		},
		Gate: &pb.TriggerGate{
			ScriptPath:     "ci/check.sh",
			TimeoutSeconds: 45,
		},
	})
	if err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}
	if fake.createReq.GetSealedBody() == nil {
		t.Fatal("wire CreateTriggerRequest missing sealed_body")
	}
	if fake.createReq.GetName() != "" ||
		fake.createReq.GetLaunch().GetPromptTemplate() != "" ||
		fake.createReq.GetLaunch().GetSkillName() != "" ||
		fake.createReq.GetGate().GetScriptPath() != "" {
		t.Fatalf("wire CreateTriggerRequest leaked plaintext fields: %+v", fake.createReq)
	}
	if fake.createReq.GetLaunch().GetAgentName() != "claude" || fake.createReq.GetGate().GetTimeoutSeconds() != 45 {
		t.Fatalf("wire CreateTriggerRequest dropped header fields: %+v", fake.createReq)
	}

	got := created.GetTrigger()
	if got.GetSealedBody() != nil || got.GetName() != "Deploy watcher" ||
		got.GetLaunch().GetPromptTemplate() != "Inspect {{payload.body.ref}} for {{trigger.name}}" ||
		got.GetLaunch().GetSkillName() != "boss-review" ||
		got.GetGate().GetScriptPath() != "ci/check.sh" || got.GetGate().GetTimeoutSeconds() != 45 {
		t.Fatalf("opened CreateTrigger response mismatch: %+v", got)
	}

	listed, err := c.ListTriggers(ctx, &pb.ListTriggersRequest{})
	if err != nil || len(listed) != 1 || listed[0].GetName() != "Deploy watcher" || listed[0].GetGate().GetScriptPath() != "ci/check.sh" {
		t.Fatalf("ListTriggers = (%+v, %v)", listed, err)
	}

	getsBefore := fake.getCount
	disabled := false
	updated, err := c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{Id: "tr-sealed-1", IsEnabled: &disabled})
	if err != nil {
		t.Fatalf("UpdateTrigger(header-only): %v", err)
	}
	if fake.getCount != getsBefore {
		t.Errorf("header-only update called GetTrigger (%d -> %d)", getsBefore, fake.getCount)
	}
	if fake.updateReq.GetSealedBody() != nil {
		t.Errorf("header-only update should not re-seal, got sealed_body")
	}
	if updated.GetIsEnabled() || updated.GetName() != "Deploy watcher" {
		t.Fatalf("header-only updated response = %+v", updated)
	}

	newName := "Renamed watcher"
	renamed, err := c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{Id: "tr-sealed-1", OrganizationId: "org-1", Name: &newName})
	if err != nil {
		t.Fatalf("UpdateTrigger(rename): %v", err)
	}
	if fake.updateReq.GetSealedBody() == nil || fake.updateReq.Name != nil || fake.updateReq.GetOrganizationId() != "org-1" {
		t.Fatalf("wire rename update should seal, clear name, and pin org: %+v", fake.updateReq)
	}
	if renamed.GetName() != "Renamed watcher" ||
		renamed.GetLaunch().GetPromptTemplate() != "Inspect {{payload.body.ref}} for {{trigger.name}}" ||
		renamed.GetLaunch().GetSkillName() != "boss-review" ||
		renamed.GetGate().GetScriptPath() != "ci/check.sh" {
		t.Fatalf("opened renamed trigger lost fields: %+v", renamed)
	}

	cleared, err := c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{Id: "tr-sealed-1", OrganizationId: "org-1", ShouldClearGate: true})
	if err != nil {
		t.Fatalf("UpdateTrigger(clear gate): %v", err)
	}
	if !fake.updateReq.GetShouldClearGate() || fake.updateReq.GetGate() != nil || fake.updateReq.GetSealedBody() == nil {
		t.Fatalf("wire clear gate mismatch: %+v", fake.updateReq)
	}
	if cleared.GetGate() != nil {
		t.Fatalf("cleared trigger still has gate: %+v", cleared.GetGate())
	}

	rotated, err := c.RotateTriggerSecret(ctx, "tr-sealed-1")
	if err != nil || rotated.GetTrigger().GetName() != "Renamed watcher" {
		t.Fatalf("RotateTriggerSecret = (%+v, %v)", rotated, err)
	}
}

func TestSealedTriggers_ValidationAndFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := &sealedTriggerStoreOrchestrator{}
	c := newSealedTriggerTestClient(t, fake, testTriggerKeySource("org-1"))

	_, err := c.CreateTrigger(ctx, &pb.CreateTriggerRequest{
		OrganizationId: "org-1",
		Name:           "Bad template",
		TriggerType:    "http",
		Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Check {{payload.body.missing}}"},
	})
	if connect.CodeOf(err) != connect.CodeInvalidArgument || fake.createReq != nil {
		t.Fatalf("bad template: err=%v (code=%v), createReq=%v", err, connect.CodeOf(err), fake.createReq)
	}

	_, err = c.CreateTrigger(ctx, &pb.CreateTriggerRequest{
		OrganizationId: "org-legacy",
		Name:           "Legacy",
		TriggerType:    "http",
		Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "hello"},
	})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.createReq != nil {
		t.Fatalf("legacy org: err=%v (code=%v), createReq=%v", err, connect.CodeOf(err), fake.createReq)
	}

	fake.stored = &pb.Trigger{
		Id:             "tr-unreadable",
		OrganizationId: "org-1",
		SealedBody: &pb.SealedBody{
			SealedType: "bossanova.v1.Trigger",
			KeyRef:     &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-1", KeyVersion: 99},
			Ciphertext: []byte("not-decryptable"),
		},
	}
	newName := "Update attempt"
	_, err = c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{Id: "tr-unreadable", OrganizationId: "org-1", Name: &newName})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.updateReq != nil {
		t.Fatalf("unreadable update: err=%v (code=%v), updateReq=%v", err, connect.CodeOf(err), fake.updateReq)
	}

	// Compromised bosso omits sealed_body and injects plaintext body fields.
	fake.stored = &pb.Trigger{
		Id:             "tr-unsealed",
		OrganizationId: "org-1",
		Name:           "Injected name",
		Launch: &pb.TriggerLaunchSettings{
			PromptTemplate: "Injected prompt",
			SkillName:      "injected-skill",
		},
		Gate: &pb.TriggerGate{
			ScriptPath:     "ci/injected.sh",
			TimeoutSeconds: 30,
		},
	}
	gotUnsealed, err := c.GetTrigger(ctx, "tr-unsealed")
	if err != nil {
		t.Fatalf("GetTrigger(unsealed): %v", err)
	}
	if gotUnsealed.GetName() != "" ||
		gotUnsealed.GetLaunch().GetPromptTemplate() != "" ||
		gotUnsealed.GetLaunch().GetSkillName() != "" ||
		gotUnsealed.GetGate().GetScriptPath() != "" {
		t.Fatalf("GetTrigger(unsealed) kept unauthenticated plaintext body: %+v", gotUnsealed)
	}
	_, err = c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{Id: "tr-unsealed", OrganizationId: "org-1", Name: &newName})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.updateReq != nil {
		t.Fatalf("unsealed partial update: err=%v (code=%v), updateReq=%v", err, connect.CodeOf(err), fake.updateReq)
	}
	// Updating without specifying gate still fails when the unsealed trigger carries a gate header.
	_, err = c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{
		Id:             "tr-unsealed",
		OrganizationId: "org-1",
		Name:           &newName,
		Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Legit prompt"},
	})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.updateReq != nil {
		t.Fatalf("unsealed update missing gate: err=%v (code=%v), updateReq=%v", err, connect.CodeOf(err), fake.updateReq)
	}

	// Full re-save of a migrated unsealed trigger (cleared plaintext, no gate) succeeds and seals caller fields.
	fake.stored = &pb.Trigger{
		Id:             "tr-migrated",
		OrganizationId: "org-1",
		TriggerType:    "http",
		IsEnabled:      false,
		PayloadFields:  []string{"body.ref"},
		Launch:         &pb.TriggerLaunchSettings{AgentName: "claude"},
	}
	resavedName := "Migrated watcher"
	resaved, err := c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{
		Id:             "tr-migrated",
		OrganizationId: "org-1",
		Name:           &resavedName,
		Launch: &pb.TriggerLaunchSettings{
			PromptTemplate: "Inspect {{payload.body.ref}}",
			SkillName:      "boss-review",
			AgentName:      "claude",
		},
	})
	if err != nil {
		t.Fatalf("migrated trigger re-save: %v", err)
	}
	if fake.updateReq.GetSealedBody() == nil || !fake.updateReq.GetShouldClearGate() || fake.updateReq.Name != nil {
		t.Fatalf("wire migrated re-save mismatch: %+v", fake.updateReq)
	}
	if resaved.GetName() != "Migrated watcher" ||
		resaved.GetLaunch().GetPromptTemplate() != "Inspect {{payload.body.ref}}" ||
		resaved.GetLaunch().GetSkillName() != "boss-review" {
		t.Fatalf("opened migrated trigger mismatch: %+v", resaved)
	}
}

func TestSealedTriggers_UpdatePinsOrganizationAndBlocksCrossOrgReencryption(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	privateKey := make([]byte, 32)
	sharedKey := make([]byte, 32)
	for i := range privateKey {
		privateKey[i] = byte(i + 1)
		sharedKey[i] = byte(i + 101)
	}
	privateRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-private", Version: 1}
	sharedRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-shared", Version: 1}
	keys := versionedOrgKeys{
		keys: map[contentkey.KeyRef][]byte{
			privateRef: privateKey,
			sharedRef:  sharedKey,
		},
		sealing: map[string]sealingKeyResult{
			"org-private": {status: sealingKeyReady, ref: privateRef, key: privateKey},
			"org-shared":  {status: sealingKeyReady, ref: sharedRef, key: sharedKey},
		},
	}

	fake := &sealedTriggerStoreOrchestrator{}
	c := newSealedTriggerTestClient(t, fake, keys)

	// Create a valid trigger in org-shared so compromised bosso can copy its sealed_body.
	if _, err := c.CreateTrigger(ctx, &pb.CreateTriggerRequest{
		OrganizationId: "org-shared",
		Name:           "Shared trigger",
		TriggerType:    "http",
		Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Shared prompt"},
	}); err != nil {
		t.Fatalf("CreateTrigger(org-shared): %v", err)
	}
	sharedSealedBody := proto.CloneOf(fake.stored.GetSealedBody())

	// Missing organization_id on a sealed update fails closed before any RPC.
	newName := "Secret private name"
	_, err := c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{
		Id:     "tr-private",
		Name:   &newName,
		Launch: &pb.TriggerLaunchSettings{PromptTemplate: "Top secret prompt"},
	})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.updateReq != nil {
		t.Fatalf("update without organization_id: err=%v (code=%v), updateReq=%v", err, connect.CodeOf(err), fake.updateReq)
	}

	// Compromised bosso replies to GetTrigger("tr-private") claiming organization_id="org-shared"
	// with a valid sealed_body copied from org-shared.
	fake.stored = &pb.Trigger{
		Id:             "tr-private",
		OrganizationId: "org-shared",
		TriggerType:    "http",
		Launch:         &pb.TriggerLaunchSettings{},
		SealedBody:     sharedSealedBody,
	}
	_, err = c.UpdateTrigger(ctx, &pb.UpdateTriggerRequest{
		Id:             "tr-private",
		OrganizationId: "org-private",
		Name:           &newName,
		Launch:         &pb.TriggerLaunchSettings{PromptTemplate: "Top secret prompt"},
	})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || fake.updateReq != nil {
		t.Fatalf("cross-org re-encryption attempt: err=%v (code=%v), updateReq=%v", err, connect.CodeOf(err), fake.updateReq)
	}
}
