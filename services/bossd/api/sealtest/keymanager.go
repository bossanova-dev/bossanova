package sealtest

import (
	"context"
	"errors"
	"fmt"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var (
	sessionIdentityFields          = []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"}
	chatIdentityFields             = []string{"id", "session_id", "agent_session_id", "created_at"}
	chatStatusIdentityFields       = []string{"session_id", "agent_session_id"}
	broadcastIdentityFields        = []string{"broadcast_id", "origin_chat_id", "selector", "expires_at"}
	commandErrorIdentityFields     = []string{"command_id"}
	agentAccountIdentityFields     = []string{"id", "provider"}
	sendChatMessageIdentityFields  = []string{"agent_session_id"}
	savedViewIdentityFields        = []string(nil)
	organizationNoteIdentityFields = []string{"organization_id"}
	triggerIdentityFields          = []string{"organization_id"}
)

type KeyManagerConfig struct {
	Client          bossanovav1connect.OrchestratorServiceClient
	AuthToken       string
	TokenFunc       func() string
	Roster          *InMemoryRoster
	OnKeysAvailable func()
}

// KeyManager wraps a real bossd contentkeys.Manager backed by
// upstream.ContentKeyRemote, an InMemoryRoster, and an in-memory HeldStore.
type KeyManager struct {
	manager *contentkeys.Manager
	roster  *InMemoryRoster
	held    *inMemoryHeldStore
}

func NewKeyManager(cfg KeyManagerConfig) *KeyManager {
	tokenFn := cfg.TokenFunc
	if tokenFn == nil {
		token := cfg.AuthToken
		tokenFn = func() string { return token }
	}
	held := newInMemoryHeldStore()
	mgr := contentkeys.New(contentkeys.Config{
		Roster:          rosterAdapter{roster: cfg.Roster},
		Remote:          &upstream.ContentKeyRemote{Client: cfg.Client, Token: tokenFn},
		Held:            held,
		OnKeysAvailable: cfg.OnKeysAvailable,
	})
	return &KeyManager{
		manager: mgr,
		roster:  cfg.Roster,
		held:    held,
	}
}

func (k *KeyManager) Sync(ctx context.Context) error {
	return k.manager.Sync(ctx)
}

// Invalidate marks the manager's cached freshness stale so the next Sync refreshes.
func (k *KeyManager) Invalidate() {
	k.manager.Invalidate()
}

// SealingKey returns the active sealing key and reference for the given scope.
func (k *KeyManager) SealingKey(kind pb.ContentKeyScope, scopeID string) ([]byte, *pb.ContentKeyRef, bool) {
	key, ref, ok := k.manager.SealingKey(contentkeys.Scope{
		Kind: contentkey.ScopeKind(kind),
		ID:   scopeID,
	})
	if !ok {
		return nil, nil, false
	}
	return key, &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope(ref.ScopeKind),
		ScopeId:    ref.ScopeID,
		KeyVersion: ref.Version,
	}, true
}

// Key returns any held version matching ref, allowing content sealed before a
// rotation to open.
func (k *KeyManager) Key(ref *pb.ContentKeyRef) ([]byte, bool) {
	if ref == nil {
		return nil, false
	}
	return k.manager.Key(contentkey.KeyRef{
		ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
		ScopeID:   ref.GetScopeId(),
		Version:   ref.GetKeyVersion(),
	})
}

// OpenEnvelope opens msg's sealed_body in place using identityFields for AAD.
// If opening fails, msg is left untouched.
func (k *KeyManager) OpenEnvelope(msg proto.Message, identityFields []string) error {
	if msg == nil || !msg.ProtoReflect().IsValid() {
		return errors.New("sealtest: message is nil")
	}
	cloned := proto.Clone(msg)
	opener, err := k.openerForMessage(cloned)
	if err != nil {
		return err
	}
	if err := envelope.OpenAs(cloned, cloned.ProtoReflect().Type(), identityFields, opener); err != nil {
		return err
	}
	proto.Reset(msg)
	proto.Merge(msg, cloned)
	return nil
}

// SealMessage seals msg under the active key for (kind, scopeID) and returns
// the sealed clone.
func SealMessage[T any, M envelope.Message[T]](k *KeyManager, msg M, kind pb.ContentKeyScope, scopeID string, identityFields []string) (*T, error) {
	key, ref, ok := k.SealingKey(kind, scopeID)
	if !ok {
		return nil, fmt.Errorf("sealtest: no sealing key for scope (%s, %s)", kind, scopeID)
	}
	defer clear(key)
	return envelope.Seal(msg, ref, identityFields, bodyKeyCipher{key: key})
}

// OpenMessage opens msg's sealed_body and returns the opened clone.
func OpenMessage[T any, M envelope.Message[T]](k *KeyManager, msg M, identityFields []string) (*T, error) {
	opener, err := k.openerForMessage(msg)
	if err != nil {
		return nil, err
	}
	defer clear(opener.key)
	return envelope.Open(msg, identityFields, opener)
}

