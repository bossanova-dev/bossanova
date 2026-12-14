package cloudrpc

import (
	"context"
	"errors"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const sealedTranscriptErrorMessage = "this transcript is end-to-end encrypted; verify this device in Security settings to read it"

var sealedOpenAs = map[protoreflect.FullName]protoreflect.MessageType{
	"bossanova.v1.ProxyGetChatTranscriptResponse": (&pb.GetChatTranscriptResponse{}).ProtoReflect().Type(),
	// bossd seals a repository's scripts as a Repo; bosso relays that body onto RepoSettings.
	"bossanova.v1.RepoSettings": (&pb.Repo{}).ProtoReflect().Type(),
}

var errSealedBodyUnopened = errors.New("sealed body could not be opened")

type sealedOpenerAdapter struct {
	ctx    context.Context
	opener sealedOpener
}

func (a sealedOpenerAdapter) Open(sealed *pb.SealedBody, aad []byte) ([]byte, error) {
	plain, ok := a.opener.openSealed(a.ctx, sealed, aad)
	if !ok {
		return nil, errSealedBodyUnopened
	}
	return plain, nil
}

func (s *sealedInterceptor) envelopeOpener(ctx context.Context) (sealedOpenerAdapter, bool) {
	if source := s.keys.Load(); source != nil {
		return sealedOpenerAdapter{ctx: ctx, opener: keyCacheOpener{reader: *source}}, true
	}
	if fallback := s.fallback.Load(); fallback != nil {
		return sealedOpenerAdapter{ctx: ctx, opener: *fallback}, true
	}
	return sealedOpenerAdapter{}, false
}

func (s *sealedInterceptor) tryOpenRoot(ctx context.Context, message protoreflect.Message, field protoreflect.FieldDescriptor, body *pb.SealedBody, fields []string, sealedAs protoreflect.MessageType) bool {
	if sealedAs != nil {
		return s.tryOpenRelay(ctx, message, sealedAs, fields)
	}
	return s.tryOpen(ctx, message, field, body, fields)
}

func (s *sealedInterceptor) tryOpenRelay(ctx context.Context, message protoreflect.Message, sealedAs protoreflect.MessageType, fields []string) bool {
	opener, ok := s.envelopeOpener(ctx)
	if !ok {
		return false
	}
	clone := proto.Clone(message.Interface())
	if err := envelope.OpenAs(clone, sealedAs, fields, opener); err != nil {
		return false
	}
	proto.Reset(message.Interface())
	proto.Merge(message.Interface(), clone)
	return true
}
