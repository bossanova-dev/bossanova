package upstream

import (
	"context"
	"errors"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const sealedCommandRefusal = "this machine could not open the command's sealed content"

func advertisedCapabilities() []string {
	return []string{daemoncaps.SealedCommandBodies, daemoncaps.SealedUserCommands, daemoncaps.SealedNoteCommands, daemoncaps.SessionPools, daemoncaps.AgentAccountUpstreamPool, daemoncaps.CronTargetChat}
}

var errSealedCommand = errors.New("sealed command body cannot be opened")

type unopenedSealedCommandKey struct{}

type sealedArm struct {
	as                   protoreflect.MessageType
	fields               []string
	fanout               bool
	userScoped           bool
	allowUnopenedHeaders bool
}

var sealedArms = map[protoreflect.FullName]sealedArm{
	"bossanova.v1.BroadcastCommand":              {as: (&pb.BroadcastEgress{}).ProtoReflect().Type(), fields: broadcastIdentityFields, fanout: true},
	"bossanova.v1.CreateSessionCommand":          {as: (&pb.ProxyCreateSessionRequest{}).ProtoReflect().Type(), fields: []string{"repo_id"}},
	"bossanova.v1.SendChatMessageCommand":        {as: (&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type(), fields: []string{"agent_session_id"}},
	"bossanova.v1.AnswerChatQuestionCommand":     {as: (&pb.ProxyAnswerChatQuestionRequest{}).ProtoReflect().Type(), fields: []string{"agent_session_id", "question_id"}},
	"bossanova.v1.AnswerHumanTaskCommand":        {as: (&pb.ProxyAnswerHumanTaskRequest{}).ProtoReflect().Type(), fields: []string{"agent_session_id", "human_task_id"}},
	"bossanova.v1.CreateCronJobCommand":          {as: (&pb.ProxyCreateCronJobRequest{}).ProtoReflect().Type(), fields: []string{"repo_id"}},
	"bossanova.v1.UpdateCronJobCommand":          {as: (&pb.ProxyUpdateCronJobRequest{}).ProtoReflect().Type(), fields: []string{"id"}},
	"bossanova.v1.CreateNoteCommand":             {as: (&pb.ProxyCreateNoteRequest{}).ProtoReflect().Type(), fields: []string{"repo_id"}},
	"bossanova.v1.UpdateNoteCommand":             {as: (&pb.ProxyUpdateNoteRequest{}).ProtoReflect().Type(), fields: []string{"id"}},
	"bossanova.v1.AddAgentAccountCommand":        {as: (&pb.ProxyAddAgentAccountRequest{}).ProtoReflect().Type(), fields: []string{"provider"}, userScoped: true},
	"bossanova.v1.UpdateAgentAccountCommand":     {as: (&pb.ProxyUpdateAgentAccountRequest{}).ProtoReflect().Type(), fields: []string{"id"}, userScoped: true},
	"bossanova.v1.SaveAgentCommand":              {as: (&pb.ProxySaveAgentRequest{}).ProtoReflect().Type(), fields: []string{"name"}, userScoped: true},
	"bossanova.v1.ApplyAgentAccountUsageCommand": {as: (&pb.AgentAccountUsageReport{}).ProtoReflect().Type(), fields: nil, userScoped: true, allowUnopenedHeaders: true},
}

func hasSealedBody(cmd *pb.OrchestratorCommand) bool {
	if cmd == nil {
		return false
	}
	msg := cmd.ProtoReflect()
	field := msg.WhichOneof(msg.Descriptor().Oneofs().ByName("cmd"))
	if field == nil || field.Message() == nil || !envelope.IsSealedRoot(field.Message()) {
		return false
	}
	return msg.Get(field).Message().Has(field.Message().Fields().ByName(envelope.SealedBodyFieldName))
}

func (c *StreamClient) openSealedCommand(ctx context.Context, cmd *pb.OrchestratorCommand, encRequired bool) (context.Context, *pb.OrchestratorCommand, *pb.DaemonEvent) {
	msg := cmd.ProtoReflect()
	field := msg.WhichOneof(msg.Descriptor().Oneofs().ByName("cmd"))
	if field == nil || field.Message() == nil || !envelope.IsSealedRoot(field.Message()) {
		return ctx, cmd, nil
	}
	if !msg.Get(field).Message().Has(field.Message().Fields().ByName(envelope.SealedBodyFieldName)) {
		if create := cmd.GetCreateSession(); create != nil && create.GetTrackerIssue().GetSealedBody() != nil {
			return c.openNestedTrackerIssue(ctx, cmd)
		}
		return ctx, cmd, nil
	}
	switch field.Message().FullName() {
	case "bossanova.v1.LaunchTriggerSessionCommand", "bossanova.v1.RunTriggerGateCommand",
		// The mover opens it, since it answers with one of its own.
		"bossanova.v1.PeerMessage":
		return ctx, cmd, nil
	}
	opened := proto.CloneOf(cmd)
	nextCtx, err := c.openArm(ctx, opened.ProtoReflect().Mutable(field).Message().Interface())
	if err != nil {
		if spec, ok := sealedArms[field.Message().FullName()]; ok && spec.allowUnopenedHeaders {
			return context.WithValue(ctx, unopenedSealedCommandKey{}, true), cmd, nil
		}
		c.logger.Warn().Err(err).Str("command_id", cmd.GetCommandId()).Str("command_type", string(field.Name())).Msg("sealed command body refused")
		if encRequired {
			return ctx, cmd, c.deviceVerificationRefusal(cmd.GetCommandId())
		}
		return ctx, cmd, commandErrCode(cmd.GetCommandId(), sealedCommandRefusal, pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION)
	}
	if d, ok := signerDecisionFromContext(nextCtx); ok && !signerMayRunCommand(d, opened) {
		return ctx, cmd, signerAccessRefusal(cmd, d)
	}
	return context.WithValue(nextCtx, sealedCommandKey{}, true), opened, nil
}

func sealedBodyKeyRef(wire *pb.SealedBody) contentkey.KeyRef {
	return contentkey.KeyRef{
		ScopeKind: contentkey.ScopeKind(wire.GetKeyRef().GetScopeKind()),
		ScopeID:   wire.GetKeyRef().GetScopeId(),
		Version:   wire.GetKeyRef().GetKeyVersion(),
	}
}

func (c *StreamClient) resultRepoScopeKey(ctx context.Context, wire *pb.SealedBody) ([]byte, contentkey.KeyRef, error) {
	if c.contentKeys == nil {
		return nil, contentkey.KeyRef{}, errSealedCommand
	}
	ref := sealedBodyKeyRef(wire)
	repos, _ := ctx.Value(resultScopeKey{}).([]string)
	if len(repos) != 1 {
		return nil, contentkey.KeyRef{}, errSealedCommand
	}
	scope, ok := c.repoContentScope(ctx, repos[0])
	if !ok || !ref.Valid() || ref.ScopeKind != scope.Kind || ref.ScopeID != scope.ID {
		return nil, contentkey.KeyRef{}, errSealedCommand
	}
	key, ok := c.contentKeys.Key(ref)
	if !ok {
		return nil, contentkey.KeyRef{}, errSealedCommand
	}
	return key, ref, nil
}

func (c *StreamClient) openNestedTrackerIssue(ctx context.Context, cmd *pb.OrchestratorCommand) (context.Context, *pb.OrchestratorCommand, *pb.DaemonEvent) {
	issue := cmd.GetCreateSession().GetTrackerIssue()
	key, _, err := c.resultRepoScopeKey(ctx, issue.GetSealedBody())
	if err == nil {
		defer clear(key)
		var openedIssue *pb.TrackerIssue
		openedIssue, err = envelope.Open(issue, trackerIssueIdentityFields, cloudBodySealer{key: key})
		if err == nil {
			opened := proto.CloneOf(cmd)
			opened.GetCreateSession().TrackerIssue = openedIssue
			return ctx, opened, nil
		}
	}
	c.logger.Warn().Err(err).Str("command_id", cmd.GetCommandId()).Str("command_type", "create_session").Msg("nested sealed tracker issue refused")
	return ctx, cmd, commandErrCode(cmd.GetCommandId(), sealedCommandRefusal, pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION)
}

func (c *StreamClient) openArm(ctx context.Context, arm proto.Message) (context.Context, error) {
	spec, ok := sealedArms[arm.ProtoReflect().Descriptor().FullName()]
	if !ok || c.contentKeys == nil {
		return ctx, errSealedCommand
	}
	body := arm.ProtoReflect().Get(arm.ProtoReflect().Descriptor().Fields().ByName(envelope.SealedBodyFieldName)).Message().Interface()
	wire, _ := body.(*pb.SealedBody)
	var (
		key []byte
		ref contentkey.KeyRef
		err error
	)
	if spec.fanout || spec.userScoped || envelope.ScopeOf(arm.ProtoReflect().Descriptor()) == pb.SealScope_SEAL_SCOPE_USER {
		ref = sealedBodyKeyRef(wire)
		if !ref.Valid() {
			return ctx, errSealedCommand
		}
		if !spec.fanout {
			userScope, ok := c.contentKeys.UserScope()
			if !ok || ref.ScopeKind != contentkey.ScopeUser || ref.ScopeID != userScope.ID {
				return ctx, errSealedCommand
			}
		}
		key, ok = c.contentKeys.Key(ref)
		if !ok {
			return ctx, errSealedCommand
		}
	} else {
		key, ref, err = c.resultRepoScopeKey(ctx, wire)
		if err != nil {
			return ctx, err
		}
	}
	defer clear(key)
	if err := envelope.OpenAs(arm, spec.as, spec.fields, cloudBodySealer{key: key}); err != nil {
		return ctx, err
	}
	scope := contentkeys.Scope{Kind: ref.ScopeKind, ID: ref.ScopeID}
	ctx = context.WithValue(ctx, sealedCommandScopeKey{}, scope)
	if spec.fanout {
		if !c.allowsUnscopedFanout(arm, scope) {
			ctx = c.narrowCloudRepoScope(ctx, scope)
		}
	}
	return ctx, nil
}

// allowsUnscopedFanout lets operator-issued broadcasts sealed under this
// daemon owner's own user key reach any cloud-allowed repo on the daemon.
func (c *StreamClient) allowsUnscopedFanout(arm proto.Message, scope contentkeys.Scope) bool {
	bc, ok := arm.(*pb.BroadcastCommand)
	if !ok || bc.GetOriginChatId() != "" {
		return false
	}
	userScope, ok := c.contentKeys.UserScope()
	return ok && scope == userScope
}

func (c *StreamClient) narrowCloudRepoScope(ctx context.Context, scope contentkeys.Scope) context.Context {
	return domain.WithCloudRepoCheck(ctx, func(checkCtx context.Context, repoID string) bool {
		if !c.cloudRepoAllowed(checkCtx, repoID) {
			return false
		}
		// A repository with no origin is the owner's own, but a sealed fan-out
		// only reaches repositories placed by their origin.
		target, ok := c.repoTarget(checkCtx, repoID)
		if !ok || target.OriginURL == "" {
			return false
		}
		repoScope, ok := c.repoContentScope(checkCtx, repoID)
		return ok && repoScope == scope
	})
}

func (c *StreamClient) repoContentScope(ctx context.Context, repoID string) (contentkeys.Scope, bool) {
	scope, ok := c.repoSessionScope(ctx, repoID)
	return scope.Scope, ok
}

// repoSessionScope is the scope of a registered repository. One that cannot be
// looked up has none, which is not the same as one that has no origin.
func (c *StreamClient) repoSessionScope(ctx context.Context, repoID string) (contentkeys.SessionScope, bool) {
	target, ok := c.repoTarget(ctx, repoID)
	if !ok || c.contentKeys == nil {
		return contentkeys.SessionScope{}, false
	}
	if target.OriginURL == "" {
		return c.contentKeys.PersonalScope()
	}
	return c.contentKeys.SessionScope("", target.OriginURL)
}

func (c *StreamClient) repoTarget(ctx context.Context, repoID string) (CommandTargetObject, bool) {
	if repoID == "" || c.targetObjects == nil {
		return CommandTargetObject{}, false
	}
	target, err := c.targetObjects.GetTarget(ctx, "repo", repoID)
	return target, err == nil && target.RepoID == repoID
}
