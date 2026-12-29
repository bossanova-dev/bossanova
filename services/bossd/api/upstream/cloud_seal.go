package upstream

import (
	"context"
	"fmt"
	"strings"

	"github.com/recurser/bossalib/archiverefusal"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
)

// SessionContentKeys supplies locally cached routing and the rotation-gated key.
type SessionContentKeys interface {
	SessionScope(organizationID, origin string) (contentkeys.SessionScope, bool)
	// PersonalScope is the scope of a repository known to have no origin.
	PersonalScope() (contentkeys.SessionScope, bool)
	UserScope() (contentkeys.Scope, bool)
	SealingKey(contentkeys.Scope) ([]byte, contentkey.KeyRef, bool)
	// Key returns any held version, so a body sealed before a rotation still opens.
	Key(contentkey.KeyRef) ([]byte, bool)
	AllowsPlaintext(contentkeys.Scope) bool
	AllowsUnscopedPlaintext() bool
	Reopened() uint64
}

// contentKeysReopened lets a stream re-send what it sent header-only while the egress gate was closed.
func (c *StreamClient) contentKeysReopened() uint64 {
	if c.contentKeys == nil {
		return 0
	}
	return c.contentKeys.Reopened()
}

var sessionIdentityFields = []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"}
var chatIdentityFields = []string{"id", "session_id", "agent_session_id", "created_at"}
var agentChatIdentityFields = []string{"id", "session_id", "agent_session_id", "created_at"}
var chatStatusIdentityFields = []string{"session_id", "agent_session_id"}
var humanTaskNoticeIdentityFields = []string{"human_task_id", "session_id", "agent_session_id"}
var broadcastIdentityFields = []string{"broadcast_id", "origin_chat_id", "selector", "expires_at"}
var callbackIdentityFields = []string{"id", "target_chat_id"}
var noteIdentityFields = []string{"id", "repo_id"}
var commandErrorIdentityFields = []string{"command_id"}
var cronJobIdentityFields = []string{"id", "repo_id"}
var prSummaryIdentityFields = []string{"number"}
var trackerIssueIdentityFields = []string{"external_id"}
var repoIdentityFields = []string{"id"}
var repoSetupFieldIdentityFields = []string{"key"}
var transcriptIdentityFields []string
var chatFileIdentityFields = []string{"file_name", "offset"}
var heldReplyIdentityFields = []string{"id", "agent_session_id"}
var timelineStepIdentityFields []string
var sessionServeIdentityFields []string
var checkSnapshotIdentityFields = []string{"head_sha"}
var repairDoctorCheckIdentityFields []string
var repairLogSnapshotIdentityFields []string
var agentSignInIdentityFields = []string{"id", "provider"}

func (r *cloudRedactor) resultScope(ctx context.Context) (contentkeys.Scope, bool) {
	var scope contentkeys.Scope
	for i, repo := range r.scope {
		next, ok := r.client.repoContentScope(ctx, repo)
		if !ok || i > 0 && next != scope {
			return contentkeys.Scope{}, false
		}
		scope = next
	}
	return scope, len(r.scope) > 0
}

func sealContent[T any, M envelope.Message[T]](r *cloudRedactor, msg M, scope contentkeys.Scope, known bool, fields []string) {
	key, ref, ready, redact := r.sealingKey(scope, known)
	if redact {
		replaceProto(msg, M(sealEgress(msg, fields, key, ref, ready)))
	}
}

func (r *cloudRedactor) errorScope(ctx context.Context) (contentkeys.Scope, bool) {
	scope, known := r.resultScope(ctx)
	if !known && len(r.scope) == 0 && r.sealedScope.ID != "" {
		return r.sealedScope, true
	}
	return scope, known
}

func preservePlaintextError(result *pb.CommandResult) bool {
	switch result.GetErrorCode() {
	case pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED,
		pb.CommandResult_ERROR_CODE_UNIMPLEMENTED,
		pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED:
		return true
	case pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION:
		switch result.GetError() {
		case sealedCommandRefusal, proofPageKeyNotSigned:
			return true
		}
		return false
	default:
		return false
	}
}

func promoteNotFoundCode(result *pb.CommandResult, rawError string) {
	if result.GetErrorCode() == pb.CommandResult_ERROR_CODE_UNSPECIFIED && strings.HasPrefix(rawError, "not found: ") {
		result.ErrorCode = pb.CommandResult_ERROR_CODE_NOT_FOUND
	}
}

func redactedCommandErrorText(hostname string) string {
	if hostname == "" {
		return "the command failed on this computer; details stay on that computer"
	}
	return fmt.Sprintf("the command failed on %s; details stay on that computer", hostname)
}

