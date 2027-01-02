package agentturns

import (
	"fmt"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// script reads a conversation a word each: "me" a person's message, "a1" one
// from agent 1, "!x" one from a session outside Bossanova, "step", "say", "say?",
// "working" (a note on the way), "ask",
// "answered" (a question with its answer), "note". Every message's timestamp is its place.
func script(words string) []*pb.ChatMessage {
	var all []*pb.ChatMessage
	for i, w := range strings.Fields(words) {
		m := &pb.ChatMessage{Role: "assistant", Kind: "text", Text: fmt.Sprintf("%s-%d", w, i), Timestamp: fmt.Sprint(i)}
		switch {
		case w == "me":
			m.Role = "user"
		case w == "cmd":
			m.Role, m.Kind = "user", "command"
		case w == "step":
			m.Kind = "step"
		case w == "working":
			m.Kind = KindProgress
			m.Text += "?"
		case w == "say?":
			m.Text += "\n\n**Merge it?**"
		case w == "ask":
			m.Kind = "question"
		case w == "answered":
			m.Kind, m.Step = "step", &pb.ChatStep{Verb: VerbAsked}
		case w == "note":
			m.Role, m.Kind = "system", "event"
		case strings.HasPrefix(w, "a"):
			m.Role, m.Sender = "user", &pb.ChatSender{ChatId: w, Name: "Agent " + w}
		case strings.HasPrefix(w, "!"):
			m.Role, m.Sender = "user", &pb.ChatSender{Name: w}
		}
		all = append(all, m)
	}
	return all
}

// draw is the answer with each stretch as [id messages/senders last words].
func draw(messages []*pb.ChatMessage) string {
	var out []string
	for _, m := range messages {
		if t := m.GetAgentTurns(); t != nil {
			out = append(out, fmt.Sprintf("[%s %d/%d %s %s]", t.GetId(), t.GetMessageCount(), t.GetSenderCount(), t.GetLastText(), t.GetEndedTimestamp()))
			continue
		}
		out = append(out, strings.NewReplacer("\n\n**", " ", "**", "").Replace(m.GetText()))
	}
	return strings.Join(out, " ")
}

func TestAnswerFoldsWhatAgentsSayToEachOther(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"a stretch between two questions", "me say a1 step say a2 say a1 say me say", "me-0 say-1 [2 3/2 say-8 8] me-9 say-10"},
		{"an agent writes while the person is answered", "me say me step a1 step say", "me-0 say-1 me-2 step-3 a1-4 step-5 say-6"},
		{"an agent writes after a note on the way", "me say me working a1 working say a1 working step say", "me-0 say-1 me-2 working-3? a1-4 working-5? say-6 [7 1/1 say-10 10]"},
		{"an agent writes before the answer begins", "me say me a1 step say", "me-0 say-1 me-2 a1-3 step-4 say-5"},
		{"a background task's end goes on with the person's turn", "me say me step say note say a1 say note say", "me-0 say-1 me-2 step-3 say-4 note-5 say-6 [7 1/1 say-10 10]"},
		{"the person writes in the middle of a stretch", "me say a1 step me step say", "me-0 say-1 [2 1/1  3] me-4 step-5 say-6"},
		{"a question waits outside", "me say me say a1 step ask", "me-0 say-1 me-2 say-3 [4 1/1  6] ask-6"},
		{"a question the person answered", "me say me say a1 step answered step say a2 say", "me-0 say-1 me-2 say-3 [4 1/1  5] answered-6 step-7 say-8 [9 1/1 say-10 10]"},
		{"a question in words waits outside", "me say me say a1 step say? note", "me-0 say-1 me-2 say-3 [4 1/1 say?-6 **Merge it?** 7] say?-6 Merge it?"},
		{"and stays there", "me say me say a1 say? a2 say me say", "me-0 say-1 me-2 say-3 [4 1/1 say?-5 **Merge it?** 5] say?-5 Merge it? [6 1/1 say-7 7] me-8 say-9"},
		{"not one the agent answers itself", "me say me say a1 say? step say", "me-0 say-1 me-2 say-3 [4 1/1 say-7 7]"},
		{"an agent's first message", "a1 say me say", "[0 1/1 say-1 1] me-2 say-3"},
		{"a worker nobody wrote to stays open", "me say a1 step say a1 step", "me-0 say-1 a1-2 step-3 say-4 a1-5 step-6"},
		{"a command is no message to answer", "me say a1 say cmd say", "me-0 say-1 a1-2 say-3 cmd-4 say-5"},
		{"a session outside Bossanova", "me say !x say me say", "me-0 say-1 [2 1/1 say-3 3] me-4 say-5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			all := script(tt.in)
			req := &pb.ReadTranscriptRequest{ShouldFoldAgentTurns: true}
			got := Answer(all, req)
			if draw(got.Messages) != tt.want || !got.HasAgentTurns {
				t.Errorf("Answer = %s, %v\nwant     %s", draw(got.Messages), got.HasAgentTurns, tt.want)
			}
			if !strings.Contains(tt.want, "[") {
				return
			}
			// Taking the older part first, as a long chat's reader does, changes nothing.
			for cut := range len(all) {
				var f Folder
				for _, m := range all[:cut] {
					f.Add(m)
				}
				if again := f.Answer(all[cut:], req).Messages; draw(again) != tt.want {
					t.Errorf("after %d: %s", cut, draw(again))
				}
			}
		})
	}
}

