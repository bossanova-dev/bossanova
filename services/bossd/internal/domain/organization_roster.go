package domain

// OrganizationRosterSnapshot retains the chains behind a verified organization head.
type OrganizationRosterSnapshot struct {
	Records []SignedRosterRecord
	Head    *DeviceRosterHead
	Members map[string]DeviceRosterSnapshot
	// Anchor is an organization roster head one of the owner's own devices, or
	// the owner at this machine, trusted out of band. It lets a member who never
	// signs a roster entry accept the admin-signed chain that extends it.
	Anchor *DeviceRosterHead `json:",omitempty"`
}

type SignedRosterRecord struct {
	Entry     []byte
	Signature []byte
}

// OrganizationRosterProblem is why one organization's roster is not verified,
// with what happens next or the one command that fixes it.
type OrganizationRosterProblem struct {
	OrganizationID string
	Message        string
	Remedy         string
}
