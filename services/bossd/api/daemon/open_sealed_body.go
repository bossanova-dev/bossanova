package server

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/notetag"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// SealedBodyKeys looks up a held content key version by its reference.
type SealedBodyKeys interface {
	Key(contentkey.KeyRef) ([]byte, bool)
}

type sealedBodySealer interface {
	OrganizationSealingKey(organizationID string) (key []byte, ref contentkey.KeyRef, legacy, ok bool)
}

type userSealedBodySealer interface {
	UserSealingKey() (key []byte, ref contentkey.KeyRef, legacy, ok bool)
}

const (
	sealBodyRotationPendingMessage = "Encryption key rotation is pending for this organization; an admin device needs to come online."
	sealBodyUserKeyPendingMessage  = "user encryption key is not ready on this device"
	sealBodyEnvelopeAADTag         = "bossanova.envelope.aad.v1"
)

type sealBodyRotationPendingError struct{}

func (sealBodyRotationPendingError) Error() string { return sealBodyRotationPendingMessage }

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

// SealBody seals an outbound command body with this daemon's active content key
// for the named organization (or the caller's user key when organization_id is
// empty and header_aad names a SEAL_SCOPE_USER message), for the operator's CLI
// and TUI. The caller gate limits it to the operator; the key never leaves bossd.
func (s *Server) SealBody(_ context.Context, req *connect.Request[pb.SealBodyRequest]) (*connect.Response[pb.SealBodyResponse], error) {
	key, ref, legacy, err := s.resolveSealBodyKey(req.Msg.GetOrganizationId(), req.Msg.GetHeaderAad())
	if err != nil {
		return nil, err
	}
	if legacy {
		return connect.NewResponse(&pb.SealBodyResponse{IsLegacy: true}), nil
	}
	defer clear(key)
	var sealed contentkey.Sealed
	if idempotencyKey := strings.TrimSpace(req.Msg.GetIdempotencyKey()); idempotencyKey != "" {
		sealed, err = contentkey.SealDeterministic(key, ref, req.Msg.GetHeaderAad(), req.Msg.GetPlaintext(), idempotencyKey)
	} else {
		sealed, err = contentkey.Seal(key, ref, req.Msg.GetHeaderAad(), req.Msg.GetPlaintext())
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to seal body"))
	}
	return connect.NewResponse(&pb.SealBodyResponse{
		Body: &pb.SealedBody{
			KeyRef: &pb.ContentKeyRef{
				ScopeKind:  pb.ContentKeyScope(ref.ScopeKind),
				ScopeId:    ref.ScopeID,
				KeyVersion: ref.Version,
			},
			Salt:       sealed.Salt,
			Ciphertext: sealed.Ciphertext,
		},
	}), nil
}

// HashOrganizationNoteTags normalizes organization note tags and returns their
// keyed hashes under the organization's v1 content key, for the operator's CLI
// and TUI. The caller gate limits it to the operator; the key never leaves
// bossd.
func (s *Server) HashOrganizationNoteTags(_ context.Context, req *connect.Request[pb.HashOrganizationNoteTagsRequest]) (*connect.Response[pb.HashOrganizationNoteTagsResponse], error) {
	orgID := req.Msg.GetOrganizationId()
	if orgID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("organization_id is required"))
	}
	key, ref, legacy, err := s.resolveSealBodyKey(orgID, nil)
	if err != nil {
		return nil, err
	}
	if legacy {
		return connect.NewResponse(&pb.HashOrganizationNoteTagsResponse{IsLegacy: true}), nil
	}
	defer clear(key)
	v1Key, ok := s.sealedBodyKeys.Key(contentkey.KeyRef{ScopeKind: ref.ScopeKind, ScopeID: ref.ScopeID, Version: 1})
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("organization v1 content key unavailable for tag hashing"))
	}
	defer clear(v1Key)
	var hashes []string
	if req.Msg.GetIsFilter() {
		hashes, err = notetag.HashFilter(v1Key, req.Msg.GetTags())
	} else {
		hashes, err = notetag.HashAll(v1Key, req.Msg.GetTags())
	}
	if err != nil {
		if errors.Is(err, notetag.ErrInvalidTag) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to hash organization note tags"))
	}
	return connect.NewResponse(&pb.HashOrganizationNoteTagsResponse{TagHashes: hashes}), nil
}

func (s *Server) resolveSealBodyKey(orgID string, headerAAD []byte) ([]byte, contentkey.KeyRef, bool, error) {
	if orgID == "" {
		if !headerAADIsUserScoped(headerAAD) {
			return nil, contentkey.KeyRef{}, false, connect.NewError(connect.CodeInvalidArgument, errors.New("organization_id is required"))
		}
		if s.sealedBodyKeys == nil {
			return nil, contentkey.KeyRef{}, false, connect.NewError(connect.CodeUnavailable, errors.New("content keys unavailable"))
		}
		sealer, ok := s.sealedBodyKeys.(userSealedBodySealer)
		if !ok {
			return nil, contentkey.KeyRef{}, false, connect.NewError(connect.CodeUnavailable, errors.New("content keys unavailable"))
		}
		key, ref, legacy, ready := sealer.UserSealingKey()
		if legacy {
			return nil, contentkey.KeyRef{}, true, nil
		}
		if !ready {
			return nil, contentkey.KeyRef{}, false, connect.NewError(connect.CodeFailedPrecondition, errors.New(sealBodyUserKeyPendingMessage))
		}
		return key, ref, false, nil
	}
	if s.sealedBodyKeys == nil {
		return nil, contentkey.KeyRef{}, false, connect.NewError(connect.CodeUnavailable, errors.New("content keys unavailable"))
	}
	sealer, ok := s.sealedBodyKeys.(sealedBodySealer)
	if !ok {
		return nil, contentkey.KeyRef{}, false, connect.NewError(connect.CodeUnavailable, errors.New("content keys unavailable"))
	}
	key, ref, legacy, ready := sealer.OrganizationSealingKey(orgID)
	if legacy {
		return nil, contentkey.KeyRef{}, true, nil
	}
	if !ready {
		return nil, contentkey.KeyRef{}, false, connect.NewError(connect.CodeFailedPrecondition, sealBodyRotationPendingError{})
	}
	return key, ref, false, nil
}

func headerAADIsUserScoped(aad []byte) bool {
	tag, rest, ok := readLenPrefixed(aad)
	if !ok || string(tag) != sealBodyEnvelopeAADTag {
		return false
	}
	name, _, ok := readLenPrefixed(rest)
	if !ok || len(name) == 0 {
		return false
	}
	mt, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName(name))
	if err != nil {
		return false
	}
	return envelope.ScopeOf(mt.Descriptor()) == pb.SealScope_SEAL_SCOPE_USER
}

func readLenPrefixed(b []byte) ([]byte, []byte, bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b[:4])
	b = b[4:]
	if uint64(n) > uint64(len(b)) {
		return nil, nil, false
	}
	return b[:n], b[n:], true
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
