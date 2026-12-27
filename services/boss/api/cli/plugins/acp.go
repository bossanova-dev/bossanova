package plugins

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/internal/domain/acpagents"
	"github.com/recurser/bossalib/contract/plugin/acpagent"
	"github.com/recurser/bossalib/kit/config"
)

// An agent's archive can be a few hundred megabytes.
const acpDownloadTimeout = 15 * time.Minute

// ACPCommand manages agents that speak the Agent Client Protocol.
func (g *Group) ACPCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "acp",
		Short: "Add agents that speak the Agent Client Protocol",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "available",
			Short: "List the agents in the protocol's public registry",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return runACPAvailable(cmd) },
		},
		&cobra.Command{
			Use:     "list",
			Aliases: []string{"ls"},
			Short:   "List the agents you added",
			Args:    cobra.NoArgs,
			RunE:    func(cmd *cobra.Command, _ []string) error { return runACPList(cmd.OutOrStdout()) },
		},
		acpAddCommand(),
		&cobra.Command{
			Use:   "remove <name>",
			Short: "Remove an agent you added; its chats stay on disk",
			Args:  cobra.ExactArgs(1),
			RunE:  func(cmd *cobra.Command, args []string) error { return runACPRemove(cmd.OutOrStdout(), args[0]) },
		},
	)
	return cmd
}

func acpAddCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <registry id> | add --name <name> -- <command> [args…]",
		Short: "Add or update an agent, from the registry or by its command",
		Example: "  boss plugin acp add gemini\n" +
			"  boss plugin acp add --name cursor -- cursor-agent acp",
		Args: cobra.MinimumNArgs(1),
		RunE: runACPAdd,
	}
	cmd.Flags().String("name", "", "Name the agent and run the command after --")
	cmd.Flags().StringArray("env", nil, "Save this variable's current value for the agent, such as an API key (repeatable)")
	return cmd
}

func acpRegistry(timeout time.Duration) acpagents.Registry {
	return acpagents.Registry{Client: &http.Client{Timeout: timeout}, URL: os.Getenv("BOSS_ACP_REGISTRY_URL")}
}

func runACPAvailable(cmd *cobra.Command) error {
	entries, err := acpRegistry(30 * time.Second).Entries(cmd.Context())
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tNAME\tVERSION\tNOTE")
	for _, e := range entries {
		note := ""
		if agent := e.BuiltIn(); agent != "" {
			note = "already built in as " + agent
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", e.ID, e.Name, e.Version, note)
	}
	return w.Flush()
}

func runACPList(out io.Writer) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	agents := acpagents.List(settings)
	if len(agents) == 0 {
		_, err := fmt.Fprintln(out, "No agents added. See 'boss plugin acp available'.")
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tAGENT\tVERSION\tCOMMAND")
	for _, a := range agents {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.Name, a.Title(), a.Version, strings.Join(append([]string{a.Command}, a.Args...), " "))
	}
	return w.Flush()
}

func runACPAdd(cmd *cobra.Command, args []string) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	pluginPath, ok := config.ACPPluginPath(append(slices.Clone(settings.Plugins), config.DiscoverPlugins()...))
	if !ok {
		return errors.New("the ACP plugin is not installed; run 'boss upgrade'")
	}
	name, _ := cmd.Flags().GetString("name")
	id := name
	if name == "" {
		if len(args) != 1 {
			return errors.New("give one registry id, or --name with the command after --")
		}
		id = args[0]
	}
	if err := acpagents.CheckName(settings, id); err != nil {
		return err
	}
	stateDir, err := config.ACPStateDir(settings, id)
	if err != nil {
		return err
	}
	env, err := acpEnv(cmd)
	if err != nil {
		return err
	}
	agent := acpagent.Agent{Name: name, Command: args[0], Args: args[1:]}
	if name == "" {
		if agent, err = installACPAgent(cmd, id, stateDir); err != nil {
			return err
		}
	} else if _, err := exec.LookPath(agent.Command); err != nil {
		return fmt.Errorf("%s is not a command on this machine", agent.Command)
	}
	if err := acpagents.SaveEnv(stateDir, env); err != nil {
		return fmt.Errorf("save variables: %w", err)
	}
	if err := acpagents.Add(&settings, agent, pluginPath); err != nil {
		return err
	}
	if err := config.Save(settings); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Added %s as %s. Restart the daemon to load it: 'boss daemon restart'.\n", agent.Title(), agent.Name)
	return err
}

func installACPAgent(cmd *cobra.Command, id, stateDir string) (acpagent.Agent, error) {
	entry, err := acpRegistry(30*time.Second).Entry(cmd.Context(), id)
	if err != nil {
		return acpagent.Agent{}, err
	}
	installer := acpagents.Installer{Client: &http.Client{Timeout: acpDownloadTimeout}, LookPath: exec.LookPath}
	agent, err := installer.Install(cmd.Context(), entry, stateDir)
	if errors.Is(err, acpagents.ErrNotInstallable) {
		return agent, fmt.Errorf("%w. If you have it installed, add its command: boss plugin acp add --name %s -- <command>", err, id)
	}
	return agent, err
}

// acpEnv reads the named variables from this process, so that a key is never
// typed on a command line.
func acpEnv(cmd *cobra.Command) (map[string]string, error) {
	names, _ := cmd.Flags().GetStringArray("env")
	env := make(map[string]string, len(names))
	for _, name := range names {
		if strings.Contains(name, "=") {
			return nil, errors.New("--env takes a variable's name only; its value is read from your environment")
		}
		value, ok := os.LookupEnv(name)
		if !ok {
			return nil, fmt.Errorf("%s is not set in your environment", name)
		}
		env[name] = value
	}
	return env, nil
}

func runACPRemove(out io.Writer, name string) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	if err := acpagents.Remove(&settings, name); err != nil {
		return err
	}
	if settings.DefaultAgent == name {
		return fmt.Errorf("%s is your default agent; choose another with 'boss settings --default-agent' first", name)
	}
	if err := config.Save(settings); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Removed %s. Restart the daemon to stop it: 'boss daemon restart'.\n", name)
	return err
}
