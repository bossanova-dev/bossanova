package agentcred

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// upstreamProfileKind tags a Claude credential blob that names a third-party,
// Anthropic-compatible endpoint instead of holding an Anthropic OAuth token.
const upstreamProfileKind = "anthropic_compatible"

// AuthScheme is how an upstream profile's API key is presented to its endpoint.
type AuthScheme string

const (
	AuthSchemeBearer  AuthScheme = "bearer"
	AuthSchemeXAPIKey AuthScheme = "x_api_key"
)

// Secret is a credential string that formats and JSON-encodes as a redaction
// marker, so a profile printed with %v, %+v or %#v, or logged as JSON, never
// shows its key. Read it with Reveal.
type Secret string

func (Secret) String() string               { return "[redacted]" }
func (Secret) GoString() string             { return `"[redacted]"` }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }

// Reveal returns the secret value. Call it only where the value leaves for its
// endpoint or for the keyring.
func (s Secret) Reveal() string { return string(s) }

// ModelMap names the endpoint's model ids. Default is required; a family left
// empty falls back to Default.
type ModelMap struct {
	Default string `json:"default"`
	Opus    string `json:"opus,omitempty"`
	Sonnet  string `json:"sonnet,omitempty"`
	Haiku   string `json:"haiku,omitempty"`
}

// ParseModelMap reads a family-to-model map, as boss account add --model-map
// and the MCP add_account tool take it. Keys are default, opus, sonnet and
// haiku.
func ParseModelMap(in map[string]string) (ModelMap, error) {
	var m ModelMap
	for family, id := range in {
		switch family {
		case "default":
			m.Default = id
		case "opus":
			m.Opus = id
		case "sonnet":
			m.Sonnet = id
		case "haiku":
			m.Haiku = id
		default:
			return ModelMap{}, fmt.Errorf("model map key %q must be default, opus, sonnet or haiku", family)
		}
	}
	return m, nil
}

// Resolved returns the map with every family filled in from Default, so two
// maps that send each Claude name to the same id compare equal.
func (m ModelMap) Resolved() ModelMap {
	return ModelMap{
		Default: m.Default,
		Opus:    firstNonEmpty(m.Opus, m.Default),
		Sonnet:  firstNonEmpty(m.Sonnet, m.Default),
		Haiku:   firstNonEmpty(m.Haiku, m.Default),
	}
}

// For maps a requested model to the endpoint's id. An id the endpoint serves
// passes through, a Claude name maps by family (opus, sonnet, haiku), and
// anything else maps to Default.
func (m ModelMap) For(requested string) string {
	if requested != "" {
		for _, served := range []string{m.Default, m.Opus, m.Sonnet, m.Haiku} {
			if requested == served {
				return requested
			}
		}
	}
	lower := strings.ToLower(requested)
	for _, family := range []struct{ name, id string }{{"opus", m.Opus}, {"sonnet", m.Sonnet}, {"haiku", m.Haiku}} {
		if strings.Contains(lower, family.name) {
			return firstNonEmpty(family.id, m.Default)
		}
	}
	return m.Default
}

// UpstreamProfile is a parsed third-party Claude credential: the endpoint, how
// to authenticate to it, the key, and its model ids. Endpoint and key travel
// together in one blob so nothing can pair a key with a different host.
type UpstreamProfile struct {
	// Name is the account pool key, for example "deepseek".
	Name    string
	BaseURL *url.URL
	Scheme  AuthScheme
	APIKey  Secret
	Models  ModelMap
}

type upstreamProfileWire struct {
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	BaseURL    string     `json:"base_url"`
	AuthScheme AuthScheme `json:"auth_scheme"`
	APIKey     string     `json:"api_key"`
	Models     ModelMap   `json:"models"`
}

var upstreamNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// UpstreamProfileInput is the unvalidated form a CLI or RPC caller builds.
type UpstreamProfileInput struct {
	Name       string
	BaseURL    string
	AuthScheme AuthScheme
	APIKey     string
	Models     ModelMap
}

