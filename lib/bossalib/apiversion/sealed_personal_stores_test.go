package apiversion

import (
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSealedPersonalStoresTransform_SavedViews(t *testing.T) {
	created := timestamppb.New(time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC))
	makeView := func() *pb.SavedView {
		return &pb.SavedView{
			Id:          "view-1",
			Name:        "stray-name",
			Description: "stray-desc",
			Filter:      &pb.ViewFilter{Clauses: []*pb.ViewFilterClause{{Facet: "status", Values: []string{"working"}}}},
			Display:     &pb.ViewDisplay{Layout: pb.SessionsLayout_SESSIONS_LAYOUT_LIST},
			Position:    2,
			CreatedAt:   created,
			UpdatedAt:   created,
			SealedBody:  &pb.SealedBody{Ciphertext: []byte("view-ct")},
		}
	}

	cases := []struct {
		name   string
		method string
		build  func(*pb.SavedView) any
		get    func(any) *pb.SavedView
	}{
		{
			name:   "ListSavedViews",
			method: bossanovav1connect.OrchestratorServiceListSavedViewsProcedure,
			build:  func(v *pb.SavedView) any { return &pb.ListSavedViewsResponse{Views: []*pb.SavedView{v}} },
			get:    func(m any) *pb.SavedView { return m.(*pb.ListSavedViewsResponse).GetViews()[0] },
		},
		{
			name:   "CreateSavedView",
			method: bossanovav1connect.OrchestratorServiceCreateSavedViewProcedure,
			build:  func(v *pb.SavedView) any { return &pb.CreateSavedViewResponse{View: v} },
			get:    func(m any) *pb.SavedView { return m.(*pb.CreateSavedViewResponse).GetView() },
		},
		{
			name:   "UpdateSavedView",
			method: bossanovav1connect.OrchestratorServiceUpdateSavedViewProcedure,
			build:  func(v *pb.SavedView) any { return &pb.UpdateSavedViewResponse{View: v} },
			get:    func(m any) *pb.SavedView { return m.(*pb.UpdateSavedViewResponse).GetView() },
		},
		{
			name:   "ReorderSavedViews",
			method: bossanovav1connect.OrchestratorServiceReorderSavedViewsProcedure,
			build:  func(v *pb.SavedView) any { return &pb.ReorderSavedViewsResponse{Views: []*pb.SavedView{v}} },
			get:    func(m any) *pb.SavedView { return m.(*pb.ReorderSavedViewsResponse).GetViews()[0] },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, version := range []Version{V20261109, DefaultRegistry().Current()} {
				original := makeView()
				resp := tc.build(original)
				ProductionChanges().Apply(tc.method, resp, version)
				got := tc.get(resp)
				if version == DefaultRegistry().Current() {
					if !proto.Equal(got, original) {
						t.Fatal("current response changed")
					}
				} else {
					if got.GetId() != "view-1" || got.GetPosition() != 2 || !got.GetCreatedAt().AsTime().Equal(created.AsTime()) {
						t.Fatalf("old pin lost header fields: %v", got)
					}
					if got.GetName() != "" || got.GetDescription() != "" || got.GetFilter() != nil || got.GetDisplay() != nil || got.GetSealedBody() != nil {
						t.Fatalf("old pin retained body or ciphertext: %v", got)
					}
				}
				if original.GetName() != "stray-name" || original.GetSealedBody() == nil {
					t.Fatal("transform mutated shared source")
				}
			}

			legacy := &pb.SavedView{Id: "view-legacy", Name: "Plain"}
			resp := tc.build(legacy)
			SealedPersonalStoresChange{}.TransformResponse(tc.method, resp)
			if tc.get(resp).GetName() != "Plain" {
				t.Fatal("legacy saved view changed")
			}
		})
	}
}

