package sessionreason

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// RepairGaveUp is why a session is blocked once automatic repair has failed
// attempts times in a row on one head.
func RepairGaveUp(attempts int, shortHead, lastError string) string {
	first, _, _ := strings.Cut(lastError, "\n")
	return fmt.Sprintf("automatic repair failed %d times in a row on %s; last error: %s; fix the PR by hand or send it back to repair",
		attempts, shortHead, first)
}

var repairGaveUpPattern = regexp.MustCompile(`^automatic repair failed ([0-9]+) times in a row on `)

// ParseRepairGaveUp reads the number of attempts out of a RepairGaveUp reason.
func ParseRepairGaveUp(reason *string) (attempts int, ok bool) {
	if reason == nil {
		return 0, false
	}
	match := repairGaveUpPattern.FindStringSubmatch(*reason)
	if match == nil {
		return 0, false
	}
	attempts, err := strconv.Atoi(match[1])
	return attempts, err == nil
}