// NewUpstreamProfile validates in and returns the profile.
func NewUpstreamProfile(in UpstreamProfileInput) (*UpstreamProfile, error) {
	name := strings.TrimSpace(in.Name)
	if !upstreamNameRE.MatchString(name) {
		return nil, fmt.Errorf("upstream name %q must be 1-32 lowercase letters, digits, '-' or '_'", name)
	}
	base, err := parseUpstreamBaseURL(in.BaseURL)
	if err != nil {
		return nil, err
	}
	switch in.AuthScheme {
	case AuthSchemeBearer, AuthSchemeXAPIKey:
	default:
		return nil, fmt.Errorf("auth scheme %q must be %q or %q", in.AuthScheme, AuthSchemeBearer, AuthSchemeXAPIKey)
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		return nil, errors.New("upstream API key is empty")
	}
	models := ModelMap{
		Default: strings.TrimSpace(in.Models.Default),
		Opus:    strings.TrimSpace(in.Models.Opus),
		Sonnet:  strings.TrimSpace(in.Models.Sonnet),
		Haiku:   strings.TrimSpace(in.Models.Haiku),
	}
	if models.Default == "" {
		return nil, errors.New("upstream model map needs a default model")
	}
	return &UpstreamProfile{Name: name, BaseURL: base, Scheme: in.AuthScheme, APIKey: Secret(key), Models: models}, nil
}

// parseUpstreamBaseURL accepts only an absolute https URL with no credentials,
// query or fragment, so the key never travels in clear text.
func parseUpstreamBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("upstream base URL: %w", err)
	}
	switch {
	case u.Scheme != "https":
		return nil, fmt.Errorf("upstream base URL must use https, got %q", u.Scheme)
	case u.Host == "":
		return nil, errors.New("upstream base URL has no host")
	case u.User != nil:
		return nil, errors.New("upstream base URL must not carry credentials")
	case u.RawQuery != "" || u.Fragment != "":
		return nil, errors.New("upstream base URL must not carry a query or fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u, nil
}

// IsUpstreamProfileBlob reports whether a stored Claude credential is a
// third-party profile rather than an Anthropic OAuth token. An OAuth token is
// never a JSON object, so the leading brace decides; a malformed object still
// counts as a profile, so callers refuse it rather than send it to Anthropic.
func IsUpstreamProfileBlob(blob []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(blob), []byte("{"))
}

// DeclaresUpstreamProfile reports whether blob is a JSON object tagged as a
// third-party profile or a request to add a key to a third-party pool. Unlike
// IsUpstreamProfileBlob it needs no provider, so paths that see only a blob (a
// cloud command, a credential-sync read) can refuse a profile without mistaking
// a Codex or Antigravity JSON credential for one. It reads only the first JSON value, so trailing bytes, which
// ParseUpstreamProfile refuses, cannot hide a profile from these guards.
func DeclaresUpstreamProfile(blob []byte) bool {
	var tagged struct {
		Kind string `json:"kind"`
	}
	return json.NewDecoder(bytes.NewReader(blob)).Decode(&tagged) == nil &&
		(tagged.Kind == upstreamProfileKind || tagged.Kind == upstreamAddKind)
}

// ParseUpstreamProfile parses and validates a stored profile blob.
func ParseUpstreamProfile(blob []byte) (*UpstreamProfile, error) {
	var wire upstreamProfileWire
	dec := json.NewDecoder(bytes.NewReader(blob))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return nil, errors.New("upstream profile is not valid JSON")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("upstream profile has data after its JSON object")
	}
	if wire.Kind != upstreamProfileKind {
		return nil, fmt.Errorf("unsupported claude credential kind %q", wire.Kind)
	}
	return NewUpstreamProfile(UpstreamProfileInput{
		Name:       wire.Name,
		BaseURL:    wire.BaseURL,
		AuthScheme: wire.AuthScheme,
		APIKey:     wire.APIKey,
		Models:     wire.Models,
	})
}

// Blob serializes the profile, key included, for the keyring.
func (p *UpstreamProfile) Blob() ([]byte, error) {
	return json.Marshal(upstreamProfileWire{
		Kind:       upstreamProfileKind,
		Name:       p.Name,
		BaseURL:    p.BaseURL.String(),
		AuthScheme: p.Scheme,
		APIKey:     p.APIKey.Reveal(),
		Models:     p.Models,
	})
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
