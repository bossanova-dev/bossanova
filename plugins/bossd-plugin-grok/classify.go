package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
)

// ErrAuthRequired reports that grok has no usable login.
var ErrAuthRequired authErr = "grok auth required: sign in to Grok"

type authErr string

func (e authErr) Error() string { return string(e) }

var authMarkers = []string{
	"not signed in",
	"unauthorized (401)",
	"status 401",
}

// usageMarkers are Grok's own messages for a plan or credit allowance that is
// spent, matched beside the shared agenterr usage grammar.
var usageMarkers = []string{
	"usage_limit",
	"hit your weekly limit",
	"hit your spending cap",
	"hit the credit limit for your plan",
	"hit your free usage limit",
	"free grok build usage limit",
	"free-usage-exhausted",
	"out of credits",
	"status 402",
}

// rateLimitMarkers are throttling signals: the account still has quota.
var rateLimitMarkers = []string{
	"hit the rate limit for your plan",
	"api rate limit",
	"status 429",
}

// classifyExit upgrades a failed run's generic exit error into a typed
// sentinel. Auth wins over a co-occurring cap, and a clean exit is never
// reclassified.
func classifyExit(logger zerolog.Logger, orig error, tail []byte, now time.Time) error {
	if orig == nil {
		return nil
	}
	texts := failureTexts(tail)
	for _, text := range texts {
		if containsAny(text, authMarkers) {
			return ErrAuthRequired
		}
	}
	for _, text := range texts {
		if isUsageLimit(text, now) {
			captureBanner(logger, agenterr.KindUsageExhausted, tail)
			reset, _ := agenterr.ParseResetTime(text, now)
			return agenterr.ErrUsageLimited{ResetAt: reset}
		}
	}
	for _, text := range texts {
		if agenterr.Classify(text, now).Kind == agenterr.KindRateLimited || containsAny(text, rateLimitMarkers) {
			captureBanner(logger, agenterr.KindRateLimited, tail)
			return agenterr.ErrRateLimited{}
		}
	}
	return nil
}

func isUsageLimit(text string, now time.Time) bool {
	return containsAny(text, usageMarkers) || agenterr.Classify(text, now).Kind == agenterr.KindUsageExhausted
}

// failureTexts extracts what grok itself said about a failure from the run log:
// stderr lines and error events. Assistant and tool events are skipped because
// a reply that merely discusses quotas or logins must not classify an
// unrelated failure.
func failureTexts(tail []byte) []string {
	var texts []string
	for line := range bytes.SplitSeq(tail, []byte{'\n'}) {
		var entry struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &entry) != nil || entry.Text == "" || strings.HasPrefix(entry.Text, "[runner]") {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(entry.Text), "{") {
			if ev, ok := parseStreamEvent(entry.Text); ok && ev.Type == streamError {
				texts = append(texts, ev.Message)
			}
			continue
		}
		texts = append(texts, entry.Text)
	}
	return texts
}

// containsAny matches markers in text, reading Grok's curly apostrophes as
// straight ones.
func containsAny(text string, markers []string) bool {
	lower := strings.ReplaceAll(strings.ToLower(text), "\u2019", "'")
	for _, m := range markers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

func captureBanner(logger zerolog.Logger, kind agenterr.Kind, tail []byte) {
	if path, err := agenterr.CaptureBanner(kind, tail); err != nil {
		logger.Debug().Err(err).Str("kind", kind.String()).Msg("capture cap banner failed")
	} else {
		logger.Debug().Str("path", path).Str("kind", kind.String()).Msg("captured cap banner")
	}
}
