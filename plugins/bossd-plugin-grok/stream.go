package main

import (
	"encoding/json"
	"strings"
)

// streamEvent is one line of `grok --output-format streaming-json`.
type streamEvent struct {
	Type       string `json:"type"`
	Data       string `json:"data"`
	Message    string `json:"message"`
	StopReason string `json:"stopReason"`
	SessionID  string `json:"sessionId"`
}

const (
	streamText  = "text"
	streamError = "error"
	streamEnd   = "end"
)

func parseStreamEvent(line string) (streamEvent, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") {
		return streamEvent{}, false
	}
	var ev streamEvent
	if json.Unmarshal([]byte(line), &ev) != nil || ev.Type == "" {
		return streamEvent{}, false
	}
	return ev, true
}
