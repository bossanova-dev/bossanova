package cloudrpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/attention"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	encryptedSessionTitle  = "Encrypted session"
	rotationPendingMessage = "Encryption key rotation is pending for this organization; an admin device needs to come online."
	orgUnresolvedMessage   = "could not determine organization to seal request"
	chatOrgMissTTL         = 30 * time.Second
)

type sealingKeyStatus int

const (
	sealingKeyLegacy sealingKeyStatus = iota
	sealingKeyReady
	sealingKeyRotationPending
)

type sealingKeyResult struct {
	status sealingKeyStatus
	key    []byte
	ref    contentkey.KeyRef
}

type contentKeyReader interface {
	Get(contentkey.KeyRef) ([]byte, bool)
}

type contentKeySealer interface {
	SealingKey(ctx context.Context, organizationID string) (sealingKeyResult, error)
	UserSealingKey(ctx context.Context) (sealingKeyResult, error)
}

type sealedOrgLookupClient interface {
	ProxyGetSession(context.Context, *connect.Request[pb.ProxyGetSessionRequest]) (*connect.Response[pb.ProxyGetSessionResponse], error)
	ProxyListSessions(context.Context, *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error)
	ProxyListChats(context.Context, *connect.Request[pb.ProxyListChatsRequest]) (*connect.Response[pb.ProxyListChatsResponse], error)
	ProxyListReposAggregated(context.Context, *connect.Request[pb.ProxyListReposAggregatedRequest]) (*connect.Response[pb.ProxyListReposAggregatedResponse], error)
	ProxyListCronJobs(context.Context, *connect.Request[pb.ProxyListCronJobsRequest]) (*connect.Response[pb.ProxyListCronJobsResponse], error)
	ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error)
	ListDaemons(context.Context, *connect.Request[pb.ListDaemonsRequest]) (*connect.Response[pb.ListDaemonsResponse], error)
}

// sealedOpener opens one sealed body for the identity-header AAD of the
// message that carried it, reporting false when it cannot.
type sealedOpener interface {
	openSealed(ctx context.Context, body *pb.SealedBody, aad []byte) ([]byte, bool)
}

// bodySealer seals an outbound command body for an organization through a
// key-holding backend such as the local daemon.
type bodySealer interface {
	sealBody(ctx context.Context, orgID string, aad, plaintext []byte, idempotencyKey string) (*pb.SealedBody, bool, error)
}

var errLegacyOrganization = errors.New("legacy organization")

type remoteBodySealer struct {
	ctx            context.Context
	orgID          string
	sealer         bodySealer
	idempotencyKey string
}

func (s remoteBodySealer) withIdempotencyKey(key string) remoteBodySealer {
	s.idempotencyKey = key
	return s
}

func (s remoteBodySealer) Seal(_ *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	sealed, legacy, err := s.sealer.sealBody(s.ctx, s.orgID, aad, body, s.idempotencyKey)
	if err != nil {
		return nil, err
	}
	if legacy {
		return nil, errLegacyOrganization
	}
	return sealed, nil
}

var sealedRequestIdentities = map[protoreflect.FullName][]string{
	"bossanova.v1.ProxyCreateSessionRequest":      {"repo_id"},
	"bossanova.v1.ProxySendChatMessageRequest":    {"agent_session_id"},
	"bossanova.v1.ProxyAnswerChatQuestionRequest": {"agent_session_id", "question_id"},
	"bossanova.v1.ProxyAnswerHumanTaskRequest":    {"agent_session_id", "human_task_id"},
	"bossanova.v1.ProxyCreateCronJobRequest":      {"repo_id"},
	"bossanova.v1.ProxyUpdateCronJobRequest":      {"id"},
	"bossanova.v1.ProxyCreateNoteRequest":         {"repo_id"},
	"bossanova.v1.ProxyUpdateNoteRequest":         {"id"},
	"bossanova.v1.CreateSavedViewRequest":         {},
	"bossanova.v1.UpdateSavedViewRequest":         {"id"},
	"bossanova.v1.UpdateUserPreferencesRequest":   {},
	"bossanova.v1.ProxyAddAgentAccountRequest":    {"provider"},
	"bossanova.v1.ProxySaveAgentRequest":          {"name"},
	"bossanova.v1.ProxyUpdateAgentAccountRequest": {"id"},
	"bossanova.v1.CreateOrganizationNoteRequest":  {"organization_id"},
	"bossanova.v1.UpdateOrganizationNoteRequest":  {"organization_id"},
	"bossanova.v1.CreateTriggerRequest":           {"organization_id"},
	"bossanova.v1.UpdateTriggerRequest":           {"organization_id"},
}

