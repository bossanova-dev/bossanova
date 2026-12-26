package domain

import (
	"errors"
	"maps"
)

// ErrRepoSecretsUnavailable reports that the repo secret keyring could not be opened.
var ErrRepoSecretsUnavailable = errors.New("repo secret keyring unavailable")

// ErrTrackerKeysNeedKeyring reports that a named tracker key was not stored
// because this host has no keyring: unlike the Linear and Sentry keys, a named
// key is never written to the database.
var ErrTrackerKeysNeedKeyring = errors.New("named tracker keys are stored only in the system keyring, which is not available to the daemon on this host; nothing was changed")

// RepoSecrets is the per-repo secret record stored as one JSON keyring item.
// sentry_org is not a secret and stays in SQLite.
type RepoSecrets struct {
	LinearAPIKey string `json:"linear_api_key,omitempty"`
	SentryAPIKey string `json:"sentry_api_key,omitempty"`
	// TrackerKeys holds the named tracker keys by environment variable name.
	TrackerKeys map[string]string `json:"tracker_keys,omitempty"`
}

// IsEmpty reports whether no key is set.
func (s RepoSecrets) IsEmpty() bool {
	return s.LinearAPIKey == "" && s.SentryAPIKey == "" && len(s.TrackerKeys) == 0
}

// Equal reports whether both records hold the same keys.
func (s RepoSecrets) Equal(other RepoSecrets) bool {
	return s.LinearAPIKey == other.LinearAPIKey && s.SentryAPIKey == other.SentryAPIKey && maps.Equal(s.TrackerKeys, other.TrackerKeys)
}

// Clone returns a copy that shares no map with s.
func (s RepoSecrets) Clone() RepoSecrets {
	s.TrackerKeys = maps.Clone(s.TrackerKeys)
	return s
}

// WithUpdate returns a copy of s with params' key changes applied. Every key
// params does not name keeps its value.
func (s RepoSecrets) WithUpdate(params UpdateRepoParams) RepoSecrets {
	merged := s.Clone()
	if params.LinearAPIKey != nil {
		merged.LinearAPIKey = *params.LinearAPIKey
	}
	if params.SentryAPIKey != nil {
		merged.SentryAPIKey = *params.SentryAPIKey
	}
	for name, value := range params.TrackerKeys {
		if value == "" {
			delete(merged.TrackerKeys, name)
			continue
		}
		if merged.TrackerKeys == nil {
			merged.TrackerKeys = make(map[string]string, len(params.TrackerKeys))
		}
		merged.TrackerKeys[name] = value
	}
	return merged
}
