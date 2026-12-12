package upstream

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

func TestPrivateModeFieldsAreBodyMarked(t *testing.T) {
	session := &pb.Session{}
	populateMessageFields(session.ProtoReflect())
	session.Id = "sess-private"
	session.RepoId = "repo-private"
	session.CloudControl = pb.CloudControl_CLOUD_CONTROL_FULL
	session.SealedBody = nil

	chat := &pb.AgentChatMetadata{}
	populateMessageFields(chat.ProtoReflect())
	chat.Id = "chat-private"
	chat.SessionId = "sess-private"
	chat.SealedBody = nil

	broadcast := &pb.BroadcastEgress{}
	populateMessageFields(broadcast.ProtoReflect())
	broadcast.BroadcastId = "bcast-private"
	broadcast.OriginChatId = "chat-private"

	client := newTestClient(StreamStores{})
	client.cloudControl = switchOffPolicy(fixedCloudControl("private"))
	client.targetObjects = &targetFixture{
		objects: map[targetKey]CommandTargetObject{
			{"repo", "repo-private"}:    {RepoID: "repo-private"},
			{"session", "sess-private"}: {RepoID: "repo-private"},
			{"chat", "chat-private"}:    {RepoID: "repo-private"},
		},
	}

	for _, tc := range []struct {
		name string
		msg  proto.Message
	}{
		{"Session", session},
		{"AgentChatMetadata", chat},
		{"BroadcastEgress", broadcast},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desc := tc.msg.ProtoReflect().Descriptor()
			if !envelope.IsSealedRoot(desc) {
				t.Fatalf("%s is not recognized as a sealed root", desc.FullName())
			}

			before := tc.msg.ProtoReflect()
			afterMsg := proto.Clone(tc.msg)
			if !client.newCloudRedactor().redactContent(context.Background(), afterMsg) {
				t.Fatalf("redactContent did not handle %s", desc.FullName())
			}
			after := afterMsg.ProtoReflect()

			var blanked []string
			fields := desc.Fields()
			for i := 0; i < fields.Len(); i++ {
				fd := fields.Get(i)
				if !before.Has(fd) || after.Has(fd) {
					continue
				}
				blanked = append(blanked, string(fd.Name()))
				if !envelope.HasExplicitMark(fd) {
					t.Errorf("%s.%s is blanked in private mode but has no explicit (bossanova.v1.seal) mark", desc.FullName(), fd.Name())
					continue
				}
				if got := envelope.PartOf(fd); got != pb.SealPart_SEAL_PART_BODY {
					t.Errorf("%s.%s is blanked in private mode but marked %v, want SEAL_PART_BODY", desc.FullName(), fd.Name(), got)
				}
			}
			if len(blanked) == 0 {
				t.Fatalf("redactContent blanked zero fields on %s in private mode", desc.FullName())
			}
			t.Logf("%s: verified %d private-mode blanked field(s) are body-marked: %v", desc.FullName(), len(blanked), blanked)
		})
	}
}

func TestProofURLsWithFragmentAreBodyMarked(t *testing.T) {
	const page = "https://review.example.test/review/owner/repo/42?head=abc"
	const withKey = page + "#k=secret-page-key"

	orig := &pb.Session{
		Id:         "sess-proof",
		RepoId:     "repo-proof",
		PrProofUrl: withKey,
		Attention: &pb.SessionAttention{
			Kind:     pb.AttentionKind_ATTENTION_KIND_REVIEW,
			ProofUrl: withKey,
		},
		VerifyPark: &pb.SessionAttention{
			Kind:     pb.AttentionKind_ATTENTION_KIND_REVIEW,
			ProofUrl: withKey,
		},
	}

	hdr, body, err := envelope.Split(orig)
	if err != nil {
		t.Fatalf("envelope.Split(Session): %v", err)
	}
	if hdr.GetPrProofUrl() != "" {
		t.Fatalf("PrProofUrl leaked into header: %q", hdr.GetPrProofUrl())
	}
	if hdr.GetAttention().GetProofUrl() != "" {
		t.Fatalf("Attention.ProofUrl leaked into header: %q", hdr.GetAttention().GetProofUrl())
	}
	if hdr.GetVerifyPark().GetProofUrl() != "" {
		t.Fatalf("VerifyPark.ProofUrl leaked into header: %q", hdr.GetVerifyPark().GetProofUrl())
	}
	if err := envelope.Merge(hdr, body); err != nil {
		t.Fatalf("envelope.Merge(Session): %v", err)
	}
	if !proto.Equal(orig, hdr) {
		t.Fatalf("proof URL Split/Merge round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
	}
}

func populateMessageFields(msg protoreflect.Message) {
	fields := msg.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if oneof := fd.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() && msg.WhichOneof(oneof) != nil {
			continue
		}
		if fd.IsMap() {
			m := msg.Mutable(fd).Map()
			key := nonZeroScalar(fd.MapKey()).MapKey()
			if fd.MapValue().Kind() == protoreflect.MessageKind {
				m.Set(key, m.NewValue())
			} else {
				m.Set(key, nonZeroScalar(fd.MapValue()))
			}
			continue
		}
		if fd.IsList() {
			list := msg.Mutable(fd).List()
			if fd.Kind() == protoreflect.MessageKind {
				list.Append(list.NewElement())
			} else {
				list.Append(nonZeroScalar(fd))
			}
			continue
		}
		if fd.Kind() == protoreflect.MessageKind {
			msg.Mutable(fd)
			continue
		}
		msg.Set(fd, nonZeroScalar(fd))
	}
}

func nonZeroScalar(fd protoreflect.FieldDescriptor) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(1)
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(1)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(1)
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(1)
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(1)
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(1)
	case protoreflect.StringKind:
		return protoreflect.ValueOfString("probe")
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte("probe"))
	case protoreflect.EnumKind:
		values := fd.Enum().Values()
		for i := 0; i < values.Len(); i++ {
			if n := values.Get(i).Number(); n != 0 {
				return protoreflect.ValueOfEnum(n)
			}
		}
		return protoreflect.ValueOfEnum(1)
	default:
		return protoreflect.ValueOfString("probe")
	}
}
