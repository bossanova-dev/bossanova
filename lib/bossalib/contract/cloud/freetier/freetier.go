// Package freetier is what the clients share about the free plan's machine
// limit: how to read the cloud's refusal and what to tell the user. bosso
// enforces the limit itself.
package freetier

import (
	"cmp"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// defaultDaemonCount names the limit when a refusal does not carry one.
const defaultDaemonCount = 1

// CloudPrice is what a seat costs, as the refusals state it.
const CloudPrice = "$9 a month per seat"

// RefusedReason tells the user why this machine was not connected. holder is
// the machine that has the place, or "" when the cloud did not say.
func RefusedReason(maxDaemonCount int32, holder string) string {
	if maxDaemonCount <= 0 {
		maxDaemonCount = defaultDaemonCount
	}
	if maxDaemonCount > 1 {
		return fmt.Sprintf("Free covers %d computers, and others have the places.", maxDaemonCount)
	}
	return fmt.Sprintf("Free covers 1 computer, and %s has the place.", cmp.Or(holder, "another one"))
}

// RefusedMessage is RefusedReason with the two ways out, for output that takes
// no keys. Work on the machine itself is unaffected, so it says nothing else.
func RefusedMessage(maxDaemonCount int32, holder string) string {
	return RefusedReason(maxDaemonCount, holder) +
		" Open boss and type i to use this one instead, or u to start Cloud (" + CloudPrice + ")."
}

// PlaceHolder names a machine that holds a place, or "" when the refusal does
// not say.
func PlaceHolder(refusal *pb.DaemonLimitExceeded) string {
	for _, daemon := range refusal.GetDaemons() {
		if daemon.GetIsIncluded() {
			return daemon.GetHostname()
		}
	}
	return ""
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
