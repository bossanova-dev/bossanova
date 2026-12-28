// Package hostload reads how busy this computer is and works out, from its
// cores and memory, when it is too busy for one more agent run.
package hostload

import (
	"fmt"
	"runtime"
)

const (
	gib = 1 << 30
	// runCores and runBytes are what one agent run is assumed to need: the agent
	// itself, and the builds and tests it starts.
	runCores = 2
	runBytes = 2 * gib
)

// Reading is one look at the computer.
type Reading struct {
	// CoreCount is the number of logical processors.
	CoreCount int
	// Load is the one-minute load average.
	Load float64
	// TotalBytes and AvailableBytes are memory; available memory is what new
	// work can use without swapping, so caches count as available.
	TotalBytes     uint64
	AvailableBytes uint64
}

// Read takes a reading. It fails on a platform with no supported source.
func Read() (Reading, error) {
	reading, err := read()
	if err != nil {
		return Reading{}, fmt.Errorf("read system load: %w", err)
	}
	reading.CoreCount = runtime.NumCPU()
	return reading, nil
}

// MaxLoad is the load at which the computer has no room for another run. It
// keeps one run's cores free on a small computer, and 15% of them on a large
// one, so the computer stays usable either way.
func (r Reading) MaxLoad() float64 {
	cores := float64(r.CoreCount)
	return max(1, min(cores*0.85, cores-runCores))
}

// MinAvailableBytes is the memory that must stay available: 10% of it, but at
// least one run's worth, and never more than a quarter of a small computer.
func (r Reading) MinAvailableBytes() uint64 {
	return min(r.TotalBytes/4, max(r.TotalBytes/10, runBytes))
}

// Busy says why the computer has no room for another run, or "" when it has.
// startingRuns are runs started too recently to show in the reading; each is
// counted as if it were already using its share.
func (r Reading) Busy(startingRuns int) string {
	if load := r.Load + float64(startingRuns*runCores); load >= r.MaxLoad() {
		return fmt.Sprintf("load %.1f of %.1f on %d cores", load, r.MaxLoad(), r.CoreCount)
	}
	starting := uint64(max(startingRuns, 0)) * runBytes
	if r.TotalBytes > 0 && r.AvailableBytes < r.MinAvailableBytes()+starting {
		return fmt.Sprintf("%.1f GB of memory available, %.1f GB needed",
			float64(r.AvailableBytes)/gib, float64(r.MinAvailableBytes()+starting)/gib)
	}
	return ""
}
