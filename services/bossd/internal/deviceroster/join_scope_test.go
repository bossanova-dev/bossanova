package deviceroster

import (
	"context"
	"testing"
)

type scopeChangingJoinRemote struct {
	JoinRemote
	afterGet func()
}

func (r scopeChangingJoinRemote) Get(ctx context.Context, id string) (JoinRequest, error) {
	v, err := r.JoinRemote.Get(ctx, id)
	r.afterGet()
	return v, err
}
func TestDeviceJoinRefusesAccountChangeDuringApproval(t *testing.T) {
	root, peer, remote := joinServices(t)
	ctx := context.Background()
	req, err := peer.RequestJoin(ctx, "peer")
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{UserID: "user", AccountScope: "user"}
	root.cfg.ResolveScope = func() Scope { return scope }
	root.cfg.JoinRemote = scopeChangingJoinRemote{JoinRemote: remote, afterGet: func() { scope.AccountScope = "another-login" }}
	if err = root.ConfirmJoin(ctx, req.ID, req.Payload); err == nil {
		t.Fatal("account switch applied an approval from the previous login")
	}
	if err = peer.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if peer.Status().State == Member {
		t.Fatal("account switch admitted requester")
	}
}
