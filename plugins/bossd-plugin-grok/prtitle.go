package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/prtitle"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// suggestPRTitleTimeout stays under bossd's 30-second plugin RPC budget.
const suggestPRTitleTimeout = 28 * time.Second

// suggestPRTitle asks grok for a title in one headless turn. Plan mode makes no
// edits, and --max-turns stops it exploring instead of answering.
func (r *Runner) suggestPRTitle(ctx context.Context, req *bossanovav1.SuggestPRTitleRequest) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, suggestPRTitleTimeout)
	defer cancel()
	args := []string{"--prompt-file", "/dev/stdin", "--output-format", "json", "--trust", "--permission-mode", "plan", "--max-turns", "1"}
	if r.model != "" {
		args = append(args, "--model", r.model)
	}
	out, err := r.runGrok(ctx, req.GetWorkDir(), args, strings.NewReader(prtitle.Prompt(req)), req.GetExtraEnv())
	if err != nil {
		return "", err
	}
	var reply struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		return "", fmt.Errorf("decode grok reply: %w", err)
	}
	return prtitle.Clean(reply.Text), nil
}
