package proof

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/spf13/cobra"
)

func (g *Group) openCmd() *cobra.Command {
	var repoPath string
	var printOnly bool
	cmd := &cobra.Command{
		Use:   "open <pr>",
		Short: "Open a pull request's newest review page, key included, in the browser",
		Long: "Open the newest hosted review page for a pull request, with the #k= key that decrypts it.\n" +
			"The key is read from the daemon that published the page; when this machine did not publish it,\n" +
			"the newest proof URL is read from the pull request's proof note through gh.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runOpen(cmd, args[0], repoPath, printOnly)
		},
	}
	cmd.Flags().StringVar(&repoPath, "repo", ".", "Path to the repository checkout")
	cmd.Flags().BoolVar(&printOnly, "print", false, "Print the URL instead of opening it")
	return cmd
}

func (g *Group) runOpen(cmd *cobra.Command, prArg, repoPath string, printOnly bool) error {
	parsed, err := strconv.ParseInt(prArg, 10, 32)
	pr := int(parsed)
	if err != nil || pr <= 0 {
		return fmt.Errorf("pull request must be a positive number, got %q", prArg)
	}
	dir, err := filepath.Abs(repoPath)
	if err != nil {
		return fmt.Errorf("resolve --repo %q: %w", repoPath, err)
	}
	pageURL, daemonErr := g.daemonPageLink(cmd, dir, int32(parsed))
	if daemonErr != nil {
		noteURL, noteErr := g.options.ReadProofNote(cmd.Context(), dir, pr)
		if noteErr != nil {
			return fmt.Errorf("no review page for PR #%d: %w; the PR's proof note: %w", pr, daemonErr, noteErr)
		}
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s, so this is the newest proof URL from PR #%d's proof note.\n", fallbackReason(daemonErr), pr)
		pageURL = noteURL
	}
	if printOnly {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), pageURL)
		return nil
	}
	if err := g.options.OpenBrowser(pageURL); err != nil {
		return fmt.Errorf("open the review page in a browser: %w (run with --print to get the URL)", err)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Opened the review page for PR #%d.\n", pr)
	return nil
}

var errNotRegistered = errors.New("the checkout is not a registered repository")

func (g *Group) daemonPageLink(cmd *cobra.Command, dir string, pr int32) (string, error) {
	client, err := g.options.PageLinkClient(cmd)
	if err != nil {
		return "", err
	}
	resolved, err := client.ResolveContext(cmd.Context(), dir)
	if err != nil {
		return "", err
	}
	if resolved.GetRepo().GetId() == "" {
		return "", errNotRegistered
	}
	link, err := client.GetProofPageLink(cmd.Context(), resolved.GetRepo().GetId(), pr)
	if err != nil {
		return "", err
	}
	return link.GetPageUrl(), nil
}

func fallbackReason(err error) string {
	switch {
	case rpcerr.KindOf(err) == rpcerr.NotFound:
		return "This machine did not publish the review page"
	case errors.Is(err, errNotRegistered):
		return "The checkout is not registered with the daemon"
	default:
		return fmt.Sprintf("The daemon could not give the review page link (%v)", err)
	}
}
