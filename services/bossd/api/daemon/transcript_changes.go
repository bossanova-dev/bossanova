package server

import (
	"context"
	"encoding/binary"
	"hash/maphash"
	"slices"
	"strconv"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/agent"
)

// A client that shows a chat asks for its transcript over and over. It names
// the answer it holds, so this file can keep the read here until the transcript
// has something newer, and then send only that.

const (
	// transcriptWaitLimit is well below the 30 s that bosso waits for the daemon.
	transcriptWaitLimit = 20 * time.Second
	// transcriptCheckEvery is how soon a waiting read looks again.
	transcriptCheckEvery = 400 * time.Millisecond
	// transcriptMissingEvery replaces it while a chat has no transcript, since a
	// miss searches for one.
	transcriptMissingEvery = 2 * time.Second
	// transcriptCheckShare bounds what waiting costs: a look that took long is
	// followed by a pause this many times as long.
	transcriptCheckShare = 5
	// maxWaitingTranscripts is how many reads wait at once. One more is answered
	// at once, and its client then asks every few seconds.
	maxWaitingTranscripts = 64
	// maxTranscriptAnswers is how many answers can still be named.
	maxTranscriptAnswers = 256
	// maxChangeMessages is the longest answer worth remembering.
	maxChangeMessages = 1000
)

// transcriptChanges remembers what recent answers held, as hashes only. Its
// zero value is ready to use. After a restart no answer is known, so the next
// read of each chat is whole.
type transcriptChanges struct {
	mu      sync.Mutex
	seed    maphash.Seed
	isReady bool
	// answers holds each answer's message hashes by its revision; order is
	// oldest first.
	answers map[string][]uint64
	order   []string
	waiting int
}

// next answers with what read finds, less what the caller holds. It waits for
// a change as long as the request allows.
func (t *transcriptChanges) next(
	ctx context.Context,
	req *pb.GetChatTranscriptRequest,
	read func(*lastPluginRead) (*connect.Response[pb.GetChatTranscriptResponse], error),
) (*connect.Response[pb.GetChatTranscriptResponse], error) {
	wait, done := t.startWaiting(req)
	defer done()
	until := time.Now().Add(wait)
	var last lastPluginRead
	for {
		started := time.Now()
		resp, err := read(&last)
		if err != nil {
			return nil, err
		}
		pause := transcriptCheckEvery
		if !resp.Msg.GetExists() {
			pause = transcriptMissingEvery
		}
		pause = max(pause, transcriptCheckShare*time.Since(started))
		if t.trim(req, resp.Msg) || time.Now().Add(pause).After(until) {
			return resp, nil
		}
		select {
		case <-ctx.Done():
			return nil, connect.NewError(connect.CodeCanceled, ctx.Err())
		case <-time.After(pause):
		}
	}
}

func (t *transcriptChanges) startWaiting(req *pb.GetChatTranscriptRequest) (time.Duration, func()) {
	wait := min(time.Duration(req.GetMaxWaitMs())*time.Millisecond, transcriptWaitLimit)
	if wait <= 0 || req.GetKnownRevision() == "" {
		return 0, func() {}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.waiting >= maxWaitingTranscripts {
		return 0, func() {}
	}
	t.waiting++
	return wait, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.waiting--
	}
}

