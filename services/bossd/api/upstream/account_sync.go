package upstream

import (
	"context"
	"fmt"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/proto"
)

const agentAccountLabelHashPurpose = "agent-account-label v1"

var (
	agentAccountIdentityFields             = []string{"id", "provider"}
	syncedAgentAccountIdentityFields       = []string{"provider"}
	syncedAgentAccountMemberIdentityFields = []string{"local_agent_account_id"}
)

// AgentAccountSyncHandler applies domain metadata without exposing protobufs internally.
type AgentAccountSyncHandler interface {
	Apply(context.Context, domain.ApplyAgentAccountSync) error
}

// Apply delegates a metadata sync to the daemon-owned applier.
func (a *CommandHandlerAdapter) Apply(ctx context.Context, cmd domain.ApplyAgentAccountSync) error {
	if a.AccountSync == nil {
		return fmt.Errorf("account sync applier not wired")
	}
	if err := a.AccountSync.Apply(ctx, cmd); err != nil {
		return err
	}
	if publisher, ok := a.CredentialSync.(interface {
		PublishLocal(context.Context, string) error
	}); ok {
		return publisher.PublishLocal(ctx, cmd.LocalAgentAccountID)
	}
	return nil
}

func (c *StreamClient) dispatchApplyAgentAccountSync(ctx context.Context, id string, cmd *pb.ApplyAgentAccountSyncCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	handler, ok := c.commandHandler.(AgentAccountSyncHandler)
	if !ok {
		return commandErrCode(id, "account sync applier not wired", pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION)
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		err := handler.Apply(ctx, domain.ApplyAgentAccountSync{LocalAgentAccountID: cmd.GetLocalAgentAccountId(), SyncedAgentAccountID: cmd.GetSyncedAgentAccountId(), Version: cmd.GetVersion(), DesiredStatus: cmd.GetDesiredStatus(), Priority: int(cmd.GetPriority()), IsQuarantined: cmd.GetIsQuarantined(), ShouldVerifyAuth: cmd.GetShouldVerifyAuth()})
		if err != nil {
			return commandErrCode(id, err.Error(), classifyCommandError(err))
		}
		return commandOK(id, nil)
	})
}

func (r *cloudRedactor) agentAccount(ctx context.Context, account *pb.AgentAccount) *pb.AgentAccount {
	cloned := proto.CloneOf(account)
	r.redactForCloud(ctx, cloned)
	return cloned
}

func (r *cloudRedactor) agentAccountUsageReport(ctx context.Context, report *pb.AgentAccountUsageReport) *pb.AgentAccountUsageReport {
	cloned := proto.CloneOf(report)
	r.redactForCloud(ctx, cloned)
	return cloned
}

func (r *cloudRedactor) sealAgentAccount(account *pb.AgentAccount) {
	var scope contentkeys.Scope
	var known bool
	if r.client.contentKeys != nil {
		scope, known = r.client.contentKeys.UserScope()
	}
	key, ref, ready, redact := r.sealingKey(scope, known)
	defer clear(key)
	if !redact {
		return
	}
	if !ready {
		stripAgentAccountFailClosed(account)
		return
	}
	wireRef := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(ref.ScopeKind), ScopeId: ref.ScopeID, KeyVersion: ref.Version}
	if account.GetSealedBody() != nil {
		if agentAccountSealedUnder(account, wireRef) {
			replaceProto(account, envelope.Header(account))
			return
		}
		stripAgentAccountFailClosed(account)
		return
	}
	if !r.sealAgentAccountBody(account, scope.ID, key, wireRef) {
		stripAgentAccountFailClosed(account)
	}
}

func (r *cloudRedactor) sealAgentAccountBody(account *pb.AgentAccount, userID string, key []byte, wireRef *pb.ContentKeyRef) bool {
	if normalized := agentcred.NormalizeLabel(account.GetLabel()); normalized != "" {
		v1Key, ok := r.client.contentKeys.Key(contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: userID, Version: 1})
		if !ok {
			return false
		}
		defer clear(v1Key)
		hash, err := contentkey.KeyedHash(v1Key, agentAccountLabelHashPurpose, normalized)
		if err != nil {
			return false
		}
		account.NormalizedLabelHash = hash
	}
	sealer := cloudBodySealer{key: key}
	syncedSealed, err := envelope.Seal(&pb.SyncedAgentAccount{
		Provider: account.GetProvider(),
		Label:    account.GetLabel(),
	}, wireRef, syncedAgentAccountIdentityFields, sealer)
	if err != nil {
		return false
	}
	memberSealed, err := envelope.Seal(&pb.SyncedAgentAccountMember{
		LocalAgentAccountId: account.GetId(),
		ReportedLabel:       account.GetLabel(),
	}, wireRef, syncedAgentAccountMemberIdentityFields, sealer)
	if err != nil {
		return false
	}
	account.SyncedLabelSealedBody = syncedSealed.GetSealedBody()
	account.ReportedLabelSealedBody = memberSealed.GetSealedBody()
	sealed, err := envelope.Seal(account, wireRef, agentAccountIdentityFields, sealer)
	if err != nil {
		return false
	}
	replaceProto(account, sealed)
	return true
}

func agentAccountSealedUnder(account *pb.AgentAccount, wireRef *pb.ContentKeyRef) bool {
	if !proto.Equal(account.GetSealedBody().GetKeyRef(), wireRef) {
		return false
	}
	if sb := account.GetSyncedLabelSealedBody(); sb != nil && !proto.Equal(sb.GetKeyRef(), wireRef) {
		return false
	}
	if sb := account.GetReportedLabelSealedBody(); sb != nil && !proto.Equal(sb.GetKeyRef(), wireRef) {
		return false
	}
	return true
}

func stripAgentAccountFailClosed(account *pb.AgentAccount) {
	header := envelope.Header(account)
	header.SealedBody = nil
	header.SyncedLabelSealedBody = nil
	header.ReportedLabelSealedBody = nil
	header.NormalizedLabelHash = ""
	replaceProto(account, header)
}

func (r *cloudRedactor) sealAgentAccountUsageReport(report *pb.AgentAccountUsageReport) {
	if report.GetUsage() == nil && report.GetSealedBody() == nil {
		return
	}
	var scope contentkeys.Scope
	var known bool
	if r.client.contentKeys != nil {
		scope, known = r.client.contentKeys.UserScope()
	}
	key, ref, ready, redact := r.sealingKey(scope, known)
	defer clear(key)
	if !redact {
		return
	}
	sealed := sealEgress(report, nil, key, ref, ready)
	if sealed.GetSealedBody() == nil {
		sealed.Usage = nil
	}
	replaceProto(report, sealed)
}
