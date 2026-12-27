package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// turnUsage is what a finished turn spent.
type turnUsage struct {
	OutputTokens    int64 `json:"outputTokens"`
	ReasoningTokens int64 `json:"reasoningTokens"`
	ModelCalls      int64 `json:"modelCalls"`
}

// TallyAgentRunUsage adds up the turns that ended inside the window. Grok
// records model calls and tokens per turn, not per call.
func (s *Server) TallyAgentRunUsage(ctx context.Context, req *bossanovav1.TallyAgentRunUsageRequest) (*bossanovav1.TallyAgentRunUsageResponse, error) {
	resp := &bossanovav1.TallyAgentRunUsageResponse{}
	path, ok := s.store.transcriptPath(req.GetAgentSessionId())
	if !ok {
		return resp, nil
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return resp, nil
	}
	defer func() { _ = f.Close() }()

	since, until := windowEdge(req.GetSince()), windowEdge(req.GetUntil())
	var lastOutputAt time.Time
	err = scanRecords(f, func(rec record) {
		at := rec.at()
		if (!since.IsZero() && at.Before(since)) || (!until.IsZero() && !at.Before(until)) {
			return
		}
		switch u := rec.Params.Update; {
		case u.Kind == updateToolCall:
			resp.ToolCallCount++
		case u.Kind == updateAssistant:
			lastOutputAt = at
		case u.Kind == updateTurnDone && u.Usage != nil:
			resp.ModelCallCount += u.Usage.ModelCalls
			resp.OutputTokenCount = sum(resp.OutputTokenCount, u.Usage.OutputTokens)
			resp.ReasoningTokenCount = sum(resp.ReasoningTokenCount, u.Usage.ReasoningTokens)
		}
	})
	if err != nil {
		return nil, status.Errorf(codes.Internal, "tally transcript usage: %v", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	resp.IsKnown = true
	if !lastOutputAt.IsZero() {
		resp.LastOutputAt = timestamppb.New(lastOutputAt)
	}
	return resp, nil
}

func windowEdge(ts *timestamppb.Timestamp) time.Time {
	if ts == nil || !ts.IsValid() {
		return time.Time{}
	}
	return ts.AsTime()
}

func sum(total *int64, n int64) *int64 {
	if total != nil {
		n += *total
	}
	return &n
}
