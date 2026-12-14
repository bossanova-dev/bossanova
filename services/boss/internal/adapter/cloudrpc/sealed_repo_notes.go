package cloudrpc

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type sealedNoteLookupClient interface {
	ProxyGetNote(context.Context, *connect.Request[pb.ProxyGetNoteRequest]) (*connect.Response[pb.ProxyGetNoteResponse], error)
}

func (s *sealedInterceptor) resolveNoteUpdateOrg(ctx context.Context, m protoreflect.Message) (orgID string, handled bool, err error) {
	req, ok := m.Interface().(*pb.ProxyUpdateNoteRequest)
	if !ok || req.GetId() == "" {
		return "", false, nil
	}
	clientPtr := s.sessions.Load()
	if clientPtr == nil {
		return "", false, nil
	}
	lookup, ok := (*clientPtr).(sealedNoteLookupClient)
	if !ok {
		return "", false, nil
	}
	resp, err := lookup.ProxyGetNote(ctx, connect.NewRequest(&pb.ProxyGetNoteRequest{RepoId: req.GetRepoId(), Id: req.GetId()}))
	if err != nil {
		return "", true, err
	}
	repoID := resp.Msg.GetNote().GetRepoId()
	if repoID == "" {
		return "", false, nil
	}
	req.RepoId = repoID
	orgID, err = s.lookupRepoOrg(ctx, repoID)
	return orgID, true, err
}

func requireOpenedNote(note *pb.Note) (*pb.Note, error) {
	if note.GetSealedBody() != nil {
		return nil, rpcerror.WrapError(connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("note %s is end-to-end encrypted; verify this device in Security settings to read it", note.GetId())))
	}
	return note, nil
}

func requireOpenedNotes(notes []*pb.Note) ([]*pb.Note, error) {
	for _, note := range notes {
		if _, err := requireOpenedNote(note); err != nil {
			return nil, err
		}
	}
	return notes, nil
}

func committedNote(note *pb.Note) *pb.Note {
	if note.GetSealedBody() != nil {
		note.Body = ""
		note.SealedBody = nil
	}
	return note
}
