package home

import (
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

const signOffBatchWindow = 15 * time.Minute

// SignOffBatchTick schedules the sign-off batch flush. Tests replace it to fire at once.
var SignOffBatchTick = tea.Tick

type SignOffBatchTickMsg struct {
	seq uint64
}

func isSignOffSession(sess *pb.Session) bool {
	return sess.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_REVIEW
}

func (h Model) pendingSignOffIDs() []string {
	if len(h.PendingSignOffs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(h.PendingSignOffs))
	seen := make(map[string]struct{}, len(h.PendingSignOffs))
	for _, id := range h.pendingSignOffOrder {
		if _, ok := h.PendingSignOffs[id]; !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == len(h.PendingSignOffs) {
		return ids
	}
	extra := make([]string, 0, len(h.PendingSignOffs)-len(ids))
	for id := range h.PendingSignOffs {
		if _, ok := seen[id]; !ok {
			extra = append(extra, id)
		}
	}
	slices.Sort(extra)
	return append(ids, extra...)
}

func (h *Model) prunePendingSignOffs(incoming []*pb.Session) {
	if len(h.PendingSignOffs) == 0 {
		return
	}
	active := make(map[string]*pb.Session, len(incoming))
	for _, sess := range incoming {
		if isSignOffSession(sess) && sess.GetId() != "" {
			active[sess.GetId()] = sess
		}
	}
	next := make(map[string]*pb.Session, len(h.PendingSignOffs))
	order := make([]string, 0, len(h.PendingSignOffs))
	for _, id := range h.pendingSignOffIDs() {
		if sess, ok := active[id]; ok {
			next[id] = sess
			order = append(order, id)
		}
	}
	if len(next) == 0 {
		h.clearPendingSignOffs()
		return
	}
	h.PendingSignOffs = next
	h.pendingSignOffOrder = order
}

func (h *Model) enqueueSignOffs(sessions []*pb.Session) {
	if len(sessions) == 0 {
		return
	}
	next := maps.Clone(h.PendingSignOffs)
	if next == nil {
		next = make(map[string]*pb.Session, len(sessions))
	}
	order := append([]string(nil), h.pendingSignOffOrder...)
	for _, sess := range sessions {
		if sess == nil {
			continue
		}
		id := sess.GetId()
		if id == "" {
			continue
		}
		if _, exists := next[id]; !exists {
			order = append(order, id)
		}
		next[id] = sess
	}
	if len(next) == 0 {
		return
	}
	h.PendingSignOffs = next
	h.pendingSignOffOrder = order
}

func (h *Model) clearPendingSignOffs() {
	h.PendingSignOffs = nil
	h.pendingSignOffOrder = nil
	h.signOffBatchArmed = false
	h.signOffBatchSeq++
}

// RetainSignOffBatch carries queued sign-offs and their armed tick sequence
// across Home rebuilds so returning to Home does not lose pending parks.
func (h *Model) RetainSignOffBatch(previous Model) {
	h.signOffBatchSeq = previous.signOffBatchSeq
	if !config.NotificationsEnabled(h.Settings) {
		h.clearPendingSignOffs()
		return
	}
	h.PendingSignOffs = maps.Clone(previous.PendingSignOffs)
	h.pendingSignOffOrder = append([]string(nil), previous.pendingSignOffOrder...)
	h.signOffBatchArmed = previous.signOffBatchArmed
}

func (h *Model) consumePendingSignOffs() []*pb.Session {
	ids := h.pendingSignOffIDs()
	if len(ids) == 0 {
		h.clearPendingSignOffs()
		return nil
	}
	pending := make([]*pb.Session, 0, len(ids))
	for _, id := range ids {
		if sess := h.PendingSignOffs[id]; sess != nil {
			pending = append(pending, sess)
		}
	}
	h.clearPendingSignOffs()
	return pending
}

func (h *Model) armSignOffBatchTick() tea.Cmd {
	h.signOffBatchSeq++
	h.signOffBatchArmed = true
	seq := h.signOffBatchSeq
	return SignOffBatchTick(signOffBatchWindow, func(time.Time) tea.Msg {
		return SignOffBatchTickMsg{seq: seq}
	})
}

func (h Model) handleSignOffBatchTick(msg SignOffBatchTickMsg) (Model, tea.Cmd) {
	if !h.signOffBatchArmed || msg.seq != h.signOffBatchSeq {
		return h, nil
	}
	if !config.NotificationsEnabled(h.Settings) {
		h.clearPendingSignOffs()
		return h, nil
	}
	pending := h.consumePendingSignOffs()
	if len(pending) == 0 {
		return h, nil
	}
	h.ToldAttention = rememberToldAttention(h.ToldAttention, pending)
	if !h.Focused {
		h.PendingAttentionSessionID = pending[len(pending)-1].GetId()
	}
	return h, notifyForSignOffBatch(pending)
}
