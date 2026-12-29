// guard-id: command-result-egress

package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

const commandResultEgressBaseline = "testdata/command_result_egress_baseline.json"

const (
	reasonID       = "identifier or id-derived name; carries no content"
	reasonSHA      = "commit SHA"
	reasonToken    = "token from a closed, daemon-defined set"
	reasonCodes    = "verify-stage codes from a closed set"
	reasonRunner   = "agent, plugin or model metadata published by the runner, not user content"
	reasonSchema   = "daemon-defined setting schema, not a user value"
	reasonRepoAddr = "repository coordinates bosso routes by (threat model: repo_origin_url header)"
	reasonComputed = "label computed from session state (threat model: review queue header)"
	reasonRepoName = "repository name bosso lists and deduplicates repositories by, beside origin_url"
	reasonMove     = "sentence from a closed, daemon-defined set that names no file, branch or repository"
	reasonComputer = "computer name bosso lists the person's computers by"
	reasonPool     = "name of a vendor pool the operator chose, listed in the pool settings; account coordinates, not user content"
	reasonSentry   = "Sentry organization slug bosso reads to report has_sentry_key; account coordinates, not user content"
)

var statedResultHeaders = map[string]string{
	"GetChatTranscriptResponse.revision":          "hash under a key this process never shares; the content cannot be checked against it",
	"CheckSessionMovesResponse.computer_name":     reasonComputer,
	"PeerMessage.from_daemon_id":                  reasonID,
	"PeerMessage.message_id":                      reasonID,
	"PeerMessage.to_daemon_id":                    reasonID,
	"SessionMove.computer_name":                   reasonComputer,
	"SessionMove.daemon_id":                       reasonID,
	"SessionMove.error":                           reasonMove,
	"SessionMoveCheck.refusal":                    reasonMove,
	"SessionMoveCheck.session_id":                 reasonID,
	"AgentAccount.allowed_models":                 reasonRunner,
	"AgentAccount.credential_sync_block_reason":   reasonToken,
	"AgentAccount.health":                         reasonToken,
	"AgentAccount.normalized_label_hash":          "keyed hash of the label; bosso never sees the label",
	"AgentAccount.status":                         reasonToken,
	"AgentAccount.synced_agent_account_id":        reasonID,
	"AgentAccount.tier":                           "provider plan tier, account metadata rather than user content",
	"AgentAccountIdentity.digest":                 "SHA-256 digest bosso matches accounts by; no claim text",
	"AgentAccountIdentity.kind":                   reasonToken,
	"AgentChat.agent_name":                        reasonRunner,
	"AgentChat.agent_session_id":                  reasonID,
	"AgentChat.daemon_id":                         reasonID,
	"AgentChat.id":                                reasonID,
	"AgentChat.owner_user_id":                     reasonID,
	"AgentChat.provider_session_id":               reasonID,
	"AgentChat.session_id":                        reasonID,
	"AgentChat.tmux_session_name":                 reasonID,
	"AddableAgent.description":                    reasonRunner,
	"AddableAgent.display_name":                   reasonRunner,
	"AddableAgent.failure":                        "one of the daemon's own sentences about an install, never a path or other content",
	"AddableAgent.name":                           reasonRunner,
	"AddableAgent.version":                        reasonRunner,
	"MergeOrder.repo_id":                          reasonID,
	"MergeOrderItem.head_sha":                     "a commit id; carries no content",
	"MergeOrderItem.session_id":                   reasonID,
	"DaemonSoftware.failure":                      "one of the daemon's own sentences about an update, never a path or other content",
	"DaemonSoftware.latest_version":               "a public release of Bossanova",
	"DaemonSoftware.version":                      "the build of Bossanova the daemon runs",
	"AgentInfo.name":                              reasonRunner,
	"AgentInfo.version":                           reasonRunner,
	"AgentModel.default_effort":                   reasonRunner,
	"AgentSignIn.account_id":                      reasonID,
	"AgentModel.description":                      reasonRunner,
	"AgentModel.display_name":                     reasonRunner,
	"AgentModel.id":                               reasonRunner,
	"AgentModel.supported_efforts":                reasonRunner,
	"AgentModelsResult.recent_model_ids":          reasonRunner,
	"AuthCheck.failure_class":                     reasonToken,
	"AuthCheck.outcome":                           reasonToken,
	"BlockerTally.kind":                           reasonToken,
	"BlockerTally.severity":                       reasonToken,
	"ChatStatusEntry.agent_session_id":            reasonID,
	"CronJob.agent_name":                          reasonRunner,
	"CronJob.disabled_reason":                     reasonToken,
	"CronJob.effort":                              reasonRunner,
	"CronJob.last_run_agent_name":                 reasonRunner,
	"CronJob.last_run_chat_id":                    reasonID,
	"CronJob.last_run_outcome":                    reasonToken,
	"CronJob.last_run_session_id":                 reasonID,
	"CronJob.model":                               reasonRunner,
	"CronJob.schedule":                            "cron expression bosso shows the next fire from",
	"CronJob.target_chat_id":                      reasonID,
	"CronJob.timezone":                            "IANA time zone name",
	"DaemonAgentSettings.approval":                reasonToken,
	"DaemonAgentSettings.display_name":            reasonRunner,
	"DaemonAgentSettings.model":                   reasonRunner,
	"DaemonAgentSettings.name":                    reasonRunner,
	"DaemonAgentSettings.sandbox":                 reasonToken,
	"DaemonSettings.daemon_name":                  "machine name the daemon already registers with bosso",
	"DaemonSettings.default_agent":                reasonRunner,
	"DaemonSettings.sleep_target_daemon_id":       "daemon id, which bosso itself gives out",
	"GetProofPageKeyResult.box":                   "HPKE ciphertext for the requesting device",
	"GetProofPageKeyResult.daemon_id":             reasonID,
	"GetProofPageKeyResult.head_sha":              reasonSHA,
	"GetProofPageKeyResult.signature":             "Ed25519 signature over the key statement",
	"GitHubCallback.group_id":                     reasonID,
	"GitHubCallback.last_event":                   "matched event label from a closed set; never the message body",
	"GitHubCallback.lease_owner":                  reasonID,
	"GitHubCallback.repo_name":                    reasonRepoAddr,
	"GitHubCallback.repo_owner":                   reasonRepoAddr,
	"GitHubCallback.state":                        reasonToken,
	"GitHubCallback.trigger":                      reasonToken,
	"InstalledPlugin.capabilities":                reasonRunner,
	"InstalledPlugin.name":                        reasonRunner,
	"LaunchTriggerSessionResult.session_id":       reasonID,
	"Note.chat_id":                                reasonID,
	"Note.session_id":                             reasonID,
	"Note.sync_state":                             reasonToken,
	"Note.tags":                                   "threat model: note tags stay plaintext as the limit of server-side note search",
	"OperatorMergeSessionResponse.tracker_ticket": "tracker ticket key",
	"OperatorMergeSessionResponse.tracker_writes": reasonToken,
	"PRSummary.base_branch":                       "the repository's target branch",
	"PRSummary.head_branch":                       "the pull request's source branch, kept in the header for branch matching",
	"PRSummary.head_sha":                          reasonSHA,
	"PRSummary.session_id":                        reasonID,
	"ProofConfidence.asks":                        reasonCodes,
	"ProofConfidence.head_sha":                    reasonSHA,
	"ProofConfidence.lowered_by":                  reasonCodes,
	"RepairDoctorCheck.name":                      reasonToken,
	"RepairLogSnapshot.hostname":                  "machine name bosso labels multi-daemon logs with",
	"Repo.default_subagent_pool":                  reasonPool,
	"Repo.display_name":                           reasonRepoName,
	"Repo.sentry_org":                             reasonSentry,
	"RepoSettings.default_subagent_pool":          reasonPool,
	"RepoSettings.display_name":                   reasonRepoName,
	"RepoSettings.sentry_org":                     reasonSentry,
	"Repo.default_base_branch":                    "the repository's target branch",
	"Repo.merge_strategy":                         reasonToken,
	"Repo.origin_url":                             reasonRepoAddr,
	"RunCronJobNowResponse.delivered_chat_id":     reasonID,
	"SaveAgentResponse.name":                      reasonRunner,
	"RunTriggerGateResult.failure_kind":           reasonToken,
	"SendChatMessageResponse.held_reply_id":       reasonID,
	"SendChatMessageResponse.tmux_session_name":   reasonID,
	"Session.agent_name":                          reasonRunner,
	"Session.agent_session_id":                    reasonID,
	"Session.daemon_id":                           reasonID,
	"Session.display_label":                       reasonComputed,
	"Session.last_check_state_head_sha":           reasonSHA,
	"Session.parent_session_id":                   reasonID,
	"Session.split_from_session_id":               reasonID,
	"HumanTaskAsk.user_id":                        reasonID,
	"HumanTaskAsk.human_task_id":                  reasonID,
	"HumanTaskAsk.agent_session_id":               reasonID,
	"Session.caller_user_id":                      reasonID,
	"Session.pr_display_head_sha":                 reasonSHA,
	"Session.repo_origin_url":                     reasonRepoAddr,
	"Session.transferring_from":                   reasonID,
	"Session.transferring_to":                     reasonID,
	"Session.verify_park_codes":                   reasonCodes,
	"SessionAttention.alert_key":                  "closed alert-key grammar (threat model: review queue header)",
	"SessionAttention.asks":                       reasonCodes,
	"SessionAttention.human_task_id":              reasonID,
	"SessionAttention.lowered_by":                 reasonCodes,
	"SessionAttention.park_codes":                 reasonCodes,
	"SessionAttention.progress_label":             reasonComputed,
	"SessionAttention.status_phrase":              reasonComputed,
	"SessionAttention.target_chat_id":             reasonID,
	"SessionLabel.color":                          "display colour token",
	"SessionLabel.id":                             reasonID,
	"SessionServe.tmux_session_name":              reasonID,
	"SessionStatusEntry.session_id":               reasonID,
	"TrackerIssue.parent_external_id":             "tracker issue key, the same class as the issue's own external_id header",
	"TrackerRank.deadline_on":                     "calendar date (threat model: review queue header)",
	"UserSetting.allowed_values":                  reasonSchema,
	"UserSetting.default_value":                   reasonSchema,
	"UserSetting.description":                     reasonSchema,
	"UserSetting.key":                             reasonSchema,
	"UserSetting.label":                           reasonSchema,
	"VerifyApproveResult.head_sha":                reasonSHA,
	"VerifyApproveResult.lifted":                  reasonCodes,
	"VerifyApproveResult.park":                    reasonCodes,
	"VerifyApproveResult.reason":                  reasonCodes,
	"VerifyApproveResult.sign_off":                reasonCodes,
	"VerifyApproveResult.state":                   reasonCodes,
	"VerifyApproveResult.tracker_writes":          reasonToken,
	"VerifyApproveResult.waives":                  reasonCodes,
	"WakeChatResult.reason":                       reasonToken,
	"WakeChatResult.tmux_session_name":            reasonID,
}

