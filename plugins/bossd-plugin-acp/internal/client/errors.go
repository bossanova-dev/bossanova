package client

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossalib/contract/plugin/agenterr"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const (
	codeAuthRequired = -32000
	// codeQuotaExceeded came to ACP after the schema this client is built on.
	codeQuotaExceeded = -32003
)

func isAuthRequired(err error) bool {
	var e *acp.RequestError
	return errors.As(err, &e) && e.Code == codeAuthRequired
}

// agentError reads as the agent worded it, and not as the JSON it came in.
type agentError struct{ error }

func (e agentError) Error() string { return errorText(e.error) }
func (e agentError) Unwrap() error { return e.error }

// errorText is an agent's error in its own words. The message of an internal
// error says nothing, and agents put the reason in its data.
func errorText(err error) string {
	var e *acp.RequestError
	if !errors.As(err, &e) {
		return err.Error()
	}
	var data struct {
		Details string `json:"details"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	var words string
	if json.Unmarshal(e.Data, &words) != nil {
		_ = json.Unmarshal(e.Data, &data)
	}
	detail := firstNonEmpty(words, data.Details, data.Message, data.Error)
	switch {
	case detail == "" || strings.Contains(e.Message, detail):
		return e.Message
	case e.Message == "" || e.Message == "Internal error":
		return detail
	}
	return e.Message + ": " + detail
}

// turnError reads why a turn failed: an agent's plan running out, with the time
// it comes back when the agent says, or anything else.
func turnError(err error, now time.Time) state.TurnEnd {
	text := errorText(err)
	end := state.TurnEnd{Error: text}
	var e *acp.RequestError
	if errors.As(err, &e) && e.Code == codeQuotaExceeded {
		end.IsLimited = true
		var data struct {
			ResetsAt time.Time `json:"resetsAt"`
		}
		if json.Unmarshal(e.Data, &data) == nil && !data.ResetsAt.IsZero() {
			at := data.ResetsAt.UTC()
			end.ResetsAt = &at
		}
		return end
	}
	if c := agenterr.Classify(text, now); c.Kind == agenterr.KindUsageExhausted {
		end.IsLimited = true
		if !c.ResetAt.IsZero() {
			at := c.ResetAt.UTC()
			end.ResetsAt = &at
		}
	}
	return end
}
