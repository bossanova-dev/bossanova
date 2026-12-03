package attention

import (
	"slices"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRotationAlertKey(t *testing.T) {
	if got := RotationAlertKey(pb.RotationTrigger_ROTATION_TRIGGER_AUTH_INVALIDATED.String()); got != "rotation:auth_invalidated" {
		t.Fatalf("RotationAlertKey = %q, want rotation:auth_invalidated", got)
	}
	keys := map[string]bool{
		RotationAlertKey(pb.RotationTrigger_ROTATION_TRIGGER_AUTH_INVALIDATED.String()): true,
		RotationAlertKey(pb.RotationTrigger_ROTATION_TRIGGER_USAGE_LIMITED.String()):    true,
		RepairFailedAlertKey:  true,
		RepairRefusedAlertKey: true,
		BlockedAlertKey:       true,
	}
	if len(keys) != 5 {
		t.Fatalf("alert keys collide: %v", keys)
	}
}

func TestAlertKeyConstantsAndConstructors(t *testing.T) {
	sha7 := "7739072"
	sha8 := "77390726"
	sha40 := "0123456789abcdef0123456789abcdef01234567"
	sha64 := strings.Repeat("0123456789abcdef", 4)
	ident64 := strings.Repeat("a", 64)

	cases := []struct {
		name string
		got  string
		want string
	}{
		{"repair failed", RepairFailedAlertKey, "repair:failed"},
		{"repair refused", RepairRefusedAlertKey, "repair:refused"},
		{"blocked", BlockedAlertKey, "blocked"},
		{"repair exhausted", RepairExhaustedAlertKey, "repair-exhausted"},
		{"auth wedge", AuthWedgeAlertKey, "auth-wedge"},
		{"merge conflict", MergeConflictAlertKey, "merge-conflict"},
		{"repair paused", RepairPausedAlertKey, "repair-paused"},
		{"rotation enum", RotationAlertKey(pb.RotationTrigger_ROTATION_TRIGGER_AUTH_INVALIDATED.String()), "rotation:auth_invalidated"},
		{"rotation trimmed", RotationAlertKey("  ROTATION_TRIGGER_USAGE_LIMITED  "), "rotation:usage_limited"},
		{"rotation bare lower", RotationAlertKey("limit"), "rotation:limit"},
		{"blocked state blocked", BlockedStateAlertKey("blocked"), "blocked:blocked"},
		{"blocked state orphaned", BlockedStateAlertKey("orphaned"), "blocked:orphaned"},
		{"blocked state max len", BlockedStateAlertKey(ident64), "blocked:" + ident64},
		{"resume auth_expired", ResumeAlertKey("auth_expired"), "resume:auth_expired"},
		{"resume disk_full", ResumeAlertKey("disk_full"), "resume:disk_full"},
		{"stuck-wait 7-char sha", StuckWaitAlertKey("conflict", sha7), "stuck-wait:conflict:" + sha7},
		{"stuck-wait 8-char sha", StuckWaitAlertKey("failing", sha8), "stuck-wait:failing:" + sha8},
		{"stuck-wait 40-char sha", StuckWaitAlertKey("draft", sha40), "stuck-wait:draft:" + sha40},
		{"stuck-wait 64-char sha", StuckWaitAlertKey("conflict", sha64), "stuck-wait:conflict:" + sha64},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("got %q, want %q", tc.got, tc.want)
			}
			if !ValidAlertKey(tc.got) {
				t.Fatalf("ValidAlertKey(%q) = false, want true", tc.got)
			}
		})
	}
}

func TestAlertKeyHostileParametersReplaced(t *testing.T) {
	hostileIdents := []string{
		"",
		"   ",
		"Blocked",
		"AUTH_INVALIDATED",
		"foo bar",
		"foo-bar",
		"foo:bar",
		"foo\nbar",
		"foo\tbar",
		"Fix login bug (#123)",
		"1abc",
		"_leading",
		"café",
		strings.Repeat("a", 65),
	}

	for _, raw := range hostileIdents {
		if got := BlockedStateAlertKey(raw); got != "blocked:unknown" || !ValidAlertKey(got) {
			t.Fatalf("BlockedStateAlertKey(%q) = %q (valid=%t), want blocked:unknown", raw, got, ValidAlertKey(got))
		}
		if got := ResumeAlertKey(raw); got != "resume:unknown" || !ValidAlertKey(got) {
			t.Fatalf("ResumeAlertKey(%q) = %q (valid=%t), want resume:unknown", raw, got, ValidAlertKey(got))
		}
		if got := StuckWaitAlertKey(raw, "77390726"); got != "stuck-wait:unknown:77390726" || !ValidAlertKey(got) {
			t.Fatalf("StuckWaitAlertKey(%q, valid) = %q (valid=%t), want stuck-wait:unknown:77390726", raw, got, ValidAlertKey(got))
		}
	}

	hostileRotationTriggers := []string{
		"",
		"   ",
		"ROTATION_TRIGGER_",
		"ROTATION_TRIGGER_FOO:BAR",
		"ROTATION_TRIGGER_FOO-BAR",
		"ROTATION_TRIGGER_123",
		"foo bar",
		"Fix login bug (#123)",
		"foo\nbar",
		"café",
		strings.Repeat("a", 65),
	}
	for _, raw := range hostileRotationTriggers {
		if got := RotationAlertKey(raw); got != "rotation:unknown" || !ValidAlertKey(got) {
			t.Fatalf("RotationAlertKey(%q) = %q (valid=%t), want rotation:unknown", raw, got, ValidAlertKey(got))
		}
	}

	hostileSHAs := []string{
		"",
		"head",
		"abc123",
		"DEADBEEF",
		"DeadBeef",
		"deadbeeg",
		"deadbeef extra",
		"deadbeef:extra",
		"deadbeef\n",
		"Fix login bug (#123)",
		strings.Repeat("a", 65),
		"unknown",
	}
	for _, raw := range hostileSHAs {
		if got := StuckWaitAlertKey("conflict", raw); got != "stuck-wait:conflict:unknown" || !ValidAlertKey(got) {
			t.Fatalf("StuckWaitAlertKey(conflict, %q) = %q (valid=%t), want stuck-wait:conflict:unknown", raw, got, ValidAlertKey(got))
		}
	}
}

