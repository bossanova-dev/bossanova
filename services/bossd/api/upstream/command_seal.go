package upstream

import (
	"context"
	"errors"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const sealedCommandRefusal = "this machine could not open the command's sealed content"

var errSealedCommand = errors.New("sealed command body cannot be opened")

type sealedArm struct {
	as     protoreflect.MessageType
	fields []string
}

var sealedArms = map[protoreflect.FullName]sealedArm{
	"bossanova.v1.CreateSessionCommand":      {(&pb.ProxyCreateSessionRequest{}).ProtoReflect().Type(), []string{"repo_id"}},
	"bossanova.v1.SendChatMessageCommand":    {(&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type(), []string{"agent_session_id"}},
	"bossanova.v1.AnswerChatQuestionCommand": {(&pb.ProxyAnswerChatQuestionRequest{}).ProtoReflect().Type(), []string{"agent_session_id", "question_id"}},
	"bossanova.v1.CreateCronJobCommand":      {(&pb.ProxyCreateCronJobRequest{}).ProtoReflect().Type(), []string{"repo_id"}},
	"bossanova.v1.UpdateCronJobCommand":      {(&pb.ProxyUpdateCronJobRequest{}).ProtoReflect().Type(), []string{"id"}},
}

func (c *StreamClient) openSealedCommand(ctx context.Context, cmd *pb.OrchestratorCommand) (context.Context, *pb.OrchestratorCommand, *pb.DaemonEvent) {
	msg := cmd.ProtoReflect()
	field := msg.WhichOneof(msg.Descriptor().Oneofs().ByName("cmd"))
	if field == nil || field.Message() == nil || !envelope.IsSealedRoot(field.Message()) {
		return ctx, cmd, nil
	}
	if !msg.Get(field).Message().Has(field.Message().Fields().ByName(envelope.SealedBodyFieldName)) {
		return ctx, cmd, nil
	}
	opened := proto.CloneOf(cmd)
	if err := c.openArm(ctx, opened.ProtoReflect().Mutable(field).Message().Interface()); err != nil {
		c.logger.Warn().Str("command_id", cmd.GetCommandId()).Str("command_type", string(field.Name())).Msg("sealed command body refused")
		return ctx, cmd, commandErrCode(cmd.GetCommandId(), sealedCommandRefusal, pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION)
	}
	if teammate, _ := ctx.Value(teammateCommandKey{}).(bool); teammate && !daemoncaps.TeammateMayRun(opened) {
		return ctx, cmd, teammateRefusal(cmd)
	}
	return context.WithValue(ctx, sealedCommandKey{}, true), opened, nil
}

func (c *StreamClient) openArm(ctx context.Context, arm proto.Message) error {
	spec, ok := sealedArms[arm.ProtoReflect().Descriptor().FullName()]
	if !ok || c.contentKeys == nil {
		return errSealedCommand
	}
	repos, _ := ctx.Value(resultScopeKey{}).([]string)
	if len(repos) != 1 {
		return errSealedCommand
	}
	scope, ok := c.repoContentScope(ctx, repos[0])
	if !ok {
		return errSealedCommand
	}
	body := arm.ProtoReflect().Get(arm.ProtoReflect().Descriptor().Fields().ByName(envelope.SealedBodyFieldName)).Message().Interface()
	wire, _ := body.(*pb.SealedBody)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(wire.GetKeyRef().GetScopeKind()), ScopeID: wire.GetKeyRef().GetScopeId(), Version: wire.GetKeyRef().GetKeyVersion()}
	if ref.ScopeKind != scope.Kind || ref.ScopeID != scope.ID {
		return errSealedCommand
	}
	key, ok := c.contentKeys.Key(ref)
	if !ok {
		return errSealedCommand
	}
	defer clear(key)
	return envelope.OpenAs(arm, spec.as, spec.fields, cloudBodySealer{key: key})
}

func (c *StreamClient) repoContentScope(ctx context.Context, repoID string) (contentkeys.Scope, bool) {
	if repoID == "" || c.targetObjects == nil || c.contentKeys == nil {
		return contentkeys.Scope{}, false
	}
	target, err := c.targetObjects.GetTarget(ctx, "repo", repoID)
	if err != nil || target.RepoID != repoID || target.OriginURL == "" {
		return contentkeys.Scope{}, false
	}
	scope, ok := c.contentKeys.SessionScope("", target.OriginURL)
	return scope.Scope, ok
}
