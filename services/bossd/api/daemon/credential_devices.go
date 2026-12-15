package server

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/recurser/bossd/internal/devicekey"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// CredentialDeviceUpstream is the daemon-authenticated enrollment transport.
type CredentialDeviceUpstream interface {
	RequestAgentCredentialDeviceEnrollment(context.Context, *connect.Request[pb.RequestAgentCredentialDeviceEnrollmentRequest]) (*connect.Response[pb.RequestAgentCredentialDeviceEnrollmentResponse], error)
	ListAgentCredentialDevices(context.Context, *connect.Request[pb.ListAgentCredentialDevicesRequest]) (*connect.Response[pb.ListAgentCredentialDevicesResponse], error)
	ApproveAgentCredentialDevice(context.Context, *connect.Request[pb.ApproveAgentCredentialDeviceRequest]) (*connect.Response[pb.ApproveAgentCredentialDeviceResponse], error)
	RevokeAgentCredentialDevice(context.Context, *connect.Request[pb.RevokeAgentCredentialDeviceRequest]) (*connect.Response[pb.RevokeAgentCredentialDeviceResponse], error)
}

// CredentialDeviceConfig provides local keyring access and a rotating daemon-session token.
type CredentialDeviceConfig struct {
	DaemonID       string
	IdentityKey    ed25519.PrivateKey
	LoadKey        func(string) (*ecdh.PrivateKey, error)
	RotateKey      func(string) (*ecdh.PrivateKey, error)
	Client         CredentialDeviceUpstream
	SessionToken   func() string
	PinIdentity    func(string, ed25519.PublicKey) error
	OnTrustChanged func(context.Context)
	// PinnedIdentity reads local pins; nil means credential sharing is not configured.
	PinnedIdentity credsync.PinLookup
	Roster         credsync.CredentialRoster
	// ReadinessInterval bounds how stale the cached readiness may be (default five minutes).
	ReadinessInterval time.Duration
	Now               func() time.Time
	// Logger receives one warning per transition into a non-ready state.
	Logger *zerolog.Logger
}

// CredentialDeviceService keeps private keys behind local keyring access.
type CredentialDeviceService struct {
	mu        sync.Mutex
	config    CredentialDeviceConfig
	refreshMu sync.Mutex
	readiness credsync.ReadinessHolder
}

// NewCredentialDeviceService constructs the local enrollment service.
func NewCredentialDeviceService(config CredentialDeviceConfig) *CredentialDeviceService {
	return &CredentialDeviceService{config: config}
}

func (d *CredentialDeviceService) authorize(header interface{ Set(string, string) }) {
	if d.config.SessionToken != nil {
		header.Set("Authorization", "Bearer "+d.config.SessionToken())
	}
}
func (d *CredentialDeviceService) list(ctx context.Context) ([]*pb.AgentCredentialDevice, error) {
	if d.config.Client == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("upstream is not configured"))
	}
	r := connect.NewRequest(&pb.ListAgentCredentialDevicesRequest{})
	d.authorize(r.Header())
	response, err := d.config.Client.ListAgentCredentialDevices(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, entry := range response.Msg.Devices {
		entry.Fingerprint, err = core.Fingerprint(entry.IdentityPublicKey, entry.DevicePublicKey)
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
	}
	return response.Msg.Devices, nil
}

// EnsureEnrollment runs on every upstream connect; errors are retryable on the next connect.
func (d *CredentialDeviceService) EnsureEnrollment(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	key, hasRoster, err := d.enrollmentKey()
	if err != nil {
		return err
	}
	devices, err := d.list(ctx)
	if err != nil {
		return err
	}
	rotated := false
	for _, entry := range devices {
		if entry.DaemonId != d.config.DaemonID {
			continue
		}
		switch credentialEnrollmentStatus(entry.Status, hasRoster) {
		case "enrolled":
			if subtle.ConstantTimeCompare(key.PublicKey().Bytes(), entry.DevicePublicKey) == 1 {
				return nil
			}
		case "pending":
			if subtle.ConstantTimeCompare(key.PublicKey().Bytes(), entry.DevicePublicKey) == 1 && entry.ExpiresAt != nil && time.Now().Before(entry.ExpiresAt.AsTime()) {
				return nil
			}
		case "revoked":
			if d.config.RotateKey == nil {
				return errors.New("device key rotation is unavailable")
			}
			// Only rotate the revoked public key: a prior request failure may already have rotated it.
			if subtle.ConstantTimeCompare(key.PublicKey().Bytes(), entry.DevicePublicKey) == 1 {
				rotated = true
				key, err = d.config.RotateKey(d.config.DaemonID)
				if err != nil {
					return err
				}
			}
		}
	}
	err = d.requestEnrollment(ctx, key)
	if rotated || hasRoster || !isCredentialDeviceKeyRevoked(err) {
		return err
	}
	if d.config.RotateKey == nil {
		return errors.New("device key rotation is unavailable")
	}
	key, err = d.config.RotateKey(d.config.DaemonID)
	if err != nil {
		return err
	}
	return d.requestEnrollment(ctx, key)
}

