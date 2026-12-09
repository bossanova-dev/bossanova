package cloudrpc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

type sealedUserOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu              sync.Mutex
	syncedAccounts  []*pb.SyncedAgentAccount
	savedViews      []*pb.SavedView
	prefs           *pb.UserPreferences
	addedAccounts   []*pb.ProxyAddAgentAccountRequest
	updatedAccounts []*pb.ProxyUpdateAgentAccountRequest
	createdViews    []*pb.CreateSavedViewRequest
	updatedViews    []*pb.UpdateSavedViewRequest
	updatedPrefs    []*pb.UpdateUserPreferencesRequest
	addAccountResp  *pb.AgentAccount
	orgLookupCalls  int
}

func (s *sealedUserOrchestrator) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	s.mu.Lock()
	s.orgLookupCalls++
	s.mu.Unlock()
	return connect.NewResponse(&pb.ListOrganizationsResponse{}), nil
}

func (s *sealedUserOrchestrator) ListSyncedAgentAccounts(context.Context, *connect.Request[pb.ListSyncedAgentAccountsRequest]) (*connect.Response[pb.ListSyncedAgentAccountsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*pb.SyncedAgentAccount, len(s.syncedAccounts))
	for i, a := range s.syncedAccounts {
		out[i] = proto.CloneOf(a)
	}
	return connect.NewResponse(&pb.ListSyncedAgentAccountsResponse{Accounts: out}), nil
}

func (s *sealedUserOrchestrator) ListSavedViews(context.Context, *connect.Request[pb.ListSavedViewsRequest]) (*connect.Response[pb.ListSavedViewsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*pb.SavedView, len(s.savedViews))
	for i, v := range s.savedViews {
		out[i] = proto.CloneOf(v)
	}
	return connect.NewResponse(&pb.ListSavedViewsResponse{Views: out}), nil
}

