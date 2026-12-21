package agentcred

import (
	"testing"
	"time"
)

func TestSummarizePoolsCountsKeysAndRollsUpHealth(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ok := func(name string) PoolMember {
		return PoolMember{Name: name, BaseURL: "https://" + name, Active: true, HealthOK: true}
	}
	cooling := ok("glm")
	cooling.CooldownUntil = now.Add(time.Hour)
	expired := ok("glm")
	expired.CooldownUntil = now.Add(-time.Hour)
	rejected := ok("kimi")
	rejected.AuthInvalid = true
	disabled := ok("kimi")
	disabled.Active = false

	got := SummarizePools([]PoolMember{
		ok("glm"), cooling, expired,
		rejected, disabled,
		ok("deepseek"),
		{Name: "", Active: true, HealthOK: true},
	}, now)

	want := []PoolSummary{
		{Name: "deepseek", BaseURL: "https://deepseek", Keys: 1, Ready: 1, Health: PoolHealthOK},
		{Name: "glm", BaseURL: "https://glm", Keys: 3, Ready: 2, Cooling: 1, Health: PoolHealthDegraded},
		{Name: "kimi", BaseURL: "https://kimi", Keys: 2, Failed: 1, Disabled: 1, Health: PoolHealthDown},
	}
	if len(got) != len(want) {
		t.Fatalf("pools = %+v, want %d", got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("pool %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
