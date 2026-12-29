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
	sealedScope        contentkeys.Scope
	keepErrorText      bool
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
		mode = targetModeProto(resolved, encryptionRequired(r.client.cloudControl))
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
	case *pb.AgentChat:
		r.sealAgentChat(ctx, value)
		return true
	case *pb.ChatStatusDelta:
		r.sealChatStatus(ctx, value)
		return true
	case *pb.HumanTaskNotice:
		r.sealHumanTaskNotice(ctx, value)
		return true
	case *pb.CommandResult:
		r.sealResultError(ctx, value)
		return false
	case *pb.SealedCommandError:
		scope, known := r.errorScope(ctx)
		sealContent(r, value, scope, known, commandErrorIdentityFields)
		return true
	case *pb.PeerMessage:
		// The mover seals its own messages. One that is not sealed never leaves.
		value.SentAt, value.Request, value.Answer = nil, nil, nil
		return true
	case *pb.GetChatTranscriptResponse:
		if r.scopePrivate(ctx) {
			value.Messages = nil
			value.FinalAssistantText = ""
			value.Reason = ""
			value.HeldReplies = nil
			value.CanHoldReplies = false
			value.AgentOptions, value.AgentLimit = nil, nil
			value.SealedBody = nil
			withoutRevision(value)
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
	// A withdrawn reply. One on a transcript is sealed with the transcript.
	case *pb.HeldReply:
		if r.scopePrivate(ctx) {
			value.Text = ""
			value.Attachments = nil
			value.Reason = ""
			value.SealedBody = nil
			return true
		}
		sealResultContent(ctx, r, value, heldReplyIdentityFields)
		return true
	case *pb.ChatFilePart:
		if r.scopePrivate(ctx) {
			value.Data = nil
			value.SealedBody = nil
			return true
		}
		sealResultContent(ctx, r, value, chatFileIdentityFields)
		return true
	case *pb.TrackerIssue:
		if r.scopePrivate(ctx) {
			value.Title = ""
			value.Description = ""
			value.BranchName = ""
			value.Url = ""
			value.State = ""
			value.ExistingBranch = ""
			value.SealedBody = nil
			return true
		}
		// No dated apiversion bump: ProxyListTrackerIssues relays the items
		// unchanged and bosso holds no content key, so no transform can restore
		// a sealed title for an older client. The web and hosted MCP gateway
		// deploy with bosso and open them; the Mac and iOS cloud backends open
		// them too but are still refused this procedure. A web tab loaded before
		// the deploy shows each issue's key and no title until it reloads. bossd
		// installs separately, so an older bossd keeps these fields on the
		// header, where the openers keep them. A gateway not yet
		// redeployed shows keys only.
		// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
		sealResultContent(ctx, r, value, trackerIssueIdentityFields)
		return true
	// No dated apiversion bump for timeline steps, serve results and check
	// snapshots: the bosso proxy handlers relay them unchanged and hold no
	// content key, so no transform can restore plaintext. Web and the hosted
	// MCP gateway deploy with bosso and open them; older CLI and Mac app
	// releases show empty step text, serve links and check details, which is
	// the intended fail-closed result.
	// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
	case *pb.TimelineStep:
		sealResultContent(ctx, r, value, timelineStepIdentityFields)
		return true
	case *pb.CheckSnapshot:
		sealResultContent(ctx, r, value, checkSnapshotIdentityFields)
		return true
	case *pb.SessionServe:
		if r.scopePrivate(ctx) {
			value.ServiceLinks = nil
			value.LastError = ""
			value.SealedBody = nil
			return true
		}
		sealResultContent(ctx, r, value, sessionServeIdentityFields)
		return true
	case *pb.PRSummary:
		if r.scopePrivate(ctx) {
			value.Title = ""
			value.Author = ""
			value.CommitAuthors = nil
			value.SealedBody = nil
			return true
		}
		// No dated apiversion bump: ProxyListRepoPRs relays PRSummary items
		// unchanged to the web and hosted MCP gateway (co-deployed with bosso)
		// and the version-skewed CLI. bosso holds no content key, so no server
		// transform can re-open a sealed body for an older client. sealed_body
		// is additive, so older clients show empty titles, authors, and commit
		// authors until upgraded, which is the intended fail-closed behavior.
		// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
		scope, known := r.resultScope(ctx)
		sealContent(r, value, scope, known, prSummaryIdentityFields)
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
		if r.mode(ctx, value.GetRepoId()) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
			value.Prompt = ""
			value.GateCommand = ""
			value.SealedBody = nil
			return true
		}
		// No dated apiversion bump: the bosso cron handlers are unchanged; bossd
		// decides to seal and no transform can restore plaintext bosso cannot
		// read. Web and the hosted MCP gateway are co-deployed with bosso; the
		// CLI and Mac app are version-skewed, so older releases see an empty
		// prompt, and bossd refuses an empty prompt on update so a stale edit
		// cannot wipe it.
		// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
		scope, known := r.client.repoContentScope(ctx, value.GetRepoId())
		sealContent(r, value, scope, known, cronJobIdentityFields)
		return true
	case *pb.Note:
		if r.mode(ctx, value.GetRepoId()) == pb.CloudControl_CLOUD_CONTROL_PRIVATE {
			value.Body = ""
			value.SealedBody = nil
			return true
		}
		scope, known := r.client.repoContentScope(ctx, value.GetRepoId())
		sealContent(r, value, scope, known, noteIdentityFields)
		return true
	case *pb.AgentAccount:
		r.sealAgentAccount(value)
		return true
	case *pb.AgentAccountUsageReport:
		r.sealAgentAccountUsageReport(value)
		return true
	case *pb.UpdateRepoResponse:
		if repo := value.GetRepo(); repo != nil {
			repo.LocalPath = ""
			repo.WorktreeBaseDir = ""
		}
		return false
	case *pb.AgentSignIn:
		r.sealAgentSignIn(value)
		return true
	case *pb.RepairDoctorCheck:
		// No dated apiversion bump: ProxyRepairDoctor forwards sealed_body
		// unchanged; bosso holds no content key, so no transform can restore
		// plaintext for older clients. Web and the hosted MCP gateway deploy
		// with bosso; older CLI releases ignore sealed_body and see empty
		// details, which is the intended fail-closed result.
		// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
		r.sealRepairDoctorCheck(value)
		return true
	case *pb.RepairLogSnapshot:
		// No dated apiversion bump: ProxyRepairDoctor forwards sealed_body
		// unchanged and labels multi-daemon logs with the additive hostname
		// header; bosso holds no content key, so older CLI releases see empty
		// paths and head lines, which is the intended fail-closed result.
		// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
		r.sealRepairLogSnapshot(value)
		return true
	case *pb.Repo:
		redactRepo(value)
		// No dated apiversion bump: the bosso repo handlers are unchanged; bossd
		// decides to seal and bosso holds no content key, so no transform can
		// restore plaintext scripts for an older client. Web and the hosted MCP
		// gateway are co-deployed with bosso and open the body; older CLI and Mac
		// app releases see empty scripts.
		// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
		scope, known := r.client.repoContentScope(ctx, value.GetId())
		sealContent(r, value, scope, known, repoIdentityFields)
		return true
	case *pb.RepoSettings:
		r.sealRepoSettings(ctx, value)
		return true
	case *pb.RepoSetupField:
		scope, known := r.resultScope(ctx)
		sealContent(r, value, scope, known, repoSetupFieldIdentityFields)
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
	// A sealed proof page's key rides in the URL fragment, and synced sessions never
	// carry it. The pull request comment and check run do: see
	// docs/security/terminal-encryption.md section 12.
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

