package apiversion

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
)

func TestSealedSessionBodiesTransform(t *testing.T) {
	method := bossanovav1connect.OrchestratorServiceProxyGetSessionProcedure
	for _, version := range []Version{V20261108, DefaultRegistry().Current()} {
		original := &pb.Session{Id: "session", Title: "stray", Plan: "stray", SealedBody: &pb.SealedBody{Ciphertext: []byte("ciphertext")}}
		response := &pb.ProxyGetSessionResponse{Session: original}
		ProductionChanges().Apply(method, response, version)
		if version == DefaultRegistry().Current() {
			if !proto.Equal(response.Session, original) {
				t.Fatal("current response changed")
			}
		} else if response.Session.Title != "" || response.Session.Plan != "" || response.Session.SealedBody != nil || response.Session.Id != "session" {
			t.Fatal("old pin did not receive empty legacy body")
		}
		if original.Title != "stray" || original.SealedBody == nil {
			t.Fatal("transform mutated shared source")
		}
	}
	legacy := &pb.ProxyGetSessionResponse{Session: &pb.Session{Title: "legacy"}}
	SealedSessionBodiesChange{}.TransformResponse(method, legacy)
	if legacy.Session.Title != "legacy" {
		t.Fatal("legacy session changed")
	}
	sealed := &pb.ProxyGetSessionResponse{Session: &pb.Session{SealedBody: &pb.SealedBody{}}}
	SealedSessionBodiesChange{}.TransformResponse("unrelated", sealed)
	if sealed.Session.SealedBody == nil {
		t.Fatal("unrelated method changed")
	}
	SealedSessionBodiesChange{}.TransformResponse(method, &pb.ProxyListSessionsResponse{})
}