var sealedOpenIdentities = map[protoreflect.FullName][]string{
	"bossanova.v1.Session":                        {"id", "organization_id", "repo_id", "owner_user_id", "created_at"},
	"bossanova.v1.AgentChatMetadata":              {"id", "session_id", "agent_session_id", "created_at"},
	"bossanova.v1.AgentChat":                      {"id", "session_id", "agent_session_id", "created_at"},
	"bossanova.v1.ChatStatusDelta":                {"session_id", "agent_session_id"},
	"bossanova.v1.HumanTaskNotice":                {"human_task_id", "session_id", "agent_session_id"},
	"bossanova.v1.GetChatTranscriptResponse":      {},
	"bossanova.v1.HeldReply":                      {"id", "agent_session_id"},
	"bossanova.v1.ChatFilePart":                   {"file_name", "offset"},
	"bossanova.v1.TimelineStep":                   {},
	"bossanova.v1.SessionServe":                   {},
	"bossanova.v1.CheckSnapshot":                  {"head_sha"},
	"bossanova.v1.GitHubCallback":                 {"id", "target_chat_id"},
	"bossanova.v1.CronJob":                        {"id", "repo_id"},
	"bossanova.v1.SealedCommandError":             {"command_id"},
	"bossanova.v1.SavedView":                      {},
	"bossanova.v1.UserPreferences":                {},
	"bossanova.v1.SyncedAgentAccount":             {"provider"},
	"bossanova.v1.SyncedAgentAccountMember":       {"local_agent_account_id"},
	"bossanova.v1.AgentAccount":                   {"id", "provider"},
	"bossanova.v1.AgentSignIn":                    {"id", "provider"},
	"bossanova.v1.OrganizationNote":               {"organization_id"},
	"bossanova.v1.Trigger":                        {"organization_id"},
	"bossanova.v1.Note":                           {"id", "repo_id"},
	"bossanova.v1.Repo":                           {"id"},
	"bossanova.v1.RepoSetupField":                 {"key"},
	"bossanova.v1.RepairDoctorCheck":              {},
	"bossanova.v1.RepairLogSnapshot":              {},
	"bossanova.v1.PRSummary":                      {"number"},
	"bossanova.v1.ProxyCreateSessionRequest":      {"repo_id"},
	"bossanova.v1.ProxySendChatMessageRequest":    {"agent_session_id"},
	"bossanova.v1.ProxyAnswerChatQuestionRequest": {"agent_session_id", "question_id"},
	"bossanova.v1.ProxyAnswerHumanTaskRequest":    {"agent_session_id", "human_task_id"},
	"bossanova.v1.ProxyCreateCronJobRequest":      {"repo_id"},
	"bossanova.v1.ProxyUpdateCronJobRequest":      {"id"},
	"bossanova.v1.ProxyCreateNoteRequest":         {"repo_id"},
	"bossanova.v1.ProxyUpdateNoteRequest":         {"id"},
	"bossanova.v1.CreateSavedViewRequest":         {},
	"bossanova.v1.UpdateSavedViewRequest":         {"id"},
	"bossanova.v1.UpdateUserPreferencesRequest":   {},
	"bossanova.v1.ProxyAddAgentAccountRequest":    {"provider"},
	"bossanova.v1.ProxySaveAgentRequest":          {"name"},
	"bossanova.v1.ProxyUpdateAgentAccountRequest": {"id"},
	"bossanova.v1.CreateOrganizationNoteRequest":  {"organization_id"},
	"bossanova.v1.UpdateOrganizationNoteRequest":  {"organization_id"},
	"bossanova.v1.CreateTriggerRequest":           {"organization_id"},
	"bossanova.v1.UpdateTriggerRequest":           {"organization_id"},
}

type sealedInterceptor struct {
	keys     atomic.Pointer[contentKeyReader]
	fallback atomic.Pointer[sealedOpener]
	sessions atomic.Pointer[sealedOrgLookupClient]

	now func() time.Time

	mu            sync.RWMutex
	sessionOrgs   map[string]string
	chatOrgs      map[string]string
	chatSessions  map[string]string
	chatOrgMisses map[string]time.Time
	repoOrgs      map[string]string
	unmappedRepos map[string]bool
	personalOrgID string
	cronRepos     map[string]string
	cronOrgs      map[string]string
	targets       viewerTargetCache
}

