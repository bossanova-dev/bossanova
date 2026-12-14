package cloudrpc

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"
)

const (
	sealedCommandErrorFixedMessage  = "the command failed; its details are end-to-end encrypted for your verified devices"
	sealedCommandErrorTestOrgID     = "org-cmd-err"
	sealedCommandErrorTestCommandID = "cmd-42"
)

type sealedCommandErrorKeyReader struct {
	scopeID string
	key     []byte
}

func (r sealedCommandErrorKeyReader) Get(ref contentkey.KeyRef) ([]byte, bool) {
	if ref.ScopeID != r.scopeID {
		return nil, false
	}
	return bytes.Clone(r.key), true
}

type sealedCommandErrorOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu        sync.Mutex
	returnErr error
}

func (s *sealedCommandErrorOrchestrator) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.returnErr = err
}

func (s *sealedCommandErrorOrchestrator) currentErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.returnErr
}

func (s *sealedCommandErrorOrchestrator) ProxyStopSession(
	_ context.Context,
	_ *connect.Request[pb.ProxyStopSessionRequest],
) (*connect.Response[pb.ProxyStopSessionResponse], error) {
	return nil, s.currentErr()
}

func (s *sealedCommandErrorOrchestrator) ProxyCreateSession(
	_ context.Context,
	_ *connect.Request[pb.ProxyCreateSessionRequest],
	_ *connect.ServerStream[pb.ProxyCreateSessionResponse],
) error {
	return s.currentErr()
}

func newSealedCommandErrorTestDetail(t *testing.T, daemonText string, key []byte) *pb.SealedCommandError {
	t.Helper()
	sealed, err := envelope.Seal(
		&pb.SealedCommandError{CommandId: sealedCommandErrorTestCommandID, Error: daemonText},
		&pb.ContentKeyRef{
			ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
			ScopeId:    sealedCommandErrorTestOrgID,
			KeyVersion: 1,
		},
		[]string{"command_id"},
		bodyKeySealer{key: key},
	)
	if err != nil {
		t.Fatalf("seal SealedCommandError: %v", err)
	}
	return sealed
}

func newSealedCommandConnectError(t *testing.T, code connect.Code, message string, details ...proto.Message) *connect.Error {
	t.Helper()
	err := connect.NewError(code, errors.New(message))
	err.Meta().Set("X-Boss-Error-Meta", "preserved-value")
	for _, msg := range details {
		detail, dErr := connect.NewErrorDetail(msg)
		if dErr != nil {
			t.Fatalf("NewErrorDetail(%T): %v", msg, dErr)
		}
		err.AddDetail(detail)
	}
	return err
}

