package attention

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestAskLabelsMatchTheSharedTable(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/ask_table.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Kinds map[string]struct{ Label string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	labelled := 0
	for value, name := range pb.AttentionKind_name {
		key := strings.ToLower(strings.TrimPrefix(name, "ATTENTION_KIND_"))
		got := AskLabel(pb.AttentionKind(value))
		if want := table.Kinds[key].Label; got != want {
			t.Errorf("AskLabel(%s) = %q, want %q", name, got, want)
		}
		if got != "" {
			labelled++
		}
	}
	if labelled != len(table.Kinds) {
		t.Errorf("%d kinds labelled, the table holds %d", labelled, len(table.Kinds))
	}
}
