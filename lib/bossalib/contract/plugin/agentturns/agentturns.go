// Package agentturns folds what agents say to each other in a chat. A
// coordinator gets hundreds of messages a day from other agents, and a person
// looks in it for their own questions and the answers to them.
//
// A turn that another agent's message began, and every turn after it until the
// person writes again or answers a question, is a stretch between agents. It becomes one entry that
// says how many messages it holds and what the chat's agent said last. An
// agent's message that arrives while the chat's agent answers the person does
// not begin a turn, so the answer stays in view. So does a question the chat's
// agent ends a turn with: it can only be for the person, as agents do not read
// each other's chats.
package agentturns

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/recurser/bossalib/contract/plugin/userturn"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

// Kind is the ChatMessage kind of a folded stretch.
const Kind = "agents"

// KindProgress is the kind a plugin gives a text whose agent says that it is a
// note on the way and not the answer. Only this package sees it: a read has it
// as an ordinary text.
const KindProgress = "progress"

// VerbAsked is the verb of the step a question becomes once it is answered.
const VerbAsked = "Asked"

// lastTextRunes is how much of the agent's last words an entry carries.
const lastTextRunes = 200

// SenderOf is a turn's sender as a chat message carries it, or nil for a person's own.
func SenderOf(turn userturn.Turn) *pb.ChatSender {
	if turn.Sender == nil {
		return nil
	}
	return &pb.ChatSender{ChatId: turn.Sender.ChatID, Name: turn.Sender.Name, IsScript: turn.Sender.IsScript}
}

// Read is what a read of a transcript gets.
type Read struct {
	Messages []*pb.ChatMessage
	// HasAgentTurns says that the transcript holds messages from other agents.
	HasAgentTurns bool
	// HasPersonTurns says that the person wrote after its first message.
	HasPersonTurns bool
}

// Answer is what a read of a whole structured transcript gets.
func Answer(all []*pb.ChatMessage, req *pb.ReadTranscriptRequest) Read {
	return (&Folder{}).Answer(all, req)
}

// Folder folds a transcript one message at a time. The zero value is ready to use.
type Folder struct {
	entries []*pb.ChatMessage
	// stretch is the entry that takes what comes next, while agents talk.
	stretch *pb.ChatMessage
	senders map[string]bool
	// isTurnOver says that the chat's agent has answered, so that a message
	// after it begins a turn of its own.
	isTurnOver bool
	added      int
	// personTurns counts what the person wrote after the chat's first message,
	// which every chat has, whoever started it.
	personTurns   int
	hasAgentTurns bool
	last          *pb.ChatMessage
	// asked is a reply in the stretch that asks something, until more work follows it.
	asked *pb.ChatMessage
	// wanted is the stretch whose messages are kept in found.
	wanted string
	found  []*pb.ChatMessage
}

// Add takes the transcript's next message.
func (f *Folder) Add(m *pb.ChatMessage) { f.add(asRead(m), m.GetKind() == KindProgress) }

// add takes a message as a read has it.
func (f *Folder) add(m *pb.ChatMessage, isProgress bool) {
	f.added++
	f.last = m
	isTurn := m.GetRole() == "user"
	if isTurn && f.asked != nil {
		f.entries = append(f.entries, f.asked)
		f.stretch = nil
	}
	if isTurn || m.GetRole() == "assistant" {
		f.asked = nil
	}
	if isTurn && m.GetSender() == nil {
		f.stretch = nil
		f.isTurnOver = false
		if f.added > 1 && m.GetKind() != "command" {
			f.personTurns++
		}
		f.entries = append(f.entries, m)
		return
	}
	if isTurn {
		f.hasAgentTurns = true
		if f.stretch == nil && (f.isTurnOver || f.added == 1) {
			f.begin(m)
		}
	}
	switch {
	case isTurn:
		f.isTurnOver = false
	case m.GetRole() == "assistant":
		f.isTurnOver = m.GetKind() == "text" && !isProgress
	}
	if isAnswered(m) {
		f.stretch = nil
	}
	if f.stretch == nil {
		f.entries = append(f.entries, m)
		return
	}
	f.take(m)
	if isProgress {
		f.asked = nil
	}
}

// asRead is m as a read has it.
func asRead(m *pb.ChatMessage) *pb.ChatMessage {
	if m.GetKind() != KindProgress {
		return m
	}
	text := proto.CloneOf(m)
	text.Kind = "text"
	return text
}

// isAnswered reports a question with its answer. The person gave it from the
// agent's menu, which leaves no turn of theirs, and what follows is for them.
func isAnswered(m *pb.ChatMessage) bool {
	step := m.GetStep()
	return step.GetVerb() == VerbAsked && !step.GetIsError()
}