func TestAlertKeyValidAlertKeyRejectsFreeText(t *testing.T) {
	invalid := []string{
		"",
		" ",
		"Fix login bug",
		"BLOCKED",
		"RepairFailed",
		"unknown",
		"an-unknown-key",
		"repair:unknown",
		"repair:failed:extra",
		"merge-conflict:extra",
		"auth-wedge ",
		" repair-exhausted",
		"blocked:",
		"blocked: ",
		"blocked:Blocked",
		"blocked:foo-bar",
		"blocked:foo bar",
		"blocked:foo:bar",
		"blocked:123",
		"blocked:_foo",
		"blocked:café",
		"blocked:" + strings.Repeat("a", 65),
		"resume:",
		"resume:Auth_Expired",
		"resume:disk full",
		"resume:auth_expired\n",
		"rotation:",
		"rotation:AUTH_INVALIDATED",
		"rotation:auth-invalidated",
		"rotation:auth:invalidated",
		"stuck-wait:",
		"stuck-wait:conflict",
		"stuck-wait:conflict:",
		"stuck-wait::77390726",
		"stuck-wait:Conflict:77390726",
		"stuck-wait:conflict:head",
		"stuck-wait:conflict:abc123",
		"stuck-wait:conflict:DEADBEEF",
		"stuck-wait:conflict:" + strings.Repeat("a", 65),
		"stuck-wait:conflict:77390726:extra",
		"stuck-wait:conflict:unknown:extra",
		"stuck-wait:conflict:77390726 extra",
	}
	for _, key := range invalid {
		if ValidAlertKey(key) {
			t.Errorf("ValidAlertKey(%q) = true, want false", key)
		}
	}
}

func TestAlertKeyPrefixes(t *testing.T) {
	prefixes := AlertKeyPrefixes()
	want := []string{
		RepairFailedAlertKey,
		RepairRefusedAlertKey,
		BlockedAlertKey,
		RepairExhaustedAlertKey,
		RepairPausedAlertKey,
		AuthWedgeAlertKey,
		MergeConflictAlertKey,
		"blocked:",
		"resume:",
		"rotation:",
		"stuck-wait:",
	}
	for _, w := range want {
		if !slices.Contains(prefixes, w) {
			t.Errorf("AlertKeyPrefixes() missing %q (got %v)", w, prefixes)
		}
	}
	if len(prefixes) != len(want) {
		t.Errorf("len(AlertKeyPrefixes()) = %d, want %d (%v)", len(prefixes), len(want), prefixes)
	}

	orig := prefixes[0]
	prefixes[0] = "mutated"
	if got := AlertKeyPrefixes()[0]; got != orig {
		t.Fatalf("AlertKeyPrefixes() not cloned: got %q, want %q", got, orig)
	}

	samples := []string{
		RepairFailedAlertKey,
		RepairRefusedAlertKey,
		BlockedAlertKey,
		RepairExhaustedAlertKey,
		RepairPausedAlertKey,
		AuthWedgeAlertKey,
		MergeConflictAlertKey,
		BlockedStateAlertKey("orphaned"),
		ResumeAlertKey("auth_expired"),
		RotationAlertKey("ROTATION_TRIGGER_AUTH_INVALIDATED"),
		StuckWaitAlertKey("conflict", "77390726"),
	}
	fresh := AlertKeyPrefixes()
	for _, key := range samples {
		covered := false
		for _, p := range fresh {
			if strings.HasSuffix(p, ":") {
				if strings.HasPrefix(key, p) {
					covered = true
					break
				}
			} else if key == p {
				covered = true
				break
			}
		}
		if !covered {
			t.Errorf("key %q not covered by AlertKeyPrefixes() (%v)", key, fresh)
		}
	}
}
