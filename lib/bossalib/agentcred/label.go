package agentcred

import "strings"

// NormalizeLabel canonicalizes an agent-account label by trimming outer
// whitespace, collapsing internal whitespace runs to single ASCII spaces, and
// lowercasing. Shared by bossd and bosso so local identity derivation, keyed
// label hashing, and registry reconciliation agree on label equality.
func NormalizeLabel(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(label), " "))
}
