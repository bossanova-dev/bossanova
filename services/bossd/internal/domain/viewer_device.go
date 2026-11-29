package domain

import "time"

// ViewerDeviceApproval binds a locally approved viewer device to its public keys.
type ViewerDeviceApproval struct {
	ViewerDeviceID   string
	PublicKey        []byte
	SigningPublicKey []byte
	Label            string
	ApprovedAt       time.Time
	CreatedAt        time.Time
}
