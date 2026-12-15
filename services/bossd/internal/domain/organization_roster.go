package domain

// OrganizationRosterSnapshot retains the chains behind a verified organization head.
type OrganizationRosterSnapshot struct {
	Records []SignedRosterRecord
	Head    *DeviceRosterHead
	Members map[string]DeviceRosterSnapshot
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
