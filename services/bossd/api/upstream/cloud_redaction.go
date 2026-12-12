package upstream

import (
	"context"
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type cloudRedactor struct {
	client             *StreamClient
	encryptionRequired bool
	modes              map[string]pb.CloudControl
	sessions           map[string]string
	sessionScopes      map[string]contentkeys.SessionScope
	scope              []string
	sealedCommand      bool
	sealedScope        contentkeys.Scope
	registered         map[string]struct{}
}

func (c *StreamClient) newCloudRedactor() *cloudRedactor {
	return &cloudRedactor{
		client:             c,
		encryptionRequired: encryptionRequired(c.cloudControl),
		modes:              make(map[string]pb.CloudControl),
		sessions:           make(map[string]string),
		sessionScopes:      make(map[string]contentkeys.SessionScope),
	}
}

func (r *cloudRedactor) mode(ctx context.Context, repoID string) pb.CloudControl {
	if repoID == "" {
		return pb.CloudControl_CLOUD_CONTROL_PRIVATE
	}
	if mode, ok := r.modes[repoID]; ok {
		return mode
	}
	if !r.repoRegistered(ctx, repoID) {
		r.modes[repoID] = pb.CloudControl_CLOUD_CONTROL_PRIVATE
		return pb.CloudControl_CLOUD_CONTROL_PRIVATE
	}
	mode := pb.CloudControl_CLOUD_CONTROL_READ_ONLY
	if r.client.cloudControl != nil {
		resolved, _ := r.client.cloudControl.RepoMode(ctx, repoID)
		mode = targetModeProto(resolved)
	}
	r.modes[repoID] = mode
	return mode
}

func (r *cloudRedactor) sessionRepo(ctx context.Context, id string) string {
	if repo, ok := r.sessions[id]; ok {
		return repo
	}
	if r.client.targetObjects != nil {
		object, err := r.client.targetObjects.GetTarget(ctx, "session", id)
		if err == nil {
			r.sessions[id] = object.RepoID
			return object.RepoID
		}
	}
	return ""
}

func (r *cloudRedactor) redactForCloud(ctx context.Context, obj proto.Message) {
	if obj == nil || !obj.ProtoReflect().IsValid() {
		return
	}
	if r.redactContent(ctx, obj) {
		return
	}
	switch value := obj.(type) {
	case *pb.DaemonSnapshot:
		// RepoIds are origin URLs for webhook routing; the per-repo modes name
		// the registered repositories by the database id sessions carry.
		if value.RepoCloudControls != nil {
			ids := make([]string, 0, len(value.GetRepoCloudControls()))
			for _, entry := range value.GetRepoCloudControls() {
				ids = append(ids, entry.GetRepoId())
			}
			r.registerRepos(ids)
		}
		for _, session := range value.GetSessions() {
			r.sessions[session.GetId()] = session.GetRepoId()
		}
	}
	msg := obj.ProtoReflect()
	msg.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Message() == nil || field.IsMap() {
			return true
		}
		if field.IsList() {
			list := value.List()
			for i := 0; i < list.Len(); i++ {
				r.redactForCloud(ctx, list.Get(i).Message().Interface())
			}
		} else {
			r.redactForCloud(ctx, value.Message().Interface())
		}
		return true
	})
}

