package upstream

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/rs/zerolog"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

type waitingRoster struct {
	syncs int
	wait  deviceroster.ApprovalWait
}

func (r *waitingRoster) RequestSync()                            { r.syncs++ }
func (r *waitingRoster) RecordJoinRequest(string)                {}
func (r *waitingRoster) ApprovalWait() deviceroster.ApprovalWait { return r.wait }

func TestStreamRefusalOfUnapprovedDeviceRequestsJoinAndSaysWhy(t *testing.T) {
	refusal := connect.NewError(connect.CodePermissionDenied, errors.New("verified roster device required"))
	detail, err := connect.NewErrorDetail(&errdetails.ErrorInfo{Reason: "DEVICE_NOT_APPROVED", Domain: "bossanova.dev"})
	if err != nil {
		t.Fatal(err)
	}
	refusal.AddDetail(detail)
	var out bytes.Buffer
	roster := &waitingRoster{wait: deviceroster.ApprovalWait{State: deviceroster.ApprovalWaiting, RequestID: "req", Code: "123456"}}
	c := &StreamClient{logger: zerolog.New(&out), deviceRoster: roster}

	c.noteDeviceNotApproved(refusal, time.Second)
	c.noteDeviceNotApproved(refusal, time.Second)

	if roster.syncs != 2 {
		t.Fatalf("roster syncs = %d, want one per refusal", roster.syncs)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"level":"warn"`) || !strings.Contains(lines[1], `"level":"debug"`) {
		t.Fatalf("log = %q, want one warn then debug", out.String())
	}
	if !strings.Contains(lines[0], roster.wait.Message()) {
		t.Fatalf("warn line %q does not carry the wait %q", lines[0], roster.wait.Message())
	}

	roster.wait = deviceroster.ApprovalWait{State: deviceroster.ApprovalDeclined, RequestID: "req"}
	out.Reset()
	c.noteDeviceNotApproved(refusal, time.Second)
	if !strings.Contains(out.String(), `"level":"warn"`) || !strings.Contains(out.String(), roster.wait.Message()) {
		t.Fatalf("changed wait log = %q, want a fresh warn", out.String())
	}
}
