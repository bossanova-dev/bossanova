package apiversion

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

// SealedSessionBodiesChange gives older pins an empty body instead of ciphertext.
// The server cannot recover plaintext on behalf of clients without content keys.
type SealedSessionBodiesChange struct{}

func (SealedSessionBodiesChange) Version() Version { return V20261109 }
func (SealedSessionBodiesChange) TransformResponse(method string, msg any) {
	transformUnarySessionResponse(method, msg, func(s *pb.Session) *pb.Session {
		if s.GetSealedBody() == nil {
			return s
		}
		header := envelope.Header(s)
		header.SealedBody = nil
		return header
	})
}
