package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestTallyAgentRunUsage_DaemonLifecycle_AC261801(t *testing.T) {
	at := func(raw string) time.Time {
		t.Helper()
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			t.Fatalf("parse time %q: %v", raw, err)
		}
		return parsed
	}
	tsPtr := func(raw string) *timestamppb.Timestamp {
		t.Helper()
		return timestamppb.New(at(raw))
	}
	int64Ptr := func(v int64) *int64 { return &v }

	createFile := string(readTestdata(t, "transcripts/create-file.jsonl"))
	resumeFile := string(readTestdata(t, "transcripts/resume.jsonl"))

	tests := []struct {
		name               string
		installID          string
		transcript         string
		requestID          string
		since              *timestamppb.Timestamp
		until              *timestamppb.Timestamp
		wantKnown          bool
		wantModelCalls     int64
		wantToolCalls      int64
		wantOutputTokens   *int64
		wantReasonTokens   *int64
		wantLastOutputTime time.Time
	}{
		{
			name:               "create-file no window",
			installID:          conversationA,
			transcript:         createFile,
			requestID:          conversationA,
			wantKnown:          true,
			wantModelCalls:     2,
			wantToolCalls:      1,
			wantOutputTokens:   int64Ptr(190),
			wantReasonTokens:   nil,
			wantLastOutputTime: at("2026-11-20T10:19:38Z"),
		},
		{
			name:               "resume no window",
			installID:          conversationA,
			transcript:         resumeFile,
			requestID:          conversationA,
			wantKnown:          true,
			wantModelCalls:     2,
			wantToolCalls:      0,
			wantOutputTokens:   int64Ptr(62),
			wantReasonTokens:   nil,
			wantLastOutputTime: at("2026-11-20T10:11:41Z"),
		},
		{
			name:               "resume with since at resumed turn",
			installID:          conversationA,
			transcript:         resumeFile,
			requestID:          conversationA,
			since:              tsPtr("2026-11-20T10:11:41Z"),
			wantKnown:          true,
			wantModelCalls:     1,
			wantToolCalls:      0,
			wantOutputTokens:   int64Ptr(40),
			wantReasonTokens:   nil,
			wantLastOutputTime: at("2026-11-20T10:11:41Z"),
		},
		{
			name:               "resume with sub-second since truncates to second",
			installID:          conversationA,
			transcript:         resumeFile,
			requestID:          conversationA,
			since:              tsPtr("2026-11-20T10:11:41.6Z"),
			wantKnown:          true,
			wantModelCalls:     1,
			wantToolCalls:      0,
			wantOutputTokens:   int64Ptr(40),
			wantReasonTokens:   nil,
			wantLastOutputTime: at("2026-11-20T10:11:41Z"),
		},
		{
			name:               "create-file with until excludes second turn",
			installID:          conversationA,
			transcript:         createFile,
			requestID:          conversationA,
			until:              tsPtr("2026-11-20T10:19:20Z"),
			wantKnown:          true,
			wantModelCalls:     1,
			wantToolCalls:      1,
			wantOutputTokens:   int64Ptr(175),
			wantReasonTokens:   nil,
			wantLastOutputTime: at("2026-11-20T10:19:16Z"),
		},
		{
			name:      "thinking_tokens populates reasoning_token_count",
			installID: conversationA,
			transcript: strings.Join([]string{
				`{"type":"PLANNER_RESPONSE","created_at":"2026-11-20T10:00:00Z","output_tokens":50,"thinking_tokens":30,"tool_calls":[{"name":"read_file"}]}`,
				`{"type":"PLANNER_RESPONSE","created_at":"2026-11-20T10:00:05Z","output_tokens":20,"thinking_tokens":12}`,
			}, "\n") + "\n",
			requestID:          conversationA,
			wantKnown:          true,
			wantModelCalls:     2,
			wantToolCalls:      1,
			wantOutputTokens:   int64Ptr(70),
			wantReasonTokens:   int64Ptr(42),
			wantLastOutputTime: at("2026-11-20T10:00:05Z"),
		},
		{
			name:               "zero output_tokens sets pointer but not last_output_at",
			installID:          conversationA,
			transcript:         `{"type":"PLANNER_RESPONSE","created_at":"2026-11-20T10:00:00Z","output_tokens":0}` + "\n",
			requestID:          conversationA,
			wantKnown:          true,
			wantModelCalls:     1,
			wantToolCalls:      0,
			wantOutputTokens:   int64Ptr(0),
			wantReasonTokens:   nil,
			wantLastOutputTime: time.Time{},
		},
		{
			name:      "unparseable created_at is included in windowed counts",
			installID: conversationA,
			transcript: strings.Join([]string{
				`{"type":"PLANNER_RESPONSE","created_at":"not-a-timestamp","output_tokens":11,"tool_calls":[{"name":"a"},{"name":"b"}]}`,
				`{"type":"PLANNER_RESPONSE","created_at":"","output_tokens":7}`,
			}, "\n") + "\n",
			requestID:          conversationA,
			since:              tsPtr("2026-11-20T10:00:00Z"),
			until:              tsPtr("2026-11-20T11:00:00Z"),
			wantKnown:          true,
			wantModelCalls:     2,
			wantToolCalls:      2,
			wantOutputTokens:   int64Ptr(18),
			wantReasonTokens:   nil,
			wantLastOutputTime: time.Time{},
		},
		{
			name:       "unknown session id returns is_known=false",
			installID:  conversationA,
			transcript: createFile,
			requestID:  conversationB,
			wantKnown:  false,
		},
		{
			name:       "empty session id returns is_known=false",
			installID:  conversationA,
			transcript: createFile,
			requestID:  "",
			wantKnown:  false,
		},
		{
			name:       "non-UUID session id returns is_known=false",
			installID:  conversationA,
			transcript: createFile,
			requestID:  "not-a-uuid",
			wantKnown:  false,
		},
		{
			name:       "traversal session id returns is_known=false",
			installID:  conversationA,
			transcript: createFile,
			requestID:  "../" + conversationA,
			wantKnown:  false,
		},
		{
			name:       "uppercase UUID session id returns is_known=false",
			installID:  conversationB,
			transcript: createFile,
			requestID:  strings.ToUpper(conversationB),
			wantKnown:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, home := newTestServer(t)
			if tt.installID != "" {
				installTranscript(t, home, tt.installID, tt.transcript)
			}
			resp, err := s.TallyAgentRunUsage(context.Background(), &bossanovav1.TallyAgentRunUsageRequest{
				AgentSessionId: tt.requestID,
				Since:          tt.since,
				Until:          tt.until,
			})
			if err != nil {
				t.Fatalf("TallyAgentRunUsage error: %v", err)
			}
			if resp.GetIsKnown() != tt.wantKnown {
				t.Fatalf("is_known = %v; want %v", resp.GetIsKnown(), tt.wantKnown)
			}
			if resp.GetModelCallCount() != tt.wantModelCalls {
				t.Errorf("model_call_count = %d; want %d", resp.GetModelCallCount(), tt.wantModelCalls)
			}
			if resp.GetToolCallCount() != tt.wantToolCalls {
				t.Errorf("tool_call_count = %d; want %d", resp.GetToolCallCount(), tt.wantToolCalls)
			}
			assertOptionalInt64(t, "output_token_count", resp.OutputTokenCount, tt.wantOutputTokens)
			assertOptionalInt64(t, "reasoning_token_count", resp.ReasoningTokenCount, tt.wantReasonTokens)
			if tt.wantLastOutputTime.IsZero() {
				if resp.GetLastOutputAt() != nil {
					t.Errorf("last_output_at = %v; want nil", resp.GetLastOutputAt().AsTime())
				}
			} else if resp.GetLastOutputAt() == nil || !resp.GetLastOutputAt().AsTime().Equal(tt.wantLastOutputTime) {
				t.Errorf("last_output_at = %v; want %v", resp.GetLastOutputAt(), tt.wantLastOutputTime)
			}
		})
	}
}

func assertOptionalInt64(t *testing.T, field string, got, want *int64) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Errorf("%s = %d; want nil", field, *got)
		}
		return
	}
	if got == nil {
		t.Errorf("%s = nil; want %d", field, *want)
		return
	}
	if *got != *want {
		t.Errorf("%s = %d; want %d", field, *got, *want)
	}
}
