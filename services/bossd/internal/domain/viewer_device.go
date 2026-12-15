package domain

import "time"

// ViewerDeviceApproval binds a locally approved viewer device to its public keys.
type ViewerDeviceApproval struct {
	IsTeammate       bool
	TeammateRole     string
	ViewerDeviceID   string
	PublicKey        []byte
	SigningPublicKey []byte
	Label            string
	ApprovedAt       time.Time
	CreatedAt        time.Time
	// CanSignRosters is set only for an owner device whose kind may sign
	// roster changes; a hosted service never may.
	CanSignRosters bool
}
