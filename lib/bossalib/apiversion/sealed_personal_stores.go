package apiversion

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

// SealedPersonalStoresChange gives older pins empty body fields instead of
// ciphertext for sealed saved views, user preferences and agent accounts.
// The server cannot recover plaintext on behalf of clients without content keys.
type SealedPersonalStoresChange struct{}

func (SealedPersonalStoresChange) Version() Version { return V20261110 }

func (SealedPersonalStoresChange) TransformResponse(method string, msg any) {
	if transformSavedViewResponse(method, msg) {
		return
	}
	if transformUserPreferencesResponse(method, msg) {
		return
	}
	if transformSyncedAgentAccountResponse(method, msg) {
		return
	}
	transformAgentAccountResponse(method, msg)
}

func transformSavedViewResponse(method string, msg any) bool {
	switch method {
	case bossanovav1connect.OrchestratorServiceListSavedViewsProcedure:
		if resp, ok := msg.(*pb.ListSavedViewsResponse); ok && resp != nil {
			downconvertSavedViews(resp.Views)
		}
	case bossanovav1connect.OrchestratorServiceCreateSavedViewProcedure:
		if resp, ok := msg.(*pb.CreateSavedViewResponse); ok && resp != nil {
			resp.View = downconvertSavedView(resp.View)
		}
	case bossanovav1connect.OrchestratorServiceUpdateSavedViewProcedure:
		if resp, ok := msg.(*pb.UpdateSavedViewResponse); ok && resp != nil {
			resp.View = downconvertSavedView(resp.View)
		}
	case bossanovav1connect.OrchestratorServiceReorderSavedViewsProcedure:
		if resp, ok := msg.(*pb.ReorderSavedViewsResponse); ok && resp != nil {
			downconvertSavedViews(resp.Views)
		}
	default:
		return false
	}
	return true
}

func transformUserPreferencesResponse(method string, msg any) bool {
	switch method {
	case bossanovav1connect.OrchestratorServiceGetUserPreferencesProcedure:
		if resp, ok := msg.(*pb.GetUserPreferencesResponse); ok && resp != nil {
			resp.Preferences = downconvertUserPreferences(resp.Preferences)
		}
	case bossanovav1connect.OrchestratorServiceUpdateUserPreferencesProcedure:
		if resp, ok := msg.(*pb.UpdateUserPreferencesResponse); ok && resp != nil {
			resp.Preferences = downconvertUserPreferences(resp.Preferences)
		}
	default:
		return false
	}
	return true
}

func transformSyncedAgentAccountResponse(method string, msg any) bool {
	switch method {
	case bossanovav1connect.OrchestratorServiceListSyncedAgentAccountsProcedure:
		if resp, ok := msg.(*pb.ListSyncedAgentAccountsResponse); ok && resp != nil {
			for i := range resp.Accounts {
				resp.Accounts[i] = downconvertSyncedAgentAccount(resp.Accounts[i])
			}
		}
	case bossanovav1connect.OrchestratorServiceUpdateSyncedAgentAccountProcedure:
		if resp, ok := msg.(*pb.UpdateSyncedAgentAccountResponse); ok && resp != nil {
			resp.Account = downconvertSyncedAgentAccount(resp.Account)
		}
	case bossanovav1connect.OrchestratorServiceListCredentialAgentAccountsProcedure:
		if resp, ok := msg.(*pb.ListCredentialAgentAccountsResponse); ok && resp != nil {
			for i := range resp.Accounts {
				resp.Accounts[i] = downconvertCredentialAgentAccount(resp.Accounts[i])
			}
		}
	default:
		return false
	}
	return true
}

