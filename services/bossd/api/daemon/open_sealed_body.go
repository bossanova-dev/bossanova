package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SealedBodyKeys looks up a held content key version by its reference.
type SealedBodyKeys interface {
	Key(contentkey.KeyRef) ([]byte, bool)
}

// OpenSealedBody opens a body bosso relayed sealed, for the operator's CLI and
// TUI. The caller gate limits it to the operator; the key never leaves bossd.
func (s *Server) OpenSealedBody(_ context.Context, req *connect.Request[pb.OpenSealedBodyRequest]) (*connect.Response[pb.OpenSealedBodyResponse], error) {
	sealed, err := sealedFromProto(req.Msg.GetBody())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if s.sealedBodyKeys == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("content keys unavailable"))
	}
	key, ok := s.sealedBodyKeys.Key(sealed.Ref)
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no content key for this sealed body"))
	}
	defer clear(key)
	plaintext, err := contentkey.Open(key, sealed, req.Msg.GetHeaderAad())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("sealed body did not authenticate"))
	}
	return connect.NewResponse(&pb.OpenSealedBodyResponse{Plaintext: plaintext}), nil
}

func sealedFromProto(body *pb.SealedBody) (contentkey.Sealed, error) {
	ref := body.GetKeyRef()
	if ref == nil {
		return contentkey.Sealed{}, errors.New("sealed body requires a key reference")
	}
	switch ref.GetScopeKind() {
	case pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION:
	default:
		return contentkey.Sealed{}, errors.New("sealed body has an invalid key scope")
	}
	keyRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()}
	if !keyRef.Valid() {
		return contentkey.Sealed{}, errors.New("sealed body has an invalid key reference")
	}
	return contentkey.Sealed{Ref: keyRef, Salt: body.GetSalt(), Ciphertext: body.GetCiphertext()}, nil
}
