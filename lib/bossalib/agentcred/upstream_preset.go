package agentcred

import (
	"errors"
	"regexp"
	"strings"
)

// PresetCustom names the preset that fills nothing: the caller gives the base
// URL and one model id itself.
const PresetCustom = "custom"

// UpstreamPreset is a vendor's Anthropic-compatible endpoint, how it takes a
// key, and the model ids offered for it. A pool is a provider plus one model:
// every Claude tier is routed to that model, so users never build a per-tier
// map. A preset fills the blanks of an add request; a value the caller gives
// always wins.
type UpstreamPreset struct {
	// Name is the preset's selector and the base of the default pool name.
	Name    string     `json:"name"`
	Title   string     `json:"title"`
	BaseURL string     `json:"base_url"`
	Scheme  AuthScheme `json:"auth_scheme"`
	// ModelChoices is the curated model list, default first. A model outside
	// it is allowed; the add-time request to the vendor is what validates it.
	// Empty for custom.
	ModelChoices []string `json:"models"`
	// Models routes every Claude tier to the first of ModelChoices; it is
	// zero when ModelChoices is empty. It is derived from ModelChoices and
	// kept for callers that read the preset as a model map.
	Models ModelMap `json:"-"`
}

func newUpstreamPreset(name, title, baseURL string, models ...string) UpstreamPreset {
	p := UpstreamPreset{Name: name, Title: title, BaseURL: baseURL, ModelChoices: models}
	if baseURL != "" {
		p.Scheme = AuthSchemeBearer
	}
	if len(models) > 0 {
		p.Models = SingleModel(models[0])
	}
	return p
}

// upstreamPresets is the single preset table. Each entry's endpoint, auth
// scheme and model ids come from the vendor's own Claude Code and Messages API
// documentation, or for OpenRouter from its published model list; an id the
// documentation does not confirm is left out.
var upstreamPresets = []UpstreamPreset{
	newUpstreamPreset("deepseek", "DeepSeek", "https://api.deepseek.com/anthropic", "deepseek-flash", "deepseek-v4-pro"),
	newUpstreamPreset("zai", "Z.ai GLM", "https://api.z.ai/api/anthropic", "glm-5.4"),
	newUpstreamPreset("kimi", "Kimi (Moonshot)", "https://api.moonshot.ai/anthropic", "kimi-k3", "kimi-k3.1-pro"),
	newUpstreamPreset("openrouter", "OpenRouter", "https://openrouter.ai/api",
		"z-ai/glm-5.4", "moonshotai/kimi-k3.1-pro", "deepseek/deepseek-v4.1-flash", "minimax/minimax-m4", "qwen/qwen4-max"),
	newUpstreamPreset(PresetCustom, "Custom", ""),
}

// SingleModel routes every Claude tier to the one model id.
func SingleModel(id string) ModelMap {
	return ModelMap{Default: id, Opus: id, Sonnet: id, Haiku: id}
}

// UpstreamPresets returns the presets in display order, as copies.
func UpstreamPresets() []UpstreamPreset {
	out := make([]UpstreamPreset, len(upstreamPresets))
	for i, p := range upstreamPresets {
		p.ModelChoices = append([]string(nil), p.ModelChoices...)
		out[i] = p
	}
	return out
}

// UpstreamPresetNames returns the preset selectors in display order.
func UpstreamPresetNames() []string {
	names := make([]string, len(upstreamPresets))
	for i, p := range upstreamPresets {
		names[i] = p.Name
	}
	return names
}

// LookupUpstreamPreset finds a preset by selector, ignoring case.
func LookupUpstreamPreset(name string) (UpstreamPreset, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, p := range UpstreamPresets() {
		if p.Name == name {
			return p, true
		}
	}
	return UpstreamPreset{}, false
}

// DefaultModel is the preset's first curated model, or "" for custom.
func (p UpstreamPreset) DefaultModel() string {
	if len(p.ModelChoices) == 0 {
		return ""
	}
	return p.ModelChoices[0]
}

var poolNameJunk = regexp.MustCompile(`[^a-z0-9_-]+`)

// PoolName is the default pool name for a key on model. A preset with one
// model names its pool after itself. A preset with several adds the model, so
// two models of one vendor never share a pool: the part of the id after the
// last "/", lowercased, with anything a pool name cannot hold (such as the dot
// in glm-5.4) turned into "-", and prefixed with the preset name unless it
// already starts with it. The result is a valid pool name of at most 32
// characters.
func (p UpstreamPreset) PoolName(model string) string {
	if len(p.ModelChoices) < 2 || strings.TrimSpace(model) == "" {
		return p.Name
	}
	seg := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	seg = strings.Trim(poolNameJunk.ReplaceAllString(seg, "-"), "-_")
	if seg == "" {
		return p.Name
	}
	name := seg
	if !strings.HasPrefix(seg, p.Name) {
		name = p.Name + "-" + seg
	}
	if len(name) > 32 {
		name = strings.TrimRight(name[:32], "-_")
	}
	if !upstreamNameRE.MatchString(name) {
		return p.Name
	}
	return name
}

// Fill returns in with every blank taken from the preset: base URL, auth
// scheme and each model family (all routed to the default model), then the pool
// name from the model that results. Values already in in win, so a caller can
// override one family of a preset's model.
func (p UpstreamPreset) Fill(in UpstreamAddInput) UpstreamAddInput {
	if in.BaseURL == "" {
		in.BaseURL = p.BaseURL
	}
	if in.AuthScheme == "" {
		in.AuthScheme = p.Scheme
	}
	in.Models = ModelMap{
		Default: firstNonEmpty(in.Models.Default, p.Models.Default),
		Opus:    firstNonEmpty(in.Models.Opus, p.Models.Default),
		Sonnet:  firstNonEmpty(in.Models.Sonnet, p.Models.Default),
		Haiku:   firstNonEmpty(in.Models.Haiku, p.Models.Default),
	}
	if in.Name == "" && p.Name != PresetCustom {
		in.Name = p.PoolName(in.Models.Default)
	}
	return in
}

// BuildUpstreamAdd is the one place the CLI and MCP turn their add arguments
// into the request sent to the daemon. presetName and model may be empty; model
// is the one model id every Claude tier is routed to, and the advanced model
// map in in.Models is the alternative to it, so both cannot be given. A preset
// supplies what is blank, including the default model and pool name; the pool
// name is required when no preset names it.
func BuildUpstreamAdd(presetName, model string, in UpstreamAddInput) (*UpstreamAdd, error) {
	if model = strings.TrimSpace(model); model != "" {
		if in.Models != (ModelMap{}) {
			return nil, errors.New("give a model or a model map, not both")
		}
		in.Models = SingleModel(model)
	}
	if presetName != "" {
		preset, ok := LookupUpstreamPreset(presetName)
		if !ok {
			return nil, errors.New("unknown preset " + quote(presetName) + ": must be one of " + strings.Join(UpstreamPresetNames(), ", "))
		}
		in = preset.Fill(in)
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("upstream is required: name the pool (a preset names it by default, custom does not)")
	}
	return NewUpstreamAdd(in)
}

func quote(s string) string { return `"` + s + `"` }