// prSummaryAuthorProtected reports whether PRSummary.author leaves bossd
// blanked or sealed for repoID, so an upstream query.author filter would act
// as an oracle against plaintext authors.
func (c *StreamClient) prSummaryAuthorProtected(ctx context.Context, repoID string) bool {
	r := c.newCloudRedactor()
	r.scope = []string{repoID}
	if r.scopePrivate(ctx) {
		return true
	}
	scope, known := r.resultScope(ctx)
	_, _, _, redact := r.sealingKey(scope, known)
	return redact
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

func redactRepo(value *pb.Repo) {
	value.HasLinearApiKey = value.HasLinearApiKey || value.LinearApiKey != ""
	value.HasSentryApiKey = value.HasSentryApiKey || value.SentryApiKey != ""
	value.LinearApiKey = ""
	value.SentryApiKey = ""
}

func (r *cloudRedactor) sealRepoSettings(ctx context.Context, settings *pb.RepoSettings) {
	scope, known := r.client.repoContentScope(ctx, settings.GetId())
	key, ref, ready, redact := r.sealingKey(scope, known)
	if !redact {
		return
	}
	projection := &pb.Repo{Id: settings.GetId(), SetupScript: settings.SetupScript, ServeScript: settings.ServeScript, MergeRules: settings.GetMergeRules(), SealedBody: settings.GetSealedBody()}
	sealed := sealEgress(projection, repoIdentityFields, key, ref, ready)
	settings.SetupScript = nil
	settings.ServeScript = nil
	settings.MergeRules = nil
	settings.SealedBody = sealed.GetSealedBody()
}

func withoutFragment(rawURL string) string {
	before, _, _ := strings.Cut(rawURL, "#")
	return before
}