func (r *cloudRedactor) sealResultError(ctx context.Context, result *pb.CommandResult) {
	if refusal := result.GetArchiveRefusal(); refusal != nil {
		// A refusal's sentence names a file, and may name a session. Whatever
		// plaintext is left when this returns says the same without the names;
		// only the sealed error carries them.
		defer func() {
			if result.GetError() != "" {
				result.Error = archiverefusal.Describe(refusal, "", "")
			}
		}()
	}
	rawErr := result.GetError()
	if rawErr == "" || r.keepErrorText || preservePlaintextError(result) {
		return
	}
	scope, known := r.errorScope(ctx)
	if !r.encryptionRequired && !known && len(r.scope) == 0 {
		return
	}
	sealed := &pb.SealedCommandError{CommandId: result.GetCommandId(), Error: rawErr}
	sealContent(r, sealed, scope, known, commandErrorIdentityFields)
	if sealed.GetSealedBody() != nil {
		promoteNotFoundCode(result, rawErr)
		result.Error = ""
		result.SealedError = sealed
		return
	}
	if !r.encryptionRequired && sealed.GetError() != "" {
		return
	}
	promoteNotFoundCode(result, rawErr)
	result.Error = redactedCommandErrorText(r.client.hostname)
	result.SealedError = nil
}

func sealResultContent[T any, M envelope.Message[T]](ctx context.Context, r *cloudRedactor, msg M, fields []string) {
	scope, known := r.resultScope(ctx)
	sealContent(r, msg, scope, known, fields)
}

// sealTranscript seals a transcript. One whose body had to be left out, for want
// of a key, does not say that replies can be held: with no held replies on it,
// that would read as "none are waiting".
func (r *cloudRedactor) sealTranscript(ctx context.Context, value *pb.GetChatTranscriptResponse) {
	scope, known := r.resultScope(ctx)
	_, _, _, isPlaintextRefused := r.sealingKey(scope, known)
	sealContent(r, value, scope, known, transcriptIdentityFields)
	if isPlaintextRefused && value.GetSealedBody() == nil {
		value.CanHoldReplies = false
		withoutRevision(value)
	}
}

// withoutRevision makes a transcript whose content was left out one that later
// reads cannot build on, so the content comes whole once it may travel.
func withoutRevision(value *pb.GetChatTranscriptResponse) {
	value.Revision, value.DroppedMessageCount, value.KeptMessageCount = "", 0, 0
}

func (r *cloudRedactor) userScope() (contentkeys.Scope, bool) {
	if r.client.contentKeys == nil {
		return contentkeys.Scope{}, false
	}
	return r.client.contentKeys.UserScope()
}

func (r *cloudRedactor) sealRepairDoctorCheck(value *pb.RepairDoctorCheck) {
	scope, known := r.userScope()
	sealContent(r, value, scope, known, repairDoctorCheckIdentityFields)
}

func (r *cloudRedactor) sealRepairLogSnapshot(value *pb.RepairLogSnapshot) {
	scope, known := r.userScope()
	sealContent(r, value, scope, known, repairLogSnapshotIdentityFields)
}

func (r *cloudRedactor) sealAgentSignIn(value *pb.AgentSignIn) {
	scope, known := r.userScope()
	sealContent(r, value, scope, known, agentSignInIdentityFields)
}

func (r *cloudRedactor) contentScope(ctx context.Context, id, repoID, orgID string) (contentkeys.SessionScope, bool) {
	if r.client.contentKeys == nil {
		return contentkeys.SessionScope{}, false
	}
	if id != "" {
		if scope, ok := r.sessionScopes[id]; ok {
			return scope, true
		}
	}
	if repoID == "" {
		repoID = r.sessionRepo(ctx, id)
	}
	var scope contentkeys.SessionScope
	var ok bool
	if orgID != "" {
		scope, ok = r.client.contentKeys.SessionScope(orgID, "")
	} else {
		scope, ok = r.client.repoSessionScope(ctx, repoID)
	}
	if ok && id != "" {
		r.sessionScopes[id] = scope
	}
	return scope, ok
}

func (r *cloudRedactor) sealingKey(scope contentkeys.Scope, resolved bool) ([]byte, contentkey.KeyRef, bool, bool) {
	keys := r.client.contentKeys
	if keys == nil {
		return nil, contentkey.KeyRef{}, false, r.encryptionRequired
	}
	if !resolved {
		allowsUnscoped := !r.encryptionRequired && keys.AllowsUnscopedPlaintext()
		return nil, contentkey.KeyRef{}, false, !allowsUnscoped
	}
	key, ref, ready := keys.SealingKey(scope)
	allowsPlaintext := !r.encryptionRequired && keys.AllowsPlaintext(scope)
	return key, ref, ready, ready || !allowsPlaintext
}

