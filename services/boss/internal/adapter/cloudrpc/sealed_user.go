package cloudrpc

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

const unreadablePersonalRecordMessage = "existing encrypted settings could not be opened before updating"

type sealedPersonalStoreLookupClient interface {
	ListSavedViews(context.Context, *connect.Request[pb.ListSavedViewsRequest]) (*connect.Response[pb.ListSavedViewsResponse], error)
	GetUserPreferences(context.Context, *connect.Request[pb.GetUserPreferencesRequest]) (*connect.Response[pb.GetUserPreferencesResponse], error)
}

func sealCreateSavedViewRequest(req *pb.CreateSavedViewRequest, ref *pb.ContentKeyRef, sealer envelope.Sealer) error {
	view := &pb.SavedView{
		Name:        req.GetName(),
		Description: req.GetDescription(),
		Filter:      proto.CloneOf(req.GetFilter()),
		Display:     proto.CloneOf(req.GetDisplay()),
	}
	sealed, err := envelope.Seal(view, ref, nil, sealer)
	if err != nil {
		return err
	}
	proto.Reset(req)
	req.SealedBody = sealed.GetSealedBody()
	return nil
}

func mergeSavedViewPatch(req *pb.UpdateSavedViewRequest, base *pb.SavedView) *pb.SavedView {
	merged := proto.CloneOf(base)
	if merged == nil {
		merged = &pb.SavedView{}
	}
	if req.Name != nil {
		merged.Name = req.GetName()
	}
	if req.Description != nil {
		merged.Description = req.GetDescription()
	}
	if req.Filter != nil {
		merged.Filter = proto.CloneOf(req.GetFilter())
	}
	if req.Display != nil {
		merged.Display = proto.CloneOf(req.GetDisplay())
	}
	return merged
}

func mergeUserPreferencesPatch(req *pb.UpdateUserPreferencesRequest, base *pb.UserPreferences) *pb.UserPreferences {
	merged := proto.CloneOf(base)
	if merged == nil {
		merged = &pb.UserPreferences{}
	}
	if req.Theme != nil {
		merged.Theme = req.GetTheme()
	}
	if req.SessionOpenTarget != nil {
		merged.SessionOpenTarget = req.GetSessionOpenTarget()
	}
	if req.SessionsLayout != nil {
		merged.SessionsLayout = req.GetSessionsLayout()
	}
	if req.IsIdleShown != nil {
		merged.IsIdleShown = req.GetIsIdleShown()
	}
	if req.PinnedActions != nil {
		merged.PinnedActions = slices.Clone(req.GetPinnedActions().GetActions())
	}
	if req.IsNotifyAllOrgs != nil {
		merged.IsNotifyAllOrgs = req.GetIsNotifyAllOrgs()
	}
	if req.SessionsDisplay != nil {
		merged.SessionsDisplay = proto.CloneOf(req.GetSessionsDisplay())
	}
	if req.DefaultSessionsDisplay != nil {
		merged.DefaultSessionsDisplay = proto.CloneOf(req.GetDefaultSessionsDisplay())
	}
	return merged
}

func (s *sealedInterceptor) lookupSavedView(ctx context.Context, id string) (*pb.SavedView, error) {
	if id == "" {
		return nil, nil
	}
	clientPtr := s.sessions.Load()
	if clientPtr == nil {
		return nil, nil
	}
	lookup, ok := (*clientPtr).(sealedPersonalStoreLookupClient)
	if !ok {
		return nil, nil
	}
	resp, err := lookup.ListSavedViews(ctx, connect.NewRequest(&pb.ListSavedViewsRequest{}))
	if err != nil {
		return nil, err
	}
	for _, view := range resp.Msg.GetViews() {
		if view.GetId() == id {
			if view.GetSealedBody() != nil {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadablePersonalRecordMessage))
			}
			return view, nil
		}
	}
	return nil, nil
}

func (s *sealedInterceptor) lookupUserPreferences(ctx context.Context) (*pb.UserPreferences, error) {
	clientPtr := s.sessions.Load()
	if clientPtr == nil {
		return nil, nil
	}
	lookup, ok := (*clientPtr).(sealedPersonalStoreLookupClient)
	if !ok {
		return nil, nil
	}
	resp, err := lookup.GetUserPreferences(ctx, connect.NewRequest(&pb.GetUserPreferencesRequest{}))
	if err != nil {
		return nil, err
	}
	prefs := resp.Msg.GetPreferences()
	if prefs != nil && prefs.GetSealedBody() != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadablePersonalRecordMessage))
	}
	return prefs, nil
}

func (s *sealedInterceptor) sealUpdateSavedViewRequest(ctx context.Context, req *pb.UpdateSavedViewRequest, ref *pb.ContentKeyRef, sealer envelope.Sealer) error {
	base, err := s.lookupSavedView(ctx, req.GetId())
	if err != nil {
		return err
	}
	view := mergeSavedViewPatch(req, base)
	sealed, err := envelope.Seal(view, ref, nil, sealer)
	if err != nil {
		return err
	}
	id := req.GetId()
	proto.Reset(req)
	req.Id = id
	req.SealedBody = sealed.GetSealedBody()
	return nil
}

func (s *sealedInterceptor) sealUpdateUserPreferencesRequest(ctx context.Context, req *pb.UpdateUserPreferencesRequest, ref *pb.ContentKeyRef, sealer envelope.Sealer) error {
	base, err := s.lookupUserPreferences(ctx)
	if err != nil {
		return err
	}
	prefs := mergeUserPreferencesPatch(req, base)
	sealed, err := envelope.Seal(prefs, ref, nil, sealer)
	if err != nil {
		return err
	}
	proto.Reset(req)
	req.SealedBody = sealed.GetSealedBody()
	return nil
}
