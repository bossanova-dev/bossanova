package envelope_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

func sampleSession() *pb.Session {
	created := timestamppb.New(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	updated := timestamppb.New(time.Date(2026, 11, 29, 10, 5, 0, 0, time.UTC))
	snoozedUntil := timestamppb.New(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))

	return &pb.Session{
		Id:               "sess-1",
		RepoId:           "repo-1",
		OrganizationId:   "org-1",
		OwnerUserId:      "user-1",
		State:            pb.SessionState_SESSION_STATE_IMPLEMENTING_PLAN,
		AgentSessionId:   proto.String("chat-1"),
		PrNumber:         proto.Int32(42),
		LastCheckState:   pb.ChecksOverall_CHECKS_OVERALL_PASSED,
		CreatedAt:        created,
		UpdatedAt:        updated,
		DisplayStatus:    pb.DisplayStatus_DISPLAY_STATUS_PASSING,
		DisplayLabel:     "working",
		DaemonId:         "daemon-1",
		ChatCount:        proto.Int32(2),
		WorkingChatCount: proto.Int32(1),
		TrackerRank: &pb.TrackerRank{
			Tier:                 1,
			TierSource:           "BOS-2869",
			DeadlineOn:           proto.String("2026-12-01"),
			DeadlineSource:       "project SecretLaunch",
			IsScheduled:          true,
			UnblockedTicketCount: 3,
			RankedAt:             created,
		},
		Attention: &pb.SessionAttention{
			Kind:          pb.AttentionKind_ATTENTION_KIND_REVIEW,
			Sentence:      "Review PR #42",
			Since:         created,
			ProgressLabel: "ready",
			ParkCodes:     []string{"human-review:security"},
		},
		CallerSnooze: &pb.SessionSnooze{
			SnoozedAt: created,
			ExpiresAt: snoozedUntil,
		},
		PrHeadProofConfidence: &pb.ProofConfidence{
			HeadSha:   "deadbeef",
			Level:     pb.ConfidenceLevel_CONFIDENCE_LEVEL_HIGH,
			LoweredBy: []string{"none"},
			Asks:      []string{"security"},
		},

		Title:            "Implement sealed envelope",
		Plan:             "Step 1: mark fields. Step 2: add envelope helper.",
		WorktreePath:     "/Users/alice/worktrees/secret-branch",
		BranchName:       "feat/secret-envelope",
		BaseBranch:       "main",
		PrUrl:            proto.String("https://github.com/org/private/pull/42"),
		BlockedReason:    proto.String("waiting on secret review"),
		OwnerDisplayName: "Alice Example",
		ServeError:       "port 3000 already bound",
		ServiceLinks: []*pb.ServiceLink{
			{Name: "web", Url: "https://preview.internal/web"},
			{Name: "api", Url: "https://preview.internal/api"},
		},
		Labels: []*pb.SessionLabel{
			{Id: "lbl-1", Name: "security", Color: "#ff0000"},
		},
		PrProofPageProblem: &pb.ProofPageProblem{
			Reason: "upload-failed",
			Detail: "bucket timeout",
		},
		PolicyRef: "origin/main",
	}
}

func sealedFieldOpts(part pb.SealPart) *descriptorpb.FieldOptions {
	opts := &descriptorpb.FieldOptions{}
	proto.SetExtension(opts, pb.E_Seal, part)
	return opts
}

func buildDynamicFile(t *testing.T, fdp *descriptorpb.FileDescriptorProto) protoreflect.FileDescriptor {
	t.Helper()
	files := &protoregistry.Files{}
	if err := files.RegisterFile(pb.File_bossanova_v1_seal_proto); err != nil {
		t.Fatalf("register seal.proto: %v", err)
	}
	fd, err := protodesc.NewFile(fdp, files)
	if err != nil {
		t.Fatalf("protodesc.NewFile: %v", err)
	}
	return fd
}

