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

// runAccountAddUpstream adds a key to a third-party Anthropic-compatible pool.
// The request, key included, is built here and rides the existing credential
// bytes. It names the pool and carries only what the user stated, plus the
// preset's values; the daemon fills the rest from an existing pool's stored
// profile and refuses an unknown pool name unless --new-pool says it is new.
// A pool is a provider plus one model, which every Claude tier is routed to.
func (g *group) runAccountAddUpstream(cmd *cobra.Command, provider string) error {
	if provider != "claude" {
		return errors.New("--upstream and --preset are claude only")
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
	model, _ := cmd.Flags().GetString("model")
	modelMap, _ := cmd.Flags().GetStringToString("model-map")
	newPool, _ := cmd.Flags().GetBool("new-pool")
	models, err := agentcred.ParseModelMap(modelMap)
	if err != nil {
		return err
	}
	presetName, _ := cmd.Flags().GetString("preset")
	add, err := agentcred.BuildUpstreamAdd(presetName, model, agentcred.UpstreamAddInput{
		Name:       name,
		BaseURL:    baseURL,
		AuthScheme: agentcred.AuthScheme(scheme),
		APIKey:     key,
		Models:     models,
		NewPool:    newPool,
	})
	if err != nil {
		return err
	}
	blob, err := add.Blob()
	if err != nil {
		return fmt.Errorf("encode upstream request: %w", err)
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
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Added account %s (upstream %s)\n", account.GetId(), add.Name)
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
