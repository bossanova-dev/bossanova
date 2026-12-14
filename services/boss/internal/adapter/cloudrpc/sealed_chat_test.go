package cloudrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type sealedChatOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	events []*pb.ProxyChatListEvent
}

func (s sealedChatOrchestrator) ProxyStreamChats(
	_ context.Context,
	_ *connect.Request[pb.ProxyStreamChatsRequest],
	stream *connect.ServerStream[pb.ProxyChatListEvent],
) error {
	for _, ev := range s.events {
		if err := stream.Send(proto.CloneOf(ev)); err != nil {
			return err
		}
	}
	return nil
}

type chatFixtureSealer struct{ key []byte }

func (s chatFixtureSealer) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	sealed, err := contentkey.Seal(
		s.key,
		contentkey.KeyRef{
			ScopeKind: contentkey.ScopeKind(ref.ScopeKind),
			ScopeID:   ref.ScopeId,
			Version:   ref.KeyVersion,
		},
		aad,
		body,
	)
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{
		KeyRef:     proto.CloneOf(ref),
		Salt:       sealed.Salt,
		Ciphertext: sealed.Ciphertext,
	}, nil
}

type sealedChatFixture struct {
	key             []byte
	snapshotTitle   string
	snapshotPreview string
	deltaTitle      string
	deltaPreview    string
	waitingReason   string
}

func serveSealedChats(t *testing.T) (sealedChatFixture, string) {
	t.Helper()
	fixture := sealedChatFixture{
		key:             bytes.Repeat([]byte{0x42}, 32),
		snapshotTitle:   "Sealed chat title",
		snapshotPreview: "Secret snapshot preview",
		deltaTitle:      "Updated sealed title",
		deltaPreview:    "Secret delta preview",
		waitingReason:   "awaiting secret review",
	}
	ref := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		ScopeId:    "org-fixture",
		KeyVersion: 1,
	}
	sealer := chatFixtureSealer{key: fixture.key}
	createdAt := timestamppb.New(time.Unix(1_700_000_000, 0).UTC())
	chatFields := []string{"id", "session_id", "agent_session_id", "created_at"}
	statusFields := []string{"session_id", "agent_session_id"}

	snapshotChat, err := envelope.Seal(&pb.AgentChatMetadata{
		Id:                 "chat-1",
		SessionId:          "sess-1",
		AgentSessionId:     "agent-1",
		CreatedAt:          createdAt,
		Title:              fixture.snapshotTitle,
		LastMessagePreview: fixture.snapshotPreview,
	}, ref, chatFields, sealer)
	if err != nil {
		t.Fatalf("seal snapshot chat: %v", err)
	}
	if snapshotChat.Title != "" || snapshotChat.LastMessagePreview != "" || snapshotChat.SealedBody == nil {
		t.Fatalf("wire snapshot chat not sealed: %v", snapshotChat)
	}

	deltaChat, err := envelope.Seal(&pb.AgentChatMetadata{
		Id:                 "chat-1",
		SessionId:          "sess-1",
		AgentSessionId:     "agent-1",
		CreatedAt:          createdAt,
		Title:              fixture.deltaTitle,
		LastMessagePreview: fixture.deltaPreview,
	}, ref, chatFields, sealer)
	if err != nil {
		t.Fatalf("seal delta chat: %v", err)
	}
	if deltaChat.Title != "" || deltaChat.LastMessagePreview != "" || deltaChat.SealedBody == nil {
		t.Fatalf("wire delta chat not sealed: %v", deltaChat)
	}

	statusDelta, err := envelope.Seal(&pb.ChatStatusDelta{
		SessionId:      "sess-1",
		AgentSessionId: "agent-1",
		Status:         pb.ChatStatus_CHAT_STATUS_WAITING,
		WaitingReason:  fixture.waitingReason,
	}, ref, statusFields, sealer)
	if err != nil {
		t.Fatalf("seal status delta: %v", err)
	}
	if statusDelta.WaitingReason != "" || statusDelta.SealedBody == nil {
		t.Fatalf("wire status delta not sealed: %v", statusDelta)
	}

	events := []*pb.ProxyChatListEvent{
		{Event: &pb.ProxyChatListEvent_Snapshot{Snapshot: &pb.ProxyChatListSnapshot{
			SessionId: "sess-1",
			DaemonId:  "daemon-1",
			Chats:     []*pb.AgentChatMetadata{snapshotChat},
		}}},
		{Event: &pb.ProxyChatListEvent_ChatDelta{ChatDelta: &pb.ChatDelta{
			Kind: pb.ChatDelta_KIND_UPDATED,
			Chat: deltaChat,
		}}},
		{Event: &pb.ProxyChatListEvent_StatusDelta{StatusDelta: statusDelta}},
	}

	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedChatOrchestrator{events: events})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return fixture, server.URL
}

