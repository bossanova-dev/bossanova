package cloudrpc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/notesearch"
	"github.com/recurser/bossalib/notetag"
	"google.golang.org/protobuf/proto"
)

const (
	missingOrganizationNoteKeyMessage = "organization has no content key to seal organization notes"
	missingNoteTagV1KeyMessage        = "organization v1 content key unavailable for tag hashing"
	unreadableOrganizationNoteMessage = "existing encrypted organization note could not be opened before updating"
	mismatchedOrganizationNoteMessage = "existing organization note did not match requested organization or id"
)

type sealedOrganizationNoteLookupClient interface {
	GetOrganizationNote(context.Context, *connect.Request[pb.GetOrganizationNoteRequest]) (*connect.Response[pb.GetOrganizationNoteResponse], error)
}

type noteTagHasher interface {
	hashOrganizationNoteTags(ctx context.Context, orgID string, tags []string, isFilter bool) ([]string, bool, error)
}

type noteTagHashFunc func(tags []string) ([]string, error)

func noteTagV1Key(reader contentKeyReader, res sealingKeyResult) ([]byte, bool) {
	v1Ref := contentkey.KeyRef{ScopeKind: res.ref.ScopeKind, ScopeID: res.ref.ScopeID, Version: 1}
	if reader != nil {
		if key, ok := reader.Get(v1Ref); ok {
			return key, true
		}
	}
	if res.ref.Version == 1 && len(res.key) > 0 {
		return bytes.Clone(res.key), true
	}
	return nil, false
}

func (s *sealedInterceptor) keyCacheTagHasher(res sealingKeyResult) noteTagHashFunc {
	var reader contentKeyReader
	if source := s.keys.Load(); source != nil {
		reader = *source
	}
	return func(tags []string) ([]string, error) {
		if len(tags) == 0 {
			return nil, nil
		}
		v1Key, ok := noteTagV1Key(reader, res)
		if !ok {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(missingNoteTagV1KeyMessage))
		}
		defer clear(v1Key)
		hashes, err := notetag.HashAll(v1Key, tags)
		if err != nil {
			if errors.Is(err, notetag.ErrInvalidTag) {
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			}
			return nil, err
		}
		return hashes, nil
	}
}

func daemonTagHasher(ctx context.Context, orgID string, hasher noteTagHasher) noteTagHashFunc {
	return func(tags []string) ([]string, error) {
		if len(tags) == 0 {
			return nil, nil
		}
		if hasher == nil {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("local daemon unavailable to hash organization note tags"))
		}
		hashes, legacy, err := hasher.hashOrganizationNoteTags(ctx, orgID, tags, false)
		if err != nil {
			return nil, err
		}
		if legacy {
			return nil, errLegacyOrganization
		}
		return hashes, nil
	}
}

type noteTagSource struct {
	keyReader    contentKeyReader
	keySealer    contentKeySealer
	daemonHasher noteTagHasher
}

func (s *sealedInterceptor) loadNoteTagSource() noteTagSource {
	var src noteTagSource
	if source := s.keys.Load(); source != nil {
		src.keyReader = *source
		src.keySealer, _ = (*source).(contentKeySealer)
	}
	if src.keySealer != nil {
		return src
	}
	if fb := s.fallback.Load(); fb != nil {
		src.daemonHasher, _ = (*fb).(noteTagHasher)
	}
	return src
}

func (s *sealedInterceptor) sealListOrganizationNotesRequest(ctx context.Context, req *pb.ListOrganizationNotesRequest) error {
	if req == nil || len(req.GetTags()) == 0 {
		return nil
	}
	src := s.loadNoteTagSource()
	if src.keySealer == nil && src.daemonHasher == nil {
		return nil
	}
	orgID := strings.TrimSpace(req.GetOrganizationId())
	if orgID == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("organization_id is required"))
	}
	hashes, legacy, err := hashListOrganizationNoteTags(ctx, orgID, req.GetTags(), src)
	if err != nil {
		return err
	}
	if legacy {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(missingOrganizationNoteKeyMessage))
	}
	if len(hashes) == 0 {
		req.Tags = []string{""}
	} else {
		req.Tags = hashes
	}
	return nil
}

func hashListOrganizationNoteTags(ctx context.Context, orgID string, tags []string, src noteTagSource) ([]string, bool, error) {
	if src.keySealer == nil {
		return src.daemonHasher.hashOrganizationNoteTags(ctx, orgID, tags, true)
	}
	res, err := src.keySealer.SealingKey(ctx, orgID)
	if err != nil {
		return nil, false, err
	}
	switch res.status {
	case sealingKeyLegacy:
		return nil, true, nil
	case sealingKeyReady:
		defer clear(res.key)
		v1Key, ok := noteTagV1Key(src.keyReader, res)
		if !ok {
			return nil, false, connect.NewError(connect.CodeFailedPrecondition, errors.New(missingNoteTagV1KeyMessage))
		}
		defer clear(v1Key)
		hashes, err := notesearch.TagHashes(v1Key, tags)
		if err != nil {
			if errors.Is(err, notetag.ErrInvalidTag) {
				return nil, false, connect.NewError(connect.CodeInvalidArgument, err)
			}
			return nil, false, err
		}
		return hashes, false, nil
	default:
		return nil, false, connect.NewError(connect.CodeFailedPrecondition, rotationPendingError{})
	}
}

