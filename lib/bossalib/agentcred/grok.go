package agentcred

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

// GrokAuth is the part of grok's auth.json Bossanova reads.
type GrokAuth struct {
	Key          string `json:"key"`
	RefreshToken string `json:"refresh_token"`
	UserID       string `json:"user_id"`
	TeamID       string `json:"team_id"`
}

// ErrGrokAuthInvalid marks a file that holds no usable grok login. It never
// quotes the file, which is all secrets.
var ErrGrokAuthInvalid = errors.New("agentcred: not a grok auth.json with a login in it")

// ParseGrokAuth reads the login in grok's auth.json, which maps the service
// signed in to onto its credential.
func ParseGrokAuth(data []byte) (GrokAuth, error) {
	var logins map[string]GrokAuth
	if json.Unmarshal(data, &logins) != nil {
		return GrokAuth{}, ErrGrokAuthInvalid
	}
	for _, service := range slices.Sorted(maps.Keys(logins)) {
		login := logins[service]
		if strings.TrimSpace(login.Key) != "" || strings.TrimSpace(login.RefreshToken) != "" {
			return login, nil
		}
	}
	return GrokAuth{}, ErrGrokAuthInvalid
}
