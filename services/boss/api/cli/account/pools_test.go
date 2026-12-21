package account

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func poolKey(id, pool, health string) *pb.AgentAccount {
	return &pb.AgentAccount{Id: id, Provider: "claude", Label: id, Status: "active", Health: health, UpstreamName: pool, UpstreamBaseUrl: "https://" + pool + ".example.com/anthropic"}
}

func lsOutput(t *testing.T, accounts []*pb.AgentAccount) string {
	t.Helper()
	cmd := &cobra.Command{}
	cmd.Flags().String("provider", "", "")
	cmd.Flags().Bool("json", false, "")
	cmd.Flags().Bool("refresh", false, "")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetContext(t.Context())
	if err := accountLS(cmd, &accountLSStub{accounts: accounts}, nil); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestAccountLSListsEachPoolWithItsKeyCountAndAggregateHealth(t *testing.T) {
	cooling := poolKey("z3", "zai", "ok")
	cooling.CooldownUntil = timestamppb.New(time.Now().Add(time.Hour))
	out := lsOutput(t, []*pb.AgentAccount{
		{Id: "anthropic-1", Provider: "claude", Label: "main", Status: "active", Health: "ok"},
		poolKey("z1", "zai", "ok"),
		poolKey("z2", "zai", "ok"),
		cooling,
		poolKey("k1", "kimi", "failed"),
	})

	rows := map[string][]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 5 && (f[0] == "zai" || f[0] == "kimi") {
			rows[f[0]] = f
		}
	}
	// POOL ENDPOINT KEYS READY HEALTH
	if z := rows["zai"]; z == nil || z[2] != "3" || z[3] != "2" || z[4] != "degraded" {
		t.Errorf("zai pool row = %v, want 3 keys, 2 ready, degraded\n%s", z, out)
	}
	if k := rows["kimi"]; k == nil || k[2] != "1" || k[3] != "0" || k[4] != "down" {
		t.Errorf("kimi pool row = %v, want 1 key, 0 ready, down\n%s", k, out)
	}
	if !strings.Contains(out, "POOL") {
		t.Errorf("no pools section:\n%s", out)
	}
}

func TestAccountLSPrintsNoPoolsSectionWithoutThirdPartyAccounts(t *testing.T) {
	out := lsOutput(t, []*pb.AgentAccount{{Id: "a1", Provider: "claude", Label: "main", Status: "active", Health: "ok"}})
	if strings.Contains(out, "POOL") {
		t.Fatalf("pools section for an Anthropic-only registry:\n%s", out)
	}
}
