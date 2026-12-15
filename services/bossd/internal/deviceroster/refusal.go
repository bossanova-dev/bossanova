package deviceroster

import (
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// IsDeviceNotApproved reports whether Bossanova Cloud refused a call because
// this device is not yet on its user's verified roster.
func IsDeviceNotApproved(err error) bool {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return false
	}
	for _, detail := range ce.Details() {
		if value, decErr := detail.Value(); decErr == nil {
			if info, ok := value.(*errdetails.ErrorInfo); ok && info.Reason == "DEVICE_NOT_APPROVED" {
				return true
			}
		}
	}
	return false
}
