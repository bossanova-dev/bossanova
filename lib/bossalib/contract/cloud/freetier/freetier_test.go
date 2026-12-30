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
	for _, tc := range []struct {
		limit  int32
		holder string
		want   string
	}{
		{1, "studio-mac", "Free covers 1 computer, and studio-mac has the place."},
		{1, "", "Free covers 1 computer, and another one has the place."},
		{3, "studio-mac", "Free covers 3 computers, and others have the places."},
		{0, "", "Free covers 1 computer, and another one has the place."},
	} {
		if got := RefusedMessage(tc.limit, tc.holder); !strings.HasPrefix(got, tc.want+" ") {
			t.Errorf("RefusedMessage(%d, %q) = %q", tc.limit, tc.holder, got)
		}
	}
}

// The whole sentence, as the CLI prints it.
func TestRefusedMessageMatchesTheSharedFixture(t *testing.T) {
	want, err := os.ReadFile("testdata/refused_message.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := RefusedMessage(1, "studio-mac"); got != string(want) {
		t.Errorf("RefusedMessage(1) = %q, want %q", got, want)
	}
}
