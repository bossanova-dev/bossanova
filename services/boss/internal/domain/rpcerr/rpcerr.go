// Package rpcerr classifies RPC failures without depending on a transport.
package rpcerr

import (
	"errors"
	"os"
	"strings"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/contract/daemon/daemonbin"
	"github.com/recurser/bossalib/kit/buildinfo"
)

type Kind string

const (
	Unknown            Kind = "unknown"
	Canceled           Kind = "canceled"
	InvalidArgument    Kind = "invalid_argument"
	DeadlineExceeded   Kind = "deadline_exceeded"
	NotFound           Kind = "not_found"
	AlreadyExists      Kind = "already_exists"
	PermissionDenied   Kind = "permission_denied"
	ResourceExhausted  Kind = "resource_exhausted"
	FailedPrecondition Kind = "failed_precondition"
	Aborted            Kind = "aborted"
	OutOfRange         Kind = "out_of_range"
	Unimplemented      Kind = "unimplemented"
	Internal           Kind = "internal"
	Unavailable        Kind = "unavailable"
	DataLoss           Kind = "data_loss"
	Unauthenticated    Kind = "unauthenticated"
)

func (k Kind) String() string { return string(k) }
func KindOf(err error) Kind {
	var classified interface{ RPCKind() Kind }
	if errors.As(err, &classified) {
		return classified.RPCKind()
	}
	return Unknown
}

type failure struct {
	kind Kind
	err  error
}

func (e *failure) Error() string {
	if e.err == nil {
		return e.kind.String()
	}
	return e.kind.String() + ": " + e.err.Error()
}
func (e *failure) Unwrap() error { return e.err }
func (e *failure) RPCKind() Kind { return e.kind }
func (e *failure) RPCMessage() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}
func New(kind Kind, err error) error { return &failure{kind: kind, err: err} }

// Message returns the peer's original message when the transport provided one.
func Message(err error) string {
	if err == nil {
		return ""
	}
	var source interface{ RPCMessage() string }
	if errors.As(err, &source) {
		return source.RPCMessage()
	}
	return err.Error()
}

// Detail returns the first decoded error detail of type T the transport
// attached to err, when the transport exposes decoded details.
func Detail[T any](err error) (T, bool) {
	var zero T
	var source interface{ RPCDetails() []any }
	if !errors.As(err, &source) {
		return zero, false
	}
	for _, detail := range source.RPCDetails() {
		if typed, ok := detail.(T); ok {
			return typed, true
		}
	}
	return zero, false
}
func IsWireError(err error) bool {
	var source interface{ RPCWireError() bool }
	return errors.As(err, &source) && source.RPCWireError()
}

const (
	// DeviceRosterUpgradeHeadline is shown when a device roster carries an entry
	// kind newer than this machine's binary understands.
	DeviceRosterUpgradeHeadline = "Upgrade Bossanova on this machine: your device roster uses a newer format"
	// OrganizationRosterUpgradeHeadline is shown when an organization roster
	// carries an entry kind newer than this machine's binary understands.
	OrganizationRosterUpgradeHeadline = "Upgrade Bossanova on this machine: your organization roster uses a newer format"
)

var (
	currentExecutable = os.Executable
	isReleaseBuild    = buildinfo.IsReleaseBuild
)

// SetUpgradeInstallProbes overrides how RosterUpgradeRemedy detects Homebrew
// and release installations, returning a function that restores the previous probes.
func SetUpgradeInstallProbes(execPath func() (string, error), releaseBuild func() bool) func() {
	prevExec, prevRelease := currentExecutable, isReleaseBuild
	if execPath != nil {
		currentExecutable = execPath
	}
	if releaseBuild != nil {
		isReleaseBuild = releaseBuild
	}
	return func() {
		currentExecutable, isReleaseBuild = prevExec, prevRelease
	}
}

// RosterUpgradeRemedy returns the install-appropriate upgrade command for this
// machine: `brew upgrade bossanova` and `boss daemon restart` for Homebrew or
// release builds, or rebuild and restart guidance for local dev builds.
func RosterUpgradeRemedy() string {
	return RosterUpgradeRemedyForHost("")
}

// RosterUpgradeRemedyForHost returns the upgrade remedy for the target daemon:
// local install probes when host is empty, or host-qualified remote guidance
// when driving a daemon over --host.
func RosterUpgradeRemedyForHost(host string) string {
	if host = strings.TrimSpace(host); host != "" {
		return "On " + host + ", upgrade Bossanova (for example, 'brew upgrade bossanova' and 'boss daemon restart', or rebuild and restart Bossanova)."
	}
	exe, _ := currentExecutable()
	if daemonbin.IsHomebrewCellarBinary(exe) || isReleaseBuild() {
		return "Run 'brew upgrade bossanova' and 'boss daemon restart'."
	}
	return "Rebuild and restart Bossanova (or run 'brew upgrade bossanova' and 'boss daemon restart' if installed via Homebrew)."
}

// RosterUpgradeHeadline reports whether err is a roster unknown-entry-kind
// error (via sentinel or wire message from a current or older bossd) and
// returns the matching user-facing upgrade headline for this machine.
func RosterUpgradeHeadline(err error) (string, bool) {
	return RosterUpgradeHeadlineForHost(err, "")
}