func (s *sealedInterceptor) useSessionClient(client sealedOrgLookupClient) {
	if client == nil {
		s.sessions.Store(nil)
		return
	}
	s.sessions.Store(&client)
}

func (c *RemoteClient) useSealedKeys(reader contentKeyReader) {
	if reader == nil {
		c.sealed.keys.Store(nil)
		return
	}
	c.sealed.keys.Store(&reader)
	if c.rpc != nil {
		c.sealed.useSessionClient(c.rpc)
	}
}

type keyCacheOpener struct{ reader contentKeyReader }

func (k keyCacheOpener) openSealed(_ context.Context, body *pb.SealedBody, aad []byte) ([]byte, bool) {
	ref := body.GetKeyRef()
	scope := ref.GetScopeKind()
	if scope != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER && scope != pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION {
		return nil, false
	}
	sealed := contentkey.Sealed{Ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(scope), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()}, Salt: body.GetSalt(), Ciphertext: body.GetCiphertext()}
	key, ok := k.reader.Get(sealed.Ref)
	if !ok {
		return nil, false
	}
	defer clear(key)
	plain, err := contentkey.Open(key, sealed, aad)
	return plain, err == nil
}

type bodyKeySealer struct {
	key            []byte
	idempotencyKey string
}

func (s bodyKeySealer) withIdempotencyKey(key string) bodyKeySealer {
	s.idempotencyKey = key
	return s
}

func (s bodyKeySealer) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	keyRef := contentkey.KeyRef{
		ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
		ScopeID:   ref.GetScopeId(),
		Version:   ref.GetKeyVersion(),
	}
	var (
		sealed contentkey.Sealed
		err    error
	)
	if s.idempotencyKey != "" {
		sealed, err = contentkey.SealDeterministic(s.key, keyRef, aad, body, s.idempotencyKey)
	} else {
		sealed, err = contentkey.Seal(s.key, keyRef, aad, body)
	}
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{KeyRef: proto.CloneOf(ref), Salt: sealed.Salt, Ciphertext: sealed.Ciphertext}, nil
}

func (s *sealedInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, request connect.AnyRequest) (connect.AnyResponse, error) {
		if request != nil {
			if message, ok := request.Any().(proto.Message); ok {
				if err := s.seal(ctx, message); err != nil {
					return nil, err
				}
			}
		}
		response, err := next(ctx, request)
		if err != nil {
			return response, s.openCommandError(ctx, err)
		}
		if response != nil {
			if message, ok := response.Any().(proto.Message); ok {
				s.open(ctx, message)
			}
		}
		return response, nil
	}
}

func (s *sealedInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		return &sealedClientConn{StreamingClientConn: next(ctx, spec), ctx: ctx, opener: s}
	}
}

func (*sealedInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

type sealedClientConn struct {
	connect.StreamingClientConn
	ctx     context.Context
	opener  *sealedInterceptor
	sent    bool
	refused bool
}

func (c *sealedClientConn) Send(value any) error {
	if message, ok := value.(proto.Message); ok {
		if err := c.opener.seal(c.ctx, message); err != nil {
			c.refused = !c.sent
			return err
		}
	}
	c.sent = true
	return c.StreamingClientConn.Send(value)
}

func (c *sealedClientConn) Receive(value any) error {
	if err := c.StreamingClientConn.Receive(value); err != nil {
		return c.opener.openCommandError(c.ctx, err)
	}
	if message, ok := value.(proto.Message); ok {
		c.opener.open(c.ctx, message)
	}
	return nil
}

func (s *sealedInterceptor) seal(ctx context.Context, message proto.Message) error {
	if listNotes, ok := message.(*pb.ListOrganizationNotesRequest); ok {
		return s.sealListOrganizationNotesRequest(ctx, listNotes)
	}
	if updateTrigger, ok := message.(*pb.UpdateTriggerRequest); ok && !triggerUpdateNeedsSeal(updateTrigger) {
		return nil
	}
	m := message.ProtoReflect()
	fields, ok := sealedRequestIdentities[m.Descriptor().FullName()]
	if !ok {
		return nil
	}
	var keySealer contentKeySealer
	if source := s.keys.Load(); source != nil {
		keySealer, _ = (*source).(contentKeySealer)
	}
	var daemonSealer bodySealer
	if keySealer == nil {
		if fb := s.fallback.Load(); fb != nil {
			daemonSealer, _ = (*fb).(bodySealer)
		}
	}
	sealedField := m.Descriptor().Fields().ByName(envelope.SealedBodyFieldName)
	if sealedField == nil || m.Has(sealedField) {
		return nil
	}
	if keySealer == nil && daemonSealer == nil {
		return errCannotSeal(errNoKeySource)
	}
	if envelope.ScopeOf(m.Descriptor()) == pb.SealScope_SEAL_SCOPE_USER {
		if keySealer != nil {
			return s.sealUserWithKeyCache(ctx, message, keySealer, fields)
		}
		return s.sealWithDaemon(ctx, message, daemonSealer, "", false, fields)
	}
	orgID, resolved, err := s.resolveRequestOrg(ctx, m)
	if err != nil {
		return err
	}
	if orgID == "" {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(orgUnresolvedMessage))
	}
	if keySealer != nil {
		return s.sealWithKeyCache(ctx, message, keySealer, orgID, resolved, fields)
	}
	return s.sealWithDaemon(ctx, message, daemonSealer, orgID, resolved, fields)
}

