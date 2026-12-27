package upstream

import (
	"bytes"
	"context"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type chatFileHandler struct {
	answeringHandler
	asked *pb.ReadChatFileRequest
}

func (h *chatFileHandler) ReadChatFile(_ context.Context, req *connect.Request[pb.ReadChatFileRequest]) (*connect.Response[pb.ReadChatFileResponse], error) {
	h.asked = req.Msg
	return connect.NewResponse(&pb.ReadChatFileResponse{Part: &pb.ChatFilePart{FileName: "upload-1.png", Offset: 7, TotalBytes: 20, Data: []byte("secret picture")}}), nil
}

func TestReadChatFile_SealsTheBytes_Chat_AC545202(t *testing.T) {
	c, handler, _ := sealingClient()
	files := &chatFileHandler{answeringHandler: answeringHandler{fakeCommandHandler: handler}}
	c.commandHandler = files
	result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "f", Cmd: &pb.OrchestratorCommand_ReadChatFile{ReadChatFile: &pb.ReadChatFileCommand{
		SessionId: "sa", AgentSessionId: "ca", FileName: "upload-1.png", Offset: 7,
	}}})
	if got := files.asked; got.GetSessionId() != "sa" || got.GetAgentSessionId() != "ca" || got.GetFileName() != "upload-1.png" || got.GetOffset() != 7 {
		t.Fatalf("daemon was asked %v (result %v)", got, result)
	}
	part := result.GetReadChatFile().GetPart()
	if part.GetSealedBody() == nil || len(part.GetData()) != 0 || part.GetTotalBytes() != 20 {
		t.Fatalf("part = %v, want its bytes sealed", part)
	}
	if got := openResult(t, part, chatFileIdentityFields); !bytes.Equal(got.GetData(), []byte("secret picture")) {
		t.Fatalf("opened part = %v", got)
	}
}
