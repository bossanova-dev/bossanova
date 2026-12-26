package upstream

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"

	"connectrpc.com/connect"
)

// ErrSignedOut is what a request to the orchestrator fails with when the daemon
// is signed out, or has no credential to send.
var ErrSignedOut = errors.New("signed out; run boss login to reconnect")

// signInState says whether the daemon is signed in. It is guarded by the
// SessionTokenHolder's mutex. The zero value is signed in.
type signInState struct {
	signedOut bool
	// session ends at SignOut. Nil until first read.
	session context.Context
	end     context.CancelCauseFunc
}

func (h *SessionTokenHolder) sessionLocked() context.Context {
	if h.signIn.session == nil {
		h.signIn.session, h.signIn.end = context.WithCancelCause(context.Background())
	}
	return h.signIn.session
}

// Session returns the context of the current sign-in. SignOut ends it, and
// while signed out it has already ended.
func (h *SessionTokenHolder) Session() context.Context {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessionLocked()
}

// SignOut drops the session token and ends everything done under it: every
// request in flight through a SignInTransport, the streams included. Until
// SignIn the holder takes no token and the transport sends nothing. It returns
// the token it dropped, empty when there was none, for the caller to revoke.
func (h *SessionTokenHolder) SignOut() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessionLocked()
	dropped := h.tok
	h.signIn.signedOut = true
	h.tok = ""
	h.signIn.end(ErrSignedOut)
	return dropped
}

// SignIn lets the daemon register and send again after a SignOut.
func (h *SessionTokenHolder) SignIn() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.signIn.signedOut {
		h.signIn = signInState{}
	}
}

// SetForSession stores tok unless the sign-in it was obtained under has ended,
// so a registration that finishes after a logout cannot put a token back.
func (h *SessionTokenHolder) SetForSession(session context.Context, tok string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if session.Err() != nil {
		return false
	}
	h.tok = tok
	if tok != "" {
		h.lastSetAt = h.now()
	}
	return true
}

// SignInTransport sends the daemon's requests only while it is signed in and
// they carry a credential. SignOut cancels the ones in flight and closes every
// connection, so nothing more reaches the orchestrator, not even a keepalive.
type SignInTransport struct {
	tokens *SessionTokenHolder
	next   http.RoundTripper

	mu sync.Mutex
	// watched is the sign-in whose end already closes the connections.
	watched context.Context
}

// NewSignInTransport wraps next for the sign-in tokens holds.
func NewSignInTransport(tokens *SessionTokenHolder, next http.RoundTripper) *SignInTransport {
	return &SignInTransport{tokens: tokens, next: next}
}

// RoundTrip implements http.RoundTripper.
func (t *SignInTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	session := t.tokens.Session()
	if session.Err() != nil {
		return nil, refuse(req, connect.CodeFailedPrecondition)
	}
	if strings.TrimSpace(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer")) == "" {
		// The code bosso would answer with, so the stream loops treat it as before.
		return nil, refuse(req, connect.CodeUnauthenticated)
	}
	t.watch(session)
	ctx, cancel := context.WithCancelCause(req.Context())
	stop := context.AfterFunc(session, func() { cancel(ErrSignedOut) })
	release := sync.OnceFunc(func() {
		stop()
		cancel(nil)
	})
	resp, err := t.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		release()
		if session.Err() != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.Join(ErrSignedOut, err))
		}
		return nil, err
	}
	resp.Body = &signInBody{ReadCloser: resp.Body, release: release}
	return resp, nil
}

// refuse closes the request, as RoundTrip must, and reports it unsent.
func refuse(req *http.Request, code connect.Code) error {
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return connect.NewError(code, ErrSignedOut)
}

func (t *SignInTransport) watch(session context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.watched != session {
		t.watched = session
		context.AfterFunc(session, t.CloseConnections)
	}
}

// CloseConnections closes the wrapped transport's connections, busy ones too.
func (t *SignInTransport) CloseConnections() { closeTransportConnections(t.next) }

// CloseIdleConnections closes the wrapped transport's idle connections.
func (t *SignInTransport) CloseIdleConnections() { closeTransportIdleConnections(t.next) }

// Redial replaces the wrapped transport's connection pool, when it has one.
func (t *SignInTransport) Redial() {
	if redialer, ok := t.next.(interface{ Redial() }); ok {
		redialer.Redial()
	}
}

// signInBody releases a request's sign-in watch when its response ends. A
// stream's caller does not always close the body, so a failed read counts too.
type signInBody struct {
	io.ReadCloser
	release func()
}

func (b *signInBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.release()
	}
	return n, err
}

func (b *signInBody) Close() error {
	err := b.ReadCloser.Close()
	b.release()
	return err
}