func TestSealedPersonalStoresTransform_UserPreferences(t *testing.T) {
	updated := timestamppb.New(time.Date(2026, time.December, 1, 11, 0, 0, 0, time.UTC))
	makePrefs := func() *pb.UserPreferences {
		return &pb.UserPreferences{
			Theme:             pb.UserTheme_USER_THEME_DARK,
			SessionOpenTarget: pb.SessionOpenTarget_SESSION_OPEN_TARGET_CHAT,
			SessionsLayout:    pb.SessionsLayout_SESSIONS_LAYOUT_BOARD,
			IsIdleShown:       true,
			PinnedActions:     []string{"chat", "serve"},
			IsNotifyAllOrgs:   true,
			UpdatedAt:         updated,
			SealedBody:        &pb.SealedBody{Ciphertext: []byte("prefs-ct")},
		}
	}

	cases := []struct {
		name   string
		method string
		build  func(*pb.UserPreferences) any
		get    func(any) *pb.UserPreferences
	}{
		{
			name:   "GetUserPreferences",
			method: bossanovav1connect.OrchestratorServiceGetUserPreferencesProcedure,
			build:  func(p *pb.UserPreferences) any { return &pb.GetUserPreferencesResponse{Preferences: p} },
			get:    func(m any) *pb.UserPreferences { return m.(*pb.GetUserPreferencesResponse).GetPreferences() },
		},
		{
			name:   "UpdateUserPreferences",
			method: bossanovav1connect.OrchestratorServiceUpdateUserPreferencesProcedure,
			build:  func(p *pb.UserPreferences) any { return &pb.UpdateUserPreferencesResponse{Preferences: p} },
			get:    func(m any) *pb.UserPreferences { return m.(*pb.UpdateUserPreferencesResponse).GetPreferences() },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, version := range []Version{V20261109, DefaultRegistry().Current()} {
				original := makePrefs()
				resp := tc.build(original)
				ProductionChanges().Apply(tc.method, resp, version)
				got := tc.get(resp)
				if version == DefaultRegistry().Current() {
					if !proto.Equal(got, original) {
						t.Fatal("current response changed")
					}
				} else {
					if !got.GetUpdatedAt().AsTime().Equal(updated.AsTime()) {
						t.Fatalf("old pin lost updated_at header: %v", got)
					}
					if got.GetTheme() != pb.UserTheme_USER_THEME_UNSPECIFIED || len(got.GetPinnedActions()) != 0 || got.GetIsIdleShown() || got.GetIsNotifyAllOrgs() || got.GetSealedBody() != nil {
						t.Fatalf("old pin retained body or ciphertext: %v", got)
					}
				}
				if original.GetTheme() != pb.UserTheme_USER_THEME_DARK || original.GetSealedBody() == nil {
					t.Fatal("transform mutated shared source")
				}
			}

			legacy := &pb.UserPreferences{Theme: pb.UserTheme_USER_THEME_DARK, PinnedActions: []string{"chat"}}
			resp := tc.build(legacy)
			SealedPersonalStoresChange{}.TransformResponse(tc.method, resp)
			if tc.get(resp).GetTheme() != pb.UserTheme_USER_THEME_DARK {
				t.Fatal("legacy preferences changed")
			}
		})
	}
}

