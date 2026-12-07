package main

import (
	"strings"
	"testing"
)

func TestOrgRosterRootWiring_MultiSurfaceJourneys_AC286401(t *testing.T) {
	for _, command := range []string{"list", "found", "add", "role", "remove", "trust"} {
		out, status := executeBoss(t, "", "org", "roster", command, "--help")
		if status != 0 || !strings.Contains(out, "Usage:") {
			t.Fatalf("%s not registered: %q status %d", command, out, status)
		}
	}
	out, status := executeBoss(t, "", "--remote", "https://example.invalid", "org", "roster", "list")
	if status == 0 || out != "" {
		t.Fatalf("remote override accepted: %q status %d", out, status)
	}
}
