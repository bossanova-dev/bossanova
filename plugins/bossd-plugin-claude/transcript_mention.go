package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// firstMention says when the transcript at path first held text, no earlier than
// from and before until; zero when it did not. Lines are written in order, so
// it searches for the first one in time instead of reading a file that can be
// hundreds of megabytes.
func firstMention(path, text string, from, until time.Time) (time.Time, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.ModTime().Before(from) {
		return time.Time{}, err
	}
	low, high := int64(0), info.Size()
	for high-low > transcriptScanInitialBytes {
		middle := low + (high-low)/2
		at, err := firstTimeAfter(f, middle)
		if err != nil {
			return time.Time{}, err
		}
		if at.IsZero() || !at.Before(from) {
			high = middle
		} else {
			low = middle
		}
	}
	found := time.Time{}
	err = eachDated(f, low, func(line []byte, at time.Time) bool {
		if at.Before(from) {
			return true
		}
		if at.After(until) {
			return false
		}
		if mentions(line, []byte(text)) {
			found = at
			return false
		}
		return true
	})
	return found, err
}

func firstTimeAfter(f *os.File, offset int64) (time.Time, error) {
	var first time.Time
	err := eachDated(f, offset, func(_ []byte, at time.Time) bool {
		first = at
		return false
	})
	return first, err
}

// eachDated gives each whole line after offset that has a time, until next says
// to stop.
func eachDated(f *os.File, offset int64, next func(line []byte, at time.Time) bool) error {
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	lines := bufio.NewReaderSize(f, transcriptScanInitialBytes)
	isPartial := offset > 0
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if isPartial {
			isPartial = false
			continue
		}
		var entry struct {
			Timestamp time.Time `json:"timestamp"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Timestamp.IsZero() {
			continue
		}
		if !next(line, entry.Timestamp) {
			return nil
		}
	}
}

// mentions reports whether line holds text and no digit follows it: the address
// of pull request 12 is also the start of the one of 123.
func mentions(line, text []byte) bool {
	for {
		i := bytes.Index(line, text)
		if i < 0 {
			return false
		}
		line = line[i+len(text):]
		if len(line) == 0 || line[0] < '0' || line[0] > '9' {
			return true
		}
	}
}
