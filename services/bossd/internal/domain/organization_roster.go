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
