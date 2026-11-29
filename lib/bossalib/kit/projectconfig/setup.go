package projectconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/vcs"
)

var setupCheckID = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// ValidSetupCheckID reports whether id is a valid kebab-case setup check identifier.
func ValidSetupCheckID(id string) bool { return setupCheckID.MatchString(id) }

// Setup holds repository-level setup-check decisions shared through git.
type Setup struct {
	// Declined lists setup checks this repository has intentionally declined,
	// sorted by check id.
	Declined []SetupDecision `json:"declined,omitempty"`
}

// SetupDecision records one declined setup check and why the team declined it.
type SetupDecision struct {
	// Stable kebab-case setup check identifier.
	ID string `json:"id"`
	// Why this repository declined the setup check.
	Reason string `json:"reason" jsonschema:"minLength=1"`
}

// IsEmpty reports whether s carries no setup decisions.
func (s *Setup) IsEmpty() bool {
	return s == nil || len(s.Declined) == 0
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *Setup) Clone() *Setup {
	if s == nil {
		return nil
	}
	return &Setup{Declined: slices.Clone(s.Declined)}
}

// SetDeclined records or updates a declined setup check, trimming reason and
// keeping Declined sorted by ID. It returns true when the block changed and
// false when the same id and trimmed reason were already present (or when id
// or reason is empty).
func (s *Setup) SetDeclined(id, reason string) bool {
	if s == nil {
		return false
	}
	decisions := s.toConfigDecisions()
	if !decisions.Decline(id, reason) {
		return false
	}
	s.fromConfigDecisions(decisions)
	return true
}

// ClearDeclined removes a declined setup check by ID. It returns true when a
// decision was removed. When the last decision is removed, Declined is set to
// nil so callers can omit an empty Setup block.
func (s *Setup) ClearDeclined(id string) bool {
	if s == nil || len(s.Declined) == 0 {
		return false
	}
	decisions := s.toConfigDecisions()
	if !decisions.Clear(id) {
		return false
	}
	s.fromConfigDecisions(decisions)
	return true
}

// DeclinedMap returns a fresh map of declined check IDs to reasons, or nil
// when s is nil or empty.
func (s *Setup) DeclinedMap() map[string]string {
	if s == nil || len(s.Declined) == 0 {
		return nil
	}
	out := make(map[string]string, len(s.Declined))
	for _, d := range s.Declined {
		out[d.ID] = d.Reason
	}
	return out
}

// ReadSetup reads the Setup block from <checkoutPath>/.boss-project.json.
// When the file does not exist or has no setup block, it returns (nil, nil).
// Symlinks are refused rather than followed outside the checkout.
func ReadSetup(checkoutPath string) (*Setup, error) {
	path := filepath.Join(checkoutPath, FileName)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to read symlink %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, _, err := Decode(data)
	if err != nil {
		return nil, err
	}
	if cfg.Setup.IsEmpty() {
		return nil, nil
	}
	return cfg.Setup.Clone(), nil
}

// NewMinimalForSetup constructs a minimal Config containing only version,
// project slug, canonical repo origin URL, and setup decisions. Every other
// section stays absent ("not managed"), so `boss project apply` remains a
// no-op for the repository.
func NewMinimalForSetup(originURL string, setup *Setup) (*Config, error) {
	origin := vcs.CanonicalRepoURL(originURL)
	if origin == "" {
		return nil, errors.New("minimal project config: the repository has no usable origin URL")
	}
	cfg := &Config{
		Version: SchemaVersion,
		Project: projectSlugFromCanonicalOrigin(origin),
		Repo:    Repo{OriginURL: origin},
	}
	if !setup.IsEmpty() {
		cfg.Setup = setup.Clone()
	}
	if err := Validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (s *Setup) toConfigDecisions() config.SetupDecisions {
	if len(s.Declined) == 0 {
		return config.SetupDecisions{}
	}
	out := make([]config.SetupDecision, len(s.Declined))
	for i, d := range s.Declined {
		out[i] = config.SetupDecision{ID: d.ID, Reason: d.Reason}
	}
	return config.SetupDecisions{DeclinedChecks: out}
}

func (s *Setup) fromConfigDecisions(decisions config.SetupDecisions) {
	if len(decisions.DeclinedChecks) == 0 {
		s.Declined = nil
		return
	}
	out := make([]SetupDecision, len(decisions.DeclinedChecks))
	for i, d := range decisions.DeclinedChecks {
		out[i] = SetupDecision{ID: d.ID, Reason: d.Reason}
	}
	s.Declined = out
}
