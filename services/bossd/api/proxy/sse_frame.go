package proxy

import (
	"bytes"
	"strings"
)

// isSSEContentType reports whether a Content-Type header names a Server-Sent-Event
// stream (e.g. "text/event-stream" or "text/event-stream; charset=utf-8").
func isSSEContentType(ct string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "text/event-stream")
}

// parseSSEFrame extracts the `event:` name and the concatenated `data:` payload
// from one SSE frame. Multiple data lines are joined with "\n" per the SSE spec
// (valid inter-token whitespace for a JSON value split across lines). Only these
// two fields are read — never any auth header or token.
func parseSSEFrame(frame []byte) (eventName, data string) {
	var dataParts []string
	for _, raw := range bytes.Split(frame, []byte("\n")) {
		line := bytes.TrimRight(raw, "\r")
		switch {
		case bytes.HasPrefix(line, []byte("event:")):
			eventName = strings.TrimSpace(string(line[len("event:"):]))
		case bytes.HasPrefix(line, []byte("data:")):
			dataParts = append(dataParts, strings.TrimSpace(string(line[len("data:"):])))
		}
	}
	return eventName, strings.Join(dataParts, "\n")
}