func (s *sealedInterceptor) sealWithKeyCache(ctx context.Context, message proto.Message, sealer contentKeySealer, orgID string, resolved bool, fields []string) error {
	res, err := sealer.SealingKey(ctx, orgID)
	if err != nil {
		return err
	}
	return s.applyKeyCacheResult(ctx, message, res, orgID, resolved, fields)
}

func (s *sealedInterceptor) sealUserWithKeyCache(ctx context.Context, message proto.Message, sealer contentKeySealer, fields []string) error {
	res, err := sealer.UserSealingKey(ctx)
	if err != nil {
		return err
	}
	return s.applyKeyCacheResult(ctx, message, res, "", false, fields)
}

func (s *sealedInterceptor) applyKeyCacheResult(ctx context.Context, message proto.Message, res sealingKeyResult, orgID string, resolved bool, fields []string) error {
	switch res.status {
	case sealingKeyLegacy:
		return errCannotSeal(errLegacyOrganization)
	case sealingKeyRotationPending:
		return connect.NewError(connect.CodeFailedPrecondition, rotationPendingError{})
	case sealingKeyReady:
		defer clear(res.key)
		cloned := proto.Clone(message)
		if resolved {
			setStringField(cloned.ProtoReflect(), "organization_id", orgID)
		}
		wireRef := &pb.ContentKeyRef{
			ScopeKind:  pb.ContentKeyScope(res.ref.ScopeKind),
			ScopeId:    res.ref.ScopeID,
			KeyVersion: res.ref.Version,
		}
		if err := s.sealRequestProtoWithSealer(ctx, cloned, wireRef, fields, bodyKeySealer{key: res.key}, s.keyCacheTagHasher(res)); err != nil {
			return err
		}
		proto.Reset(message)
		proto.Merge(message, cloned)
		return nil
	default:
		return connect.NewError(connect.CodeFailedPrecondition, rotationPendingError{})
	}
}

func (s *sealedInterceptor) sealWithDaemon(ctx context.Context, message proto.Message, sealer bodySealer, orgID string, resolved bool, fields []string) error {
	cloned := proto.Clone(message)
	if resolved {
		setStringField(cloned.ProtoReflect(), "organization_id", orgID)
	}
	var hasher noteTagHasher
	if h, ok := sealer.(noteTagHasher); ok {
		hasher = h
	}
	err := s.sealRequestProtoWithSealer(ctx, cloned, &pb.ContentKeyRef{}, fields, remoteBodySealer{ctx: ctx, orgID: orgID, sealer: sealer}, daemonTagHasher(ctx, orgID, hasher))
	if errors.Is(err, errLegacyOrganization) {
		return errCannotSeal(errLegacyOrganization)
	}
	if err != nil {
		return surfaceCannotSeal(err)
	}
	proto.Reset(message)
	proto.Merge(message, cloned)
	return nil
}