func TestAReadHasNotesOnTheWayAsText(t *testing.T) {
	for _, req := range []*pb.ReadTranscriptRequest{{}, {ShouldFoldAgentTurns: true}, {ShouldFoldAgentTurns: true, HasPersonTurns: true}, {AgentTurnsId: "2"}} {
		all := script("me say a1 working say")
		got := Answer(all, req).Messages
		for _, m := range got {
			if m.GetKind() == KindProgress {
				t.Errorf("%v: %v", req, m)
			}
		}
		if len(got) == 0 || all[3].GetKind() != KindProgress {
			t.Errorf("%v: %d messages, and what was given is now %v", req, len(got), all[3])
		}
	}
}

func TestAStretchSaysThatAReplyGrewInPlace(t *testing.T) {
	all := script("me say me say a1 say")
	size := func() int64 {
		got := Answer(all, &pb.ReadTranscriptRequest{ShouldFoldAgentTurns: true}).Messages
		return got[len(got)-1].GetAgentTurns().GetContentBytes()
	}
	before := size()
	all[len(all)-1].Text += " and more"
	if after := size(); before == 0 || after <= before {
		t.Errorf("the size went from %d to %d", before, after)
	}
}

func TestAnswerCountsTheNewestAfterFolding(t *testing.T) {
	all := script("me say me say " + strings.Repeat("a1 say ", 500) + "me say")
	got := Answer(all, &pb.ReadTranscriptRequest{ShouldFoldAgentTurns: true, MaxMessages: 5}).Messages
	if want := "me-2 say-3 [4 500/1 say-1003 1003] me-1004 say-1005"; draw(got) != want {
		t.Errorf("Answer = %s, want %s", draw(got), want)
	}
}

func TestAnswerOpensOneStretch(t *testing.T) {
	all := script("me say me say a1 say me say a2 step say note say")
	got := Answer(all, &pb.ReadTranscriptRequest{AgentTurnsId: "8"}).Messages
	if want := "a2-8 step-9 say-10 note-11 say-12"; draw(got) != want {
		t.Errorf("Answer = %s, want %s", draw(got), want)
	}
	if got := Answer(all, &pb.ReadTranscriptRequest{AgentTurnsId: "8", MaxMessages: 2}).Messages; draw(got) != "note-11 say-12" {
		t.Errorf("newest two = %s", draw(got))
	}
	if got := Answer(all, &pb.ReadTranscriptRequest{AgentTurnsId: "3"}).Messages; len(got) != 0 {
		t.Errorf("a stretch that is not there = %s", draw(got))
	}
}

// A client that does not ask gets what it always got.
func TestAnswerLeavesOlderClientsAlone(t *testing.T) {
	all := script("me say a1 say !x say me")
	read := Answer(all, &pb.ReadTranscriptRequest{})
	got, has := read.Messages, read.HasAgentTurns
	if want := "me-0 say-1 a1-2 say-3 say-5 me-6"; draw(got) != want || !has {
		t.Errorf("Answer = %s, %v, want %s", draw(got), has, want)
	}
	if Answer(script("me say me"), &pb.ReadTranscriptRequest{}).HasAgentTurns {
		t.Error("a chat of a person alone says it has agents")
	}
}

func TestFolderKeepsItsPlace(t *testing.T) {
	var f Folder
	all := script("me say me say a1 say a2")
	for _, m := range all[:6] {
		f.Add(m)
	}
	req := &pb.ReadTranscriptRequest{ShouldFoldAgentTurns: true}
	first := f.Answer(all[6:], req).Messages
	second := f.Answer(all[6:], req).Messages
	if draw(first) != draw(second) || !strings.Contains(draw(first), "[4 2/2") {
		t.Errorf("the second read differs: %s, then %s", draw(first), draw(second))
	}
	if !f.Holds("4") || f.Holds("6") {
		t.Error("Holds is wrong about where a stretch starts")
	}
	f.Trim(1)
	if got := f.Answer(nil, req).Messages; draw(got) != "[4 1/1 say-5 5]" {
		t.Errorf("after Trim = %s", draw(got))
	}
}

// A part of a chat that another agent took over folds for what the person wrote before.
func TestAnswerFoldsAPartThePersonDidNotWriteIn(t *testing.T) {
	all := script("me say a1 say")
	req := &pb.ReadTranscriptRequest{ShouldFoldAgentTurns: true, HasPersonTurns: true}
	if got := Answer(all, req); draw(got.Messages) != "me-0 say-1 [2 1/1 say-3 3]" || got.HasPersonTurns {
		t.Errorf("Answer = %s, %v", draw(got.Messages), got.HasPersonTurns)
	}
}
