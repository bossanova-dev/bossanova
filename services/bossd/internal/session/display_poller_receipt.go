package session

import "github.com/recurser/bossalib/kit/vcs"

// carriedReceiptDescriptionPrefix marks a boss/build receipt bossd carried
// forward rather than one a skill posted. Documented in
// docs/skills/commit-status-receipts.md.
const carriedReceiptDescriptionPrefix = "carried by bossd from "

// carriedReceiptDescription names the receipted head, and repeats that head's
// note that no review ran.
func carriedReceiptDescription(from string, unreviewed bool) string {
	description := carriedReceiptDescriptionPrefix + shortSHA(from)
	if unreviewed {
		description += "; " + vcs.ReviewDisabledReceipt + "; checked by CI only"
	}
	return description
}

// shortSHA is the first 12 characters of sha (all of it when shorter).
func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