func isCredentialDeviceKeyRevoked(err error) bool {
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		return false
	}
	for _, detail := range connectErr.Details() {
		value, err := detail.Value()
		if err != nil {
			continue
		}
		if _, ok := value.(*pb.AgentCredentialDeviceKeyRevoked); ok {
			return true
		}
	}
	return false
}

func (d *CredentialDeviceService) requestEnrollment(ctx context.Context, key *ecdh.PrivateKey) error {
	signature, err := devicekey.SignEnrollmentRequest(d.config.IdentityKey, devicekey.EnrollmentRequest{DaemonID: d.config.DaemonID, DevicePub: key.PublicKey().Bytes()})
	if err != nil {
		return err
	}
	bootstrapApproval, err := devicekey.SignApproval(d.config.IdentityKey, devicekey.Approval{ApproverDaemonID: d.config.DaemonID, DaemonID: d.config.DaemonID, DevicePub: key.PublicKey().Bytes()})
	if err != nil {
		return err
	}
	request := connect.NewRequest(&pb.RequestAgentCredentialDeviceEnrollmentRequest{DevicePublicKey: key.PublicKey().Bytes(), RequestSignature: signature, BootstrapApprovalSignature: bootstrapApproval})
	d.authorize(request.Header())
	_, err = d.config.Client.RequestAgentCredentialDeviceEnrollment(ctx, request)
	return err
}

func (s *Server) GetAgentCredentialDeviceStatus(ctx context.Context, _ *connect.Request[pb.GetAgentCredentialDeviceStatusRequest]) (*connect.Response[pb.GetAgentCredentialDeviceStatusResponse], error) {
	d := s.credentialDevices
	if d == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("device enrollment is not configured"))
	}
	device, err := d.status(ctx)
	if err != nil {
		return nil, err
	}
	readiness := credentialReadinessToProto(d.currentReadiness(ctx))
	return connect.NewResponse(&pb.GetAgentCredentialDeviceStatusResponse{Device: device, Readiness: readiness}), nil
}

func (s *Server) RenewAgentCredentialDeviceEnrollment(ctx context.Context, _ *connect.Request[pb.RenewAgentCredentialDeviceEnrollmentRequest]) (*connect.Response[pb.RenewAgentCredentialDeviceEnrollmentResponse], error) {
	d := s.credentialDevices
	if d == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("device enrollment is not configured"))
	}
	err := d.EnsureEnrollment(ctx)
	d.RefreshReadiness(ctx)
	if err != nil {
		return nil, err
	}
	device, err := d.status(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.RenewAgentCredentialDeviceEnrollmentResponse{Device: device}), nil
}