var sealedRootIdentity = map[protoreflect.FullName][]string{
	"bossanova.v1.Session":                   sessionIdentityFields,
	"bossanova.v1.AgentChatMetadata":         chatIdentityFields,
	"bossanova.v1.ChatStatusDelta":           chatStatusIdentityFields,
	"bossanova.v1.HumanTaskNotice":           humanTaskNoticeIdentityFields,
	"bossanova.v1.BroadcastEgress":           broadcastIdentityFields,
	"bossanova.v1.GitHubCallback":            callbackIdentityFields,
	"bossanova.v1.Note":                      noteIdentityFields,
	"bossanova.v1.SealedCommandError":        commandErrorIdentityFields,
	"bossanova.v1.CronJob":                   cronJobIdentityFields,
	"bossanova.v1.PRSummary":                 prSummaryIdentityFields,
	"bossanova.v1.TrackerIssue":              trackerIssueIdentityFields,
	"bossanova.v1.GetChatTranscriptResponse": transcriptIdentityFields,
	"bossanova.v1.HeldReply":                 heldReplyIdentityFields,
	"bossanova.v1.ChatFilePart":              chatFileIdentityFields,
	"bossanova.v1.AgentAccount":              agentAccountIdentityFields,
	"bossanova.v1.AgentSignIn":               agentSignInIdentityFields,
	"bossanova.v1.TimelineStep":              timelineStepIdentityFields,
	"bossanova.v1.SessionServe":              sessionServeIdentityFields,
	"bossanova.v1.CheckSnapshot":             checkSnapshotIdentityFields,
	"bossanova.v1.Repo":                      repoIdentityFields,
	"bossanova.v1.RepoSettings":              repoIdentityFields,
	"bossanova.v1.RepoSetupField":            repoSetupFieldIdentityFields,
	"bossanova.v1.RepairDoctorCheck":         repairDoctorCheckIdentityFields,
	"bossanova.v1.RepairLogSnapshot":         repairLogSnapshotIdentityFields,
}

