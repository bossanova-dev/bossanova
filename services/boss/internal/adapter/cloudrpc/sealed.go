package cloudrpc

import (
	"context"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const encryptedSessionTitle = "Encrypted session"

type contentKeyReader interface {
	Get(contentkey.KeyRef) ([]byte, bool)
}

// sealedOpener opens one sealed body for the identity-header AAD of the
// message that carried it, reporting false when it cannot.
type sealedOpener interface {
	openSealed(ctx context.Context, body *pb.SealedBody, aad []byte) ([]byte, bool)
}

// sealedInterceptor opens with the in-memory key cache when one is installed,
// and otherwise with the fallback opener (the local daemon in production).
type sealedInterceptor struct {
	keys     atomic.Pointer[contentKeyReader]
	fallback atomic.Pointer[sealedOpener]
}

type keyCacheOpener struct{ reader contentKeyReader }

func (k keyCacheOpener) openSealed(_ context.Context, body *pb.SealedBody, aad []byte) ([]byte, bool) {
	ref := body.GetKeyRef()
	scope := ref.GetScopeKind()
	if scope != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER && scope != pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION {
		return nil, false
	}
	sealed := contentkey.Sealed{Ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(scope), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()}, Salt: body.GetSalt(), Ciphertext: body.GetCiphertext()}
	key, ok := k.reader.Get(sealed.Ref)
	if !ok {
		return nil, false
	}
	defer clear(key)
	plain, err := contentkey.Open(key, sealed, aad)
	return plain, err == nil
}

func (s *sealedInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, request connect.AnyRequest) (connect.AnyResponse, error) {
		response, err := next(ctx, request)
		if err == nil && response != nil {
			if message, ok := response.Any().(proto.Message); ok {
				s.open(ctx, message)
			}
		}
		return response, err
	}
}
func (s *sealedInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		return &sealedClientConn{StreamingClientConn: next(ctx, spec), ctx: ctx, opener: s}
	}
}
func (*sealedInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

type sealedClientConn struct {
	connect.StreamingClientConn
	ctx    context.Context // the stream's own context bounds each opening it triggers
	opener *sealedInterceptor
}

func (c *sealedClientConn) Receive(value any) error {
	if err := c.StreamingClientConn.Receive(value); err != nil {
		return err
	}
	if message, ok := value.(proto.Message); ok {
		c.opener.open(c.ctx, message)
	}
	return nil
}
func (s *sealedInterceptor) open(ctx context.Context, message proto.Message) {
	m := message.ProtoReflect()
	if envelope.IsSealedRoot(m.Descriptor()) {
		s.openRoot(ctx, m)
	}
	walkRemoteChildren(m, func(child protoreflect.Message) { s.open(ctx, child.Interface()) })
}
func (s *sealedInterceptor) openRoot(ctx context.Context, message protoreflect.Message) {
	field := message.Descriptor().Fields().ByName(envelope.SealedBodyFieldName)
	if !message.Has(field) {
		return
	}
	body, ok := message.Get(field).Message().Interface().(*pb.SealedBody)
	if !ok {
		return
	}
	var fields []string
	switch message.Descriptor().FullName() {
	case "bossanova.v1.Session":
		fields = []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"}
	case "bossanova.v1.AgentChatMetadata":
		fields = []string{"id", "session_id", "agent_session_id", "created_at"}
	}
	clearRemoteBody(message)
	if fields != nil && s.tryOpen(ctx, message, field, body, fields) {
		return
	}
	if title := message.Descriptor().Fields().ByName("title"); title != nil && fields != nil {
		message.Set(title, protoreflect.ValueOfString(encryptedSessionTitle))
	}
}
func (s *sealedInterceptor) tryOpen(ctx context.Context, message protoreflect.Message, field protoreflect.FieldDescriptor, body *pb.SealedBody, fields []string) bool {
	var opener sealedOpener
	if source := s.keys.Load(); source != nil {
		opener = keyCacheOpener{reader: *source}
	} else if fallback := s.fallback.Load(); fallback != nil {
		opener = *fallback
	} else {
		return false
	}
	aad, err := envelope.HeaderAAD(message.Interface(), fields)
	if err != nil {
		return false
	}
	plain, ok := opener.openSealed(ctx, body, aad)
	if !ok {
		return false
	}
	opened := proto.Clone(message.Interface())
	if err := envelope.Merge(opened, plain); err != nil {
		return false
	}
	opened.ProtoReflect().Clear(field)
	proto.Reset(message.Interface())
	proto.Merge(message.Interface(), opened)
	return true
}
func clearRemoteBody(message protoreflect.Message) {
	if strings.HasPrefix(string(message.Descriptor().FullName()), "google.protobuf.") {
		return
	}
	message.SetUnknown(nil)
	fields := message.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		if field.Name() == envelope.SealedBodyFieldName {
			continue
		}
		if envelope.PartOf(field) != pb.SealPart_SEAL_PART_HEADER {
			message.Clear(field)
			continue
		}
	}
	walkRemoteChildren(message, clearRemoteBody)
}

func walkRemoteChildren(message protoreflect.Message, visit func(protoreflect.Message)) {
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Name() == envelope.SealedBodyFieldName {
			return true
		}
		switch {
		case field.IsMap():
			if field.MapValue().Kind() == protoreflect.MessageKind {
				value.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool { visit(v.Message()); return true })
			}
		case field.IsList():
			if field.Kind() == protoreflect.MessageKind {
				for i := 0; i < value.List().Len(); i++ {
					visit(value.List().Get(i).Message())
				}
			}
		case field.Kind() == protoreflect.MessageKind:
			visit(value.Message())
		}
		return true
	})
}