func TestSplitMergeRoundTrip(t *testing.T) {
	t.Run("Session", func(t *testing.T) {
		orig := sampleSession()
		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(Session): %v", err)
		}
		if len(body) == 0 {
			t.Fatal("expected non-empty body encoding for Session with body fields")
		}

		if hdr.Title != "" || hdr.Plan != "" || hdr.WorktreePath != "" || hdr.BranchName != "" ||
			hdr.BaseBranch != "" || hdr.PrUrl != nil || hdr.BlockedReason != nil ||
			hdr.OwnerDisplayName != "" || hdr.ServeError != "" || len(hdr.ServiceLinks) != 0 ||
			len(hdr.Labels) != 0 || hdr.PrProofPageProblem != nil || hdr.PolicyRef != "" ||
			hdr.GetAttention().GetSentence() != "" || hdr.GetTrackerRank().GetTierSource() != "" ||
			hdr.GetTrackerRank().GetDeadlineSource() != "" {
			t.Fatalf("body fields leaked into header: %+v", hdr)
		}

		wantAttention := proto.CloneOf(orig.Attention)
		wantAttention.Sentence = ""
		wantRank := proto.CloneOf(orig.TrackerRank)
		wantRank.TierSource = ""
		wantRank.DeadlineSource = ""
		if hdr.Id != orig.Id || hdr.RepoId != orig.RepoId || hdr.OrganizationId != orig.OrganizationId ||
			hdr.OwnerUserId != orig.OwnerUserId || hdr.State != orig.State ||
			hdr.GetPrNumber() != orig.GetPrNumber() || !proto.Equal(hdr.Attention, wantAttention) ||
			!proto.Equal(hdr.TrackerRank, wantRank) ||
			!proto.Equal(hdr.CallerSnooze, orig.CallerSnooze) ||
			!proto.Equal(hdr.PrHeadProofConfidence, orig.PrHeadProofConfidence) {
			t.Fatalf("header fields were altered: got %+v", hdr)
		}

		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge(Session): %v", err)
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}
	})

	t.Run("SessionAttentionSentenceSealedInBody", func(t *testing.T) {
		orig := &pb.Session{
			Id:             "sess-attn",
			OrganizationId: "org-1",
			Attention: &pb.SessionAttention{
				Kind:     pb.AttentionKind_ATTENTION_KIND_QUESTION,
				Sentence: `Agent asked: "Should I rotate the production token?"`,
			},
			VerifyPark: &pb.SessionAttention{
				Kind:     pb.AttentionKind_ATTENTION_KIND_FIX,
				Sentence: "Blocked on secret customer migration",
			},
		}
		hdrOnly := envelope.Header(orig)
		if hdrOnly.GetAttention().GetSentence() != "" || hdrOnly.GetVerifyPark().GetSentence() != "" {
			t.Fatalf("Header leaked SessionAttention.sentence: attention=%q verify_park=%q",
				hdrOnly.GetAttention().GetSentence(), hdrOnly.GetVerifyPark().GetSentence())
		}
		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(Session): %v", err)
		}
		if hdr.GetAttention().GetSentence() != "" || hdr.GetVerifyPark().GetSentence() != "" {
			t.Fatalf("Split leaked SessionAttention.sentence into header")
		}
		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge(Session): %v", err)
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("SessionAttention.sentence round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}
	})

	t.Run("TrackerRankSourcesSealedInBody", func(t *testing.T) {
		orig := &pb.Session{
			Id:             "sess-rank",
			OrganizationId: "org-1",
			TrackerRank: &pb.TrackerRank{
				Tier:           1,
				TierSource:     "blocks project SecretLaunch",
				DeadlineOn:     proto.String("2026-12-01"),
				DeadlineSource: "project SecretLaunch",
			},
		}
		if hdrRank := envelope.Header(orig).GetTrackerRank(); hdrRank.GetTierSource() != "" || hdrRank.GetDeadlineSource() != "" {
			t.Fatalf("Header leaked TrackerRank sources: tier=%q deadline=%q", hdrRank.GetTierSource(), hdrRank.GetDeadlineSource())
		}
		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(Session): %v", err)
		}
		if hdr.GetTrackerRank().GetTierSource() != "" || hdr.GetTrackerRank().GetDeadlineSource() != "" {
			t.Fatalf("Split leaked TrackerRank sources: tier=%q deadline=%q", hdr.GetTrackerRank().GetTierSource(), hdr.GetTrackerRank().GetDeadlineSource())
		}
		if hdr.GetTrackerRank().GetTier() != 1 || hdr.GetTrackerRank().GetDeadlineOn() != "2026-12-01" {
			t.Fatalf("Split dropped TrackerRank header fields: %+v", hdr.GetTrackerRank())
		}
		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge(Session): %v", err)
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("TrackerRank sources round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}
	})

	t.Run("NestedHeaderMessage_ChatDelta", func(t *testing.T) {
		ts := timestamppb.New(time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC))
		orig := &pb.ChatDelta{
			Kind: pb.ChatDelta_KIND_UPDATED,
			Chat: &pb.AgentChatMetadata{
				Id:                 "chat-meta-1",
				SessionId:          "sess-1",
				AgentSessionId:     "agent-sess-1",
				Title:              "Private chat title",
				DaemonId:           "daemon-1",
				CreatedAt:          ts,
				UpdatedAt:          ts,
				LastMessagePreview: "Top secret preview text",
				AgentName:          "claude",
				Role:               pb.ChatRole_CHAT_ROLE_OPERATOR,
			},
		}

		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(ChatDelta): %v", err)
		}
		if hdr.Chat == nil {
			t.Fatal("expected Chat header submessage to remain present")
		}
		if hdr.Chat.Title != "" || hdr.Chat.LastMessagePreview != "" {
			t.Fatalf("inner body fields leaked into ChatDelta header: %+v", hdr.Chat)
		}
		if hdr.Chat.Id != "chat-meta-1" || hdr.Chat.SessionId != "sess-1" || hdr.Chat.AgentName != "claude" {
			t.Fatalf("inner header fields lost: %+v", hdr.Chat)
		}

		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge(ChatDelta): %v", err)
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("ChatDelta round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}
	})

	t.Run("RepeatedHeaderMessage_SyncedAgentAccount", func(t *testing.T) {
		ts := timestamppb.New(time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC))
		orig := &pb.SyncedAgentAccount{
			Id:                  "acct-1",
			Provider:            "claude",
			Label:               "Personal Pro",
			DesiredStatus:       "active",
			Priority:            1,
			SyncScope:           "user",
			Version:             4,
			IdentityKind:        "email",
			IsIdentityConfident: true,
			Members: []*pb.SyncedAgentAccountMember{
				{
					DaemonId:            "daemon-a",
					LocalAgentAccountId: "local-1",
					ReportedLabel:       "",
					ReportedStatus:      "ok",
					ReportedAt:          ts,
					IsSelected:          true,
				},
				{
					DaemonId:            "daemon-b",
					LocalAgentAccountId: "local-2",
					ReportedLabel:       "Work laptop secret label",
					ReportedStatus:      "ok",
					ReportedAt:          ts,
				},
			},
		}

		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(SyncedAgentAccount): %v", err)
		}
		if hdr.Label != "" {
			t.Fatalf("account label leaked into header: %q", hdr.Label)
		}
		if len(hdr.Members) != 2 {
			t.Fatalf("expected 2 members on header, got %d", len(hdr.Members))
		}
		if hdr.Members[1].ReportedLabel != "" {
			t.Fatalf("member reported_label leaked into header: %q", hdr.Members[1].ReportedLabel)
		}
		if hdr.Members[0].DaemonId != "daemon-a" || hdr.Members[1].DaemonId != "daemon-b" {
			t.Fatalf("member header fields lost: %+v", hdr.Members)
		}

		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge(SyncedAgentAccount): %v", err)
		}
		if len(hdr.Members) != 2 {
			t.Fatalf("expected 2 members after Merge (no duplication), got %d", len(hdr.Members))
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("SyncedAgentAccount round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}
	})

	t.Run("DeterministicEncoding", func(t *testing.T) {
		fd := buildDynamicFile(t, &descriptorpb.FileDescriptorProto{
			Name:       proto.String("test/determinism.proto"),
			Package:    proto.String("test.v1"),
			Syntax:     proto.String("proto3"),
			Dependency: []string{"bossanova/v1/seal.proto"},
			MessageType: []*descriptorpb.DescriptorProto{
				{
					Name: proto.String("MapHolder"),
					Field: []*descriptorpb.FieldDescriptorProto{
						{
							Name:     proto.String("id"),
							Number:   proto.Int32(1),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName: proto.String("id"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
						},
						{
							Name:     proto.String("attrs"),
							Number:   proto.Int32(2),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
							TypeName: proto.String(".test.v1.MapHolder.AttrsEntry"),
							JsonName: proto.String("attrs"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_BODY),
						},
					},
					NestedType: []*descriptorpb.DescriptorProto{
						{
							Name:    proto.String("AttrsEntry"),
							Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
							Field: []*descriptorpb.FieldDescriptorProto{
								{
									Name:     proto.String("key"),
									Number:   proto.Int32(1),
									Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
									Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
									JsonName: proto.String("key"),
								},
								{
									Name:     proto.String("value"),
									Number:   proto.Int32(2),
									Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
									Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
									JsonName: proto.String("value"),
								},
							},
						},
					},
				},
			},
		})
		md := fd.Messages().ByName("MapHolder")
		msg := dynamicpb.NewMessage(md)
		msg.Set(md.Fields().ByName("id"), protoreflect.ValueOfString("h-1"))
		m := msg.Mutable(md.Fields().ByName("attrs")).Map()
		for _, kv := range [][2]string{
			{"z", "last"},
			{"a", "first"},
			{"m", "middle"},
			{"b", "second"},
			{"k", "kappa"},
		} {
			m.Set(protoreflect.ValueOfString(kv[0]).MapKey(), protoreflect.ValueOfString(kv[1]))
		}

		_, first, err := envelope.Split(msg)
		if err != nil {
			t.Fatalf("Split(MapHolder): %v", err)
		}
		for i := 0; i < 20; i++ {
			_, next, err := envelope.Split(msg)
			if err != nil {
				t.Fatalf("Split iteration %d: %v", i, err)
			}
			if !bytes.Equal(first, next) {
				t.Fatalf("Split is non-deterministic on iteration %d", i)
			}
		}

		sess := sampleSession()
		_, sessFirst, err := envelope.Split(sess)
		if err != nil {
			t.Fatalf("Split(Session): %v", err)
		}
		for i := 0; i < 10; i++ {
			_, next, err := envelope.Split(sess)
			if err != nil {
				t.Fatalf("Split(Session) iteration %d: %v", i, err)
			}
			if !bytes.Equal(sessFirst, next) {
				t.Fatalf("Split(Session) is non-deterministic on iteration %d", i)
			}
		}
	})

	t.Run("UnmarkedFieldTravelsInBody", func(t *testing.T) {
		fd := buildDynamicFile(t, &descriptorpb.FileDescriptorProto{
			Name:       proto.String("test/unmarked.proto"),
			Package:    proto.String("test.v1"),
			Syntax:     proto.String("proto3"),
			Dependency: []string{"bossanova/v1/seal.proto"},
			MessageType: []*descriptorpb.DescriptorProto{
				{
					Name: proto.String("Record"),
					Field: []*descriptorpb.FieldDescriptorProto{
						{
							Name:     proto.String("id"),
							Number:   proto.Int32(1),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName: proto.String("id"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
						},
						{
							Name:     proto.String("secret_body"),
							Number:   proto.Int32(2),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName: proto.String("secretBody"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_BODY),
						},
						{
							Name:     proto.String("unmarked_new_field"),
							Number:   proto.Int32(3),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName: proto.String("unmarkedNewField"),
						},
					},
				},
			},
		})
		md := fd.Messages().ByName("Record")
		idField := md.Fields().ByName("id")
		bodyField := md.Fields().ByName("secret_body")
		unmarkedField := md.Fields().ByName("unmarked_new_field")

		if got := envelope.PartOf(unmarkedField); got != pb.SealPart_SEAL_PART_BODY {
			t.Fatalf("PartOf(unmarked) = %v, want SEAL_PART_BODY", got)
		}
		if envelope.HasExplicitMark(unmarkedField) {
			t.Fatal("HasExplicitMark(unmarked) = true, want false")
		}

		orig := dynamicpb.NewMessage(md)
		orig.Set(idField, protoreflect.ValueOfString("rec-1"))
		orig.Set(bodyField, protoreflect.ValueOfString("explicit-body"))
		orig.Set(unmarkedField, protoreflect.ValueOfString("default-sealed-value"))

		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(Record): %v", err)
		}
		if hdr.Get(idField).String() != "rec-1" {
			t.Fatalf("header id = %q, want rec-1", hdr.Get(idField).String())
		}
		if hdr.Has(bodyField) {
			t.Fatal("explicit body field remained on header")
		}
		if hdr.Has(unmarkedField) {
			t.Fatal("unmarked field leaked onto header; must fail closed into body")
		}

		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge(Record): %v", err)
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("unmarked round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}
	})
}

func TestHeaderClearsBodyFields(t *testing.T) {
	if got := envelope.Header((*pb.Session)(nil)); got != nil {
		t.Fatalf("Header(nil) = %v, want nil", got)
	}

	orig := &pb.ChatDelta{
		Kind: pb.ChatDelta_KIND_CREATED,
		Chat: &pb.AgentChatMetadata{
			Id:                 "chat-1",
			SessionId:          "sess-1",
			Title:              "Secret chat title",
			LastMessagePreview: "Secret preview",
		},
		SealedBody: &pb.SealedBody{
			KeyRef: &pb.ContentKeyRef{
				ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
				ScopeId:    "org-1",
				KeyVersion: 2,
			},
			Salt:       []byte("salt-bytes"),
			Ciphertext: []byte("cipher-bytes"),
		},
	}

	hdr := envelope.Header(orig)
	if hdr.Chat.Title != "" || hdr.Chat.LastMessagePreview != "" {
		t.Fatalf("Header did not clear nested body fields: %+v", hdr.Chat)
	}
	if hdr.Chat.Id != "chat-1" || !proto.Equal(hdr.SealedBody, orig.SealedBody) {
		t.Fatalf("Header altered header or sealed_body: %+v", hdr)
	}
	if orig.Chat.Title != "Secret chat title" {
		t.Fatal("Header mutated original message")
	}
}

func TestMergeIgnoresTamperedHeaderFieldsInBody(t *testing.T) {
	hdr := &pb.Session{
		Id:             "sess-real",
		OrganizationId: "org-real",
		RepoId:         "repo-real",
		State:          pb.SessionState_SESSION_STATE_IMPLEMENTING_PLAN,
	}
	tamperedBody, err := proto.Marshal(&pb.Session{
		Id:             "sess-evil",
		OrganizationId: "org-evil",
		State:          pb.SessionState_SESSION_STATE_CLOSED,
		Title:          "Legit decrypted title",
	})
	if err != nil {
		t.Fatalf("marshal tampered body: %v", err)
	}

	if err := envelope.Merge(hdr, tamperedBody); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if hdr.Id != "sess-real" || hdr.OrganizationId != "org-real" || hdr.State != pb.SessionState_SESSION_STATE_IMPLEMENTING_PLAN {
		t.Fatalf("tampered body overwrote plaintext header fields: %+v", hdr)
	}
	if hdr.Title != "Legit decrypted title" {
		t.Fatalf("body field was not merged: got %q", hdr.Title)
	}
}

func TestMergeRejectsRepeatedLengthMismatch(t *testing.T) {
	acct := &pb.SyncedAgentAccount{
		Id: "acct-1",
		Members: []*pb.SyncedAgentAccountMember{
			{DaemonId: "daemon-a", ReportedLabel: "label-a"},
			{DaemonId: "daemon-b", ReportedLabel: "label-b"},
		},
	}
	hdr, body, err := envelope.Split(acct)
	if err != nil {
		t.Fatalf("Split: %v", err)
	}

	hdr.Members = hdr.Members[:1]
	err = envelope.Merge(hdr, body)
	if err == nil {
		t.Fatal("expected error for repeated header length mismatch, got nil")
	}
	if !strings.Contains(err.Error(), "length mismatch") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMergeRejectsMissingSingularHeaderSubmessage(t *testing.T) {
	t.Run("AbsentSingularHeaderSubmessageNotMaterialized", func(t *testing.T) {
		hdr := &pb.Session{
			Id:             "sess-1",
			OrganizationId: "org-1",
		}
		tamperedBody, err := proto.Marshal(&pb.Session{
			TrackerRank: &pb.TrackerRank{Tier: 1},
		})
		if err != nil {
			t.Fatalf("marshal tampered body: %v", err)
		}

		err = envelope.Merge(hdr, tamperedBody)
		if err == nil {
			t.Fatal("expected error for missing singular header submessage, got nil")
		}
		if !strings.Contains(err.Error(), "missing from header") {
			t.Fatalf("unexpected error: %v", err)
		}
		if hdr.TrackerRank != nil {
			t.Fatalf("Merge materialized absent TrackerRank header submessage: %+v", hdr.TrackerRank)
		}
	})

	t.Run("StrippedNestedHeaderSubmessageRejected", func(t *testing.T) {
		orig := &pb.ChatDelta{
			Kind: pb.ChatDelta_KIND_UPDATED,
			Chat: &pb.AgentChatMetadata{
				Id:    "chat-1",
				Title: "secret title",
			},
		}
		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split: %v", err)
		}
		hdr.Chat = nil

		err = envelope.Merge(hdr, body)
		if err == nil {
			t.Fatal("expected error when header submessage is stripped, got nil")
		}
		if !strings.Contains(err.Error(), "missing from header") {
			t.Fatalf("unexpected error: %v", err)
		}
		if hdr.Chat != nil {
			t.Fatalf("Merge materialized stripped Chat header submessage: %+v", hdr.Chat)
		}
	})

	t.Run("HeaderOneofArmNotOverwritten", func(t *testing.T) {
		fd := buildDynamicFile(t, &descriptorpb.FileDescriptorProto{
			Name:       proto.String("test/oneof_header.proto"),
			Package:    proto.String("test.oneof"),
			Syntax:     proto.String("proto3"),
			Dependency: []string{"bossanova/v1/seal.proto"},
			MessageType: []*descriptorpb.DescriptorProto{
				{
					Name: proto.String("Holder"),
					OneofDecl: []*descriptorpb.OneofDescriptorProto{
						{Name: proto.String("choice")},
					},
					Field: []*descriptorpb.FieldDescriptorProto{
						{
							Name:       proto.String("arm_a"),
							Number:     proto.Int32(1),
							Label:      descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:       descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName:   proto.String("armA"),
							OneofIndex: proto.Int32(0),
							Options:    sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
						},
						{
							Name:       proto.String("arm_b"),
							Number:     proto.Int32(2),
							Label:      descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:       descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
							TypeName:   proto.String(".test.oneof.Detail"),
							JsonName:   proto.String("armB"),
							OneofIndex: proto.Int32(0),
							Options:    sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
						},
					},
				},
				{
					Name: proto.String("Detail"),
					Field: []*descriptorpb.FieldDescriptorProto{
						{
							Name:     proto.String("tag"),
							Number:   proto.Int32(1),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName: proto.String("tag"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
						},
						{
							Name:     proto.String("secret"),
							Number:   proto.Int32(2),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName: proto.String("secret"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_BODY),
						},
					},
				},
			},
		})
		holderDesc := fd.Messages().ByName("Holder")
		detailDesc := fd.Messages().ByName("Detail")
		armA := holderDesc.Fields().ByName("arm_a")
		armB := holderDesc.Fields().ByName("arm_b")
		tagField := detailDesc.Fields().ByName("tag")
		secretField := detailDesc.Fields().ByName("secret")

		dst := dynamicpb.NewMessage(holderDesc)
		dst.Set(armA, protoreflect.ValueOfString("keep-me"))

		tampered := dynamicpb.NewMessage(holderDesc)
		detail := dynamicpb.NewMessage(detailDesc)
		detail.Set(secretField, protoreflect.ValueOfString("injected"))
		tampered.Set(armB, protoreflect.ValueOfMessage(detail))
		body, err := proto.Marshal(tampered)
		if err != nil {
			t.Fatalf("marshal tampered oneof body: %v", err)
		}

		err = envelope.Merge(dst, body)
		if err == nil {
			t.Fatal("expected error when body carries inactive header oneof arm, got nil")
		}
		if !strings.Contains(err.Error(), "missing from header") {
			t.Fatalf("unexpected error: %v", err)
		}
		if !dst.Has(armA) || dst.Get(armA).String() != "keep-me" || dst.Has(armB) {
			t.Fatalf("active header oneof arm was overwritten: arm_a=%v (%q) arm_b=%v", dst.Has(armA), dst.Get(armA).String(), dst.Has(armB))
		}

		orig := dynamicpb.NewMessage(holderDesc)
		origDetail := dynamicpb.NewMessage(detailDesc)
		origDetail.Set(tagField, protoreflect.ValueOfString("hdr-tag"))
		origDetail.Set(secretField, protoreflect.ValueOfString("body-secret"))
		orig.Set(armB, protoreflect.ValueOfMessage(origDetail))
		hdr, splitBody, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(oneof arm_b): %v", err)
		}
		if err := envelope.Merge(hdr, splitBody); err != nil {
			t.Fatalf("Merge(oneof arm_b): %v", err)
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("oneof arm_b round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}
	})
}

func TestHeaderAAD(t *testing.T) {
	created := timestamppb.New(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	idFields := []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"}
	reordered := []string{"created_at", "repo_id", "id", "owner_user_id", "organization_id"}

	base := sampleSession()
	base.CreatedAt = created

	aad1, err := envelope.HeaderAAD(base, idFields)
	if err != nil {
		t.Fatalf("HeaderAAD(base): %v", err)
	}
	aadReordered, err := envelope.HeaderAAD(base, reordered)
	if err != nil {
		t.Fatalf("HeaderAAD(reordered): %v", err)
	}
	if !bytes.Equal(aad1, aadReordered) {
		t.Fatal("HeaderAAD should be independent of identityFields input order")
	}

	hydrated := proto.CloneOf(base)
	hydrated.UpdatedAt = timestamppb.New(time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC))
	hydrated.DaemonId = "daemon-hydrated"
	hydrated.DisplayLabel = "passing"
	hydrated.Title = ""
	hydrated.Plan = ""
	aadHydrated, err := envelope.HeaderAAD(hydrated, idFields)
	if err != nil {
		t.Fatalf("HeaderAAD(hydrated): %v", err)
	}
	if !bytes.Equal(aad1, aadHydrated) {
		t.Fatal("HeaderAAD changed when non-identity header or body fields mutated")
	}

	differentOrg := proto.CloneOf(base)
	differentOrg.OrganizationId = "org-2"
	aadDifferentOrg, err := envelope.HeaderAAD(differentOrg, idFields)
	if err != nil {
		t.Fatalf("HeaderAAD(differentOrg): %v", err)
	}
	if bytes.Equal(aad1, aadDifferentOrg) {
		t.Fatal("HeaderAAD did not change when identity field organization_id mutated")
	}

	view := &pb.SavedView{Id: base.Id}
	aadSessID, err := envelope.HeaderAAD(base, []string{"id"})
	if err != nil {
		t.Fatalf("HeaderAAD(Session, id): %v", err)
	}
	aadViewID, err := envelope.HeaderAAD(view, []string{"id"})
	if err != nil {
		t.Fatalf("HeaderAAD(SavedView, id): %v", err)
	}
	if bytes.Equal(aadSessID, aadViewID) {
		t.Fatal("HeaderAAD collided across different proto message types")
	}

	for _, bad := range [][]string{
		{"title"},
		{"does_not_exist"},
		{"id", "id"},
		{"sealed_body"},
		{""},
	} {
		if _, err := envelope.HeaderAAD(base, bad); err == nil {
			t.Fatalf("HeaderAAD(%v) succeeded, want error", bad)
		}
	}
}

func TestHeaderAADDottedIdentityPaths(t *testing.T) {
	t1 := timestamppb.New(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	t2 := timestamppb.New(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	idFields := []string{"kind", "chat.id", "chat.session_id"}
	orig := &pb.ChatDelta{
		Kind: pb.ChatDelta_KIND_UPDATED,
		Chat: &pb.AgentChatMetadata{
			Id:                 "chat-1",
			SessionId:          "sess-1",
			DaemonId:           "daemon-1",
			UpdatedAt:          t1,
			Title:              "Private title",
			LastMessagePreview: "Secret preview",
		},
	}

	aad1, err := envelope.HeaderAAD(orig, idFields)
	if err != nil {
		t.Fatalf("HeaderAAD(ChatDelta): %v", err)
	}
	mutated := proto.CloneOf(orig)
	mutated.Chat.UpdatedAt = t2
	mutated.Chat.DaemonId = "daemon-2"
	mutated.Chat.Title = ""
	aadMutated, err := envelope.HeaderAAD(mutated, []string{"chat.session_id", "kind", "chat.id"})
	if err != nil {
		t.Fatalf("HeaderAAD(mutated): %v", err)
	}
	if !bytes.Equal(aad1, aadMutated) {
		t.Fatal("HeaderAAD changed when mutable chat fields mutated or path order changed")
	}

	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-1", KeyVersion: 1}
	crypto := fakeCrypto{salt: []byte("0123456789abcdef0123456789abcdef")}
	sealed, err := envelope.Seal(orig, ref, idFields, crypto)
	if err != nil {
		t.Fatalf("Seal(ChatDelta): %v", err)
	}
	sealed.Chat.UpdatedAt = t2
	sealed.Chat.DaemonId = "daemon-relayed"
	if opened, err := envelope.Open(sealed, idFields, crypto); err != nil {
		t.Fatalf("Open(ChatDelta after mutable change): %v", err)
	} else if opened.Chat.Title != orig.Chat.Title || opened.Chat.LastMessagePreview != orig.Chat.LastMessagePreview {
		t.Fatalf("Open did not restore body fields: %+v", opened.Chat)
	}

	tamperedChat := proto.CloneOf(sealed)
	tamperedChat.Chat.Id = "chat-2"
	if _, err := envelope.Open(tamperedChat, idFields, crypto); err == nil {
		t.Fatal("Open accepted tampered chat.id")
	}
	tamperedSess := proto.CloneOf(sealed)
	tamperedSess.Chat.SessionId = "sess-2"
	if _, err := envelope.Open(tamperedSess, idFields, crypto); err == nil {
		t.Fatal("Open accepted tampered chat.session_id")
	}

	for _, bad := range [][]string{
		{"chat.title"}, {"chat.sealed_body"}, {"chat.does_not_exist"},
		{".kind"}, {"chat."}, {"chat..id"}, {"kind.id"}, {"chat.id", "chat.id"},
	} {
		if _, err := envelope.HeaderAAD(orig, bad); err == nil {
			t.Fatalf("HeaderAAD(ChatDelta, %v) succeeded, want error", bad)
		}
	}
	acct := &pb.SyncedAgentAccount{Id: "acct-1", Members: []*pb.SyncedAgentAccountMember{{DaemonId: "d-1"}}}
	if _, err := envelope.HeaderAAD(acct, []string{"members.daemon_id"}); err == nil {
		t.Fatal("HeaderAAD accepted list intermediate segment members.daemon_id")
	}
	if _, err := envelope.HeaderAAD(&pb.ChatDelta{Kind: pb.ChatDelta_KIND_DELETED}, idFields); err != nil {
		t.Fatalf("HeaderAAD(nil chat): %v", err)
	}
}

type fakeCrypto struct {
	salt []byte
}

func (f fakeCrypto) Seal(ref *pb.ContentKeyRef, aad, plain []byte) (*pb.SealedBody, error) {
	var payload []byte
	payload = append(payload, byte(len(aad)>>8), byte(len(aad)))
	payload = append(payload, aad...)
	payload = append(payload, plain...)
	return &pb.SealedBody{
		KeyRef:     proto.CloneOf(ref),
		Salt:       bytes.Clone(f.salt),
		Ciphertext: payload,
	}, nil
}

func (f fakeCrypto) Open(sealed *pb.SealedBody, aad []byte) ([]byte, error) {
	if len(sealed.Ciphertext) < 2 {
		return nil, errors.New("short ciphertext")
	}
	aadLen := int(sealed.Ciphertext[0])<<8 | int(sealed.Ciphertext[1])
	if len(sealed.Ciphertext) < 2+aadLen {
		return nil, errors.New("truncated ciphertext")
	}
	gotAAD := sealed.Ciphertext[2 : 2+aadLen]
	if !bytes.Equal(gotAAD, aad) {
		return nil, errors.New("AAD mismatch")
	}
	return bytes.Clone(sealed.Ciphertext[2+aadLen:]), nil
}

func TestSealAndOpenRoundTrip(t *testing.T) {
	orig := sampleSession()
	ref := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		ScopeId:    orig.OrganizationId,
		KeyVersion: 3,
	}
	idFields := []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"}
	crypto := fakeCrypto{salt: []byte("0123456789abcdef0123456789abcdef")}

	sealed, err := envelope.Seal(orig, ref, idFields, crypto)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if sealed.SealedBody == nil || !proto.Equal(sealed.SealedBody.KeyRef, ref) {
		t.Fatalf("sealed_body missing or wrong key ref: %+v", sealed.SealedBody)
	}
	if sealed.Title != "" || sealed.Plan != "" {
		t.Fatalf("body fields leaked on sealed message: title=%q plan=%q", sealed.Title, sealed.Plan)
	}

	sealed.DaemonId = "daemon-relayed"
	opened, err := envelope.Open(sealed, idFields, crypto)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if opened.SealedBody != nil {
		t.Fatalf("expected sealed_body cleared on opened message, got %+v", opened.SealedBody)
	}
	want := proto.CloneOf(orig)
	want.DaemonId = "daemon-relayed"
	if !proto.Equal(want, opened) {
		t.Fatalf("Seal/Open round-trip mismatch:\nwant: %v\ngot:  %v", want, opened)
	}

	tampered := proto.CloneOf(sealed)
	tampered.OwnerUserId = "user-attacker"
	if _, err := envelope.Open(tampered, idFields, crypto); err == nil {
		t.Fatal("expected Open to fail when an identity field is tampered")
	}

	legacyOpened, err := envelope.Open(orig, idFields, crypto)
	if err != nil {
		t.Fatalf("Open(legacy): %v", err)
	}
	if !proto.Equal(orig, legacyOpened) {
		t.Fatal("Open(legacy) altered plaintext message")
	}
}

func TestOpenStripsInjectedWireBodyFields(t *testing.T) {
	ref := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		ScopeId:    "org-1",
		KeyVersion: 1,
	}
	crypto := fakeCrypto{salt: []byte("0123456789abcdef0123456789abcdef")}

	t.Run("EmptySealedBody", func(t *testing.T) {
		orig := &pb.Session{
			Id:             "sess-empty",
			OrganizationId: "org-1",
			RepoId:         "repo-1",
		}
		idFields := []string{"id", "organization_id", "repo_id"}
		sealed, err := envelope.Seal(orig, ref, idFields, crypto)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}

		sealed.Title = "injected title"
		sealed.Plan = "injected plan"
		sealed.PrUrl = proto.String("https://evil.example/pr/1")
		sealed.ServiceLinks = []*pb.ServiceLink{{Name: "evil", Url: "https://evil.example"}}

		opened, err := envelope.Open(sealed, idFields, crypto)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if !proto.Equal(orig, opened) {
			t.Fatalf("Open retained injected wire body fields:\nwant: %v\ngot:  %v", orig, opened)
		}
	})

	t.Run("PartialSealedBody", func(t *testing.T) {
		orig := &pb.Session{
			Id:             "sess-partial",
			OrganizationId: "org-1",
			RepoId:         "repo-1",
			Title:          "authenticated title",
		}
		idFields := []string{"id", "organization_id", "repo_id"}
		sealed, err := envelope.Seal(orig, ref, idFields, crypto)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}

		sealed.Title = "injected title"
		sealed.Plan = "injected plan"
		sealed.PrUrl = proto.String("https://evil.example/pr/2")

		opened, err := envelope.Open(sealed, idFields, crypto)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if !proto.Equal(orig, opened) {
			t.Fatalf("Open retained injected unset body fields:\nwant: %v\ngot:  %v", orig, opened)
		}
	})

	t.Run("NestedHeaderSubmessageBodyFields", func(t *testing.T) {
		orig := &pb.ChatDelta{
			Kind: pb.ChatDelta_KIND_UPDATED,
			Chat: &pb.AgentChatMetadata{
				Id:        "chat-1",
				SessionId: "sess-1",
			},
		}
		idFields := []string{"kind"}
		sealed, err := envelope.Seal(orig, ref, idFields, crypto)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}

		sealed.Chat.Title = "injected chat title"
		sealed.Chat.LastMessagePreview = "injected preview"

		opened, err := envelope.Open(sealed, idFields, crypto)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if !proto.Equal(orig, opened) {
			t.Fatalf("Open retained injected nested body fields:\nwant: %v\ngot:  %v", orig, opened)
		}
	})

	t.Run("NestedSealedBody", func(t *testing.T) {
		orig := &pb.ChatDelta{
			Kind: pb.ChatDelta_KIND_UPDATED,
			Chat: &pb.AgentChatMetadata{Id: "chat-1", SessionId: "sess-1", Title: "legit title"},
		}
		idFields := []string{"kind", "chat"}
		nestedSB := &pb.SealedBody{KeyRef: proto.CloneOf(ref), Salt: []byte("evil"), Ciphertext: []byte("injected")}
		_, cleanBody, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split(orig): %v", err)
		}
		withNested := proto.CloneOf(orig)
		withNested.SealedBody = &pb.SealedBody{KeyRef: proto.CloneOf(ref), Salt: []byte("root"), Ciphertext: []byte("root")}
		withNested.Chat.SealedBody = proto.CloneOf(nestedSB)
		splitHdr, splitBody, err := envelope.Split(withNested)
		if err != nil || splitHdr.SealedBody == nil || splitHdr.Chat.SealedBody != nil || !bytes.Equal(splitBody, cleanBody) {
			t.Fatalf("Split did not preserve root and strip nested sealed_body: err=%v hdr=%+v bodyMatch=%v", err, splitHdr, bytes.Equal(splitBody, cleanBody))
		}
		sealed, err := envelope.Seal(withNested, ref, idFields, crypto)
		if err != nil || sealed.Chat.SealedBody != nil {
			t.Fatalf("Seal leaked nested ChatDelta.chat.sealed_body: err=%v chat=%+v", err, sealed.GetChat())
		}
		if opened, err := envelope.Open(sealed, idFields, crypto); err != nil || !proto.Equal(orig, opened) {
			t.Fatalf("Seal/Open round-trip mismatch: err=%v\nwant: %v\ngot:  %v", err, orig, opened)
		}
		cleanAAD, err := envelope.HeaderAAD(sealed, idFields)
		if err != nil {
			t.Fatalf("HeaderAAD(clean): %v", err)
		}
		sealed.Chat.SealedBody = proto.CloneOf(nestedSB)
		if injectedAAD, err := envelope.HeaderAAD(sealed, idFields); err != nil || !bytes.Equal(cleanAAD, injectedAAD) {
			t.Fatalf("HeaderAAD(injected) err=%v equal=%v", err, bytes.Equal(cleanAAD, injectedAAD))
		}
		if hdrOnly := envelope.Header(sealed); hdrOnly.SealedBody == nil || hdrOnly.Chat.SealedBody != nil {
			t.Fatalf("Header did not preserve root sealed_body and strip nested sealed_body: %+v", hdrOnly)
		}
		if opened, err := envelope.Open(sealed, idFields, crypto); err != nil || opened.Chat.SealedBody != nil || !proto.Equal(orig, opened) {
			t.Fatalf("Open retained injected ChatDelta.chat.sealed_body: err=%v\nwant: %v\ngot:  %v", err, orig, opened)
		}
	})
}