func (s *sealedUserOrchestrator) CreateSavedView(_ context.Context, req *connect.Request[pb.CreateSavedViewRequest]) (*connect.Response[pb.CreateSavedViewResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createdViews = append(s.createdViews, proto.CloneOf(req.Msg))
	view := &pb.SavedView{Id: "view-1", Position: 0, SealedBody: proto.CloneOf(req.Msg.GetSealedBody())}
	s.savedViews = []*pb.SavedView{proto.CloneOf(view)}
	return connect.NewResponse(&pb.CreateSavedViewResponse{View: view}), nil
}

func (s *sealedUserOrchestrator) UpdateSavedView(_ context.Context, req *connect.Request[pb.UpdateSavedViewRequest]) (*connect.Response[pb.UpdateSavedViewResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updatedViews = append(s.updatedViews, proto.CloneOf(req.Msg))
	view := &pb.SavedView{Id: req.Msg.GetId(), Position: 0, SealedBody: proto.CloneOf(req.Msg.GetSealedBody())}
	s.savedViews = []*pb.SavedView{proto.CloneOf(view)}
	return connect.NewResponse(&pb.UpdateSavedViewResponse{View: view}), nil
}

func (s *sealedUserOrchestrator) GetUserPreferences(context.Context, *connect.Request[pb.GetUserPreferencesRequest]) (*connect.Response[pb.GetUserPreferencesResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&pb.GetUserPreferencesResponse{Preferences: proto.CloneOf(s.prefs)}), nil
}

func (s *sealedUserOrchestrator) UpdateUserPreferences(_ context.Context, req *connect.Request[pb.UpdateUserPreferencesRequest]) (*connect.Response[pb.UpdateUserPreferencesResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updatedPrefs = append(s.updatedPrefs, proto.CloneOf(req.Msg))
	s.prefs = &pb.UserPreferences{SealedBody: proto.CloneOf(req.Msg.GetSealedBody())}
	return connect.NewResponse(&pb.UpdateUserPreferencesResponse{Preferences: proto.CloneOf(s.prefs)}), nil
}

func (s *sealedUserOrchestrator) ProxyAddAgentAccount(_ context.Context, req *connect.Request[pb.ProxyAddAgentAccountRequest]) (*connect.Response[pb.ProxyAddAgentAccountResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addedAccounts = append(s.addedAccounts, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyAddAgentAccountResponse{Account: proto.CloneOf(s.addAccountResp)}), nil
}

func (s *sealedUserOrchestrator) ProxyUpdateAgentAccount(_ context.Context, req *connect.Request[pb.ProxyUpdateAgentAccountRequest]) (*connect.Response[pb.ProxyUpdateAgentAccountResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updatedAccounts = append(s.updatedAccounts, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyUpdateAgentAccountResponse{Account: proto.CloneOf(s.addAccountResp)}), nil
}

func newSealedUserServer(t *testing.T, handler *sealedUserOrchestrator) string {
	t.Helper()
	path, h := bossanovav1connect.NewOrchestratorServiceHandler(handler)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRemoteOpensUserScopedMessages(t *testing.T) {
	userKey := bytes.Repeat([]byte{0x55}, contentkey.KeySize)
	userRef := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER,
		ScopeId:    "user-1",
		KeyVersion: 1,
	}
	sealer := bodyKeySealer{key: userKey}

	sealedMember, err := envelope.Seal(&pb.SyncedAgentAccountMember{
		DaemonId:            "d-1",
		LocalAgentAccountId: "local-1",
		ReportedLabel:       "Laptop Claude",
	}, userRef, []string{"local_agent_account_id"}, sealer)
	if err != nil {
		t.Fatalf("seal member: %v", err)
	}
	sealedSynced, err := envelope.Seal(&pb.SyncedAgentAccount{
		Id:       "sync-1",
		Provider: "claude",
		Label:    "Work Account",
	}, userRef, []string{"provider"}, sealer)
	if err != nil {
		t.Fatalf("seal synced account: %v", err)
	}
	sealedSynced.Members = []*pb.SyncedAgentAccountMember{sealedMember}
	sealedAccount, err := envelope.Seal(&pb.AgentAccount{
		Id:            "acct-1",
		Provider:      "claude",
		Label:         "Direct Account",
		LastTestError: "quota hit",
		Usage:         &pb.UsageSnapshot{PlanTier: "max"},
	}, userRef, []string{"id", "provider"}, sealer)
	if err != nil {
		t.Fatalf("seal agent account: %v", err)
	}

	server := &sealedUserOrchestrator{
		syncedAccounts: []*pb.SyncedAgentAccount{sealedSynced},
		addAccountResp: sealedAccount,
	}
	url := newSealedUserServer(t, server)
	client := NewRemote(url, "token", nil)
	client.useSealedKeys(stubSealingKeys{
		userResult: &sealingKeyResult{
			status: sealingKeyReady,
			key:    userKey,
			ref:    contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-1", Version: 1},
		},
		openKey: userKey,
	})

	syncedResp, err := client.ListSyncedAgentAccounts(t.Context())
	if err != nil {
		t.Fatalf("ListSyncedAgentAccounts: %v", err)
	}
	if len(syncedResp.GetAccounts()) != 1 || syncedResp.GetAccounts()[0].GetLabel() != "Work Account" {
		t.Fatalf("opened synced accounts = %v", syncedResp.GetAccounts())
	}
	if got := syncedResp.GetAccounts()[0].GetMembers()[0].GetReportedLabel(); got != "Laptop Claude" {
		t.Fatalf("opened member reported_label = %q, want %q", got, "Laptop Claude")
	}

	addResp, err := client.rpc.ProxyAddAgentAccount(t.Context(), connect.NewRequest(&pb.ProxyAddAgentAccountRequest{
		DaemonId:   "d-1",
		Provider:   "claude",
		Label:      "New Secret Label",
		Credential: []byte("secret-cred"),
	}))
	if err != nil {
		t.Fatalf("ProxyAddAgentAccount: %v", err)
	}
	if addResp.Msg.GetAccount().GetLabel() != "Direct Account" || addResp.Msg.GetAccount().GetLastTestError() != "quota hit" || addResp.Msg.GetAccount().GetUsage().GetPlanTier() != "max" {
		t.Fatalf("opened account response = %v", addResp.Msg.GetAccount())
	}
	if len(server.addedAccounts) != 1 {
		t.Fatalf("addedAccounts = %d, want 1", len(server.addedAccounts))
	}
	wireAdd := server.addedAccounts[0]
	if wireAdd.GetLabel() != "" || len(wireAdd.GetCredential()) != 0 {
		t.Fatalf("plaintext leaked on wire: label=%q cred=%d", wireAdd.GetLabel(), len(wireAdd.GetCredential()))
	}
	if wireAdd.GetSealedBody().GetSealedType() != "bossanova.v1.ProxyAddAgentAccountRequest" ||
		wireAdd.GetSealedBody().GetKeyRef().GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER {
		t.Fatalf("unexpected sealed_body on ProxyAddAgentAccount: %v", wireAdd.GetSealedBody())
	}
	addCmd := &pb.AddAgentAccountCommand{Provider: wireAdd.GetProvider(), SealedBody: wireAdd.GetSealedBody()}
	if err := envelope.OpenAs(addCmd, (&pb.ProxyAddAgentAccountRequest{}).ProtoReflect().Type(), []string{"provider"}, testKeyOpener{key: userKey}); err != nil {
		t.Fatalf("OpenAs AddAgentAccountCommand: %v", err)
	}
	if addCmd.GetLabel() != "New Secret Label" || string(addCmd.GetCredential()) != "secret-cred" {
		t.Fatalf("opened AddAgentAccountCommand = %q / %q", addCmd.GetLabel(), string(addCmd.GetCredential()))
	}

	if _, err := client.rpc.ProxyUpdateAgentAccount(t.Context(), connect.NewRequest(&pb.ProxyUpdateAgentAccountRequest{
		DaemonId:      "d-1",
		Id:            "acct-1",
		Label:         proto.String("Updated Secret Label"),
		AllowedModels: []string{"claude-opus"},
	})); err != nil {
		t.Fatalf("ProxyUpdateAgentAccount: %v", err)
	}
	wireUpdate := server.updatedAccounts[0]
	if wireUpdate.Label != nil || len(wireUpdate.GetAllowedModels()) != 0 {
		t.Fatalf("plaintext leaked on update wire: %v", wireUpdate)
	}
	if wireUpdate.GetSealedBody().GetSealedType() != "bossanova.v1.ProxyUpdateAgentAccountRequest" {
		t.Fatalf("unexpected update sealed_type: %q", wireUpdate.GetSealedBody().GetSealedType())
	}
	updateCmd := &pb.UpdateAgentAccountCommand{Id: wireUpdate.GetId(), SealedBody: wireUpdate.GetSealedBody()}
	if err := envelope.OpenAs(updateCmd, (&pb.ProxyUpdateAgentAccountRequest{}).ProtoReflect().Type(), []string{"id"}, testKeyOpener{key: userKey}); err != nil {
		t.Fatalf("OpenAs UpdateAgentAccountCommand: %v", err)
	}
	if updateCmd.GetLabel() != "Updated Secret Label" || len(updateCmd.GetAllowedModels()) != 1 || updateCmd.GetAllowedModels()[0] != "claude-opus" {
		t.Fatalf("opened UpdateAgentAccountCommand = %v", updateCmd)
	}
	if server.orgLookupCalls != 0 {
		t.Fatalf("orgLookupCalls = %d, want 0 for user-scoped requests", server.orgLookupCalls)
	}
}

func TestRemoteSealsPersonalStoresWithUserKeyAndDaemon(t *testing.T) {
	userKey := bytes.Repeat([]byte{0x66}, contentkey.KeySize)
	userRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-2", Version: 1}
	server := &sealedUserOrchestrator{}
	url := newSealedUserServer(t, server)

	daemon := &keyHoldingDaemon{key: userKey, ref: userRef}
	client, _ := remoteWithDaemon(url, daemon)

	createResp, err := client.rpc.CreateSavedView(t.Context(), connect.NewRequest(&pb.CreateSavedViewRequest{
		Name:        "Secret View",
		Description: "Do not leak",
	}))
	if err != nil {
		t.Fatalf("CreateSavedView: %v", err)
	}
	if wire := server.createdViews[0]; wire.GetName() != "" || wire.GetDescription() != "" || wire.GetSealedBody().GetSealedType() != "bossanova.v1.SavedView" {
		t.Fatalf("unexpected CreateSavedView wire: %v", wire)
	}
	if createResp.Msg.GetView().GetName() != "Secret View" || createResp.Msg.GetView().GetDescription() != "Do not leak" {
		t.Fatalf("opened CreateSavedView response = %v", createResp.Msg.GetView())
	}

	updateViewResp, err := client.rpc.UpdateSavedView(t.Context(), connect.NewRequest(&pb.UpdateSavedViewRequest{
		Id:   "view-1",
		Name: proto.String("Renamed Secret View"),
	}))
	if err != nil {
		t.Fatalf("UpdateSavedView: %v", err)
	}
	if wire := server.updatedViews[0]; wire.Name != nil || wire.Description != nil || wire.GetSealedBody().GetSealedType() != "bossanova.v1.SavedView" {
		t.Fatalf("unexpected UpdateSavedView wire: %v", wire)
	}
	if updateViewResp.Msg.GetView().GetName() != "Renamed Secret View" || updateViewResp.Msg.GetView().GetDescription() != "Do not leak" {
		t.Fatalf("opened UpdateSavedView response = %v", updateViewResp.Msg.GetView())
	}

	themeDark := pb.UserTheme_USER_THEME_DARK
	notifyAll := true
	if _, err := client.rpc.UpdateUserPreferences(t.Context(), connect.NewRequest(&pb.UpdateUserPreferencesRequest{
		Theme:         &themeDark,
		PinnedActions: &pb.PinnedSessionActions{Actions: []string{"proof"}},
	})); err != nil {
		t.Fatalf("UpdateUserPreferences initial: %v", err)
	}
	prefsResp, err := client.rpc.UpdateUserPreferences(t.Context(), connect.NewRequest(&pb.UpdateUserPreferencesRequest{
		IsNotifyAllOrgs: &notifyAll,
	}))
	if err != nil {
		t.Fatalf("UpdateUserPreferences patch: %v", err)
	}
	if wire := server.updatedPrefs[1]; wire.Theme != nil || wire.IsNotifyAllOrgs != nil || wire.GetSealedBody().GetSealedType() != "bossanova.v1.UserPreferences" {
		t.Fatalf("unexpected UpdateUserPreferences wire: %v", wire)
	}
	if prefsResp.Msg.GetPreferences().GetTheme() != pb.UserTheme_USER_THEME_DARK ||
		!prefsResp.Msg.GetPreferences().GetIsNotifyAllOrgs() ||
		len(prefsResp.Msg.GetPreferences().GetPinnedActions()) != 1 ||
		prefsResp.Msg.GetPreferences().GetPinnedActions()[0] != "proof" {
		t.Fatalf("opened UpdateUserPreferences response = %v", prefsResp.Msg.GetPreferences())
	}
}

func TestRemoteOpeningSealedSyncedAccountPreservesUnsealedMemberLabel(t *testing.T) {
	userKey := bytes.Repeat([]byte{0x57}, contentkey.KeySize)
	userRef := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER,
		ScopeId:    "user-1",
		KeyVersion: 1,
	}
	sealer := bodyKeySealer{key: userKey}

	sealedMember, err := envelope.Seal(&pb.SyncedAgentAccountMember{
		DaemonId:            "d-upgraded",
		LocalAgentAccountId: "local-1",
		ReportedLabel:       "Sealed Laptop",
	}, userRef, []string{"local_agent_account_id"}, sealer)
	if err != nil {
		t.Fatalf("seal member: %v", err)
	}
	sealedMember.ReportedLabel = "spoofed-plaintext"

	legacyMember := &pb.SyncedAgentAccountMember{
		DaemonId:            "d-legacy",
		LocalAgentAccountId: "local-2",
		ReportedLabel:       "Legacy Desktop",
	}

	sealedSynced, err := envelope.Seal(&pb.SyncedAgentAccount{
		Id:       "sync-mixed",
		Provider: "claude",
		Label:    "Work Account",
	}, userRef, []string{"provider"}, sealer)
	if err != nil {
		t.Fatalf("seal synced account: %v", err)
	}
	sealedSynced.Members = []*pb.SyncedAgentAccountMember{sealedMember, legacyMember}

	server := &sealedUserOrchestrator{
		syncedAccounts: []*pb.SyncedAgentAccount{sealedSynced},
	}
	url := newSealedUserServer(t, server)

	client := NewRemote(url, "token", nil)
	client.useSealedKeys(stubSealingKeys{openKey: userKey})

	resp, err := client.ListSyncedAgentAccounts(t.Context())
	if err != nil {
		t.Fatalf("ListSyncedAgentAccounts: %v", err)
	}
	if len(resp.GetAccounts()) != 1 {
		t.Fatalf("accounts = %d, want 1", len(resp.GetAccounts()))
	}
	acct := resp.GetAccounts()[0]
	if acct.GetLabel() != "Work Account" {
		t.Fatalf("account label = %q, want %q", acct.GetLabel(), "Work Account")
	}
	if len(acct.GetMembers()) != 2 {
		t.Fatalf("members = %d, want 2", len(acct.GetMembers()))
	}
	if got := acct.GetMembers()[0].GetReportedLabel(); got != "Sealed Laptop" {
		t.Fatalf("sealed member label = %q, want %q", got, "Sealed Laptop")
	}
	if got := acct.GetMembers()[1].GetReportedLabel(); got != "Legacy Desktop" {
		t.Fatalf("legacy member label = %q, want %q", got, "Legacy Desktop")
	}

	// Without a key, sealed bodies stay cleared while the legacy member keeps its plaintext label.
	unkeyed := NewRemote(url, "token", nil)
	unkeyedResp, err := unkeyed.ListSyncedAgentAccounts(t.Context())
	if err != nil {
		t.Fatalf("unkeyed ListSyncedAgentAccounts: %v", err)
	}
	unkeyedAcct := unkeyedResp.GetAccounts()[0]
	if unkeyedAcct.GetLabel() != "" {
		t.Fatalf("unkeyed account label = %q, want empty", unkeyedAcct.GetLabel())
	}
	if got := unkeyedAcct.GetMembers()[0].GetReportedLabel(); got != "" {
		t.Fatalf("unkeyed sealed member label = %q, want empty", got)
	}
	if got := unkeyedAcct.GetMembers()[1].GetReportedLabel(); got != "Legacy Desktop" {
		t.Fatalf("unkeyed legacy member label = %q, want %q", got, "Legacy Desktop")
	}
}
