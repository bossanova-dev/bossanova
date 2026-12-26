package server

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/trackerkey"
)

func trackerKeyParams(updates []*pb.TrackerKeyUpdate) (map[string]string, error) {
	invalid := func(err error) error { return connect.NewError(connect.CodeInvalidArgument, err) }
	seen := make(map[string]struct{}, len(updates))
	keys := make(map[string]string, len(updates))
	for _, u := range updates {
		name := u.GetName()
		if err := trackerkey.ValidateName(name); err != nil {
			return nil, invalid(err)
		}
		if _, dup := seen[name]; dup {
			return nil, invalid(fmt.Errorf("tracker key %s is named twice", name))
		}
		seen[name] = struct{}{}
		switch u.GetKey().GetAction() {
		case pb.SecretAction_SECRET_ACTION_SET:
			if err := trackerkey.ValidateValue(u.GetKey().GetValue()); err != nil {
				return nil, invalid(fmt.Errorf("%s: %w", name, err))
			}
			keys[name] = u.GetKey().GetValue()
		case pb.SecretAction_SECRET_ACTION_CLEAR:
			keys[name] = ""
		case pb.SecretAction_SECRET_ACTION_UNSPECIFIED, pb.SecretAction_SECRET_ACTION_UNCHANGED:
		default:
			return nil, invalid(errors.New("unknown tracker key action"))
		}
	}
	return keys, nil
}
