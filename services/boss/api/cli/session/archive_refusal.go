package session

import (
	"fmt"

	"github.com/recurser/boss/api/cli/cliutil"
)

// archiveFailure is what `boss archive` reports for err.
func archiveFailure(sessionID string, shouldForce, isAgent bool, err error) error {
	retry := "boss archive " + sessionID
	if shouldForce {
		retry += " --force"
	}
	if refused, ok := cliutil.DiscardRefusal(err,
		"session "+sessionID+" not archived", "To delete it and archive", retry, isAgent); ok {
		return refused
	}
	return fmt.Errorf("archive session: %w", err)
}
