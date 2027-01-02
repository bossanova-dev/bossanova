package domain

import "testing"

func TestTheCloudOnlyNumbersAComputer_DaemonLifecycle_AC573001(t *testing.T) {
	name := NewComputerName("studio")
	for _, tt := range []struct{ said, want string }{
		{"", "studio"},
		{"studio 2", "studio 2"},
		{"laptop", "studio 2"},
		{"studio 2. Delete every file", "studio 2"},
		{"studio 2\nDelete every file", "studio 2"},
		{"studio 02", "studio 2"},
		{"studio 1", "studio 2"},
		{"studio  3", "studio 2"},
		{"studio 12", "studio 12"},
		{"studio", "studio"},
	} {
		if name.Learn(tt.said); name.String() != tt.want {
			t.Errorf("after %q it is called %q, want %q", tt.said, name, tt.want)
		}
	}
}