func (k *KeyManager) OpenSession(s *pb.Session) (*pb.Session, error) {
	return OpenMessage(k, s, sessionIdentityFields)
}

func (k *KeyManager) OpenChat(c *pb.AgentChatMetadata) (*pb.AgentChatMetadata, error) {
	return OpenMessage(k, c, chatIdentityFields)
}

func (k *KeyManager) OpenChatStatus(s *pb.ChatStatusDelta) (*pb.ChatStatusDelta, error) {
	return OpenMessage(k, s, chatStatusIdentityFields)
}

func (k *KeyManager) OpenBroadcast(b *pb.BroadcastEgress) (*pb.BroadcastEgress, error) {
	return OpenMessage(k, b, broadcastIdentityFields)
}

func (k *KeyManager) OpenCommandError(e *pb.SealedCommandError) (*pb.SealedCommandError, error) {
	return OpenMessage(k, e, commandErrorIdentityFields)
}

func (k *KeyManager) OpenSavedView(v *pb.SavedView) (*pb.SavedView, error) {
	return OpenMessage(k, v, savedViewIdentityFields)
}

func (k *KeyManager) OpenAgentAccount(a *pb.AgentAccount) (*pb.AgentAccount, error) {
	return OpenMessage(k, a, agentAccountIdentityFields)
}

func (k *KeyManager) SealSession(s *pb.Session, kind pb.ContentKeyScope, scopeID string) (*pb.Session, error) {
	return SealMessage(k, s, kind, scopeID, sessionIdentityFields)
}

func (k *KeyManager) SealSavedView(v *pb.SavedView, userID string) (*pb.SavedView, error) {
	return SealMessage(k, v, pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, userID, savedViewIdentityFields)
}

func (k *KeyManager) SealSendChatMessageRequest(req *pb.ProxySendChatMessageRequest, kind pb.ContentKeyScope, scopeID string) (*pb.ProxySendChatMessageRequest, error) {
	return SealMessage(k, req, kind, scopeID, sendChatMessageIdentityFields)
}

func (k *KeyManager) SealOrganizationNote(n *pb.OrganizationNote, kind pb.ContentKeyScope, scopeID string) (*pb.OrganizationNote, error) {
	return SealMessage(k, n, kind, scopeID, organizationNoteIdentityFields)
}

func (k *KeyManager) OpenOrganizationNote(n *pb.OrganizationNote) (*pb.OrganizationNote, error) {
	return OpenMessage(k, n, organizationNoteIdentityFields)
}

func (k *KeyManager) SealTrigger(tr *pb.Trigger, kind pb.ContentKeyScope, scopeID string) (*pb.Trigger, error) {
	return SealMessage(k, tr, kind, scopeID, triggerIdentityFields)
}

func (k *KeyManager) OpenTrigger(tr *pb.Trigger) (*pb.Trigger, error) {
	return OpenMessage(k, tr, triggerIdentityFields)
}

func (k *KeyManager) openerForMessage(msg proto.Message) (bodyKeyCipher, error) {
	if msg == nil || !msg.ProtoReflect().IsValid() {
		return bodyKeyCipher{}, errors.New("sealtest: message is nil")
	}
	m := msg.ProtoReflect()
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(envelope.SealedBodyFieldName))
	if fd == nil || !m.Has(fd) {
		return bodyKeyCipher{}, fmt.Errorf("sealtest: %s carries no sealed_body", m.Descriptor().FullName())
	}
	sealed, _ := m.Get(fd).Message().Interface().(*pb.SealedBody)
	if sealed == nil || sealed.GetKeyRef() == nil {
		return bodyKeyCipher{}, fmt.Errorf("sealtest: %s carries empty sealed_body key_ref", m.Descriptor().FullName())
	}
	key, ok := k.Key(sealed.GetKeyRef())
	if !ok {
		ref := sealed.GetKeyRef()
		return bodyKeyCipher{}, fmt.Errorf("sealtest: content key (%s, %s, v%d) not held", ref.GetScopeKind(), ref.GetScopeId(), ref.GetKeyVersion())
	}
	return bodyKeyCipher{key: key}, nil
}

type bodyKeyCipher struct {
	key []byte
}

func (c bodyKeyCipher) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	sealed, err := contentkey.Seal(c.key, contentkey.KeyRef{
		ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
		ScopeID:   ref.GetScopeId(),
		Version:   ref.GetKeyVersion(),
	}, aad, body)
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{
		KeyRef:     proto.CloneOf(ref),
		Salt:       sealed.Salt,
		Ciphertext: sealed.Ciphertext,
	}, nil
}

func (c bodyKeyCipher) Open(body *pb.SealedBody, aad []byte) ([]byte, error) {
	ref := body.GetKeyRef()
	return contentkey.Open(c.key, contentkey.Sealed{
		Ref: contentkey.KeyRef{
			ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
			ScopeID:   ref.GetScopeId(),
			Version:   ref.GetKeyVersion(),
		},
		Salt:       body.GetSalt(),
		Ciphertext: body.GetCiphertext(),
	}, aad)
}
