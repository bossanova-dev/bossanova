package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"
)

// A chat read as its transcript grows answers what a read of the whole file
// does, also when the read lands halfway through a line or the file is replaced.
func TestActivityReadsFollowAGrowingTranscript(t *testing.T) {
	whole, err := os.ReadFile(filepath.Join("testdata", "activity.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	var reads activityReads
	check := func(content []byte) {
		t.Helper()
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		want, wantFinal, _, err := readActivity(path, activityWorkDir, 5)
		if err != nil {
			t.Fatal(err)
		}
		got, final, exists, err := reads.read(path, activityWorkDir, 5)
		if err != nil || !exists || final != wantFinal || len(got) != len(want) {
			t.Fatalf("at %d bytes: %d messages, final %q, exists %v, err %v; want %d and %q", len(content), len(got), final, exists, err, len(want), wantFinal)
		}
		for i := range want {
			if !proto.Equal(got[i], want[i]) {
				t.Fatalf("at %d bytes, message %d = %v, want %v", len(content), i, got[i], want[i])
			}
		}
	}
	for end := 0; end < len(whole); {
		next := bytes.IndexByte(whole[end:], '\n') + 1
		check(whole[:end+next/2])
		end += next
		check(whole[:end])
	}
	replaced := bytes.ReplaceAll(whole, []byte("C-48213"), []byte("C-99999"))
	check(append(replaced, whole...))
	check(whole[:len(whole)/3])

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, exists, err := reads.read(path, activityWorkDir, 5); exists || err != nil {
		t.Fatalf("a removed transcript: exists %v, err %v", exists, err)
	}
}
