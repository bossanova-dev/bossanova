package ui

import (
	"fmt"
	"strings"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// AgentAccountUtilParts is one usage window of an account, as every list and detail row draws it: the share
// used and, when known, how long until it resets. ok is false when the snapshot has no usable reading
// (none, never probed, or a rate-limit status that says nothing), so a caller shows an em dash instead
// of a made-up number.
func AgentAccountUtilParts(u *pb.UsageSnapshot, pct float64, reset *timestamppb.Timestamp, now time.Time) (pctStr, countdown string, ok bool) {
	if u == nil || u.GetFetchedAt() == nil || usageSnapshotUnsupported(u.GetStatus()) {
		return "", "", false
	}
	pctStr = fmt.Sprintf("%.0f%%", pct*100)
	if reset != nil {
		if d := reset.AsTime().Sub(now); d > 0 {
			countdown = CompactFutureDuration(d)
		}
	}
	return pctStr, countdown, true
}

// usageSnapshotUnsupported reports whether a usage probe could not
// authoritatively determine utilization, so the cell renders an em dash instead
// of a fabricated number. It mirrors the CLI's usageSnapshotUnsupported
// (api/cli/account/account.go) and rotation.UsageSnapshotProbeUnavailable, which this
// package cannot import across the module boundary.
func usageSnapshotUnsupported(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "unsupported", "rate_limit_plan_status_unsupported",
		"unspecified", "rate_limit_plan_status_unspecified":
		return true
	default:
		return false
	}
}
