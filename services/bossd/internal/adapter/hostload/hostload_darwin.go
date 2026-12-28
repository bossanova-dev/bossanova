package hostload

import (
	"encoding/binary"
	"fmt"

	"golang.org/x/sys/unix"
)

func read() (Reading, error) {
	// struct loadavg: three fixed-point averages, padding, then their scale.
	raw, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return Reading{}, fmt.Errorf("vm.loadavg: %w", err)
	}
	const scaleOffset = 16
	if len(raw) < scaleOffset+8 {
		return Reading{}, fmt.Errorf("vm.loadavg: %d bytes", len(raw))
	}
	scale := binary.LittleEndian.Uint64(raw[scaleOffset:])
	if scale == 0 {
		return Reading{}, fmt.Errorf("vm.loadavg: zero scale")
	}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return Reading{}, fmt.Errorf("hw.memsize: %w", err)
	}
	// The percentage of memory available, which memory_pressure(1) prints.
	percent, err := unix.SysctlUint32("kern.memorystatus_level")
	if err != nil {
		return Reading{}, fmt.Errorf("kern.memorystatus_level: %w", err)
	}
	return Reading{
		Load:           float64(binary.LittleEndian.Uint32(raw)) / float64(scale),
		TotalBytes:     total,
		AvailableBytes: total / 100 * uint64(percent),
	}, nil
}