func (d *CredentialDeviceService) status(ctx context.Context) (*pb.AgentCredentialDevice, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.config.LoadKey == nil || len(d.config.IdentityKey) != ed25519.PrivateKeySize {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("device identity is unavailable"))
	}
	key, err := d.config.LoadKey(d.config.DaemonID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("device key unavailable"))
	}
	identity := ed25519.PublicKey(append([]byte(nil), d.config.IdentityKey[ed25519.SeedSize:]...))
	device := &pb.AgentCredentialDevice{DaemonId: d.config.DaemonID, Status: "unenrolled"}
	devices, err := d.list(ctx)
	if err != nil {
		return nil, err
	}
	for _, entry := range devices {
		if entry.DaemonId == d.config.DaemonID {
			device = entry
			if subtle.ConstantTimeCompare(key.PublicKey().Bytes(), entry.DevicePublicKey) != 1 {
				device.Status = "unenrolled"
			}
			break
		}
	}
	// The new machine's display is the out-of-band trust anchor: never display bosso's key as this machine's.
	device.IdentityPublicKey = identity
	device.DevicePublicKey = key.PublicKey().Bytes()
	device.Fingerprint, err = core.Fingerprint(identity, device.DevicePublicKey)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return device, nil
}
func (s *Server) ListAgentCredentialDevices(ctx context.Context, _ *connect.Request[pb.ListAgentCredentialDevicesRequest]) (*connect.Response[pb.ListAgentCredentialDevicesResponse], error) {
	if s.credentialDevices == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("device enrollment is not configured"))
	}
	devices, err := s.credentialDevices.list(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.ListAgentCredentialDevicesResponse{Devices: devices}), nil
}
func normalizeDeviceFingerprint(value string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToUpper(value))
}
func (s *Server) ApproveAgentCredentialDevice(ctx context.Context, req *connect.Request[pb.ApproveAgentCredentialDeviceRequest]) (*connect.Response[pb.ApproveAgentCredentialDeviceResponse], error) {
	d := s.credentialDevices
	if d == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("device enrollment is not configured"))
	}
	devices, err := d.list(ctx)
	if err != nil {
		return nil, err
	}
	for _, entry := range devices {
		if entry.DaemonId != req.Msg.DaemonId {
			continue
		}
		if entry.Status != "enrolled" {
			if err := s.requireCredentialRosterMember(ctx, entry); err != nil {
				return nil, err
			}
		}
		actual := normalizeDeviceFingerprint(entry.Fingerprint)
		typed := normalizeDeviceFingerprint(req.Msg.Fingerprint)
		if typed == "" || subtle.ConstantTimeCompare([]byte(actual), []byte(typed)) != 1 {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("fingerprint does not match — do not approve"))
		}
		if d.config.PinIdentity != nil {
			if err := d.config.PinIdentity(entry.DaemonId, ed25519.PublicKey(entry.IdentityPublicKey)); err != nil {
				return nil, connect.NewError(connect.CodeInternal, errors.New("could not persist verified device identity"))
			}
		}
		// Confirming an already enrolled device pins its identity on this daemon.
		// This lets a newly approved device verify the bootstrap chain out of band.
		if entry.Status == "enrolled" {
			d.trustChanged(ctx)
			return connect.NewResponse(&pb.ApproveAgentCredentialDeviceResponse{}), nil
		}
		response, err := d.approve(ctx, entry)
		if err == nil {
			d.trustChanged(ctx)
		}
		return response, err
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("device not found"))
}

// approve signs this daemon's approval of entry's device key. Callers must
// already have authenticated that key for entry's daemon.
func (d *CredentialDeviceService) approve(ctx context.Context, entry *pb.AgentCredentialDevice) (*connect.Response[pb.ApproveAgentCredentialDeviceResponse], error) {
	signature, err := devicekey.SignApproval(d.config.IdentityKey, devicekey.Approval{ApproverDaemonID: d.config.DaemonID, DaemonID: entry.DaemonId, DevicePub: entry.DevicePublicKey})
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	request := connect.NewRequest(&pb.ApproveAgentCredentialDeviceRequest{DaemonId: entry.DaemonId, ApprovalSignature: signature})
	d.authorize(request.Header())
	return d.config.Client.ApproveAgentCredentialDevice(ctx, request)
}