func (s *sealedInterceptor) sealRequestProtoWithSealer(ctx context.Context, msg proto.Message, ref *pb.ContentKeyRef, fields []string, sealer envelope.Sealer, hashTags noteTagHashFunc) error {
	switch m := msg.(type) {
	case *pb.ProxyCreateSessionRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxySendChatMessageRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyAnswerChatQuestionRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyAnswerHumanTaskRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyCreateCronJobRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyUpdateCronJobRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyCreateNoteRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyUpdateNoteRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyAddAgentAccountRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxySaveAgentRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.ProxyUpdateAgentAccountRequest:
		return sealTypedMessage(m, ref, fields, sealer)
	case *pb.CreateSavedViewRequest:
		return sealCreateSavedViewRequest(m, ref, sealer)
	case *pb.UpdateSavedViewRequest:
		return s.sealUpdateSavedViewRequest(ctx, m, ref, sealer)
	case *pb.UpdateUserPreferencesRequest:
		return s.sealUpdateUserPreferencesRequest(ctx, m, ref, sealer)
	case *pb.CreateOrganizationNoteRequest:
		return sealCreateOrganizationNoteRequest(m, ref, fields, sealer, hashTags)
	case *pb.UpdateOrganizationNoteRequest:
		return s.sealUpdateOrganizationNoteRequest(ctx, m, ref, fields, sealer, hashTags)
	case *pb.CreateTriggerRequest:
		return sealCreateTriggerRequest(m, ref, fields, sealer)
	case *pb.UpdateTriggerRequest:
		return s.sealUpdateTriggerRequest(ctx, m, ref, fields, sealer)
	default:
		return fmt.Errorf("sealed request: unsupported type %T", msg)
	}
}

func sealTypedMessage[T any, M envelope.Message[T]](msg M, ref *pb.ContentKeyRef, fields []string, sealer envelope.Sealer) error {
	sealed, err := envelope.Seal(msg, ref, fields, sealer)
	if err != nil {
		return err
	}
	proto.Reset(msg)
	proto.Merge(msg, M(sealed))
	return nil
}

func (s *sealedInterceptor) resolveRequestOrg(ctx context.Context, m protoreflect.Message) (string, bool, error) {
	if orgID := stringField(m, "organization_id"); orgID != "" {
		return orgID, false, nil
	}
	if sessionID := stringField(m, "session_id"); sessionID != "" {
		orgID, err := s.lookupSessionOrg(ctx, sessionID)
		if err != nil || orgID != "" {
			return orgID, orgID != "", err
		}
	}
	if chatID := stringField(m, "agent_session_id"); chatID != "" {
		orgID, err := s.lookupChatOrg(ctx, chatID)
		if err != nil || orgID != "" {
			return orgID, orgID != "", err
		}
	}
	if orgID, handled, err := s.resolveNoteUpdateOrg(ctx, m); handled {
		return orgID, orgID != "", err
	}
	if repoID := stringField(m, "repo_id"); repoID != "" {
		orgID, err := s.lookupRepoOrg(ctx, repoID)
		if err != nil || orgID != "" {
			return orgID, orgID != "", err
		}
	}
	if m.Descriptor().FullName() == "bossanova.v1.ProxyUpdateCronJobRequest" {
		if cronID := stringField(m, "id"); cronID != "" {
			orgID, err := s.lookupCronOrg(ctx, cronID)
			if err != nil || orgID != "" {
				return orgID, orgID != "", err
			}
		}
	}
	return "", false, nil
}

func (s *sealedInterceptor) lookupSessionOrg(ctx context.Context, sessionID string) (string, error) {
	s.mu.RLock()
	orgID := s.sessionOrgs[sessionID]
	s.mu.RUnlock()
	if orgID != "" {
		return orgID, nil
	}
	client := s.sessions.Load()
	if client == nil {
		return "", nil
	}
	resp, err := (*client).ProxyGetSession(ctx, connect.NewRequest(&pb.ProxyGetSessionRequest{Id: sessionID}))
	if err != nil {
		return "", err
	}
	if resp == nil || resp.Msg.GetSession() == nil {
		return "", nil
	}
	s.recordSessionOrg(resp.Msg.GetSession())
	return resp.Msg.GetSession().GetOrganizationId(), nil
}

