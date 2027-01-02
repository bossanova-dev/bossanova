package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func humanLine(text, at string) string {
	return fmt.Sprintf(`{"type":"user","origin":{"kind":"human"},"message":{"role":"user","content":%q},"timestamp":%q}`+"\n", text, at)
}

func saidLine(text, at string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]},"timestamp":%q}`+"\n", text, at)
}

// A coordinator's day: the person asks, hundreds of agents report, and the
// person asks again. The reads kept in memory have let the first question go by
// then, and still answer what a read of the whole file does.
func TestActivityReadsFoldWhatAgentsSent_Chat_AC572302(t *testing.T) {
	var day strings.Builder
	day.WriteString(humanLine("Look after the cutover.", "t1") + saidLine("I will.", "t2"))
	day.WriteString(humanLine("How far is it?", "t3") + saidLine("Half way.", "t4"))
	for i := range 2500 {
		day.WriteString(humanLine(fmt.Sprintf("Message from \"Worker %d\" (chat w%d):\n\n#%d is green", i%3, i%3, i), fmt.Sprintf("a%d", i)))
		day.WriteString(saidLine(fmt.Sprintf("Merging #%d.", i), fmt.Sprintf("b%d", i)))
	}
	day.WriteString(humanLine("And now?", "t5") + saidLine("Done.", "t6"))
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	if err := os.WriteFile(path, []byte(day.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	var reads activityReads
	for _, req := range []*bossanovav1.ReadTranscriptRequest{
		{MaxMessages: 400, ShouldFoldAgentTurns: true},
		{MaxMessages: 400, AgentTurnsId: "a0"},
		{MaxMessages: 400},
	} {
		whole, err := readActivity(path, req)
		if err != nil {
			t.Fatal(err)
		}
		kept, err := reads.read(path, req)
		if err != nil {
			t.Fatal(err)
		}
		if !whole.HasAgentTurns || !kept.HasAgentTurns || len(whole.Messages) != len(kept.Messages) {
			t.Fatalf("%v: %d messages from memory, %d from the file", req, len(kept.Messages), len(whole.Messages))
		}
		for i := range whole.Messages {
			if !proto.Equal(whole.Messages[i], kept.Messages[i]) {
				t.Fatalf("%v: message %d = %v from memory, %v from the file", req, i, kept.Messages[i], whole.Messages[i])
			}
		}
		if !req.GetShouldFoldAgentTurns() {
			continue
		}
		stretch := whole.Messages[4].GetAgentTurns()
		if len(whole.Messages) != 7 || stretch.GetMessageCount() != 2500 || stretch.GetSenderCount() != 3 || stretch.GetLastText() != "Merging #2499." {
			t.Fatalf("folded to %s\nwith the stretch %v", dump(whole.Messages), stretch)
		}
	}
}

// A message another Claude session sends directly is wrapped in a note to the
// agent, which is not what the person reads.
func TestReadActivityNamesAnotherClaudeSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	line := `{"type":"user","isMeta":true,"origin":{"kind":"peer","name":"go-live","body":"The cluster is free."},"message":{"role":"user","content":"Another Claude session sent a message: The cluster is free. IMPORTANT: not your user."},"timestamp":"t3"}` + "\n"
	if err := os.WriteFile(path, []byte(humanLine("Wait for the cluster.", "t1")+saidLine("Waiting.", "t2")+line), 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := readActivity(path, &bossanovav1.ReadTranscriptRequest{ShouldFoldAgentTurns: true})
	if err != nil {
		t.Fatal(err)
	}
	last := read.Messages[len(read.Messages)-1]
	if last.GetText() != "The cluster is free." || last.GetSender().GetName() != "go-live" {
		t.Errorf("last message = %v", last)
	}
}