func collectChatStream(t *testing.T, client *RemoteClient, sessionID string) []*pb.ProxyChatListEvent {
	t.Helper()
	stream, err := client.rpc.ProxyStreamChats(t.Context(), connect.NewRequest(&pb.ProxyStreamChatsRequest{SessionId: sessionID}))
	if err != nil {
		t.Fatalf("ProxyStreamChats: %v", err)
	}
	defer func() { _ = stream.Close() }()
	var got []*pb.ProxyChatListEvent
	for stream.Receive() {
		got = append(got, proto.CloneOf(stream.Msg()))
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream receive: %v", err)
	}
	return got
}

func assertOpenedChatEvents(t *testing.T, fixture sealedChatFixture, events []*pb.ProxyChatListEvent) {
	t.Helper()
	if len(events) != 3 {
		t.Fatalf("got %d events, want 3", len(events))
	}
	snapChats := events[0].GetSnapshot().GetChats()
	if len(snapChats) != 1 || snapChats[0].Title != fixture.snapshotTitle || snapChats[0].LastMessagePreview != fixture.snapshotPreview || snapChats[0].SealedBody != nil {
		t.Fatalf("opened snapshot chat = %v", snapChats)
	}
	deltaChat := events[1].GetChatDelta().GetChat()
	if deltaChat == nil || deltaChat.Title != fixture.deltaTitle || deltaChat.LastMessagePreview != fixture.deltaPreview || deltaChat.SealedBody != nil {
		t.Fatalf("opened chat delta = %v", deltaChat)
	}
	status := events[2].GetStatusDelta()
	if status == nil || status.WaitingReason != fixture.waitingReason || status.SealedBody != nil {
		t.Fatalf("opened status delta = %v", status)
	}
}

func assertClosedChatEvents(t *testing.T, events []*pb.ProxyChatListEvent) {
	t.Helper()
	if len(events) != 3 {
		t.Fatalf("got %d events, want 3", len(events))
	}
	snapChats := events[0].GetSnapshot().GetChats()
	if len(snapChats) != 1 || snapChats[0].Title != encryptedSessionTitle || snapChats[0].LastMessagePreview != "" {
		t.Fatalf("unopenable snapshot chat = %v", snapChats)
	}
	deltaChat := events[1].GetChatDelta().GetChat()
	if deltaChat == nil || deltaChat.Title != encryptedSessionTitle || deltaChat.LastMessagePreview != "" {
		t.Fatalf("unopenable chat delta = %v", deltaChat)
	}
	status := events[2].GetStatusDelta()
	if status == nil || status.WaitingReason != "" {
		t.Fatalf("unopenable status delta = %v", status)
	}
}

func TestRemoteOpensSealedChats(t *testing.T) {
	fixture, url := serveSealedChats(t)
	client := NewRemote(url, "token", nil)
	var reader contentKeyReader = fixtureContentKey{key: fixture.key}
	client.sealed.keys.Store(&reader)

	assertOpenedChatEvents(t, fixture, collectChatStream(t, client, "sess-1"))

	client.sealed.keys.Store(nil)
	assertClosedChatEvents(t, collectChatStream(t, client, "sess-1"))
}

type sealedTranscriptOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	transcript *pb.ProxyGetChatTranscriptResponse
}

func (s sealedTranscriptOrchestrator) ProxyGetChatTranscript(
	_ context.Context,
	_ *connect.Request[pb.ProxyGetChatTranscriptRequest],
) (*connect.Response[pb.ProxyGetChatTranscriptResponse], error) {
	return connect.NewResponse(proto.CloneOf(s.transcript)), nil
}

type sealedTranscriptFixture struct {
	Key                []byte
	Transcript         []byte
	FinalAssistantText string
	Messages           []string
}

func loadSealedTranscriptFixture(t *testing.T) (sealedTranscriptFixture, *pb.ProxyGetChatTranscriptResponse) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../lib/bossalib/kit/envelope/testdata/sealed-transcript.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture sealedTranscriptFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	transcript := new(pb.ProxyGetChatTranscriptResponse)
	if err := proto.Unmarshal(fixture.Transcript, transcript); err != nil {
		t.Fatal(err)
	}
	if transcript.GetSealedBody() == nil || len(transcript.GetMessages()) != 0 || transcript.GetFinalAssistantText() != "" {
		t.Fatalf("wire transcript fixture not sealed: %v", transcript)
	}
	return fixture, transcript
}

