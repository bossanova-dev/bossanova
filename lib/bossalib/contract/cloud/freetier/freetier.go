// Package freetier is what the clients share about the free plan's machine
// limit: how to read the cloud's refusal and what to tell the user. bosso
// enforces the limit itself.
package freetier

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// defaultDaemonCount names the limit when a refusal does not carry one.
const defaultDaemonCount = 2

// RefusedMessage tells the user why this machine was not connected and the two
// ways out. Work on the machine itself is unaffected, so it says nothing else.
func RefusedMessage(maxDaemonCount int32) string {
	if maxDaemonCount <= 0 {
		maxDaemonCount = defaultDaemonCount
	}
	return fmt.Sprintf(
		"Free covers %d machines. Start Cloud ($9 a month per seat) to add this one, or remove one of your machines with `boss daemon remove <machine>` or in the web app.",
		maxDaemonCount,
	)
}

// Refusal returns the typed machine limit refusal carried by err.
func Refusal(err error) (*pb.DaemonLimitExceeded, bool) {
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeResourceExhausted {
		return nil, false
	}
	for _, detail := range connectErr.Details() {
		value, valueErr := detail.Value()
		if valueErr != nil {
			continue
		}
		if exceeded, ok := value.(*pb.DaemonLimitExceeded); ok {
			return exceeded, true
		}
	}
	return nil, false
}
