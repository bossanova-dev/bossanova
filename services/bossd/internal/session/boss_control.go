package session

import "github.com/recurser/bossalib/contract/daemon/chatcontrol"

// BossControlCommand is a parsed account-switch directive intercepted by bossd.
type BossControlCommand = chatcontrol.Command

// ParseBossControlCommand parses the account-switch directives shared with bosso.
func ParseBossControlCommand(message string) (*BossControlCommand, bool) {
	return chatcontrol.ParseSwitch(message)
}
