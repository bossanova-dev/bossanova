// Package sessionmove moves a session between two computers of one person: its
// branch, uncommitted files and conversations. Each computer runs its own
// daemon; they talk through bosso, which carries sealed messages it cannot
// read.
//
// The computer that has the session leads (Sender), and the other one answers
// (Receiver). At every moment at most one of them may run the session: the
// sender stops it before it packs, and gives it up for good only by the last
// message, which it repeats until it has an answer.
package sessionmove

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

// messageLife bounds how old a message may be, against one that is played back.
// It is generous because it compares the clocks of two computers.
const messageLife = 10 * time.Minute

var peerIdentityFields = []string{"from_daemon_id", "to_daemon_id", "message_id"}

// ErrNoKey means this computer cannot write to the person's others yet.
var ErrNoKey = errors.New("this computer can't talk to your other computers yet; sign in to Bossanova Cloud on both")

var errUnreadable = errors.New("the message is not from one of your computers")

// ContentKeys gives the person's own content key, which only their devices hold.
type ContentKeys interface {
	UserSealingKey() (key []byte, ref contentkey.KeyRef, legacy, ok bool)
	Key(ref contentkey.KeyRef) ([]byte, bool)
}

// Relay carries a sealed message to the daemon it names and returns the answer.
type Relay interface {
	RelayPeerMessage(ctx context.Context, msg *pb.PeerMessage) (*pb.PeerMessage, error)
}

// Peer writes to the person's other computers, and reads what they write.
type Peer struct {
	DaemonID string
	Keys     ContentKeys
	Relay    Relay
	now      func() time.Time

	mu sync.Mutex
	// answered has the messages of the last while, and when each may be forgotten.
	answered map[string]time.Time
}

// isRepeated reports whether the message was answered before. A computer that
// asks again writes a new one, so only the cloud can repeat one: an old "go"
// could otherwise bring back a session that has moved on.
func (p *Peer) isRepeated(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.time()
	for known, until := range p.answered {
		if now.After(until) {
			delete(p.answered, known)
		}
	}
	if _, ok := p.answered[id]; ok {
		return true
	}
	if p.answered == nil {
		p.answered = map[string]time.Time{}
	}
	// One may come from a clock that is ahead by messageLife.
	p.answered[id] = now.Add(2 * messageLife)
	return false
}

func (p *Peer) time() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// Ask sends req to another computer and returns its answer.
func (p *Peer) Ask(ctx context.Context, daemonID string, req *pb.PeerRequest) (*pb.PeerAnswer, error) {
	id, err := sqlutil.NewID()
	if err != nil {
		return nil, err
	}
	sealed, err := p.seal(&pb.PeerMessage{FromDaemonId: p.DaemonID, ToDaemonId: daemonID, MessageId: id, Request: req})
	if err != nil {
		return nil, err
	}
	reply, err := p.Relay.RelayPeerMessage(ctx, sealed)
	if err != nil {
		return nil, err
	}
	opened, err := p.open(reply)
	if err != nil {
		return nil, err
	}
	if opened.GetFromDaemonId() != daemonID || opened.GetToDaemonId() != p.DaemonID || opened.GetMessageId() != id || opened.GetAnswer() == nil {
		return nil, errUnreadable
	}
	return opened.GetAnswer(), nil
}

// Answer opens a message from another computer and seals what handle says to it.
func (p *Peer) Answer(ctx context.Context, msg *pb.PeerMessage, handle func(ctx context.Context, from string, req *pb.PeerRequest) *pb.PeerAnswer) (*pb.PeerMessage, error) {
	opened, err := p.open(msg)
	if err != nil {
		return nil, err
	}
	if opened.GetToDaemonId() != p.DaemonID || opened.GetFromDaemonId() == "" || opened.GetRequest() == nil || p.isRepeated(opened.GetMessageId()) {
		return nil, errUnreadable
	}
	return p.seal(&pb.PeerMessage{
		FromDaemonId: p.DaemonID, ToDaemonId: opened.GetFromDaemonId(), MessageId: opened.GetMessageId(),
		Answer: handle(ctx, opened.GetFromDaemonId(), opened.GetRequest()),
	})
}

func (p *Peer) seal(msg *pb.PeerMessage) (*pb.PeerMessage, error) {
	msg.SentAt = timestamppb.New(p.time())
	key, ref, _, ok := p.Keys.UserSealingKey()
	defer clear(key)
	if !ok {
		return nil, ErrNoKey
	}
	sealed, err := envelope.Seal[pb.PeerMessage](msg, &pb.ContentKeyRef{
		ScopeKind: pb.ContentKeyScope(ref.ScopeKind), ScopeId: ref.ScopeID, KeyVersion: ref.Version,
	}, peerIdentityFields, bodyCipher{key: key})
	if err != nil {
		return nil, fmt.Errorf("seal a message to another computer: %w", err)
	}
	return sealed, nil
}

func (p *Peer) open(msg *pb.PeerMessage) (*pb.PeerMessage, error) {
	ref := keyRef(msg.GetSealedBody().GetKeyRef())
	// Only the person's own key says that it comes from one of their computers.
	if !ref.Valid() || ref.ScopeKind != contentkey.ScopeUser {
		return nil, errUnreadable
	}
	key, ok := p.Keys.Key(ref)
	defer clear(key)
	if !ok {
		return nil, ErrNoKey
	}
	opened, err := envelope.Open[pb.PeerMessage](msg, peerIdentityFields, bodyCipher{key: key})
	if err != nil {
		return nil, errUnreadable
	}
	if age := p.time().Sub(opened.GetSentAt().AsTime()); age > messageLife || age < -messageLife {
		return nil, errors.New("the clocks of your two computers are more than 10 minutes apart")
	}
	return opened, nil
}

func keyRef(ref *pb.ContentKeyRef) contentkey.KeyRef {
	return contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()}
}

type bodyCipher struct{ key []byte }

func (c bodyCipher) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	sealed, err := contentkey.Seal(c.key, keyRef(ref), aad, body)
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{KeyRef: proto.CloneOf(ref), Salt: sealed.Salt, Ciphertext: sealed.Ciphertext}, nil
}

func (c bodyCipher) Open(body *pb.SealedBody, aad []byte) ([]byte, error) {
	return contentkey.Open(c.key, contentkey.Sealed{Ref: keyRef(body.GetKeyRef()), Salt: body.GetSalt(), Ciphertext: body.GetCiphertext()}, aad)
}
