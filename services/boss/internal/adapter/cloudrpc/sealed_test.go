package cloudrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
)

type sealedSessionOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	session *pb.Session
}

func (s sealedSessionOrchestrator) ProxyListSessions(context.Context, *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error) {
	return connect.NewResponse(&pb.ProxyListSessionsResponse{Sessions: []*pb.Session{proto.CloneOf(s.session)}}), nil
}
func (s sealedSessionOrchestrator) ProxyGetSession(context.Context, *connect.Request[pb.ProxyGetSessionRequest]) (*connect.Response[pb.ProxyGetSessionResponse], error) {
	return connect.NewResponse(&pb.ProxyGetSessionResponse{Session: proto.CloneOf(s.session)}), nil
}

type sealedSessionFixture struct {
	Key, Session []byte
	Title, Plan  string
}

// serveSealedSession serves the Go-sealed session fixture from list and get.
func serveSealedSession(t *testing.T) (sealedSessionFixture, *pb.Session, string) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../lib/bossalib/kit/envelope/testdata/sealed-session.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture sealedSessionFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	session := new(pb.Session)
	if err := proto.Unmarshal(fixture.Session, session); err != nil {
		t.Fatal(err)
	}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedSessionOrchestrator{session: session})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return fixture, session, server.URL
}

func TestRemoteOpensSealedSessions(t *testing.T) {
	fixture, session, url := serveSealedSession(t)
	client := NewRemote(url, "token", nil)
	var reader contentKeyReader = fixtureContentKey{key: fixture.Key}
	client.sealed.keys.Store(&reader)
	sessions, err := client.ListSessions(context.Background(), &pb.ListSessionsRequest{}, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Title != fixture.Title || sessions[0].Plan != fixture.Plan {
		t.Fatalf("opened list = %v", sessions)
	}
	got, err := client.GetSession(context.Background(), session.Id, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != fixture.Title {
		t.Fatalf("opened get = %v", got)
	}
	client.sealed.keys.Store(nil)
	got, err = client.GetSession(context.Background(), session.Id, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Encrypted session" || got.Plan != "" {
		t.Fatalf("unopenable session = %v", got)
	}
}

type fixtureContentKey struct{ key []byte }

func (f fixtureContentKey) Get(ref contentkey.KeyRef) ([]byte, bool) {
	return bytes.Clone(f.key), ref.ScopeID == "org-fixture"
}