func (d *CredentialDeviceService) trustChanged(ctx context.Context) {
	if d.config.OnTrustChanged != nil {
		d.config.OnTrustChanged(ctx)
	}
	d.RefreshReadiness(ctx)
}
func (s *Server) RevokeAgentCredentialDevice(ctx context.Context, req *connect.Request[pb.RevokeAgentCredentialDeviceRequest]) (*connect.Response[pb.RevokeAgentCredentialDeviceResponse], error) {
	d := s.credentialDevices
	if d == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("device enrollment is not configured"))
	}
	if err := d.revokeRegistry(ctx, req.Msg.DaemonId); err != nil {
		return nil, err
	}
	if rosterID, err := s.revokeRosterDaemon(ctx, d.config.DaemonID, req.Msg.DaemonId); err != nil {
		next := "its device-roster entry could not be checked, so it may still receive credentials; if it is on the roster, revoke its entry with `boss devices revoke <device>`"
		if rosterID != "" {
			next = "its device-roster entry " + rosterID + " was not revoked, so it can still receive credentials; run `boss devices revoke " + rosterID + "`"
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("credential device %s was revoked in the cloud registry, but %s on another daemon that is an active roster member: %w", req.Msg.DaemonId, next, err))
	}
	return connect.NewResponse(&pb.RevokeAgentCredentialDeviceResponse{}), nil
}

