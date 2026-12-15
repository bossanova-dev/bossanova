package account

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// runAccountAddUpstream registers a third-party Anthropic-compatible account.
// The profile, key included, is built here and rides the existing credential
// bytes, so the daemon validates the same blob it stores.
func (g *group) runAccountAddUpstream(cmd *cobra.Command, provider string) error {
	if provider != "claude" {
		return errors.New("--upstream is claude only")
	}
	if g.remoteURL(cmd) != "" {
		// A vendor key goes straight to the daemon, never through the cloud
		// orchestrator.
		return errors.New("third-party upstream accounts are added on the daemon's machine and cannot target a remote (--remote) daemon")
	}
	label, _ := cmd.Flags().GetString("label")
	if label == "" {
		return errors.New("--label is required")
	}
	key, err := readUpstreamKey(cmd)
	if err != nil {
		return err
	}
	name, _ := cmd.Flags().GetString("upstream")
	baseURL, _ := cmd.Flags().GetString("base-url")
	scheme, _ := cmd.Flags().GetString("auth-scheme")
	modelMap, _ := cmd.Flags().GetStringToString("model-map")
	models, err := agentcred.ParseModelMap(modelMap)
	if err != nil {
		return err
	}
	profile, err := agentcred.NewUpstreamProfile(agentcred.UpstreamProfileInput{
		Name:       name,
		BaseURL:    baseURL,
		AuthScheme: agentcred.AuthScheme(scheme),
		APIKey:     key,
		Models:     models,
	})
	if err != nil {
		return err
	}
	blob, err := profile.Blob()
	if err != nil {
		return fmt.Errorf("encode upstream profile: %w", err)
	}
	priority, _ := cmd.Flags().GetInt32("priority")
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	account, err := c.AddAgentAccount(cmd.Context(), &pb.AddAgentAccountRequest{
		Provider:   provider,
		Label:      label,
		Priority:   priority,
		Credential: blob,
	})
	if err != nil {
		return fmt.Errorf("add account: %w", err)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Added account %s (upstream %s)\n", account.GetId(), profile.Name)
	return nil
}

// readUpstreamKey reads the vendor key from --token-stdin, or from the shared
// --token / --credential-file flags.
func readUpstreamKey(cmd *cobra.Command) (string, error) {
	if stdin, _ := cmd.Flags().GetBool("token-stdin"); stdin {
		b, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return "", fmt.Errorf("read API key from stdin: %w", err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	b, err := readCredentialFlag(cmd)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
