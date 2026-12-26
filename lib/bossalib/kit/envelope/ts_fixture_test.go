package envelope_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

type tsSealedRequestFixture struct {
	Key             []byte `json:"key"`
	OrgID           string `json:"orgId"`
	SendChatMessage struct {
		Request        []byte `json:"request"`
		AgentSessionID string `json:"agentSessionId"`
		Message        string `json:"message"`
	} `json:"sendChatMessage"`
	CreateSession struct {
		Request                 []byte `json:"request"`
		RepoID                  string `json:"repoId"`
		Title                   string `json:"title"`
		Plan                    string `json:"plan"`
		TrackerIssueDescription string `json:"trackerIssueDescription"`
		TrackerIssueTitle       string `json:"trackerIssueTitle"`
		TrackerIssueURL         string `json:"trackerIssueUrl"`
	} `json:"createSession"`
}

type tsFixtureOpener struct {
	key []byte
}

func (o tsFixtureOpener) Open(sealed *pb.SealedBody, aad []byte) ([]byte, error) {
	ref := sealed.GetKeyRef()
	return contentkey.Open(o.key, contentkey.Sealed{
		Ref: contentkey.KeyRef{
			ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
			ScopeID:   ref.GetScopeId(),
			Version:   ref.GetKeyVersion(),
		},
		Salt:       sealed.GetSalt(),
		Ciphertext: sealed.GetCiphertext(),
	}, aad)
}

func TestOpensTypeScriptSealedRequest(t *testing.T) {
	raw, err := os.ReadFile("../../../../services/web/src/features/terminal-encryption/testdata/sealed-request.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture tsSealedRequestFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	opener := tsFixtureOpener{key: fixture.Key}

	t.Run("sendChatMessage", func(t *testing.T) {
		req := new(pb.ProxySendChatMessageRequest)
		if err := proto.Unmarshal(fixture.SendChatMessage.Request, req); err != nil {
			t.Fatalf("unmarshal ProxySendChatMessageRequest: %v", err)
		}
		if req.GetMessage() != "" || envelope.HasBody(req) {
			t.Fatalf("wire request still carries plaintext body: message=%q", req.GetMessage())
		}
		if req.GetSealedBody() == nil {
			t.Fatal("wire request missing sealed_body")
		}
		const wantType = "bossanova.v1.ProxySendChatMessageRequest"
		if got := req.GetSealedBody().GetSealedType(); got != wantType {
			t.Fatalf("sealed_type = %q, want %q", got, wantType)
		}
		if req.GetAgentSessionId() != fixture.SendChatMessage.AgentSessionID {
			t.Fatalf("agent_session_id = %q, want %q", req.GetAgentSessionId(), fixture.SendChatMessage.AgentSessionID)
		}

		cmd := &pb.SendChatMessageCommand{
			AgentSessionId: req.GetAgentSessionId(),
			WakeIfAsleep:   req.GetWakeIfAsleep(),
			Submit:         req.GetSubmit(),
			SealedBody:     proto.CloneOf(req.GetSealedBody()),
		}
		if err := envelope.OpenAs(cmd, (&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type(), []string{"agent_session_id"}, opener); err != nil {
			t.Fatalf("OpenAs SendChatMessageCommand: %v", err)
		}
		if cmd.GetMessage() != fixture.SendChatMessage.Message {
			t.Fatalf("message = %q, want %q", cmd.GetMessage(), fixture.SendChatMessage.Message)
		}
		if cmd.GetSealedBody() != nil {
			t.Fatalf("sealed_body not cleared after OpenAs: %v", cmd.GetSealedBody())
		}
	})

	t.Run("createSession", func(t *testing.T) {
		req := new(pb.ProxyCreateSessionRequest)
		if err := proto.Unmarshal(fixture.CreateSession.Request, req); err != nil {
			t.Fatalf("unmarshal ProxyCreateSessionRequest: %v", err)
		}
		if req.GetTitle() != "" || req.GetPlan() != "" || req.GetTrackerIssue().GetDescription() != "" ||
			req.GetTrackerIssue().GetTitle() != "" || req.GetTrackerIssue().GetUrl() != "" || envelope.HasBody(req) {
			t.Fatalf("wire request still carries plaintext body: title=%q plan=%q desc=%q", req.GetTitle(), req.GetPlan(), req.GetTrackerIssue().GetDescription())
		}
		if req.GetSealedBody() == nil {
			t.Fatal("wire request missing sealed_body")
		}
		const wantType = "bossanova.v1.ProxyCreateSessionRequest"
		if got := req.GetSealedBody().GetSealedType(); got != wantType {
			t.Fatalf("sealed_type = %q, want %q", got, wantType)
		}
		if req.GetRepoId() != fixture.CreateSession.RepoID {
			t.Fatalf("repo_id = %q, want %q", req.GetRepoId(), fixture.CreateSession.RepoID)
		}

		cmd := &pb.CreateSessionCommand{
			RepoId:       req.GetRepoId(),
			BaseBranch:   req.GetBaseBranch(),
			TrackerIssue: proto.CloneOf(req.GetTrackerIssue()),
			SealedBody:   proto.CloneOf(req.GetSealedBody()),
		}
		if err := envelope.OpenAs(cmd, (&pb.ProxyCreateSessionRequest{}).ProtoReflect().Type(), []string{"repo_id"}, opener); err != nil {
			t.Fatalf("OpenAs CreateSessionCommand: %v", err)
		}
		if cmd.GetTitle() != fixture.CreateSession.Title {
			t.Fatalf("title = %q, want %q", cmd.GetTitle(), fixture.CreateSession.Title)
		}
		if cmd.GetPlan() != fixture.CreateSession.Plan {
			t.Fatalf("plan = %q, want %q", cmd.GetPlan(), fixture.CreateSession.Plan)
		}
		if cmd.GetTrackerIssue().GetDescription() != fixture.CreateSession.TrackerIssueDescription {
			t.Fatalf("tracker_issue.description = %q, want %q", cmd.GetTrackerIssue().GetDescription(), fixture.CreateSession.TrackerIssueDescription)
		}
		if got := cmd.GetTrackerIssue(); got.GetTitle() != fixture.CreateSession.TrackerIssueTitle || got.GetUrl() != fixture.CreateSession.TrackerIssueURL {
			t.Fatalf("tracker_issue title and url = %q %q, want %q %q", got.GetTitle(), got.GetUrl(), fixture.CreateSession.TrackerIssueTitle, fixture.CreateSession.TrackerIssueURL)
		}
		if cmd.GetSealedBody() != nil {
			t.Fatalf("sealed_body not cleared after OpenAs: %v", cmd.GetSealedBody())
		}
	})
}
