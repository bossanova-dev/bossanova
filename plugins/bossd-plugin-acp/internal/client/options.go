package client

import (
	"context"
	"slices"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// selectOption finds the agent's setting of a category.
func selectOption(options []acp.SessionConfigOption, category acp.SessionConfigOptionCategory) *acp.SessionConfigOptionSelect {
	for _, o := range options {
		if o.Select != nil && o.Select.Category != nil && *o.Select.Category == category {
			return o.Select
		}
	}
	return nil
}

func choices(s *acp.SessionConfigOptionSelect) []state.Choice {
	if s == nil {
		return nil
	}
	var values []acp.SessionConfigSelectOption
	if s.Options.Ungrouped != nil {
		values = *s.Options.Ungrouped
	}
	if s.Options.Grouped != nil {
		for _, group := range *s.Options.Grouped {
			values = append(values, group.Options...)
		}
	}
	list := make([]state.Choice, 0, len(values))
	for _, v := range values {
		c := state.Choice{ID: string(v.Value), Name: v.Name}
		if v.Description != nil {
			c.Description = *v.Description
		}
		list = append(list, c)
	}
	return list
}

func offered(options []acp.SessionConfigOption) state.Options {
	model := selectOption(options, acp.SessionConfigOptionCategoryModel)
	o := state.Options{
		Models:  choices(model),
		Efforts: choices(selectOption(options, acp.SessionConfigOptionCategoryThoughtLevel)),
	}
	if model != nil {
		o.DefaultModel = string(model.CurrentValue)
	}
	return o
}

// choose sets the agent's model, effort and mode to what the chat asked for.
// The model comes first, because the efforts on offer depend on it.
func (s *Session) choose(ctx context.Context, options []acp.SessionConfigOption, modes *acp.SessionModeState) {
	for _, want := range []struct {
		category acp.SessionConfigOptionCategory
		value    string
		name     string
	}{
		{acp.SessionConfigOptionCategoryModel, s.opts.Model, "model"},
		{acp.SessionConfigOptionCategoryThoughtLevel, s.opts.Effort, "effort"},
		{acp.SessionConfigOptionCategoryMode, s.opts.Mode, "mode"},
	} {
		if want.value == "" {
			continue
		}
		setting := selectOption(options, want.category)
		if setting == nil && want.category == acp.SessionConfigOptionCategoryMode && s.setLegacyMode(ctx, modes) {
			continue
		}
		if !slices.ContainsFunc(choices(setting), func(c state.Choice) bool { return c.ID == want.value }) {
			s.notice(s.opts.Agent.Title() + " has no " + want.name + " called " + want.value + ", so it uses its own.")
			continue
		}
		resp, err := s.conn.SetSessionConfigOption(ctx, acp.SetSessionConfigOptionRequest{ValueId: &acp.SetSessionConfigOptionValueId{
			ConfigId: setting.Id, SessionId: s.id, Value: acp.SessionConfigValueId(want.value),
		}})
		if err != nil {
			s.notice("Could not set the " + want.name + ": " + errorText(err))
			continue
		}
		options = resp.ConfigOptions
	}
}

// setLegacyMode sets the mode of an agent that lists modes apart from its
// other settings.
func (s *Session) setLegacyMode(ctx context.Context, modes *acp.SessionModeState) bool {
	if modes == nil || !slices.ContainsFunc(modes.AvailableModes, func(m acp.SessionMode) bool { return string(m.Id) == s.opts.Mode }) {
		return false
	}
	_, err := s.conn.SetSessionMode(ctx, acp.SetSessionModeRequest{SessionId: s.id, ModeId: acp.SessionModeId(s.opts.Mode)})
	return err == nil
}
