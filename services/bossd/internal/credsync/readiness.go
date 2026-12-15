package credsync

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"sync"
	"time"
)

// ReadinessState is the daemon's credential-sharing verdict, in precedence order.
type ReadinessState string

// Readiness states. Unavailable and unknown never warn and never gate selection.
const (
	ReadinessUnavailable       ReadinessState = "unavailable"
	ReadinessUnknown           ReadinessState = "unknown"
	ReadinessRevoked           ReadinessState = "revoked"
	ReadinessUnenrolled        ReadinessState = "unenrolled"
	ReadinessEnrollmentExpired ReadinessState = "enrollment_expired"
	ReadinessEnrollmentPending ReadinessState = "enrollment_pending"
	ReadinessBootstrapUnpinned ReadinessState = "bootstrap_unpinned"
	ReadinessReady             ReadinessState = "ready"
)

// RemediationStep is one command and the machine that runs it. An empty
// MachineDaemonID on another machine means any enrolled machine.
type RemediationStep struct {
	MachineDaemonID string
	IsThisMachine   bool
	Command         string
}

// Readiness carries the verdict and the commands that move this daemon to ready.
type Readiness struct {
	State          ReadinessState
	IsRosterMember bool
	DaemonID       string
	ExpiresAt      time.Time
	// BootstrapDaemonID is the identity to pin: the bootstrap, or the first
	// unpinned approver on this daemon's chain.
	BootstrapDaemonID string
	ApproverDaemonIDs []string
	RemediationSteps  []RemediationStep
	CheckedAt         time.Time
}

// IsWarning reports a verdict an operator must act on.
func (r Readiness) IsWarning() bool {
	return r.State != "" && r.State != ReadinessReady && r.State != ReadinessUnknown && r.State != ReadinessUnavailable
}

// ReadinessInput is everything the evaluator reads. DevicePublicKey is
// derived locally, never taken from bosso.
type ReadinessInput struct {
	IsConfigured    bool
	IsRosterMember  bool
	DaemonID        string
	DevicePublicKey []byte
	Devices         []Device
	Err             error
	Pins            PinLookup
	Now             time.Time
}

// EvaluateReadiness is pure over the device list, the pin lookup and the clock.
func EvaluateReadiness(in ReadinessInput) Readiness {
	r := Readiness{IsRosterMember: in.IsRosterMember, State: ReadinessUnavailable, DaemonID: in.DaemonID, CheckedAt: in.Now}
	switch {
	case !in.IsConfigured || in.Pins == nil:
		return r
	case in.Err != nil:
		r.State = ReadinessUnknown
		return r
	}
	r.State = ownRowState(in, &r)
	if r.State == ReadinessReady {
		b, err := FindBootstrap(in.Devices, in.Pins)
		r.BootstrapDaemonID = displayableDaemonID(b.CandidateDaemonID)
		if errors.Is(err, ErrBootstrapUnpinned) {
			r.State = ReadinessBootstrapUnpinned
		} else if approver, unpinned := UnpinnedApprover(in.Devices, in.DaemonID, in.Pins); unpinned {
			r.State, r.BootstrapDaemonID = ReadinessBootstrapUnpinned, displayableDaemonID(approver)
		}
	}
	for _, d := range in.Devices {
		if d.DaemonID != in.DaemonID && d.Status == "enrolled" {
			r.ApproverDaemonIDs = append(r.ApproverDaemonIDs, d.DaemonID)
		}
	}
	sort.Strings(r.ApproverDaemonIDs)
	r.RemediationSteps = remediationSteps(r)
	return r
}

func ownRowState(in ReadinessInput, r *Readiness) ReadinessState {
	for _, d := range in.Devices {
		if d.DaemonID != in.DaemonID {
			continue
		}
		if len(in.DevicePublicKey) == 0 || !bytes.Equal(d.DevicePublicKey, in.DevicePublicKey) {
			return ReadinessUnenrolled
		}
		switch d.Status {
		case "enrolled":
			return ReadinessReady
		case "revoked":
			return ReadinessRevoked
		case "expired":
			r.ExpiresAt = d.ExpiresAt
			return ReadinessEnrollmentExpired
		case "pending":
			r.ExpiresAt = d.ExpiresAt
			if !d.ExpiresAt.IsZero() && !in.Now.Before(d.ExpiresAt) {
				return ReadinessEnrollmentExpired
			}
			return ReadinessEnrollmentPending
		default:
			return ReadinessUnenrolled
		}
	}
	return ReadinessUnenrolled
}

// Remediation joins the verified device roster: this machine requests, and an
// enrolled machine approves by comparing codes. Credential pin recovery below
// uses only sanitized daemon IDs and a fingerprint checked out of band.
const (
	requestCommand = "boss devices request"
	approveCommand = "boss devices approve <request>"
)

// daemonIDPattern mirrors bosso's daemon ID rule. Bosso supplies the IDs, so a
// hostile one is never shown as the machine a step runs on.
var daemonIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// displayableDaemonID drops an ID that is not a plain daemon ID, so remediation
// falls back to "any enrolled machine" instead of printing it.
func displayableDaemonID(id string) string {
	if daemonIDPattern.MatchString(id) {
		return id
	}
	return ""
}

// remediationSteps is the one place remediation commands are built.
func remediationSteps(r Readiness) []RemediationStep {
	request := RemediationStep{MachineDaemonID: r.DaemonID, IsThisMachine: true, Command: requestCommand}
	approve := RemediationStep{Command: approveCommand}
	// A roster member's pending row is approved by another enrolled roster
	// daemon on its own, and roster members are trusted without a pin, so an
	// unpinned approver is one that has not joined the roster yet. That daemon
	// asks to join by itself, so only the approval is left.
	if r.IsRosterMember {
		switch r.State {
		case ReadinessEnrollmentPending:
			return nil
		case ReadinessEnrollmentExpired, ReadinessUnenrolled:
			return []RemediationStep{{MachineDaemonID: r.DaemonID, IsThisMachine: true, Command: "boss account devices pin --renew"}}
		case ReadinessBootstrapUnpinned:
			return []RemediationStep{approve}
		default:
		}
	}
	switch r.State {
	case ReadinessEnrollmentExpired, ReadinessUnenrolled:
		return []RemediationStep{request, approve}
	case ReadinessEnrollmentPending:
		return []RemediationStep{approve}
	case ReadinessRevoked:
		return []RemediationStep{request}
	case ReadinessBootstrapUnpinned:
		target := r.BootstrapDaemonID
		if target == "" {
			target = "<approver-daemon-id>"
		}
		return []RemediationStep{
			{MachineDaemonID: r.BootstrapDaemonID, Command: "boss account devices pin"},
			{MachineDaemonID: r.DaemonID, IsThisMachine: true, Command: fmt.Sprintf("boss account devices pin %s --fingerprint <verified-credential-fingerprint>", target)},
		}
	default:
		return nil
	}
}

// ReadinessHolder caches the latest verdict for concurrent readers.
type ReadinessHolder struct {
	mu     sync.Mutex
	latest Readiness
	warned ReadinessState
}

// Load returns the cached verdict; its State is empty before the first evaluation.
func (h *ReadinessHolder) Load() Readiness {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.latest
}

// Store caches r and reports whether it is a transition into a warning state.
// Unknown keeps the last warned state, so a transient outage cannot re-warn.
func (h *ReadinessHolder) Store(r Readiness) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.latest = r
	if r.State == ReadinessUnknown || r.State == h.warned {
		return false
	}
	h.warned = r.State
	return r.IsWarning()
}
