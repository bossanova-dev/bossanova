package display

import (
	"strings"
	"unicode"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SyncHoldReason is the daemon's sentence for why a third-party account has not
// reached the user's other machines, or "" when nothing holds it. The sentence
// can carry a device label that a peer chose, so control and format characters
// and line breaks are dropped here as well: an escape sequence in a label must
// not restyle or forge the lines around it. A daemon from before this field
// sends nothing, so older daemons show no reason.
func SyncHoldReason(a *pb.AgentAccount) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, a.GetCredentialSyncHoldReason())
}
