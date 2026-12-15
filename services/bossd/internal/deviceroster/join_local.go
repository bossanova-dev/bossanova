package deviceroster

import (
	"context"
	"fmt"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
)

// requireActiveMember is the trust check every approval runs first: this
// daemon approves nothing until a fresh roster sync lists it as an active
// device.
func (s *Service) requireActiveMember(ctx context.Context) error {
	if err := s.Sync(ctx); err != nil {
		return err
	}
	if s.Status().State != Member {
		return ErrNotMember
	}
	return nil
}

// ApproveLocalJoin admits a device app on this machine, such as the Mac app,
// without a comparison code. The caller reached the daemon over its local
// socket, the same local-user boundary as settings.json, and hands over the
// exact payload it created, which binds the request to its keys as a scanned
// payload does. Only this account's own pending browser-kind requests qualify:
// another user's request needs its owner's approval, a daemon joins through
// its own flow, and a hosted service needs a scanned payload.
func (s *Service) ApproveLocalJoin(ctx context.Context, id, payload string) error {
	remote := s.cfg.JoinRemote
	if err := s.joinRemote(); err != nil {
		return err
	}
	scope := s.currentScope()
	if err := s.requireActiveMember(ctx); err != nil {
		return err
	}
	if id == "" || payload == "" {
		return fmt.Errorf("%w: local approval needs the request and its payload", ErrJoin)
	}
	req, err := remote.Get(ctx, id)
	if err != nil {
		return err
	}
	if err = liveJoin(req); err != nil {
		return err
	}
	if req.ID != id || req.Payload != payload {
		return fmt.Errorf("%w: local payload differs from request", ErrJoin)
	}
	if req.IsOtherUser {
		return fmt.Errorf("%w: local approval admits only this account's own devices", ErrJoin)
	}
	if req.State != "pending" {
		return fmt.Errorf("%w: another device is already handling this request", ErrJoin)
	}
	p, err := core.DecodeJoinPayload(req.Payload)
	if err != nil || p.RequestID != id {
		return ErrJoin
	}
	if p.DeviceKind != core.DeviceKindBrowser {
		return fmt.Errorf("%w: local approval admits only device apps", ErrJoin)
	}
	return s.admitOwnJoin(ctx, remote, id, req, p, scope)
}
