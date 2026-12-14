package cloudrpc

import (
	"context"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

const viewerTargetCacheTTL = 30 * time.Second

type viewerCommandTarget struct {
	daemonID string
	hostname string
}

func (t viewerCommandTarget) displayHost() string {
	if t.hostname != "" {
		return t.hostname
	}
	if t.daemonID != "" {
		return t.daemonID
	}
	return cannotSealTarget
}

type viewerTargetCache struct {
	sessionDaemons     map[string]string
	chatDaemons        map[string]string
	repoDaemons        map[string]map[string]struct{}
	repoDaemonsAt      map[string]time.Time
	cronDaemons        map[string]string
	daemonHostnames    map[string]string
	ownDaemons         map[string]struct{}
	ownDaemonsLoadedAt time.Time
}

func (s *sealedInterceptor) recordSessionDaemon(sess *pb.Session) {
	if sess == nil {
		return
	}
	daemonID := sess.GetDaemonId()
	if daemonID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id := sess.GetId(); id != "" {
		if s.targets.sessionDaemons == nil {
			s.targets.sessionDaemons = make(map[string]string)
		}
		s.targets.sessionDaemons[id] = daemonID
	}
	if chatID := sess.GetAgentSessionId(); chatID != "" {
		if s.targets.chatDaemons == nil {
			s.targets.chatDaemons = make(map[string]string)
		}
		s.targets.chatDaemons[chatID] = daemonID
	}
}

func collectRepoDaemons(repos []*pb.AggregatedRepo) map[string]map[string]struct{} {
	byRepo := make(map[string]map[string]struct{})
	for _, repo := range repos {
		for _, ref := range repo.GetDaemons() {
			repoID := ref.GetRepoId()
			daemonID := ref.GetDaemonId()
			if repoID == "" || daemonID == "" {
				continue
			}
			if byRepo[repoID] == nil {
				byRepo[repoID] = make(map[string]struct{})
			}
			byRepo[repoID][daemonID] = struct{}{}
		}
	}
	return byRepo
}

// recordAggregatedRepoDaemons takes a repo seen in any response as a hint
// only: a partial or organization-filtered list must not pin holders. A hint
// that names a holder the cache lacks expires that repo's entry, so the next
// lookup refetches a complete snapshot.
func (s *sealedInterceptor) recordAggregatedRepoDaemons(repo *pb.AggregatedRepo) {
	if repo == nil || len(repo.GetDaemons()) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for repoID, daemons := range collectRepoDaemons([]*pb.AggregatedRepo{repo}) {
		cached := s.targets.repoDaemons[repoID]
		for daemonID := range daemons {
			if _, ok := cached[daemonID]; !ok {
				delete(s.targets.repoDaemonsAt, repoID)
				break
			}
		}
	}
	for _, ref := range repo.GetDaemons() {
		s.recordDaemonHostnameLocked(ref.GetDaemonId(), ref.GetDaemonHostname())
	}
}

func (s *sealedInterceptor) recordRepoDaemonsSnapshot(resp *pb.ProxyListReposAggregatedResponse, targetRepoID string) []string {
	byRepo := collectRepoDaemons(resp.GetRepos())
	out := make([]string, 0, len(byRepo[targetRepoID]))
	for id := range byRepo[targetRepoID] {
		out = append(out, id)
	}
	partial := len(resp.GetFailedOrganizations()) > 0
	now := s.nowTime()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, repo := range resp.GetRepos() {
		for _, ref := range repo.GetDaemons() {
			s.recordDaemonHostnameLocked(ref.GetDaemonId(), ref.GetDaemonHostname())
		}
	}
	if !partial {
		s.targets.repoDaemons = byRepo
		s.targets.repoDaemonsAt = make(map[string]time.Time, len(byRepo))
		for repoID := range byRepo {
			s.targets.repoDaemonsAt[repoID] = now
		}
		return out
	}
	if s.targets.repoDaemons == nil {
		s.targets.repoDaemons = make(map[string]map[string]struct{}, len(byRepo))
	}
	for repoID, daemons := range byRepo {
		s.targets.repoDaemons[repoID] = daemons
		delete(s.targets.repoDaemonsAt, repoID)
	}
	return out
}

func (s *sealedInterceptor) recordCronJobDaemon(entry *pb.CronJobWithDaemon) {
	if entry == nil || entry.GetJob() == nil {
		return
	}
	cronID := entry.GetJob().GetId()
	daemonID := entry.GetDaemonId()
	if cronID == "" || daemonID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.targets.cronDaemons == nil {
		s.targets.cronDaemons = make(map[string]string)
	}
	s.targets.cronDaemons[cronID] = daemonID
	s.recordDaemonHostnameLocked(daemonID, entry.GetDaemonHostname())
}

func (s *sealedInterceptor) recordDaemonHostnameLocked(daemonID, hostname string) {
	if daemonID == "" || hostname == "" {
		return
	}
	if s.targets.daemonHostnames == nil {
		s.targets.daemonHostnames = make(map[string]string)
	}
	s.targets.daemonHostnames[daemonID] = hostname
}

func (s *sealedInterceptor) mergeOwnDaemons(daemons []*pb.DaemonInfo) {
	if len(daemons) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.targets.ownDaemons == nil {
		s.targets.ownDaemons = make(map[string]struct{}, len(daemons))
	}
	for _, d := range daemons {
		id := d.GetDaemonId()
		if id == "" {
			continue
		}
		s.targets.ownDaemons[id] = struct{}{}
		s.recordDaemonHostnameLocked(id, d.GetHostname())
	}
}

func (s *sealedInterceptor) recordOwnDaemonsResponse(resp *pb.ListDaemonsResponse) map[string]struct{} {
	daemons := resp.GetDaemons()
	own := make(map[string]struct{}, len(daemons))
	for _, d := range daemons {
		if id := d.GetDaemonId(); id != "" {
			own[id] = struct{}{}
		}
	}
	partial := len(resp.GetFailedOrganizations()) > 0
	now := s.nowTime()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range daemons {
		s.recordDaemonHostnameLocked(d.GetDaemonId(), d.GetHostname())
	}
	if !partial {
		cached := make(map[string]struct{}, len(own))
		for id := range own {
			cached[id] = struct{}{}
		}
		s.targets.ownDaemons = cached
		s.targets.ownDaemonsLoadedAt = now
		return own
	}
	s.targets.ownDaemonsLoadedAt = time.Time{}
	return own
}

func (s *sealedInterceptor) cacheChatDaemon(chatID, daemonID string) {
	if chatID == "" || daemonID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.targets.chatDaemons == nil {
		s.targets.chatDaemons = make(map[string]string)
	}
	s.targets.chatDaemons[chatID] = daemonID
}

func (s *sealedInterceptor) targetForDaemon(daemonID string) viewerCommandTarget {
	s.mu.RLock()
	hostname := s.targets.daemonHostnames[daemonID]
	s.mu.RUnlock()
	return viewerCommandTarget{daemonID: daemonID, hostname: hostname}
}

type targetResolver func(context.Context, *sealedInterceptor, proto.Message) (viewerCommandTarget, bool)

func targetSessionByID[T interface {
	proto.Message
	GetId() string
}]() targetResolver {
	return func(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		return s.resolveSessionDaemon(ctx, req.GetId())
	}
}

func targetSessionByField[T interface {
	proto.Message
	GetSessionId() string
}]() targetResolver {
	return func(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		return s.resolveSessionDaemon(ctx, req.GetSessionId())
	}
}

func targetSessionOrChat[T interface {
	proto.Message
	GetSessionId() string
	GetAgentSessionId() string
}]() targetResolver {
	return func(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		if sid := req.GetSessionId(); sid != "" {
			return s.resolveSessionDaemon(ctx, sid)
		}
		return s.resolveChatDaemon(ctx, req.GetAgentSessionId())
	}
}

func targetSendChatMessage(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
	req, ok := msg.(*pb.ProxySendChatMessageRequest)
	if !ok || req == nil {
		return viewerCommandTarget{}, false
	}
	if sid := req.GetSessionId(); sid != "" {
		if target, ok := s.resolveSessionDaemon(ctx, sid); ok {
			return target, true
		}
	}
	return s.resolveChatDaemon(ctx, req.GetAgentSessionId())
}

func targetChatByField[T interface {
	proto.Message
	GetAgentSessionId() string
}]() targetResolver {
	return func(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		return s.resolveChatDaemon(ctx, req.GetAgentSessionId())
	}
}

func targetChatByTargetField[T interface {
	proto.Message
	GetTargetChatId() string
}]() targetResolver {
	return func(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		return s.resolveChatDaemon(ctx, req.GetTargetChatId())
	}
}

func targetDaemonByField[T interface {
	proto.Message
	GetDaemonId() string
}]() targetResolver {
	return func(_ context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		if id := strings.TrimSpace(req.GetDaemonId()); id != "" {
			return s.targetForDaemon(id), true
		}
		return viewerCommandTarget{}, false
	}
}

func targetCronJob[T interface {
	proto.Message
	GetDaemonId() string
	GetId() string
}]() targetResolver {
	return func(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		if id := strings.TrimSpace(req.GetDaemonId()); id != "" {
			return s.targetForDaemon(id), true
		}
		return s.resolveCronJobDaemon(ctx, req.GetId())
	}
}

func setResolvedCronDaemonID(msg proto.Message, daemonID string) {
	if daemonID == "" {
		return
	}
	switch req := msg.(type) {
	case *pb.ProxyRunCronJobNowRequest:
		if strings.TrimSpace(req.GetDaemonId()) == "" {
			req.DaemonId = daemonID
		}
	case *pb.ProxyDeleteCronJobRequest:
		if strings.TrimSpace(req.GetDaemonId()) == "" {
			req.DaemonId = daemonID
		}
	}
}

func targetRepoByField[T interface {
	proto.Message
	GetRepoId() string
}]() targetResolver {
	return func(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
		req, ok := msg.(T)
		if !ok || !req.ProtoReflect().IsValid() {
			return viewerCommandTarget{}, false
		}
		return s.resolveRepoDaemon(ctx, req.GetRepoId())
	}
}

func targetListNotes(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
	req, ok := msg.(*pb.ProxyListNotesRequest)
	if !ok || req == nil || req.RepoId == nil {
		return viewerCommandTarget{}, false
	}
	return s.resolveRepoDaemon(ctx, strings.TrimSpace(*req.RepoId))
}

func targetReportChatStatus(ctx context.Context, s *sealedInterceptor, msg proto.Message) (viewerCommandTarget, bool) {
	req, ok := msg.(*pb.ProxyReportChatStatusRequest)
	if !ok || req == nil || len(req.GetReports()) == 0 {
		return viewerCommandTarget{}, false
	}
	return s.resolveChatDaemon(ctx, req.GetReports()[0].GetAgentSessionId())
}

func (s *sealedInterceptor) resolveSessionDaemon(ctx context.Context, sessionID string) (viewerCommandTarget, bool) {
	if sessionID == "" {
		return viewerCommandTarget{}, false
	}
	s.mu.RLock()
	daemonID := s.targets.sessionDaemons[sessionID]
	s.mu.RUnlock()
	if daemonID != "" {
		return s.targetForDaemon(daemonID), true
	}
	client := s.sessions.Load()
	if client == nil {
		return viewerCommandTarget{}, false
	}
	resp, err := (*client).ProxyGetSession(ctx, connect.NewRequest(&pb.ProxyGetSessionRequest{Id: sessionID}))
	if err != nil || resp == nil || resp.Msg.GetSession() == nil {
		noteViewerLookupError(ctx, err)
		return viewerCommandTarget{}, false
	}
	sess := resp.Msg.GetSession()
	s.recordSessionOrg(sess)
	if sess.GetDaemonId() == "" {
		return viewerCommandTarget{}, false
	}
	return s.targetForDaemon(sess.GetDaemonId()), true
}

func (s *sealedInterceptor) resolveChatDaemon(ctx context.Context, chatID string) (viewerCommandTarget, bool) {
	if chatID == "" {
		return viewerCommandTarget{}, false
	}
	if target, sessionID, ok := s.cachedChatDaemon(chatID); ok {
		return target, true
	} else if sessionID != "" {
		if target, ok := s.resolveSessionDaemon(ctx, sessionID); ok {
			s.cacheChatDaemon(chatID, target.daemonID)
			return target, true
		}
	}
	client := s.sessions.Load()
	if client == nil {
		return viewerCommandTarget{}, false
	}
	resp, err := (*client).ProxyListSessions(ctx, connect.NewRequest(&pb.ProxyListSessionsRequest{IncludeArchived: true}))
	if err != nil || resp == nil {
		noteViewerLookupError(ctx, err)
		return viewerCommandTarget{}, false
	}
	for _, sess := range resp.Msg.GetSessions() {
		s.recordSessionOrg(sess)
	}
	if target, _, ok := s.cachedChatDaemon(chatID); ok {
		return target, true
	}
	return s.lookupSecondaryChatDaemon(ctx, *client, resp.Msg.GetSessions(), chatID)
}

func (s *sealedInterceptor) cachedChatDaemon(chatID string) (viewerCommandTarget, string, bool) {
	s.mu.RLock()
	daemonID := s.targets.chatDaemons[chatID]
	sessionID := s.chatSessions[chatID]
	if daemonID == "" && sessionID != "" {
		daemonID = s.targets.sessionDaemons[sessionID]
	}
	hostname := s.targets.daemonHostnames[daemonID]
	s.mu.RUnlock()
	if daemonID == "" {
		return viewerCommandTarget{}, sessionID, false
	}
	return viewerCommandTarget{daemonID: daemonID, hostname: hostname}, sessionID, true
}

// lookupSecondaryChatDaemon searches live sessions before archived ones: bossd
// still routes control commands to chats whose session is archived.
func (s *sealedInterceptor) lookupSecondaryChatDaemon(ctx context.Context, client sealedOrgLookupClient, sessions []*pb.Session, chatID string) (viewerCommandTarget, bool) {
	for _, sess := range liveSessionsFirst(sessions) {
		if sess.GetId() == "" || sess.GetDaemonId() == "" {
			continue
		}
		chats, err := client.ProxyListChats(ctx, connect.NewRequest(&pb.ProxyListChatsRequest{SessionId: sess.GetId()}))
		if err != nil || chats == nil {
			noteViewerLookupError(ctx, err)
			continue
		}
		for _, chat := range chats.Msg.GetChats() {
			s.recordChatLink(chat.GetAgentSessionId(), sess.GetId(), sess.GetOrganizationId())
			s.cacheChatDaemon(chat.GetAgentSessionId(), sess.GetDaemonId())
			if chat.GetAgentSessionId() == chatID {
				return s.targetForDaemon(sess.GetDaemonId()), true
			}
		}
	}
	return viewerCommandTarget{}, false
}

// maxArchivedChatScanSessions bounds the per-session chat listing a missed
// lookup does over archived sessions; older archived sessions are skipped.
const maxArchivedChatScanSessions = 10

// liveSessionsFirst orders live sessions first, then the most recently
// archived ones, up to maxArchivedChatScanSessions of them.
func liveSessionsFirst(sessions []*pb.Session) []*pb.Session {
	ordered := make([]*pb.Session, 0, len(sessions))
	var archived []*pb.Session
	for _, sess := range sessions {
		if sess.GetArchivedAt() != nil {
			archived = append(archived, sess)
			continue
		}
		ordered = append(ordered, sess)
	}
	slices.SortStableFunc(archived, func(a, b *pb.Session) int {
		return b.GetArchivedAt().AsTime().Compare(a.GetArchivedAt().AsTime())
	})
	return append(ordered, archived[:min(len(archived), maxArchivedChatScanSessions)]...)
}

func (s *sealedInterceptor) resolveRepoDaemon(ctx context.Context, repoID string) (viewerCommandTarget, bool) {
	holders, ok := s.ownRepoHolders(ctx, repoID, func(n int) bool { return n == 1 })
	if !ok {
		return viewerCommandTarget{}, false
	}
	return s.targetForDaemon(holders[0]), true
}

func (s *sealedInterceptor) ownRepoHolders(ctx context.Context, repoID string, settled func(int) bool) ([]string, bool) {
	if repoID == "" {
		return nil, false
	}
	holders, reposCached := s.cachedRepoHolders(repoID)
	if !reposCached {
		var ok bool
		holders, ok = s.fetchRepoHolders(ctx, repoID)
		if !ok || len(holders) == 0 {
			return nil, false
		}
	}
	own, ownCached, ok := s.loadOwnDaemons(ctx)
	if !ok {
		return nil, false
	}
	matched := intersectOwnDaemons(holders, own)
	if !settled(len(matched)) && reposCached {
		if freshHolders, ok := s.fetchRepoHolders(ctx, repoID); ok {
			holders = freshHolders
			matched = intersectOwnDaemons(holders, own)
		}
	}
	if !settled(len(matched)) && ownCached {
		if freshOwn, ok := s.fetchOwnDaemons(ctx); ok {
			matched = intersectOwnDaemons(holders, freshOwn)
		}
	}
	return matched, settled(len(matched))
}

func intersectOwnDaemons(holders []string, own map[string]struct{}) []string {
	var out []string
	for _, daemonID := range holders {
		if _, isOwn := own[daemonID]; isOwn && !slices.Contains(out, daemonID) {
			out = append(out, daemonID)
		}
	}
	slices.Sort(out)
	return out
}

func (s *sealedInterceptor) fetchRepoHolders(ctx context.Context, repoID string) ([]string, bool) {
	client := s.sessions.Load()
	if client == nil {
		return nil, false
	}
	resp, err := (*client).ProxyListReposAggregated(ctx, connect.NewRequest(&pb.ProxyListReposAggregatedRequest{}))
	if err != nil || resp == nil {
		noteViewerLookupError(ctx, err)
		return nil, false
	}
	for _, repo := range resp.Msg.GetRepos() {
		s.recordAggregatedRepoOrg(repo)
	}
	return s.recordRepoDaemonsSnapshot(resp.Msg, repoID), true
}

func (s *sealedInterceptor) cachedRepoHolders(repoID string) ([]string, bool) {
	now := s.nowTime()
	s.mu.RLock()
	defer s.mu.RUnlock()
	loadedAt := s.targets.repoDaemonsAt[repoID]
	if loadedAt.IsZero() || now.Sub(loadedAt) >= viewerTargetCacheTTL {
		return nil, false
	}
	set := s.targets.repoDaemons[repoID]
	if len(set) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out, true
}

func (s *sealedInterceptor) loadOwnDaemons(ctx context.Context) (map[string]struct{}, bool, bool) {
	now := s.nowTime()
	s.mu.RLock()
	if !s.targets.ownDaemonsLoadedAt.IsZero() && now.Sub(s.targets.ownDaemonsLoadedAt) < viewerTargetCacheTTL {
		own := make(map[string]struct{}, len(s.targets.ownDaemons))
		for id := range s.targets.ownDaemons {
			own[id] = struct{}{}
		}
		s.mu.RUnlock()
		return own, true, true
	}
	s.mu.RUnlock()
	own, ok := s.fetchOwnDaemons(ctx)
	return own, false, ok
}

func (s *sealedInterceptor) fetchOwnDaemons(ctx context.Context) (map[string]struct{}, bool) {
	client := s.sessions.Load()
	if client == nil {
		return nil, false
	}
	resp, err := (*client).ListDaemons(ctx, connect.NewRequest(&pb.ListDaemonsRequest{}))
	if err != nil || resp == nil {
		noteViewerLookupError(ctx, err)
		return nil, false
	}
	return s.recordOwnDaemonsResponse(resp.Msg), true
}

// cronCreateDaemon picks a cron create's daemon on the client: the repo's sole
// holder among the caller's own daemons. bosso otherwise picks by the token's
// organization, which the client cannot see, so naming the daemon is what lets
// one signature match the dispatch. "" leaves the choice, unsigned, to bosso.
func (c *RemoteClient) cronCreateDaemon(ctx context.Context, repoID string) string {
	if c.viewerSigner == nil || c.viewerSigner.signer.Load() == nil {
		return ""
	}
	target, ok := c.sealed.resolveRepoDaemon(ctx, repoID)
	if !ok {
		return ""
	}
	return target.daemonID
}

func (s *sealedInterceptor) resolveCronJobDaemon(ctx context.Context, cronID string) (viewerCommandTarget, bool) {
	if cronID == "" {
		return viewerCommandTarget{}, false
	}
	s.mu.RLock()
	daemonID := s.targets.cronDaemons[cronID]
	s.mu.RUnlock()
	if daemonID != "" {
		return s.targetForDaemon(daemonID), true
	}
	client := s.sessions.Load()
	if client == nil {
		return viewerCommandTarget{}, false
	}
	resp, err := (*client).ProxyListCronJobs(ctx, connect.NewRequest(&pb.ProxyListCronJobsRequest{}))
	if err != nil || resp == nil {
		noteViewerLookupError(ctx, err)
		return viewerCommandTarget{}, false
	}
	for _, entry := range resp.Msg.GetJobs() {
		s.recordCronJobOrg(entry)
	}
	s.mu.RLock()
	daemonID = s.targets.cronDaemons[cronID]
	s.mu.RUnlock()
	if daemonID == "" {
		return viewerCommandTarget{}, false
	}
	return s.targetForDaemon(daemonID), true
}
