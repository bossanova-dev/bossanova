package envelope_test

import (
	"bytes"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

var orgRef = &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-1", KeyVersion: 1}

func sealedSendRequest(t *testing.T, req *pb.ProxySendChatMessageRequest) *pb.ProxySendChatMessageRequest {
	t.Helper()
	sealed, err := envelope.Seal(req, orgRef, []string{"agent_session_id"}, fakeCrypto{salt: bytes.Repeat([]byte{1}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func TestSealNamesTheSealedType(t *testing.T) {
	sealed := sealedSendRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "agent-1", Message: "secret"})
	if got := sealed.GetSealedBody().GetSealedType(); got != "bossanova.v1.ProxySendChatMessageRequest" {
		t.Fatalf("sealed_type = %q", got)
	}
	retyped := proto.CloneOf(sealed)
	retyped.SealedBody.SealedType = "bossanova.v1.Session"
	if _, err := envelope.Open(retyped, []string{"agent_session_id"}, fakeCrypto{}); err == nil {
		t.Fatal("Open accepted a body sealed as another type")
	}
	legacy := proto.CloneOf(sealed)
	legacy.SealedBody.SealedType = ""
	opened, err := envelope.Open(legacy, []string{"agent_session_id"}, fakeCrypto{})
	if err != nil || opened.GetMessage() != "secret" {
		t.Fatalf("Open refused a body sealed before sealed_type: %v", err)
	}
}

func TestOpenAsCopiesBodyFieldsByName(t *testing.T) {
	sealed := sealedSendRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "agent-1", Message: "secret words", WakeIfAsleep: true})
	arm := &pb.SendChatMessageCommand{AgentSessionId: "agent-1", WakeIfAsleep: true, SealedBody: sealed.GetSealedBody()}
	if err := envelope.OpenAs(arm, (&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type(), []string{"agent_session_id"}, fakeCrypto{}); err != nil {
		t.Fatal(err)
	}
	if arm.GetMessage() != "secret words" || arm.GetSealedBody() != nil || !arm.GetWakeIfAsleep() {
		t.Fatalf("opened arm = %v", arm)
	}
}

func TestOpenAsRestoresNestedAndOneofBodies(t *testing.T) {
	req := &pb.ProxyCreateSessionRequest{RepoId: "repo-1", Title: "title", Plan: "plan", TrackerIssue: &pb.TrackerIssue{ExternalId: "ENG-1", Description: "issue body"}}
	sealedReq, err := envelope.Seal(req, orgRef, []string{"repo_id"}, fakeCrypto{})
	if err != nil {
		t.Fatal(err)
	}
	arm := &pb.CreateSessionCommand{RepoId: "repo-1", TrackerIssue: sealedReq.GetTrackerIssue(), SealedBody: sealedReq.GetSealedBody()}
	if err := envelope.OpenAs(arm, req.ProtoReflect().Type(), []string{"repo_id"}, fakeCrypto{}); err != nil {
		t.Fatal(err)
	}
	if arm.GetTitle() != "title" || arm.GetPlan() != "plan" || arm.GetTrackerIssue().GetDescription() != "issue body" || arm.GetTrackerIssue().GetExternalId() != "ENG-1" {
		t.Fatalf("opened create arm = %v", arm)
	}

	answer := &pb.ProxyAnswerChatQuestionRequest{AgentSessionId: "agent-1", QuestionId: "q", Answer: &pb.ProxyAnswerChatQuestionRequest_Text{Text: "Mango"}}
	sealedAnswer, err := envelope.Seal(answer, orgRef, []string{"agent_session_id", "question_id"}, fakeCrypto{})
	if err != nil {
		t.Fatal(err)
	}
	answerArm := &pb.AnswerChatQuestionCommand{AgentSessionId: "agent-1", QuestionId: "q", SealedBody: sealedAnswer.GetSealedBody()}
	if err := envelope.OpenAs(answerArm, answer.ProtoReflect().Type(), []string{"agent_session_id", "question_id"}, fakeCrypto{}); err != nil {
		t.Fatal(err)
	}
	if answerArm.GetText() != "Mango" {
		t.Fatalf("answer text = %q", answerArm.GetText())
	}
}

func TestOpenAsRefusesRetargetedOrRetypedBodies(t *testing.T) {
	sealed := sealedSendRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "agent-1", Message: "secret"})
	sendType := (&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type()
	for name, tc := range map[string]struct {
		arm  *pb.SendChatMessageCommand
		as   proto.Message
		want string
	}{
		"other chat": {arm: &pb.SendChatMessageCommand{AgentSessionId: "agent-2"}, as: &pb.ProxySendChatMessageRequest{}, want: "AAD"},
		"other type": {arm: &pb.SendChatMessageCommand{AgentSessionId: "agent-1"}, as: &pb.ProxyCreateSessionRequest{}, want: "sealed as"},
		"wire plain": {arm: &pb.SendChatMessageCommand{AgentSessionId: "agent-1", Message: "stray"}, as: &pb.ProxySendChatMessageRequest{}},
		"not sealed": {arm: &pb.SendChatMessageCommand{AgentSessionId: "agent-1"}, as: nil, want: "no sealed_body"},
	} {
		t.Run(name, func(t *testing.T) {
			arm := proto.CloneOf(tc.arm)
			if tc.as != nil {
				arm.SealedBody = proto.CloneOf(sealed.GetSealedBody())
			}
			as := sendType
			if tc.as != nil {
				as = tc.as.ProtoReflect().Type()
			}
			err := envelope.OpenAs(arm, as, []string{"agent_session_id"}, fakeCrypto{})
			if tc.want == "" {
				if err != nil || arm.GetMessage() != "secret" {
					t.Fatalf("wire plaintext survived or open failed: %v %q", err, arm.GetMessage())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMergeByNameRefusesAHeaderTarget(t *testing.T) {
	src := &pb.ProxySendChatMessageRequest{Message: "x"}
	dst := &pb.AgentChatMetadata{}
	if err := envelope.MergeByName(dst, src); err == nil {
		t.Fatal("MergeByName wrote a body into a message without the field")
	}
	if err := envelope.MergeByName(&pb.SendChatMessageCommand{}, &pb.ProxyCreateSessionRequest{Title: "t"}); err == nil {
		t.Fatal("MergeByName dropped a body field the destination lacks")
	}
}

func TestHasBodyFindsNestedPlaintext(t *testing.T) {
	header := &pb.ProxyCreateSessionRequest{RepoId: "repo-1", TrackerIssue: &pb.TrackerIssue{ExternalId: "ENG-1"}, SealedBody: &pb.SealedBody{}}
	if envelope.HasBody(header) {
		t.Fatal("header-only request reported a body")
	}
	header.TrackerIssue.Description = "plaintext"
	if !envelope.HasBody(header) {
		t.Fatal("nested plaintext body field was missed")
	}
}