func TestSealedPersonalStoresTransform_SyncedAgentAccounts(t *testing.T) {
	makeSynced := func() *pb.SyncedAgentAccount {
		return &pb.SyncedAgentAccount{
			Id:            "sync-1",
			Provider:      "claude",
			Label:         "stray-label",
			DesiredStatus: "active",
			Priority:      1,
			SealedBody:    &pb.SealedBody{Ciphertext: []byte("sync-ct")},
			Members: []*pb.SyncedAgentAccountMember{
				{
					DaemonId:            "daemon-sealed",
					LocalAgentAccountId: "acct-1",
					ReportedLabel:       "stray-reported",
					SealedBody:          &pb.SealedBody{Ciphertext: []byte("member-ct")},
				},
				{
					DaemonId:            "daemon-legacy",
					LocalAgentAccountId: "acct-2",
					ReportedLabel:       "legacy-reported",
				},
			},
		}
	}

	cases := []struct {
		name   string
		method string
		build  func(*pb.SyncedAgentAccount) any
		get    func(any) *pb.SyncedAgentAccount
	}{
		{
			name:   "ListSyncedAgentAccounts",
			method: bossanovav1connect.OrchestratorServiceListSyncedAgentAccountsProcedure,
			build: func(a *pb.SyncedAgentAccount) any {
				return &pb.ListSyncedAgentAccountsResponse{Accounts: []*pb.SyncedAgentAccount{a}}
			},
			get: func(m any) *pb.SyncedAgentAccount { return m.(*pb.ListSyncedAgentAccountsResponse).GetAccounts()[0] },
		},
		{
			name:   "UpdateSyncedAgentAccount",
			method: bossanovav1connect.OrchestratorServiceUpdateSyncedAgentAccountProcedure,
			build:  func(a *pb.SyncedAgentAccount) any { return &pb.UpdateSyncedAgentAccountResponse{Account: a} },
			get:    func(m any) *pb.SyncedAgentAccount { return m.(*pb.UpdateSyncedAgentAccountResponse).GetAccount() },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, version := range []Version{V20261109, DefaultRegistry().Current()} {
				original := makeSynced()
				resp := tc.build(original)
				ProductionChanges().Apply(tc.method, resp, version)
				got := tc.get(resp)
				if version == DefaultRegistry().Current() {
					if !proto.Equal(got, original) {
						t.Fatal("current response changed")
					}
				} else {
					if got.GetId() != "sync-1" || got.GetProvider() != "claude" || got.GetPriority() != 1 {
						t.Fatalf("old pin lost header fields: %v", got)
					}
					if got.GetLabel() != "" || got.GetSealedBody() != nil {
						t.Fatalf("old pin retained account body or ciphertext: %v", got)
					}
					if len(got.GetMembers()) != 2 {
						t.Fatalf("old pin lost members: %v", got)
					}
					m0 := got.GetMembers()[0]
					if m0.GetDaemonId() != "daemon-sealed" || m0.GetReportedLabel() != "" || m0.GetSealedBody() != nil {
						t.Fatalf("old pin retained sealed member body or ciphertext: %v", m0)
					}
					m1 := got.GetMembers()[1]
					if m1.GetDaemonId() != "daemon-legacy" || m1.GetReportedLabel() != "legacy-reported" || m1.GetSealedBody() != nil {
						t.Fatalf("old pin altered legacy member: %v", m1)
					}
				}
				if original.GetLabel() != "stray-label" || original.GetSealedBody() == nil || original.GetMembers()[0].GetReportedLabel() != "stray-reported" || original.GetMembers()[0].GetSealedBody() == nil {
					t.Fatal("transform mutated shared source")
				}
			}

			mixed := &pb.SyncedAgentAccount{
				Id:    "sync-mixed",
				Label: "Legacy Account",
				Members: []*pb.SyncedAgentAccountMember{
					{DaemonId: "d1", ReportedLabel: "stray", SealedBody: &pb.SealedBody{Ciphertext: []byte("m-ct")}},
				},
			}
			resp := tc.build(mixed)
			SealedPersonalStoresChange{}.TransformResponse(tc.method, resp)
			got := tc.get(resp)
			if got.GetLabel() != "Legacy Account" || got.GetMembers()[0].GetReportedLabel() != "" || got.GetMembers()[0].GetSealedBody() != nil {
				t.Fatalf("mixed account down-convert unexpected: %v", got)
			}
			if mixed.GetMembers()[0].GetReportedLabel() != "stray" || mixed.GetMembers()[0].GetSealedBody() == nil {
				t.Fatal("mixed account mutated shared source")
			}

			legacy := &pb.SyncedAgentAccount{Id: "sync-legacy", Label: "Legacy", Members: []*pb.SyncedAgentAccountMember{{DaemonId: "d1", ReportedLabel: "Plain"}}}
			legacyResp := tc.build(legacy)
			SealedPersonalStoresChange{}.TransformResponse(tc.method, legacyResp)
			if tc.get(legacyResp).GetLabel() != "Legacy" || tc.get(legacyResp).GetMembers()[0].GetReportedLabel() != "Plain" {
				t.Fatal("legacy synced account changed")
			}
		})
	}
}

