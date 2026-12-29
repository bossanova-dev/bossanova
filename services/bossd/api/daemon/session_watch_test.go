package server

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

func TestWatchSessions_NamesWhatChangedAndEndsWithTheDaemon_Sessions_AC558201(t *testing.T) {
	changes := make(chan string)
	srv := New(Config{SessionChanges: func(context.Context) <-chan string { return changes }})
	_, handler := bossanovav1connect.NewDaemonServiceHandler(srv)
	web := httptest.NewServer(handler)
	defer web.Close()
	stream, err := bossanovav1connect.NewDaemonServiceClient(web.Client(), web.URL).WatchSessions(t.Context(), connect.NewRequest(&pb.WatchSessionsRequest{}))
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	defer func() { _ = stream.Close() }()
	if !stream.Receive() || len(stream.Msg().GetSessionIds()) != 0 {
		t.Fatalf("first response = %v, err %v; want one that names nothing", stream.Msg(), stream.Err())
	}

	for _, id := range []string{"s-2", "s-1", "s-2"} {
		changes <- id
	}
	if !stream.Receive() || !slices.Equal(stream.Msg().GetSessionIds(), []string{"s-1", "s-2"}) {
		t.Fatalf("changes = %v, err %v; want both sessions once, in one response", stream.Msg(), stream.Err())
	}

	if err := srv.Shutdown(t.Context()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if stream.Receive() || connect.CodeOf(stream.Err()) != connect.CodeUnavailable {
		t.Fatalf("after shutdown: err %v, want the stream to end as unavailable", stream.Err())
	}
}
