package upstream

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog"
)

func machineLimitError(t testing.TB) error {
	err := connect.NewError(connect.CodeResourceExhausted, errors.New("the free plan covers 2 machines"))
	detail, detailErr := connect.NewErrorDetail(&pb.DaemonLimitExceeded{MaxDaemonCount: 2, DaemonCount: 2})
	if detailErr != nil {
		t.Error(detailErr)
		return err
	}
	err.AddDetail(detail)
	return err
}

// machineLimitStream is bosso refusing the machine after it reads the snapshot.
type machineLimitStream struct{ err error }

func (machineLimitStream) Send(*pb.DaemonEvent) error { return nil }

func (s machineLimitStream) Receive() (*pb.OrchestratorCommand, error) { return nil, s.err }

func (machineLimitStream) CloseRequest() error { return nil }

// admittedStream stays open until the client goes away.
type admittedStream struct{ done <-chan struct{} }

func (admittedStream) Send(*pb.DaemonEvent) error { return nil }

func (s admittedStream) Receive() (*pb.OrchestratorCommand, error) {
	<-s.done
	return nil, context.Canceled
}

func (admittedStream) CloseRequest() error { return nil }

func withLimitRefusals(n int, err error) wedgeOpt {
	return func(o *wedgeOpener) { o.limitRefusals, o.limitError = n, err }
}

func TestStreamMachineLimitRetriesSlowlyAndRecovers(t *testing.T) {
	h := newWedgeHarness(t, nil, withLimitRefusals(2, machineLimitError(t)))

	h.awaitAttempt()
	if got := h.client.AuthSnapshot(); got.MaxDaemonCount != 2 || !got.AuthFailingSince.IsZero() {
		t.Fatalf("snapshot after a refusal = %+v, want the limit of 2 and no auth failure", got)
	}
	// Short of the interval the loop stays parked: no new attempt.
	h.clock.Advance(machineLimitRetryInterval - time.Second)
	if h.clock.Pending() == 0 || len(h.opener.openCh) != 0 {
		t.Fatal("the daemon asked again before the slow retry interval")
	}
	h.clock.Advance(time.Second)
	h.awaitAttempt()
	if got := strings.Count(h.logs.String(), `"level":"warn"`); got != 1 {
		t.Fatalf("warnings after two refusals = %d, want 1; logs=%s", got, h.logs.String())
	}

	// A place frees up: the next attempt is admitted and stays open.
	h.clock.Advance(machineLimitRetryInterval)
	<-h.opener.openCh
	waitForTimerAtLeast(h.clock, time.Millisecond, 10*time.Second)
	h.clock.Advance(streamAuthSustainedFor)
	if got := h.client.AuthSnapshot(); got.MaxDaemonCount != 0 {
		t.Fatalf("snapshot after admission = %+v, want no limit", got)
	}
}

// A machine the cloud never issued a token is rejected as unauthenticated, and
// only re-registering says why.
func TestStreamMachineLimitIsNotAnAuthWedge(t *testing.T) {
	h := newWedgeHarness(t, func(cfg *StreamClientConfig) {
		cfg.ReRegister = func(context.Context) (string, error) { return "", machineLimitError(t) }
	}, withRejectOnReceive())

	for range 3 {
		h.awaitAttempt()
		if got := h.client.AuthSnapshot(); got.MaxDaemonCount != 2 || !got.AuthFailingSince.IsZero() {
			t.Fatalf("snapshot = %+v, want the limit of 2 and no auth failure", got)
		}
		h.clock.Advance(machineLimitRetryInterval)
	}
	if logs := h.logs.String(); countAuthEscalations(logs) != 0 || strings.Count(logs, `"level":"warn"`) != 1 {
		t.Fatalf("want one waiting warning and no auth escalation; logs=%s", logs)
	}
}

func TestRegistrarHoldsAMachineLimitRefusal(t *testing.T) {
	calls := 0
	refusal := machineLimitError(t)
	r := NewRegistrar(func(context.Context) (string, error) {
		calls++
		return "", refusal
	}, NewAuthState(), zerolog.Nop())
	now := time.Unix(1_700_000_000, 0)
	r.now = func() time.Time { return now }

	for range 3 {
		if _, err := r.Reregister(context.Background()); !errors.Is(err, refusal) {
			t.Fatalf("Reregister = %v, want the refusal", err)
		}
	}
	if calls != 1 {
		t.Fatalf("registrations while held = %d, want 1", calls)
	}
	now = now.Add(machineLimitRegisterHold)
	_, _ = r.Reregister(context.Background())
	_, _ = r.RegisterAfterLogin(context.Background())
	if calls != 3 {
		t.Fatalf("registrations after the hold and a login = %d, want 3", calls)
	}
}
