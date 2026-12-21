package agentcred

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// upstreamAddKind tags a request to add a key to a third-party pool. Unlike a
// stored profile it may leave the endpoint, auth scheme and model map blank,
// for the daemon to fill from the pool's stored profile. It is never stored,
// and an older daemon refuses the kind instead of reading it as a profile.
const upstreamAddKind = "anthropic_compatible_add"

// UpstreamAddInput is the unvalidated form of an add-a-key request. BaseURL,
// AuthScheme and Models may be blank when the pool already exists.
type UpstreamAddInput struct {
	Name       string
	BaseURL    string
	AuthScheme AuthScheme
	APIKey     string
	Models     ModelMap
	// NewPool says the caller means to create a pool the daemon has not seen,
	// so a mistyped pool name cannot silently start a second pool.
	NewPool bool
}

// UpstreamAdd is a validated add-a-key request. Fields the caller left blank
// stay blank.
type UpstreamAdd struct {
	Name       string
	BaseURL    string
	AuthScheme AuthScheme
	APIKey     Secret
	Models     ModelMap
	NewPool    bool
	// FromPreset is true when the daemon resolved the request from a preset
	// the caller named (see ParseUpstreamAdd). Naming a preset is itself the
	// choice to start that provider's pool, so it needs no NewPool, and it joins
	// the pool when one by that name exists.
	FromPreset bool
}

type upstreamAddWire struct {
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	BaseURL    string     `json:"base_url,omitempty"`
	AuthScheme AuthScheme `json:"auth_scheme,omitempty"`
	APIKey     string     `json:"api_key"`
	Models     ModelMap   `json:"models"`
	NewPool    bool       `json:"new_pool,omitempty"`
	// Preset and Model are what the web sends in place of an endpoint, scheme and
	// model map: the daemon fills those from its own preset table, so the web
	// carries no copy of it. Preset "custom" takes BaseURL and Model from the
	// caller and names the pool itself.
	Preset string `json:"preset,omitempty"`
	Model  string `json:"model,omitempty"`
}

// NewUpstreamAdd validates what in states and leaves the rest blank.
func NewUpstreamAdd(in UpstreamAddInput) (*UpstreamAdd, error) {
	name := strings.TrimSpace(in.Name)
	if !upstreamNameRE.MatchString(name) {
		return nil, fmt.Errorf("upstream name %q must be 1-32 lowercase letters, digits, '-' or '_'", name)
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		return nil, errors.New("upstream API key is empty")
	}
	add := &UpstreamAdd{Name: name, APIKey: Secret(key), NewPool: in.NewPool}
	if strings.TrimSpace(in.BaseURL) != "" {
		base, err := parseUpstreamBaseURL(in.BaseURL)
		if err != nil {
			return nil, err
		}
		add.BaseURL = base.String()
	}
	switch in.AuthScheme {
	case "", AuthSchemeBearer, AuthSchemeXAPIKey:
		add.AuthScheme = in.AuthScheme
	default:
		return nil, fmt.Errorf("auth scheme %q must be %q or %q", in.AuthScheme, AuthSchemeBearer, AuthSchemeXAPIKey)
	}
	add.Models = ModelMap{
		Default: strings.TrimSpace(in.Models.Default),
		Opus:    strings.TrimSpace(in.Models.Opus),
		Sonnet:  strings.TrimSpace(in.Models.Sonnet),
		Haiku:   strings.TrimSpace(in.Models.Haiku),
	}
	if add.Models.Default == "" && add.Models != (ModelMap{}) {
		return nil, errors.New("upstream model map needs a default model")
	}
	return add, nil
}

// Blob serializes the request, key included, to ride the credential bytes.
func (a *UpstreamAdd) Blob() ([]byte, error) {
	return json.Marshal(upstreamAddWire{
		Kind:       upstreamAddKind,
		Name:       a.Name,
		BaseURL:    a.BaseURL,
		AuthScheme: a.AuthScheme,
		APIKey:     a.APIKey.Reveal(),
		Models:     a.Models,
		NewPool:    a.NewPool,
	})
}

// DeclaresUpstreamAdd reports whether blob is an add-a-key request, as
// DeclaresUpstreamProfile does for a profile.
func DeclaresUpstreamAdd(blob []byte) bool {
	var tagged struct {
		Kind string `json:"kind"`
	}
	return json.NewDecoder(bytes.NewReader(blob)).Decode(&tagged) == nil && tagged.Kind == upstreamAddKind
}

