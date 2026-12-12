package cloudrpc

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/triggerprompt"
	"google.golang.org/protobuf/proto"
)

const (
	missingTriggerKeyMessage = "organization has no content key to seal triggers"
	unreadableTriggerMessage = "existing encrypted trigger could not be opened before updating"
	mismatchedTriggerMessage = "existing trigger did not match requested organization or id"
)

type sealedTriggerLookupClient interface {
	GetTrigger(context.Context, *connect.Request[pb.GetTriggerRequest]) (*connect.Response[pb.GetTriggerResponse], error)
}

func triggerUpdateNeedsSeal(req *pb.UpdateTriggerRequest) bool {
	if req == nil {
		return false
	}
	if req.Name != nil || req.Gate != nil || req.ShouldClearGate || len(req.PayloadFields) > 0 || req.ShouldClearPayloadFields {
		return true
	}
	if l := req.GetLaunch(); l != nil && (l.GetPromptTemplate() != "" || l.GetSkillName() != "") {
		return true
	}
	return false
}

func sealTriggerFields(orgID string, fields triggerprompt.Fields, ref *pb.ContentKeyRef, identityFields []string, sealer envelope.Sealer) (*pb.SealedBody, error) {
	if err := triggerprompt.ValidateSealedFields(fields); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	trig := &pb.Trigger{
		OrganizationId: orgID,
		Name:           fields.Name,
		Launch: &pb.TriggerLaunchSettings{
			PromptTemplate: fields.PromptTemplate,
			SkillName:      fields.SkillName,
		},
	}
	if fields.GateScriptPath != "" {
		trig.Gate = &pb.TriggerGate{
			ScriptPath:     fields.GateScriptPath,
			TimeoutSeconds: fields.GateTimeoutSeconds,
		}
	}
	sealed, err := envelope.Seal(trig, ref, identityFields, sealer)
	if err != nil {
		return nil, err
	}
	return sealed.GetSealedBody(), nil
}

func sealCreateTriggerRequest(req *pb.CreateTriggerRequest, ref *pb.ContentKeyRef, identityFields []string, sealer envelope.Sealer) error {
	fields := triggerprompt.Fields{
		Name:               req.GetName(),
		PromptTemplate:     req.GetLaunch().GetPromptTemplate(),
		SkillName:          req.GetLaunch().GetSkillName(),
		GateScriptPath:     req.GetGate().GetScriptPath(),
		GateTimeoutSeconds: req.GetGate().GetTimeoutSeconds(),
		PayloadFields:      req.GetPayloadFields(),
	}
	sealedBody, err := sealTriggerFields(req.GetOrganizationId(), fields, ref, identityFields, sealer)
	if err != nil {
		return err
	}
	req.Name = ""
	if req.Launch != nil {
		req.Launch.PromptTemplate = ""
		req.Launch.SkillName = ""
	}
	if req.Gate != nil {
		if fields.GateScriptPath == "" {
			req.Gate = nil
		} else {
			req.Gate = &pb.TriggerGate{TimeoutSeconds: fields.GateTimeoutSeconds}
		}
	}
	req.SealedBody = sealedBody
	return nil
}

func (s *sealedInterceptor) lookupTrigger(ctx context.Context, orgID, id string) (*pb.Trigger, error) {
	if strings.TrimSpace(id) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	clientPtr := s.sessions.Load()
	if clientPtr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadableTriggerMessage))
	}
	lookup, ok := (*clientPtr).(sealedTriggerLookupClient)
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadableTriggerMessage))
	}
	resp, err := lookup.GetTrigger(ctx, connect.NewRequest(&pb.GetTriggerRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	tr := resp.Msg.GetTrigger()
	if tr == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("trigger not found"))
	}
	if tr.GetOrganizationId() != orgID || tr.GetId() != id {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(mismatchedTriggerMessage))
	}
	if tr.GetSealedBody() != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadableTriggerMessage))
	}
	return tr, nil
}

func isOpenedTrigger(tr *pb.Trigger) bool {
	return tr != nil && tr.GetSealedBody() == nil && strings.TrimSpace(tr.GetName()) != "" && tr.GetLaunch().GetPromptTemplate() != ""
}

func triggerUpdateSuppliesFullBody(req *pb.UpdateTriggerRequest, base *pb.Trigger) bool {
	if req == nil || req.Name == nil || strings.TrimSpace(req.GetName()) == "" {
		return false
	}
	if req.Launch == nil || req.Launch.GetPromptTemplate() == "" {
		return false
	}
	return req.ShouldClearGate || req.Gate != nil || base.GetGate() == nil
}

func (s *sealedInterceptor) sealUpdateTriggerRequest(ctx context.Context, req *pb.UpdateTriggerRequest, ref *pb.ContentKeyRef, identityFields []string, sealer envelope.Sealer) error {
	orgID := req.GetOrganizationId()
	if orgID == "" {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(orgUnresolvedMessage))
	}
	base, err := s.lookupTrigger(ctx, orgID, req.GetId())
	if err != nil {
		return err
	}
	baseOpened := isOpenedTrigger(base)
	if !baseOpened && !triggerUpdateSuppliesFullBody(req, base) {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadableTriggerMessage))
	}

	name := base.GetName()
	if req.Name != nil {
		name = req.GetName()
	}
	promptTemplate := base.GetLaunch().GetPromptTemplate()
	skillName := base.GetLaunch().GetSkillName()
	if req.Launch != nil {
		promptTemplate = req.Launch.GetPromptTemplate()
		skillName = req.Launch.GetSkillName()
	}
	payloadFields := base.GetPayloadFields()
	if req.ShouldClearPayloadFields {
		payloadFields = nil
	} else if len(req.PayloadFields) > 0 {
		payloadFields = req.PayloadFields
	}

	var gateScriptPath string
	var gateTimeout int32
	hasGate := false
	clearingGate := false
	switch {
	case req.ShouldClearGate:
		clearingGate = true
	case req.Gate != nil && req.Gate.GetScriptPath() == "" && req.Gate.GetTimeoutSeconds() == 0:
		clearingGate = true
	case req.Gate != nil:
		gateScriptPath = req.Gate.GetScriptPath()
		gateTimeout = req.Gate.GetTimeoutSeconds()
		hasGate = gateScriptPath != ""
	case !baseOpened:
		clearingGate = true
	default:
		if g := base.GetGate(); g != nil && g.GetScriptPath() != "" {
			gateScriptPath = g.GetScriptPath()
			gateTimeout = g.GetTimeoutSeconds()
			hasGate = true
		}
	}

	fields := triggerprompt.Fields{
		Name:               name,
		PromptTemplate:     promptTemplate,
		SkillName:          skillName,
		GateScriptPath:     gateScriptPath,
		GateTimeoutSeconds: gateTimeout,
		PayloadFields:      payloadFields,
	}
	sealedBody, err := sealTriggerFields(orgID, fields, ref, identityFields, sealer)
	if err != nil {
		return err
	}

	req.Name = nil
	if req.Launch != nil {
		req.Launch = proto.CloneOf(req.Launch)
		req.Launch.PromptTemplate = ""
		req.Launch.SkillName = ""
	}
	switch {
	case clearingGate:
		req.Gate = nil
		req.ShouldClearGate = true
	case req.Gate != nil && hasGate:
		req.Gate = &pb.TriggerGate{TimeoutSeconds: gateTimeout}
		req.ShouldClearGate = false
	}
	req.SealedBody = sealedBody
	return nil
}
