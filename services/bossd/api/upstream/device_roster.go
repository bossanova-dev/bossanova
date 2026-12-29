package upstream

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
)

type DeviceRosterRemote struct {
	Client bossanovav1connect.OrchestratorServiceClient
	Token  func() string
}

func (r *DeviceRosterRemote) List(ctx context.Context, since uint64) (deviceroster.Listing, error) {
	req := connect.NewRequest(&pb.ListDaemonDeviceRosterRequest{SinceSeq: since})
	req.Header().Set("Authorization", "Bearer "+r.Token())
	resp, err := r.Client.ListDaemonDeviceRoster(ctx, req)
	if err != nil {
		return deviceroster.Listing{}, err
	}
	var head *core.Head
	if h := resp.Msg.Head; h != nil {
		if len(h.EntryHash) != 32 {
			return deviceroster.Listing{}, errors.New("invalid roster head hash")
		}
		head = &core.Head{Seq: h.Seq, Hash: [32]byte(h.EntryHash)}
	}
	records := make([]core.Record, 0, len(resp.Msg.Entries))
	for _, e := range resp.Msg.Entries {
		if e == nil {
			return deviceroster.Listing{}, errors.New("missing roster entry")
		}
		decoded, err := core.DecodeUnverified(e.Entry)
		if err != nil {
			return deviceroster.Listing{}, err
		}
		hash := core.EntryHash(e.Entry)
		if e.Seq != decoded.Seq || len(e.EntryHash) != 32 || [32]byte(e.EntryHash) != hash {
			return deviceroster.Listing{}, errors.New("roster entry metadata mismatch")
		}
		records = append(records, core.Record{Entry: e.Entry, Signature: e.Signature})
	}
	listing := deviceroster.Listing{Records: records, Head: head}
	if p := resp.Msg.NewDevicePolicy; p != nil {
		listing.NewDevicePolicy = &core.SignedNewDevicePolicy{
			NewDevicePolicy: core.NewDevicePolicy{
				Revision: p.Revision, LetsIn: p.IsLettingIn, SetAt: p.SetAtUnix, SignerDeviceID: p.SignerDeviceId,
			},
			Signature: p.Signature,
		}
	}
	return listing, nil
}

func (r *DeviceRosterRemote) Append(ctx context.Context, record core.Record, prev *core.Head) error {
	msg := &pb.AppendDaemonDeviceRosterEntryRequest{Entry: record.Entry, Signature: record.Signature}
	if prev != nil {
		msg.ExpectedPrevHash = prev.Hash[:]
	}
	req := connect.NewRequest(msg)
	req.Header().Set("Authorization", "Bearer "+r.Token())
	_, err := r.Client.AppendDaemonDeviceRosterEntry(ctx, req)
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return errors.Join(deviceroster.ErrHeadMismatch, err)
	}
	return err
}

type DeviceRosterNotifications interface {
	RequestSync()
	RecordJoinRequest(string)
	ApprovalWait() deviceroster.ApprovalWait
}

// noteDeviceNotApproved turns the cloud's refusal of an unapproved device into
// an immediate roster sync, which opens this daemon's join request, and says
// what the daemon is waiting for. The sentence is logged once per change; the
// roster service logs it too, so repeats stay at debug.
func (c *StreamClient) noteDeviceNotApproved(err error, backoff time.Duration) {
	msg := "waiting for this machine to be approved on your device roster"
	if c.deviceRoster != nil {
		c.deviceRoster.RequestSync()
		if wait := c.deviceRoster.ApprovalWait().Message(); wait != "" {
			msg = wait
		}
	}
	c.mu.Lock()
	repeated := c.deviceApprovalLogged == msg
	c.deviceApprovalLogged = msg
	c.mu.Unlock()
	event := c.logger.Debug()
	if !repeated {
		event = c.logger.Warn()
	}
	event.Err(err).Dur("backoff", backoff).Msg("stream refused until this device is approved: " + msg)
}
