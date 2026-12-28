package hostload

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func read() (Reading, error) {
	loadavg, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return Reading{}, err
	}
	meminfo, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return Reading{}, err
	}
	return parseProc(string(loadavg), string(meminfo))
}

func parseProc(loadavg, meminfo string) (Reading, error) {
	first, _, _ := strings.Cut(loadavg, " ")
	load, err := strconv.ParseFloat(first, 64)
	if err != nil {
		return Reading{}, fmt.Errorf("parse /proc/loadavg: %w", err)
	}
	reading := Reading{Load: load}
	for line := range strings.Lines(meminfo) {
		name, rest, _ := strings.Cut(line, ":")
		var field *uint64
		switch name {
		case "MemTotal":
			field = &reading.TotalBytes
		case "MemAvailable":
			field = &reading.AvailableBytes
		default:
			continue
		}
		kib, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
		if err != nil {
			return Reading{}, fmt.Errorf("parse /proc/meminfo %s: %w", name, err)
		}
		*field = kib * 1024
	}
	if reading.TotalBytes == 0 || reading.AvailableBytes == 0 {
		return Reading{}, errors.New("/proc/meminfo names no total or available memory")
	}
	return reading, nil
}