func TestSealedPersonalStoresTransform_AgentAccounts(t *testing.T) {
	makeAccount := func() *pb.AgentAccount {
		return &pb.AgentAccount{
			Id:                      "acct-1",
			Provider:                "claude",
			Label:                   "stray-label",
			Status:                  "active",
			Priority:                1,
			LastTestError:           "stray-error",
			Usage:                   &pb.UsageSnapshot{Status: "allowed"},
			NormalizedLabelHash:     "hash-1",
			SealedBody:              &pb.SealedBody{Ciphertext: []byte("acct-ct")},
			SyncedLabelSealedBody:   &pb.SealedBody{Ciphertext: []byte("synced-label-ct")},
			ReportedLabelSealedBody: &pb.SealedBody{Ciphertext: []byte("reported-label-ct")},
		}
	}

	cases := []struct {
		name   string
		method string
		build  func(*pb.AgentAccount) any
		get    func(any) *pb.AgentAccount
	}{
		{
			name:   "ProxyListAgentAccounts",
			method: bossanovav1connect.OrchestratorServiceProxyListAgentAccountsProcedure,
			build: func(a *pb.AgentAccount) any {
				return &pb.ProxyListAgentAccountsResponse{Accounts: []*pb.AgentAccount{a}}
			},
			get: func(m any) *pb.AgentAccount { return m.(*pb.ProxyListAgentAccountsResponse).GetAccounts()[0] },
		},
		{
			name:   "ProxyManageListAgentAccounts",
			method: bossanovav1connect.OrchestratorServiceProxyManageListAgentAccountsProcedure,
			build: func(a *pb.AgentAccount) any {
				return &pb.ProxyManageListAgentAccountsResponse{Accounts: []*pb.AgentAccount{a}}
			},
			get: func(m any) *pb.AgentAccount { return m.(*pb.ProxyManageListAgentAccountsResponse).GetAccounts()[0] },
		},
		{
			name:   "ProxyAddAgentAccount",
			method: bossanovav1connect.OrchestratorServiceProxyAddAgentAccountProcedure,
			build:  func(a *pb.AgentAccount) any { return &pb.ProxyAddAgentAccountResponse{Account: a} },
			get:    func(m any) *pb.AgentAccount { return m.(*pb.ProxyAddAgentAccountResponse).GetAccount() },
		},
		{
			name:   "ProxyUpdateAgentAccount",
			method: bossanovav1connect.OrchestratorServiceProxyUpdateAgentAccountProcedure,
			build:  func(a *pb.AgentAccount) any { return &pb.ProxyUpdateAgentAccountResponse{Account: a} },
			get:    func(m any) *pb.AgentAccount { return m.(*pb.ProxyUpdateAgentAccountResponse).GetAccount() },
		},
		{
			name:   "ProxyRefreshAgentAccount",
			method: bossanovav1connect.OrchestratorServiceProxyRefreshAgentAccountProcedure,
			build:  func(a *pb.AgentAccount) any { return &pb.ProxyRefreshAgentAccountResponse{Account: a} },
			get:    func(m any) *pb.AgentAccount { return m.(*pb.ProxyRefreshAgentAccountResponse).GetAccount() },
		},
		{
			name:   "ProxyTestAgentAccount",
			method: bossanovav1connect.OrchestratorServiceProxyTestAgentAccountProcedure,
			build:  func(a *pb.AgentAccount) any { return &pb.ProxyTestAgentAccountResponse{Account: a} },
			get:    func(m any) *pb.AgentAccount { return m.(*pb.ProxyTestAgentAccountResponse).GetAccount() },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, version := range []Version{V20261109, DefaultRegistry().Current()} {
				original := makeAccount()
				resp := tc.build(original)
				ProductionChanges().Apply(tc.method, resp, version)
				got := tc.get(resp)
				if version == DefaultRegistry().Current() {
					if !proto.Equal(got, original) {
						t.Fatal("current response changed")
					}
				} else {
					if got.GetId() != "acct-1" || got.GetProvider() != "claude" || got.GetStatus() != "active" || got.GetNormalizedLabelHash() != "hash-1" {
						t.Fatalf("old pin lost header fields: %v", got)
					}
					if got.GetLabel() != "" || got.GetLastTestError() != "" || got.GetUsage() != nil {
						t.Fatalf("old pin retained body fields: %v", got)
					}
					if got.GetSealedBody() != nil || got.GetSyncedLabelSealedBody() != nil || got.GetReportedLabelSealedBody() != nil {
						t.Fatalf("old pin retained ciphertext envelopes: %v", got)
					}
				}
				if original.GetLabel() != "stray-label" || original.GetSealedBody() == nil || original.GetSyncedLabelSealedBody() == nil || original.GetReportedLabelSealedBody() == nil {
					t.Fatal("transform mutated shared source")
				}
			}

			labelOnly := &pb.AgentAccount{
				Id:                      "acct-label-only",
				Label:                   "Plain",
				SyncedLabelSealedBody:   &pb.SealedBody{Ciphertext: []byte("s-ct")},
				ReportedLabelSealedBody: &pb.SealedBody{Ciphertext: []byte("r-ct")},
			}
			labelResp := tc.build(labelOnly)
			SealedPersonalStoresChange{}.TransformResponse(tc.method, labelResp)
			got := tc.get(labelResp)
			if got.GetLabel() != "Plain" || got.GetSyncedLabelSealedBody() != nil || got.GetReportedLabelSealedBody() != nil {
				t.Fatalf("label-only sealed envelopes not cleared cleanly: %v", got)
			}
			if labelOnly.GetSyncedLabelSealedBody() == nil || labelOnly.GetReportedLabelSealedBody() == nil {
				t.Fatal("label-only transform mutated shared source")
			}

			legacy := &pb.AgentAccount{Id: "acct-legacy", Label: "Legacy"}
			legacyResp := tc.build(legacy)
			SealedPersonalStoresChange{}.TransformResponse(tc.method, legacyResp)
			if tc.get(legacyResp).GetLabel() != "Legacy" {
				t.Fatal("legacy agent account changed")
			}
		})
	}
}

