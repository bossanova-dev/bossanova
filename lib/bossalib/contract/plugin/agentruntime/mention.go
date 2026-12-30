package agentruntime

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// mentionScanBytes is what a search of a transcript reads at a time, and the
// span it stops narrowing at.
const mentionScanBytes = 64 * 1024

// TranscriptFound answers TranscriptExists for a chat that has a transcript.
// When req names a mention, find says when the transcript first held it.
func TranscriptFound(req *bossanovav1.TranscriptExistsRequest, find func(text string, from, until time.Time) (time.Time, error)) (*bossanovav1.TranscriptExistsResponse, error) {
	resp := &bossanovav1.TranscriptExistsResponse{Exists: true}
	if req.GetMention() == "" {
		return resp, nil
	}
	at, err := find(req.GetMention(), req.GetMentionSinceAt().AsTime(), req.GetMentionUntilAt().AsTime())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "search the transcript: %v", err)
	}
	if !at.IsZero() {
		resp.MentionedAt = timestamppb.New(at)
	}
	return resp, nil
}

// JSONLTranscriptFound is TranscriptFound for the JSONL transcript at path.
func JSONLTranscriptFound(req *bossanovav1.TranscriptExistsRequest, path string, timeOf func(line []byte) time.Time) (*bossanovav1.TranscriptExistsResponse, error) {
	return TranscriptFound(req, func(text string, from, until time.Time) (time.Time, error) {
		return FirstMention(path, text, from, until, timeOf)
	})
}

// TimestampField is the time of a line that names it "timestamp", as RFC 3339.
func TimestampField(line []byte) time.Time {
	var entry struct {
		Timestamp time.Time `json:"timestamp"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return time.Time{}
	}
	return entry.Timestamp
}

// FirstMention says when the JSONL transcript at path first held text, no
// earlier than from and no later than until; zero when it did not. timeOf reads
// a line's time, zero for a line without one. Lines are written in order, so it
// searches for the first one in time instead of reading a file that can be
// hundreds of megabytes.
func FirstMention(path, text string, from, until time.Time, timeOf func(line []byte) time.Time) (time.Time, error) {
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
	for high-low > mentionScanBytes {
		middle := low + (high-low)/2
		at, err := firstTimeAfter(f, middle, timeOf)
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
	err = eachDated(f, low, timeOf, func(line []byte, at time.Time) bool {
		if at.Before(from) {
			return true
		}
		if at.After(until) {
			return false
		}
		if Mentions(line, []byte(text)) {
			found = at
			return false
		}
		return true
	})
	return found, err
}

func firstTimeAfter(f *os.File, offset int64, timeOf func([]byte) time.Time) (time.Time, error) {
	var first time.Time
	err := eachDated(f, offset, timeOf, func(_ []byte, at time.Time) bool {
		first = at
		return false
	})
	return first, err
}

// eachDated gives each whole line after offset that has a time, until next says
// to stop.
func eachDated(f *os.File, offset int64, timeOf func([]byte) time.Time, next func(line []byte, at time.Time) bool) error {
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	lines := bufio.NewReaderSize(f, mentionScanBytes)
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
		at := timeOf(line)
		if at.IsZero() {
			continue
		}
		if !next(line, at) {
			return nil
		}
	}
}

// Mentions reports whether line holds text and no digit follows it: the address
// of pull request 12 is also the start of the one of 123.
func Mentions(line, text []byte) bool {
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
