package attention

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

// ForReader returns sess as userID reads it. A session no task was handed to a
// member on is returned as it is. Otherwise a clone names the reader and, when
// one of those tasks is theirs and nothing stronger is asked, asks them for it.
// An archived session asks nobody.
func ForReader(sess *pb.Session, userID string) *pb.Session {
	asks := sess.GetHumanTaskAsks()
	if userID == "" || len(asks) == 0 || sess.GetArchivedAt() != nil {
		return sess
	}
	read := proto.CloneOf(sess)
	read.CallerUserId = userID
	if kind := sess.GetAttention().GetKind(); kind == pb.AttentionKind_ATTENTION_KIND_FIX || kind == pb.AttentionKind_ATTENTION_KIND_QUESTION {
		return read
	}
	for _, ask := range asks {
		if ask.GetUserId() == userID {
			read.Attention = computeTask(TaskFact{ID: ask.GetHumanTaskId(), ChatID: ask.GetAgentSessionId(), At: ask.GetAskedAt().AsTime()})
			read.Attention.StatusPhrase, read.Attention.StatusDetail = RowStatus(Input{}, read.Attention)
			NameTask(read)
			break
		}
	}
	return read
}

// NameTask gives an ask that is one of the session's tasks that task's title.
// The orchestrator points a sealed session's ask at a member's task without
// being able to read it, so whoever opens the session names it.
func NameTask(sess *pb.Session) {
	for _, task := range sess.GetHumanTasks() {
		if id := task.GetId(); id != "" && id == sess.GetAttention().GetHumanTaskId() {
			sess.Attention.Sentence = task.GetTitle()
			return
		}
	}
}
