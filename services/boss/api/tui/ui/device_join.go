package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	joinFallbackBrowserName       = "A browser"
	joinFallbackComputerName      = "A computer"
	joinFallbackHostedServiceName = "Hosted service"
	joinLocationUnknownText       = "Location unknown"
)

type DeviceJoinClosedMsg struct {
	ReturnView View
}

func cleanJoinText(s string) string {
	return strings.TrimSpace(deviceroster.DisplayText(s))
}

// JoinDeviceInfo returns the display label and device kind decoded from the
// RequesterPayload that bossd signs, falling back to a kind-based name when
// the payload has no label or cannot be decoded. It ignores the unverified
// relay RequesterDeviceLabel field so the shown label matches what approval
// commits to the roster.
func JoinDeviceInfo(join *pb.LocalDeviceJoinRequest) (string, deviceroster.DeviceKind) {
	var kind deviceroster.DeviceKind
	if payload, err := deviceroster.DecodeJoinPayload(join.GetRequesterPayload()); err == nil {
		kind = payload.DeviceKind
		if label := cleanJoinText(payload.Label); label != "" {
			return label, kind
		}
	}
	switch kind {
	case deviceroster.DeviceKindHostedService:
		return joinFallbackHostedServiceName, kind
	case deviceroster.DeviceKindDaemon:
		return joinFallbackComputerName, kind
	default:
		return joinFallbackBrowserName, kind
	}
}

func JoinDeviceKindLabel(kind deviceroster.DeviceKind) string {
	switch kind {
	case deviceroster.DeviceKindBrowser:
		return "Browser"
	case deviceroster.DeviceKindDaemon:
		return "Computer"
	case deviceroster.DeviceKindHostedService:
		return "Hosted service"
	default:
		if clean := cleanJoinText(string(kind)); clean != "" {
			return clean
		}
		return "Device"
	}
}

func FormatJoinRequester(join *pb.LocalDeviceJoinRequest) string {
	return cleanJoinText(join.GetRequesterDisplayName())
}

func FormatJoinOwnerNote(organization string) string {
	if org := cleanJoinText(organization); org != "" {
		return "You can approve this as an owner of " + org + "."
	}
	return "You can approve this as an organization owner."
}

func FormatJoinLocation(loc *pb.ApproximateLocation) string {
	if loc == nil {
		return joinLocationUnknownText
	}
	parts := make([]string, 0, 3)
	for _, raw := range []string{loc.GetCity(), loc.GetRegion(), loc.GetCountryCode()} {
		if part := cleanJoinText(raw); part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return joinLocationUnknownText
	}
	return "Near " + strings.Join(parts, ", ") + " (approximate, from the network address)"
}

func FormatJoinNetworkPrefix(loc *pb.ApproximateLocation) string {
	return cleanJoinText(loc.GetNetworkPrefix())
}

func FormatJoinLocationWithPrefix(loc *pb.ApproximateLocation) string {
	location := FormatJoinLocation(loc)
	if prefix := FormatJoinNetworkPrefix(loc); prefix != "" {
		return location + " · " + prefix
	}
	return location
}

func FormatJoinRowDetail(join *pb.LocalDeviceJoinRequest) string {
	location := FormatJoinLocationWithPrefix(join.GetRequesterLocation())
	if requester := FormatJoinRequester(join); requester != "" {
		return requester + " · " + location
	}
	return location
}

// ValidJoinCode reports whether code is exactly six ASCII digits.
func ValidJoinCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

// FormatJoinCode formats a 6-character code as two groups of three separated
// by a space, returning other inputs unchanged.
func FormatJoinCode(code string) string {
	runes := []rune(code)
	if len(runes) != 6 {
		return code
	}
	return string(runes[:3]) + " " + string(runes[3:])
}

// JoinCountdown returns the remaining time until a join request expires as
// M:SS, clamped at 0:00.
func JoinCountdown(join *pb.LocalDeviceJoinRequest, now time.Time) string {
	if join == nil || join.GetExpiresAt() == nil {
		return "0:00"
	}
	left := max(0, int(join.GetExpiresAt().AsTime().Sub(now).Seconds()))
	return fmt.Sprintf("%d:%02d", left/60, left%60)
}

func IsJoinClaimedError(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := rpcerr.RosterUpgradeHeadline(err); ok {
		return false
	}
	switch rpcerr.KindOf(err) {
	case rpcerr.AlreadyExists:
		return true
	case rpcerr.FailedPrecondition:
		msg := strings.ToLower(rpcerr.Message(err))
		for _, excluded := range []string{"expired", "canceled", "cancelled", "not a roster member", "not member"} {
			if strings.Contains(msg, excluded) {
				return false
			}
		}
		for _, claimed := range []string{"out of order", "already", "claimed", "committed"} {
			if strings.Contains(msg, claimed) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// RecoveryPromptClosedMsg reports that the recovery-phrase pop-up closed and
// the app should return to ReturnView.
type RecoveryPromptClosedMsg struct {
	ReturnView View
}
