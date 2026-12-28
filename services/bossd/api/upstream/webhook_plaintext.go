package upstream

import (
	"context"
	"sync"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

// Session webhook plaintext (`SessionDelta.webhook_plaintext`) is a stated
// threat-model exception kept unchanged even when encryption is required:
// full-content webhooks are explicitly opted into per organization and gated
// on `cloud_control: full`. See docs/security/threat-model.md ("Session
// webhooks").
type webhookFullOrgs struct {
	mu      sync.RWMutex
	orgs    map[string]struct{}
	lastSeq uint64
}

func (w *webhookFullOrgs) replace(orgIDs []string, seq uint64) {
	var next map[string]struct{}
	if len(orgIDs) > 0 {
		next = make(map[string]struct{}, len(orgIDs))
		for _, id := range orgIDs {
			if id != "" {
				next[id] = struct{}{}
			}
		}
		if len(next) == 0 {
			next = nil
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lastSeq > 0 && (seq == 0 || seq <= w.lastSeq) {
		return
	}
	w.orgs = next
	if seq > 0 {
		w.lastSeq = seq
	}
}

func (w *webhookFullOrgs) clear() {
	w.mu.Lock()
	w.orgs = nil
	w.lastSeq = 0
	w.mu.Unlock()
}

// clearOrgs drops cached FULL organizations without resetting lastSeq so a
// live cloud_control change fails closed while still rejecting stale in-flight
// sync commands on the same open stream.
func (w *webhookFullOrgs) clearOrgs() {
	w.mu.Lock()
	w.orgs = nil
	w.mu.Unlock()
}

func (w *webhookFullOrgs) has(orgID string) bool {
	if orgID == "" {
		return false
	}
	w.mu.RLock()
	_, ok := w.orgs[orgID]
	w.mu.RUnlock()
	return ok
}

func (c *StreamClient) dispatchSyncSessionWebhookFullOrgs(cmdID string, req *pb.SyncSessionWebhookFullOrgsCommand) *pb.DaemonEvent {
	c.webhookFullOrgs.replace(req.GetOrganizationIds(), req.GetSeq())
	return commandOK(cmdID, nil)
}

// HasSessionWebhookFullOrganization reports whether this stream client
// currently holds organizationID in its synced FULL-content session-webhook
// organization set.
func (c *StreamClient) HasSessionWebhookFullOrganization(organizationID string) bool {
	return c.webhookFullOrgs.has(organizationID)
}

func (c *StreamClient) buildSessionDelta(ctx context.Context, ev *SessionEvent) *pb.SessionDelta {
	redactor := c.newCloudRedactor()
	plaintext := c.sessionWebhookPlaintext(ctx, redactor, ev.Kind, ev.Session)
	delta := &pb.SessionDelta{
		Kind:             ev.Kind,
		Session:          redactor.session(ctx, ev.Session),
		Seq:              c.nextSessionDeltaSeq(),
		WebhookPlaintext: plaintext,
	}
	if ev.HumanTask != nil {
		delta.HumanTaskNotice = proto.CloneOf(ev.HumanTask)
		redactor.redactForCloud(ctx, delta.HumanTaskNotice)
	}
	return delta
}

func (c *StreamClient) sessionWebhookPlaintext(ctx context.Context, redactor *cloudRedactor, kind pb.SessionDelta_Kind, session *pb.Session) *pb.SessionWebhookPlaintext {
	if session == nil || (kind != pb.SessionDelta_KIND_CREATED && kind != pb.SessionDelta_KIND_UPDATED) {
		return nil
	}
	if !fullControlMode(redactor.mode(ctx, session.GetRepoId())) {
		return nil
	}
	if !c.webhookFullOrgs.has(redactor.sessionOrganizationID(ctx, session)) {
		return nil
	}
	title, branch := session.GetTitle(), session.GetBranchName()
	if title == "" && branch == "" {
		return nil
	}
	return &pb.SessionWebhookPlaintext{Title: title, BranchName: branch}
}

func (r *cloudRedactor) sessionOrganizationID(ctx context.Context, session *pb.Session) string {
	if session == nil {
		return ""
	}
	if scope, ok := r.contentScope(ctx, session.GetId(), session.GetRepoId(), session.GetOrganizationId()); ok && scope.OrganizationID != "" {
		return scope.OrganizationID
	}
	return session.GetOrganizationId()
}

func (r *cloudRedactor) redactSessionDeltaWebhookPlaintext(ctx context.Context, delta *pb.SessionDelta) {
	if delta.GetWebhookPlaintext() == nil {
		return
	}
	kind := delta.GetKind()
	if (kind != pb.SessionDelta_KIND_CREATED && kind != pb.SessionDelta_KIND_UPDATED) ||
		!fullControlMode(r.mode(ctx, delta.GetSession().GetRepoId())) ||
		!r.client.webhookFullOrgs.has(r.sessionOrganizationID(ctx, delta.GetSession())) {
		delta.WebhookPlaintext = nil
	}
}

// fullControlMode reports whether a wire mode is full control. While
// encryption is required, full control is advertised as CLOUD_CONTROL_SIGNED.
func fullControlMode(mode pb.CloudControl) bool {
	return mode == pb.CloudControl_CLOUD_CONTROL_FULL || mode == pb.CloudControl_CLOUD_CONTROL_SIGNED
}
