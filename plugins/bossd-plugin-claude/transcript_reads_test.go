package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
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

// A reader that names the transcript it has gets no transcript until a line is added.
func TestReadTranscriptAnswersAKnownRevisionAlone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	work := t.TempDir()
	const id = "0f1e2d3c-4b5a-4678-9abc-def012345678"
	path, err := transcriptPath(work, id)
	if err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"role":"user","content":"hello"},"timestamp":"2026-12-28T00:00:00Z"}` + "\n"
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server := &Server{}
	read := func(known string) *bossanovav1.ReadTranscriptResponse {
		t.Helper()
		resp, err := server.ReadTranscript(t.Context(), &bossanovav1.ReadTranscriptRequest{WorkDir: work, AgentSessionId: id, ShouldIncludeActivity: true, KnownRevision: known})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	write(line)
	first := read("")
	if again := read(first.GetRevision()); first.GetRevision() == "" || !proto.Equal(again, &bossanovav1.ReadTranscriptResponse{Revision: first.GetRevision()}) {
		t.Fatalf("read again = %v, want the revision %q alone", again, first.GetRevision())
	}
	write(line + line)
	if grown := read(first.GetRevision()); len(grown.GetMessages()) != 2 || grown.GetRevision() == first.GetRevision() {
		t.Fatalf("a longer transcript = %v, want both messages under a new revision", grown)
	}
}
