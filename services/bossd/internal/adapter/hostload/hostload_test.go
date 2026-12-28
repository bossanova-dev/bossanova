package hostload

import "testing"

func TestReadThisComputer(t *testing.T) {
	got, err := Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.CoreCount < 1 || got.Load < 0 || got.TotalBytes == 0 || got.AvailableBytes == 0 || got.AvailableBytes > got.TotalBytes {
		t.Fatalf("implausible reading: %+v", got)
	}
}

func TestLimitsFollowTheHardware(t *testing.T) {
	for _, tt := range []struct {
		cores       int
		totalGiB    uint64
		wantLoad    float64
		wantFreeGiB float64
	}{
		{cores: 2, totalGiB: 4, wantLoad: 1, wantFreeGiB: 1},
		{cores: 8, totalGiB: 16, wantLoad: 6, wantFreeGiB: 2},
		{cores: 10, totalGiB: 32, wantLoad: 8, wantFreeGiB: 3.2},
		{cores: 32, totalGiB: 90, wantLoad: 27.2, wantFreeGiB: 9},
	} {
		r := Reading{CoreCount: tt.cores, TotalBytes: tt.totalGiB * gib}
		if got := r.MaxLoad(); got != tt.wantLoad {
			t.Errorf("%d cores: MaxLoad = %v, want %v", tt.cores, got, tt.wantLoad)
		}
		if got := float64(r.MinAvailableBytes()) / gib; got < tt.wantFreeGiB-0.01 || got > tt.wantFreeGiB+0.01 {
			t.Errorf("%d GiB: MinAvailableBytes = %.2f GiB, want %.2f", tt.totalGiB, got, tt.wantFreeGiB)
		}
	}
}

func TestBusy(t *testing.T) {
	calm := Reading{CoreCount: 10, Load: 3, TotalBytes: 32 * gib, AvailableBytes: 16 * gib}
	loaded, full := calm, calm
	loaded.Load = 8
	full.AvailableBytes = 3 * gib
	for _, tt := range []struct {
		name     string
		reading  Reading
		starting int
		want     bool
	}{
		{"calm", calm, 0, false},
		{"two runs just started", calm, 2, false},
		{"three runs just started", calm, 3, true},
		{"processor", loaded, 0, true},
		{"memory", full, 0, true},
	} {
		if got := tt.reading.Busy(tt.starting); (got != "") != tt.want {
			t.Errorf("%s: Busy = %q, want busy %v", tt.name, got, tt.want)
		}
	}
}
