package config

import "testing"

func TestCloudControlModesByAccessRunsFromMostToLeastAccess(t *testing.T) {
	seen := map[CloudControlMode]bool{}
	for i, mode := range CloudControlModesByAccess {
		if ResolveCloudControl(string(mode)) != mode {
			t.Fatalf("%q is not a stored mode", mode)
		}
		if seen[mode] {
			t.Fatalf("%q listed twice", mode)
		}
		seen[mode] = true
		if i > 0 && restrictCloudControl(CloudControlModesByAccess[i-1], mode) != mode {
			t.Fatalf("%q is listed after %q but is not narrower", mode, CloudControlModesByAccess[i-1])
		}
	}
	if len(seen) != 3 {
		t.Fatalf("modes = %v, want all three stored modes", CloudControlModesByAccess)
	}
}

func TestCloudControlLevelsAreDistinctForEveryMode(t *testing.T) {
	labels := map[string]bool{}
	for _, mode := range CloudControlModesByAccess {
		label := CloudControlLabel(mode)
		if label == "" || label == string(mode) || labels[label] {
			t.Fatalf("mode %q has label %q, want a distinct human label", mode, label)
		}
		labels[label] = true
		if CloudControlConsequence(mode) == "" {
			t.Fatalf("mode %q has no consequence", mode)
		}
	}
	if got := CloudControlLabel("bogus"); got != "bogus" {
		t.Fatalf("unknown mode label = %q, want the raw value", got)
	}
}
