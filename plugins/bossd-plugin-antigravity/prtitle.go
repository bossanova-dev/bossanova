package main

import (
	"context"
	"errors"
	"time"

	"github.com/recurser/bossalib/contract/plugin/prtitle"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// suggestPRTitleTimeout stays under bossd's 30-second plugin RPC budget. agy
// spends 5 to 8 seconds starting before the model sees the prompt.
const suggestPRTitleTimeout = 28 * time.Second

// suggestPRTitle asks agy for a title in plan mode, which makes no edits. The
// prompt rides stdin as a stream-json turn, like a headless run.
func (r *Runner) suggestPRTitle(ctx context.Context, req *bossanovav1.SuggestPRTitleRequest) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, suggestPRTitleTimeout)
	defer cancel()
	input, err := encodeStreamTurn(prtitle.Prompt(req))
	if err != nil {
		return "", err
	}
	plan := launchConfig{model: r.model, mode: "plan"}
	args := append([]string{"--input-format", "stream-json", "--output-format", "stream-json"}, plan.sessionFlags("", "", req.GetWorkDir(), false)...)
	out, err := r.runAgy(ctx, req.GetWorkDir(), args, input, req.GetExtraEnv())
	if err != nil {
		return "", err
	}
	result, ok := lastResult(out)
	if !ok || result.Result.Status != "SUCCESS" {
		return "", errors.New("agy returned no successful result")
	}
	return prtitle.Clean(result.Result.Response), nil
}
