package domain

import "time"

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
}