var sealedBodyName = (&pb.SealedBody{}).ProtoReflect().Descriptor().FullName()

func egressFieldName(fd protoreflect.FieldDescriptor) string {
	msg := string(fd.ContainingMessage().FullName())
	msg = strings.TrimPrefix(msg, string(fd.ParentFile().Package())+".")
	return msg + "." + string(fd.Name())
}

type egressProbe struct{ variant int }

func (p egressProbe) fill(msg protoreflect.Message, stack []protoreflect.FullName) {
	desc := msg.Descriptor()
	stack = append(stack, desc.FullName())
	fields := desc.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if !p.wants(fd, stack) {
			continue
		}
		switch {
		case fd.IsMap():
			p.fillMap(msg.Mutable(fd).Map(), fd, stack)
		case fd.IsList():
			list := msg.Mutable(fd).List()
			if fd.Message() != nil {
				elem := list.NewElement()
				p.fill(elem.Message(), stack)
				list.Append(elem)
			} else {
				list.Append(probeScalar(fd))
			}
		case fd.Message() != nil:
			p.fill(msg.Mutable(fd).Message(), stack)
		default:
			msg.Set(fd, probeScalar(fd))
		}
	}
}

func (p egressProbe) wants(fd protoreflect.FieldDescriptor, stack []protoreflect.FullName) bool {
	if oneof := fd.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() {
		if oneof.Fields().Get(p.variant%oneof.Fields().Len()) != fd {
			return false
		}
	}
	if md := egressMessageType(fd); md != nil {
		return md.FullName() != sealedBodyName && !slices.Contains(stack, md.FullName())
	}
	return true
}

