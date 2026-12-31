package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/spf13/cobra"
)

func (g *Group) RepoCommand() *cobra.Command {
	repo := &cobra.Command{
		Use:   "repo",
		Short: "Manage repositories",
	}

	show := &cobra.Command{Use: "show <repo-id>", Short: "Show repository settings", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return g.runRepoShow(cmd, args[0]) }}
	show.Flags().Bool(cliutil.JSONFlagName, false, "Print repository settings as JSON (secrets redacted)")

	factory := &cobra.Command{
		Use:   "factory <repo-id>",
		Short: "Show a repository's factory stages and defaults",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runRepoFactory(cmd, args[0])
		},
	}
	factory.Flags().Bool(cliutil.JSONFlagName, false, "Print repository factory stages and defaults as JSON")

	update := &cobra.Command{
		Use:   "update <repo-id>",
		Short: "Update repository settings",
		Long: `Update repository settings.

--path moves the repository to the checkout at a new local path, keeping its
ID, settings and sessions. Move the checkout there first; it must keep the
same origin remote and still register the worktrees of the repository's live
sessions. A different clone is refused while the checkout at the old path
still has linked worktrees. The command repairs the links between the checkout and its
worktrees, also when the path is unchanged, so it can be run again after a
symlink at the old path is removed. It runs before --refresh-origin and the
other flags.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runRepoUpdate(cmd, args[0])
		},
	}
	update.Flags().String("name", "", "Set display name")
	update.Flags().String("setup-script", "", "Set setup script (empty string to clear)")
	update.Flags().String("serve-script", "", "Set serve script (empty string to clear)")
	update.Flags().String("merge-strategy", "", "Set merge strategy (merge, rebase, squash)")
	update.Flags().String("worktree-base-dir", "", "Set the absolute directory new session worktrees are created under (applies to new sessions)")
	update.Flags().String("subagent-pool", "", "Set the vendor pool new sessions of this repository send their subagents to when none is chosen (empty string or anthropic to clear)")
	update.Flags().Bool("auto-merge", false, "Enable auto-merge")
	update.Flags().Bool("no-auto-merge", false, "Disable auto-merge")
	update.Flags().Bool("auto-merge-dependabot", false, "Enable auto-merge for Dependabot PRs")
	update.Flags().Bool("no-auto-merge-dependabot", false, "Disable auto-merge for Dependabot PRs")
	update.Flags().Bool("auto-repair", false, "Enable automatic repair (failing checks, conflicts, review feedback)")
	update.Flags().Bool("no-auto-repair", false, "Disable automatic repair")
	update.Flags().Bool("delete-branches", false, "Enable deleting safe local branches after archiving")
	update.Flags().Bool("no-delete-branches", false, "Disable deleting local branches after archiving")
	update.Flags().Bool("keep-branches-current", false, "Enable proactively rebasing in-flight session branches when the base advances")
	update.Flags().Bool("no-keep-branches-current", false, "Disable proactively rebasing in-flight session branches when the base advances")
	update.Flags().Bool("stack-same-code", false, "Stack an agent-started session on an older one that changes the same function (on by default; reviewed PRs stay where they are)")
	update.Flags().Bool("no-stack-same-code", false, "Only say so when two sessions change the same function")
	addTrackerKeyFlags(update)
	addLookAfterFlags(update)
	update.Flags().Bool("archive-closed-pr", false, "Archive sessions 24 hours after their PR closes unmerged; orchestrators and sessions replied to in the last 30 days are kept")
	update.Flags().Bool("no-archive-closed-pr", false, "Keep sessions whose PR closed unmerged")
	update.Flags().Bool("archive-idle", false, "Archive sessions with no PR after 7 idle days; to keep a chat, mark it as an orchestrator or reply to it at least every 30 days")
	update.Flags().Bool("no-archive-idle", false, "Keep idle sessions that have no PR")
	update.Flags().Bool("copy-env-files", false, "Copy .env files that are not in git into each new session")
	update.Flags().Bool("no-copy-env-files", false, "Leave .env files out of new sessions")
	update.Flags().String(movePathFlag, "", "Move the repository to the checkout of the same origin at this path and repair its worktrees' links (~ and relative paths are expanded)")
	update.Flags().Bool("refresh-origin", false, "Re-read the checkout's origin remote and store it as the repository's origin (after a rename or transfer)")
	update.Flags().Bool("trusted", false, "Trust this repository's own configuration: Codex project trust, Claude project configuration and the tools in its .mcp.json, and proof secrets for its sessions (--trusted=false revokes)")

	repo.AddCommand(
		&cobra.Command{
			Use:   "add [path]",
			Short: "Register a repository (opens the add wizard; with a path, starts from that checkout)",
			Args:  cobra.MaximumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				var path string
				if len(args) == 1 {
					var err error
					path, err = resolveRepoAddPath(cmd, args[0])
					if err != nil {
						return err
					}
				}
				return g.options.LaunchRepoAdd(cmd, path)
			},
		},
		&cobra.Command{
			Use:   "ls",
			Short: "List registered repositories",
			RunE: func(cmd *cobra.Command, args []string) error {
				return g.runRepoLS(cmd)
			},
		},
		g.removeCommand(),
		show,
		factory,
		g.mergeOrderCommand(),
		update,
	)

	return repo
}

func (g *Group) removeCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "remove <repo-id>",
		Short: "Remove a registered repository",
		Long: "Remove a registered repository and its sessions, and delete their worktrees.\n\n" +
			"If any session holds uncommitted changes, new files git does not ignore or commits that exist nowhere " +
			"else, nothing is removed. --discard-files removes the repository anyway.\n" +
			"Files git ignores are deleted with the worktrees without asking, including other git worktrees and " +
			"clones inside ignored folders.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runRepoRemove(cmd, args[0])
		},
	}
	c.Flags().Bool("discard-files", false, "Remove even though it permanently deletes files that exist nowhere else")
	return c
}

func resolveRepoAddPath(cmd *cobra.Command, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("repository path must not be empty")
	}
	if remoteURL(cmd) != "" || hostDestination(cmd) != "" {
		return raw, nil
	}
	expanded, err := expandTilde(raw)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("repository path not found: %s", abs)
		}
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("repository path is not a directory: %s", abs)
	}
	return abs, nil
}

func expandTilde(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if path == "~" {
		return home, nil
	}
	return filepath.Join(home, path[2:]), nil
}