func serveSealedTranscriptResponse(t *testing.T, transcript *pb.ProxyGetChatTranscriptResponse) string {
	t.Helper()
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedTranscriptOrchestrator{transcript: transcript})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func assertOpenedTranscript(t *testing.T, fixture sealedTranscriptFixture, got *pb.GetChatTranscriptResponse) {
	t.Helper()
	if !got.GetExists() {
		t.Fatalf("opened transcript exists = false, want true")
	}
	if got.GetSealedBody() != nil {
		t.Fatalf("opened transcript kept sealed_body: %v", got.GetSealedBody())
	}
	if got.GetFinalAssistantText() != fixture.FinalAssistantText {
		t.Fatalf("final_assistant_text = %q, want %q", got.GetFinalAssistantText(), fixture.FinalAssistantText)
	}
	if len(got.GetMessages()) != len(fixture.Messages) {
		t.Fatalf("messages len = %d, want %d", len(got.GetMessages()), len(fixture.Messages))
	}
	for i, want := range fixture.Messages {
		if got.GetMessages()[i].GetText() != want {
			t.Fatalf("message[%d].text = %q, want %q", i, got.GetMessages()[i].GetText(), want)
		}
	}
}

func TestRemoteOpensSealedTranscript(t *testing.T) {
	fixture, transcript := loadSealedTranscriptFixture(t)
	url := serveSealedTranscriptResponse(t, transcript)

	t.Run("key cache opener", func(t *testing.T) {
		client := NewRemote(url, "token", nil)
		var reader contentKeyReader = fixtureContentKey{key: fixture.Key}
		client.sealed.keys.Store(&reader)

		got, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			SessionId:      "sess-1",
			AgentSessionId: "agent-1",
		})
		if err != nil {
			t.Fatalf("GetChatTranscript: %v", err)
		}
		assertOpenedTranscript(t, fixture, got)
	})

	t.Run("fallback daemon opener", func(t *testing.T) {
		client := NewRemote(url, "token", nil)
		daemon := &keyHoldingDaemon{key: fixture.Key}
		client.sealed.useFallback(newDaemonSealedOpener(func() sealedBodyOpener { return daemon }))

		got, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			SessionId:      "sess-1",
			AgentSessionId: "agent-1",
		})
		if err != nil {
			t.Fatalf("GetChatTranscript via fallback: %v", err)
		}
		assertOpenedTranscript(t, fixture, got)
	})

	t.Run("rejects mismatched sealed_type", func(t *testing.T) {
		tampered := proto.CloneOf(transcript)
		tampered.SealedBody.SealedType = "bossanova.v1.Session"
		tamperedURL := serveSealedTranscriptResponse(t, tampered)

		client := NewRemote(tamperedURL, "token", nil)
		var reader contentKeyReader = fixtureContentKey{key: fixture.Key}
		client.sealed.keys.Store(&reader)

		got, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			SessionId:      "sess-1",
			AgentSessionId: "agent-1",
		})
		if got != nil {
			t.Fatalf("tampered sealed_type returned transcript %+v, want nil", got)
		}
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || rpcerr.KindOf(err) != rpcerr.FailedPrecondition {
			t.Fatalf("tampered sealed_type err = %v (code %v), want FailedPrecondition", err, connect.CodeOf(err))
		}
	})
}

func TestRemoteSealedTranscriptWithoutKey(t *testing.T) {
	fixture, transcript := loadSealedTranscriptFixture(t)
	url := serveSealedTranscriptResponse(t, transcript)
	const wantErr = "this transcript is end-to-end encrypted; verify this device in Security settings to read it"

	assertFailedClosed := func(t *testing.T, client *RemoteClient) {
		t.Helper()
		got, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			SessionId:      "sess-1",
			AgentSessionId: "agent-1",
		})
		if got != nil {
			t.Fatalf("unopenable transcript returned %+v, want nil", got)
		}
		if err == nil {
			t.Fatal("GetChatTranscript returned nil error, want FailedPrecondition")
		}
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || rpcerr.KindOf(err) != rpcerr.FailedPrecondition {
			t.Fatalf("err = %v (code %v, kind %v), want FailedPrecondition", err, connect.CodeOf(err), rpcerr.KindOf(err))
		}
		if !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("err = %q, want substring %q", err.Error(), wantErr)
		}
		if strings.Contains(err.Error(), fixture.FinalAssistantText) {
			t.Fatalf("error leaked final assistant text: %q", err.Error())
		}
		for _, msg := range fixture.Messages {
			if strings.Contains(err.Error(), msg) {
				t.Fatalf("error leaked transcript message %q: %q", msg, err.Error())
			}
		}
	}

	t.Run("no key configured", func(t *testing.T) {
		assertFailedClosed(t, NewRemote(url, "token", nil))
	})

	t.Run("wrong key", func(t *testing.T) {
		client := NewRemote(url, "token", nil)
		var reader contentKeyReader = fixtureContentKey{key: bytes.Repeat([]byte{0x99}, 32)}
		client.sealed.keys.Store(&reader)
		assertFailedClosed(t, client)
	})
}

