package freetier

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRefusalReadsOnlyTheTypedMachineLimit(t *testing.T) {
	limit := connect.NewError(connect.CodeResourceExhausted, errors.New("full"))
	detail, err := connect.NewErrorDetail(&pb.DaemonLimitExceeded{MaxDaemonCount: 2, DaemonCount: 2})
	if err != nil {
		t.Fatal(err)
	}
	limit.AddDetail(detail)

	got, ok := Refusal(fmt.Errorf("register: %w", limit))
	if !ok || got.GetMaxDaemonCount() != 2 {
		t.Fatalf("Refusal(limit) = %v, %v; want the carried detail", got, ok)
	}
	for name, other := range map[string]error{
		"nil":                nil,
		"plain":              errors.New("full"),
		"another exhaustion": connect.NewError(connect.CodeResourceExhausted, errors.New("quota")),
	} {
		if _, ok := Refusal(other); ok {
			t.Errorf("Refusal(%s) = true, want false", name)
		}
	}
}

func TestRefusedMessageNamesTheServersLimit(t *testing.T) {
	if got := RefusedMessage(3); !strings.HasPrefix(got, "Free covers 3 machines.") {
		t.Errorf("RefusedMessage(3) = %q", got)
	}
	if got := RefusedMessage(0); !strings.HasPrefix(got, "Free covers 2 machines.") {
		t.Errorf("RefusedMessage(0) = %q, want the default limit", got)
	}
}

// The Mac app cannot import this package, so it is tested against the same
// fixture.
func TestRefusedMessageMatchesTheSharedFixture(t *testing.T) {
	want, err := os.ReadFile("testdata/refused_message.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := RefusedMessage(2); got != string(want) {
		t.Errorf("RefusedMessage(2) = %q, want %q", got, want)
	}
}