func transformAgentAccountResponse(method string, msg any) {
	switch method {
	case bossanovav1connect.OrchestratorServiceProxyListAgentAccountsProcedure:
		if resp, ok := msg.(*pb.ProxyListAgentAccountsResponse); ok && resp != nil {
			downconvertAgentAccounts(resp.Accounts)
		}
	case bossanovav1connect.OrchestratorServiceProxyManageListAgentAccountsProcedure:
		if resp, ok := msg.(*pb.ProxyManageListAgentAccountsResponse); ok && resp != nil {
			downconvertAgentAccounts(resp.Accounts)
		}
	case bossanovav1connect.OrchestratorServiceProxyAddAgentAccountProcedure:
		if resp, ok := msg.(*pb.ProxyAddAgentAccountResponse); ok && resp != nil {
			resp.Account = downconvertAgentAccount(resp.Account)
		}
	case bossanovav1connect.OrchestratorServiceProxyUpdateAgentAccountProcedure:
		if resp, ok := msg.(*pb.ProxyUpdateAgentAccountResponse); ok && resp != nil {
			resp.Account = downconvertAgentAccount(resp.Account)
		}
	case bossanovav1connect.OrchestratorServiceProxyRefreshAgentAccountProcedure:
		if resp, ok := msg.(*pb.ProxyRefreshAgentAccountResponse); ok && resp != nil {
			resp.Account = downconvertAgentAccount(resp.Account)
		}
	case bossanovav1connect.OrchestratorServiceProxyTestAgentAccountProcedure:
		if resp, ok := msg.(*pb.ProxyTestAgentAccountResponse); ok && resp != nil {
			resp.Account = downconvertAgentAccount(resp.Account)
		}
	}
}

func downconvertSavedViews(views []*pb.SavedView) {
	for i := range views {
		views[i] = downconvertSavedView(views[i])
	}
}

func downconvertSavedView(v *pb.SavedView) *pb.SavedView {
	if v.GetSealedBody() == nil {
		return v
	}
	header := envelope.Header(v)
	header.SealedBody = nil
	return header
}

func downconvertUserPreferences(p *pb.UserPreferences) *pb.UserPreferences {
	if p.GetSealedBody() == nil {
		return p
	}
	header := envelope.Header(p)
	header.SealedBody = nil
	return header
}

func downconvertSyncedAgentAccount(a *pb.SyncedAgentAccount) *pb.SyncedAgentAccount {
	if a == nil {
		return nil
	}
	hasSealedMember := false
	for _, m := range a.Members {
		if m.GetSealedBody() != nil {
			hasSealedMember = true
			break
		}
	}
	if a.GetSealedBody() == nil && !hasSealedMember {
		return a
	}

	var out *pb.SyncedAgentAccount
	if a.GetSealedBody() != nil {
		out = envelope.Header(a)
		out.SealedBody = nil
	} else {
		out = proto.CloneOf(a)
	}
	if len(a.Members) > 0 {
		members := make([]*pb.SyncedAgentAccountMember, len(a.Members))
		for i, m := range a.Members {
			members[i] = downconvertSyncedAgentAccountMember(m)
		}
		out.Members = members
	}
	return out
}

func downconvertSyncedAgentAccountMember(m *pb.SyncedAgentAccountMember) *pb.SyncedAgentAccountMember {
	if m.GetSealedBody() == nil {
		return proto.CloneOf(m)
	}
	header := envelope.Header(m)
	header.SealedBody = nil
	return header
}

// downconvertCredentialAgentAccount strips sealed_body and clears is_in_scope
// for sealed rows on older pins: older daemons cannot open the sealed label and
// would otherwise insert a blank-label local row or fail Reconnect on
// UNIQUE(provider, label). Keeping the entry in the response still lets key
// rolls re-encrypt every account's credential blob.
func downconvertCredentialAgentAccount(a *pb.CredentialAgentAccount) *pb.CredentialAgentAccount {
	if a.GetSealedBody() == nil {
		return a
	}
	header := envelope.Header(a)
	header.SealedBody = nil
	header.IsInScope = false
	return header
}

func downconvertAgentAccounts(accounts []*pb.AgentAccount) {
	for i := range accounts {
		accounts[i] = downconvertAgentAccount(accounts[i])
	}
}

func downconvertAgentAccount(a *pb.AgentAccount) *pb.AgentAccount {
	if a == nil {
		return nil
	}
	if a.GetSealedBody() == nil && a.GetSyncedLabelSealedBody() == nil && a.GetReportedLabelSealedBody() == nil {
		return a
	}
	var out *pb.AgentAccount
	if a.GetSealedBody() != nil {
		out = envelope.Header(a)
		out.SealedBody = nil
	} else {
		out = proto.CloneOf(a)
	}
	out.SyncedLabelSealedBody = nil
	out.ReportedLabelSealedBody = nil
	return out
}
