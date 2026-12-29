package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/rs/zerolog/log"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/config"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/sessionmove"
	"github.com/recurser/bossd/api/upstream"
)

const (
	// peerCallTimeout bounds one message to another computer and its answer.
	peerCallTimeout = 45 * time.Second
	xcodeTimeout    = 10 * time.Second
)

// peerRelay sends messages for other computers through bosso.
type peerRelay struct {
	client bossanovav1connect.OrchestratorServiceClient
	token  func() string
}

func (r peerRelay) RelayPeerMessage(ctx context.Context, msg *pb.PeerMessage) (*pb.PeerMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, peerCallTimeout)
	defer cancel()
	req := connect.NewRequest(&pb.RelayPeerMessageRequest{Message: msg})
	req.Header().Set("Authorization", "Bearer "+r.token())
	resp, err := r.client.RelayPeerMessage(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetAnswer(), nil
}

// noPeers is what a computer that is not signed in to the cloud has.
type noPeers struct{}

func (noPeers) RelayPeerMessage(context.Context, *pb.PeerMessage) (*pb.PeerMessage, error) {
	return nil, errors.New("not signed in to the cloud")
}

func (noPeers) UserSealingKey() ([]byte, contentkey.KeyRef, bool, bool) {
	return nil, contentkey.KeyRef{}, false, false
}

func (noPeers) Key(contentkey.KeyRef) ([]byte, bool) { return nil, false }

// moveHost adds to the server's part what only the daemon's wiring can do.
type moveHost struct {
	server.MoveHost
	w *daemonWiring
}

var _ sessionmove.Host = moveHost{}

// Arrived makes a session that was written straight into the database known.
func (h moveHost) Arrived(ctx context.Context, sessionID string) {
	chats, err := h.w.agentChats.ListBySession(ctx, sessionID)
	if err != nil {
		log.Warn().Err(err).Str("session", sessionID).Msg("list the chats of a session that arrived failed")
	}
	h.Changed(ctx, sessionID)
	for _, chat := range chats {
		h.w.agentChats.OnChange(upstream.ChatChangeCreated, chat)
	}
}

// wireSessionMoves lets sessions go to and come from the person's other
// computers. It is there without the cloud too, for one that was on its way out
// when the person signed out: that one must not run here.
func (w *daemonWiring) wireSessionMoves() {
	peer := &sessionmove.Peer{DaemonID: w.persistedDaemonID, Keys: noPeers{}, Relay: noPeers{}}
	if w.peerRelay != nil && w.contentKeys != nil {
		peer.Keys, peer.Relay = w.contentKeys, w.peerRelay
	}
	w.sessionMover = sessionmove.New(w.pollerCtx, sessionmove.Config{
		Peer: peer, Host: moveHost{MoveHost: server.MoveHost{Server: w.srv}, w: w}, Agents: server.MoveAgents{Server: w.srv},
		Moves: w.sessionMoves, Rows: w.sessionRows, Sessions: w.rawSessions, Repos: w.repos,
		Chats: w.agentChats, Handovers: w.chatHandovers, Worktrees: w.worktrees,
		Dir: filepath.Join(w.appDataDir, "session-moves"), ComputerName: w.computerName, HasXcode: sync.OnceValue(hasXcode),
		Standby: standby,
		Logger:  log.Logger.With().Str("component", "session-moves").Logger(),
	})
	w.srv.SetSessionMover(w.sessionMover)
	w.lifecycle.SetSessionMoves(w.sessionMover)
	w.streamBus.SetFilter(w.isStillHere)
}

// isStillHere leaves out what this computer says about a session another one
// speaks for.
func (w *daemonWiring) isStillHere(ev upstream.StreamEvent) bool {
	switch {
	case ev.Session != nil && ev.Session.Kind != pb.SessionDelta_KIND_DELETED:
		return !w.sessionMover.HasLeft(context.Background(), ev.Session.Session.GetId())
	case ev.Chat != nil && ev.Chat.Kind != pb.ChatDelta_KIND_DELETED:
		return !w.sessionMover.HasLeft(context.Background(), ev.Chat.Chat.GetSessionId())
	default:
		return true
	}
}

// withoutLeft drops the items of sessions another computer speaks for.
func withoutLeft[T any](ctx context.Context, w *daemonWiring, items []T, sessionID func(T) string) []T {
	if w.sessionMover == nil {
		return items
	}
	return slices.DeleteFunc(items, func(item T) bool { return w.sessionMover.HasLeft(ctx, sessionID(item)) })
}

func (w *daemonWiring) runSessionMoves() {
	w.sessionMover.Resume(w.pollerCtx)
	w.sessionMover.Run(w.pollerCtx)
	w.sessionMover.Wait()
}

// standby reads what the person chose, live, for when this computer sleeps.
func standby() sessionmove.Standby {
	settings, err := config.Load()
	if err != nil {
		log.Warn().Err(err).Msg("read where sessions go when this computer sleeps failed")
		return sessionmove.Standby{}
	}
	sleep := settings.SleepMove
	return sessionmove.Standby{DaemonID: sleep.DaemonID, ShouldKeepCopy: sleep.KeepsCopy(), ShouldComeBack: sleep.ComeBack}
}

func hasXcode() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), xcodeTimeout)
	defer cancel()
	// The command line tools alone have xcodebuild too, and it fails.
	return exec.CommandContext(ctx, "xcodebuild", "-version").Run() == nil
}
