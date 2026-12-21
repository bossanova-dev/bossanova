package accounts

import (
	"errors"
	"fmt"
	"strings"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// vendorTargetKind says where a vendor key goes.
type vendorTargetKind int

const (
	// vendorTargetPool adds the key to a pool that already exists. The request
	// names the pool and nothing else; the daemon fills the endpoint, auth
	// scheme and model map from the pool's stored profile.
	vendorTargetPool vendorTargetKind = iota
	// vendorTargetPreset starts a new pool from a vendor preset.
	vendorTargetPreset
)

// vendorTarget is one choice on the first step: an existing pool, or a preset
// that starts a new one. Custom is a preset that fills nothing.
type vendorTarget struct {
	kind   vendorTargetKind
	pool   agentcred.PoolSummary
	preset agentcred.UpstreamPreset
}

func (t vendorTarget) isCustom() bool {
	return t.kind == vendorTargetPreset && t.preset.Name == agentcred.PresetCustom
}

// vendorField is one value the flow asks for before the label and key.
type vendorField int

const (
	vendorFieldPoolName vendorField = iota
	vendorFieldBaseURL
	// vendorFieldModelPick chooses one of the preset's curated models, or
	// "Other…", which turns the step into vendorFieldModelText.
	vendorFieldModelPick
	// vendorFieldModelText takes one model id as typed.
	vendorFieldModelText
)

// presetModels lists the model ids a preset offers, its default first. They
// come from the preset table's curated list, so a longer list reaches the
// picker without a change here.
func (t vendorTarget) presetModels() []string { return t.preset.ModelChoices }

// fields lists what the target leaves for the user to give, in the order they
// are asked. A pool asks nothing, because the daemon fills it from the pool; a
// preset asks only for what it does not know: a model when it offers several
// (a pick) or none (typed), nothing when it offers one; custom asks for the
// pool name, the endpoint and one model id.
func (t vendorTarget) fields() []vendorField {
	if t.kind == vendorTargetPool {
		return nil
	}
	p := t.preset
	var out []vendorField
	if p.Name == agentcred.PresetCustom {
		out = append(out, vendorFieldPoolName)
	}
	if p.BaseURL == "" {
		out = append(out, vendorFieldBaseURL)
	}
	switch n := len(t.presetModels()); {
	case n == 0:
		out = append(out, vendorFieldModelText)
	case n > 1:
		out = append(out, vendorFieldModelPick)
	}
	return out
}

// buildVendorTargets lists the choices: every existing pool, then the presets.
// A preset with one model whose pool already exists is left out, since it is
// that pool; a preset with several models stays, because another model of the
// same vendor is a pool of its own.
func buildVendorTargets(pools []agentcred.PoolSummary) []vendorTarget {
	existing := map[string]bool{}
	targets := make([]vendorTarget, 0, len(pools)+len(agentcred.UpstreamPresets()))
	for _, p := range pools {
		existing[p.Name] = true
		targets = append(targets, vendorTarget{kind: vendorTargetPool, pool: p})
	}
	for _, p := range agentcred.UpstreamPresets() {
		if len(p.ModelChoices) == 1 && existing[p.Name] {
			continue
		}
		targets = append(targets, vendorTarget{kind: vendorTargetPreset, preset: p})
	}
	return targets
}

// vendorChoices is what the user has picked and typed up to the key step. It
// never holds the key.
type vendorChoices struct {
	target  vendorTarget
	name    string
	baseURL string
	// model is the one model id the pool serves; empty for an existing pool,
	// which already has its own.
	model string
	label string
	// joins is the existing pool the key will go to: the target itself for a
	// pool, or the pool a preset and model resolve to when that pool is already
	// there. Nil when the key starts a new pool.
	joins *agentcred.PoolSummary
}

// poolName is the pool the key ends up in. A preset names it after the vendor
// and, when the vendor offers several models, the model.
func (c vendorChoices) poolName() string {
	switch {
	case c.target.kind == vendorTargetPool:
		return c.target.pool.Name
	case c.name != "":
		return c.name
	default:
		return c.target.preset.PoolName(c.model)
	}
}

// resolvePool records whether the key joins a pool that already exists.
func (c vendorChoices) resolvePool(pools []agentcred.PoolSummary) vendorChoices {
	c.joins = nil
	name := c.poolName()
	for i := range pools {
		if pools[i].Name == name {
			c.joins = &pools[i]
			break
		}
	}
	return c
}

// endpoint is the base URL the key is checked against, for display.
func (c vendorChoices) endpoint() string {
	switch {
	case c.joins != nil:
		return c.joins.BaseURL
	case c.baseURL != "":
		return c.baseURL
	default:
		return c.target.preset.BaseURL
	}
}

// keysAfterAdd is how many keys the pool holds once this one is in.
func (c vendorChoices) keysAfterAdd() int {
	if c.joins != nil {
		return c.joins.Keys + 1
	}
	return 1
}

// defaultLabel is the label used when the user presses enter on an empty one:
// the pool name and the position the key will take in the pool.
func (c vendorChoices) defaultLabel() string {
	return fmt.Sprintf("%s-%d", c.poolName(), c.keysAfterAdd())
}

// add builds the request the daemon resolves. A key joining an existing pool
// sends only the pool's name, so the daemon fills the endpoint and model from
// the pool. A key starting a pool goes through the same builder the CLI and MCP
// use: the preset (or custom) fills the endpoint and scheme, the one chosen
// model serves every Claude tier, and the request says the pool is new so the
// daemon never creates it by accident.
func (c vendorChoices) add(key string) (*agentcred.UpstreamAdd, error) {
	if c.joins != nil {
		return agentcred.NewUpstreamAdd(agentcred.UpstreamAddInput{Name: c.joins.Name, APIKey: key})
	}
	return agentcred.BuildUpstreamAdd(c.target.preset.Name, c.model, agentcred.UpstreamAddInput{
		Name:    c.name,
		BaseURL: c.baseURL,
		APIKey:  key,
		NewPool: true,
	})
}

// request builds the AddAgentAccount request for key. The key rides the
// credential bytes, exactly as the CLI sends it; this is the one place the TUI
// holds it, and only for the length of the call.
func (c vendorChoices) request(key string) (*pb.AddAgentAccountRequest, error) {
	add, err := c.add(key)
	if err != nil {
		return nil, err
	}
	blob, err := add.Blob()
	if err != nil {
		return nil, errors.New("encode the vendor key request")
	}
	return &pb.AddAgentAccountRequest{Provider: "claude", Label: c.label, Credential: blob}, nil
}

// redactKey removes every occurrence of key from s, so an error string can
// never carry the key back to the screen.
func redactKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}

// validateVendorField checks one typed value as the CLI would at submit, so a
// typo is caught on its own step. A stand-in key satisfies the request's key
// check; it is never sent anywhere.
func validateVendorField(field vendorField, value string, pools []agentcred.PoolSummary) error {
	value = strings.TrimSpace(value)
	in := agentcred.UpstreamAddInput{Name: "pool", APIKey: "x"}
	switch field {
	case vendorFieldPoolName:
		for _, p := range pools {
			if p.Name == value {
				return fmt.Errorf("a pool named %q already exists: go back and choose it from the list to add a key to it", value)
			}
		}
		in.Name = value
	case vendorFieldBaseURL:
		in.BaseURL = value
	case vendorFieldModelPick:
		return nil
	case vendorFieldModelText:
		if value == "" {
			return errors.New("a model id is required")
		}
	}
	if field == vendorFieldPoolName && value == "" {
		return errors.New("a pool name is required")
	}
	if field == vendorFieldBaseURL && value == "" {
		return errors.New("a base URL is required")
	}
	_, err := agentcred.NewUpstreamAdd(in)
	return err
}