func TestSealedCommandErrorOpens_TerminalEncryption_AC297504(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	wrongKey := bytes.Repeat([]byte{0x99}, 32)

	handler := &sealedCommandErrorOrchestrator{}
	path, h := bossanovav1connect.NewOrchestratorServiceHandler(handler)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	extraDetail := &errdetails.ErrorInfo{Reason: "TEST_REASON", Domain: "bossanova.dev"}

	t.Run("unary call with key opens daemon text and preserves code metadata and details", func(t *testing.T) {
		sealedDetail := newSealedCommandErrorTestDetail(t, "worktree branch already exists", key)
		handler.setErr(newSealedCommandConnectError(t, connect.CodeFailedPrecondition, sealedCommandErrorFixedMessage, extraDetail, sealedDetail))

		client := NewRemote(server.URL, "token", nil)
		client.useSealedKeys(sealedCommandErrorKeyReader{scopeID: sealedCommandErrorTestOrgID, key: key})

		_, err := client.rpc.ProxyStopSession(t.Context(), connect.NewRequest(&pb.ProxyStopSessionRequest{
			Id: "sess-1",
		}))
		if err == nil {
			t.Fatal("expected error from ProxyStopSession")
		}
		var ce *connect.Error
		if !errors.As(err, &ce) {
			t.Fatalf("err = %T, want *connect.Error", err)
		}
		if ce.Code() != connect.CodeFailedPrecondition {
			t.Fatalf("code = %v, want %v", ce.Code(), connect.CodeFailedPrecondition)
		}
		if ce.Message() != "worktree branch already exists" {
			t.Fatalf("message = %q, want %q", ce.Message(), "worktree branch already exists")
		}
		if !connect.IsWireError(ce) {
			t.Fatal("expected wire error flag to be preserved")
		}
		if got := ce.Meta().Get("X-Boss-Error-Meta"); got != "preserved-value" {
			t.Fatalf("meta X-Boss-Error-Meta = %q, want %q", got, "preserved-value")
		}
		if len(ce.Details()) != 2 {
			t.Fatalf("details len = %d, want 2", len(ce.Details()))
		}
		val, dErr := ce.Details()[0].Value()
		if dErr != nil {
			t.Fatalf("detail[0].Value(): %v", dErr)
		}
		info, ok := val.(*errdetails.ErrorInfo)
		if !ok || info.GetReason() != "TEST_REASON" {
			t.Fatalf("detail[0] = %#v, want ErrorInfo TEST_REASON", val)
		}
	})

	t.Run("streaming receive with key opens daemon text and preserves code", func(t *testing.T) {
		sealedDetail := newSealedCommandErrorTestDetail(t, "claude binary not found on PATH", key)
		handler.setErr(newSealedCommandConnectError(t, connect.CodeUnavailable, sealedCommandErrorFixedMessage, sealedDetail))

		client := NewRemote(server.URL, "token", nil)
		readySealing{org: sealedCommandErrorTestOrgID, key: key, repos: []string{"repo-1"}}.install(client)

		stream, err := client.rpc.ProxyCreateSession(t.Context(), connect.NewRequest(&pb.ProxyCreateSessionRequest{
			DaemonId: "d-1",
			RepoId:   "repo-1",
		}))
		if err != nil {
			t.Fatalf("ProxyCreateSession open stream: %v", err)
		}
		defer func() { _ = stream.Close() }()
		for stream.Receive() {
		}
		err = stream.Err()
		if err == nil {
			t.Fatal("expected stream error")
		}
		var ce *connect.Error
		if !errors.As(err, &ce) {
			t.Fatalf("stream err = %T, want *connect.Error", err)
		}
		if ce.Code() != connect.CodeUnavailable {
			t.Fatalf("code = %v, want %v", ce.Code(), connect.CodeUnavailable)
		}
		if ce.Message() != "claude binary not found on PATH" {
			t.Fatalf("message = %q, want %q", ce.Message(), "claude binary not found on PATH")
		}
		if !connect.IsWireError(ce) {
			t.Fatal("expected wire error flag to be preserved on stream error")
		}
		if got := ce.Meta().Get("X-Boss-Error-Meta"); got != "preserved-value" {
			t.Fatalf("meta X-Boss-Error-Meta = %q, want %q", got, "preserved-value")
		}
		if len(ce.Details()) != 1 {
			t.Fatalf("details len = %d, want 1", len(ce.Details()))
		}
	})

	t.Run("NotFound strips leading not found prefix and non-NotFound preserves it", func(t *testing.T) {
		cases := []struct {
			name       string
			code       connect.Code
			daemonText string
			wantMsg    string
		}{
			{
				name:       "NotFound strips prefix",
				code:       connect.CodeNotFound,
				daemonText: "not found: session s-99",
				wantMsg:    "session s-99",
			},
			{
				name:       "non-NotFound keeps prefix",
				code:       connect.CodeAborted,
				daemonText: "not found: session s-99",
				wantMsg:    "not found: session s-99",
			},
			{
				name:       "NotFound with only prefix keeps fixed message",
				code:       connect.CodeNotFound,
				daemonText: "not found: ",
				wantMsg:    sealedCommandErrorFixedMessage,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sealedDetail := newSealedCommandErrorTestDetail(t, tc.daemonText, key)
				handler.setErr(newSealedCommandConnectError(t, tc.code, sealedCommandErrorFixedMessage, sealedDetail))

				client := NewRemote(server.URL, "token", nil)
				client.useSealedKeys(sealedCommandErrorKeyReader{scopeID: sealedCommandErrorTestOrgID, key: key})

				_, err := client.rpc.ProxyStopSession(t.Context(), connect.NewRequest(&pb.ProxyStopSessionRequest{
					Id: "sess-1",
				}))
				var ce *connect.Error
				if !errors.As(err, &ce) {
					t.Fatalf("err = %T, want *connect.Error", err)
				}
				if ce.Code() != tc.code {
					t.Fatalf("code = %v, want %v", ce.Code(), tc.code)
				}
				if ce.Message() != tc.wantMsg {
					t.Fatalf("message = %q, want %q", ce.Message(), tc.wantMsg)
				}
			})
		}
	})

	t.Run("without key or on opening failure keeps fixed message and code", func(t *testing.T) {
		sealedDetail := newSealedCommandErrorTestDetail(t, "secret daemon failure", key)
		tamperedDetail := proto.CloneOf(sealedDetail)
		tamperedDetail.CommandId = "cmd-other"

		cases := []struct {
			name   string
			reader contentKeyReader
			detail *pb.SealedCommandError
		}{
			{
				name:   "no key reader",
				reader: nil,
				detail: sealedDetail,
			},
			{
				name:   "wrong key",
				reader: sealedCommandErrorKeyReader{scopeID: sealedCommandErrorTestOrgID, key: wrongKey},
				detail: sealedDetail,
			},
			{
				name:   "missing org key",
				reader: sealedCommandErrorKeyReader{scopeID: "org-different", key: key},
				detail: sealedDetail,
			},
			{
				name:   "AAD mismatch on command_id",
				reader: sealedCommandErrorKeyReader{scopeID: sealedCommandErrorTestOrgID, key: key},
				detail: tamperedDetail,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				handler.setErr(newSealedCommandConnectError(t, connect.CodeAborted, sealedCommandErrorFixedMessage, tc.detail))

				client := NewRemote(server.URL, "token", nil)
				if tc.reader != nil {
					client.useSealedKeys(tc.reader)
				}

				_, err := client.rpc.ProxyStopSession(t.Context(), connect.NewRequest(&pb.ProxyStopSessionRequest{
					Id: "sess-1",
				}))
				var ce *connect.Error
				if !errors.As(err, &ce) {
					t.Fatalf("err = %T, want *connect.Error", err)
				}
				if ce.Code() != connect.CodeAborted {
					t.Fatalf("code = %v, want %v", ce.Code(), connect.CodeAborted)
				}
				if ce.Message() != sealedCommandErrorFixedMessage {
					t.Fatalf("message = %q, want fixed message %q", ce.Message(), sealedCommandErrorFixedMessage)
				}
			})
		}
	})

	t.Run("non-sealed ConnectError and unsealed SealedCommandError detail stay unchanged", func(t *testing.T) {
		cases := []struct {
			name    string
			err     *connect.Error
			wantMsg string
		}{
			{
				name:    "plain ConnectError without SealedCommandError detail",
				err:     newSealedCommandConnectError(t, connect.CodePermissionDenied, "plain refusal", extraDetail),
				wantMsg: "plain refusal",
			},
			{
				name: "unsealed SealedCommandError detail cannot override message",
				err: newSealedCommandConnectError(t, connect.CodeAborted, sealedCommandErrorFixedMessage, &pb.SealedCommandError{
					CommandId: sealedCommandErrorTestCommandID,
					Error:     "spoofed plaintext override",
				}),
				wantMsg: sealedCommandErrorFixedMessage,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				handler.setErr(tc.err)

				client := NewRemote(server.URL, "token", nil)
				client.useSealedKeys(sealedCommandErrorKeyReader{scopeID: sealedCommandErrorTestOrgID, key: key})

				_, err := client.rpc.ProxyStopSession(t.Context(), connect.NewRequest(&pb.ProxyStopSessionRequest{
					Id: "sess-1",
				}))
				var ce *connect.Error
				if !errors.As(err, &ce) {
					t.Fatalf("err = %T, want *connect.Error", err)
				}
				if ce.Code() != tc.err.Code() {
					t.Fatalf("code = %v, want %v", ce.Code(), tc.err.Code())
				}
				if ce.Message() != tc.wantMsg {
					t.Fatalf("message = %q, want %q", ce.Message(), tc.wantMsg)
				}
			})
		}
	})
}