func TestRemoteSealedTranscript_Chat_AC293602(t *testing.T) {
	t.Run("with key", TestRemoteOpensSealedTranscript)
	t.Run("without key", TestRemoteSealedTranscriptWithoutKey)
}

type sealedAgentChatOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	chat *pb.AgentChat
}

func (s sealedAgentChatOrchestrator) ProxyListChats(context.Context, *connect.Request[pb.ProxyListChatsRequest]) (*connect.Response[pb.ProxyListChatsResponse], error) {
	return connect.NewResponse(&pb.ProxyListChatsResponse{Chats: []*pb.AgentChat{proto.CloneOf(s.chat)}}), nil
}

func (s sealedAgentChatOrchestrator) ProxyListTrashedChats(context.Context, *connect.Request[pb.ProxyListTrashedChatsRequest]) (*connect.Response[pb.ProxyListTrashedChatsResponse], error) {
	return connect.NewResponse(&pb.ProxyListTrashedChatsResponse{Chats: []*pb.AgentChat{proto.CloneOf(s.chat)}}), nil
}

func TestOpensSealedAgentChat(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-fixture", KeyVersion: 1}
	plain := &pb.AgentChat{
		Id: "chat-1", SessionId: "sess-1", AgentSessionId: "agent-1", AgentName: "claude",
		CreatedAt:     timestamppb.New(time.Unix(1_700_000_000, 0).UTC()),
		Title:         "Sealed chat title",
		StartError:    "send plan failed: secret",
		ReclaimReason: "repair reclaimed: secret",
	}
	wire, err := envelope.Seal(plain, ref, sealedOpenIdentities["bossanova.v1.AgentChat"], chatFixtureSealer{key: key})
	if err != nil {
		t.Fatal(err)
	}
	if wire.Title != "" || wire.StartError != "" || wire.ReclaimReason != "" || wire.SealedBody == nil {
		t.Fatalf("wire chat not sealed: %v", wire)
	}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedAgentChatOrchestrator{chat: wire})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := NewRemote(server.URL, "token", nil)

	reads := map[string]func() ([]*pb.AgentChat, error){
		"list":         func() ([]*pb.AgentChat, error) { return client.ListChats(t.Context(), "sess-1") },
		"list trashed": func() ([]*pb.AgentChat, error) { return client.ListTrashedChats(t.Context(), "sess-1") },
	}
	for name, read := range reads {
		t.Run(name+" opens with the content key", func(t *testing.T) {
			var reader contentKeyReader = fixtureContentKey{key: key}
			client.sealed.keys.Store(&reader)
			chats, err := read()
			if err != nil || len(chats) != 1 {
				t.Fatalf("read = %v, %v", chats, err)
			}
			got := chats[0]
			if got.Title != plain.Title || got.StartError != plain.StartError || got.ReclaimReason != plain.ReclaimReason || got.SealedBody != nil {
				t.Fatalf("opened chat = %v", got)
			}
		})
		t.Run(name+" leaves an unopenable title empty", func(t *testing.T) {
			client.sealed.keys.Store(nil)
			chats, err := read()
			if err != nil || len(chats) != 1 {
				t.Fatalf("read = %v, %v", chats, err)
			}
			got := chats[0]
			if got.Title != "" || got.StartError != "" || got.ReclaimReason != "" {
				t.Fatalf("unopenable chat = %v, want empty body fields and no placeholder title", got)
			}
			if got.Id != "chat-1" || got.AgentSessionId != "agent-1" || got.AgentName != "claude" {
				t.Fatalf("unopenable chat lost its header: %v", got)
			}
		})
	}
}