// trim names resp and takes out what the caller already holds. It reports
// whether anything is left to tell.
func (t *transcriptChanges) trim(req *pb.GetChatTranscriptRequest, resp *pb.GetChatTranscriptResponse) bool {
	if req.GetMaxMessages() <= 0 || req.GetMaxMessages() > maxChangeMessages {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.isReady {
		t.seed, t.answers, t.isReady = maphash.MakeSeed(), map[string][]uint64{}, true
	}
	hashes := make([]uint64, len(resp.GetMessages()))
	for i, m := range resp.GetMessages() {
		if m.GetQuestion() != nil {
			// A question read off the terminal carries the time it was read.
			m = proto.CloneOf(m)
			m.Timestamp = ""
		}
		hashes[i] = t.hash(m)
	}
	revision := t.revisionOf(req, resp, hashes)
	if revision == req.GetKnownRevision() {
		proto.Reset(resp)
		resp.Revision = revision
		return false
	}
	dropped, kept := keptMessages(t.answers[req.GetKnownRevision()], hashes)
	t.remember(revision, hashes)
	resp.Revision = revision
	resp.DroppedMessageCount, resp.KeptMessageCount = int32(dropped), int32(kept)
	resp.Messages = resp.GetMessages()[kept:]
	return true
}

// revisionOf hashes a whole answer. The seed is this process's own, so what a
// relay sees says nothing about the content.
func (t *transcriptChanges) revisionOf(req *pb.GetChatTranscriptRequest, resp *pb.GetChatTranscriptResponse, hashes []uint64) string {
	var h maphash.Hash
	h.SetSeed(t.seed)
	rest := &pb.GetChatTranscriptResponse{
		FinalAssistantText: resp.GetFinalAssistantText(), Exists: resp.GetExists(), Reason: resp.GetReason(),
		HeldReplies: resp.GetHeldReplies(), CanHoldReplies: resp.GetCanHoldReplies(),
		AgentOptions: resp.GetAgentOptions(), AgentLimit: resp.GetAgentLimit(), HasAgentTurns: resp.GetHasAgentTurns(),
	}
	asked := &pb.GetChatTranscriptRequest{
		SessionId: req.GetSessionId(), AgentSessionId: req.GetAgentSessionId(),
		MaxMessages: req.GetMaxMessages(), ShouldIncludeActivity: req.GetShouldIncludeActivity(),
		ShouldFoldAgentTurns: req.GetShouldFoldAgentTurns(), AgentTurnsId: req.GetAgentTurnsId(),
	}
	for _, sum := range append([]uint64{t.hash(asked), t.hash(rest)}, hashes...) {
		_, _ = h.Write(binary.LittleEndian.AppendUint64(nil, sum))
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

func (t *transcriptChanges) hash(m proto.Message) uint64 {
	// A message that cannot be encoded could not be sent either.
	encoded, _ := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	return maphash.Bytes(t.seed, encoded)
}

func (t *transcriptChanges) remember(revision string, hashes []uint64) {
	if _, isKnown := t.answers[revision]; isKnown {
		return
	}
	if len(t.order) >= maxTranscriptAnswers {
		delete(t.answers, t.order[0])
		t.order = slices.Delete(t.order, 0, 1)
	}
	t.answers[revision] = hashes
	t.order = append(t.order, revision)
}

// keptMessages finds where now begins in held and how far the two then agree. A
// conversation grows at its end and is cut at its start, so this is nearly all of it.
func keptMessages(held, now []uint64) (dropped, kept int) {
	if len(now) == 0 {
		return 0, 0
	}
	dropped = slices.Index(held, now[0])
	if dropped < 0 {
		return 0, 0
	}
	for dropped+kept < len(held) && kept < len(now) && held[dropped+kept] == now[kept] {
		kept++
	}
	return dropped, kept
}

// lastPluginRead is what a waiting read last got from the agent's plugin, which
// is asked for it again only when the transcript may have changed.
type lastPluginRead struct {
	agentSessionID string
	resp           *pb.ReadTranscriptResponse
	// earlier holds, by handover, what the agents before recorded.
	earlier map[int64][]*pb.ChatMessage
	// hasPersonTurns is what every part of the chat is asked with; see
	// ReadTranscriptRequest.has_person_turns.
	hasPersonTurns bool
}

func (l *lastPluginRead) read(ctx context.Context, client agent.RunnerClient, req *pb.ReadTranscriptRequest) (*pb.ReadTranscriptResponse, error) {
	isSame := l.resp != nil && l.agentSessionID == req.GetAgentSessionId()
	if isSame {
		req.KnownRevision = l.resp.GetRevision()
	}
	resp, err := client.ReadTranscript(ctx, req)
	if err != nil {
		return nil, err
	}
	if isSame && resp.GetRevision() == req.GetKnownRevision() {
		return l.resp, nil
	}
	if resp.GetRevision() != "" {
		l.agentSessionID, l.resp = req.GetAgentSessionId(), resp
	}
	return resp, nil
}
