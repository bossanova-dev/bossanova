package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestValidateCostBackfillRequestRejectsUnsupportedFilters(t *testing.T) {
	err := validateCostBackfillRequest(&pb.GetRunCostRequest{
		SessionId:      "sess-1",
		ShouldBackfill: true,
	})
	if err == nil || !strings.Contains(err.Error(), "--backfill only supports --since and --until") {
		t.Fatalf("validateCostBackfillRequest err = %v, want unsupported filters error", err)
	}
}

func TestCostRequestTimeoutExtendsBackfillRequests(t *testing.T) {
	if got := costRequestTimeout(costOptions{}); got != 10*time.Second {
		t.Fatalf("normal timeout = %s, want 10s", got)
	}
	if got := costRequestTimeout(costOptions{Backfill: true}); got != 30*time.Minute {
		t.Fatalf("backfill timeout = %s, want 30m", got)
	}
}

func TestRenderAggregateRunCostShowsExcludedRowsWhenEmpty(t *testing.T) {
	cmd := &cobra.Command{Use: "cost"}
	var out bytes.Buffer
	cmd.SetOut(&out)

	renderAggregateRunCost(cmd, &pb.RunCostAggregate{
		BackfilledExcludedCount: 2,
		OpenExcludedCount:       1,
	})

	text := out.String()
	if !strings.Contains(text, "--include-open: 1") || !strings.Contains(text, "--include-backfilled: 2") {
		t.Fatalf("output = %q, want excluded row hints", text)
	}
}

func TestRenderSingleRunCostsShowsReviewTelemetry(t *testing.T) {
	cmd := &cobra.Command{Use: "cost"}
	var out bytes.Buffer
	cmd.SetOut(&out)

	started := time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC)
	renderSingleRunCosts(cmd, []*pb.AgentRunCost{{
		Id:                    "run-1",
		SessionId:             "sess-1",
		StartedAt:             timestamppb.New(started),
		StoppedAt:             timestamppb.New(started.Add(time.Minute)),
		ReviewerDispatchCount: 4,
		TerminalState:         "REVIEW_READY",
	}}, 0)

	text := out.String()
	if !strings.Contains(text, "reviewer dispatches: 4") {
		t.Errorf("output = %q, want reviewer dispatch count", text)
	}
	if !strings.Contains(text, "REVIEW_READY") {
		t.Errorf("output = %q, want terminal state", text)
	}
}

func TestRenderSingleRunCostsMarksUnrecordedTerminalState(t *testing.T) {
	cmd := &cobra.Command{Use: "cost"}
	var out bytes.Buffer
	cmd.SetOut(&out)

	started := time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC)
	renderSingleRunCosts(cmd, []*pb.AgentRunCost{{
		Id:        "run-1",
		SessionId: "sess-1",
		StartedAt: timestamppb.New(started),
		StoppedAt: timestamppb.New(started.Add(time.Minute)),
	}}, 0)

	// A run that printed no terminal state must not read as a blank state that
	// happens to render as empty space next to a real one.
	if text := out.String(); !strings.Contains(text, "no terminal state printed") {
		t.Errorf("output = %q, want an explicit not-recorded reason", text)
	}
}

// TestRenderSingleRunCostsDistinguishesZeroDispatchesFromNoTelemetry pins the one
// case reviewer_dispatch_count cannot express on the wire. It is a plain int64 with
// no not-recorded sentinel, so a run predating this telemetry reads back as 0 and
// would otherwise print as a confident "0 dispatches". Its paired terminal_state
// does carry a sentinel, so the pair decides it.
func TestRenderSingleRunCostsDistinguishesZeroDispatchesFromNoTelemetry(t *testing.T) {
	started := time.Date(2026, 8, 27, 1, 0, 0, 0, time.UTC)

	// Both zero-valued: the run never reached the telemetry path.
	cmd := &cobra.Command{Use: "cost"}
	var out bytes.Buffer
	cmd.SetOut(&out)
	renderSingleRunCosts(cmd, []*pb.AgentRunCost{{
		Id:        "run-1",
		SessionId: "sess-1",
		StartedAt: timestamppb.New(started),
		StoppedAt: timestamppb.New(started.Add(time.Minute)),
	}}, 0)
	text := out.String()
	if strings.Contains(text, "reviewer dispatches: 0") {
		t.Errorf("output = %q, want no confident zero for a run carrying no review telemetry", text)
	}
	if !strings.Contains(text, "reviewer dispatches: not recorded") {
		t.Errorf("output = %q, want the dispatch count marked not recorded", text)
	}

	// A recorded terminal state proves the run reached the telemetry path, so a
	// zero count there is a real measurement and must render as one.
	cmd2 := &cobra.Command{Use: "cost"}
	var out2 bytes.Buffer
	cmd2.SetOut(&out2)
	renderSingleRunCosts(cmd2, []*pb.AgentRunCost{{
		Id:            "run-2",
		SessionId:     "sess-1",
		StartedAt:     timestamppb.New(started),
		StoppedAt:     timestamppb.New(started.Add(time.Minute)),
		TerminalState: "NO_CHANGE",
	}}, 0)
	if text := out2.String(); !strings.Contains(text, "reviewer dispatches: 0") {
		t.Errorf("output = %q, want a trustworthy zero beside a recorded terminal state", text)
	}
}

