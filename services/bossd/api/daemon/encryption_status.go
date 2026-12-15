package server

import (
	"context"
	"errors"
	"os"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/contract/daemon/daemonbin"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/buildinfo"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	currentExecutable = os.Executable
	isReleaseBuild    = buildinfo.IsReleaseBuild
)

const (
	deviceRosterUpgradeMessage       = "Upgrade Bossanova on this machine: your device roster uses a newer format"
	organizationRosterUpgradeMessage = "Upgrade Bossanova on this machine: your organization roster uses a newer format"
)

func rosterUpgradeRemedy() string {
	exe, _ := currentExecutable()
	if daemonbin.IsHomebrewCellarBinary(exe) || isReleaseBuild() {
		return "Run 'brew upgrade bossanova' and 'boss daemon restart'."
	}
	return "Rebuild and restart Bossanova (or run 'brew upgrade bossanova' and 'boss daemon restart' if installed via Homebrew)."
}

// Encryption problem components, as GetEncryptionStatus names them.
const (
	encryptionComponentDeviceRoster       = "device-roster"
	encryptionComponentOrganizationRoster = "organization-roster"
	encryptionComponentContentKeys        = "content-keys"
)

type DeviceRosterStatus interface {
	Status() deviceroster.Status
	SyncError() error
	ApprovalWait() deviceroster.ApprovalWait
}

type OrganizationRosterProblems interface {
	Problems() []domain.OrganizationRosterProblem
}

type ContentKeyStatus interface {
	Status() contentkeys.Status
}

// EncryptionStatusSources are the three syncs whose failures keep sessions from
// leaving with their encrypted body. All are nil on a local-only daemon.
type EncryptionStatusSources struct {
	DeviceRoster       DeviceRosterStatus
	OrganizationRoster OrganizationRosterProblems
	ContentKeys        ContentKeyStatus
}

func (s *Server) GetEncryptionStatus(_ context.Context, _ *connect.Request[pb.GetEncryptionStatusRequest]) (*connect.Response[pb.GetEncryptionStatusResponse], error) {
	return connect.NewResponse(s.encryptionStatus.report()), nil
}

func (src EncryptionStatusSources) report() *pb.GetEncryptionStatusResponse {
	out := &pb.GetEncryptionStatusResponse{}
	if src.DeviceRoster == nil || src.ContentKeys == nil {
		return out
	}
	// Before anyone signs in, no session leaves this machine for the web, and
	// signing in sets encryption up by itself: there is nothing to report yet.
	if errors.Is(src.DeviceRoster.SyncError(), deviceroster.ErrNoOwner) {
		return out
	}
	out.IsAvailable = true
	status := src.DeviceRoster.Status()
	out.DeviceRosterState = status.State
	if problem := deviceRosterProblem(status, src.DeviceRoster.ApprovalWait(), src.DeviceRoster.SyncError()); problem != nil {
		out.Problems = append(out.Problems, problem)
	}
	if src.OrganizationRoster != nil {
		for _, p := range src.OrganizationRoster.Problems() {
			out.Problems = append(out.Problems, &pb.EncryptionProblem{Component: encryptionComponentOrganizationRoster, ScopeKind: "organization", ScopeId: p.OrganizationID, Message: p.Message, Remedy: p.Remedy})
		}
	}
	keys := src.ContentKeys.Status()
	if !keys.Checked.IsZero() {
		out.ContentKeysCheckedAt = timestamppb.New(keys.Checked)
	}
	for _, p := range keys.Problems() {
		problem := &pb.EncryptionProblem{Component: encryptionComponentContentKeys, Message: p.Message(), Remedy: p.Remedy()}
		switch {
		case errors.Is(p.Err, core.ErrUnknownEntryKind):
			problem.Message = deviceRosterUpgradeMessage
			problem.Remedy = rosterUpgradeRemedy()
		case errors.Is(p.Err, orgroster.ErrUnknownEntryKind):
			problem.Message = organizationRosterUpgradeMessage
			problem.Remedy = rosterUpgradeRemedy()
		}
		if p.Scope != nil {
			problem.ScopeId = p.Scope.ID
			problem.ScopeKind = "organization"
			if p.Scope.Kind == contentkey.ScopeUser {
				problem.ScopeKind = "user"
			}
		}
		out.Problems = append(out.Problems, problem)
	}
	return out
}

// deviceRosterProblem reports this machine's roster standing; nil while it is a
// member or before its first sync has finished. A non-member asks to join by
// itself, so its remedy is the approval, not a request.
func deviceRosterProblem(status deviceroster.Status, wait deviceroster.ApprovalWait, syncErr error) *pb.EncryptionProblem {
	problem := &pb.EncryptionProblem{Component: encryptionComponentDeviceRoster}
	switch {
	case errors.Is(syncErr, core.ErrUnknownEntryKind):
		problem.Message = deviceRosterUpgradeMessage
		problem.Remedy = rosterUpgradeRemedy()
	case status.State == deviceroster.Member:
		return nil
	case errors.Is(syncErr, deviceroster.ErrNoOwner):
		problem.Message = "no signed-in owner for this machine"
		problem.Remedy = "Run 'boss login' on this machine."
	case status.State == deviceroster.NotMember:
		problem.Message = "this machine is not on its owner's device roster"
		if detail := wait.Message(); detail != "" {
			problem.Message += "; " + detail
		}
		problem.Remedy = notMemberRemedy(wait.State)
	case syncErr != nil:
		problem.Message = "device roster sync failed: " + syncErr.Error()
		problem.Remedy = "bossd keeps the last verified roster and retries every 5 minutes. If this persists, run 'boss daemon restart'."
	default:
		return nil
	}
	return problem
}

func notMemberRemedy(state deviceroster.ApprovalWaitState) string {
	switch state {
	case deviceroster.ApprovalDeclined:
		return "Run 'boss devices request' on this machine to ask again, then approve it in Devices on a machine already on the roster."
	case deviceroster.ApprovalRevoked:
		return "This machine's identity was removed from the roster and cannot rejoin. Use a machine that is still on the roster."
	case deviceroster.ApprovalWaiting:
	}
	return "Approve this machine in Devices (TUI, Mac app or web) on a machine already on the roster; it asks by itself."
}