func (p egressProbe) fillMap(m protoreflect.Map, fd protoreflect.FieldDescriptor, stack []protoreflect.FullName) {
	key := probeScalar(fd.MapKey()).MapKey()
	if fd.MapValue().Message() != nil {
		value := m.NewValue()
		p.fill(value.Message(), stack)
		m.Set(key, value)
		return
	}
	m.Set(key, probeScalar(fd.MapValue()))
}

func egressMessageType(fd protoreflect.FieldDescriptor) protoreflect.MessageDescriptor {
	if fd.IsMap() {
		return fd.MapValue().Message()
	}
	return fd.Message()
}

func probeScalar(fd protoreflect.FieldDescriptor) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.StringKind:
		switch fd.Name() {
		case "repo_id":
			return protoreflect.ValueOfString("a")
		case "session_id":
			return protoreflect.ValueOfString("sa")
		}
		return protoreflect.ValueOfString("probe " + string(fd.FullName()))
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte("probe " + string(fd.FullName())))
	default:
		return nonZeroScalar(fd)
	}
}

func oneofWidth(md protoreflect.MessageDescriptor, stack []protoreflect.FullName) int {
	if md.FullName() == sealedBodyName || slices.Contains(stack, md.FullName()) {
		return 1
	}
	stack = append(stack, md.FullName())
	width := 1
	oneofs := md.Oneofs()
	for i := 0; i < oneofs.Len(); i++ {
		if !oneofs.Get(i).IsSynthetic() {
			width = max(width, oneofs.Get(i).Fields().Len())
		}
	}
	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		if child := egressMessageType(fields.Get(i)); child != nil {
			width = max(width, oneofWidth(child, stack))
		}
	}
	return width
}

type egressWalk struct {
	plaintext map[string]bool
	sealed    int
}

