package display

import pb "github.com/recurser/bossalib/gen/bossanova/v1"

// AutoArchiveLabel is the short name of the automatic rule that archived a
// session, or "" when no rule did.
func AutoArchiveLabel(reason pb.AutoArchiveReason) string {
	switch reason {
	case pb.AutoArchiveReason_AUTO_ARCHIVE_REASON_PR_CLOSED:
		return "PR closed"
	case pb.AutoArchiveReason_AUTO_ARCHIVE_REASON_IDLE:
		return "idle"
	default:
		return ""
	}
}

// AutoArchiveHoldNote says why an automatic archive left a session alone, or ""
// when none did.
func AutoArchiveHoldNote(hold pb.AutoArchiveHold) string {
	switch hold {
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNCOMMITTED_CHANGES:
		return "it has uncommitted changes"
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNPUSHED_COMMITS:
		return "it has unpushed commits"
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES:
		return "it has files that are not in git"
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_WORKTREE_STATE:
		return "its worktree is locked, mid-rebase or holds a submodule"
	case pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_CHECK_FAILED:
		return "its files could not be checked"
	default:
		return ""
	}
}