func (s *sealedInterceptor) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *sealedInterceptor) lookupChatOrg(ctx context.Context, chatID string) (string, error) {
	now := s.nowTime()
	s.mu.RLock()
	orgID := s.chatOrgs[chatID]
	sessionID := s.chatSessions[chatID]
	missUntil, missed := s.chatOrgMisses[chatID]
	s.mu.RUnlock()
	if orgID != "" {
		return orgID, nil
	}
	if sessionID != "" {
		resolved, err := s.lookupSessionOrg(ctx, sessionID)
		if err != nil {
			return "", err
		}
		if resolved != "" {
			s.cacheChatOrg(chatID, resolved)
			return resolved, nil
		}
	}
	if missed && now.Before(missUntil) {
		return "", nil
	}
	client := s.sessions.Load()
	if client == nil {
		return "", nil
	}
	resp, err := (*client).ProxyListSessions(ctx, connect.NewRequest(&pb.ProxyListSessionsRequest{IncludeArchived: false}))
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", nil
	}
	for _, sess := range resp.Msg.GetSessions() {
		s.recordSessionOrg(sess)
	}
	s.mu.RLock()
	orgID = s.chatOrgs[chatID]
	s.mu.RUnlock()
	if orgID != "" {
		return orgID, nil
	}
	orgID, err = s.lookupSecondaryChatOrg(ctx, *client, resp.Msg.GetSessions(), chatID)
	if err != nil || orgID != "" {
		return orgID, err
	}
	s.mu.Lock()
	if s.chatOrgMisses == nil {
		s.chatOrgMisses = make(map[string]time.Time)
	}
	s.chatOrgMisses[chatID] = s.nowTime().Add(chatOrgMissTTL)
	s.mu.Unlock()
	return "", nil
}

func (s *sealedInterceptor) lookupSecondaryChatOrg(ctx context.Context, client sealedOrgLookupClient, sessions []*pb.Session, chatID string) (string, error) {
	var firstErr error
	for _, sess := range sessions {
		if sess.GetId() == "" || sess.GetOrganizationId() == "" || sess.GetArchivedAt() != nil {
			continue
		}
		chats, err := client.ProxyListChats(ctx, connect.NewRequest(&pb.ProxyListChatsRequest{SessionId: sess.GetId()}))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if chats == nil {
			continue
		}
		for _, chat := range chats.Msg.GetChats() {
			s.recordChatLink(chat.GetAgentSessionId(), sess.GetId(), sess.GetOrganizationId())
			if chat.GetAgentSessionId() == chatID {
				return sess.GetOrganizationId(), nil
			}
		}
	}
	return "", firstErr
}

func (s *sealedInterceptor) lookupPersonalOrg(ctx context.Context) (string, error) {
	s.mu.RLock()
	orgID := s.personalOrgID
	s.mu.RUnlock()
	if orgID != "" {
		return orgID, nil
	}
	client := s.sessions.Load()
	if client == nil {
		return "", nil
	}
	resp, err := (*client).ListOrganizations(ctx, connect.NewRequest(&pb.ListOrganizationsRequest{}))
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", nil
	}
	for _, org := range resp.Msg.GetOrganizations() {
		if org.GetIsPersonal() && org.GetId() != "" {
			s.mu.Lock()
			s.personalOrgID = org.GetId()
			s.mu.Unlock()
			return org.GetId(), nil
		}
	}
	return "", nil
}

func (s *sealedInterceptor) lookupRepoOrg(ctx context.Context, repoID string) (string, error) {
	s.mu.RLock()
	orgID := s.repoOrgs[repoID]
	unmapped := s.unmappedRepos[repoID]
	s.mu.RUnlock()
	if orgID != "" {
		return orgID, nil
	}
	if unmapped {
		return s.lookupPersonalOrg(ctx)
	}
	client := s.sessions.Load()
	if client == nil {
		return "", nil
	}
	resp, err := (*client).ProxyListReposAggregated(ctx, connect.NewRequest(&pb.ProxyListReposAggregatedRequest{}))
	if err != nil {
		return "", err
	}
	if resp != nil {
		for _, repo := range resp.Msg.GetRepos() {
			s.recordAggregatedRepoOrg(repo)
		}
	}
	s.mu.RLock()
	orgID = s.repoOrgs[repoID]
	unmapped = s.unmappedRepos[repoID]
	s.mu.RUnlock()
	if orgID != "" {
		return orgID, nil
	}
	if unmapped {
		return s.lookupPersonalOrg(ctx)
	}
	return "", nil
}

func (s *sealedInterceptor) lookupCronOrg(ctx context.Context, cronID string) (string, error) {
	s.mu.RLock()
	repoID := s.cronRepos[cronID]
	fallbackOrg := s.cronOrgs[cronID]
	s.mu.RUnlock()
	if repoID == "" && fallbackOrg == "" {
		client := s.sessions.Load()
		if client == nil {
			return "", nil
		}
		resp, err := (*client).ProxyListCronJobs(ctx, connect.NewRequest(&pb.ProxyListCronJobsRequest{}))
		if err != nil {
			return "", err
		}
		if resp != nil {
			for _, entry := range resp.Msg.GetJobs() {
				s.recordCronJobOrg(entry)
			}
		}
		s.mu.RLock()
		repoID = s.cronRepos[cronID]
		fallbackOrg = s.cronOrgs[cronID]
		s.mu.RUnlock()
	}
	if repoID != "" {
		return s.lookupRepoOrg(ctx, repoID)
	}
	return fallbackOrg, nil
}

