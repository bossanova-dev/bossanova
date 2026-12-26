// Package trackerkey holds the rule for a repository's named tracker keys: the
// environment variables that carry one Linear team's API key each, such as
// ISSUES_LINEAR_API_KEY. The skills' trackerConfig.linear.teams[].apiKeyEnv
// follows the same rule.
package trackerkey

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// DefaultName is the variable of a repository's single Linear key. That key has
// its own setting, so it is never a named key.
const DefaultName = "LINEAR_API_KEY"

const maxNameLength = 64

var pattern = regexp.MustCompile(`^([A-Z][A-Z0-9_]*_)?LINEAR_API_KEY(_[A-Z0-9_]+)?$`)

var (
	errDefaultName = errors.New("LINEAR_API_KEY is the repository's own Linear key, not a named one: set it in the repository settings of the boss TUI or with boss init --linear-key-stdin")
	errName        = errors.New("a tracker key name must be an environment variable name containing LINEAR_API_KEY, such as ISSUES_LINEAR_API_KEY (upper case letters, digits and underscores, at most 64 characters); the rejected name is not shown because it may be a key")
	errEmptyValue  = errors.New("a tracker key must not be empty")
	errValueFormat = errors.New("a tracker key must be a single line without control characters")
)

// ValidateName reports why name cannot name a stored tracker key. The error
// never contains name.
func ValidateName(name string) error {
	if name == DefaultName {
		return errDefaultName
	}
	if len(name) > maxNameLength || !pattern.MatchString(name) {
		return errName
	}
	return nil
}

// ValidateValue reports why value cannot be stored, without quoting it. A
// control character would break the environment of every process given the key.
func ValidateValue(value string) error {
	if strings.TrimSpace(value) == "" {
		return errEmptyValue
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return errValueFormat
	}
	return nil
}

// IsVariable reports whether an environment variable's name has the form of a
// tracker key, LINEAR_API_KEY included.
func IsVariable(name string) bool { return len(name) <= maxNameLength && pattern.MatchString(name) }

// FillEnv adds a repository's stored named keys to env, then pins to "" every
// variable that teams, the teams its checkout lists, name and that is still
// absent: a team whose key was not supplied must not get the daemon's. Every
// other inherited variable is left alone, so a one-team repository, which lists
// no teams, sees them as before. A key env already holds wins.
func FillEnv(env, keys map[string]string, teams []Team) {
	for name, value := range keys {
		if _, ok := env[name]; !ok {
			env[name] = value
		}
	}
	for _, team := range teams {
		if _, ok := env[team.KeyEnv]; !ok && team.KeyEnv != "" {
			env[team.KeyEnv] = ""
		}
	}
}

// Withheld returns the names in keys with "" for every value, for FillEnv when
// the stored keys may not be used: an inherited value must not show either.
func Withheld(keys map[string]string) map[string]string {
	withheld := make(map[string]string, len(keys))
	for name := range keys {
		withheld[name] = ""
	}
	return withheld
}

// Names returns the sorted names of keys.
func Names(keys map[string]string) []string {
	return slices.Sorted(maps.Keys(keys))
}