func TestRenderAggregateRunCostShowsTerminalStateMix(t *testing.T) {
	cmd := &cobra.Command{Use: "cost"}
	var out bytes.Buffer
	cmd.SetOut(&out)

	median := int64(3)
	renderAggregateRunCost(cmd, &pb.RunCostAggregate{
		RunCount:                    3,
		TerminalStateMix:            map[string]int64{"REVIEW_READY": 2, "": 1},
		MedianReviewerDispatchCount: &median,
		NoReviewRoundLedgerCount:    3,
	})

	text := out.String()
	if !strings.Contains(text, "review rounds not recorded: 3") || strings.Contains(text, "ledger") {
		t.Errorf("output = %q, want the unrecorded review rounds counted in plain words", text)
	}
	if !strings.Contains(text, "REVIEW_READY 2") {
		t.Errorf("output = %q, want the terminal state mix", text)
	}
	if !strings.Contains(text, "not recorded 1") {
		t.Errorf("output = %q, want unrecorded runs labelled", text)
	}
	if !strings.Contains(text, "Median reviewer dispatches per run: 3") {
		t.Errorf("output = %q, want the median reviewer dispatches", text)
	}
}

func TestTerminalStateMixStringOrdersStatesForReading(t *testing.T) {
	got := terminalStateMixString(map[string]int64{
		"":             1,
		"NO_CHANGE":    2,
		"REVIEW_READY": 3,
		"BLOCKED":      4,
		"PARTIAL":      5,
		"WEIRD":        6,
	})
	// Fixed lifecycle order first so two runs of `boss cost` are comparable by
	// eye; unknown tokens sort after it rather than being dropped.
	want := "REVIEW_READY 3, PARTIAL 5, BLOCKED 4, NO_CHANGE 2, not recorded 1, WEIRD 6"
	if got != want {
		t.Fatalf("terminalStateMixString = %q, want %q", got, want)
	}
}

func TestTerminalStateMixStringWithoutRuns(t *testing.T) {
	if got := terminalStateMixString(nil); got != "n/a" {
		t.Fatalf("terminalStateMixString(nil) = %q, want n/a", got)
	}
}

type costFake struct {
	repairFake
	resp *pb.GetRunCostResponse
}

func (f costFake) GetRunCost(context.Context, *pb.GetRunCostRequest) (*pb.GetRunCostResponse, error) {
	return f.resp, nil
}

func runCostCommand(t *testing.T, resp *pb.GetRunCostResponse, args ...string) (string, error) {
	t.Helper()
	group := New(func(*cobra.Command) (Client, error) { return costFake{resp: resp}, nil }, Options{})
	cmd := group.costCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestCostNamesTheByFlagForAnUnknownGroup(t *testing.T) {
	_, err := runCostCommand(t, &pb.GetRunCostResponse{}, "--by", "repo")
	if err == nil || !strings.HasPrefix(err.Error(), `--by: unknown group "repo"`) {
		t.Fatalf("err = %v, want it to name --by", err)
	}
}

func TestCostLimitTrimsRuns(t *testing.T) {
	resp := &pb.GetRunCostResponse{
		Runs:      []*pb.AgentRunCost{{Id: "run-new"}, {Id: "run-mid"}, {Id: "run-old"}},
		Aggregate: &pb.RunCostAggregate{RunCount: 3},
	}
	decode := func(t *testing.T, text string) map[string]any {
		t.Helper()
		var report map[string]any
		if err := json.Unmarshal([]byte(text), &report); err != nil {
			t.Fatalf("Unmarshal %q: %v", text, err)
		}
		return report
	}

	all, err := runCostCommand(t, resp, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if report := decode(t, all); len(report["runs"].([]any)) != 3 || report["run_limit"] != nil {
		t.Fatalf("unlimited report = %v, want every run and no run_limit", report)
	}

	limited, err := runCostCommand(t, resp, "--json", "--limit", "2")
	if err != nil {
		t.Fatal(err)
	}
	report := decode(t, limited)
	runs := report["runs"].([]any)
	limit := report["run_limit"].(map[string]any)
	if len(runs) != 2 || runs[1].(map[string]any)["id"] != "run-mid" || limit["matched_run_count"] != float64(3) || limit["is_truncated"] != true {
		t.Fatalf("--limit 2 report = %v, want the two newest runs and a truncation note", report)
	}

	text, err := runCostCommand(t, resp, "--limit", "1", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "run-mid") || !strings.Contains(text, "newest 1 of 3 runs") {
		t.Fatalf("text = %q, want one run and the hidden count", text)
	}
}
