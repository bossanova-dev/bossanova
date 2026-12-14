package cloudrpc

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/daemonrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	// daemonOpenTimeout bounds one OpenSealedBody call, so a wedged daemon
	// costs a sealed row its placeholder rather than hanging the CLI or TUI.
	daemonOpenTimeout = 2 * time.Second
	// daemonOpenBackoff is how long the opener stops asking after the daemon
	// refuses this process as a whole, so a list of sealed sessions pays for
	// one failure instead of one per row.
	daemonOpenBackoff = 30 * time.Second
)

// NewLocalRemote is NewRemote for the boss CLI and TUI: its cloud requests are
// signed by, and its sealed bodies opened and sealed by, the daemon this CLI's
// profile selects. Without a reachable daemon, sealed responses read as the
// placeholder and outbound sealed commands are refused before they are sent.
func NewLocalRemote(baseURL, token string) *RemoteClient {
	client := NewRemote(baseURL, token, LocalDeviceSigningTransport(baseURL))
	client.sealed.useSessionClient(client.rpc)
	local := sync.OnceValue(localDaemonClient)
	client.sealed.useFallback(newDaemonSealedOpener(func() sealedBodyOpener {
		if d := local(); d != nil {
			return d
		}
		return nil
	}))
	client.useViewerCommandSigner(&lazyViewerCommandSigner{dial: func() localViewerCommandSigner {
		if d := local(); d != nil {
			return d
		}
		return nil
	}})
	return client
}

func (s *sealedInterceptor) useFallback(opener sealedOpener) {
	s.fallback.Store(&opener)
}

type sealedBodyOpener interface {
	OpenSealedBody(context.Context, *pb.OpenSealedBodyRequest) (*pb.OpenSealedBodyResponse, error)
	SealBody(context.Context, *pb.SealBodyRequest) (*pb.SealBodyResponse, error)
	HashOrganizationNoteTags(context.Context, *pb.HashOrganizationNoteTagsRequest) (*pb.HashOrganizationNoteTagsResponse, error)
}

// localDaemonClient resolves the profile's daemon socket. It runs once, on the
// first sealed body, so a CLI that never meets one never touches the socket.
func localDaemonClient() *daemonrpc.LocalClient {
	socket, err := daemonrpc.DefaultSocketPath()
	if err != nil {
		return nil
	}
	return daemonrpc.NewLocal(socket)
}

// daemonSealedOpener asks the local daemon, which holds this machine's content
// keys, to open sealed bodies; the keys never enter the CLI process.
type daemonSealedOpener struct {
	client  func() sealedBodyOpener
	timeout time.Duration
	backoff time.Duration
	now     func() time.Time

	mu      sync.Mutex
	retryAt time.Time
}

func newDaemonSealedOpener(dial func() sealedBodyOpener) *daemonSealedOpener {
	return &daemonSealedOpener{client: sync.OnceValue(dial), timeout: daemonOpenTimeout, backoff: daemonOpenBackoff, now: time.Now}
}

func (d *daemonSealedOpener) openSealed(ctx context.Context, body *pb.SealedBody, aad []byte) ([]byte, bool) {
	if d.backingOff() {
		return nil, false
	}
	client := d.client()
	if client == nil {
		return nil, false
	}
	callCtx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	response, err := client.OpenSealedBody(callCtx, &pb.OpenSealedBodyRequest{Body: body, HeaderAad: aad})
	if err != nil {
		if refusesEveryBody(err) && ctx.Err() == nil {
			d.backOff()
		}
		return nil, false
	}
	return response.GetPlaintext(), true
}

func (d *daemonSealedOpener) sealBody(ctx context.Context, orgID string, aad, plaintext []byte, idempotencyKey string) (*pb.SealedBody, bool, error) {
	client := d.client()
	if client == nil {
		return nil, false, errCannotSeal(errDaemonUnavailable)
	}
	callCtx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	response, err := client.SealBody(callCtx, &pb.SealBodyRequest{
		OrganizationId: orgID,
		HeaderAad:      aad,
		Plaintext:      plaintext,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return nil, false, daemonCannotSeal(ctx, err)
	}
	if response.GetIsLegacy() {
		return nil, true, nil
	}
	if response.GetBody() == nil {
		return nil, false, connect.NewError(connect.CodeInternal, errors.New("local daemon returned empty sealed body"))
	}
	return response.GetBody(), false, nil
}

func (d *daemonSealedOpener) hashOrganizationNoteTags(ctx context.Context, orgID string, tags []string, isFilter bool) ([]string, bool, error) {
	client := d.client()
	if client == nil {
		return nil, false, errCannotSeal(errDaemonUnavailable)
	}
	callCtx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	response, err := client.HashOrganizationNoteTags(callCtx, &pb.HashOrganizationNoteTagsRequest{
		OrganizationId: orgID,
		Tags:           tags,
		IsFilter:       isFilter,
	})
	if err != nil {
		return nil, false, daemonCannotSeal(ctx, err)
	}
	if response.GetIsLegacy() {
		return nil, true, nil
	}
	return response.GetTagHashes(), false, nil
}

// refusesEveryBody reports whether err says nothing about this body in
// particular: an unreachable, older or keyless daemon, or a caller it refuses.
func refusesEveryBody(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeNotFound, connect.CodeInvalidArgument:
		return false
	default:
		return true
	}
}

func (d *daemonSealedOpener) backingOff() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.now().Before(d.retryAt)
}

func (d *daemonSealedOpener) backOff() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.retryAt = d.now().Add(d.backoff)
}
