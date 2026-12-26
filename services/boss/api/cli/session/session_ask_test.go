package session

import (
	"slices"
	"testing"

	"charm.land/bubbles/v2/table"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestAskColumns_Sessions_AC306104_NameTheKindAndReason(t *testing.T) {
	sessions := []*pb.Session{
		{Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_FIX, Sentence: "Conflicts with main"}},
		{Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, Sentence: "working"}},
	}
	cols, rows := withAskColumns(nil, []table.Row{{"a"}, {"b"}}, sessions)
	var titles []string
	for _, col := range cols {
		titles = append(titles, col.Title)
	}
	if want := []string{"KIND", "REASON"}; !slices.Equal(titles, want) {
		t.Fatalf("columns = %v, want %v", titles, want)
	}
	if want := (table.Row{"a", "Fix", "Conflicts with main"}); !slices.Equal(rows[0], want) {
		t.Errorf("asking row = %q, want %q", rows[0], want)
	}
	if want := (table.Row{"b", "", ""}); !slices.Equal(rows[1], want) {
		t.Errorf("working row = %q, want %q", rows[1], want)
	}
}

func TestAskColumnsStayOffWhenNothingAsks(t *testing.T) {
	cols, rows := withAskColumns(nil, []table.Row{{"a"}}, []*pb.Session{{}})
	if len(cols) != 0 || len(rows[0]) != 1 {
		t.Fatalf("columns = %v, rows = %v; want both unchanged", cols, rows)
	}
}
