package config

import "strings"

// CloudTerminalsMode says which cloud viewers this computer lets attach to a
// terminal.
type CloudTerminalsMode string

const (
	// CloudTerminalsAny lets any browser signed in as the operator attach in
	// plaintext wherever the cloud control level allows terminals.
	CloudTerminalsAny CloudTerminalsMode = "any"
	// CloudTerminalsApproved refuses plaintext attaches; only sealed attaches
	// from approved roster devices open.
	CloudTerminalsApproved CloudTerminalsMode = "approved"
)

// ResolveCloudTerminals maps the local setting to a mode. An absent or blank
// value is any, the default for every install. Any value other than "any" or
// "approved" after trimming whitespace fails closed to approved, so a typo
// never lets plaintext terminals through; unknown raw values survive settings
// round trips.
func ResolveCloudTerminals(raw string) CloudTerminalsMode {
	switch CloudTerminalsMode(strings.TrimSpace(raw)) {
	case "", CloudTerminalsAny:
		return CloudTerminalsAny
	default:
		return CloudTerminalsApproved
	}
}