func (s *sealedInterceptor) recordOrgHints(message proto.Message) {
	switch v := message.(type) {
	case *pb.Session:
		s.recordSessionOrg(v)
	case *pb.AgentChat:
		s.recordChatLink(v.GetAgentSessionId(), v.GetSessionId(), "")
	case *pb.AgentChatMetadata:
		s.recordChatLink(v.GetAgentSessionId(), v.GetSessionId(), "")
	case *pb.AggregatedRepo:
		s.recordAggregatedRepoOrg(v)
	case *pb.CronJobWithDaemon:
		s.recordCronJobOrg(v)
	case *pb.ListDaemonsResponse:
		s.mergeOwnDaemons(v.GetDaemons())
	}
}

func (s *sealedInterceptor) recordSessionOrg(sess *pb.Session) {
	s.recordSessionDaemon(sess)
	orgID := sess.GetOrganizationId()
	if orgID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess.GetId() != "" {
		if s.sessionOrgs == nil {
			s.sessionOrgs = make(map[string]string)
		}
		s.sessionOrgs[sess.GetId()] = orgID
	}
	if chatID := sess.GetAgentSessionId(); chatID != "" {
		if s.chatOrgs == nil {
			s.chatOrgs = make(map[string]string)
		}
		s.chatOrgs[chatID] = orgID
		delete(s.chatOrgMisses, chatID)
	}
	if repoID := sess.GetRepoId(); repoID != "" {
		if s.repoOrgs == nil {
			s.repoOrgs = make(map[string]string)
		}
		s.repoOrgs[repoID] = orgID
		delete(s.unmappedRepos, repoID)
	}
}

func (s *sealedInterceptor) recordChatLink(chatID, sessionID, orgID string) {
	if chatID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sessionID != "" {
		if s.chatSessions == nil {
			s.chatSessions = make(map[string]string)
		}
		s.chatSessions[chatID] = sessionID
		if orgID == "" {
			orgID = s.sessionOrgs[sessionID]
		}
	}
	if orgID != "" {
		if s.chatOrgs == nil {
			s.chatOrgs = make(map[string]string)
		}
		s.chatOrgs[chatID] = orgID
		delete(s.chatOrgMisses, chatID)
	}
}

func (s *sealedInterceptor) cacheChatOrg(chatID, orgID string) {
	if chatID == "" || orgID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chatOrgs == nil {
		s.chatOrgs = make(map[string]string)
	}
	s.chatOrgs[chatID] = orgID
	delete(s.chatOrgMisses, chatID)
}

func (s *sealedInterceptor) recordAggregatedRepoOrg(repo *pb.AggregatedRepo) {
	s.recordAggregatedRepoDaemons(repo)
	orgID := repo.GetOrganizationId()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ref := range repo.GetDaemons() {
		repoID := ref.GetRepoId()
		if repoID == "" {
			continue
		}
		if orgID != "" {
			if s.repoOrgs == nil {
				s.repoOrgs = make(map[string]string)
			}
			s.repoOrgs[repoID] = orgID
			delete(s.unmappedRepos, repoID)
			continue
		}
		if s.unmappedRepos == nil {
			s.unmappedRepos = make(map[string]bool)
		}
		s.unmappedRepos[repoID] = true
		delete(s.repoOrgs, repoID)
	}
}

func (s *sealedInterceptor) recordCronJobOrg(entry *pb.CronJobWithDaemon) {
	s.recordCronJobDaemon(entry)
	job := entry.GetJob()
	if job == nil || job.GetId() == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if repoID := job.GetRepoId(); repoID != "" {
		if s.cronRepos == nil {
			s.cronRepos = make(map[string]string)
		}
		s.cronRepos[job.GetId()] = repoID
		delete(s.cronOrgs, job.GetId())
		return
	}
	if orgID := entry.GetOrganizationId(); orgID != "" {
		if s.cronOrgs == nil {
			s.cronOrgs = make(map[string]string)
		}
		s.cronOrgs[job.GetId()] = orgID
	}
}

