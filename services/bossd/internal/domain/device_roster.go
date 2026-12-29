package domain

import (
	"time"

	rostercontract "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

type DeviceRosterEntry struct {
	Seq       uint64
	Entry     []byte
	Signature []byte
	EntryHash [32]byte
	CreatedAt time.Time
}

type DeviceRosterHead struct {
	Seq        uint64
	EntryHash  [32]byte
	VerifiedAt time.Time
}

type DeviceRosterSnapshot struct {
	Entries []DeviceRosterEntry
	Head    *DeviceRosterHead
	// NewDevicePolicy is the newest signed choice of whether signing in lets a
	// device in, or nil when this computer never saw one.
	NewDevicePolicy *rostercontract.SignedNewDevicePolicy
}
