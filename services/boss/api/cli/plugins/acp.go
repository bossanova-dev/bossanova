package plugins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// acpPoll is how often an install is looked at while it downloads.
var acpPoll = 500 * time.Millisecond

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
			RunE:  func(cmd *cobra.Command, _ []string) error { return g.runACPAvailable(cmd) },
		},
		&cobra.Command{
			Use:     "list",
			Aliases: []string{"ls"},
			Short:   "List the agents you added",
			Args:    cobra.NoArgs,
			RunE:    func(cmd *cobra.Command, _ []string) error { return runACPList(cmd) },
		},
		g.acpAddCommand(),
		&cobra.Command{
			Use:   "remove <name>",
			Short: "Remove an agent you added, with its keys; its open chats end and stay on disk",
			Args:  cobra.ExactArgs(1),
			RunE:  func(cmd *cobra.Command, args []string) error { return g.runACPRemove(cmd, args[0]) },
		},
	)
	return cmd
}

func (g *Group) acpAddCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <registry id> | add --name <name> -- <command> [args…]",
		Short: "Add or update an agent, from the registry or by its command",
		Example: "  boss plugin acp add gemini\n" +
			"  boss plugin acp add --name cursor -- cursor-agent acp",
		Args: cobra.MinimumNArgs(1),
		RunE: g.runACPAdd,
	}
	cmd.Flags().String("name", "", "Name the agent and run the command after --")
	cmd.Flags().StringArray("env", nil, "Save this variable's current value for the agent, such as an API key (repeatable)")
	return cmd
}

func (g *Group) runACPAvailable(cmd *cobra.Command) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	agents, err := c.ListAddableAgents(cmd.Context())
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tNAME\tVERSION\tNOTE")
	for _, a := range agents {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.GetName(), a.GetDisplayName(), a.GetVersion(), addableNote(a))
	}
	return w.Flush()
}

func addableNote(a *pb.AddableAgent) string {
	switch a.GetState() {
	case pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED:
		return "added"
	case pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING:
		return fmt.Sprintf("downloading, %d%%", a.GetDownloadPercent())
	case pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED:
		return a.GetFailure()
	case pb.AgentInstallState_AGENT_INSTALL_STATE_COMMAND_ONLY:
		return "add it by its command"
	case pb.AgentInstallState_AGENT_INSTALL_STATE_UNSPECIFIED, pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE:
	}
	return ""
}

// runACPList reads this computer's settings, where the agents' commands are.
func runACPList(cmd *cobra.Command) error {
	for _, flag := range []string{"host", "remote"} {
		if elsewhere, _ := cmd.Root().Flags().GetString(flag); elsewhere != "" {
			return fmt.Errorf("%s lists the agents of the computer it runs on; run it there, without --%s", cmd.CommandPath(), flag)
		}
	}
	out := cmd.OutOrStdout()
	settings, err := config.Load()
	if err != nil {
		return err
	}
	agents := config.ACPAgents(settings)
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

func (g *Group) runACPAdd(cmd *cobra.Command, args []string) error {
	req := &pb.SaveAgentRequest{}
	req.Name, _ = cmd.Flags().GetString("name")
	switch {
	case req.GetName() != "":
		req.Command = quoteWords(args)
	case len(args) == 1:
		req.Name, req.IsFromRegistry = args[0], true
	default:
		return errors.New("give one registry id, or --name with the command after --")
	}
	variables, err := acpVariables(cmd)
	if err != nil {
		return err
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	saved, err := c.SaveAgent(cmd.Context(), req)
	if err != nil {
		return err
	}
	if err := waitForAgent(cmd.Context(), c, saved); err != nil {
		return err
	}
	// The daemon keeps variables for an agent it already has.
	for _, v := range variables {
		if _, err := c.SaveAgent(cmd.Context(), &pb.SaveAgentRequest{Name: saved.GetName(), VariableName: v.name, VariableValue: v.value}); err != nil {
			return fmt.Errorf("save %s: %w", v.name, err)
		}
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Added %s.\n", saved.GetName())
	return err
}

// waitForAgent returns once the daemon has downloaded and loaded the agent. The
// daemon carries on if this process is stopped.
func waitForAgent(ctx context.Context, c Client, saved *pb.SaveAgentResponse) error {
	for state := saved.GetState(); state == pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(acpPoll):
		}
		agents, err := c.ListAddableAgents(ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(agents, func(a *pb.AddableAgent) bool { return a.GetName() == saved.GetName() })
		if i < 0 {
			return fmt.Errorf("%s is no longer in the registry", saved.GetName())
		}
		switch state = agents[i].GetState(); state {
		case pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING, pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED:
		case pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED:
			return errors.New(agents[i].GetFailure())
		case pb.AgentInstallState_AGENT_INSTALL_STATE_UNSPECIFIED, pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE,
			pb.AgentInstallState_AGENT_INSTALL_STATE_COMMAND_ONLY:
			return fmt.Errorf("the download of %s stopped; try again", saved.GetName())
		}
	}
	return nil
}

// quoteWords joins words into a command line the daemon splits back into them.
func quoteWords(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

type acpVariable struct{ name, value string }

// acpVariables reads the named variables from this process, so that a key is
// never typed on a command line.
func acpVariables(cmd *cobra.Command) ([]acpVariable, error) {
	names, _ := cmd.Flags().GetStringArray("env")
	variables := make([]acpVariable, 0, len(names))
	for _, name := range names {
		if strings.Contains(name, "=") {
			return nil, errors.New("--env takes a variable's name only; its value is read from your environment")
		}
		value, ok := os.LookupEnv(name)
		if !ok {
			return nil, fmt.Errorf("%s is not set in your environment", name)
		}
		variables = append(variables, acpVariable{name, value})
	}
	return variables, nil
}

func (g *Group) runACPRemove(cmd *cobra.Command, name string) error {
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	if err := c.RemoveAgent(cmd.Context(), name); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed %s.\n", name)
	return err
}
