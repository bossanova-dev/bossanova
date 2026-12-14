package upstream

import (
	"bytes"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

const noteSecret = "the note's secret body"

func noteSealingClient() (*StreamClient, *fakeCommandHandler) {
	c, handler, _ := sealingClient()
	targets := c.targetObjects.(*targetFixture)
	targets.objects[targetKey{"note", "na"}] = CommandTargetObject{RepoID: "a"}
	targets.objects[targetKey{"note", "nb"}] = CommandTargetObject{RepoID: "b"}
	return c, handler
}

func createNoteCommand(body *pb.SealedBody) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{CommandId: "create-note", Cmd: &pb.OrchestratorCommand_CreateNote{CreateNote: &pb.CreateNoteCommand{RepoId: "a", Tags: []string{"lesson"}, SealedBody: body}}}
}

func updateNoteCommand(tags *pb.NoteTagSet, body *pb.SealedBody) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{CommandId: "update-note", Cmd: &pb.OrchestratorCommand_UpdateNote{UpdateNote: &pb.UpdateNoteCommand{Id: "na", Tags: tags, SealedBody: body}}}
}

func TestSealedNoteWrites_Notes_AC297401(t *testing.T) {
	t.Run("a sealed create opens into its arm", func(t *testing.T) {
		c, handler := noteSealingClient()
		handler.createNoteResult = &pb.CreateNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a"}}
		body := sealRequest(t, &pb.ProxyCreateNoteRequest{RepoId: "a", Body: noteSecret}, "org-a", sealKeyA, []string{"repo_id"})
		cmd := createNoteCommand(body)
		cmd.GetCreateNote().SessionId = new("sa")
		result := dispatchResult(t, c, cmd)
		got := handler.createNoteCmd
		if !result.GetOk() || got.GetBody() != noteSecret || got.GetRepoId() != "a" || got.GetSessionId() != "sa" || len(got.GetTags()) != 1 || got.GetSealedBody() != nil {
			t.Fatalf("result %v, handler got %v", result, got)
		}
	})
	t.Run("a sealed update opens its body", func(t *testing.T) {
		c, handler := noteSealingClient()
		handler.updateNoteResult = &pb.UpdateNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a"}}
		body := sealRequest(t, &pb.ProxyUpdateNoteRequest{Id: "na", Body: new(noteSecret)}, "org-a", sealKeyA, []string{"id"})
		result := dispatchResult(t, c, updateNoteCommand(nil, body))
		if got := handler.updateNoteCmd; !result.GetOk() || got.GetBody() != noteSecret || got.GetSealedBody() != nil {
			t.Fatalf("result %v, handler got %v", result, got)
		}
	})
	t.Run("a tags-only sealed update leaves the body unset", func(t *testing.T) {
		c, handler := noteSealingClient()
		handler.updateNoteResult = &pb.UpdateNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a"}}
		tags := &pb.NoteTagSet{Tags: []string{"kept"}}
		body := sealRequest(t, &pb.ProxyUpdateNoteRequest{Id: "na", Tags: tags}, "org-a", sealKeyA, []string{"id"})
		result := dispatchResult(t, c, updateNoteCommand(tags, body))
		got := handler.updateNoteCmd
		if !result.GetOk() || got == nil || got.Body != nil || len(got.GetTags().GetTags()) != 1 {
			t.Fatalf("result %v, handler got %v; a tags-only update must not touch the body", result, got)
		}
		daemon := &fakeSessionCommandServer{}
		if _, err := (&CommandHandlerAdapter{Commands: daemon}).UpdateNote(t.Context(), got); err != nil {
			t.Fatal(err)
		}
		if daemon.lastUpdateNote.Body != nil {
			t.Fatalf("daemon update request carries a body %q; the stored body would change", daemon.lastUpdateNote.GetBody())
		}
	})
	for name, tc := range map[string]struct {
		cmd func(t *testing.T) *pb.OrchestratorCommand
	}{
		"a create sealed under another organization": {func(t *testing.T) *pb.OrchestratorCommand {
			return createNoteCommand(sealRequest(t, &pb.ProxyCreateNoteRequest{RepoId: "a", Body: noteSecret}, "org-b", sealKeyB, []string{"repo_id"}))
		}},
		"an update sealed under another organization": {func(t *testing.T) *pb.OrchestratorCommand {
			return updateNoteCommand(nil, sealRequest(t, &pb.ProxyUpdateNoteRequest{Id: "na", Body: new(noteSecret)}, "org-b", sealKeyB, []string{"id"}))
		}},
		"an update sealed for another note": {func(t *testing.T) *pb.OrchestratorCommand {
			return updateNoteCommand(nil, sealRequest(t, &pb.ProxyUpdateNoteRequest{Id: "na-other", Body: new(noteSecret)}, "org-a", sealKeyA, []string{"id"}))
		}},
		"an update sealed as another request": {func(t *testing.T) *pb.OrchestratorCommand {
			return updateNoteCommand(nil, sealRequest(t, &pb.ProxyCreateNoteRequest{Body: noteSecret}, "org-a", sealKeyA, nil))
		}},
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			c, handler := noteSealingClient()
			result := dispatchResult(t, c, tc.cmd(t))
			if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
				t.Fatalf("result = %v, want a FAILED_PRECONDITION refusal", result)
			}
			if result.GetError() != sealedCommandRefusal || strings.Contains(result.String(), noteSecret) {
				t.Fatalf("refusal exposes content or changed text: %v", result)
			}
			if handler.createNoteCmd != nil || handler.updateNoteCmd != nil {
				t.Fatal("refused command reached the handler")
			}
		})
	}
}

