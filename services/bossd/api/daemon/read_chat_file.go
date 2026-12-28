package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

// ChatFileReader reads the files sent with messages (chatupload.Manager).
type ChatFileReader interface {
	// Path is where a file of this name is kept, "" for a name no upload has.
	Path(name string) string
	ReadPart(name string, offset int64) (data []byte, total int64, err error)
}

// chatFiles reads files back for a device that did not send them, and
// remembers which chat's transcript named which file.
type chatFiles struct {
	reader ChatFileReader
	mu     sync.Mutex
	// named holds chat and file name pairs found in a transcript, so that only
	// the first part of a file costs a read of the transcript.
	named map[[2]string]bool
}

// maxNamedFiles bounds the memory of chatFiles; past it, transcripts are read
// again.
const maxNamedFiles = 1024

// errChatFileGone says one thing for every miss, so an answer never tells one
// chat's reader that another chat has the file.
var errChatFileGone = errors.New("this file is no longer on the computer")

// ReadChatFile reads part of a file sent with a message. The chat's own
// transcript has to name it: whoever may read the transcript may see its files,
// and no other chat's.
func (s *Server) ReadChatFile(ctx context.Context, req *connect.Request[pb.ReadChatFileRequest]) (*connect.Response[pb.ReadChatFileResponse], error) {
	msg := req.Msg
	if msg.GetAgentSessionId() == "" || msg.GetFileName() == "" || msg.GetOffset() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("agent_session_id, file_name and an offset of 0 or more are required"))
	}
	chat, sess, err := s.chatMessageTarget(ctx, msg.GetAgentSessionId())
	if err != nil {
		return nil, err
	}
	if want := msg.GetSessionId(); want != "" && chat.SessionID != want {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat %s not found in session %s", chat.AgentSessionID, want))
	}
	if !domain.CloudRepoAllowed(ctx, sess.RepoID) {
		return nil, connect.NewError(connect.CodePermissionDenied, domain.ErrCloudTarget)
	}
	isNamed, err := s.transcriptNames(ctx, chat, msg.GetFileName())
	if err != nil {
		return nil, err
	}
	if !isNamed {
		return nil, connect.NewError(connect.CodeNotFound, errChatFileGone)
	}
	data, total, err := s.chatFiles.reader.ReadPart(msg.GetFileName(), msg.GetOffset())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, connect.NewError(connect.CodeNotFound, errChatFileGone)
	case err != nil:
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&pb.ReadChatFileResponse{Part: &pb.ChatFilePart{
		FileName: msg.GetFileName(), Offset: msg.GetOffset(), TotalBytes: total, Data: data,
	}}), nil
}

// transcriptNames reports whether a message a person sent in this chat carries
// the file.
func (s *Server) transcriptNames(ctx context.Context, chat *domain.AgentChat, name string) (bool, error) {
	if s.chatFiles.reader == nil {
		return false, nil
	}
	path := s.chatFiles.reader.Path(name)
	if path == "" {
		return false, nil
	}
	key := [2]string{chat.AgentSessionID, name}
	if s.chatFiles.isKnown(key) {
		return true, nil
	}
	resp, _, err := s.readChatTranscript(ctx, connect.NewRequest(&pb.GetChatTranscriptRequest{
		AgentSessionId: chat.AgentSessionID, SessionId: chat.SessionID, ShouldIncludeActivity: true,
	}), new(lastPluginRead))
	if err != nil {
		return false, err
	}
	for _, m := range resp.Msg.GetMessages() {
		if m.GetRole() == "user" && namesPath(m.GetText(), path) {
			s.chatFiles.remember(key)
			return true, nil
		}
	}
	return false, nil
}

// namesPath reports whether text holds path as a whole word: upload-12 is not
// named by a message with upload-123.
func namesPath(text, path string) bool {
	for _, word := range strings.Fields(text) {
		if strings.Trim(word, `'"`) == path {
			return true
		}
	}
	return false
}

func (f *chatFiles) isKnown(key [2]string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.named[key]
}

func (f *chatFiles) remember(key [2]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.named == nil || len(f.named) >= maxNamedFiles {
		f.named = make(map[[2]string]bool)
	}
	f.named[key] = true
}
