package apiversion

import (
	"errors"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
)

// SealedOrganizationNotesChange versions the move to sealed organization notes
// and keyed tag hashes at V20261111.
//
// For clients pinned older than V20261111:
//   - ListOrganizationNotes requests carrying non-blank search or plaintext tags
//     are rejected with FailedPrecondition so old clients never receive an
//     unfiltered or wrongly filtered page.
//   - Sealed OrganizationNote responses are down-converted to their header with
//     sealed_body and tag_hashes stripped; legacy unsealed rows pass through.
type SealedOrganizationNotesChange struct{}

func (SealedOrganizationNotesChange) Version() Version { return V20261111 }

func (SealedOrganizationNotesChange) TransformRequest(method string, req any) error {
	if method != bossanovav1connect.OrchestratorServiceListOrganizationNotesProcedure {
		return nil
	}
	listReq, ok := req.(*pb.ListOrganizationNotesRequest)
	if !ok || listReq == nil {
		return nil
	}
	//nolint:staticcheck // Compatibility guard inspects the deprecated search field from older pins.
	if strings.TrimSpace(listReq.GetSearch()) != "" {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("server-side organization note search is retired; update boss to search notes locally"))
	}
	for _, tag := range listReq.GetTags() {
		if strings.TrimSpace(tag) != "" {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("organization note tag filtering now requires hashed tags; update boss to filter notes by tag"))
		}
	}
	return nil
}

func (SealedOrganizationNotesChange) TransformResponse(method string, msg any) {
	switch method {
	case bossanovav1connect.OrchestratorServiceCreateOrganizationNoteProcedure:
		if resp, ok := msg.(*pb.CreateOrganizationNoteResponse); ok && resp != nil {
			resp.Note = downconvertOrganizationNote(resp.Note)
		}
	case bossanovav1connect.OrchestratorServiceGetOrganizationNoteProcedure:
		if resp, ok := msg.(*pb.GetOrganizationNoteResponse); ok && resp != nil {
			resp.Note = downconvertOrganizationNote(resp.Note)
		}
	case bossanovav1connect.OrchestratorServiceListOrganizationNotesProcedure:
		if resp, ok := msg.(*pb.ListOrganizationNotesResponse); ok && resp != nil {
			for i := range resp.Notes {
				resp.Notes[i] = downconvertOrganizationNote(resp.Notes[i])
			}
		}
	case bossanovav1connect.OrchestratorServiceUpdateOrganizationNoteProcedure:
		if resp, ok := msg.(*pb.UpdateOrganizationNoteResponse); ok && resp != nil {
			resp.Note = downconvertOrganizationNote(resp.Note)
		}
	}
}

func downconvertOrganizationNote(n *pb.OrganizationNote) *pb.OrganizationNote {
	if n == nil {
		return nil
	}
	if n.GetSealedBody() == nil && len(n.GetTagHashes()) == 0 {
		return n
	}
	var out *pb.OrganizationNote
	if n.GetSealedBody() != nil {
		out = envelope.Header(n)
		out.SealedBody = nil
	} else {
		out = proto.CloneOf(n)
	}
	out.TagHashes = nil
	return out
}