func stringField(m protoreflect.Message, name protoreflect.Name) string {
	fd := m.Descriptor().Fields().ByName(name)
	if fd == nil || fd.Kind() != protoreflect.StringKind || fd.IsList() || fd.IsMap() || !m.Has(fd) {
		return ""
	}
	return m.Get(fd).String()
}

func setStringField(m protoreflect.Message, name protoreflect.Name, value string) {
	fd := m.Descriptor().Fields().ByName(name)
	if fd == nil || fd.Kind() != protoreflect.StringKind || fd.IsList() || fd.IsMap() {
		return
	}
	m.Set(fd, protoreflect.ValueOfString(value))
}

func (s *sealedInterceptor) open(ctx context.Context, message proto.Message) {
	s.recordOrgHints(message)
	m := message.ProtoReflect()
	if envelope.IsSealedRoot(m.Descriptor()) {
		s.openRoot(ctx, m)
	}
	walkRemoteChildren(m, func(child protoreflect.Message) { s.open(ctx, child.Interface()) })
	if sess, ok := message.(*pb.Session); ok {
		attention.NameTask(sess)
	}
}

func (s *sealedInterceptor) openRoot(ctx context.Context, message protoreflect.Message) {
	field := message.Descriptor().Fields().ByName(envelope.SealedBodyFieldName)
	if !message.Has(field) {
		if message.Descriptor().FullName() == "bossanova.v1.Trigger" && (s.keys.Load() != nil || s.fallback.Load() != nil) {
			clearRemoteBody(message)
		}
		return
	}
	body, ok := message.Get(field).Message().Interface().(*pb.SealedBody)
	if !ok {
		return
	}
	name := message.Descriptor().FullName()
	sealedAs := sealedOpenAs[name]
	if sealedAs != nil {
		name = sealedAs.Descriptor().FullName()
	}
	fields, ok := sealedOpenIdentities[name]
	clearRemoteBody(message)
	if ok && s.tryOpenRoot(ctx, message, field, body, fields, sealedAs) {
		return
	}
	if !ok {
		return
	}
	switch message.Descriptor().FullName() {
	case "bossanova.v1.Session", "bossanova.v1.AgentChatMetadata":
		message.Set(message.Descriptor().Fields().ByName("title"), protoreflect.ValueOfString(encryptedSessionTitle))
	}
}

func (s *sealedInterceptor) tryOpen(ctx context.Context, message protoreflect.Message, field protoreflect.FieldDescriptor, body *pb.SealedBody, fields []string) bool {
	if got := body.GetSealedType(); got != "" && got != string(message.Descriptor().FullName()) {
		return false
	}
	var opener sealedOpener
	if source := s.keys.Load(); source != nil {
		opener = keyCacheOpener{reader: *source}
	} else if fallback := s.fallback.Load(); fallback != nil {
		opener = *fallback
	} else {
		return false
	}
	aad, err := envelope.HeaderAAD(message.Interface(), fields)
	if err != nil {
		return false
	}
	plain, ok := opener.openSealed(ctx, body, aad)
	if !ok {
		return false
	}
	opened := proto.Clone(message.Interface())
	if err := envelope.Merge(opened, plain); err != nil {
		return false
	}
	opened.ProtoReflect().Clear(field)
	proto.Reset(message.Interface())
	proto.Merge(message.Interface(), opened)
	return true
}

func clearRemoteBody(message protoreflect.Message) {
	if strings.HasPrefix(string(message.Descriptor().FullName()), "google.protobuf.") {
		return
	}
	message.SetUnknown(nil)
	fields := message.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		if field.Name() == envelope.SealedBodyFieldName {
			continue
		}
		if envelope.PartOf(field) != pb.SealPart_SEAL_PART_HEADER {
			message.Clear(field)
			continue
		}
	}
	walkRemoteChildren(message, func(child protoreflect.Message) {
		if !envelope.IsSealedRoot(child.Descriptor()) {
			clearRemoteBody(child)
		}
	})
}

func walkRemoteChildren(message protoreflect.Message, visit func(protoreflect.Message)) {
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Name() == envelope.SealedBodyFieldName {
			return true
		}
		switch {
		case field.IsMap():
			if field.MapValue().Kind() == protoreflect.MessageKind {
				value.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool { visit(v.Message()); return true })
			}
		case field.IsList():
			if field.Kind() == protoreflect.MessageKind {
				for i := 0; i < value.List().Len(); i++ {
					visit(value.List().Get(i).Message())
				}
			}
		case field.Kind() == protoreflect.MessageKind:
			visit(value.Message())
		}
		return true
	})
}
