package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const modelListTimeout = 20 * time.Second

// grokModelState is the catalog grok reports when its ACP server starts.
type grokModelState struct {
	CurrentModelID  string `json:"currentModelId"`
	AvailableModels []struct {
		ModelID     string `json:"modelId"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Meta        struct {
			ReasoningEffort  string `json:"reasoningEffort"`
			ReasoningEfforts []struct {
				Value string `json:"value"`
			} `json:"reasoningEfforts"`
		} `json:"_meta"`
	} `json:"availableModels"`
}

// ListModels reports grok's own model list, the user's custom models included.
// A model or effort pinned in the plugin settings is what a run without its own
// choice uses, so it takes the default flag from grok's.
func (s *Server) ListModels(ctx context.Context, _ *bossanovav1.ListModelsRequest) (*bossanovav1.ListModelsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()
	raw, err := s.runner.probeACP(ctx, nil, "")
	if err != nil {
		return nil, err
	}
	var init struct {
		Meta struct {
			ModelState grokModelState `json:"modelState"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &init); err != nil {
		return nil, fmt.Errorf("decode grok models: %w", err)
	}
	return &bossanovav1.ListModelsResponse{Models: agentModels(init.Meta.ModelState, s.runner.model, s.runner.effort)}, nil
}

func agentModels(state grokModelState, pinnedModel, pinnedEffort string) []*bossanovav1.AgentModel {
	defaultID := firstNonEmpty(pinnedModel, state.CurrentModelID)
	out := make([]*bossanovav1.AgentModel, 0, len(state.AvailableModels))
	for _, m := range state.AvailableModels {
		// Grok lists the strongest effort first; the pickers read weakest first.
		efforts := make([]string, 0, len(m.Meta.ReasoningEfforts))
		for _, e := range slices.Backward(m.Meta.ReasoningEfforts) {
			efforts = append(efforts, e.Value)
		}
		defaultEffort := m.Meta.ReasoningEffort
		if slices.Contains(efforts, pinnedEffort) {
			defaultEffort = pinnedEffort
		}
		if !slices.Contains(efforts, defaultEffort) {
			defaultEffort = ""
		}
		out = append(out, &bossanovav1.AgentModel{
			Id:               m.ModelID,
			DisplayName:      firstNonEmpty(m.Name, m.ModelID),
			Description:      m.Description,
			SupportedEfforts: efforts,
			DefaultEffort:    defaultEffort,
			IsDefault:        m.ModelID == defaultID,
		})
	}
	return out
}
