package cloudrpc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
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