func validateOrganizationNoteBody(body string) error {
	if strings.TrimSpace(body) == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("body must not be empty"))
	}
	if len(body) > models.NoteMaxBodyBytes {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("body exceeds %d bytes", models.NoteMaxBodyBytes))
	}
	return nil
}

func sealCreateOrganizationNoteRequest(req *pb.CreateOrganizationNoteRequest, ref *pb.ContentKeyRef, fields []string, sealer envelope.Sealer, hashTags noteTagHashFunc) error {
	if err := validateOrganizationNoteBody(req.GetBody()); err != nil {
		return err
	}
	normalizedTags, err := notetag.Normalize(req.GetTags())
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	note := &pb.OrganizationNote{
		OrganizationId: req.GetOrganizationId(),
		Body:           req.GetBody(),
		Tags:           normalizedTags,
	}
	if idempKey := strings.TrimSpace(req.GetIdempotencyKey()); idempKey != "" {
		switch s := sealer.(type) {
		case bodyKeySealer:
			sealer = s.withIdempotencyKey(idempKey)
		case remoteBodySealer:
			sealer = s.withIdempotencyKey(idempKey)
		}
	}
	sealed, err := envelope.Seal(note, ref, fields, sealer)
	if err != nil {
		return err
	}
	tagHashes, err := hashTags(normalizedTags)
	if err != nil {
		return err
	}
	orgID := req.GetOrganizationId()
	repoOriginURL := req.RepoOriginUrl
	sessionID := req.SessionId
	chatID := req.ChatId
	idempotencyKey := req.IdempotencyKey
	proto.Reset(req)
	req.OrganizationId = orgID
	req.RepoOriginUrl = repoOriginURL
	req.SessionId = sessionID
	req.ChatId = chatID
	req.IdempotencyKey = idempotencyKey
	req.SealedBody = sealed.GetSealedBody()
	req.TagHashes = tagHashes
	return nil
}

func (s *sealedInterceptor) lookupOrganizationNote(ctx context.Context, orgID, id string) (*pb.OrganizationNote, error) {
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	clientPtr := s.sessions.Load()
	if clientPtr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadableOrganizationNoteMessage))
	}
	lookup, ok := (*clientPtr).(sealedOrganizationNoteLookupClient)
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadableOrganizationNoteMessage))
	}
	resp, err := lookup.GetOrganizationNote(ctx, connect.NewRequest(&pb.GetOrganizationNoteRequest{
		OrganizationId: orgID,
		Id:             id,
	}))
	if err != nil {
		return nil, err
	}
	note := resp.Msg.GetNote()
	if note == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("organization note not found"))
	}
	if note.GetOrganizationId() != orgID || note.GetId() != id {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(mismatchedOrganizationNoteMessage))
	}
	if note.GetSealedBody() != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(unreadableOrganizationNoteMessage))
	}
	return note, nil
}

func (s *sealedInterceptor) sealUpdateOrganizationNoteRequest(ctx context.Context, req *pb.UpdateOrganizationNoteRequest, ref *pb.ContentKeyRef, fields []string, sealer envelope.Sealer, hashTags noteTagHashFunc) error {
	var base *pb.OrganizationNote
	if req.Body == nil || req.Tags == nil {
		var err error
		base, err = s.lookupOrganizationNote(ctx, req.GetOrganizationId(), req.GetId())
		if err != nil {
			return err
		}
	}
	var body string
	if req.Body != nil {
		body = req.GetBody()
	} else {
		body = base.GetBody()
	}
	if err := validateOrganizationNoteBody(body); err != nil {
		return err
	}
	var rawTags []string
	if req.Tags != nil {
		rawTags = req.GetTags().GetTags()
	} else {
		rawTags = base.GetTags()
	}
	normalizedTags, err := notetag.Normalize(rawTags)
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	note := &pb.OrganizationNote{
		OrganizationId: req.GetOrganizationId(),
		Body:           body,
		Tags:           normalizedTags,
	}
	sealed, err := envelope.Seal(note, ref, fields, sealer)
	if err != nil {
		return err
	}
	tagHashes, err := hashTags(normalizedTags)
	if err != nil {
		return err
	}
	orgID := req.GetOrganizationId()
	id := req.GetId()
	proto.Reset(req)
	req.OrganizationId = orgID
	req.Id = id
	req.SealedBody = sealed.GetSealedBody()
	req.TagHashes = tagHashes
	return nil
}