func TestSealedPersonalStoresTransform_CredentialAgentAccounts(t *testing.T) {
	makeAccount := func() *pb.CredentialAgentAccount {
		return &pb.CredentialAgentAccount{
			SyncedAgentAccountId: "sync-1",
			Provider:             "claude",
			Label:                "stray-label",
			DesiredStatus:        "active",
			Priority:             2,
			IsInScope:            true,
			SealedBody:           &pb.SealedBody{Ciphertext: []byte("cred-ct")},
		}
	}

	method := bossanovav1connect.OrchestratorServiceListCredentialAgentAccountsProcedure
	for _, version := range []Version{V20261109, DefaultRegistry().Current()} {
		original := makeAccount()
		resp := &pb.ListCredentialAgentAccountsResponse{Accounts: []*pb.CredentialAgentAccount{original}}
		ProductionChanges().Apply(method, resp, version)
		got := resp.GetAccounts()[0]
		if version == DefaultRegistry().Current() {
			if !proto.Equal(got, original) {
				t.Fatal("current response changed")
			}
		} else {
			if got.GetSyncedAgentAccountId() != "sync-1" || got.GetProvider() != "claude" || got.GetDesiredStatus() != "active" || got.GetPriority() != 2 {
				t.Fatalf("old pin lost header fields: %v", got)
			}
			if got.GetLabel() != "" || got.GetSealedBody() != nil || got.GetIsInScope() {
				t.Fatalf("old pin kept label, ciphertext, or in-scope flag on sealed credential account: %v", got)
			}
		}
		if original.GetLabel() != "stray-label" || !original.GetIsInScope() || original.GetSealedBody() == nil {
			t.Fatal("transform mutated shared source")
		}
	}

	legacy := &pb.CredentialAgentAccount{
		SyncedAgentAccountId: "sync-legacy",
		Provider:             "codex",
		Label:                "Legacy",
		IsInScope:            true,
	}
	legacyResp := &pb.ListCredentialAgentAccountsResponse{Accounts: []*pb.CredentialAgentAccount{legacy}}
	SealedPersonalStoresChange{}.TransformResponse(method, legacyResp)
	gotLegacy := legacyResp.GetAccounts()[0]
	if gotLegacy.GetLabel() != "Legacy" || !gotLegacy.GetIsInScope() {
		t.Fatalf("legacy credential account changed: %v", gotLegacy)
	}
}

func TestSealedPersonalStoresTransform_NoOps(t *testing.T) {
	sealed := &pb.CreateSavedViewResponse{View: &pb.SavedView{Id: "v1", SealedBody: &pb.SealedBody{Ciphertext: []byte("ct")}}}
	SealedPersonalStoresChange{}.TransformResponse("unrelated", sealed)
	if sealed.View.SealedBody == nil {
		t.Fatal("unrelated method changed")
	}
	SealedPersonalStoresChange{}.TransformResponse(bossanovav1connect.OrchestratorServiceCreateSavedViewProcedure, &pb.ListSavedViewsResponse{})
	SealedPersonalStoresChange{}.TransformResponse(bossanovav1connect.OrchestratorServiceCreateSavedViewProcedure, (*pb.CreateSavedViewResponse)(nil))
}
