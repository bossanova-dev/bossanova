package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/contract/plugin/jsonlscan"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

type usageStep struct {
	Type           string            `json:"type"`
	CreatedAt      string            `json:"created_at"`
	ToolCalls      []json.RawMessage `json:"tool_calls"`
	OutputTokens   *int64            `json:"output_tokens"`
	ThinkingTokens *int64            `json:"thinking_tokens"`
}

func (s *Server) TallyAgentRunUsage(ctx context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	path, ok := s.store.transcriptPath(req.GetAgentSessionId())
	if !ok {
		return &bossanovav1.TallyAgentRunUsageResponse{}, nil
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return &bossanovav1.TallyAgentRunUsageResponse{}, nil
	}
	defer func() { _ = f.Close() }()
	if info, statErr := f.Stat(); statErr != nil || info.IsDir() {
		return &bossanovav1.TallyAgentRunUsageResponse{}, nil
	}

	var since, until time.Time
	if ts := req.GetSince(); ts != nil && ts.IsValid() {
		// agy stamps created_at at one-second precision; truncate since so
		// opening steps written during the start second stay in the window.
		since = ts.AsTime().Truncate(time.Second)
	}
	if ts := req.GetUntil(); ts != nil && ts.IsValid() {
		until = ts.AsTime()
	}

	resp, err := tallyTranscriptUsage(ctx, f, since, until)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, status.FromContextError(ctxErr).Err()
		}
		return nil, status.Errorf(codes.Internal, "tally transcript usage: %v", err)
	}
	return resp, nil
}

func tallyTranscriptUsage(ctx context.Context, r io.Reader, since, until time.Time) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	resp := &bossanovav1.TallyAgentRunUsageResponse{IsKnown: true}
	var lastOutputAt time.Time

	scanner := jsonlscan.New(r)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var step usageStep
		if json.Unmarshal(scanner.Bytes(), &step) != nil {
			continue
		}
		ts, hasTime := parseStepTime(step.CreatedAt)
		if hasTime && !inUsageWindow(ts, since, until) {
			continue
		}
		if step.Type == "PLANNER_RESPONSE" {
			resp.ModelCallCount++
			resp.ToolCallCount += int64(len(step.ToolCalls))
		}
		if step.OutputTokens != nil {
			addUsageTokens(&resp.OutputTokenCount, *step.OutputTokens)
			if *step.OutputTokens > 0 && hasTime && ts.After(lastOutputAt) {
				lastOutputAt = ts
			}
		}
		if step.ThinkingTokens != nil {
			addUsageTokens(&resp.ReasoningTokenCount, *step.ThinkingTokens)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !lastOutputAt.IsZero() {
		resp.LastOutputAt = timestamppb.New(lastOutputAt)
	}
	return resp, nil
}

func parseStepTime(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	return t, err == nil
}

func inUsageWindow(ts, since, until time.Time) bool {
	if !since.IsZero() && ts.Before(since) {
		return false
	}
	if !until.IsZero() && !ts.Before(until) {
		return false
	}
	return true
}

func addUsageTokens(dst **int64, delta int64) {
	if *dst == nil {
		v := int64(0)
		*dst = &v
	}
	**dst += delta
}
