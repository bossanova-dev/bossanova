package serve

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/statusdetect"
)

const (
	endedByItself = "The command ended by itself."
	// maxEndedLines is enough for an error and the lines naming its cause.
	maxEndedLines   = 4
	maxEndedLineLen = 200
	// tailWait covers the moment between the pane going and its last output landing.
	tailWait = 500 * time.Millisecond
)

func (r *Runner) tailPath(id string) string {
	return filepath.Join(filepath.Dir(r.filePath(id)), "output")
}

// whyEnded says that a serve command nobody stopped has ended, with the last lines
// it printed. It is empty for a pane started before its output was kept.
func (r *Runner) whyEnded(ctx context.Context, id string) string {
	deadline := time.Now().Add(tailWait)
	for {
		output, err := os.ReadFile(r.tailPath(id))
		if err != nil {
			return ""
		}
		if lines := lastLines(output); len(lines) > 0 {
			return strings.TrimSuffix(endedByItself, ".") + ":\n" + strings.Join(lines, "\n")
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return endedByItself
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// lastLines returns the last lines with words in them, without terminal codes.
func lastLines(output []byte) []string {
	var lines []string
	for line := range bytes.Lines(output) {
		line = bytes.TrimRight(line, "\r\n")
		// A progress line rewrites itself after each carriage return.
		line = line[bytes.LastIndexByte(line, '\r')+1:]
		text := strings.TrimSpace(strings.ToValidUTF8(string(statusdetect.StripANSI(line)), ""))
		if text == "" {
			continue
		}
		if runes := []rune(text); len(runes) > maxEndedLineLen {
			text = string(runes[:maxEndedLineLen]) + "…"
		}
		lines = append(lines, text)
	}
	return lines[max(0, len(lines)-maxEndedLines):]
}