func TestIsSealedRootAndUnmarkedFields(t *testing.T) {
	if envelope.IsSealedRoot(nil) {
		t.Fatal("IsSealedRoot(nil) = true, want false")
	}
	if !envelope.IsSealedRoot((&pb.Session{}).ProtoReflect().Descriptor()) {
		t.Fatal("IsSealedRoot(Session) = false, want true")
	}
	if envelope.IsSealedRoot((&pb.SealedBody{}).ProtoReflect().Descriptor()) {
		t.Fatal("IsSealedRoot(SealedBody) = true, want false")
	}

	roots := envelope.SealedRoots(
		pb.File_bossanova_v1_models_proto,
		pb.File_bossanova_v1_stream_proto,
		pb.File_bossanova_v1_orchestrator_proto,
		pb.File_bossanova_v1_seal_proto,
	)
	gotNames := make([]string, len(roots))
	for i, r := range roots {
		gotNames[i] = string(r.FullName())
	}
	wantNames := []string{
		"bossanova.v1.AgentChatMetadata", "bossanova.v1.AnswerChatQuestionCommand", "bossanova.v1.BroadcastCommand",
		"bossanova.v1.BroadcastEgress", "bossanova.v1.ChatDelta", "bossanova.v1.ChatStatusDelta",
		"bossanova.v1.CreateCronJobCommand", "bossanova.v1.CreateSessionCommand", "bossanova.v1.CronJob",
		"bossanova.v1.GitHubCallback", "bossanova.v1.ProxyAnswerChatQuestionRequest", "bossanova.v1.ProxyCreateCronJobRequest",
		"bossanova.v1.ProxyCreateSessionRequest", "bossanova.v1.ProxyGetChatTranscriptResponse", "bossanova.v1.ProxySendChatMessageRequest",
		"bossanova.v1.ProxyUpdateCronJobRequest", "bossanova.v1.SavedView", "bossanova.v1.SealedCommandError",
		"bossanova.v1.SendChatMessageCommand", "bossanova.v1.Session", "bossanova.v1.SyncedAgentAccount",
		"bossanova.v1.TrackerIssue", "bossanova.v1.UpdateCronJobCommand", "bossanova.v1.UserPreferences",
	}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("SealedRoots = %v, want %v", gotNames, wantNames)
	}
	if problems := envelope.UnmarkedFields(roots); len(problems) != 0 {
		t.Fatalf("expected 0 unmarked fields on real protos, got:\n%s", strings.Join(problems, "\n"))
	}

	files := &protoregistry.Files{}
	if err := files.RegisterFile(pb.File_bossanova_v1_seal_proto); err != nil {
		t.Fatalf("register seal.proto: %v", err)
	}
	if err := files.RegisterFile(timestamppb.File_google_protobuf_timestamp_proto); err != nil {
		t.Fatalf("register timestamp.proto: %v", err)
	}
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    proto.String("test/graph.proto"),
		Package: proto.String("test.graph"),
		Syntax:  proto.String("proto3"),
		Dependency: []string{
			"bossanova/v1/seal.proto",
			"google/protobuf/timestamp.proto",
		},
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Root"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     proto.String("sealed_body"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".bossanova.v1.SealedBody"),
						JsonName: proto.String("sealedBody"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("created_at"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".google.protobuf.Timestamp"),
						JsonName: proto.String("createdAt"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("header_child"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".test.graph.HeaderChild"),
						JsonName: proto.String("headerChild"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("body_child"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".test.graph.BodyChild"),
						JsonName: proto.String("bodyChild"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_BODY),
					},
					{
						Name:     proto.String("forgot_on_root"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: proto.String("forgotOnRoot"),
					},
				},
			},
			{
				Name: proto.String("HeaderChild"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     proto.String("back_to_root"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".test.graph.Root"),
						JsonName: proto.String("backToRoot"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("forgot_on_child"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: proto.String("forgotOnChild"),
					},
				},
			},
			{
				Name: proto.String("BodyChild"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     proto.String("unmarked_inside_body"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: proto.String("unmarkedInsideBody"),
					},
				},
			},
		},
	}, files)
	if err != nil {
		t.Fatalf("protodesc.NewFile(graph): %v", err)
	}

	dynRoots := envelope.SealedRoots(fd)
	if len(dynRoots) != 1 || dynRoots[0].FullName() != "test.graph.Root" {
		t.Fatalf("SealedRoots(graph) = %v, want [test.graph.Root]", dynRoots)
	}
	problems := envelope.UnmarkedFields(dynRoots)
	wantProblems := []string{
		"test.graph.HeaderChild.forgot_on_child has no (bossanova.v1.seal) mark",
		"test.graph.Root.forgot_on_root has no (bossanova.v1.seal) mark",
	}
	if !slices.Equal(problems, wantProblems) {
		t.Fatalf("UnmarkedFields(graph) = %v, want %v", problems, wantProblems)
	}
}