func (w *egressWalk) walk(msg protoreflect.Message) {
	desc := msg.Descriptor()
	if desc.FullName() == sealedBodyName {
		w.sealed++
		return
	}
	identity := sealedRootIdentity[desc.FullName()]
	msg.Range(func(fd protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case fd.IsMap():
			value.Map().Range(func(key protoreflect.MapKey, item protoreflect.Value) bool {
				w.note(fd, key.Value(), fd.MapKey())
				w.visit(fd.MapValue(), item, fd)
				return true
			})
		case fd.IsList():
			list := value.List()
			for i := 0; i < list.Len(); i++ {
				w.visit(fd, list.Get(i), fd)
			}
		case slices.Contains(identity, string(fd.Name())):
		default:
			w.visit(fd, value, fd)
		}
		return true
	})
}

func (w *egressWalk) visit(kind protoreflect.FieldDescriptor, value protoreflect.Value, owner protoreflect.FieldDescriptor) {
	if kind.Message() != nil {
		w.walk(value.Message())
		return
	}
	w.note(owner, value, kind)
}

func (w *egressWalk) note(owner protoreflect.FieldDescriptor, value protoreflect.Value, kind protoreflect.FieldDescriptor) {
	switch kind.Kind() {
	case protoreflect.StringKind:
		if value.String() != "" {
			w.plaintext[egressFieldName(owner)] = true
		}
	case protoreflect.BytesKind:
		if len(value.Bytes()) > 0 {
			w.plaintext[egressFieldName(owner)] = true
		}
	default:
	}
}

func observeResultEgress(root protoreflect.MessageType, redact func(proto.Message)) (*egressWalk, []string) {
	payload := root.Descriptor().Oneofs().ByName("payload")
	walk := &egressWalk{plaintext: map[string]bool{}}
	if payload == nil {
		return walk, []string{fmt.Sprintf("%s has no payload oneof", root.Descriptor().FullName())}
	}
	var problems []string
	arms := payload.Fields()
	for i := 0; i < arms.Len(); i++ {
		arm := arms.Get(i)
		width := 1
		if md := arm.Message(); md != nil {
			width = oneofWidth(md, nil)
		}
		for variant := 0; variant < width; variant++ {
			msg := root.New()
			if !populateArm(msg, arm, egressProbe{variant: variant}) {
				problems = append(problems, fmt.Sprintf("payload arm %s cannot be populated", arm.Name()))
				break
			}
			out := msg.Interface()
			redact(out)
			walk.walk(out.ProtoReflect())
		}
	}
	return walk, problems
}

func populateArm(root protoreflect.Message, arm protoreflect.FieldDescriptor, probe egressProbe) bool {
	if arm.Message() == nil {
		root.Set(arm, probeScalar(arm))
		return root.WhichOneof(arm.ContainingOneof()) == arm
	}
	value := root.Mutable(arm).Message()
	probe.fill(value, []protoreflect.FullName{root.Descriptor().FullName()})
	populated := false
	value.Range(func(protoreflect.FieldDescriptor, protoreflect.Value) bool {
		populated = true
		return false
	})
	return root.WhichOneof(arm.ContainingOneof()) == arm && (populated || value.Descriptor().Fields().Len() == 0)
}

func egressProblems(plaintext map[string]bool, stated map[string]string, baseline []string) []string {
	var problems []string
	pending := map[string]bool{}
	for i, entry := range baseline {
		if i > 0 && baseline[i-1] >= entry {
			problems = append(problems, fmt.Sprintf("baseline must stay sorted and unique at %s", entry))
		}
		pending[entry] = true
		if _, ok := stated[entry]; ok {
			problems = append(problems, fmt.Sprintf("%s is both a stated header and a baselined field", entry))
		}
		if !plaintext[entry] {
			problems = append(problems, fmt.Sprintf("baseline entry %s no longer leaves bossd in plaintext: remove it", entry))
		}
	}
	for name, reason := range stated {
		if strings.TrimSpace(reason) == "" {
			problems = append(problems, fmt.Sprintf("stated header %s has no reason", name))
		}
		if !plaintext[name] {
			problems = append(problems, fmt.Sprintf("stated header %s no longer leaves bossd in plaintext: remove it", name))
		}
	}
	for name := range plaintext {
		if _, ok := stated[name]; !ok && !pending[name] {
			problems = append(problems, fmt.Sprintf("%s leaves bossd in plaintext under encryption_required: seal it, state it in statedResultHeaders with a reason, or baseline it for a sealing part", name))
		}
	}
	slices.Sort(problems)
	return problems
}