// ParseUpstreamAdd parses and validates an add-a-key request.
func ParseUpstreamAdd(blob []byte) (*UpstreamAdd, error) {
	var wire upstreamAddWire
	dec := json.NewDecoder(bytes.NewReader(blob))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return nil, errors.New("upstream add request is not valid JSON")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("upstream add request has data after its JSON object")
	}
	if wire.Kind != upstreamAddKind {
		return nil, fmt.Errorf("unsupported claude credential kind %q", wire.Kind)
	}
	in := UpstreamAddInput{
		Name:       wire.Name,
		BaseURL:    wire.BaseURL,
		AuthScheme: wire.AuthScheme,
		APIKey:     wire.APIKey,
		Models:     wire.Models,
		NewPool:    wire.NewPool,
	}
	if wire.Preset == "" && wire.Model == "" {
		return NewUpstreamAdd(in)
	}
	return buildPresetAdd(wire.Preset, wire.Model, in)
}

// buildPresetAdd resolves a request that names a preset and one model, which a
// pool that already exists may leave unnamed too. It never trusts the caller's
// pool name over the preset's rule: the name comes from the model unless the
// caller gave one.
func buildPresetAdd(presetName, model string, in UpstreamAddInput) (*UpstreamAdd, error) {
	if presetName == "" {
		return nil, errors.New("upstream add names a model but no preset")
	}
	if strings.EqualFold(strings.TrimSpace(presetName), PresetCustom) && strings.TrimSpace(in.Name) == "" {
		name, err := CustomPoolName(in.BaseURL)
		if err != nil {
			return nil, err
		}
		in.Name = name
	}
	add, err := BuildUpstreamAdd(presetName, model, in)
	if err != nil {
		return nil, err
	}
	add.FromPreset = true
	return add, nil
}

// CustomPoolName names the pool of a custom endpoint from its host, so a caller
// that gives only a base URL and a model still lands in a stable pool: the host
// without a port or a leading api, www or llm label, reduced to the label before
// its public suffix, behind "custom-". A host with no usable label, such as an
// IP address, is "custom".
func CustomPoolName(baseURL string) (string, error) {
	base, err := parseUpstreamBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	labels := strings.Split(strings.ToLower(base.Hostname()), ".")
	for len(labels) > 2 && (labels[0] == "api" || labels[0] == "www" || labels[0] == "llm") {
		labels = labels[1:]
	}
	label := labels[0]
	if len(labels) >= 2 {
		label = labels[len(labels)-2]
	}
	label = strings.Trim(poolNameJunk.ReplaceAllString(label, "-"), "-_")
	name := "custom"
	if label != "" && !isNumeric(label) {
		name = "custom-" + label
	}
	if len(name) > 32 {
		name = strings.TrimRight(name[:32], "-_")
	}
	return name, nil
}

func isNumeric(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// ForNewPool builds the profile of a pool that does not exist yet. The
// endpoint and a default model are required; the scheme defaults to bearer.
func (a *UpstreamAdd) ForNewPool() (*UpstreamProfile, error) {
	switch {
	case a.BaseURL == "" && a.Models.Default == "":
		return nil, fmt.Errorf("upstream %q does not exist yet: give a preset, or its base URL and a model", a.Name)
	case a.Models.Default == "":
		return nil, fmt.Errorf("upstream %q does not exist yet: its endpoint is set but no model is, so give a model", a.Name)
	case a.BaseURL == "":
		return nil, fmt.Errorf("upstream %q does not exist yet: its model is set but no endpoint is, so give a preset or a base URL", a.Name)
	}
	scheme := a.AuthScheme
	if scheme == "" {
		scheme = AuthSchemeBearer
	}
	return NewUpstreamProfile(UpstreamProfileInput{Name: a.Name, BaseURL: a.BaseURL, AuthScheme: scheme, APIKey: a.APIKey.Reveal(), Models: a.Models})
}

// ForExistingPool builds the profile of a key joining a pool whose stored
// profile is pool. Anything the request left blank is filled from the pool;
// anything it states is kept as stated, for the daemon's pool check to compare
// with the pool's own.
func (a *UpstreamAdd) ForExistingPool(pool *UpstreamProfile) (*UpstreamProfile, error) {
	in := UpstreamProfileInput{Name: a.Name, BaseURL: a.BaseURL, AuthScheme: a.AuthScheme, APIKey: a.APIKey.Reveal(), Models: a.Models}
	if in.BaseURL == "" {
		in.BaseURL = pool.BaseURL.String()
	}
	if in.AuthScheme == "" {
		in.AuthScheme = pool.Scheme
	}
	if in.Models.Default == "" {
		in.Models = pool.Models
	}
	return NewUpstreamProfile(in)
}
