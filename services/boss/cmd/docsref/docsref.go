// Package docsref collects the CLI commands, MCP tools and API methods of this
// build into the JSON the docs site renders its reference pages from.
package docsref

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/bossmcp"

	"github.com/recurser/boss/cmd/skillgen"
)

// Reference is the whole surface. Its JSON shape is read by
// services/docs/scripts/reference.
type Reference struct {
	GlobalFlags []Flag      `json:"globalFlags"`
	Groups      []Group     `json:"groups"`
	Tools       []Tool      `json:"tools"`
	Procedures  []Procedure `json:"procedures"`
}

// Group is one section of the CLI reference.
type Group struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Commands []Command `json:"commands"`
}

// Command is one boss command.
type Command struct {
	Path     string    `json:"path"`
	Synopsis string    `json:"synopsis"`
	Usage    string    `json:"usage"`
	Long     string    `json:"long,omitempty"`
	Aliases  []string  `json:"aliases,omitempty"`
	IsGroup  bool      `json:"isGroup,omitempty"`
	Flags    []Flag    `json:"flags,omitempty"`
	Examples []Example `json:"examples,omitempty"`
}

// Example is one runnable command line.
type Example struct {
	Command     string `json:"command"`
	Explanation string `json:"explanation,omitempty"`
}

// Flag is one command-line flag.
type Flag struct {
	Name       string `json:"name"`
	Shorthand  string `json:"shorthand,omitempty"`
	Type       string `json:"type"`
	Usage      string `json:"usage"`
	Default    string `json:"default,omitempty"`
	IsRequired bool   `json:"isRequired,omitempty"`
}

// Tool is one MCP tool. Tier is read, write or destructive; IsHostedOnly marks
// the tools only the hosted endpoint has.
type Tool struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Tier         string `json:"tier"`
	IsHostedOnly bool   `json:"isHostedOnly,omitempty"`
	InputSchema  any    `json:"inputSchema"`
}

// Procedure is one OrchestratorService method and what a caller needs for it.
type Procedure struct {
	Name        string `json:"name"`
	Level       string `json:"level"`
	Permission  string `json:"permission"`
	Entitlement string `json:"entitlement"`
	IsStreaming bool   `json:"isStreaming,omitempty"`
}

// Build collects the reference from the command tree under root.
func Build(ctx context.Context, root *cobra.Command) (Reference, error) {
	groups, err := commandGroups(root)
	if err != nil {
		return Reference{}, err
	}
	tools, err := mcpTools(ctx)
	if err != nil {
		return Reference{}, err
	}
	return Reference{
		GlobalFlags: flags(root.PersistentFlags()),
		Groups:      groups,
		Tools:       tools,
		Procedures:  procedures(),
	}, nil
}

// Marshal renders ref as the committed file's exact bytes.
func Marshal(ref Reference) ([]byte, error) {
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(ref); err != nil {
		return nil, fmt.Errorf("encode reference: %w", err)
	}
	return []byte(out.String()), nil
}

func commandGroups(root *cobra.Command) ([]Group, error) {
	docs, err := skillgen.Extract(root)
	if err != nil {
		return nil, fmt.Errorf("extract commands: %w", err)
	}
	groups := make([]Group, 0, len(docs))
	for _, doc := range docs {
		group := Group{ID: doc.ID, Title: doc.Title}
		for _, c := range doc.Commands {
			cmd, _, err := root.Find(strings.Fields(c.Path)[1:])
			if err != nil {
				return nil, fmt.Errorf("find %q: %w", c.Path, err)
			}
			command := Command{
				Path: c.Path, Synopsis: c.Synopsis, Usage: c.UsageLine, Long: c.Long,
				Aliases: c.Aliases, IsGroup: c.IsGroup, Flags: flags(cmd.LocalNonPersistentFlags()),
			}
			for _, e := range c.Examples {
				command.Examples = append(command.Examples, Example{Command: e.Command, Explanation: e.Explanation})
			}
			group.Commands = append(group.Commands, command)
		}
		groups = append(groups, group)
	}
	return groups, nil
}

func flags(set *pflag.FlagSet) []Flag {
	var out []Flag
	set.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Deprecated != "" || f.Name == "help" {
			return
		}
		valueName, usage := pflag.UnquoteUsage(f)
		// pflag takes a backquoted word in the help for the value's name. A
		// whole command in backquotes is only an example.
		if strings.Contains(valueName, " ") {
			if valueName = f.Value.Type(); valueName == "bool" {
				valueName = ""
			}
		}
		flag := Flag{Name: f.Name, Shorthand: f.Shorthand, Type: valueName, Usage: usage}
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "[]" && f.DefValue != "0" && f.DefValue != "0s" {
			flag.Default = f.DefValue
		}
		_, flag.IsRequired = f.Annotations[cobra.BashCompOneRequiredFlag]
		out = append(out, flag)
	})
	return out
}

func mcpTools(ctx context.Context) ([]Tool, error) {
	definitions, err := bossmcp.ToolDefinitions(ctx, bossmcp.Options{IncludeHostedTools: true})
	if err != nil {
		return nil, fmt.Errorf("list MCP tools: %w", err)
	}
	hosted := bossmcp.HostedToolNames()
	tools := make([]Tool, 0, len(definitions))
	for _, d := range definitions {
		tool := Tool{Name: d.Name, Description: d.Description, Tier: "write", IsHostedOnly: slices.Contains(hosted, d.Name), InputSchema: d.InputSchema}
		if a := d.Annotations; a != nil {
			switch {
			case a.ReadOnlyHint:
				tool.Tier = "read"
			case a.DestructiveHint != nil && *a.DestructiveHint:
				tool.Tier = "destructive"
			}
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

func procedures() []Procedure {
	methods := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService").Methods()
	out := make([]Procedure, 0, methods.Len())
	for i := range methods.Len() {
		m := methods.Get(i)
		level, _ := proto.GetExtension(m.Options(), pb.E_AuthzLevel).(pb.AuthzLevel)
		entitlement, _ := proto.GetExtension(m.Options(), pb.E_Entitlement).(pb.Entitlement)
		permission, _ := proto.GetExtension(m.Options(), pb.E_Permission).(string)
		out = append(out, Procedure{
			Name:        string(m.Name()),
			Level:       strings.TrimPrefix(level.String(), "AUTHZ_LEVEL_"),
			Permission:  permission,
			Entitlement: strings.TrimPrefix(entitlement.String(), "ENTITLEMENT_"),
			IsStreaming: m.IsStreamingClient() || m.IsStreamingServer(),
		})
	}
	return out
}