func (f *Folder) begin(m *pb.ChatMessage) {
	id := m.GetTimestamp()
	if id == "" {
		id = "#" + strconv.Itoa(f.added)
	}
	f.stretch = &pb.ChatMessage{Role: "system", Kind: Kind, Timestamp: m.GetTimestamp(), AgentTurns: &pb.ChatAgentTurns{Id: id}}
	f.senders = map[string]bool{}
	f.entries = append(f.entries, f.stretch)
}

func (f *Folder) take(m *pb.ChatMessage) {
	turns := f.stretch.GetAgentTurns()
	turns.ContentBytes += int64(proto.Size(m))
	if s := m.GetSender(); s != nil {
		turns.MessageCount++
		f.senders[s.GetChatId()+"\x00"+s.GetName()] = true
		turns.SenderCount = int32(len(f.senders)) // #nosec G115 -- a chat never has two billion senders
	}
	if m.GetTimestamp() != "" {
		turns.EndedTimestamp = m.GetTimestamp()
	}
	if m.GetRole() == "assistant" && m.GetKind() == "text" {
		turns.LastText = oneLine(m.GetText())
		if asks(m.GetText()) {
			f.asked = m
		}
	}
	if f.wanted != "" && turns.GetId() == f.wanted && m.GetKind() != "question" {
		f.found = append(f.found, m)
	}
}

// asks reports a text with a line that ends in a question mark, as the apps look
// for the question to show over the reply box.
func asks(text string) bool {
	return slices.ContainsFunc(strings.Split(text, "\n"), func(line string) bool {
		return strings.HasSuffix(strings.TrimRight(line, " \t\r*_"), "?")
	})
}

func oneLine(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= lastTextRunes {
		return string(runes)
	}
	return string(runes[:lastTextRunes-1]) + "…"
}

// Answer is what a read gets when rest follows what f already took. It leaves f
// as it was.
func (f *Folder) Answer(rest []*pb.ChatMessage, req *pb.ReadTranscriptRequest) Read {
	var messages []*pb.ChatMessage
	all := f.clone()
	all.wanted = req.GetAgentTurnsId()
	shown := make([]*pb.ChatMessage, len(rest))
	for i, m := range rest {
		shown[i] = asRead(m)
		all.add(shown[i], m.GetKind() == KindProgress)
	}
	most := int(req.GetMaxMessages())
	hasPersonTurns := all.personTurns > 0
	switch {
	case all.wanted != "":
		messages = all.found
	case req.GetShouldFoldAgentTurns() && (hasPersonTurns || req.GetHasPersonTurns()):
		messages = all.entries
		// A question waits for the person, whoever the agent was answering.
		switch {
		case all.asked != nil:
			messages = append(messages, all.asked)
		case all.stretch != nil && all.last.GetKind() == "question":
			messages = append(messages, all.last)
		}
	case req.GetShouldFoldAgentTurns():
		// Nobody has an answer to look for here: it is an agent at work for
		// another one, and its work is what there is to see.
		messages = shown
	default:
		messages = slices.DeleteFunc(shown, isFromOutside)
	}
	if most > 0 && len(messages) > most {
		messages = messages[len(messages)-most:]
	}
	return Read{Messages: messages, HasAgentTurns: all.hasAgentTurns, HasPersonTurns: hasPersonTurns}
}

// isFromOutside reports a message from a Claude session that Bossanova did not
// start. A client that cannot tell senders apart never saw these, and would
// show them as the person's.
func isFromOutside(m *pb.ChatMessage) bool {
	s := m.GetSender()
	return s != nil && s.GetChatId() == "" && !s.GetIsScript()
}

// Holds reports whether f took the start of the stretch id names.
func (f *Folder) Holds(id string) bool {
	return slices.ContainsFunc(f.entries, func(m *pb.ChatMessage) bool { return m.GetAgentTurns().GetId() == id })
}

// Trim lets go of all but the newest entries.
func (f *Folder) Trim(most int) {
	if len(f.entries) > most {
		f.entries = slices.Clone(f.entries[len(f.entries)-most:])
	}
}

// clone copies what Add changes.
func (f *Folder) clone() *Folder {
	c := *f
	c.entries = slices.Clone(f.entries)
	c.senders = maps.Clone(f.senders)
	c.found = nil
	if f.stretch != nil {
		c.stretch = proto.CloneOf(f.stretch)
		c.entries[len(c.entries)-1] = c.stretch
	}
	return &c
}
