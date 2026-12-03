package upstream

import (
	"context"
	"errors"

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

func (r *DeviceRosterRemote) List(ctx context.Context, since uint64) ([]core.Record, *core.Head, error) {
	req := connect.NewRequest(&pb.ListDaemonDeviceRosterRequest{SinceSeq: since})
	req.Header().Set("Authorization", "Bearer "+r.Token())
	resp, err := r.Client.ListDaemonDeviceRoster(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	var head *core.Head
	if h := resp.Msg.Head; h != nil {
		if len(h.EntryHash) != 32 {
			return nil, nil, errors.New("invalid roster head hash")
		}
		head = &core.Head{Seq: h.Seq, Hash: [32]byte(h.EntryHash)}
	}
	records := make([]core.Record, 0, len(resp.Msg.Entries))
	for _, e := range resp.Msg.Entries {
		if e == nil {
			return nil, nil, errors.New("missing roster entry")
		}
		decoded, err := core.Decode(e.Entry)
		if err != nil {
			return nil, nil, err
		}
		hash := core.EntryHash(e.Entry)
		if e.Seq != decoded.Seq || len(e.EntryHash) != 32 || [32]byte(e.EntryHash) != hash {
			return nil, nil, errors.New("roster entry metadata mismatch")
		}
		records = append(records, core.Record{Entry: e.Entry, Signature: e.Signature})
	}
	return records, head, nil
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
}
