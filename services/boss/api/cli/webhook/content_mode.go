package webhook

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

const (
	contentModeMetadata = "metadata"
	contentModeFull     = "full"

	fullContentWarning = "Warning: full content mode sends session titles and branch names in plaintext outside the encrypted setup to the webhook endpoint."
)

func parseContentMode(raw string) (pb.SessionWebhookContentMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case contentModeMetadata:
		return pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_METADATA, nil
	case contentModeFull:
		return pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL, nil
	default:
		return pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_UNSPECIFIED,
			fmt.Errorf("--content must be %q or %q, got %q", contentModeMetadata, contentModeFull, raw)
	}
}

func formatContentMode(mode pb.SessionWebhookContentMode) string {
	if mode == pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL {
		return contentModeFull
	}
	return contentModeMetadata
}

func (g *group) isTTY() bool {
	return g.stdinIsTerminal != nil && g.stdinIsTerminal()
}

func (g *group) confirmFullContent(cmd *cobra.Command) error {
	_, _ = fmt.Fprintln(cmd.ErrOrStderr(), fullContentWarning)
	if yes, _ := cmd.Flags().GetBool("yes"); yes {
		return nil
	}
	if webhookWantsJSON(cmd) || !g.isTTY() {
		return cliutil.CodedError(cliutil.CodeConfirmationRequired,
			errors.New("webhook --content full: pass --yes to confirm sending session titles and branch names in plaintext without a terminal prompt"))
	}
	_, _ = fmt.Fprint(cmd.ErrOrStderr(), "Enable full content mode? [y/N] ")
	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read confirmation: %w", err)
	}
	a := strings.TrimSpace(answer)
	if !strings.EqualFold(a, "y") && !strings.EqualFold(a, "yes") {
		return cliutil.CodedError(cliutil.CodeConfirmationRequired, errors.New("cancelled: full content mode was not confirmed"))
	}
	return nil
}
