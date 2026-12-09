package upstream

import (
	"context"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
)

// SessionContentKeys supplies locally cached routing and the rotation-gated key.
type SessionContentKeys interface {
	SessionScope(organizationID, origin string) (contentkeys.SessionScope, bool)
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
var chatStatusIdentityFields = []string{"session_id", "agent_session_id"}
var broadcastIdentityFields = []string{"broadcast_id", "origin_chat_id", "selector", "expires_at"}
var callbackIdentityFields = []string{"id", "target_chat_id"}
var commandErrorIdentityFields = []string{"command_id"}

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
	if r.client.contentKeys == nil {
		return
	}
	key, ref, ready, redact := r.sealingKey(scope, known)
	if redact {
		replaceProto(msg, M(sealEgress(msg, fields, key, ref, ready)))
	}
}

// sealResultError seals only a sealed command's error: no client opens
// sealed_error until the sealing clients ship, so any other error keeps its text.
func (r *cloudRedactor) sealResultError(ctx context.Context, result *pb.CommandResult) {
	if result.GetError() == "" || !r.sealedCommand {
		return
	}
	scope, known := r.resultScope(ctx)
	if !known && len(r.scope) == 0 && r.sealedScope.ID != "" {
		scope, known = r.sealedScope, true
	}
	if !known && len(r.scope) == 0 {
		return
	}
	sealed := &pb.SealedCommandError{CommandId: result.GetCommandId(), Error: result.GetError()}
	sealContent(r, sealed, scope, known, commandErrorIdentityFields)
	if sealed.GetError() != "" {
		return
	}
	result.Error = ""
	if sealed.GetSealedBody() != nil {
		result.SealedError = sealed
	}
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
	origin := ""
	if r.client.targetObjects != nil {
		if target, err := r.client.targetObjects.GetTarget(ctx, "repo", repoID); err == nil {
			origin = target.OriginURL
		}
	}
	scope, ok := r.client.contentKeys.SessionScope(orgID, origin)
	if ok && id != "" {
		r.sessionScopes[id] = scope
	}
	return scope, ok
}

func (r *cloudRedactor) sealingKey(scope contentkeys.Scope, resolved bool) ([]byte, contentkey.KeyRef, bool, bool) {
	keys := r.client.contentKeys
	if !resolved {
		return nil, contentkey.KeyRef{}, false, !keys.AllowsUnscopedPlaintext()
	}
	key, ref, ready := keys.SealingKey(scope)
	return key, ref, ready, ready || !keys.AllowsPlaintext(scope)
}

func (r *cloudRedactor) sealSession(ctx context.Context, session *pb.Session) {
	if r.client.contentKeys == nil {
		return
	}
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
	if r.client.contentKeys == nil {
		return
	}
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

func (r *cloudRedactor) sealChatStatus(ctx context.Context, status *pb.ChatStatusDelta) {
	if r.client.contentKeys == nil {
		return
	}
	var scope contentkeys.SessionScope
	var known bool
	if status.GetSessionId() != "" {
		scope, known = r.contentScope(ctx, status.GetSessionId(), "", "")
	}
	sealContent(r, status, scope.Scope, known, chatStatusIdentityFields)
}

func (r *cloudRedactor) broadcastScope(ctx context.Context, originChatID, repo string) (contentkeys.Scope, bool) {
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
	if r.client.contentKeys == nil {
		return
	}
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