// RosterUpgradeHeadlineForHost reports whether err is a roster unknown-entry-kind
// error and returns the matching user-facing upgrade headline, naming host when
// driving a remote daemon over --host.
func RosterUpgradeHeadlineForHost(err error, host string) (string, bool) {
	if err == nil {
		return "", false
	}
	var headline string
	switch {
	case errors.Is(err, deviceroster.ErrUnknownEntryKind):
		headline = DeviceRosterUpgradeHeadline
	case errors.Is(err, orgroster.ErrUnknownEntryKind):
		headline = OrganizationRosterUpgradeHeadline
	default:
		var ok bool
		headline, ok = RosterUpgradeHeadlineForMessage(Message(err))
		if !ok {
			headline, ok = RosterUpgradeHeadlineForMessage(err.Error())
		}
		if !ok {
			return "", false
		}
	}
	if host = strings.TrimSpace(host); host != "" {
		headline = strings.Replace(headline, "on this machine", "on "+host, 1)
	}
	return headline, true
}

// RosterUpgradeHeadlineForMessage reports whether a daemon-supplied message
// carries an unknown roster entry kind (including raw errors from an older
// bossd) and returns the matching user-facing upgrade headline.
func RosterUpgradeHeadlineForMessage(message string) (string, bool) {
	if message == "" {
		return "", false
	}
	for _, rawLine := range strings.Split(stripQuoted(message), "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if matchDeviceRosterUpgrade(line) {
			return DeviceRosterUpgradeHeadline, true
		}
		if matchOrgRosterUpgrade(line) {
			return OrganizationRosterUpgradeHeadline, true
		}
	}
	return "", false
}

// stripQuoted replaces double-quoted string literals (honoring backslash
// escapes) with empty quotes so untrusted values formatted with %q cannot
// smuggle sentinel substrings into message-based upgrade detection.
func stripQuoted(s string) string {
	if !strings.ContainsRune(s, '"') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inQuote := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inQuote {
			if c == '"' {
				inQuote = true
				b.WriteString(`""`)
				continue
			}
			b.WriteByte(c)
			continue
		}
		if escaped {
			escaped = false
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '"':
			inQuote = false
		case '\n':
			inQuote = false
			b.WriteByte(c)
		}
	}
	return b.String()
}

func matchRosterMarker(line, marker string, forbidden ...string) (string, bool) {
	idx := strings.Index(line, marker)
	if idx < 0 {
		return "", false
	}
	prefix := line[:idx]
	if prefix != "" && !strings.HasSuffix(prefix, ": ") {
		return "", false
	}
	for _, f := range forbidden {
		if strings.Contains(prefix, f) {
			return "", false
		}
	}
	return line[idx+len(marker):], true
}

func isUnknownKindSuffix(rest string, allowEmpty, allowOrgSeq bool) bool {
	if allowEmpty && rest == "" {
		return true
	}
	if strings.HasPrefix(rest, `: unknown kind ""`) {
		return true
	}
	return allowOrgSeq && strings.HasPrefix(rest, " (seq ") &&
		!strings.Contains(rest, "unverified unknown kind") &&
		strings.Contains(rest, `: unknown kind ""`)
}

func matchDeviceRosterUpgrade(line string) bool {
	if rest, ok := matchRosterMarker(line, deviceroster.ErrUnknownEntryKind.Error(), "deviceroster: "); ok {
		return isUnknownKindSuffix(rest, true, false)
	}
	if rest, ok := matchRosterMarker(line, "deviceroster: invalid entry", "deviceroster: "); ok {
		return isUnknownKindSuffix(rest, false, false)
	}
	return false
}

func matchOrgRosterUpgrade(line string) bool {
	if rest, ok := matchRosterMarker(line, orgroster.ErrUnknownEntryKind.Error(), "orgroster: ", "deviceroster: "); ok {
		return isUnknownKindSuffix(rest, true, true)
	}
	if rest, ok := matchRosterMarker(line, "orgroster: invalid entry", "orgroster: ", "deviceroster: "); ok {
		return isUnknownKindSuffix(rest, false, true)
	}
	return false
}

// RosterUpgradeMessage formats the full user-facing upgrade message (headline
// plus upgrade command) when err is an unknown-entry-kind roster error.
func RosterUpgradeMessage(err error) (string, bool) {
	return RosterUpgradeMessageForHost(err, "")
}

// RosterUpgradeMessageForHost formats the full user-facing upgrade message for
// the target host (or this machine when host is empty).
func RosterUpgradeMessageForHost(err error, host string) (string, bool) {
	headline, ok := RosterUpgradeHeadlineForHost(err, host)
	if !ok {
		return "", false
	}
	return headline + ". " + RosterUpgradeRemedyForHost(host), true
}

type rosterUpgradeError struct {
	msg string
	err error
}

func (e rosterUpgradeError) Error() string { return e.msg }
func (e rosterUpgradeError) Unwrap() error { return e.err }

// FormatRosterUpgradeError replaces an unknown-entry-kind roster error with a
// clear upgrade error while preserving the underlying error chain via Unwrap.
// All other errors are returned unchanged.
func FormatRosterUpgradeError(err error) error {
	return FormatRosterUpgradeErrorForHost(err, "")
}

// FormatRosterUpgradeErrorForHost replaces an unknown-entry-kind roster error
// with host-appropriate upgrade guidance while preserving Unwrap.
func FormatRosterUpgradeErrorForHost(err error, host string) error {
	msg, ok := RosterUpgradeMessageForHost(err, host)
	if !ok {
		return err
	}
	return rosterUpgradeError{msg: msg, err: err}
}