func readEgressBaseline(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(commandResultEgressBaseline)
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("%s: %v", commandResultEgressBaseline, err)
	}
	return entries
}

func encryptedResultRedactor(ctx context.Context) func(proto.Message) {
	client, _, _ := sealingClient()
	client.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
	return func(msg proto.Message) {
		redactor := client.newCloudRedactor()
		redactor.scope = []string{"a"}
		redactor.redactForCloud(ctx, msg)
	}
}

func TestEveryCommandResultFieldIsSealedOrStated(t *testing.T) {
	walk, problems := observeResultEgress((&pb.CommandResult{}).ProtoReflect().Type(), encryptedResultRedactor(t.Context()))
	if walk.sealed == 0 {
		t.Fatal("no payload arm produced a sealed body; the fixture's content key is not ready")
	}
	problems = append(problems, egressProblems(walk.plaintext, statedResultHeaders, readEgressBaseline(t))...)
	for _, problem := range problems {
		t.Error(problem)
	}
	t.Logf("%d plaintext fields observed, %d sealed bodies, %d stated headers", len(walk.plaintext), walk.sealed, len(statedResultHeaders))
}

func TestCommandResultEgressReportsASeededPlaintextField(t *testing.T) {
	root := seededResultType(t)
	walk, problems := observeResultEgress(root, encryptedResultRedactor(t.Context()))
	if len(problems) > 0 {
		t.Fatalf("seeded arm could not be observed: %q", problems)
	}
	stated := map[string]string{"SeedArm.kind": "an enum-like routing string"}

	unlisted := egressProblems(walk.plaintext, stated, nil)
	want := []string{
		"SeedArm.leak leaves bossd in plaintext under encryption_required: seal it, state it in statedResultHeaders with a reason, or baseline it for a sealing part",
		"SeedItem.note leaves bossd in plaintext under encryption_required: seal it, state it in statedResultHeaders with a reason, or baseline it for a sealing part",
	}
	if !slices.Equal(unlisted, want) {
		t.Fatalf("unlisted plaintext problems = %q, want %q", unlisted, want)
	}

	stale := egressProblems(walk.plaintext, stated, []string{"SeedArm.leak", "SeedArm.sealed_since", "SeedItem.note"})
	want = []string{"baseline entry SeedArm.sealed_since no longer leaves bossd in plaintext: remove it"}
	if !slices.Equal(stale, want) {
		t.Fatalf("stale baseline problems = %q, want %q", stale, want)
	}

	if listed := egressProblems(walk.plaintext, stated, []string{"SeedArm.leak", "SeedItem.note"}); len(listed) > 0 {
		t.Fatalf("a fully listed seeded arm still reports %q", listed)
	}
}

func seededResultType(t *testing.T) protoreflect.MessageType {
	t.Helper()
	str := func(name string, number int32) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{
			Name:   proto.String(name),
			Number: proto.Int32(number),
			Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
		}
	}
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    proto.String("seed_result.proto"),
		Package: proto.String("seed"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: proto.String("SeedItem"), Field: []*descriptorpb.FieldDescriptorProto{str("note", 1)}},
			{Name: proto.String("SeedArm"), Field: []*descriptorpb.FieldDescriptorProto{
				str("kind", 1),
				str("leak", 2),
				{
					Name:     proto.String("items"),
					Number:   proto.Int32(3),
					Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
					Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
					TypeName: proto.String(".seed.SeedItem"),
				},
			}},
			{
				Name:      proto.String("SeedResult"),
				OneofDecl: []*descriptorpb.OneofDescriptorProto{{Name: proto.String("payload")}},
				Field: []*descriptorpb.FieldDescriptorProto{{
					Name:       proto.String("seeded"),
					Number:     proto.Int32(1),
					Label:      descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
					Type:       descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
					TypeName:   proto.String(".seed.SeedArm"),
					OneofIndex: proto.Int32(0),
				}},
			},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return dynamicpb.NewMessageType(file.Messages().ByName("SeedResult"))
}

func TestEveryCommandResultFieldIsSealedOrStated_TerminalEncryption_AC299702(t *testing.T) {
	TestEveryCommandResultFieldIsSealedOrStated(t)
}