func (r *cloudRedactor) sealSession(ctx context.Context, session *pb.Session) {
	scope, known := r.contentScope(ctx, session.Id, session.RepoId, session.OrganizationId)
	key, ref, ready, redact := r.sealingKey(scope.Scope, known)
	if !redact {
		return
	}
	if known {
		if session.SealedBody != nil && (session.OrganizationId != scope.OrganizationID || session.OwnerUserId != scope.OwnerUserID) {
			ready = false
		}
		session.OrganizationId = scope.OrganizationID
		session.OwnerUserId = scope.OwnerUserID
	}
	replaceProto(session, sealEgress(session, sessionIdentityFields, key, ref, ready))
}
func (r *cloudRedactor) sealChat(ctx context.Context, chat *pb.AgentChatMetadata) {
	scope, known := r.contentScope(ctx, chat.SessionId, "", "")
	key, ref, ready, redact := r.sealingKey(scope.Scope, known)
	if !redact {
		return
	}
	if ready && chat.SealedBody != nil && r.mode(ctx, r.sessionRepo(ctx, chat.SessionId)) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
		opened, err := envelope.Open(chat, chatIdentityFields, cloudBodySealer{key: key})
		if err != nil {
			ready = false
		} else {
			opened.LastMessagePreview = ""
			replaceProto(chat, opened)
		}
	}
	replaceProto(chat, sealEgress(chat, chatIdentityFields, key, ref, ready))
}

func (r *cloudRedactor) sealAgentChat(ctx context.Context, chat *pb.AgentChat) {
	scope, known := r.contentScope(ctx, chat.GetSessionId(), "", "")
	sealContent(r, chat, scope.Scope, known, agentChatIdentityFields)
}

func (r *cloudRedactor) sealChatStatus(ctx context.Context, status *pb.ChatStatusDelta) {
	var scope contentkeys.SessionScope
	var known bool
	if status.GetSessionId() != "" {
		scope, known = r.contentScope(ctx, status.GetSessionId(), "", "")
	}
	sealContent(r, status, scope.Scope, known, chatStatusIdentityFields)
}

// sealHumanTaskNotice leaves nothing but ids where the session's key is missing.
func (r *cloudRedactor) sealHumanTaskNotice(ctx context.Context, notice *pb.HumanTaskNotice) {
	scope, known := r.contentScope(ctx, notice.GetSessionId(), "", "")
	sealContent(r, notice, scope.Scope, known, humanTaskNoticeIdentityFields)
}

func (r *cloudRedactor) broadcastScope(ctx context.Context, originChatID, repo string) (contentkeys.Scope, bool) {
	if r.client.contentKeys == nil {
		return contentkeys.Scope{}, false
	}
	if originChatID == "" {
		return r.client.contentKeys.UserScope()
	}
	if scope, ok := r.client.repoContentScope(ctx, repo); ok {
		return scope, true
	}
	if r.client.targetObjects != nil {
		if target, err := r.client.targetObjects.GetTarget(ctx, "chat", originChatID); err == nil && target.SessionID != "" {
			scope, ok := r.contentScope(ctx, target.SessionID, target.RepoID, "")
			return scope.Scope, ok
		}
	}
	return contentkeys.Scope{}, false
}

func (r *cloudRedactor) sealBroadcast(ctx context.Context, broadcast *pb.BroadcastEgress, repo string, private bool) {
	scope, known := r.broadcastScope(ctx, broadcast.GetOriginChatId(), repo)
	key, ref, ready, redact := r.sealingKey(scope, known)
	if !redact {
		return
	}
	if ready && broadcast.SealedBody != nil && private {
		opened, err := envelope.Open(broadcast, broadcastIdentityFields, cloudBodySealer{key: key})
		if err != nil {
			ready = false
		} else {
			opened.Message = ""
			replaceProto(broadcast, opened)
		}
	}
	replaceProto(broadcast, sealEgress(broadcast, broadcastIdentityFields, key, ref, ready))
}

func sealEgress[T any, M envelope.Message[T]](msg M, fields []string, key []byte, ref contentkey.KeyRef, ready bool) *T {
	if ready {
		wireRef := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(ref.ScopeKind), ScopeId: ref.ScopeID, KeyVersion: ref.Version}
		reflected := msg.ProtoReflect()
		field := reflected.Descriptor().Fields().ByName(envelope.SealedBodyFieldName)
		if reflected.Has(field) {
			body, _ := reflected.Get(field).Message().Interface().(*pb.SealedBody)
			if proto.Equal(body.GetKeyRef(), wireRef) {
				return envelope.Header(msg)
			}
			ready = false
		}
		if ready {
			sealed, err := envelope.Seal(msg, wireRef, fields, cloudBodySealer{key: key})
			if err == nil {
				return sealed
			}
		}
	}
	header := envelope.Header(msg)
	reflected := M(header).ProtoReflect()
	reflected.Clear(reflected.Descriptor().Fields().ByName(envelope.SealedBodyFieldName))
	return header
}

type cloudBodySealer struct{ key []byte }

func (s cloudBodySealer) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	sealed, err := contentkey.Seal(s.key, contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.ScopeKind), ScopeID: ref.ScopeId, Version: ref.KeyVersion}, aad, body)
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{KeyRef: proto.CloneOf(ref), Salt: sealed.Salt, Ciphertext: sealed.Ciphertext}, nil
}
func replaceProto(dst, src proto.Message) { proto.Reset(dst); proto.Merge(dst, src) }

func (s cloudBodySealer) Open(body *pb.SealedBody, aad []byte) ([]byte, error) {
	ref := body.GetKeyRef()
	return contentkey.Open(s.key, contentkey.Sealed{Ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()}, Salt: body.Salt, Ciphertext: body.Ciphertext}, aad)
}
