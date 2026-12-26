package upstream

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// consentRecorder records the consent each relayed archive or removal arrived with.
type consentRecorder struct {
	*fakeCommandHandler
	got []bool
}

func (r *consentRecorder) ArchiveSession(ctx context.Context, id string, shouldDiscardFiles bool) (*pb.Session, error) {
	r.got = append(r.got, shouldDiscardFiles)
	return r.fakeCommandHandler.ArchiveSession(ctx, id, shouldDiscardFiles)
}

func (r *consentRecorder) RemoveRepo(ctx context.Context, id string, shouldDiscardFiles bool) error {
	r.got = append(r.got, shouldDiscardFiles)
	return r.fakeCommandHandler.RemoveRepo(ctx, id, shouldDiscardFiles)
}

func (r *consentRecorder) RemoveSession(ctx context.Context, id string, shouldDiscardFiles bool) error {
	r.got = append(r.got, shouldDiscardFiles)
	return r.fakeCommandHandler.RemoveSession(ctx, id, shouldDiscardFiles)
}

func archiveCommand(shouldDiscardFiles bool) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{CommandId: "archive-sa", Cmd: &pb.OrchestratorCommand_Archive{
		Archive: &pb.ArchiveSessionCommand{SessionId: "sa", ShouldDiscardFiles: shouldDiscardFiles},
	}}
}

// The daemon's refusal names a file, and the relay must never read it: the name
// leaves only inside the sealed error.
func TestRelayedArchiveRefusalKeepsTheFileNameSealed_Sessions_AC309008(t *testing.T) {
	const name = "private-plan.md"
	const hold = pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES
	refusal := fmt.Errorf("archive session: %w", archiverefusal.NewError(hold, name, errors.New("held")))
	nameless := archiverefusal.Sentence(hold, "")

	t.Run("plaintext allowed", func(t *testing.T) {
		c, handler, _ := sealingClient()
		handler.returnErr = refusal
		result := dispatchResult(t, c, archiveCommand(false))
		if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
			t.Fatalf("result = %v, want a FAILED_PRECONDITION refusal", result)
		}
		if result.GetArchiveRefusal().GetHold() != hold {
			t.Fatalf("refusal = %v, want %v", result.GetArchiveRefusal(), hold)
		}
		if result.GetError() != "" && result.GetError() != nameless {
			t.Fatalf("error = %q, want it without the file name", result.GetError())
		}
		plain := proto.CloneOf(result)
		plain.SealedError = nil
		if strings.Contains(plain.String(), name) {
			t.Fatalf("plaintext result names the file: %v", plain)
		}
		if sealed := result.GetSealedError(); sealed.GetSealedBody() != nil {
			if got := openResult(t, sealed, commandErrorIdentityFields).GetError(); !strings.Contains(got, name) {
				t.Fatalf("opened error = %q, want the file name", got)
			}
		}
	})

	t.Run("encryption required", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
		result := &pb.CommandResult{
			CommandId: "cmd-on", Error: archiverefusal.Sentence(hold, name),
			ErrorCode: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION, ArchiveRefusal: &pb.ArchiveRefusal{Hold: hold},
		}
		r := c.newCloudRedactor()
		r.scope = []string{"a"}
		r.redactForCloud(t.Context(), result)
		if result.GetError() != "" || strings.Contains(result.String(), name) {
			t.Fatalf("result = %v, want no plaintext error", result)
		}
		if got := openResult(t, result.GetSealedError(), commandErrorIdentityFields).GetError(); got != archiverefusal.Sentence(hold, name) {
			t.Fatalf("opened error = %q", got)
		}
		if result.GetArchiveRefusal().GetHold() != hold {
			t.Fatalf("refusal = %v, want the hold in the clear", result.GetArchiveRefusal())
		}
	})
}

func TestRelayedArchiveCarriesConsent_Sessions_AC309003(t *testing.T) {
	c, handler, _ := sealingClient()
	recorder := &consentRecorder{fakeCommandHandler: handler}
	c.commandHandler = recorder
	for _, shouldDiscardFiles := range []bool{false, true} {
		if result := dispatchResult(t, c, archiveCommand(shouldDiscardFiles)); !result.GetOk() {
			t.Fatalf("result = %v", result)
		}
	}
	if !slices.Equal(recorder.got, []bool{false, true}) {
		t.Fatalf("handler got consent %v, want [false true]", recorder.got)
	}
}

// A removal's refusal names a session and a file, and the relay must read
// neither: both leave only inside the sealed error. A viewer's consent reaches
// the handler.
func TestRelayedRemovalRefusalKeepsNamesSealed_Sessions_AC309115(t *testing.T) {
	const session, file = "Quarterly layoffs", "private-plan.md"
	commands := map[string]struct {
		removal pb.RefusedRemoval
		command func(shouldDiscardFiles bool) *pb.OrchestratorCommand
	}{
		"remove session": {pb.RefusedRemoval_REFUSED_REMOVAL_SESSION, func(shouldDiscardFiles bool) *pb.OrchestratorCommand {
			return &pb.OrchestratorCommand{CommandId: "rm-sa", Cmd: &pb.OrchestratorCommand_RemoveSession{
				RemoveSession: &pb.RemoveSessionCommand{SessionId: "sa", ShouldDiscardFiles: shouldDiscardFiles},
			}}
		}},
		"remove repository": {pb.RefusedRemoval_REFUSED_REMOVAL_REPOSITORY, func(shouldDiscardFiles bool) *pb.OrchestratorCommand {
			return &pb.OrchestratorCommand{CommandId: "rm-a", Cmd: &pb.OrchestratorCommand_RemoveRepo{
				RemoveRepo: &pb.RemoveRepoCommand{RepoId: "a", ShouldDiscardFiles: shouldDiscardFiles},
			}}
		}},
	}
	for name, tc := range commands {
		t.Run(name, func(t *testing.T) {
			detail := &pb.ArchiveRefusal{
				Hold: pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES, Removal: tc.removal, HeldSessionCount: 1,
			}
			c, handler, _ := sealingClient()
			handler.returnErr = fmt.Errorf("remove: %w",
				archiverefusal.NewRemovalError(detail, session, file, errors.New("held")))
			recorder := &consentRecorder{fakeCommandHandler: handler}
			c.commandHandler = recorder

			result := dispatchResult(t, c, tc.command(false))

			if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
				t.Fatalf("result = %v, want a FAILED_PRECONDITION refusal", result)
			}
			if !proto.Equal(result.GetArchiveRefusal(), detail) {
				t.Fatalf("refusal = %v, want %v", result.GetArchiveRefusal(), detail)
			}
			if got := result.GetError(); got != "" && got != archiverefusal.Describe(detail, "", "") {
				t.Fatalf("error = %q, want it without names", got)
			}
			plain := proto.CloneOf(result)
			plain.SealedError = nil
			if wire := plain.String(); strings.Contains(wire, session) || strings.Contains(wire, file) {
				t.Fatalf("plaintext result names what would be lost: %v", plain)
			}
			opened := openResult(t, result.GetSealedError(), commandErrorIdentityFields).GetError()
			if opened != archiverefusal.Describe(detail, session, file) {
				t.Fatalf("opened error = %q, want the names", opened)
			}

			handler.returnErr = nil
			if result := dispatchResult(t, c, tc.command(true)); !result.GetOk() {
				t.Fatalf("consented result = %v", result)
			}
			if !slices.Equal(recorder.got, []bool{false, true}) {
				t.Fatalf("handler got consent %v, want [false true]", recorder.got)
			}
		})
	}
}