func TestSealsNoteResults_Notes_AC297402(t *testing.T) {
	c, handler := noteSealingClient()
	handler.getNoteResult = &pb.GetNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a", Body: "get secret", Tags: []string{"t"}}}
	handler.createNoteResult = &pb.CreateNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a", Body: "create secret"}}
	handler.updateNoteResult = &pb.UpdateNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a", Body: "update secret"}}
	handler.listNotesResult = &pb.ListNotesResponse{Notes: []*pb.Note{{Id: "na", RepoId: "a", Body: "list a secret"}, {Id: "nb", RepoId: "b", Body: "list b secret"}}}

	assertSealed := func(t *testing.T, note *pb.Note, key []byte, want string) {
		t.Helper()
		if note.GetBody() != "" || note.GetSealedBody() == nil || note.GetId() == "" || note.GetRepoId() == "" {
			t.Fatalf("note left bossd in plaintext or dropped its header: %v", note)
		}
		opened, err := envelope.Open(note, noteIdentityFields, cloudBodySealer{key: key})
		if err != nil || opened.GetBody() != want {
			t.Fatalf("opened note = %v, %v; want body %q", opened, err, want)
		}
		rebound := &pb.Note{Id: "other", RepoId: note.GetRepoId(), SealedBody: note.GetSealedBody()}
		if _, err := envelope.Open(rebound, noteIdentityFields, cloudBodySealer{key: key}); err == nil {
			t.Fatal("a sealed note body opened under another note id")
		}
	}

	get := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "get", Cmd: &pb.OrchestratorCommand_GetNote{GetNote: &pb.GetNoteCommand{Id: "na"}}}).GetGetNote().GetNote()
	assertSealed(t, get, sealKeyA, "get secret")
	if len(get.GetTags()) != 1 {
		t.Fatalf("tags left the header: %v", get)
	}
	created := dispatchResult(t, c, createNoteCommand(nil)).GetCreateNote().GetNote()
	assertSealed(t, created, sealKeyA, "create secret")
	updated := dispatchResult(t, c, updateNoteCommand(&pb.NoteTagSet{}, nil)).GetUpdateNote().GetNote()
	assertSealed(t, updated, sealKeyA, "update secret")
	listed := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "list", Cmd: &pb.OrchestratorCommand_ListNotes{ListNotes: &pb.ListNotesCommand{}}}).GetListNotes().GetNotes()
	if len(listed) != 2 {
		t.Fatalf("listed %d notes, want 2", len(listed))
	}
	assertSealed(t, listed[0], sealKeyA, "list a secret")
	assertSealed(t, listed[1], sealKeyB, "list b secret")

	t.Run("private mode carries no body", func(t *testing.T) {
		priv, _ := noteSealingClient()
		priv.cloudControl = fixedCloudControl("private")
		note := &pb.Note{Id: "na", RepoId: "a", Body: "private secret"}
		priv.newCloudRedactor().redactForCloud(t.Context(), note)
		if note.GetBody() != "" || note.GetSealedBody() != nil || note.GetId() != "na" {
			t.Fatalf("private note leaked or sealed: %v", note)
		}
	})
}