func marshalUnknownStringField(t *testing.T, fieldNum int32, val string) []byte {
	t.Helper()
	fd := buildDynamicFile(t, &descriptorpb.FileDescriptorProto{
		Name:    proto.String("test/unknown_wire.proto"),
		Package: proto.String("test.unknown"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Future"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     proto.String("future_field"),
						Number:   proto.Int32(fieldNum),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: proto.String("futureField"),
					},
				},
			},
		},
	})
	md := fd.Messages().ByName("Future")
	m := dynamicpb.NewMessage(md)
	m.Set(md.Fields().ByName("future_field"), protoreflect.ValueOfString(val))
	raw, err := proto.Marshal(m)
	if err != nil {
		t.Fatalf("marshal unknown field %d: %v", fieldNum, err)
	}
	return raw
}

func appendUnknownField(t *testing.T, msg proto.Message, fieldNum int32, val string) {
	t.Helper()
	raw := marshalUnknownStringField(t, fieldNum, val)
	if err := (proto.UnmarshalOptions{Merge: true}).Unmarshal(raw, msg); err != nil {
		t.Fatalf("unmarshal unknown field %d: %v", fieldNum, err)
	}
}

func TestUnknownFieldsKeptOutOfHeaders(t *testing.T) {
	t.Run("RootAndNestedSingularHeaderSubmessage", func(t *testing.T) {
		orig := &pb.ChatDelta{
			Kind: pb.ChatDelta_KIND_UPDATED,
			Chat: &pb.AgentChatMetadata{
				Id:        "chat-1",
				SessionId: "sess-1",
			},
		}
		appendUnknownField(t, orig, 999, "future-root-secret")
		appendUnknownField(t, orig.Chat, 998, "future-chat-secret")

		headerOnly := envelope.Header(orig)
		if len(headerOnly.ProtoReflect().GetUnknown()) != 0 {
			t.Fatalf("Header retained root unknown fields: %x", headerOnly.ProtoReflect().GetUnknown())
		}
		if len(headerOnly.Chat.ProtoReflect().GetUnknown()) != 0 {
			t.Fatalf("Header retained nested unknown fields: %x", headerOnly.Chat.ProtoReflect().GetUnknown())
		}
		if headerOnly.Chat.Id != "chat-1" || headerOnly.Chat.SessionId != "sess-1" {
			t.Fatalf("Header altered known header fields: %+v", headerOnly.Chat)
		}

		hdr, body, err := envelope.Split(orig)
		if err != nil {
			t.Fatalf("Split: %v", err)
		}
		if len(hdr.ProtoReflect().GetUnknown()) != 0 {
			t.Fatalf("Split retained root unknown fields on header: %x", hdr.ProtoReflect().GetUnknown())
		}
		if len(hdr.Chat.ProtoReflect().GetUnknown()) != 0 {
			t.Fatalf("Split retained nested unknown fields on header: %x", hdr.Chat.ProtoReflect().GetUnknown())
		}
		if len(body) == 0 {
			t.Fatal("expected unknown fields to be moved into body")
		}
		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if !proto.Equal(orig, hdr) {
			t.Fatalf("unknown field Split/Merge round-trip mismatch:\nwant: %v\ngot:  %v", orig, hdr)
		}

		ref := &pb.ContentKeyRef{
			ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
			ScopeId:    "org-1",
			KeyVersion: 1,
		}
		crypto := fakeCrypto{salt: []byte("0123456789abcdef0123456789abcdef")}
		sealed, err := envelope.Seal(orig, ref, []string{"kind"}, crypto)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		if len(sealed.ProtoReflect().GetUnknown()) != 0 || len(sealed.Chat.ProtoReflect().GetUnknown()) != 0 {
			t.Fatal("Seal leaked unknown fields onto plaintext header")
		}

		appendUnknownField(t, sealed, 997, "wire-injected-root")
		appendUnknownField(t, sealed.Chat, 996, "wire-injected-chat")
		opened, err := envelope.Open(sealed, []string{"kind"}, crypto)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if !proto.Equal(orig, opened) {
			t.Fatalf("Seal/Open with unknown fields mismatch:\nwant: %v\ngot:  %v", orig, opened)
		}
	})

	t.Run("RepeatedMapAndWellKnownHeaderSubmessages", func(t *testing.T) {
		acct := &pb.SyncedAgentAccount{
			Id: "acct-1",
			Members: []*pb.SyncedAgentAccountMember{
				{DaemonId: "daemon-a"},
				{DaemonId: "daemon-b"},
			},
		}
		appendUnknownField(t, acct.Members[1], 995, "future-member-secret")

		acctHdr := envelope.Header(acct)
		if len(acctHdr.Members[1].ProtoReflect().GetUnknown()) != 0 {
			t.Fatal("Header retained unknown fields inside repeated header submessage")
		}
		hdr, body, err := envelope.Split(acct)
		if err != nil {
			t.Fatalf("Split(SyncedAgentAccount): %v", err)
		}
		if len(hdr.Members[1].ProtoReflect().GetUnknown()) != 0 {
			t.Fatal("Split retained unknown fields inside repeated header submessage")
		}
		if err := envelope.Merge(hdr, body); err != nil {
			t.Fatalf("Merge(SyncedAgentAccount): %v", err)
		}
		if !proto.Equal(acct, hdr) {
			t.Fatalf("repeated header unknown field round-trip mismatch:\nwant: %v\ngot:  %v", acct, hdr)
		}

		sess := &pb.Session{
			Id:        "sess-1",
			CreatedAt: timestamppb.New(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)),
		}
		appendUnknownField(t, sess.CreatedAt, 994, "future-timestamp-ext")

		sessHdr := envelope.Header(sess)
		if len(sessHdr.CreatedAt.ProtoReflect().GetUnknown()) != 0 {
			t.Fatal("Header retained unknown fields inside well-known header submessage")
		}
		if sessHdr.CreatedAt.GetSeconds() != sess.CreatedAt.GetSeconds() {
			t.Fatal("Header altered Timestamp seconds")
		}
		splitSess, sessBody, err := envelope.Split(sess)
		if err != nil {
			t.Fatalf("Split(Session): %v", err)
		}
		if len(splitSess.CreatedAt.ProtoReflect().GetUnknown()) != 0 {
			t.Fatal("Split retained unknown fields inside well-known header submessage")
		}
		if err := envelope.Merge(splitSess, sessBody); err != nil {
			t.Fatalf("Merge(Session): %v", err)
		}
		if !proto.Equal(sess, splitSess) {
			t.Fatalf("well-known header unknown field round-trip mismatch:\nwant: %v\ngot:  %v", sess, splitSess)
		}

		fd := buildDynamicFile(t, &descriptorpb.FileDescriptorProto{
			Name:       proto.String("test/map_header_unknown.proto"),
			Package:    proto.String("test.mapunknown"),
			Syntax:     proto.String("proto3"),
			Dependency: []string{"bossanova/v1/seal.proto"},
			MessageType: []*descriptorpb.DescriptorProto{
				{
					Name: proto.String("Container"),
					Field: []*descriptorpb.FieldDescriptorProto{
						{
							Name:     proto.String("items"),
							Number:   proto.Int32(1),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
							TypeName: proto.String(".test.mapunknown.Container.ItemsEntry"),
							JsonName: proto.String("items"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
						},
					},
					NestedType: []*descriptorpb.DescriptorProto{
						{
							Name:    proto.String("ItemsEntry"),
							Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
							Field: []*descriptorpb.FieldDescriptorProto{
								{
									Name:     proto.String("key"),
									Number:   proto.Int32(1),
									Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
									Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
									JsonName: proto.String("key"),
								},
								{
									Name:     proto.String("value"),
									Number:   proto.Int32(2),
									Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
									Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
									TypeName: proto.String(".test.mapunknown.Item"),
									JsonName: proto.String("value"),
								},
							},
						},
					},
				},
				{
					Name: proto.String("Item"),
					Field: []*descriptorpb.FieldDescriptorProto{
						{
							Name:     proto.String("id"),
							Number:   proto.Int32(1),
							Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
							Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							JsonName: proto.String("id"),
							Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
						},
					},
				},
			},
		})
		containerDesc := fd.Messages().ByName("Container")
		itemDesc := fd.Messages().ByName("Item")
		itemsField := containerDesc.Fields().ByName("items")
		idField := itemDesc.Fields().ByName("id")

		container := dynamicpb.NewMessage(containerDesc)
		item := dynamicpb.NewMessage(itemDesc)
		item.Set(idField, protoreflect.ValueOfString("item-1"))
		appendUnknownField(t, item, 993, "future-map-val-secret")
		container.Mutable(itemsField).Map().Set(
			protoreflect.ValueOfString("k1").MapKey(),
			protoreflect.ValueOfMessage(item),
		)

		mapHdrOnly := envelope.Header(container)
		if got := mapHdrOnly.Get(itemsField).Map().Get(protoreflect.ValueOfString("k1").MapKey()).Message().GetUnknown(); len(got) != 0 {
			t.Fatalf("Header retained unknown fields inside map header submessage: %x", got)
		}
		mapHdr, mapBody, err := envelope.Split(container)
		if err != nil {
			t.Fatalf("Split(Container): %v", err)
		}
		if got := mapHdr.Get(itemsField).Map().Get(protoreflect.ValueOfString("k1").MapKey()).Message().GetUnknown(); len(got) != 0 {
			t.Fatalf("Split retained unknown fields inside map header submessage: %x", got)
		}
		if err := envelope.Merge(mapHdr, mapBody); err != nil {
			t.Fatalf("Merge(Container): %v", err)
		}
		if !proto.Equal(container, mapHdr) {
			t.Fatalf("map header unknown field round-trip mismatch:\nwant: %v\ngot:  %v", container, mapHdr)
		}
	})
}
