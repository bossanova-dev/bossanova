package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/adapter/cloudrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func runWebhookCLISplit(t *testing.T, fake *fakeWebhookServer, isTTY bool, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	url := newFakeWebhookURL(t, fake)
	factory := func(*cobra.Command) (Client, error) { return cloudrpc.NewRemote(url, "tok", nil), nil }

	cmd := New(factory, func() bool { return isTTY })
	var outBuf, errBuf bytes.Buffer
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	err = cmd.ExecuteContext(context.Background())
	return outBuf.String(), errBuf.String(), err
}

func TestContentFull(t *testing.T) {
	t.Run("add defaults to metadata without prompting or warning", func(t *testing.T) {
		fake := newSampleWebhookFake()
		_, stderr, err := runWebhookCLISplit(t, fake, false, "", "add", "https://hooks.example.test/boss", "--event", "session.passing")
		if err != nil {
			t.Fatalf("add default: %v", err)
		}
		if fake.createReq.GetContentMode() != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_METADATA {
			t.Errorf("default content_mode = %v, want METADATA", fake.createReq.GetContentMode())
		}
		if stderr != "" {
			t.Errorf("unexpected stderr on default add: %q", stderr)
		}
	})

	t.Run("add --content metadata succeeds without prompting", func(t *testing.T) {
		fake := newSampleWebhookFake()
		_, stderr, err := runWebhookCLISplit(t, fake, false, "", "add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "metadata")
		if err != nil {
			t.Fatalf("add --content metadata: %v", err)
		}
		if fake.createReq.GetContentMode() != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_METADATA {
			t.Errorf("content_mode = %v, want METADATA", fake.createReq.GetContentMode())
		}
		if stderr != "" {
			t.Errorf("unexpected stderr: %q", stderr)
		}
	})

	t.Run("add --content full warns and prompts on TTY, aborts on n", func(t *testing.T) {
		fake := newSampleWebhookFake()
		_, stderr, err := runWebhookCLISplit(t, fake, true, "n\n", "add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "full")
		if err == nil {
			t.Fatal("add --content full succeeded when user answered n")
		}
		if cliutil.ErrorCodeFor(err) != cliutil.CodeConfirmationRequired {
			t.Errorf("error code = %q, want %q (%v)", cliutil.ErrorCodeFor(err), cliutil.CodeConfirmationRequired, err)
		}
		if fake.calls.Load() != 0 {
			t.Errorf("declined confirmation still sent %d RPC(s)", fake.calls.Load())
		}
		for _, want := range []string{"session titles", "branch names", "encrypted", "[y/N]"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr = %q, want it to mention %q", stderr, want)
			}
		}
	})

	t.Run("add --content full warns and prompts on TTY, succeeds on y", func(t *testing.T) {
		fake := newSampleWebhookFake()
		fake.webhook.ContentMode = pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL
		_, stderr, err := runWebhookCLISplit(t, fake, true, "y\n", "add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "full")
		if err != nil {
			t.Fatalf("add --content full with y: %v", err)
		}
		if fake.createReq.GetContentMode() != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL {
			t.Errorf("content_mode = %v, want FULL", fake.createReq.GetContentMode())
		}
		if !strings.Contains(stderr, fullContentWarning) || !strings.Contains(stderr, "[y/N]") {
			t.Errorf("stderr = %q, want warning and prompt", stderr)
		}
	})

	t.Run("add --content full refuses without --yes on non-TTY", func(t *testing.T) {
		fake := newSampleWebhookFake()
		_, stderr, err := runWebhookCLISplit(t, fake, false, "y\n", "add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "full")
		if err == nil {
			t.Fatal("add --content full succeeded on non-TTY without --yes")
		}
		if cliutil.ErrorCodeFor(err) != cliutil.CodeConfirmationRequired || !strings.Contains(err.Error(), "--yes") {
			t.Errorf("err = %v (code %q), want CONFIRMATION_REQUIRED mentioning --yes", err, cliutil.ErrorCodeFor(err))
		}
		if !strings.Contains(stderr, fullContentWarning) {
			t.Errorf("stderr = %q, want full content warning", stderr)
		}
		if fake.calls.Load() != 0 {
			t.Errorf("non-TTY refusal still sent %d RPC(s)", fake.calls.Load())
		}

		stdout, _, err := runWebhookCLISplit(t, fake, true, "y\n", "add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "full", "--json")
		if err == nil {
			t.Fatal("add --content full --json without --yes succeeded")
		}
		if !strings.Contains(string(decodeJSONObject(t, stdout)["error"]), cliutil.CodeConfirmationRequired) {
			t.Errorf("json error envelope = %q, want %s", stdout, cliutil.CodeConfirmationRequired)
		}
		if fake.calls.Load() != 0 {
			t.Errorf("json refusal still sent %d RPC(s)", fake.calls.Load())
		}
	})

	t.Run("add --content full --yes confirms non-interactively and warns to stderr", func(t *testing.T) {
		fake := newSampleWebhookFake()
		fake.webhook.ContentMode = pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL
		stdout, stderr, err := runWebhookCLISplit(t, fake, false, "", "add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "full", "--yes", "--json")
		if err != nil {
			t.Fatalf("add --content full --yes --json: %v", err)
		}
		if fake.createReq.GetContentMode() != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL {
			t.Errorf("content_mode = %v, want FULL", fake.createReq.GetContentMode())
		}
		if !strings.Contains(stderr, fullContentWarning) {
			t.Errorf("stderr = %q, want warning", stderr)
		}
		var created struct {
			Webhook map[string]json.RawMessage `json:"webhook"`
		}
		if err := json.Unmarshal([]byte(stdout), &created); err != nil {
			t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
		}
		if string(created.Webhook["content_mode"]) != `"full"` {
			t.Errorf("json content_mode = %s, want \"full\"", created.Webhook["content_mode"])
		}
	})

	t.Run("edit --content full confirmation flow and metadata switch", func(t *testing.T) {
		fake := newSampleWebhookFake()
		_, stderr, err := runWebhookCLISplit(t, fake, false, "", "edit", "wh-1", "--content", "full")
		if err == nil || cliutil.ErrorCodeFor(err) != cliutil.CodeConfirmationRequired || fake.calls.Load() != 0 {
			t.Fatalf("edit non-TTY without --yes: err=%v calls=%d", err, fake.calls.Load())
		}
		if !strings.Contains(stderr, fullContentWarning) {
			t.Errorf("stderr = %q, want warning", stderr)
		}

		_, _, err = runWebhookCLISplit(t, fake, true, "n\n", "edit", "wh-1", "--content", "full")
		if err == nil || fake.calls.Load() != 0 {
			t.Fatalf("edit TTY n: err=%v calls=%d", err, fake.calls.Load())
		}

		_, stderr, err = runWebhookCLISplit(t, fake, true, "y\n", "edit", "wh-1", "--content", "full")
		if err != nil {
			t.Fatalf("edit TTY y: %v", err)
		}
		if fake.updateReq.ContentMode == nil || *fake.updateReq.ContentMode != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL {
			t.Errorf("update content_mode = %v, want FULL", fake.updateReq.ContentMode)
		}
		if !strings.Contains(stderr, fullContentWarning) {
			t.Errorf("stderr = %q, want warning", stderr)
		}

		fake = newSampleWebhookFake()
		_, stderr, err = runWebhookCLISplit(t, fake, false, "", "edit", "wh-1", "--content", "full", "--yes")
		if err != nil {
			t.Fatalf("edit --yes: %v", err)
		}
		if fake.updateReq.ContentMode == nil || *fake.updateReq.ContentMode != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL {
			t.Errorf("update content_mode = %v, want FULL", fake.updateReq.ContentMode)
		}
		if !strings.Contains(stderr, fullContentWarning) {
			t.Errorf("stderr = %q, want warning", stderr)
		}

		fake = newSampleWebhookFake()
		_, stderr, err = runWebhookCLISplit(t, fake, false, "", "edit", "wh-1", "--content", "metadata")
		if err != nil {
			t.Fatalf("edit --content metadata: %v", err)
		}
		if fake.updateReq.ContentMode == nil || *fake.updateReq.ContentMode != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_METADATA {
			t.Errorf("update content_mode = %v, want METADATA", fake.updateReq.ContentMode)
		}
		if stderr != "" {
			t.Errorf("unexpected stderr on metadata switch: %q", stderr)
		}

		fake = newSampleWebhookFake()
		if _, _, err := runWebhookCLISplit(t, fake, false, "", "edit", "wh-1", "--enable"); err != nil {
			t.Fatalf("edit --enable: %v", err)
		}
		if fake.updateReq.ContentMode != nil {
			t.Errorf("edit without --content sent ContentMode = %v, want nil", fake.updateReq.ContentMode)
		}
	})

	t.Run("invalid --content rejected before RPC", func(t *testing.T) {
		for _, args := range [][]string{
			{"add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "verbose", "--json"},
			{"add", "https://hooks.example.test/boss", "--event", "session.passing", "--content", "", "--json"},
			{"edit", "wh-1", "--content", "verbose", "--json"},
			{"edit", "wh-1", "--content", "", "--json"},
		} {
			fake := newSampleWebhookFake()
			stdout, _, err := runWebhookCLISplit(t, fake, false, "", args...)
			if err == nil {
				t.Fatalf("%v succeeded, want invalid argument error", args)
			}
			if fake.calls.Load() != 0 {
				t.Errorf("%v reached orchestrator (%d calls)", args, fake.calls.Load())
			}
			if !strings.Contains(string(decodeJSONObject(t, stdout)["error"]), cliutil.CodeInvalidArgument) {
				t.Errorf("%v error envelope = %q, want INVALID_ARGUMENT", args, stdout)
			}
		}
	})

	t.Run("ls table and json show content mode", func(t *testing.T) {
		fake := newSampleWebhookFake()
		metaHook := sampleWebhook()
		metaHook.Id = "wh-meta"
		metaHook.ContentMode = pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_METADATA
		fullHook := sampleWebhook()
		fullHook.Id = "wh-full"
		fullHook.ContentMode = pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL
		fake.webhooks = []*pb.SessionWebhook{metaHook, fullHook}

		out, _, err := runWebhookCLISplit(t, fake, false, "", "ls")
		if err != nil {
			t.Fatalf("ls: %v", err)
		}
		for _, want := range []string{"CONTENT", "metadata", "full"} {
			if !strings.Contains(out, want) {
				t.Errorf("ls table missing %q:\n%s", want, out)
			}
		}

		out, _, err = runWebhookCLISplit(t, fake, false, "", "ls", "--json")
		if err != nil {
			t.Fatalf("ls --json: %v", err)
		}
		hooks := decodeJSONArray(t, decodeJSONObject(t, out)["webhooks"])
		if len(hooks) != 2 || string(hooks[0]["content_mode"]) != `"metadata"` || string(hooks[1]["content_mode"]) != `"full"` {
			t.Errorf("ls --json content_mode values = %s, %s; want metadata, full", hooks[0]["content_mode"], hooks[1]["content_mode"])
		}
	})
}