func (r *cloudRedactor) redactContent(ctx context.Context, obj proto.Message) bool {
	switch value := obj.(type) {
	case *pb.SessionDelta:
		r.redactSessionDeltaWebhookPlaintext(ctx, value)
		return false
	case *pb.Session:
		r.redactSession(ctx, value)
		return true
	case *pb.AgentChatMetadata:
		if r.mode(ctx, r.sessionRepo(ctx, value.GetSessionId())) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
			value.LastMessagePreview = ""
		}
		r.sealChat(ctx, value)
		return true
	case *pb.ChatStatusDelta:
		r.sealChatStatus(ctx, value)
		return true
	case *pb.CommandResult:
		r.sealResultError(ctx, value)
		return false
	case *pb.SealedCommandError:
		scope, known := r.errorScope(ctx)
		sealContent(r, value, scope, known, commandErrorIdentityFields)
		return true
	case *pb.GetChatTranscriptResponse:
		if r.scopePrivate(ctx) {
			value.Messages = nil
			value.FinalAssistantText = ""
			value.Reason = ""
			value.SealedBody = nil
			return true
		}
		// No dated apiversion bump: ProxyGetChatTranscript's bosso handler is
		// unchanged; bossd decides to seal and no transform or handler gate can
		// restore plaintext bosso cannot read. Web and the hosted MCP gateway
		// are co-deployed with bosso; the CLI and Mac app are version-skewed,
		// so older CLI and Mac app releases see an empty transcript, which is
		// the intended fail-closed result.
		// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
		r.sealTranscript(ctx, value)
		return true
	case *pb.TrackerIssue:
		if r.encryptionRequired || r.scopePrivate(ctx) {
			value.Description = ""
			value.SealedBody = nil
		}
		// No client opens a sealed issue, and a create sends the listed issue back
		// as is, so a sealed description would vanish from the session's plan.
		return true
	case *pb.GitHubCallback:
		repo := r.chatRepo(ctx, value.GetTargetChatId())
		if r.mode(ctx, repo) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
			value.Message = ""
		}
		scope, known := r.client.repoContentScope(ctx, repo)
		sealContent(r, value, scope, known, callbackIdentityFields)
		return true
	case *pb.BroadcastEgress:
		r.redactBroadcast(ctx, value)
		return true
	case *pb.CronJob:
		if r.encryptionRequired || r.mode(ctx, value.GetRepoId()) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
			value.Prompt = ""
			value.GateCommand = ""
			value.SealedBody = nil
		}
		// No client opens a sealed cron job yet, and an edit needs the prompt it shows.
		return true
	case *pb.Note:
		if r.encryptionRequired || r.mode(ctx, value.GetRepoId()) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
			value.Body = ""
		}
		return true
	case *pb.AgentAccount:
		r.sealAgentAccount(value)
		return true
	case *pb.AgentAccountUsageReport:
		r.sealAgentAccountUsageReport(value)
		return true
	}
	return false
}

func (r *cloudRedactor) redactSession(ctx context.Context, value *pb.Session) {
	r.sessions[value.GetId()] = value.GetRepoId()
	mode := r.mode(ctx, value.GetRepoId())
	if value.GetSealedBody() != nil && value.GetCloudControl() != mode {
		value.SealedBody = nil
	}
	// A repo-less session (a delete delta) has no effective mode to publish.
	if value.GetRepoId() != "" {
		value.CloudControl = mode
	}
	// A sealed proof page's key rides in the URL fragment and never reaches bosso.
	value.PrProofUrl = withoutFragment(value.GetPrProofUrl())
	for _, att := range []*pb.SessionAttention{value.GetAttention(), value.GetVerifyPark()} {
		if att != nil {
			att.ProofUrl = withoutFragment(att.GetProofUrl())
		}
	}
	if mode == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
		value.Plan = ""
		value.ServiceLinks = nil
		value.ServeError = ""
	}
	r.sealSession(ctx, value)
}

func (r *cloudRedactor) redactBroadcast(ctx context.Context, value *pb.BroadcastEgress) {
	mode := cloudControlProto(r.client.cloudControl)
	var repo string
	if value.GetOriginChatId() != "" {
		repo = r.chatRepo(ctx, value.GetOriginChatId())
		mode = r.mode(ctx, repo)
	}
	private := mode == pb.CloudControl_CLOUD_CONTROL_PRIVATE
	if private {
		value.Message = ""
	}
	r.sealBroadcast(ctx, value, repo, private)
}

func (r *cloudRedactor) scopePrivate(ctx context.Context) bool {
	if len(r.scope) == 0 {
		return true
	}
	for _, repo := range r.scope {
		if r.mode(ctx, repo) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
			return true
		}
	}
	return false
}

func (r *cloudRedactor) chatRepo(ctx context.Context, id string) string {
	if r.client.targetObjects != nil {
		object, err := r.client.targetObjects.GetTarget(ctx, "chat", id)
		if err == nil {
			return object.RepoID
		}
	}
	return ""
}

func (r *cloudRedactor) session(ctx context.Context, session *pb.Session) *pb.Session {
	cloned := proto.CloneOf(session)
	r.redactForCloud(ctx, cloned)
	return cloned
}
func (r *cloudRedactor) chat(ctx context.Context, chat *pb.AgentChatMetadata) *pb.AgentChatMetadata {
	cloned := proto.CloneOf(chat)
	r.redactForCloud(ctx, cloned)
	return cloned
}

func (r *cloudRedactor) registerRepos(ids []string) {
	r.registered = make(map[string]struct{}, len(ids))
	for _, id := range ids {
		r.registered[id] = struct{}{}
	}
}

func (r *cloudRedactor) repoRegistered(ctx context.Context, id string) bool {
	if r.registered != nil {
		if _, ok := r.registered[id]; !ok {
			return false
		}
	}
	if r.client.targetObjects != nil {
		object, err := r.client.targetObjects.GetTarget(ctx, "repo", id)
		return err == nil && object.RepoID == id
	}
	return true
}

func withoutFragment(rawURL string) string {
	before, _, _ := strings.Cut(rawURL, "#")
	return before
}