func (d *CredentialDeviceService) revokeRegistry(ctx context.Context, daemonID string) error {
	if d.config.Client == nil {
		return errors.New("upstream is not configured")
	}
	signature, err := devicekey.SignRevocation(d.config.IdentityKey, devicekey.Revocation{RevokerDaemonID: d.config.DaemonID, DaemonID: daemonID})
	if err != nil {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	request := connect.NewRequest(&pb.RevokeAgentCredentialDeviceRequest{DaemonId: daemonID, RevocationSignature: signature})
	d.authorize(request.Header())
	_, err = d.config.Client.RevokeAgentCredentialDevice(ctx, request)
	return err
}

var errOwnRosterEntry = errors.New("a daemon does not revoke its own roster entry")

// revokeRosterDaemon signs the roster revocation that roster-aware daemons
// honour: an unsigned registry revocation alone never removes a roster member
// from credential recipients. A daemon absent from the roster needs nothing
// more. This daemon never tombstones its own roster identity this way; it
// reports its active entry so another member can revoke it.
func (s *Server) revokeRosterDaemon(ctx context.Context, ownID, daemonID string) (string, error) {
	if s.rosterDevices == nil {
		return "", nil
	}
	details, err := s.rosterDevices.Devices(ctx)
	if err != nil {
		return "", err
	}
	for _, d := range details.Devices {
		if d.Device.Active && d.Device.Kind == core.DeviceKindDaemon && d.Device.CloudID == daemonID {
			if daemonID == ownID {
				return d.Device.ID, errOwnRosterEntry
			}
			return d.Device.ID, s.rosterDevices.SignRevoke(ctx, d.Device.ID)
		}
	}
	return "", nil
}

// DefaultCredentialReadinessInterval is how stale a cached verdict may get.
const DefaultCredentialReadinessInterval = 5 * time.Minute

// Readiness returns the cached credential-sharing verdict; State is empty before the first refresh.
func (d *CredentialDeviceService) Readiness() credsync.Readiness {
	if d == nil {
		return credsync.Readiness{}
	}
	return d.readiness.Load()
}

// RefreshReadiness re-evaluates readiness from the device list and local pins.
// It never takes the enrollment lock, so it cannot order against Receive, and
// it never requests enrollment.
func (d *CredentialDeviceService) RefreshReadiness(ctx context.Context) credsync.Readiness {
	if d == nil {
		return credsync.Readiness{}
	}
	d.refreshMu.Lock()
	defer d.refreshMu.Unlock()
	r := credsync.EvaluateReadiness(d.readinessInput(ctx))
	if d.readiness.Store(r) {
		event := d.logger().Warn().Str("state", string(r.State)).Str("daemon_id", r.DaemonID)
		if len(r.RemediationSteps) > 0 {
			event = event.Str("remediation", r.RemediationSteps[0].Command)
		}
		event.Msg("credential sharing is not ready")
	}
	return r
}

func (d *CredentialDeviceService) logger() *zerolog.Logger {
	if d.config.Logger != nil {
		return d.config.Logger
	}
	nop := zerolog.Nop()
	return &nop
}

func (d *CredentialDeviceService) readinessInterval() time.Duration {
	if d.config.ReadinessInterval > 0 {
		return d.config.ReadinessInterval
	}
	return DefaultCredentialReadinessInterval
}

func (d *CredentialDeviceService) now() time.Time {
	if d.config.Now != nil {
		return d.config.Now()
	}
	return time.Now()
}

// currentReadiness returns the cached verdict, refreshing one older than the interval.
func (d *CredentialDeviceService) currentReadiness(ctx context.Context) credsync.Readiness {
	r := d.readiness.Load()
	if r.State == "" || d.now().Sub(r.CheckedAt) > d.readinessInterval() {
		return d.RefreshReadiness(ctx)
	}
	return r
}

func (d *CredentialDeviceService) readinessInput(ctx context.Context) credsync.ReadinessInput {
	in := credsync.ReadinessInput{DaemonID: d.config.DaemonID, Now: d.now()}
	if d.config.PinnedIdentity != nil {
		in.Pins = credsync.RosterPins(d.config.PinnedIdentity, d.config.Roster)
	}
	in.IsConfigured = d.config.Client != nil && d.config.LoadKey != nil && len(d.config.IdentityKey) == ed25519.PrivateKeySize
	if !in.IsConfigured || in.Pins == nil {
		return in
	}
	key, err := d.config.LoadKey(d.config.DaemonID)
	if err != nil {
		in.Err = err
		return in
	}
	if d.config.Roster != nil {
		roster, err := d.config.Roster.CredentialDevices()
		if err != nil {
			in.Err = err
			return in
		}
		own := roster[string(d.config.IdentityKey[ed25519.SeedSize:])]
		in.IsRosterMember = own.Active && own.CloudID == d.config.DaemonID
	}
	in.DevicePublicKey = key.PublicKey().Bytes()
	devices, err := d.list(ctx)
	if err != nil {
		in.Err = err
		return in
	}
	for _, entry := range devices {
		in.Devices = append(in.Devices, credentialDeviceFromProto(entry))
	}
	return in
}

// credentialDeviceFromProto keeps the fields readiness reads; bosso's evidence is never a pin.
func credentialDeviceFromProto(d *pb.AgentCredentialDevice) credsync.Device {
	device := credsync.Device{DaemonID: d.GetDaemonId(), Status: d.GetStatus(), ApprovedByDaemonID: d.GetApprovedByDaemonId(), DevicePublicKey: d.GetDevicePublicKey()}
	if d.GetExpiresAt() != nil {
		device.ExpiresAt = d.GetExpiresAt().AsTime()
	}
	return device
}

func credentialReadinessToProto(r credsync.Readiness) *pb.CredentialDeviceReadiness {
	out := &pb.CredentialDeviceReadiness{State: string(r.State), BootstrapDaemonId: r.BootstrapDaemonID, ApproverDaemonIds: r.ApproverDaemonIDs}
	for _, step := range r.RemediationSteps {
		out.RemediationSteps = append(out.RemediationSteps, &pb.CredentialDeviceRemediationStep{MachineDaemonId: step.MachineDaemonID, IsThisMachine: step.IsThisMachine, Command: step.Command})
	}
	if !r.CheckedAt.IsZero() {
		out.CheckedAt = timestamppb.New(r.CheckedAt)
	}
	if !r.ExpiresAt.IsZero() {
		out.ExpiresAt = timestamppb.New(r.ExpiresAt)
	}
	return out
}

func (d *CredentialDeviceService) rosterEnrollment() (bool, error) {
	if d.config.Roster == nil {
		return false, nil
	}
	devices, err := d.config.Roster.CredentialDevices()
	if err != nil || devices == nil {
		return false, err
	}
	if member, known := devices[string(d.config.IdentityKey[ed25519.SeedSize:])]; known && (!member.Active || member.CloudID != d.config.DaemonID) {
		return true, credsync.ErrOwnDeviceUnverified
	}
	return true, nil
}

func (d *CredentialDeviceService) enrollmentKey() (*ecdh.PrivateKey, bool, error) {
	if d.config.LoadKey == nil || len(d.config.IdentityKey) != ed25519.PrivateKeySize {
		return nil, false, errors.New("device identity is unavailable")
	}
	hasRoster, err := d.rosterEnrollment()
	if err != nil {
		return nil, false, err
	}
	key, err := d.config.LoadKey(d.config.DaemonID)
	return key, hasRoster, err
}

func credentialEnrollmentStatus(status string, hasRoster bool) string {
	if hasRoster && status == "revoked" {
		return "enrolled"
	}
	return status
}
