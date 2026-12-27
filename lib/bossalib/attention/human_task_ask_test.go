package attention_test

import (
	"testing"

	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestForReader_AsksOnlyTheMemberATaskWentTo(t *testing.T) {
	sess := &pb.Session{
		Attention:     &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		HumanTasks:    []*pb.HumanTask{{Id: "t1", Title: "Pick a plan", AssigneeUserId: "u-sam"}},
		HumanTaskAsks: []*pb.HumanTaskAsk{{UserId: "u-sam", HumanTaskId: "t1", AgentSessionId: "c1", AskedAt: timestamppb.Now()}},
	}
	sam := attention.ForReader(sess, "u-sam").GetAttention()
	if sam.GetKind() != pb.AttentionKind_ATTENTION_KIND_QUESTION || sam.GetSentence() != "Pick a plan" || sam.GetTargetChatId() != "c1" {
		t.Fatalf("Sam reads %+v; want the task", sam)
	}
	if ana := attention.ForReader(sess, "u-ana"); ana.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS || ana.GetCallerUserId() != "u-ana" {
		t.Fatalf("Ana reads %+v; want no ask", ana)
	}
	if sess.GetCallerUserId() != "" {
		t.Fatal("the shared session was written")
	}
	sess.ArchivedAt = timestamppb.Now()
	if kind := attention.ForReader(sess, "u-sam").GetAttention().GetKind(); kind != pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS {
		t.Fatalf("an archived session asks Sam: %v", kind)
	}
}