func TestEncryptionRequiredRefusesSignedPlaintextNoteWrites(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	devicePub, deviceKey := viewerCommandTestKeyPair(0x71)
	dispatchSigned := func(t *testing.T, arm *pb.OrchestratorCommand, nonce byte) (*pb.CommandResult, *fakeCommandHandler) {
		t.Helper()
		c, handler := noteSealingClient()
		handler.createNoteResult = &pb.CreateNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a"}}
		handler.updateNoteResult = &pb.UpdateNoteResponse{Note: &pb.Note{Id: "na", RepoId: "a"}}
		c.hostname = "mac-mini"
		c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
		c.deviceRoster = stubEnrolledRoster{hasOther: true}
		c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
			"gateway": {ViewerDeviceID: "gateway", SigningPublicKey: devicePub},
		}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
		signed := proto.CloneOf(arm)
		signed.CommandId = ""
		cmd := signTestViewerCommand(t, deviceKey, "daemon", "gateway", bytes.Repeat([]byte{nonce}, streamseal.ViewerCommandNonceSize), now, signed, arm)
		return dispatchResult(t, c, cmd), handler
	}

	refused := func(result *pb.CommandResult) bool {
		return !result.GetOk() && result.GetErrorCode() == pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED
	}

	t.Run("a signed plaintext create is refused", func(t *testing.T) {
		cmd := createNoteCommand(nil)
		cmd.GetCreateNote().Body = noteSecret
		result, handler := dispatchSigned(t, cmd, 1)
		if !refused(result) || handler.createNoteCmd != nil {
			t.Fatalf("result %v, handler got %v; a signed plaintext note write must be refused", result, handler.createNoteCmd)
		}
	})
	t.Run("a signed plaintext update is refused", func(t *testing.T) {
		cmd := updateNoteCommand(nil, nil)
		cmd.GetUpdateNote().Body = new(noteSecret)
		result, handler := dispatchSigned(t, cmd, 2)
		if !refused(result) || handler.updateNoteCmd != nil {
			t.Fatalf("result %v, handler got %v; a signed plaintext note write must be refused", result, handler.updateNoteCmd)
		}
	})
	t.Run("a signed tags-only plaintext update is refused", func(t *testing.T) {
		result, handler := dispatchSigned(t, updateNoteCommand(&pb.NoteTagSet{}, nil), 4)
		if !refused(result) || handler.updateNoteCmd != nil {
			t.Fatalf("result %v, handler got %v; an unsealed tags-only update must be refused", result, handler.updateNoteCmd)
		}
	})
	t.Run("a signed sealed create runs", func(t *testing.T) {
		body := sealRequest(t, &pb.ProxyCreateNoteRequest{RepoId: "a", Body: noteSecret}, "org-a", sealKeyA, []string{"repo_id"})
		result, handler := dispatchSigned(t, createNoteCommand(body), 5)
		if !result.GetOk() || handler.createNoteCmd.GetBody() != noteSecret {
			t.Fatalf("result %v, handler got %v; a signed sealed note write must run", result, handler.createNoteCmd)
		}
	})
	t.Run("a signed create sealed under another organization is refused", func(t *testing.T) {
		body := sealRequest(t, &pb.ProxyCreateNoteRequest{RepoId: "a", Body: noteSecret}, "org-b", sealKeyB, []string{"repo_id"})
		result, handler := dispatchSigned(t, createNoteCommand(body), 3)
		if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED || handler.createNoteCmd != nil {
			t.Fatalf("result %v, handler got %v; an unopenable sealed note write must be refused", result, handler.createNoteCmd)
		}
	})
}
